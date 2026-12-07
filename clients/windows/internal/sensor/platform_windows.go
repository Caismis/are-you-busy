//go:build windows

package sensor

import (
	"context"
	"time"
)

// winPlatform 是真实的 Windows 信号源集合。
type winPlatform struct{}

// NewPlatform 构造 Windows 信号源集合。
//
// 所有采集都是「按需调用」，不注册全局钩子、不启动后台线程，
// 因此构造本身没有副作用，也不会失败。
func NewPlatform() (Platform, error) {
	return winPlatform{}, nil
}

func (winPlatform) Idle() (time.Duration, error)    { return win32IdleSensor{}.Idle() }
func (winPlatform) Foreground() (Foreground, error) { return win32ForegroundSensor{}.Foreground() }
func (winPlatform) Locked() (bool, error)           { return desktopLockSensor{}.Locked() }
func (winPlatform) Fullscreen() (bool, error)       { return win32FullscreenSensor{}.Fullscreen() }
func (winPlatform) InUse() (MediaUsage, error)      { return win32MediaSensor{}.InUse() }
func (winPlatform) Close() error                    { return nil }

// SampleOnce 采集一次，供命令行自检（agw-agent -probe）使用。
func SampleOnce(ctx context.Context) (Snapshot, error) {
	p, err := NewPlatform()
	if err != nil {
		return Snapshot{}, err
	}
	defer p.Close()
	return New(p).Sample(ctx)
}

var _ Platform = winPlatform{}
