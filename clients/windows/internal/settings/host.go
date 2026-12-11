package settings

// 宿主层：把面板挂到 MyGo 窗口上，并提供托盘图标、单实例、关闭即隐藏。
//
// 与面板分开的理由：面板（panel.go）不依赖 mygo.Window 与 App，
// 能在 ui.NewTester 里完整测试；宿主只在真机上运行（见 README 的真机验证清单）。

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// TrayMenu 由内部 notify 包提供：托盘菜单里追加的条目（投递通知相关）。
// 返回 nil 表示只需要「设置」「退出」两项。
type TrayMenu func(lang Lang) []*mygo.MenuItem

// Host 管理设置窗口与托盘。
type Host struct {
	panel *Panel
	log   *slog.Logger
	extra TrayMenu
	tray  *mygo.Tray

	mu           sync.Mutex
	window       *mygo.Window
	quitting     bool
	trayState    TrayState
	trayStateSet bool
}

// NewHost 构造 Host。
func NewHost(panel *Panel, logger *slog.Logger, extra TrayMenu) *Host {
	if logger == nil {
		logger = slog.Default()
	}
	return &Host{panel: panel, log: logger.With("component", "settings-host"), extra: extra}
}

// Start 注册就绪回调：创建托盘图标，并让「关闭最后一个窗口」不退出程序。
//
// 调用后由宿主调用 mygo.App.Run() 进入事件循环。
func (h *Host) Start() {
	// 最后一个窗口关闭时不退出：客户端要继续在托盘里上报。
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.WhenReady(func() { h.createTray() })
}

// Panel 返回设置面板（main 的状态刷新用）。
func (h *Host) Panel() *Panel { return h.panel }

// RunWindowLoop 跑 MyGo 的事件循环，阻塞到退出。
//
// 注意：必须由主 goroutine 调用（mygo 的要求），所以 main 在后台 worker
// 起好之后再调用它，二者通过 channel 汇合。
func (h *Host) RunWindowLoop() error {
	return mygo.App.Run()
}

// SetWindow 注入窗口对象（Open 创建后调用；测试可替换为假窗口）。
func (h *Host) SetWindow(win *mygo.Window) {
	h.mu.Lock()
	h.window = win
	h.mu.Unlock()
}

// Open 打开设置窗口；已存在时激活到前台，而不是重复创建。
func (h *Host) Open() {
	h.mu.Lock()
	win := h.window
	h.mu.Unlock()
	if win != nil {
		win.Show()
		win.Focus()
		return
	}

	win = mygo.NewWindow(mygo.WindowOptions{
		Title:     T(h.panel.Language(), MsgTitle),
		Width:     windowWidth,
		Height:    windowHeight,
		MinWidth:  windowMinW,
		MinHeight: windowMinH,
		Content:   ui.View(h.panel.View),
		// 不用 StateKey 恢复位置：MyGo beta 在 Windows 上跨 DPI 恢复像素坐标，
		// 会把窗口放到工作区外。设置窗口每次居中打开比记住位置更重要。
		BackgroundColor: "light-dark(" + hexBackground + ", " + hexBackgroundDark + ")",
	})
	if win == nil {
		// 创建失败不崩溃：退回托盘运行，用户可用 -show-settings 或日志排查。
		h.log.Error("could not create the settings window; staying in tray mode")
		return
	}
	h.SetWindow(win)
	h.panel.SetOnClose(h.Hide)
	h.panel.SetOnSaved(func() { h.SyncLanguage(h.panel.Language()) })
	win.OnClose(func(e *mygo.CloseEvent) {
		h.mu.Lock()
		quitting := h.quitting
		h.mu.Unlock()
		if !quitting {
			// 关闭窗口 = 隐藏到托盘，不退出进程。
			e.PreventDefault()
			win.Hide()
		}
	})
	win.Show()
	win.Focus()
}

// Show 显示窗口（不存在则创建，存在则激活到前台）。
func (h *Host) Show() { h.Open() }

// Hide 隐藏窗口，回到托盘。
func (h *Host) Hide() {
	h.mu.Lock()
	win := h.window
	h.mu.Unlock()
	if win != nil {
		win.Hide()
	}
}

// Quit 真正退出程序。
func (h *Host) Quit() {
	h.mu.Lock()
	if h.quitting {
		h.mu.Unlock()
		return
	}
	h.quitting = true
	win := h.window
	tray := h.tray
	h.mu.Unlock()
	// MyGo 不会在 App.Quit 时自动删除通知区图标；不主动 Destroy 的话，
	// Windows 会把它留成一个 hover 后才消失的 stale icon。
	if tray != nil {
		tray.Destroy()
	}
	if win != nil {
		win.Destroy()
	}
	mygo.App.Quit()
}

// SyncLanguage 把界面语言同步给 MyGo（控件自身文案与日期数字格式）。
func (h *Host) SyncLanguage(l Lang) {
	if NormalizeLang(string(l)) == LangEN {
		mygo.App.SetLocale("en")
	} else {
		mygo.App.SetLocale("zh")
	}
}

