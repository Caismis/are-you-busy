package presence

import (
	"encoding/json"
	"fmt"
	"time"
)

// State 是融合后的用户状态。
type State string

const (
	StateDeepFocus State = "deep_focus"
	StateWorking   State = "working"
	StateIdle      State = "idle"
	StateAway      State = "away"
	StateMeeting   State = "meeting"
	StateSleeping  State = "sleeping"
)

// Valid 报告状态是否在架构约定的六个取值内。
func (s State) Valid() bool {
	switch s {
	case StateDeepFocus, StateWorking, StateIdle, StateAway, StateMeeting, StateSleeping:
		return true
	}
	return false
}

// DefaultInterruptibility 返回该状态的默认可打扰程度（0.0~1.0）。
func (s State) DefaultInterruptibility() float64 {
	switch s {
	case StateDeepFocus:
		return 0.08
	case StateWorking:
		return 0.35
	case StateIdle:
		return 0.8
	case StateAway:
		return 0.05
	case StateMeeting:
		return 0.04
	case StateSleeping:
		return 0.02
	}
	return 0.4
}

// Source 表示状态的来源。
type Source string

const (
	SourceInferred Source = "inferred" // 由信号推断
	SourceExplicit Source = "explicit" // 用户或 Agent 主动设置
)

// SignalData 是一台设备上报的原始观测。nil 指针表示该字段未上报（未知）。
type SignalData struct {
	ScreenLocked       *bool  `json:"screenLocked,omitempty"`
	Fullscreen         *bool  `json:"fullscreen,omitempty"`
	IdleSeconds        *int   `json:"idleSeconds,omitempty"`
	InputActive        *bool  `json:"inputActive,omitempty"`
	ForegroundApp      string `json:"foregroundApp,omitempty"`
	ForegroundCategory string `json:"foregroundCategory,omitempty"` // work / communication / entertainment / other
	MicInUse           *bool  `json:"micInUse,omitempty"`
	CameraInUse        *bool  `json:"cameraInUse,omitempty"`
}

// Observation 是一次设备观测，关联了设备与观测时间。
type Observation struct {
	DeviceID   string
	Platform   string
	ObservedAt time.Time
	Signal     SignalData
	ParseErr   string // 信号 JSON 解析失败时的原因；此类观测会被忽略并写入 reasons
}

// ParseSignalData 解析客户端上报的 signals JSON 对象。
func ParseSignalData(raw []byte) (SignalData, error) {
	var s SignalData
	if len(raw) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return SignalData{}, fmt.Errorf("presence: parse signals: %w", err)
	}
	return s, nil
}

// ExplicitState 是用户或 Agent 主动设置的状态。
type ExplicitState struct {
	State            State
	Interruptibility float64
	Note             string
	By               string // 设置者：user 或 agent 标识
	Until            *time.Time
	SetAt            time.Time
}

// FocusTimer 是进行中的专注计时器。
type FocusTimer struct {
	ID            string
	Label         string
	StartedAt     time.Time
	ExpectedEndAt time.Time
}

// UserStatus 是融合后的统一用户状态，也是对外 API 的核心返回结构。
type UserStatus struct {
	State            State      `json:"state"`
	Interruptibility float64    `json:"interruptibility"`
	Confidence       float64    `json:"confidence"`
	ValidUntil       time.Time  `json:"validUntil"`
	EstimatedFreeAt  *time.Time `json:"estimatedFreeAt"`
	Reasons          []string   `json:"reasons"`
	Source           Source     `json:"source"`
	ComputedAt       time.Time  `json:"computedAt"`
}

// ContributionReason 是设备信号在**信号推断层**中的机器可读角色。
// 主动状态或专注计时器覆盖最终状态时，这些字段仍描述实时信号原本如何参与推断；
// 调用方应结合 UserStatus.Source 判断最终结论是否被显式覆盖。
type ContributionReason string

