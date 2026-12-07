package reporter

import (
	"fmt"
	"time"

	"github.com/attention-gateway/client-windows/internal/sensor"
)

// Policy 决定下一次采样的间隔（自适应心跳）。
//
// 原则：
//   - 用户在活动（近期有键鼠输入）时上报密一些，15~30 秒量级；
//   - 空闲越久上报越稀，降低 CPU / 电量 / 流量；
//   - 锁屏时保持中等间隔（60 秒），这样解锁能在一分钟内被发现；
//   - 全屏 / 麦克风 / 摄像头占用时用活动间隔，因为这些状态变化最有价值。
type Policy struct {
	Active   time.Duration
	Idle     time.Duration
	DeepIdle time.Duration
	// DeepIdleThreshold 是切到 DeepIdle 的空闲时长。
	DeepIdleThreshold time.Duration
	// InputActiveWindow 与 sensor.Collector 保持一致：这段时间内有输入就算活动。
	InputActiveWindow time.Duration
}

// DefaultPolicy 返回与 config.Default 对齐的默认策略。
func DefaultPolicy() Policy {
	return Policy{
		Active:            20 * time.Second,
		Idle:              60 * time.Second,
		DeepIdle:          5 * time.Minute,
		DeepIdleThreshold: 15 * time.Minute,
		InputActiveWindow: 5 * time.Second,
	}
}

// Validate 检查策略自洽。
func (p Policy) Validate() error {
	if p.Active <= 0 || p.Idle <= 0 || p.DeepIdle <= 0 {
		return fmt.Errorf("reporter: intervals must be positive")
	}
	if p.Active > p.Idle || p.Idle > p.DeepIdle {
		return fmt.Errorf("reporter: intervals must satisfy active <= idle <= deep idle")
	}
	if p.DeepIdleThreshold <= 0 {
		return fmt.Errorf("reporter: deep idle threshold must be positive")
	}
	return nil
}

// Next 根据本次采样结果返回下一次采样间隔。
func (p Policy) Next(s sensor.Snapshot) time.Duration {
	if p.Active <= 0 {
		p = DefaultPolicy()
	}
	// 锁屏：保持中等间隔，保证解锁后一分钟内能上报。
	if s.ScreenLocked {
		return p.Idle
	}
	// 全屏 / 会议中：状态变化最值得捕捉。
	if s.Fullscreen || s.MicInUse || s.CameraInUse {
		return p.Active
	}
	if s.InputActive || time.Duration(s.IdleSeconds)*time.Second <= p.InputActiveWindow {
		return p.Active
	}
	if p.DeepIdleThreshold > 0 && time.Duration(s.IdleSeconds)*time.Second >= p.DeepIdleThreshold {
		return p.DeepIdle
	}
	return p.Idle
}

// StateTransition 判断两次采样之间是否发生了值得立即上报的状态跳变。
//
// 目前 Tick 每轮都会上报，这个函数用于日志和未来的「立即补报」优化：
// 例如锁屏 / 解锁、开始 / 结束全屏、进入 / 退出会议。
func StateTransition(prev, cur sensor.Snapshot) bool {
	switch {
	case prev.ScreenLocked != cur.ScreenLocked:
		return true
	case prev.Fullscreen != cur.Fullscreen:
		return true
	case prev.MicInUse != cur.MicInUse:
		return true
	case prev.CameraInUse != cur.CameraInUse:
		return true
	case prev.ForegroundApp != cur.ForegroundApp:
		return true
	case prev.ForegroundCategory != cur.ForegroundCategory:
		return true
	}
	return false
}
