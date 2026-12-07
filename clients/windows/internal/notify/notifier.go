package notify

import (
	"context"
	"log/slog"

	"github.com/attention-gateway/client-windows/internal/protocol"
)

// 此文件放与平台无关的 notifier 实现和辅助逻辑。

// TrayAware 是可选的「提前创建托盘图标」扩展。
//
// 客户端启动时就调用 Ensure，让托盘图标在第一条通知之前也存在；
// 否则用户在有通知之前根本点不到图标、也就打不开设置窗口。
type TrayAware interface {
	Ensure(ctx context.Context) error
}

// TrayClickAware 是可选的「用户点击托盘图标」回调扩展。
//
// 左键和右键都会触发：Windows 托盘图标的常规交互是左键打开主界面，
// 右键弹菜单；这里没有实现菜单，右键也直接打开设置窗口。
type TrayClickAware interface {
	SetOnTrayClick(func())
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
