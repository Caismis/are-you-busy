//go:build windows

package settings

// 原生设置窗口：纯 Win32 手写，不依赖任何 GUI 库。
//
// 线程模型与 notify 包的托盘窗口一致：
//   - 一个 goroutine LockOSThread 后注册窗口类、创建窗口、跑 GetMessage 循环；
//   - 控件回调（WndProc）也在该线程执行，所有控件读写都只在窗口线程发生；
//   - 托盘点击等跨线程操作只 PostMessage，不直接碰控件。
//
// 验证说明：容器里只能交叉编译 + Windows 目标 vet，无法运行 GUI。
// 视觉布局、DPI 缩放、ComboBox 下拉行为、托盘点击必须在真机 Windows 上确认。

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

	"golang.org/x/sys/windows"
)

var (
	modUser32 = windows.NewLazySystemDLL("user32.dll")
	modGdi32  = windows.NewLazySystemDLL("gdi32.dll")
	modK32    = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW      = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW       = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW        = modUser32.NewProc("DefWindowProcW")
	procDestroyWindow         = modUser32.NewProc("DestroyWindow")
	procShowWindow            = modUser32.NewProc("ShowWindow")
	procIsIconic              = modUser32.NewProc("IsIconic")
	procSetForegroundWindow   = modUser32.NewProc("SetForegroundWindow")
	procGetMessageW           = modUser32.NewProc("GetMessageW")
	procTranslateMessage      = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW      = modUser32.NewProc("DispatchMessageW")
	procPostMessageW          = modUser32.NewProc("PostMessageW")
	procPostQuitMessage       = modUser32.NewProc("PostQuitMessage")
	procSendMessageW          = modUser32.NewProc("SendMessageW")
	procSetWindowTextW        = modUser32.NewProc("SetWindowTextW")
	procGetWindowTextW        = modUser32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW  = modUser32.NewProc("GetWindowTextLengthW")
	procSetFocus              = modUser32.NewProc("SetFocus")
	procEnableWindow          = modUser32.NewProc("EnableWindow")
	procSetTimer              = modUser32.NewProc("SetTimer")
	procKillTimer             = modUser32.NewProc("KillTimer")
	procIsWindowVisible       = modUser32.NewProc("IsWindowVisible")
	procLoadIconW             = modUser32.NewProc("LoadIconW")
	procLoadCursorW           = modUser32.NewProc("LoadCursorW")
	procAdjustWindowRectEx    = modUser32.NewProc("AdjustWindowRectEx")
	procSetWindowPos          = modUser32.NewProc("SetWindowPos")
	procGetSystemMetrics      = modUser32.NewProc("GetSystemMetrics")
	procSystemParametersInfoW = modUser32.NewProc("SystemParametersInfoW")
	procIsDialogMessageW      = modUser32.NewProc("IsDialogMessageW")

	procCreateFontW  = modGdi32.NewProc("CreateFontW")
	procDeleteObject = modGdi32.NewProc("DeleteObject")

	procGetModuleHandleW = modK32.NewProc("GetModuleHandleW")
)

