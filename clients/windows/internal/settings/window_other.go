//go:build !windows

package settings

import "context"

// InitDPI 在非 Windows 平台是空操作。
func InitDPI() error { return ErrUnsupported }

// Window 是设置窗口的非 Windows 占位实现，保证 main 在 Linux 上也能编译。
type Window struct{}

// NewWindow 在非 Windows 平台直接返回「不支持」，调用方应退回命令行模式。
func NewWindow(opts WindowOptions) (*Window, error) { return nil, ErrUnsupported }

// Start 返回不支持。
func (w *Window) Start(ctx context.Context) error { return ErrUnsupported }

// Show 无窗口可显示。
func (w *Window) Show() {}

// Close 无资源可释放。
func (w *Window) Close() error { return nil }
