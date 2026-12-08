package notify

import (
	"context"
	"log/slog"

	"github.com/attention-gateway/client-windows/internal/protocol"
)

// 此文件放与平台无关的 notifier 实现和辅助逻辑。

// NotifierEnsurer 是可选的「提前创建通知通道」扩展。
//
// 客户端启动时就调用 Ensure，把承载气泡的隐藏消息窗口建好，
// 第一条通知到来时不必再等初始化。
type NotifierEnsurer interface {
	Ensure(ctx context.Context) error
}

// MenuNotifier 是可选的「在托盘菜单里直接投递通知」扩展。
//
// 托盘图标由 MyGo 的托盘管理（点击打开设置窗口）；菜单里的
// 「投递待发通知」条目调用 PollNow，立即拉一次 server 的决定并弹通知，
// 不必等下一个轮询周期。
type MenuNotifier interface {
	PollNow(ctx context.Context) (int, error)
}

// BacklogAware 是可选的「积压通知」扩展：托盘菜单里显示当前待投递条数。
type BacklogAware interface {
	Backlog() int
}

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
