//go:build windows

package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/attention-gateway/client-windows/internal/protocol"
	"golang.org/x/sys/windows"
)

// 托盘气泡通知实现。
//
// 为什么用 Shell_NotifyIcon 而不是 WinRT ToastNotification：
//   - 纯 Win32 调用，无需 COM/WinRT 初始化，二进制里没有额外运行时依赖；
//   - Windows 10/11 会把气泡通知显示成标准系统通知并进入通知中心；
//   - 能拿到 NIN_BALLOONUSERCLICK，用于回传「用户点击了」。
//
// 局限：气泡一次只显示一条，后一条会替换前一条；不支持按钮/输入框。
// 通知内容（深度交互）由 server 侧的 MCP 工具承担，客户端只需要把人叫过来。
// 如果将来需要完整的 Toast 能力，实现同样的 Notifier 接口替换即可。

var (
	modUser32N   = windows.NewLazySystemDLL("user32.dll")
	modShell32N  = windows.NewLazySystemDLL("shell32.dll")
	modKernel32N = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW = modUser32N.NewProc("RegisterClassExW")
	procCreateWindowExW  = modUser32N.NewProc("CreateWindowExW")
	procDefWindowProcW   = modUser32N.NewProc("DefWindowProcW")
	procGetMessageW      = modUser32N.NewProc("GetMessageW")
	procTranslateMessage = modUser32N.NewProc("TranslateMessage")
	procDispatchMessageW = modUser32N.NewProc("DispatchMessageW")
	procPostMessageW     = modUser32N.NewProc("PostMessageW")
	procPostQuitMessage  = modUser32N.NewProc("PostQuitMessage")
	procDestroyWindow    = modUser32N.NewProc("DestroyWindow")
	procLoadIconW        = modUser32N.NewProc("LoadIconW")
	procGetModuleHandleW = modKernel32N.NewProc("GetModuleHandleW")
	procShellNotifyIconW = modShell32N.NewProc("Shell_NotifyIconW")
)

const (
	wmClose   = 0x0010
	wmDestroy = 0x0002

	// Shell_NotifyIcon 动作。
	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	// NOTIFYICONDATA.uFlags。
	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010

	// NOTIFYICONDATA.dwInfoFlags。
	niifInfo    = 0x00000001
	niifWarning = 0x00000002
	niifError   = 0x00000003

	// 托盘交互事件码（回调消息的 lParam 低 16 位有效）。
	ninBalloonUserClick = 0x0405
	wmLButtonUp         = 0x0202
	wmRButtonUp         = 0x0205

	// 默认应用图标资源 IDI_APPLICATION。
	idiApplication = 32512

	// 气泡显示时长（毫秒），NOTIFYICONDATA 的 uTimeout 联合字段。
	balloonTimeout = 10000
)

// notifyIconData 对应 NOTIFYICONDATAW。
//
// 字段顺序必须和 Win32 结构一致，cbSize 由 unsafe.Sizeof 计算。
// x64 下大小为 976 字节（与 SDK 头文件一致）。
type notifyIconData struct {
	CbSize           uint32
	HWnd             windows.HWND
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            windows.Handle
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32 // union { uTimeout; uVersion }
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     windows.Handle
}

// wndClassEx 对应 WNDCLASSEXW。
type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     windows.Handle
	HIcon         windows.Handle
	HCursor       windows.Handle
	HbrBackground windows.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       windows.Handle
}

type pointW struct {
	X int32
	Y int32
}

// msgW 对应 MSG。
type msgW struct {
	Hwnd    windows.HWND
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      pointW
	Private uint32
}

// 编译期断言：托盘实现同时满足三个可选能力接口。
var (
	_ Notifier        = (*TrayNotifier)(nil)
	_ TrayAware       = (*TrayNotifier)(nil)
	_ TrayClickAware  = (*TrayNotifier)(nil)
	_ ActivationAware = (*TrayNotifier)(nil)
)

