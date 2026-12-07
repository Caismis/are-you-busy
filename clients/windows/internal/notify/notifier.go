package notify

import (
	"context"
	"log/slog"

	"github.com/attention-gateway/client-windows/internal/protocol"
)

// 此文件放与平台无关的 notifier 实现和辅助逻辑。

// LogNotifier 只把通知写进日志，用于非 Windows 平台和开发调试。
type LogNotifier struct {
	logger *slog.Logger
}

// NewLogNotifier 构造 LogNotifier。
func NewLogNotifier(logger *slog.Logger) *LogNotifier {
	if logger == nil {
		logger = slog.Default()
	}
	return &LogNotifier{logger: logger.With("component", "notifier")}
}

// Show 记录通知内容。
func (l *LogNotifier) Show(ctx context.Context, n protocol.Notification) error {
	title, body := n.DisplayText()
	l.logger.Info("notification (log-only)",
		"id", n.ID, "priority", n.Priority, "sourceAgent", n.SourceAgent,
		"title", title, "body", body)
	return nil
}

// Close 无资源可释放。
func (l *LogNotifier) Close() error { return nil }

// priorityInfoFlags 把通知优先级映射成视觉强调级别。
//
// 放在平台无关文件里，方便单元测试。
func priorityLevel(priority string) int {
	switch priority {
	case protocol.PriorityUrgent:
		return 3 // error 图标
	case protocol.PriorityHigh:
		return 2 // warning 图标
	default:
		return 1 // info 图标
	}
}
