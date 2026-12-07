// Command agw 启动 attention-gateway 的单体 Go 服务。
//
// 两种运行模式，由 AGW_MODE 决定：
//
//	http   默认。HTTP API + 后台 breakpoint 调度循环，供客户端上报和拉取通知。
//	stdio  只跑 MCP stdio 传输，供本地 Agent（Desktop / CLI）直接启动本进程。
//
// 环境变量：
//
//	AGW_TOKEN      http 模式下必填，bearer token；stdio 模式下可留空
//	AGW_MODE       http（默认）或 stdio
//	AGW_ADDR       http 模式监听地址，默认 :8787
//	AGW_DB         SQLite 文件路径，默认 data/agw.db
//	AGW_TZ         计算睡眠时段所用的时区，默认 Local
//	AGW_AGENT_ID   stdio 模式下没有认证信息时的默认 Agent 身份
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/attention-gateway/server/internal/api"
	"github.com/attention-gateway/server/internal/breakpoint"
	"github.com/attention-gateway/server/internal/mcp"
	"github.com/attention-gateway/server/internal/notify"
	"github.com/attention-gateway/server/internal/presence"
	"github.com/attention-gateway/server/internal/store"
	"github.com/attention-gateway/server/internal/webui"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	mode := envOr("AGW_MODE", "http")
	if mode != "http" && mode != "stdio" {
		logger.Error("invalid AGW_MODE, want http or stdio", "mode", mode)
		os.Exit(1)
	}

	// stdio 模式下 stdout 是 MCP 的协议通道，任何日志都必须走 stderr（slog 默认如此），
	// 所以这里只在 http 模式要求 token。
	token := os.Getenv("AGW_TOKEN")
	if mode == "http" && token == "" {
		logger.Error("AGW_TOKEN is required in http mode (bearer token for /api/v1/*)")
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

	go sched.Run(ctx, bpCfg.PollInterval)

	// stdio 模式：只跑 MCP 传输，不起 HTTP，也不需要 bearer token。
	// 调度循环照常运行，这样 Agent 通过 MCP 提交的通知仍会按 breakpoint 择时投递。
	if mode == "stdio" {
		backend, err := mcp.NewServiceBackend(st, ps, ns)
		if err != nil {
			logger.Error("create mcp backend", "err", err)
			os.Exit(1)
		}
		mcpServer, err := mcp.New(backend, mcp.Config{
			DefaultAgentID: os.Getenv("AGW_AGENT_ID"),
			Logger:         logger,
		})
		if err != nil {
			logger.Error("create mcp server", "err", err)
			os.Exit(1)
		}
		logger.Info("attention-gateway mcp stdio", "db", dbPath)
		if err := mcpServer.RunStdio(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error("mcp stdio", "err", err)
			os.Exit(1)
		}
		logger.Info("shutting down")
		return
	}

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

	httpServer := &http.Server{
		Addr: addr,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// WebUI 挂在 /ui/，不需要 bearer token（页面本身不敏感，
			// 它发起的 API 调用才需要 token，由前端从 localStorage 带上）。
			if strings.HasPrefix(r.URL.Path, "/ui/") {
				webui.Handler().ServeHTTP(w, r)
				return
			}
			apiServer.Handler().ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	httpErr := make(chan error, 1)
	go func() {
		logger.Info("attention-gateway listening",
			"addr", addr, "db", dbPath, "version", api.Version,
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

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
