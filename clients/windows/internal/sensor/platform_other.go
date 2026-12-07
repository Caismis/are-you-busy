//go:build !windows

// 非 Windows 平台只保留接口和聚合逻辑，方便在 Linux/CI 上跑单元测试。
// 真实信号采集在 *_windows.go 中实现。

package sensor

import "context"

// NewPlatform 在非 Windows 平台返回 ErrUnsupported。
func NewPlatform() (Platform, error) {
	return nil, ErrUnsupported
}

// SampleOnce 在非 Windows 平台返回 ErrUnsupported。
func SampleOnce(ctx context.Context) (Snapshot, error) {
	return Snapshot{}, ErrUnsupported
}
