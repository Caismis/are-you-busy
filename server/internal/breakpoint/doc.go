// Package breakpoint 负责识别"自然间歇"（breakpoint），并据此决定排队通知何时投递。
//
// # 什么算自然间歇
//
//   - 解锁（unlock）：设备从锁屏变为解锁，用户刚回到电脑前，是最佳的打断时机；
//   - 前台应用切换（app_switch）：从一个应用切到另一个应用，说明当前任务告一段落；
//   - 键鼠空闲（input_idle）：空闲超过 InputIdleSeconds（默认 90s）但未到离开阈值，
//     通常是在阅读、思考或看视频，适合轻量打断；
//   - 专注结束（focus_end）：从 deep_focus 状态退出（全屏退出、专注计时器结束）；
//   - 状态空闲（status_idle）：融合状态本身为 idle。
//
// 强间歇（解锁、专注结束）会保持 HoldFor（默认 2 分钟）的窗口，
// 避免客户端轮询间隔错过短暂的解锁瞬间。
//
// 通话中（meeting）、睡眠中（sleeping）、离开（away）、深度专注（deep_focus）时窗口关闭；
// 但 urgent 优先级通知仍可投递；睡眠期间连 urgent 也不打扰（由 Scheduler 的门控决定）。
//
// # 导出的类型与函数
//
//	type Kind string                      // unlock / app_switch / input_idle / focus_end / status_idle
//	type Window struct { Open bool; Quality float64; Kinds []Kind; Reasons []string;
//	                     At time.Time; NextEstimate *time.Time }
//	type Config struct { InputIdleSeconds, AwayIdleSeconds float64; SignalMaxAge,
//	                     PreviousMaxAge, HoldFor, BatchMaxWait time.Duration;
//	                     UnlockQuality, AppSwitchQuality, InputIdleQuality,
//	                     FocusEndQuality, IdleStatusQuality, OpenQuality float64;
//	                     PollInterval, RetentionSignals, PruneInterval time.Duration }
//	func DefaultConfig() Config
//
//	type Detector struct{ ... }
//	func NewDetector(cfg Config) *Detector
//	func (d *Detector) Evaluate(now time.Time, observations []presence.Observation,
//	                            status presence.UserStatus) Window
//	func (d *Detector) Config() Config
//
// 常量 Kind：KindUnlock / KindAppSwitch / KindInputIdle / KindFocusEnd / KindStatusIdle
//
//	type Snapshot struct { At time.Time; Status presence.UserStatus; Window Window;
//	                       Observations []presence.Observation }
//	type PullResult struct { Status presence.UserStatus; Window Window;
//	                         Notifications []store.Notification; NextPollAfter time.Duration }
//
//	type Scheduler struct{ ... }
//	func New(st *store.Store, ps *presence.Service, ns *notify.Service, cfg Config) *Scheduler
//	func (s *Scheduler) WithClock(now func() time.Time) *Scheduler
//	func (s *Scheduler) Evaluate(ctx context.Context, now time.Time) (Snapshot, error)
//	func (s *Scheduler) Preview(ctx context.Context, now time.Time) (PullResult, error) // 只读，不领取通知也不写快照
//	func (s *Scheduler) Pull(ctx context.Context, deviceID string, limit int) (PullResult, error)
//	func (s *Scheduler) PullAt(ctx context.Context, deviceID string, limit int, now time.Time) (PullResult, error)
//	func (s *Scheduler) Tick(ctx context.Context, now time.Time) (Snapshot, error)
//	func (s *Scheduler) Run(ctx context.Context, interval time.Duration)
//	func (s *Scheduler) Detector() *Detector
//	func (s *Scheduler) Config() Config
//
// 门控规则（priority × deliveryPolicy）：
//
//	urgent  除睡眠外始终投递（可打断专注和通话；睡眠期间也不打扰）
//	high    immediate 时睡眠/会议除外立即投递；next_breakpoint 要求窗口质量 ≥ 0.35 或 interruptibility ≥ 0.55
//	normal  immediate 时睡眠/会议除外立即投递；next_breakpoint 要求窗口质量 ≥ 0.55
//	low     immediate 要求窗口质量 ≥ 0.35；next_breakpoint 要求窗口质量 ≥ 0.75 或已等待 BatchMaxWait，
//	        但等待兜底不能在会议/专注/离开/睡眠期间投递
//	batch   非 urgent 优先级统一要求窗口质量 ≥ 0.75 或已等待 BatchMaxWait，但不能在会议/专注/离开/睡眠期间兜底投递；urgent 仍按 urgent 处理
package breakpoint
