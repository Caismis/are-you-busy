package mcp

import (
	"context"
	"errors"
	"time"
)

// 后端错误约定。
//
// Backend 的实现方应当把底层错误翻译成这两个 sentinel（或用 %w 包装），
// MCP 层据此给出可操作的错误提示；其它错误会原样返回给 Agent。
var (
	// ErrNotFound 表示查询的实体不存在。
	ErrNotFound = errors.New("attention-gateway: not found")
	// ErrConflict 表示实体当前状态不允许该操作。
	ErrConflict = errors.New("attention-gateway: conflict")
)

// Backend 是 MCP 层依赖的全部后端能力。
//
// 这是一个窄接口（anti-corruption layer）：MCP 层不直接依赖 store / presence /
// breakpoint / notify 的具体类型，后端可以写一个薄适配器把已有服务接上来。
// 这样四个 Bot 可以并行开发，接口不一致时只需要改适配器。
//
// 实现方需要保证：
//   - 返回的时间一律是 UTC；
//   - Notification / Message 的 ID、State、CreatedAt 等由后端生成并填好；
//   - GetUserStatus 返回融合后的状态（包含显式状态覆盖）；
//   - 查询不到记录时返回包装了 ErrNotFound 的错误，状态冲突时返回 ErrConflict；
//   - 并发安全。
//
// 如果后端暂时还没有对应实现，先在 server/internal/mcp 里用 mock 跑通测试，
// 等 store / notify / presence 落地后补 adapter。
type Backend interface {
	// GetUserStatus 返回当前融合后的用户状态。
	//
	// 期望签名等价于 presence.Service.Status(ctx) (presence.UserStatus, error)。
	// 没有任何信号时也应返回一个 state=unknown、低 confidence 的状态，而不是报错。
	GetUserStatus(ctx context.Context) (UserStatus, error)

	// SetExplicitState 写入一条显式状态（会覆盖此前的显式状态），并返回重新融合后的状态。
	//
	// 期望签名等价于 presence.Service.SetExplicit(ctx, presence.ExplicitState) (presence.UserStatus, error)。
	SetExplicitState(ctx context.Context, in ExplicitState) (UserStatus, error)

	// ClearExplicitState 清除所有显式状态，并返回重新融合后的状态。
	//
	// 清除应当幂等：没有显式状态时也返回当前状态。
	ClearExplicitState(ctx context.Context) (UserStatus, error)

	// CreateNotification 持久化一条通知并返回带 id / state / 时间戳的完整记录。
	CreateNotification(ctx context.Context, n Notification) (Notification, error)

	// GetNotification 按 id 查询通知。
	GetNotification(ctx context.Context, id string) (Notification, error)

	// ListNotifications 按条件查询通知，最新创建的在前。
	ListNotifications(ctx context.Context, filter NotificationFilter) ([]Notification, error)

	// UpdateNotification 应用 patch，返回更新后的通知。
	//
	// 后端必须再次校验状态：只有 queued / scheduled 的通知可以更新，
	// 否则返回 ErrConflict。
	UpdateNotification(ctx context.Context, id string, patch NotificationPatch) (Notification, error)

	// CancelNotification 把 queued / scheduled 的通知置为 cancelled。
	//
	// 已取消的通知应当原样返回（幂等）；已投递/已读/已忽略/已过期的通知返回 ErrConflict。
	CancelNotification(ctx context.Context, id, reason string) (Notification, error)

	// ListAgents 返回所有已注册的 Agent。
	ListAgents(ctx context.Context) ([]Agent, error)

	// SendMessage 持久化一条 Mailbox 消息并返回带 id / state / createdAt 的完整记录。
	//
	// 后端负责把 fromAgent（必要时也把 toAgent）登记到 agents 表，
	// 这样 Agent 不需要额外的注册工具。收件人不存在时也应允许投递，
	// 消息留在 Inbox 里等对方上线。
	SendMessage(ctx context.Context, m Message) (Message, error)

	// GetInbox 返回某个 Agent 的收件箱和未读总数。
	//
	// unreadOnly=false 时同时返回已读消息；limit 已经由 MCP 层校验过。
	GetInbox(ctx context.Context, agentID string, unreadOnly bool, limit int) (Inbox, error)

	// AckMessage 把消息标记为已读，并返回更新后的消息。
	//
	// agentID 非空时后端必须校验它是收件人，否则返回 ErrNotFound 或 ErrConflict。
	// 已读消息再次 ack 应当幂等成功。
	AckMessage(ctx context.Context, id, agentID string) (Message, error)
}

// ExplicitState 是 Agent 主动设置的显式状态，对应 store.ExplicitState。
type ExplicitState struct {
	Agent            string
	State            UserState
	Interruptibility float64
	Note             string
	Until            *time.Time
}

// Notifier 是可选的 MCP Events 投递通道。
//
// MCP Events 属于条件能力（见 ARCHITECTURE.md 铁律 8）：
//   - 目标 Agent 的 MCP 会话支持 server-initiated notification 时，
//     Notifier 可以立即把消息推给它的会话，触发唤醒；
//   - 不支持时，Notifier 返回 ErrNotSupported 或任意错误即可，MCP 层会忽略，
//     消息仍然留在 Inbox，等 Agent 主动 get_inbox。
//
// MCP 层不会为任何平台写 webhook 补丁，也不会因为唤醒失败而让 send_message 失败。
// 具体如何把 agentID 映射到 MCP 会话，由实现方（后端/传输层）决定。
type Notifier interface {
	NotifyMessage(ctx context.Context, msg Message) error
}

// ErrNotSupported 表示目标 Agent 当前不支持 MCP Events 唤醒。
// Notifier 可以返回它，MCP 层会安静地退化成 Inbox。
var ErrNotSupported = errors.New("attention-gateway: MCP events not supported")
