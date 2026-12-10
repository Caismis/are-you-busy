// Package store 是 attention-gateway 的 SQLite 持久化层。
//
// 设计原则：
//   - 单体服务 + SQLite，无外部中间件；
//   - 时间一律以 UTC 存储，固定宽度 RFC3339 文本（可字典序排序）；
//   - 只做数据存取，不做业务判断（语义判断在 Agent 侧，状态融合在 presence 包）。
//
// # 表结构
//
//	raw_signals       原始信号历史（每设备每次上报一行）
//	devices           设备最近一次的观测（便于快速取每设备最新信号）
//	status_snapshots  融合状态快照历史（调试 / 审计）
//	explicit_states   用户或 Agent 主动设置的状态（可带 until）
//	focus_timers      专注计时器
//	notifications     通知及其投递状态
//	agents            已注册 Agent 身份
//	messages          Mailbox 消息
//	agent_credentials Agent 凭证（远程 MCP 接入的唯一身份来源；只存 token 的 sha256）
//
// # 导出的类型
//
//	type Store struct{ ... }
//	func Open(path string) (*Store, error)                  // 文件库，自动建目录、WAL
//	func OpenMemory() (*Store, error)                       // 进程内临时库（测试用）
//	func (s *Store) Close() error
//	func (s *Store) DB() *sql.DB
//	func (s *Store) Now() time.Time
//	func (s *Store) SetClock(fn func() time.Time)           // 测试注入时钟
//
//	// 原始信号
//	type Signal struct { DeviceID, Platform string; ObservedAt, ReceivedAt time.Time; Payload []byte }
//	func (s *Store) RecordSignals(ctx context.Context, signals []Signal) error
//	func (s *Store) LatestSignals(ctx context.Context) ([]Signal, error)
//	func (s *Store) LatestSignalForDevice(ctx context.Context, deviceID string) (*Signal, error)
//	func (s *Store) RecentSignals(ctx context.Context, deviceID string, since time.Time, limit int) ([]Signal, error)
//	func (s *Store) PruneSignals(ctx context.Context, before time.Time) (int64, error)
//
//	// 设备
//	type Device struct { DeviceID, Platform string; FirstSeenAt, LastSeenAt, LastObservedAt time.Time; LastPayload []byte }
//	func (s *Store) ListDevices(ctx context.Context) ([]Device, error)
//
//	// 状态快照
//	type StatusSnapshot struct { ID int64; ComputedAt time.Time; State, Source string; Payload []byte }
//	func (s *Store) SaveStatusSnapshot(ctx context.Context, snap StatusSnapshot) (StatusSnapshot, error)
//	func (s *Store) LatestStatusSnapshot(ctx context.Context) (*StatusSnapshot, error)
//
//	// 主动状态
//	type ExplicitState struct { ID, Agent, State string; Interruptibility float64; Note string; Until *time.Time; CreatedAt time.Time; ClearedAt *time.Time }
//	func (s *Store) SetExplicitState(ctx context.Context, in ExplicitState) (ExplicitState, error)
//	func (s *Store) ActiveExplicitState(ctx context.Context, now time.Time) (*ExplicitState, error)
//	func (s *Store) ClearExplicitState(ctx context.Context, now time.Time) (int64, error)
//
//	// 专注计时器
//	type FocusTimer struct { ID, Label string; DurationSeconds int; StartedAt, ExpectedEndAt time.Time; State string; CreatedAt time.Time; EndedAt *time.Time }
//	func (s *Store) StartFocusTimer(ctx context.Context, in FocusTimer) (FocusTimer, error)
//	func (s *Store) ActiveFocusTimer(ctx context.Context, now time.Time) (*FocusTimer, error)
//	func (s *Store) FinishDueFocusTimers(ctx context.Context, now time.Time) (int64, error)
//	func (s *Store) CancelFocusTimer(ctx context.Context, id string, now time.Time) (FocusTimer, error)
//	func (s *Store) GetFocusTimer(ctx context.Context, id string) (FocusTimer, error)
//	func (s *Store) ListFocusTimers(ctx context.Context, limit int) ([]FocusTimer, error)
//
//	// 通知
//	type Notification struct { ... 见 notifications.go }
//	func (s *Store) CreateNotification(ctx context.Context, n Notification) (Notification, error)
//	func (s *Store) GetNotification(ctx context.Context, id string) (*Notification, error)
//	func (s *Store) ListNotifications(ctx context.Context, f NotificationFilter) ([]Notification, error)
//	func (s *Store) CountNotifications(ctx context.Context, f NotificationFilter) (int, error)
//	func (s *Store) UpdateNotification(ctx context.Context, n Notification) error
//	func (s *Store) DeleteNotification(ctx context.Context, id string) error
//	func (s *Store) ExpireNotifications(ctx context.Context, now time.Time) (int64, error)
//	func (s *Store) ClaimNotifications(ctx context.Context, now time.Time, deviceID string,
//	                                    limit int, allow func(Notification) bool) ([]Notification, error)
//	   // 事务内 select + update，原子领取并标记 delivered
//	func (s *Store) ConfirmDelivered(ctx context.Context, id string, confirmedAt time.Time) (bool, error)
//	func (s *Store) RecoverUnconfirmedDeliveries(ctx context.Context, now, cutoff time.Time, maxAttempts int) (int64, error)
//
//	// Agent
//	type Agent struct { AgentID, Name, Platform, Description string; Capabilities []byte; CreatedAt, LastSeenAt time.Time }
//	func (s *Store) UpsertAgent(ctx context.Context, a Agent) (Agent, error)
//	func (s *Store) GetAgent(ctx context.Context, id string) (*Agent, error)
//	func (s *Store) ListAgents(ctx context.Context) ([]Agent, error)
//	func (s *Store) TouchAgent(ctx context.Context, id string, now time.Time) error
//
//	// Agent 凭证（internal/mcp 与 MCP 传输层用；与设备凭证 AGW_TOKEN 完全分开）
//	type AgentCredential struct { ID, AgentID string; CreatedAt, LastUsedAt time.Time; RevokedAt *time.Time }
//	func (s *Store) IssueAgentCredential(ctx, agentID) (AgentCredential, token string, err error)
//	   // == CreateAgentCredential；明文 token 只返回这一次，库里只有 sha256
//	func (s *Store) CreateAgentCredential(ctx, agentID) (AgentCredential, string, error)
//	func (s *Store) LookupAgentCredential(ctx, token) (AgentCredential, error)     // 无效/已撤销 → ErrUnauthorized
//	func (s *Store) AuthenticateAgentCredential(ctx, token) (AgentCredential, error) // 传输层入口：校验 + 刷新 last_used_at
//	func (s *Store) TouchAgentCredential(ctx, credentialID string, now time.Time) error
//	func (s *Store) RevokeAgentCredential(ctx, agentID) (AgentCredential, error)   // 幂等；撤销后立即 401
//	func (s *Store) RevokeAgentCredentialByID(ctx, credentialID) (AgentCredential, error)
//	func (s *Store) GetAgentCredential(ctx, credentialID) (AgentCredential, error)
//	func (s *Store) ListAgentCredentials(ctx) ([]AgentCredential, error)            // 含已撤销（审计）
//	func NewAgentToken() (string, error)      // agw_agent_ + 256bit base64url
//	func HashAgentToken(token string) string  // sha256 十六进制
//	func IsAgentTokenFormat(s string) bool
//
//	// Mailbox
//	type Message struct { ID, FromAgent, ToAgent, Subject, Body, State string; CreatedAt time.Time; ReadAt *time.Time; Metadata []byte }
//	func (s *Store) CreateMessage(ctx context.Context, m Message) (Message, error)
//	func (s *Store) GetMessage(ctx context.Context, id string) (*Message, error)
//	func (s *Store) ListInbox(ctx context.Context, agentID string, unreadOnly bool, limit int) ([]Message, error)
//	func (s *Store) CountUnreadInbox(ctx context.Context, agentID string) (int, error)
//	func (s *Store) AckMessage(ctx context.Context, id string, now time.Time) (Message, error)
//
// 时间辅助：
//
//	func FormatTime(t time.Time) string              // UTC、固定宽度 RFC3339
//	func ParseTime(s string) (time.Time, error)     // 接受一般 RFC3339
//
// 常量：NotificationQueued/Scheduled/Delivered/Read/Dismissed/Expired/Cancelled、
// PriorityUrgent/High/Normal/Low、PolicyImmediate/NextBreakpoint/Batch。
//
// 错误：
//
//	ErrNotFound      记录不存在
//	ErrConflict      唯一约束冲突（Agent 凭证：该 Agent 已有有效凭证）
//	ErrUnauthorized  Agent 凭证无效（不存在 / 已撤销 / 格式不符 / 是设备 token）
package store
