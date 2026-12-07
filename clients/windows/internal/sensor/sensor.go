// Package sensor 定义 Windows 本机活动信号的采集接口与聚合逻辑。
//
// 设计要点：
//   - 每个信号源是一个窄接口，Windows 实现放在 *_windows.go 里；
//   - 聚合逻辑不依赖任何 Win32 API，可以在 Linux 上用 mock 跑单元测试；
//   - 采集必须轻量：单次采样只做几次 Win32 调用 + 一次注册表遍历，
//     没有后台钩子（不装 WH_KEYBOARD_LL），没有常驻线程。
package sensor

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/attention-gateway/client-windows/internal/category"
	"github.com/attention-gateway/client-windows/internal/protocol"
)

// ErrUnsupported 表示当前平台没有系统级信号采集实现。
var ErrUnsupported = errors.New("sensor: platform signals are only implemented on Windows")

// Snapshot 是一次采样的结果（尚未序列化）。
type Snapshot struct {
	ObservedAt         time.Time
	ScreenLocked       bool
	Fullscreen         bool
	IdleSeconds        int
	InputActive        bool
	ForegroundApp      string
	ForegroundTitle    string
	ForegroundCategory string
	MicInUse           bool
	CameraInUse        bool
}

// Payload 把快照转换成上报用的原始信号。
func (s Snapshot) Payload() protocol.SignalPayload {
	return protocol.SignalPayload{
		ScreenLocked:       s.ScreenLocked,
		Fullscreen:         s.Fullscreen,
		IdleSeconds:        s.IdleSeconds,
		InputActive:        s.InputActive,
		ForegroundApp:      s.ForegroundApp,
		ForegroundCategory: s.ForegroundCategory,
		MicInUse:           s.MicInUse,
		CameraInUse:        s.CameraInUse,
	}
}

// Foreground 是前台窗口信息。
type Foreground struct {
	ProcessName string // 可执行文件名，如 Code.exe
	Title       string // 窗口标题（可能为空）
	PID         uint32
}

// MediaUsage 是麦克风 / 摄像头占用情况。
type MediaUsage struct {
	Mic    bool
	Camera bool
}

// IdleSensor 返回距最后一次键鼠输入的时长（GetLastInputInfo）。
type IdleSensor interface {
	Idle() (time.Duration, error)
}

// ForegroundSensor 返回前台窗口。
type ForegroundSensor interface {
	Foreground() (Foreground, error)
}

// LockSensor 返回会话是否锁屏。
type LockSensor interface {
	Locked() (bool, error)
}

// FullscreenSensor 返回前台窗口是否全屏。
type FullscreenSensor interface {
	Fullscreen() (bool, error)
}

// MediaSensor 返回麦克风 / 摄像头占用情况。
type MediaSensor interface {
	InUse() (MediaUsage, error)
}

// Platform 是本机全部信号源的集合。
type Platform interface {
	IdleSensor
	ForegroundSensor
	LockSensor
	FullscreenSensor
	MediaSensor
	Close() error
}

// Collector 把多个信号源聚合成一个 Snapshot。
type Collector struct {
	platform          Platform
	inputActiveWindow time.Duration
	now               func() time.Time
}

// Option 自定义 Collector。
type Option func(*Collector)

// WithInputActiveWindow 设置判定「有输入」的空闲阈值（默认 5 秒）。
func WithInputActiveWindow(d time.Duration) Option {
	return func(c *Collector) {
		if d > 0 {
			c.inputActiveWindow = d
		}
	}
}

// WithClock 注入时钟（测试用）。
func WithClock(now func() time.Time) Option {
	return func(c *Collector) {
		if now != nil {
			c.now = now
		}
	}
}

// New 构造 Collector。
func New(p Platform, opts ...Option) *Collector {
	c := &Collector{
		platform:          p,
		inputActiveWindow: 5 * time.Second,
		now:               time.Now,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Sample 采集一次全部信号。
//
// 部分信号源失败不影响其余字段：返回的 error 是各失败源的 errors.Join，
// 调用方应该记日志后照常上报（宁可少一个字段，也不要整条信号丢失）。
// 失败时的默认值偏保守（例如 idle 失败时 InputActive=false），避免把「不确定」
// 上报成「用户在场」。
func (c *Collector) Sample(ctx context.Context) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{ObservedAt: c.now().UTC()}
	var errs []error

	if c.platform == nil {
		return snap, errors.New("sensor: nil platform")
	}

	if locked, err := c.platform.Locked(); err != nil {
		errs = append(errs, fmt.Errorf("sensor: lock state: %w", err))
	} else {
		snap.ScreenLocked = locked
	}

	if idle, err := c.platform.Idle(); err != nil {
		errs = append(errs, fmt.Errorf("sensor: idle: %w", err))
	} else {
		// 负值只可能来自时钟回绕/异常，既不算「有输入」也不上报负数。
		snap.InputActive = idle >= 0 && idle <= c.inputActiveWindow
		snap.IdleSeconds = int(idle / time.Second)
		if snap.IdleSeconds < 0 {
			snap.IdleSeconds = 0
		}
	}

	// 锁屏时前台窗口是锁屏界面（LogonUI.exe），没有观察价值，统一清空。
	if !snap.ScreenLocked {
		if fg, err := c.platform.Foreground(); err != nil {
			errs = append(errs, fmt.Errorf("sensor: foreground: %w", err))
		} else {
			snap.ForegroundApp = fg.ProcessName
			snap.ForegroundTitle = fg.Title
			snap.ForegroundCategory = category.Of(fg.ProcessName)
		}
		if full, err := c.platform.Fullscreen(); err != nil {
			errs = append(errs, fmt.Errorf("sensor: fullscreen: %w", err))
		} else {
			snap.Fullscreen = full
		}
	}
	if snap.ForegroundCategory == "" {
		snap.ForegroundCategory = category.Other
	}

	if usage, err := c.platform.InUse(); err != nil {
		errs = append(errs, fmt.Errorf("sensor: media: %w", err))
	} else {
		snap.MicInUse = usage.Mic
		snap.CameraInUse = usage.Camera
	}

	return snap, errors.Join(errs...)
}

// Close 释放平台资源。
func (c *Collector) Close() error {
	if c == nil || c.platform == nil {
		return nil
	}
	return c.platform.Close()
}
