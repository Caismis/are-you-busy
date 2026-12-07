//go:build !windows

package notify

import "log/slog"

// NewPlatformNotifier 在非 Windows 平台退化为只写日志。
func NewPlatformNotifier(logger *slog.Logger) Notifier {
	return NewLogNotifier(logger)
}