const (
	// 窗口样式。
	wsChild        = 0x40000000
	wsVisible      = 0x10000000
	wsTabStop      = 0x00010000
	wsBorder       = 0x00800000
	wsVScroll      = 0x00200000
	wsCaption      = 0x00C00000
	wsSysMenu      = 0x00080000
	wsMinimizeBox  = 0x00020000
	wsClipChildren = 0x02000000

	// WS_EX_CONTROLPARENT：让 IsDialogMessage 在子控件之间做 Tab 导航。
	wsExControlParent = 0x00010000

	// Edit 控件样式。
	esAutoHScroll = 0x0080
	esPassword    = 0x0020

	// ComboBox / Static / Button 样式。
	cbsDropDownList = 0x0003
	ssLeft          = 0x0000
	ssNoPrefix      = 0x0080
	bsPushButton    = 0x00000000
	bsDefPushButton = 0x00000001

	// 消息。
	wmCommand = 0x0111
	wmClose   = 0x0010
	wmDestroy = 0x0002
	wmTimer   = 0x0113
	wmSetFont = 0x0030

	// 自定义消息（WM_APP 起）。
	wmAppShow     = 0x8000 + 1
	wmAppClose    = 0x8000 + 2
	wmAppTestDone = 0x8000 + 3

	// WM_COMMAND 通知码。
	bnClicked    = 0
	cbnSelChange = 1

	// ComboBox 消息。
	cbResetContent = 0x0144
	cbAddString    = 0x0143
	cbGetCurSel    = 0x0147
	cbSetCurSel    = 0x014E
	cbErr          = -1

	// ShowWindow / SetWindowPos 参数。
	swHide        = 0
	swShowNormal  = 1
	swRestore     = 9
	swpNoMove     = 0x0002
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010

	// 系统资源 ID。
	idiApplication = 32512
	idcArrow       = 32512

	// 字体参数。
	fwNormal         = 400
	defaultCharset   = 1
	cleartypeQuality = 5

	// 状态区刷新间隔（毫秒）。
	statusTimerID = 1
	statusTimerMs = 2000

	// COLOR_BTNFACE + 1，作为窗口背景刷。
	colorBtnFaceBrush = 16

	smCXScreen = 0
	smCYScreen = 1

	// SPI_GETNONCLIENTMETRICS：取系统默认界面字体（随语言/主题变化）。
	spiGetNonClientMetrics = 0x0029
)

