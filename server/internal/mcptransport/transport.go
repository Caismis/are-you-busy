// Package mcptransport 把 MCP 接口层挂到 HTTP 上，作为 Agent 的唯一远程入口。
//
// 它做两件事：
//  1. 用 Agent 凭证验证 Bearer token，把认证结果以 auth.TokenInfo 的形式注入
//     request context —— MCP 层现有的 tokenAgentID() 从 TokenInfo.Extra 里
//     读 agent_id，因此身份在传输层就被确定，工具参数无法冒充；
//  2. 用官方 SDK 的 Streamable HTTP handler 承载 MCP 会话。
//
// 设备上报走的 /api/v1/* 由 internal/api 负责，用的是另一套凭证（AGW_TOKEN），
// 两套凭证互不通用。
package mcptransport

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// CredentialLookup 是 store 层提供的凭证查询能力。
//
// 返回的 agentID 是该凭证绑定的身份；凭证不存在、已撤销或已过期时返回错误。
// 实现方负责用常量时间比较校验 token hash。
type CredentialLookup interface {
	// AuthenticateAgent 校验 bearer token，返回它绑定的 agent_id。
	AuthenticateAgent(ctx context.Context, token string) (agentID string, err error)
}

// ErrInvalidCredential 表示凭证无效（不存在、已撤销或已过期）。
// verifier 会把它翻译成 SDK 的 auth.ErrInvalidToken，从而返回 401。
var ErrInvalidCredential = errors.New("mcptransport: invalid agent credential")

// Config 是传输层配置。
type Config struct {
	// Lookup 必填：校验 Agent 凭证。
	//
	// 每个 HTTP 请求都会调用它，所以凭证撤销在下一个请求就生效，
	// 不依赖任何会话状态，也不依赖客户端或网关重启。
	Lookup CredentialLookup

	// Server 必填：MCP 接口层实例。
	Server *sdkmcp.Server

	// Logger 可选。
	Logger *slog.Logger

	// Stateless 让每个请求用临时会话，不读也不写 Mcp-Session-Id。
	//
	// 生产网关当前传 true，理由是：当前不做主动唤醒（Agent 消息留在 Inbox 等
	// 它主动读），不需要维护长连接，也就不需要会话状态。
	//
	// 这与「撤销凭证何时生效」无关 —— 撤销生效靠的是 Lookup 在每个请求上
	// 都检查凭证的撤销状态（见 Handler 的说明），有状态会话同样必须逐请求校验。
	Stateless bool

	// DisableLocalhostProtection 仅在确实需要时关闭 DNS rebinding 保护。
	//
	// 默认开启保护：经由 localhost 到达、但 Host 头不是 localhost 的请求会被 403。
	// 私网自托管 + 反向代理的场景下，代理可能改写 Host，这时才需要关闭。
	DisableLocalhostProtection bool
}

// Handler 返回挂载在 /mcp 下的 http.Handler。
//
// 认证失败返回 401 并带 WWW-Authenticate 头，身份信息不会进入 MCP 层。
//
// 凭证撤销何时生效：MCP 授权规范要求同一逻辑会话里的每个 HTTP 请求都带授权，
// 所以这里对每个请求都重新查一次凭证状态（CredentialLookup.AuthenticateAgent
// 内部检查 revoked_at）。撤销成功后，旧凭证的下一次请求就是 401 —— 不需要
// 重启客户端、不需要重启网关、也不需要等任何会话超时。
//
// 撤销凭证不等于取消提醒：已经持久化受理的通知由服务端调度器继续投递，
// 设备回执也照常记录。撤销只阻止该 Agent 再提交新的请求。
func Handler(cfg Config) (http.Handler, error) {
	if cfg.Lookup == nil {
		return nil, errors.New("mcptransport: credential lookup is required")
	}
	if cfg.Server == nil {
		return nil, errors.New("mcptransport: mcp server is required")
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	streamable := sdkmcp.NewStreamableHTTPHandler(
		func(*http.Request) *sdkmcp.Server { return cfg.Server },
		&sdkmcp.StreamableHTTPOptions{
			Stateless:                  cfg.Stateless,
			DisableLocalhostProtection: cfg.DisableLocalhostProtection,
			Logger:                     logger,
			// 请求体上限与 /api/v1/* 对齐，避免超大 body 打满内存。
			MaxRequestBodyBytes: 2 << 20,
		},
	)

	// RequireBearerToken 负责 401 响应和 WWW-Authenticate 头，
	// 并把 verifier 返回的 TokenInfo 注入 context。
	// AllowMissingExpiration：我们的凭证是自签发的长期 token，没有 exp 声明，
	// 有效期由 store 层的 revoked_at 表达。
	// v := verifier{...} 然后传 v.Verify：auth.TokenVerifier 是有名字的函数类型，
	// 值类型的 verifier 不能直接当作它传进去。
	v := verifier{lookup: cfg.Lookup, logger: logger}
	authed := sdkauth.RequireBearerToken(
		v.Verify,
		&sdkauth.RequireBearerTokenOptions{AllowMissingExpiration: true},
	)(streamable)

	return authed, nil
}

// verifier 把 Agent 凭证校验结果翻译成 SDK 期望的 TokenInfo。
type verifier struct {
	lookup CredentialLookup
	logger *slog.Logger
}

// Verify 实现 auth.TokenVerifier。
//
// 成功时把 agent_id 同时写进 TokenInfo.Extra（供 MCP 层的 tokenAgentID 读取）
// 和 TokenInfo.UserID（供传输层做会话绑定）。
func (v verifier) Verify(ctx context.Context, token string, _ *http.Request) (*sdkauth.TokenInfo, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, fmt.Errorf("%w: empty token", sdkauth.ErrInvalidToken)
	}
	agentID, err := v.lookup.AuthenticateAgent(ctx, token)
	if err != nil {
		// 不区分「不存在」和「已撤销」，避免成为凭证枚举的信号。
		if errors.Is(err, ErrInvalidCredential) || errors.Is(err, sdkauth.ErrInvalidToken) {
			return nil, fmt.Errorf("%w: unknown or revoked agent credential", sdkauth.ErrInvalidToken)
		}
		// 后端故障（数据库不可用等）不应被当成凭证无效返回 401，
		// 那会让客户端以为凭证错了而放弃重试。
		return nil, fmt.Errorf("verify agent credential: %w", err)
	}
	if strings.TrimSpace(agentID) == "" {
		return nil, fmt.Errorf("%w: credential is not bound to an agent", sdkauth.ErrInvalidToken)
	}
	return &sdkauth.TokenInfo{
		UserID: agentID,
		Extra:  map[string]any{"agent_id": agentID},
	}, nil
}
