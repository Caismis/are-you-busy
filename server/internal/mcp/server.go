package mcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Config 是 MCP 层的运行配置。
//
// 这里刻意没有任何「默认 Agent 身份」配置：身份只能来自调用方出示的 Agent 凭证
// （由传输层校验后放进 auth.TokenInfo.Extra["agent_id"]）。stdio 时代的
// DefaultAgentID 兜底已移除——远程接入下它等于没有认证。
type Config struct {
	// Now 用于参数校验时取当前时间；nil 表示 time.Now。
	// 只影响校验，持久化时间由 Backend 自己的时钟决定。
	Now func() time.Time

	// Notifier 是可选的 MCP Events 通道；nil 表示纯 Inbox 模式。
	// 唤醒失败不会影响 send_message 的成功与否。
	Notifier Notifier

	// Logger 可选，用于记录唤醒失败等非致命问题。
	Logger *slog.Logger
}

// Server 是 attention-gateway 的 MCP 接口层。
//
// 它把 12 个工具注册到一个官方 SDK 的 Server 上。传输方式由调用方决定
// （生产只有 Streamable HTTP，见 internal/mcptransport），本包不绑定任何
// Agent 平台。
type Server struct {
	backend Backend
	cfg     Config
	sdk     *sdkmcp.Server
}

// New 创建 MCP Server 并注册全部 12 个工具。
func New(backend Backend, cfg Config) (*Server, error) {
	if backend == nil {
		return nil, errors.New("mcp: backend is required")
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	s := &Server{backend: backend, cfg: cfg}
	s.sdk = sdkmcp.NewServer(
		&sdkmcp.Implementation{
			Name:    "attention-gateway",
			Title:   "Attention Gateway",
			Version: "1.0.0",
			Description: "Personal attention gateway: user interruptibility, " +
				"deferred notifications, and an agent mailbox.",
		},
		&sdkmcp.ServerOptions{
			Instructions: serverInstructions,
		},
	)
	s.registerTools()
	return s, nil
}

// SDK 返回底层 MCP Server，供传输层绑定 Streamable HTTP。
func (s *Server) SDK() *sdkmcp.Server { return s.sdk }

// Run 在给定传输上运行 MCP Server，直到 ctx 结束或传输关闭。
func (s *Server) Run(ctx context.Context, transport sdkmcp.Transport) error {
	return s.sdk.Run(ctx, transport)
}

const serverInstructions = `Attention Gateway tells you how interruptible the user is, schedules
notifications until a good moment, and carries messages between agents.

Recommended workflow:
1. Before notifying the user, call get_user_status. The server reports objective
   state (interruptibility, confidence, validUntil, reasons) but never decides for
   you. Choose whether to notify now, wait, or batch.
2. Call send_notification with a fitting priority and deliveryPolicy:
   - urgent only for approval requests that block your work, or real failures;
   - next_breakpoint for ordinary task completion;
   - batch for low-value information.
   The server queues and delivers according to the policy and user state.
3. Use get_notification / list_notifications / update_notification /
   cancel_notification to track and correct what you sent.
4. Check get_inbox for messages from the user or other agents, and call
   ack_message after handling one. Messages always wait in the inbox; MCP Events
   wake-ups, when wired by a deployment, are only a best-effort extra.

The server never runs an LLM and never judges message semantics. All decisions
belong to you. Times are UTC RFC3339.`

// ErrUnauthorized 表示调用方没有出示可识别的 Agent 凭证。
//
// 工具层把它原样返回：传输层的 bearer 中间件会据此回 401，Agent 侧看到
// 「unauthorized」，而不是一个可以靠参数补救的参数错误。
var ErrUnauthorized = errors.New("attention-gateway: unauthorized")

// resolveAgentID 解析调用方的 Agent 身份。身份只能来自凭证，参数无法冒充。
//
// 规则（没有例外、没有兜底）：
//  1. 请求必须携带传输层校验过的凭证身份（auth.TokenInfo.Extra 的 agent_id /
//     agentId）。没有凭证一律返回 ErrUnauthorized，不再看工具参数。
//  2. 凭证身份就是调用方身份；它必须是合法的 Agent 标识。
//  3. 如果工具参数里也显式传了 agentId，它会与实际凭证身份比较：
//     不一致直接报错（拒绝冒用），而不是静默忽略；一致时继续。
//
// explicit 只是「调用方以为自己是谁」的声明，永远不参与身份判定。
func (s *Server) resolveAgentID(req *sdkmcp.CallToolRequest, explicit string) (string, error) {
	explicit = strings.TrimSpace(explicit)
	tokenID := strings.TrimSpace(tokenAgentID(req))
	if tokenID == "" {
		// 不提示可以「传 agentId」或「配置默认身份」：那两条路已经被堵死。
		return "", fmt.Errorf("%w: no authenticated agent identity; connect with a valid Agent "+
			"credential (Authorization: Bearer <agent token>)", ErrUnauthorized)
	}
	id, err := validateAgentID("authenticated agent identity", tokenID, true)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnauthorized, err)
	}
	if explicit != "" && explicit != id {
		// 用 ErrConflict 表达「人是对的，只是声称的身份和别人不一致」：
		// 传输层的 bearer 中间件只在凭证无效时回 401，这里不能把有效凭证变成 401。
		return "", fmt.Errorf("%w: agentId %q does not match the authenticated agent identity %q; "+
			"omit agentId or pass your own id", ErrConflict, explicit, id)
	}
	return id, nil
}

// tokenAgentID 从 MCP 授权信息里取 Agent 身份。
//
// 约定 token 的 Extra 里放 "agent_id"（或 "agentId"）；不拿 UserID 兜底，
// 因为单用户部署里不同 Agent 往往共享同一个 UserID，会把 Inbox 混在一起。
func tokenAgentID(req *sdkmcp.CallToolRequest) string {
	if req == nil || req.Extra == nil || req.Extra.TokenInfo == nil {
		return ""
	}
	extra := req.Extra.TokenInfo.Extra
	for _, key := range []string{"agent_id", "agentId"} {
		if v, ok := extra[key].(string); ok {
			if id := strings.TrimSpace(v); id != "" {
				return id
			}
		}
	}
	return ""
}

// now 返回校验用的当前时间（UTC）。
func (s *Server) now() time.Time { return s.cfg.Now().UTC() }

// warn 记录非致命问题。
func (s *Server) warn(msg string, args ...any) {
	if s.cfg.Logger != nil {
		s.cfg.Logger.Warn(msg, args...)
	}
}

// describeBackendError 把后端错误翻译成可操作的提示。
//
// notFound / conflict 是给 Agent 看的建议，例如
// "notification not found; use list_notifications to find a valid id"。
func describeBackendError(err error, notFound, conflict string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrNotFound) && notFound != "" {
		return fmt.Errorf("%s: %w", notFound, err)
	}
	if errors.Is(err, ErrConflict) && conflict != "" {
		return fmt.Errorf("%s: %w", conflict, err)
	}
	return err
}
