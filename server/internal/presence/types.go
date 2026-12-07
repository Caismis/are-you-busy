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