const (
	// ContributionPrimaryState：该设备被选为最活跃的在场设备，最终推断状态来自它。
	ContributionPrimaryState ContributionReason = "primary_state"
	// ContributionMeetingOverride：该设备的高权重音视频占用信号触发跨设备会议覆盖。
	ContributionMeetingOverride ContributionReason = "meeting_override"
	// ContributionFocusOverride：该设备的高权重全屏专注信号触发保守专注覆盖。
	ContributionFocusOverride ContributionReason = "focus_override"
	// ContributionSleepingFallback：没有任何在场设备时，该设备的睡眠信号成为兜底结论。
	ContributionSleepingFallback ContributionReason = "sleeping_fallback"
	// ContributionAbsenceEvidence：该设备没有直接决定状态，但作为「用户不在场」的证据参与 away 判断。
	ContributionAbsenceEvidence ContributionReason = "absence_evidence"
	// ContributionSupportingSignal：该设备参与了置信度/一致性计算，但没有决定最终状态。
	ContributionSupportingSignal ContributionReason = "supporting_signal"
	// ContributionStaleSignal：信号超过 StaleWindow，未参与本次推断。
	ContributionStaleSignal ContributionReason = "stale_signal"
	// ContributionInvalidSignal：信号解析失败，未参与本次推断。
	ContributionInvalidSignal ContributionReason = "invalid_signal"
)

// DeviceContribution 解释一台设备在信号推断中的真实作用。
// Weight 是 presence 引擎实际使用的新鲜度权重（0~1）；过期或解析失败的信号为 0。
// 它不是归一化百分比：presence 不是多台设备投票平均，而是按覆盖规则选择主证据。
type DeviceContribution struct {
	DeviceID           string             `json:"deviceId"`
	ObservedAt         time.Time          `json:"observedAt"`
	Weight             float64            `json:"weight"`
	InferredState      State              `json:"inferredState,omitempty"`
	ContributionReason ContributionReason `json:"contributionReason"`
}

// FusionExplanation 是一次融合结果及其逐设备解释。
type FusionExplanation struct {
	Status              UserStatus
	DeviceContributions []DeviceContribution
}

// Busy 是给 Agent 的便捷判断：可打扰程度低于 0.35 视为忙。
func (u UserStatus) Busy() bool { return u.Interruptibility < 0.35 }

// Input 是一次融合计算的完整输入。
type Input struct {
	Now          time.Time
	Observations []Observation
	Explicit     *ExplicitState
	Focus        *FocusTimer
}

// Config 调优参数。零值字段会被替换为默认值。
type Config struct {
	FreshWindow     time.Duration // 信号完全可信的年龄上限
	StaleWindow     time.Duration // 信号彻底失效的年龄
	SleepStartHour  int           // 睡眠时段开始（本地时间，含）
	SleepEndHour    int           // 睡眠时段结束（本地时间，不含）
	Location        *time.Location
	MeetingEstimate time.Duration // 通话中预计恢复时间的粗略估计
	FocusEstimate   time.Duration // 全屏专注预计剩余时间的粗略估计
}

// DefaultConfig 返回合理的默认参数。
func DefaultConfig() Config {
	return Config{
		FreshWindow:     90 * time.Second,
		StaleWindow:     10 * time.Minute,
		SleepStartHour:  23,
		SleepEndHour:    7,
		Location:        time.Local,
		MeetingEstimate: 15 * time.Minute,
		FocusEstimate:   20 * time.Minute,
	}
}

func (c Config) normalized() Config {
	d := DefaultConfig()
	if c.FreshWindow <= 0 {
		c.FreshWindow = d.FreshWindow
	}
	if c.StaleWindow <= c.FreshWindow {
		c.StaleWindow = c.FreshWindow + d.StaleWindow
	}
	if c.SleepStartHour < 0 || c.SleepStartHour > 23 {
		c.SleepStartHour = d.SleepStartHour
	}
	if c.SleepEndHour < 0 || c.SleepEndHour > 23 {
		c.SleepEndHour = d.SleepEndHour
	}
	if c.Location == nil {
		c.Location = d.Location
	}
	if c.MeetingEstimate <= 0 {
		c.MeetingEstimate = d.MeetingEstimate
	}
	if c.FocusEstimate <= 0 {
		c.FocusEstimate = d.FocusEstimate
	}
	return c
}
