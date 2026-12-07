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
type Config struct {
	// DefaultAgentID 是本地/stdio 场景下没有认证信息时的默认 Agent 身份。
	//
	// 远程部署应当让 MCP 授权层在 token 里带 agent_id（见 resolveAgentID），
	// 而不是依赖这个默认值。留空时通信类工具会要求调用方显式传 agentId。
	DefaultAgentID string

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
// 它把 12 个工具注册到一个官方 SDK 的 Server 上；传输方式（stdio / streamable HTTP）
// 和认证由调用方决定，本包不绑定任何 Agent 平台。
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
	if cfg.DefaultAgentID != "" {
		id, err := validateAgentID("DefaultAgentID", cfg.DefaultAgentID, true)
		if err != nil {
			return nil, fmt.Errorf("mcp: %w", err)
		}
		cfg.DefaultAgentID = id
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

// SDK 返回底层 MCP Server，供 main 绑定 stdio 或 streamable HTTP 传输。
func (s *Server) SDK() *sdkmcp.Server { return s.sdk }

// Run 在给定传输上运行 MCP Server，直到 ctx 结束或传输关闭。
func (s *Server) Run(ctx context.Context, transport sdkmcp.Transport) error {
	return s.sdk.Run(ctx, transport)
}

// RunStdio 在 stdio 上运行，供本地 Agent（Desktop / CLI）直接启动。
func (s *Server) RunStdio(ctx context.Context) error {
	return s.Run(ctx, &sdkmcp.StdioTransport{})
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
   ack_message after handling one. MCP Events wake-ups are best effort: if your
   platform does not support them, messages simply wait in the inbox.

The server never runs an LLM and never judges message semantics. All decisions
belong to you. Times are UTC RFC3339.`

// resolveAgentID 解析调用方的 Agent 身份。
//
// 优先级：
//  1. MCP 授权 token 里 agent_id / agentId 声明（有认证时不可伪造，最高优先）；
//  2. 工具参数 agentId（stdio / 本地部署没有认证时的显式身份）；
//  3. Config.DefaultAgentID。
//
// token 身份与显式 agentId 冲突时直接报错，避免在远程部署里冒用别的 Agent。
func (s *Server) resolveAgentID(req *sdkmcp.CallToolRequest, explicit string, required bool) (string, error) {
	explicit = strings.TrimSpace(explicit)
	tokenID := tokenAgentID(req)
	if tokenID != "" {
		id, err := validateAgentID("authenticated agent identity", tokenID, true)
		if err != nil {
			return "", err
		}
		if explicit != "" && explicit != id {
			return "", fmt.Errorf("agentId %q does not match the authenticated agent identity %q", explicit, id)
		}
		return id, nil
	}
	if explicit != "" {
		return validateAgentID("agentId", explicit, true)
	}
	if s.cfg.DefaultAgentID != "" {
		return s.cfg.DefaultAgentID, nil
	}
	if required {
		return "", errors.New("agent identity is required: pass agentId, configure a default agent, " +
			"or authenticate with a token that carries an agent_id claim")
	}
	return "", nil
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