// wndClassExW 对应 WNDCLASSEXW，字段顺序必须和 SDK 头文件一致。
type wndClassExW struct {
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

// msgW 对应 MSG。
type msgW struct {
	Hwnd     windows.HWND
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       pointW
	LPrivate uint32
}

type pointW struct {
	X int32
	Y int32
}

// logFontW 对应 LOGFONTW，字段顺序必须和 SDK 头文件一致。
type logFontW struct {
	LfHeight         int32
	LfWidth          int32
	LfEscapement     int32
	LfOrientation    int32
	LfWeight         int32
	LfItalic         byte
	LfUnderline      byte
	LfStrikeOut      byte
	LfCharSet        byte
	LfOutPrecision   byte
	LfClipPrecision  byte
	LfQuality        byte
	LfPitchAndFamily byte
	LfFaceName       [32]uint16
}

// nonClientMetricsW 对应 NONCLIENTMETRICSW，字段顺序必须和 SDK 头文件一致。
type nonClientMetricsW struct {
	CbSize             uint32
	IBorderWidth       int32
	IScrollWidth       int32
	IScrollHeight      int32
	ICaptionWidth      int32
	ICaptionHeight     int32
	LfCaptionFont      logFontW
	ISmCaptionWidth    int32
	ISmCaptionHeight   int32
	LfSmCaptionFont    logFontW
	IMenuWidth         int32
	IMenuHeight        int32
	LfMenuFont         logFontW
	LfStatusFont       logFontW
	LfMessageFont      logFontW
	IPaddedBorderWidth int32
}

// winRect 对应 RECT。
type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

// Window 是原生设置窗口。
type Window struct {
	logger    *slog.Logger
	ctrl      *Controller
	ui        *UI
	className string
	startOnce sync.Once
	closeOnce sync.Once
	ready     chan struct{}
	done      chan struct{}
	initErr   error
	closeErr  error

	hwnd      windows.HWND
	hInstance windows.Handle
	callback  uintptr
	font      windows.Handle
	controls  map[ControlID]windows.HWND
	layout    Layout

	mu          sync.Mutex
	pendingShow bool
	pendingTest *ConnResult
	closed      bool
}

// 编译期确认 Window 实现了窗口逻辑依赖的窄接口。
var _ Widgets = (*Window)(nil)

// NewWindow 构造设置窗口（尚未创建原生窗口，Start 时才创建）。
func NewWindow(opts WindowOptions) (*Window, error) {
	if opts.Controller == nil {
		return nil, errors.New("settings: controller is required")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Window{
		logger:    logger.With("component", "settings-window"),
		ctrl:      opts.Controller,
		className: fmt.Sprintf("AGWSettingsWindow%d", os.Getpid()),
		ready:     make(chan struct{}),
		done:      make(chan struct{}),
		controls:  make(map[ControlID]windows.HWND),
	}, nil
}

// Start 创建窗口并等待就绪；创建失败返回错误，调用方退回命令行模式。
func (w *Window) Start(ctx context.Context) error {
	w.startOnce.Do(func() { go w.run() })
	select {
	case <-w.ready:
		return w.initErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Show 把窗口显示到前台（窗口已存在时激活，不会重复创建）。
func (w *Window) Show() {
	w.mu.Lock()
	hwnd := w.hwnd
	w.pendingShow = true
	w.mu.Unlock()
	if hwnd == 0 {
		// 窗口线程还没建好窗口：createWindow 完成后会检查 pendingShow。
		return
	}
	if r, _, callErr := procPostMessageW.Call(uintptr(hwnd), wmAppShow, 0, 0); r == 0 {
		w.logger.Warn("settings: PostMessage(show) failed", "error", lastWinError(callErr))
	}
}

// Close 销毁窗口并等待消息循环退出。
func (w *Window) Close() error {
	w.closeOnce.Do(func() {
		w.mu.Lock()
		hwnd := w.hwnd
		w.closed = true
		w.mu.Unlock()
		if hwnd == 0 {
			return
		}
		if r, _, callErr := procPostMessageW.Call(uintptr(hwnd), wmAppClose, 0, 0); r == 0 {
			w.closeErr = fmt.Errorf("settings: PostMessage(close): %w", lastWinError(callErr))
			return
		}
		select {
		case <-w.done:
		case <-time.After(3 * time.Second):
			w.closeErr = errors.New("settings: window did not close in time")
		}
	})
	return w.closeErr
}

func (w *Window) run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(w.done)

	if err := w.createWindow(); err != nil {
		w.initErr = err
		w.destroyPartial()
		close(w.ready)
		return
	}
	close(w.ready)
	w.messageLoop()
	w.cleanup()
}

// createWindow 注册窗口类、创建主窗口和全部子控件。
func (w *Window) createWindow() error {
	hInst, _, callErr := procGetModuleHandleW.Call(0)
	if hInst == 0 {
		return fmt.Errorf("settings: GetModuleHandle: %w", lastWinError(callErr))
	}
	w.hInstance = windows.Handle(hInst)
	w.callback = syscall.NewCallback(w.wndProc)

	clsName, err := windows.UTF16PtrFromString(w.className)
	if err != nil {
		return fmt.Errorf("settings: encode class name: %w", err)
	}

	icon, _, _ := procLoadIconW.Call(0, idiApplication) // 图标失败不致命，系统会画默认空白图标。
	cursor, _, cursorErr := procLoadCursorW.Call(0, idcArrow)
	if cursor == 0 {
		return fmt.Errorf("settings: LoadCursor: %w", lastWinError(cursorErr))
	}

	cls := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		Style:         0x0003, // CS_HREDRAW | CS_VREDRAW
		LpfnWndProc:   w.callback,
		HInstance:     w.hInstance,
		HIcon:         windows.Handle(icon),
		HCursor:       windows.Handle(cursor),
		HbrBackground: windows.Handle(colorBtnFaceBrush),
		LpszClassName: clsName,
		HIconSm:       windows.Handle(icon),
	}
	if r, _, callErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&cls))); r == 0 {
		return fmt.Errorf("settings: RegisterClassEx: %w", lastWinError(callErr))
	}

	style := uint32(wsCaption | wsSysMenu | wsMinimizeBox | wsClipChildren)
	title, err := windows.UTF16PtrFromString(T(w.ctrl.Language(), MsgTitle))
	if err != nil {
		return fmt.Errorf("settings: encode window title: %w", err)
	}
	hwnd, _, callErr := procCreateWindowExW.Call(
		wsExControlParent, uintptr(unsafe.Pointer(clsName)), uintptr(unsafe.Pointer(title)), uintptr(style),
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	runtime.KeepAlive(cls)
	runtime.KeepAlive(clsName)
	runtime.KeepAlive(title)
	if hwnd == 0 {
		return fmt.Errorf("settings: CreateWindowEx(main): %w", lastWinError(callErr))
	}
	w.mu.Lock()
	w.hwnd = windows.HWND(hwnd)
	w.mu.Unlock()

	// DPI 只能在窗口创建后查询；布局和字号都按它缩放。
	dpi := windowDPI(w.hwnd)
	w.layout = ComputeLayout(dpi)

	// 用系统默认界面字体的字体名：中文系统上通常是 Microsoft YaHei UI，
	// 英文系统上是 Segoe UI，能正确显示两种语言的窗口文案。
	// 字号固定 9pt、按 DPI 缩放，所以窗口在高分屏上大小合适且不模糊。
	faceName, err := windows.UTF16PtrFromString(uiFontFace())
	if err != nil {
		return fmt.Errorf("settings: encode font name: %w", err)
	}
	font, _, fontErr := procCreateFontW.Call(
		uintptr(fontHeight(dpi)), // cHeight：负值表示字符高度
		0, 0, 0,
		fwNormal,
		0, 0, 0,
		defaultCharset,
		0, 0,
		cleartypeQuality,
		0,
		uintptr(unsafe.Pointer(faceName)),
	)
	runtime.KeepAlive(faceName)
	if font == 0 {
		return fmt.Errorf("settings: CreateFont: %w", lastWinError(fontErr))
	}
	w.font = windows.Handle(font)

	if err := w.createControls(); err != nil {
		return err
	}

	// 根据客户区目标尺寸反推带标题栏/边框的窗口尺寸，并居中到主屏。
	wr := winRect{Left: 0, Top: 0, Right: w.layout.ClientWidth, Bottom: w.layout.ClientHeight}
	if r, _, callErr := procAdjustWindowRectEx.Call(
		uintptr(unsafe.Pointer(&wr)), uintptr(style), 0, wsExControlParent); r == 0 {
		return fmt.Errorf("settings: AdjustWindowRectEx: %w", lastWinError(callErr))
	}
	winW := wr.Right - wr.Left
	winH := wr.Bottom - wr.Top
	screenW, _, _ := procGetSystemMetrics.Call(smCXScreen)
	screenH, _, _ := procGetSystemMetrics.Call(smCYScreen)
	x := (int32(screenW) - winW) / 2
	y := (int32(screenH) - winH) / 2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if r, _, callErr := procSetWindowPos.Call(
		uintptr(w.hwnd), 0, uintptr(x), uintptr(y), uintptr(winW), uintptr(winH),
		swpNoZOrder|swpNoActivate); r == 0 {
		return fmt.Errorf("settings: SetWindowPos(size): %w", lastWinError(callErr))
	}

	if timer, _, callErr := procSetTimer.Call(uintptr(w.hwnd), statusTimerID, statusTimerMs, 0); timer == 0 {
		return fmt.Errorf("settings: SetTimer(status): %w", lastWinError(callErr))
	}

	w.ui = NewUI(w.ctrl, w)
	if err := w.ui.Init(); err != nil {
		return fmt.Errorf("settings: initialize controls: %w", err)
	}

	w.mu.Lock()
	show := w.pendingShow
	closed := w.closed
	w.mu.Unlock()
	if show && !closed {
		w.showAndFocus()
	}
	return nil
}

