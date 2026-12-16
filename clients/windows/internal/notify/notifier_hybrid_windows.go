//go:build windows

package notify

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/attention-gateway/client-windows/internal/protocol"
)

// mygoReadyWait 是第一条通知等待原生 UI 事件循环就绪的上限。
// 正常 GUI 启动只有几十到几百毫秒；-no-gui 或 UI 初始化失败时超过这个
// 时间就退回独立 Win32 通知器，而不是让投递 worker 永远卡住。
const mygoReadyWait = 2 * time.Second

// HybridNotifier 是 Windows 生产通知器。
//
// GUI 可用时用 mygo.Notification：MyGo 会把气泡挂到第一个永久托盘图标上，
// 因此运行中只有「状态托盘」一个 attention-gateway 图标。GUI 不可用（-no-gui
// 或事件循环启动失败）时才创建 TrayNotifier 作为后备；那个后备必须自带一个
// NotifyIcon，否则 Win32 气泡没有可依附的图标。
type HybridNotifier struct {
	logger *slog.Logger

	mu        sync.Mutex
	activated func(string)
	fallback  *TrayNotifier
	closed    bool
}

// NewPlatformNotifier 返回 Windows 平台的通知实现。
func NewPlatformNotifier(logger *slog.Logger) Notifier {
	if logger == nil {
		logger = slog.Default()
	}
	return &HybridNotifier{logger: logger.With("component", "notifier")}
}

// Ensure 提前创建 Win32 托盘后备。只在无 GUI 路径调用：GUI 模式下通知
// 挂在 MyGo 托盘图标上，提前创建后备会多出第二个静态图标。
func (h *HybridNotifier) Ensure(ctx context.Context) error {
	return h.legacy().Ensure(ctx)
}

// SetOnActivate 注册「用户点击通知」回调。
func (h *HybridNotifier) SetOnActivate(fn func(notificationID string)) {
	h.mu.Lock()
	h.activated = fn
	fallback := h.fallback
	h.mu.Unlock()
	if fallback != nil {
		fallback.SetOnActivate(fn)
	}
}

// Show 弹出一条 Windows 原生通知。
func (h *HybridNotifier) Show(ctx context.Context, n protocol.Notification) error {
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return errors.New("notify: notifier is closed")
	}
	if h.useMyGo(ctx) {
		return h.showMyGo(ctx, n)
	}
	return h.legacy().Show(ctx, n)
}

// Close 释放后备通知器。MyGo 通知不持有额外进程资源；永久托盘图标由
// settings.Host 退出时 Destroy。
func (h *HybridNotifier) Close() error {
	h.mu.Lock()
	h.closed = true
	fallback := h.fallback
	h.mu.Unlock()
	if fallback != nil {
		return fallback.Close()
	}
	return nil
}

func (h *HybridNotifier) useMyGo(ctx context.Context) bool {
	h.mu.Lock()
	fallback := h.fallback
	h.mu.Unlock()
	if fallback != nil {
		return false
	}
	if mygo.App.IsReady() {
		return true
	}
	deadline := time.Now().Add(mygoReadyWait)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(25 * time.Millisecond):
		}
		if mygo.App.IsReady() {
			return true
		}
	}
	return false
}

func (h *HybridNotifier) legacy() *TrayNotifier {
	h.mu.Lock()
	if h.fallback == nil {
		h.fallback = newTrayNotifier(h.logger)
		if h.activated != nil {
			h.fallback.SetOnActivate(h.activated)
		}
	}
	fallback := h.fallback
	h.mu.Unlock()
	return fallback
}

func (h *HybridNotifier) showMyGo(ctx context.Context, n protocol.Notification) error {
	title, body := n.DisplayText()
	// mygo 内部是无省略号的静默硬切（mygo@v1.0.0-beta.6 internal/windows/tray.go:60
	// copyUTF16 纯 copy 无省略号逻辑，tray.go:508 用它填 InfoTitle/Info），
	// 所以截断必须在这一层做，与 TrayNotifier 共用同一个截断点，保证两条路径行为一致。
	title = truncateBalloon(title, balloonTitleUnits)
	body = truncateBalloon(body, balloonBodyUnits)
	note := mygo.NewNotification(mygo.NotificationOptions{
		ID:    n.ID,
		Title: title,
		Body:  body,
	})
	note.OnClick(func() {
		// MyGo 在 UI 线程派发点击；ACK 是网络请求，不能卡住托盘/窗口消息循环。
		go h.activate(n.ID)
	})
	return note.ShowContext(ctx)
}

func (h *HybridNotifier) activate(id string) {
	h.mu.Lock()
	cb := h.activated
	h.mu.Unlock()
	if cb != nil && id != "" {
		cb(id)
	}
}
