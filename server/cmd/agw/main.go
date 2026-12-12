// Command agw 启动 attention-gateway 的单体服务。
//
// 一个进程、两类入口，共用一份 SQLite 和一个调度器：
//
//	/api/v1/*   设备入口。Windows / Android 上报原始信号、拉取待投递通知、回执。
//	            认证用 AGW_TOKEN（设备凭证）。
//	/mcp        Agent 入口。MCP Streamable HTTP，认证用 Agent 凭证。
//	            每个 Agent 一条独立凭证，服务端把它绑定到一个 agent_id。
//	/ui/        观察界面，免认证（页面发起的 API 调用自己带设备 token）。
//
// 不再提供 stdio 模式：Agent 在另一台机器上用 stdio 接入时，本地进程会打开
// 自己的数据库和调度器，看不到 Windows / Android 上报的同一份状态。
//
// 环境变量：
//
//	AGW_TOKEN      必填，设备侧 bearer token
//	AGW_ADDR       监听地址，默认 :8787
//	AGW_DB         SQLite 文件路径，默认 data/agw.db
//	AGW_TZ         计算睡眠时段所用的时区，默认 server 本地时区（建议显式设置）
//
// Agent 凭证用 `agw-agent issue <agent_id>` 在本机签发，见 cmd/agw-agent。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/attention-gateway/server/internal/api"
	"github.com/attention-gateway/server/internal/breakpoint"
	"github.com/attention-gateway/server/internal/fileperm"
	"github.com/attention-gateway/server/internal/mcp"
	"github.com/attention-gateway/server/internal/mcptransport"
	"github.com/attention-gateway/server/internal/notify"
	"github.com/attention-gateway/server/internal/presence"
	"github.com/attention-gateway/server/internal/store"
	"github.com/attention-gateway/server/internal/webui"
)

func main() {
	fileperm.RestrictProcessUmask()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	token := os.Getenv("AGW_TOKEN")
	if token == "" {
		logger.Error("AGW_TOKEN is required (device bearer token for /api/v1/*)")
		os.Exit(1)
	}
	addr := envOr("AGW_ADDR", ":8787")
	dbPath := envOr("AGW_DB", "data/agw.db")

	st, err := store.Open(dbPath)
	if err != nil {
		logger.Error("open database", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	presenceCfg := presence.DefaultConfig()
	if tz := os.Getenv("AGW_TZ"); tz != "" {
		loc, err := time.LoadLocation(tz)
		if err != nil {
			logger.Error("invalid AGW_TZ", "tz", tz, "err", err)
			os.Exit(1)
		}
		presenceCfg.Location = loc
	} else {
		// 睡眠时段（默认 23:00–07:00）按本地时区判断。服务器时区常常是 UTC，
		// 而用户在自己时区活动；不设 AGW_TZ 时容器里跑 UTC，会把北京时间上午
		// 判成凌晨睡眠、给出「预计 07:00 起床」这种明显错误的结论。
		// 这里不猜用户时区，只在启动时明确提醒。
		logger.Warn("AGW_TZ not set: sleep window uses the server's local timezone",
			"tz", time.Local.String(),
			"hint", "set AGW_TZ=Asia/Shanghai (or your zone) to avoid wrong sleeping states")
	}
	ps := presence.NewService(&presence.StoreSource{St: st}, presenceCfg).
		WithSink(presence.StoreSink{St: st})
	ns := notify.New(st)
	bpCfg := breakpoint.DefaultConfig()
	sched := breakpoint.New(st, ps, ns, bpCfg)
	sched.OnError = func(err error) { logger.Warn("scheduler", "err", err) }

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 调度器只有一份，设备和 Agent 两个入口共用。
	go sched.Run(ctx, bpCfg.PollInterval)

	apiServer, err := api.New(api.Deps{
		Store:     st,
		Presence:  ps,
		Notify:    ns,
		Scheduler: sched,
		Token:     token,
		Logger:    logger,
	})
	if err != nil {
		logger.Error("create api", "err", err)
		os.Exit(1)
	}

	// MCP 层：身份完全由凭证决定，不再有 DefaultAgentID 兜底。
	backend, err := mcp.NewServiceBackend(st, ps, ns)
	if err != nil {
		logger.Error("create mcp backend", "err", err)
		os.Exit(1)
	}
	mcpServer, err := mcp.New(backend, mcp.Config{Logger: logger})
	if err != nil {
		logger.Error("create mcp server", "err", err)
		os.Exit(1)
	}
	mcpHandler, err := mcptransport.Handler(mcptransport.Config{
		Lookup:    credentialLookup{st: st},
		Server:    mcpServer.SDK(),
		Logger:    logger,
		Stateless: true,
	})
	if err != nil {
		logger.Error("create mcp transport", "err", err)
		os.Exit(1)
	}

	httpServer := &http.Server{
		Addr: addr,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasPrefix(r.URL.Path, "/ui/"):
				// 页面本身不敏感；它发起的 API 调用自己带设备 token。
				webui.Handler().ServeHTTP(w, r)
			case r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, "/mcp/"):
				mcpHandler.ServeHTTP(w, r)
			default:
				apiServer.Handler().ServeHTTP(w, r)
			}
		}),
		ReadHeaderTimeout: 5 * time.Second,
		// MCP Streamable HTTP 会用 SSE 长连接返回响应，
		// 所以不能给 WriteTimeout 设死值，否则流会被服务端掐断。
		ReadTimeout: 30 * time.Second,
		IdleTimeout: 120 * time.Second,
	}

	httpErr := make(chan error, 1)
	go func() {
		logger.Info("attention-gateway listening",
			"addr", addr, "db", dbPath, "version", api.Version,
			"deviceApi", "http://"+addr+"/api/v1/",
			"agentMcp", "http://"+addr+"/mcp",
			"webui", "http://"+addr+"/ui/")
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			httpErr <- err
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutting down")
	case err := <-httpErr:
		logger.Error("http server", "err", err)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Warn("http shutdown", "err", err)
	}
}

// credentialLookup 把 store 的凭证查询适配到 mcptransport.CredentialLookup。
type credentialLookup struct{ st *store.Store }

// AuthenticateAgent 校验 Agent 凭证并返回它绑定的 agent_id。
//
// store 用自己的 ErrUnauthorized 表示「凭证无效或已撤销」，这里必须翻译成
// mcptransport.ErrInvalidCredential，否则 verifier 会把它当成后端故障返回 500，
// 而撤销凭证必须得到 401。
func (c credentialLookup) AuthenticateAgent(ctx context.Context, token string) (string, error) {
	cred, err := c.st.AuthenticateAgentCredential(ctx, token)
	if err != nil {
		if errors.Is(err, store.ErrUnauthorized) || errors.Is(err, store.ErrNotFound) {
			return "", fmt.Errorf("%w: %v", mcptransport.ErrInvalidCredential, err)
		}
		return "", err
	}
	return cred.AgentID, nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