// createTray 创建托盘图标：左键打开设置窗口；右键由 MyGo 弹出菜单，菜单第一项也是「设置」。
func (h *Host) createTray() {
	h.mu.Lock()
	exists := h.tray != nil
	h.mu.Unlock()
	if exists {
		return
	}
	menu := h.trayMenu()
	state, tip := h.currentTraySummary(time.Now())
	icon, err := trayIconPNG(state)
	if err != nil {
		// 图标生成失败不致命：托盘仍可创建，只是没有图。
		h.log.Warn("could not draw the tray icon", "error", err)
	}
	h.mu.Lock()
	h.trayState = state
	h.trayStateSet = true
	h.mu.Unlock()
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "attention-gateway",
		Icon:           icon,
		IconIsTemplate: true,
		ToolTip:        tip,
		Menu:           menu,
	})
	if err != nil {
		h.log.Warn("could not create the tray icon; start with -show-settings to open the window", "error", err)
		return
	}
	// 右键不要先 Show：MyGo 先回调 OnRightClick 再弹菜单，提前激活设置窗口
	// 会把还没显示的菜单关掉。右键菜单第一项本身就是「设置」。
	tray.OnClick(func() { h.Show() })
	h.mu.Lock()
	h.tray = tray
	h.mu.Unlock()
}

// RefreshTray 把当前连接/上报/缓存状态主动写回托盘 tooltip 和图标形状。
//
// 可由任意 goroutine 调用；MyGo 会把 SetToolTip/SetIcon 投递到 UI 线程。
func (h *Host) RefreshTray() {
	h.mu.Lock()
	tray := h.tray
	h.mu.Unlock()
	if tray == nil {
		return
	}
	state, tip := h.currentTraySummary(time.Now())
	h.mu.Lock()
	stateChanged := !h.trayStateSet || h.trayState != state
	if stateChanged {
		h.trayState = state
		h.trayStateSet = true
	}
	h.mu.Unlock()
	if stateChanged {
		if icon, err := trayIconPNG(state); err == nil {
			if err := tray.SetIcon(icon, true); err != nil {
				h.log.Warn("could not update the tray icon", "error", err)
			}
		}
	}
	tray.SetToolTip(tip)
}

func (h *Host) currentTraySummary(now time.Time) (TrayState, string) {
	return TraySummary(h.panel.Language(), h.panel.ctrl.store.Get(), h.panel.ctrl.Status(), now)
}

// trayMenu 组装托盘菜单：设置、投递相关条目（可选）、退出。
func (h *Host) trayMenu() *mygo.Menu {
	lang := h.panel.Language()
	items := []*mygo.MenuItem{
		{Label: T(lang, MsgTitle), Click: func(*mygo.MenuItem, *mygo.Window) { h.Show() }},
	}
	if h.extra != nil {
		if more := h.extra(lang); len(more) > 0 {
			items = append(items, mygo.Separator())
			items = append(items, more...)
		}
	}
	items = append(items, mygo.Separator())
	items = append(items, &mygo.MenuItem{Label: "Quit", Click: func(*mygo.MenuItem, *mygo.Window) { h.Quit() }})
	return mygo.NewMenu(items)
}

// trayIconPNG 画一个 32×32 的状态图标。
//
// 图形由标准库生成，随二进制走。每种状态使用不同形状，而不是只换颜色：
// 正常=实心圆，等待首次通信=圆环，未配置=方框，连不上=三角，久未上报=菱形。
// Windows 深色任务栏会把 template icon 变白，因此形状差异比颜色更可靠。
func trayIconPNG(state TrayState) ([]byte, error) {
	const size = 32
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	accent := color.RGBA{R: 0x0F, G: 0x6C, B: 0xBD, A: 0xFF}
	switch state {
	case TrayUnconfigured:
		accent = color.RGBA{R: 0x64, G: 0x74, B: 0x8B, A: 0xFF}
	case TrayDisconnected:
		accent = color.RGBA{R: 0xC8, G: 0x28, B: 0x28, A: 0xFF}
	case TrayStale:
		accent = color.RGBA{R: 0xB4, G: 0x53, B: 0x09, A: 0xFF}
	}
	cx, cy := 15.5, 15.5
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x), float64(y)
			dx, dy := fx-cx, fy-cy
			adx, ady := math.Abs(dx), math.Abs(dy)
			d2 := dx*dx + dy*dy
			inside := false
			switch state {
			case TrayOK:
				inside = d2 <= 14*14
			case TrayWaiting:
				inside = d2 <= 14*14 && d2 >= 9*9
			case TrayUnconfigured:
				inside = math.Max(adx, ady) <= 14 && math.Max(adx, ady) >= 9
			case TrayDisconnected:
				inside = fy >= 3 && fy <= 28 && adx <= (fy-3)*13/25
			case TrayStale:
				inside = adx/13+ady/13 <= 1
			}
			if inside {
				img.Set(x, y, accent)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ErrNoDisplay 在无法初始化图形界面时返回（main 据此退回命令行模式）。
var ErrNoDisplay = errors.New("settings: the native UI could not be started")