// TrayNotifier 是 Windows 托盘气泡通知实现。
type TrayNotifier struct {
	logger *slog.Logger

	initOnce  sync.Once
	ready     chan struct{}
	done      chan struct{}
	initErr   error
	hwnd      windows.HWND
	callback  uintptr
	className string
	icon      windows.Handle
	iconData  notifyIconData

	mu        sync.Mutex
	currentID string
	closed    bool
	activated func(string)
	trayClick func()
	closeOnce sync.Once
}

// NewPlatformNotifier 返回 Windows 平台的通知实现。
func NewPlatformNotifier(logger *slog.Logger) Notifier {
	if logger == nil {
		logger = slog.Default()
	}
	return &TrayNotifier{
		logger:    logger.With("component", "notifier"),
		ready:     make(chan struct{}),
		done:      make(chan struct{}),
		className: fmt.Sprintf("AGWToastSink%d", os.Getpid()),
	}
}

// SetOnActivate 注册「用户点击通知」回调。
func (t *TrayNotifier) SetOnActivate(fn func(notificationID string)) {
	t.mu.Lock()
	t.activated = fn
	t.mu.Unlock()
}

// Ensure 提前创建隐藏窗口和托盘图标，不依赖第一条通知。
func (t *TrayNotifier) Ensure(ctx context.Context) error {
	return t.ensure(ctx)
}

// SetOnTrayClick 注册「用户点击托盘图标」回调（左键或右键）。
//
// 回调在独立 goroutine 里执行：窗口线程需要自己跑消息循环，
// 不能在托盘线程里直接创建/激活设置窗口。
func (t *TrayNotifier) SetOnTrayClick(fn func()) {
	t.mu.Lock()
	t.trayClick = fn
	t.mu.Unlock()
}

// Show 弹出一条托盘气泡通知。
func (t *TrayNotifier) Show(ctx context.Context, n protocol.Notification) error {
	if err := t.ensure(ctx); err != nil {
		return err
	}
	title, body := n.DisplayText()

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return errors.New("notify: notifier is closed")
	}
	if t.hwnd == 0 {
		return errors.New("notify: tray icon is not initialized")
	}

	data := t.iconData
	data.UFlags = nifInfo | nifTip | nifIcon | nifMessage
	data.UVersion = balloonTimeout
	data.DwInfoFlags = uint32(infoFlag(n.Priority))
	copyWide(data.SzInfoTitle[:], title)
	copyWide(data.SzInfo[:], body)

	t.currentID = n.ID
	if ok, _, callErr := procShellNotifyIconW.Call(
		uintptr(nimModify), uintptr(unsafe.Pointer(&data))); ok == 0 {
		return fmt.Errorf("notify: Shell_NotifyIcon(NIM_MODIFY): %w", lastWinError(callErr))
	}
	// 保存带标题/正文的副本，下次 NIM_MODIFY 可以复用固定字段。
	t.iconData = data
	return nil
}

// Close 移除托盘图标并退出消息循环。
func (t *TrayNotifier) Close() error {
	t.closeOnce.Do(func() {
		t.mu.Lock()
		t.closed = true
		hwnd := t.hwnd
		t.mu.Unlock()
		if hwnd == 0 {
			return
		}
		procPostMessageW.Call(uintptr(hwnd), wmClose, 0, 0)
		select {
		case <-t.done:
		case <-time.After(3 * time.Second):
			t.logger.Warn("notifier close timed out")
		}
	})
	return nil
}

// ensure 惰性启动消息循环线程。
func (t *TrayNotifier) ensure(ctx context.Context) error {
	t.initOnce.Do(func() {
		go t.run()
	})
	select {
	case <-t.ready:
		return t.initErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *TrayNotifier) run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.done)

	if err := t.createWindow(); err != nil {
		t.initErr = err
		close(t.ready)
		return
	}

	t.mu.Lock()
	closed := t.closed
	t.mu.Unlock()
	if closed {
		procDestroyWindow.Call(uintptr(t.hwnd))
		close(t.ready)
		return
	}

	if err := t.addIcon(); err != nil {
		t.initErr = err
		procDestroyWindow.Call(uintptr(t.hwnd))
		close(t.ready)
		return
	}
	close(t.ready)

	t.messageLoop()

	t.removeIcon()
	procDestroyWindow.Call(uintptr(t.hwnd))
}