// createControls 创建所有子控件。顺序决定 Tab 键顺序：先是每行「标签 + 输入」，
// 然后是提示/结果/状态文本，最后是按钮。
func (w *Window) createControls() error {
	for f := Field(0); f < Field(fieldCount); f++ {
		if _, err := w.createControl("STATIC", ssLeft|ssNoPrefix, w.layout.Labels[f], f.LabelControl(), ""); err != nil {
			return err
		}
		rect := w.layout.Inputs[f]
		switch f {
		case FieldLogLevel, FieldLanguage:
			// ComboBox 的 nHeight 参数决定下拉列表高度；先按「行高 + 6 行」
			// 创建，再缩回单行高度，这样下拉列表够长又不会盖住下面的控件。
			h := rect.H + 6*w.layout.RowHeight
			hwnd, err := w.createControl("COMBOBOX",
				wsChild|wsVisible|wsTabStop|wsVScroll|cbsDropDownList, Rect{X: rect.X, Y: rect.Y, W: rect.W, H: h}, f.Control(), "")
			if err != nil {
				return err
			}
			if r, _, callErr := procSetWindowPos.Call(uintptr(hwnd), 0, 0, 0,
				uintptr(rect.W), uintptr(rect.H), swpNoMove|swpNoZOrder|swpNoActivate); r == 0 {
				return fmt.Errorf("settings: SetWindowPos(combo %d): %w", f.Control(), lastWinError(callErr))
			}
		default:
			style := uint32(wsChild | wsVisible | wsTabStop | wsBorder | esAutoHScroll)
			if f == FieldToken {
				style |= esPassword
			}
			if _, err := w.createControl("EDIT", style, rect, f.Control(), ""); err != nil {
				return err
			}
		}
	}

	statics := []struct {
		rect Rect
		id   ControlID
	}{
		{w.layout.TokenNote, ControlTokenNote},
		{w.layout.TestResult, ControlTestResult},
		{w.layout.Status, ControlStatus},
		{w.layout.Message, ControlMessage},
	}
	for _, s := range statics {
		if _, err := w.createControl("STATIC", ssLeft|ssNoPrefix, s.rect, s.id, ""); err != nil {
			return err
		}
	}

	buttons := []struct {
		id    ControlID
		style uint32
	}{
		{ControlTestButton, bsPushButton},
		{ControlDefaultsButton, bsPushButton},
		{ControlCancelButton, bsPushButton},
		// 保存是默认按钮（回车触发）。
		{ControlSaveButton, bsDefPushButton},
	}
	for _, b := range buttons {
		if _, err := w.createControl("BUTTON", wsChild|wsVisible|wsTabStop|b.style, w.layout.Buttons[b.id], b.id, ""); err != nil {
			return err
		}
	}
	return nil
}

