// Package presence 是注意力网关的状态感知引擎。
//
// 输入：各设备上报的原始信号（键鼠空闲、前台应用、锁屏、麦克风/摄像头……），
// 以及用户或 Agent 主动设置的状态和专注计时器。
// 输出：统一的 UserStatus（状态 + 可打扰程度 + 置信度 + 有效期 + 预计恢复时间 + 依据）。
//
// 本包不做任何语义/LLM 判断，只做客观融合。融合结果永远不是简单的 busy true/false。
//
// # 融合规则（优先级从高到低）
//
//  1. 主动设置的状态（ExplicitState）：用户或 Agent 显式声明，直接覆盖推断结果，source=explicit。
//  2. 专注计时器（FocusTimer）：计时未结束时视为 deep_focus，estimatedFreeAt=计时结束时间。
//  3. 原始信号推断（inferred）：
//     - 任一台高权重设备占用麦克风/摄像头 → meeting（最高优先，跨设备生效）；
//     - 任一台高权重且仍有活动的设备处于全屏，且仍有设备在场 → deep_focus（保守原则：宁可少打扰）；
//     - 否则以"最活跃的在场设备"为主设备，采用其状态。
//  4. 无有效信号：state=idle、confidence≈0.05、validUntil=now+60s，明确告知状态未知。
//
// # 新鲜度
//
// 信号年龄 ≤ FreshWindow（默认 90s）权重 1.0；到 StaleWindow（默认 10min）线性衰减到 0.2；
// 更旧则忽略。置信度同时考虑新鲜度、设备覆盖数、设备间一致性。
//
// # 导出的类型与函数
//
//	type State string                     // deep_focus / working / idle / away / meeting / sleeping
//	type Source string                    // inferred / explicit
//	func (s State) Valid() bool
//	func (s State) DefaultInterruptibility() float64
//
//	type SignalData struct { ScreenLocked, Fullscreen, InputActive, MicInUse, CameraInUse *bool;
//	                         IdleSeconds *int; ForegroundApp, ForegroundCategory string }
//	func ParseSignalData(raw []byte) (SignalData, error)
//	type Observation struct { DeviceID, Platform string; ObservedAt time.Time; Signal SignalData; ParseErr string }
//	type ExplicitState struct { State State; Interruptibility float64; Note, By string; Until *time.Time; SetAt time.Time }
//	type FocusTimer struct { ID, Label string; StartedAt, ExpectedEndAt time.Time }
//
//	type UserStatus struct { State State; Interruptibility, Confidence float64;
//	                         ValidUntil time.Time; EstimatedFreeAt *time.Time;
//	                         Reasons []string; Source Source; ComputedAt time.Time }
//	func (u UserStatus) Busy() bool      // 可打扰程度 < 0.35
//
//	type Config struct { FreshWindow, StaleWindow time.Duration; SleepStartHour, SleepEndHour int;
//	                     Location *time.Location; MeetingEstimate, FocusEstimate time.Duration }
//	func DefaultConfig() Config
//
//	type Input struct { Now time.Time; Observations []Observation; Explicit *ExplicitState; Focus *FocusTimer }
//	type Engine struct{ ... }
//	func NewEngine(cfg Config) *Engine
//	func (e *Engine) Config() Config
//	func (e *Engine) Fuse(in Input) UserStatus
//	func (e *Engine) Explain(in Input) FusionExplanation // 同一次计算的逐设备贡献解释
//
//	type ContributionReason string // primary_state/meeting_override/focus_override/...
//	type DeviceContribution struct { DeviceID string; ObservedAt time.Time; Weight float64;
//	                                 InferredState State; ContributionReason ContributionReason }
//	type FusionExplanation struct { Status UserStatus; DeviceContributions []DeviceContribution }
//
//	type SnapshotSource interface { Observations(ctx) ([]Observation, error);
//	                                ExplicitState(ctx) (*ExplicitState, error);
//	                                FocusTimer(ctx) (*FocusTimer, error) }
//	type SnapshotSink interface { SaveStatus(ctx context.Context, st UserStatus) error }
//	type Service struct{ ... }
//	func NewService(src SnapshotSource, cfg Config) *Service
//	func (s *Service) WithSink(sink SnapshotSink) *Service
//	func (s *Service) WithClock(now func() time.Time) *Service
//	func (s *Service) Engine() *Engine
//	func (s *Service) Status(ctx context.Context) (UserStatus, error)
//	func (s *Service) StatusReadOnly(ctx context.Context) (UserStatus, error)
//	func (s *Service) ExplanationReadOnly(ctx context.Context) (FusionExplanation, error)
//	func (s *Service) ComputeAt(ctx context.Context, now time.Time) (UserStatus, error)
//	func (s *Service) ComputeReadOnlyAt(ctx context.Context, now time.Time) (UserStatus, error)
//	func (s *Service) Observations(ctx context.Context) ([]Observation, error) // 供 breakpoint 使用
//
//	type StoreSource struct{ St *store.Store }   // store → presence 的适配器
//	                                                （实现 Observations / ExplicitState / FocusTimer）
//	type StoreSink struct{ St *store.Store }     // presence → store 的状态快照落库（SaveStatus）
package presence