func (t *TrayNotifier) createWindow() error {
	hInst, _, _ := procGetModuleHandleW.Call(0)
	if hInst == 0 {
		return errors.New("notify: GetModuleHandle(NULL) failed")
	}
	t.callback = syscall.NewCallback(t.wndProc)

	clsName, err := windows.UTF16PtrFromString(t.className)
	if err != nil {
		return fmt.Errorf("notify: encode class name: %w", err)
	}
	cls := wndClassEx{
		CbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		LpfnWndProc:   t.callback,
		HInstance:     windows.Handle(hInst),
		LpszClassName: clsName,
	}
	if r, _, callErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&cls))); r == 0 {
		return fmt.Errorf("notify: RegisterClassEx: %w", lastWinError(callErr))
	}

	const wsOverlapped = 0x00000000
	hwnd, _, callErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		0,
		wsOverlapped,
		0, 0, 0, 0,
		0, 0,
		hInst,
		0,
	)
	runtime.KeepAlive(cls)
	runtime.KeepAlive(clsName)
	if hwnd == 0 {
		return fmt.Errorf("notify: CreateWindowEx: %w", lastWinError(callErr))
	}
	t.mu.Lock()
	t.hwnd = windows.HWND(hwnd)
	t.mu.Unlock()
	return nil
}

func (t *TrayNotifier) addIcon() error {
	icon, _, _ := procLoadIconW.Call(0, idiApplication)
	t.mu.Lock()
	t.icon = windows.Handle(icon)
	data := notifyIconData{
		CbSize:           uint32(unsafe.Sizeof(notifyIconData{})),
		HWnd:             t.hwnd,
		UID:              1,
		UFlags:           nifMessage | nifTip,
		UCallbackMessage: wmAppNotify,
	}
	if t.icon != 0 {
		data.UFlags |= nifIcon
		data.HIcon = t.icon
	}
	copyWide(data.SzTip[:], "注意力网关")
	t.iconData = data
	t.mu.Unlock()

	if ok, _, callErr := procShellNotifyIconW.Call(
		uintptr(nimAdd), uintptr(unsafe.Pointer(&data))); ok == 0 {
		return fmt.Errorf("notify: Shell_NotifyIcon(NIM_ADD): %w", lastWinError(callErr))
	}
	return nil
}

func (t *TrayNotifier) removeIcon() {
	t.mu.Lock()
	data := t.iconData
	t.mu.Unlock()
	if data.CbSize == 0 {
		return
	}
	procShellNotifyIconW.Call(uintptr(nimDelete), uintptr(unsafe.Pointer(&data)))
}

func (t *TrayNotifier) messageLoop() {
	var msg msgW
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

// wmAppNotify 是托盘图标的回调消息号。
const wmAppNotify = 0x0400 + 1 // WM_USER + 1

func (t *TrayNotifier) wndProc(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmAppNotify:
		switch uint32(lparam) & 0xFFFF {
		case ninBalloonUserClick:
			t.mu.Lock()
			id := t.currentID
			cb := t.activated
			t.mu.Unlock()
			if cb != nil && id != "" {
				go cb(id)
			}
		case wmLButtonUp, wmRButtonUp:
			t.mu.Lock()
			click := t.trayClick
			t.mu.Unlock()
			if click != nil {
				go click()
			}
		}
		return 0
	case wmClose:
		t.removeIcon()
		t.mu.Lock()
		t.hwnd = 0
		t.mu.Unlock()
		procPostQuitMessage.Call(0)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wparam, lparam)
	return r
}

// infoFlag 把优先级映射成气泡图标。
func infoFlag(priority string) int {
	switch priorityLevel(priority) {
	case 3:
		return niifError
	case 2:
		return niifWarning
	default:
		return niifInfo
	}
}

func lastWinError(err error) error {
	if err == nil || err == windows.ERROR_SUCCESS {
		return errors.New("unknown Windows error")
	}
	return err
}