// createControl 创建一个子控件并设置字体。
func (w *Window) createControl(class string, style uint32, rect Rect, id ControlID, text string) (windows.HWND, error) {
	cls, err := windows.UTF16PtrFromString(class)
	if err != nil {
		return 0, fmt.Errorf("settings: encode class %q: %w", class, err)
	}
	txt, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return 0, fmt.Errorf("settings: encode control text: %w", err)
	}
	hwnd, _, callErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(cls)),
		uintptr(unsafe.Pointer(txt)),
		uintptr(style),
		uintptr(rect.X), uintptr(rect.Y), uintptr(rect.W), uintptr(rect.H),
		uintptr(w.hwnd),
		uintptr(id), // 子控件的 HMENU 参数就是控件 ID
		uintptr(w.hInstance),
		0,
	)
	runtime.KeepAlive(cls)
	runtime.KeepAlive(txt)
	if hwnd == 0 {
		return 0, fmt.Errorf("settings: CreateWindowEx(%s): %w", class, lastWinError(callErr))
	}
	// WM_SETFONT 没有失败返回码；字体句柄有效即可。
	procSendMessageW.Call(hwnd, wmSetFont, uintptr(w.font), 1)
	w.controls[id] = windows.HWND(hwnd)
	return windows.HWND(hwnd), nil
}

