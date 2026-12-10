// Package notify 是通知队列与投递状态机。
//
// 它负责通知的创建、查询、更新、取消，以及"按优先级领取可投递通知"的原子操作；
// 具体"什么时候是自然间歇"由 breakpoint 包判断，本包只执行状态流转。
//
// # 优先级语义
//
//	urgent  用户审批阻塞了 Agent 的后续工作，或真实故障。可以打断专注状态。
//	high    重要但不紧急；投递排序排在 normal 之前。审批类通知建议用 high/urgent。
//	normal  普通任务完成通知。
//	low     资讯/汇总类。适合 batch 延迟投递；next_breakpoint/batch 的等待兜底仍不能打断会议/专注/离开/睡眠。
//
// 排序：urgent > high > normal > low，同优先级按创建时间升序（先来先投）。
//
// # 状态机
//
// 主路径如下；重试、租约恢复和迟到用户回执的额外边由 CanTransition 精确定义：
//
//	queued ──► scheduled ──► delivered ──► read ──► dismissed
//	   │            │             │  │
//	   │            │             │  └──► expired（领取后无确认且 attempts 用尽）
//	   │            │             └─────► queued（投递失败或领取后无确认重试）
//	   └────────────┴──► cancelled / expired / dismissed
//
// delivered 可以直接进入 dismissed，不要求先经过 read。`confirmed` 不是 lifecycle state：
// 客户端是否确认收到由正交的 delivery_confirmed_at 表示；failed 也只是 ACK 输入，不落库成状态。
//
// 允许的迁移由 CanTransition 给出；同状态视为幂等迁移。领取超时重新入队后，
// read/dismissed 仍可从 queued/scheduled 进入，因为用户交互可能比恢复任务晚到；
// 但队列里从未被领取过的通知不接受 delivered/read/dismissed，防止客户端伪造投递证据。
// cancelled、dismissed 是真正的终态；expired 在正常迁移里也是终态，唯一例外是：
// 通知至少被领取过一次时，迟到的 delivered/read/dismissed 仍是用户可能已收到的证据，
// 可以覆盖领取后形成的管理性 expired（attempts 用尽，或恢复重排队后 expiresAt 到期）；从未被领取就自然过期的通知仍拒绝这些 ACK。
//
// # 导出的类型与函数
//
//	type SubmitInput struct { SourceAgent, Title, Body, Priority, DeliveryPolicy,
//	                          Category, TargetDevice string;
//	                          DeliverAfter, ExpiresAt *time.Time; Metadata map[string]any }
//	type AckInput struct { State string; Error string }
//
//	type Service struct{ ... }
//	func New(st *store.Store) *Service
//	func (s *Service) WithClock(now func() time.Time) *Service
//	func (s *Service) Submit(ctx context.Context, in SubmitInput) (store.Notification, error)
//	func (s *Service) Get(ctx context.Context, id string) (store.Notification, error)
//	func (s *Service) List(ctx context.Context, f store.NotificationFilter) ([]store.Notification, error)
//	func (s *Service) Count(ctx context.Context, f store.NotificationFilter) (int, error)
//	func (s *Service) Update(ctx context.Context, id string, mutate func(*store.Notification) error) (store.Notification, error)
//	func (s *Service) Cancel(ctx context.Context, id string) (store.Notification, error)
//	func (s *Service) Ack(ctx context.Context, id string, in AckInput) (store.Notification, error)
//	func (s *Service) ClaimDue(ctx context.Context, now time.Time, deviceID string, limit int,
//	                            allow func(store.Notification) bool) ([]store.Notification, error)
//	func (s *Service) Schedule(ctx context.Context, ids []string, at time.Time) (int, error)
//	func (s *Service) ExpireDue(ctx context.Context, now time.Time) (int64, error)
//	func (s *Service) RecoverUnconfirmedDeliveries(ctx context.Context, now time.Time) (int64, error)
//	func (s *Service) PendingCount(ctx context.Context) (int, error)
//
//	func PriorityValid(p string) bool
//	func PriorityRank(p string) int          // urgent 4 / high 3 / normal 2 / low 1
//	func DeliveryPolicyValid(p string) bool
//	func CanTransition(from, to string) bool
//	func IsTerminal(state string) bool
//	func Pending(state string) bool
//	func SuggestedPriority(category string) string
//
// 常量：PriorityUrgent/High/Normal/Low、PolicyImmediate/NextBreakpoint/Batch、
// StateQueued/Scheduled/Delivered/Read/Dismissed/Expired/Cancelled、
// CategoryApproval/Task/Alert/Info。
//
// 错误：
//
//	ErrInvalid       参数非法
//	ErrInvalidState  当前状态不允许该操作
//	ErrExpired       通知已过期
package notify