func (w *Window) messageLoop() {
	var msg msgW
	for {
		r, _, callErr := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) == -1 {
			w.logger.Error("settings: GetMessage failed", "error", lastWinError(callErr))
			return
		}
		if r == 0 {
			return
		}
		// IsDialogMessage 提供 Tab 切换焦点、Enter 触发默认按钮等键盘导航；
		// 普通窗口不会自动获得这些行为，必须显式调用。
		if handled, _, _ := procIsDialogMessageW.Call(uintptr(w.hwnd), uintptr(unsafe.Pointer(&msg))); handled != 0 {
			continue
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

// wndProc 是窗口过程。任何 panic 都会终止进程，这里兜底记录。
func (w *Window) wndProc(hwnd uintptr, msg uint32, wparam, lparam uintptr) (ret uintptr) {
	defer func() {
		if r := recover(); r != nil {
			w.logger.Error("settings: window procedure panic", "panic", r)
			ret = 0
		}
	}()

	switch msg {
	case wmCommand:
		id := ControlID(uint16(wparam & 0xFFFF))
		code := uint16((wparam >> 16) & 0xFFFF)
		w.onCommand(id, code)
		return 0
	case wmClose:
		// 关闭窗口 = 隐藏，客户端继续在托盘运行。
		procShowWindow.Call(hwnd, swHide)
		return 0
	case wmDestroy:
		if timer, _, callErr := procKillTimer.Call(hwnd, statusTimerID); timer == 0 && callErr != nil {
			w.logger.Warn("settings: KillTimer failed", "error", callErr)
		}
		procPostQuitMessage.Call(0)
		return 0
	case wmTimer:
		if wparam == statusTimerID && w.isVisible() {
			if err := w.ui.RefreshStatus(); err != nil {
				w.logger.Warn("settings: refresh status failed", "error", err)
			}
		}
		return 0
	case wmAppShow:
		w.showAndFocus()
		return 0
	case wmAppClose:
		procDestroyWindow.Call(hwnd)
		w.mu.Lock()
		if w.hwnd == windows.HWND(hwnd) {
			w.hwnd = 0
		}
		w.mu.Unlock()
		return 0
	case wmAppTestDone:
		w.finishTest()
		return 0
	}

	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wparam, lparam)
	return r
}

func (w *Window) onCommand(id ControlID, code uint16) {
	switch {
	case id == ControlTestButton && code == bnClicked:
		w.startTest()
	case id == ControlSaveButton && code == bnClicked:
		if err := w.ui.Save(); err != nil {
			w.logger.Warn("settings: save failed", "error", err)
		}
	case id == ControlDefaultsButton && code == bnClicked:
		if err := w.ui.RestoreDefaults(); err != nil {
			w.logger.Warn("settings: restore defaults failed", "error", err)
		}
	case id == ControlCancelButton && code == bnClicked:
		if err := w.ui.Cancel(); err != nil {
			w.logger.Warn("settings: cancel failed", "error", err)
		}
		procShowWindow.Call(uintptr(w.hwnd), swHide)
	case id == FieldLanguage.Control() && code == cbnSelChange:
		if err := w.ui.HandleLanguageChange(); err != nil {
			w.logger.Warn("settings: switch language failed", "error", err)
		}
	}
}

// startTest 在 goroutine 里跑 HTTP 测试，结果通过窗口消息送回 UI 线程。
func (w *Window) startTest() {
	form, err := w.ui.BeginTest()
	if err != nil {
		w.logger.Warn("settings: test connection rejected", "error", err)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res := w.ctrl.Test(ctx, form)

		w.mu.Lock()
		w.pendingTest = &res
		hwnd := w.hwnd
		closed := w.closed
		w.mu.Unlock()
		if hwnd == 0 || closed {
			return
		}
		if r, _, callErr := procPostMessageW.Call(uintptr(hwnd), wmAppTestDone, 0, 0); r == 0 {
			// 窗口刚好被关闭：丢弃结果即可。
			w.logger.Debug("settings: window gone before test result", "error", lastWinError(callErr))
		}
	}()
}

func (w *Window) finishTest() {
	w.mu.Lock()
	res := w.pendingTest
	w.pendingTest = nil
	w.mu.Unlock()
	if res == nil {
		return
	}
	if err := w.ui.SetTestResult(*res); err != nil {
		w.logger.Warn("settings: show test result failed", "error", err)
	}
}

func (w *Window) showAndFocus() {
	if w.hwnd == 0 || w.ui == nil {
		return
	}
	// ShowWindow 的返回值是「之前是否可见」，没有错误语义；
	// 真正的失败通常来自下面的 SetForegroundWindow（前台锁），只记 debug。
	if iconic, _, _ := procIsIconic.Call(uintptr(w.hwnd)); iconic != 0 {
		procShowWindow.Call(uintptr(w.hwnd), swRestore)
	} else {
		procShowWindow.Call(uintptr(w.hwnd), swShowNormal)
	}
	if r, _, _ := procSetForegroundWindow.Call(uintptr(w.hwnd)); r == 0 {
		w.logger.Debug("settings: SetForegroundWindow was refused by the foreground lock")
	}
	if h := w.controls[FieldServer.Control()]; h != 0 {
		procSetFocus.Call(uintptr(h))
	}
	if err := w.ui.RefreshStatus(); err != nil {
		w.logger.Warn("settings: refresh status failed", "error", err)
	}
	w.mu.Lock()
	w.pendingShow = false
	w.mu.Unlock()
}

func (w *Window) isVisible() bool {
	r, _, _ := procIsWindowVisible.Call(uintptr(w.hwnd))
	return r != 0
}

// destroyPartial 清理创建到一半的窗口和字体。
func (w *Window) destroyPartial() {
	w.destroyWindow()
	w.cleanup()
}

// destroyWindow 销毁主窗口并清除句柄，避免重复 DestroyWindow。
func (w *Window) destroyWindow() {
	w.mu.Lock()
	hwnd := w.hwnd
	w.hwnd = 0
	w.mu.Unlock()
	if hwnd != 0 {
		if r, _, callErr := procDestroyWindow.Call(uintptr(hwnd)); r == 0 {
			w.logger.Debug("settings: DestroyWindow on an invalid/destroyed window", "error", lastWinError(callErr))
		}
	}
}

func (w *Window) cleanup() {
	if w.font != 0 {
		if r, _, callErr := procDeleteObject.Call(uintptr(w.font)); r == 0 {
			w.logger.Warn("settings: DeleteObject(font) failed", "error", lastWinError(callErr))
		}
		w.font = 0
	}
}

// ---- Widgets 接口实现：只在窗口线程调用 ----

// Text 读取控件文本。
func (w *Window) Text(id ControlID) (string, error) {
	h, err := w.control(id)
	if err != nil {
		return "", err
	}
	n, _, _ := procGetWindowTextLengthW.Call(uintptr(h))
	if n == 0 {
		return "", nil
	}
	buf := make([]uint16, int(n)+1)
	copied, _, callErr := procGetWindowTextW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if copied == 0 {
		return "", fmt.Errorf("settings: GetWindowText(%d): %w", id, lastWinError(callErr))
	}
	if int(copied) > len(buf) {
		copied = uintptr(len(buf))
	}
	return windows.UTF16ToString(buf[:copied]), nil
}

// SetText 设置控件文本。
func (w *Window) SetText(id ControlID, s string) error {
	h, err := w.control(id)
	if err != nil {
		return err
	}
	text, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return fmt.Errorf("settings: encode text for %d: %w", id, err)
	}
	if r, _, callErr := procSetWindowTextW.Call(uintptr(h), uintptr(unsafe.Pointer(text))); r == 0 {
		return fmt.Errorf("settings: SetWindowText(%d): %w", id, lastWinError(callErr))
	}
	return nil
}

// SetEnabled 启用/禁用控件。
//
// EnableWindow 返回的是「之前是否启用」，没有失败返回码，因此这里不判断错误。
func (w *Window) SetEnabled(id ControlID, enabled bool) error {
	h, err := w.control(id)
	if err != nil {
		return err
	}
	var flag uintptr
	if enabled {
		flag = 1
	}
	procEnableWindow.Call(uintptr(h), flag)
	return nil
}

// SelectedIndex 读取 ComboBox 当前选中项。
func (w *Window) SelectedIndex(id ControlID) (int, error) {
	h, err := w.control(id)
	if err != nil {
		return -1, err
	}
	r, _, _ := procSendMessageW.Call(uintptr(h), cbGetCurSel, 0, 0)
	if int32(r) == cbErr {
		return -1, fmt.Errorf("settings: ComboBox %d has no selection", id)
	}
	return int(int32(r)), nil
}

// SetSelectedIndex 设置 ComboBox 选中项。
func (w *Window) SetSelectedIndex(id ControlID, index int) error {
	h, err := w.control(id)
	if err != nil {
		return err
	}
	r, _, _ := procSendMessageW.Call(uintptr(h), cbSetCurSel, uintptr(index), 0)
	if int32(r) == cbErr {
		return fmt.Errorf("settings: ComboBox %d rejected index %d", id, index)
	}
	return nil
}

// SetItems 重建 ComboBox 选项。
func (w *Window) SetItems(id ControlID, items []string) error {
	h, err := w.control(id)
	if err != nil {
		return err
	}
	procSendMessageW.Call(uintptr(h), cbResetContent, 0, 0)
	for _, item := range items {
		text, err := windows.UTF16PtrFromString(item)
		if err != nil {
			return fmt.Errorf("settings: encode combo item: %w", err)
		}
		r, _, _ := procSendMessageW.Call(uintptr(h), cbAddString, 0, uintptr(unsafe.Pointer(text)))
		runtime.KeepAlive(text)
		if int32(r) == cbErr {
			return fmt.Errorf("settings: ComboBox %d rejected item %q", id, item)
		}
	}
	return nil
}

// SetTitle 设置窗口标题。
func (w *Window) SetTitle(title string) error {
	text, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return fmt.Errorf("settings: encode window title: %w", err)
	}
	if r, _, callErr := procSetWindowTextW.Call(uintptr(w.hwnd), uintptr(unsafe.Pointer(text))); r == 0 {
		return fmt.Errorf("settings: SetWindowText(window): %w", lastWinError(callErr))
	}
	return nil
}

func (w *Window) control(id ControlID) (windows.HWND, error) {
	h, ok := w.controls[id]
	if !ok || h == 0 {
		return 0, fmt.Errorf("settings: control %d does not exist", id)
	}
	return h, nil
}

// uiFontFace 返回系统默认界面字体的字体名。
func uiFontFace() string {
	var ncm nonClientMetricsW
	ncm.CbSize = uint32(unsafe.Sizeof(nonClientMetricsW{}))
	r, _, _ := procSystemParametersInfoW.Call(
		spiGetNonClientMetrics, uintptr(ncm.CbSize), uintptr(unsafe.Pointer(&ncm)), 0)
	if r == 0 {
		return "Segoe UI"
	}
	face := windows.UTF16ToString(ncm.LfMessageFont.LfFaceName[:])
	if face == "" {
		return "Segoe UI"
	}
	return face
}

// fontHeight 按 DPI 计算 9pt 字体的像素高度（负值 = 字符高度）。
func fontHeight(dpi int) int32 {
	return -int32(9 * dpi / 72)
}

func lastWinError(err error) error {
	if err == nil || errors.Is(err, windows.ERROR_SUCCESS) {
		return errors.New("unknown Windows error")
	}
	return err
}
