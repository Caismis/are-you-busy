// 注意力网关 Windows 客户端。
//
// 职责（见 docs/ARCHITECTURE.md）：
//  1. 采集本机原始活动信号（键鼠、前台应用、锁屏、全屏、麦克风/摄像头）；
//  2. 心跳上报给 server，断网时本地缓存、恢复后补报；
//  3. 拉取 server 决定投递的通知，弹 Windows 原生通知并回报投递结果；
//  4. 提供原生设置窗口（托盘图标打开），配置改动热更新，无需重启。
//
// 客户端不做任何「忙 / 不忙」判断，那属于 server 的 presence 引擎。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/egoist/mygo"

	"github.com/attention-gateway/client-windows/internal/api"
	"github.com/attention-gateway/client-windows/internal/config"
	"github.com/attention-gateway/client-windows/internal/notify"
	"github.com/attention-gateway/client-windows/internal/protocol"
	"github.com/attention-gateway/client-windows/internal/reporter"
	"github.com/attention-gateway/client-windows/internal/sensor"
	"github.com/attention-gateway/client-windows/internal/settings"
	"github.com/attention-gateway/client-windows/internal/spool"
)

func main() {
	if err := run(); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintf(os.Stderr, "agw-agent: %v\n", err)
		os.Exit(1)
	}
}

func quitFlagRequested(args []string) bool {
	for _, arg := range args {
		if arg == "-quit" || arg == "--quit" {
			return true
		}
	}
	return false
}

func run() error {
	if quitFlagRequested(os.Args[1:]) {
		return requestQuit()
	}

	res, err := config.LoadAll(os.Args[1:], os.Stderr)
	if err != nil {
		return err
	}
	cfg := res.Config
	if cfg.Version {
		fmt.Printf("agw-agent %s (%s)\n", config.VersionString, config.RuntimeInfo())
		return nil
	}

	// 日志级别用 LevelVar 持有，设置窗口保存后可以直接改，不用重启。
	levelVar := new(slog.LevelVar)
	logger, closeLog, err := newLogger(cfg, levelVar)
	if err != nil {
		return err
	}
	defer closeLog()

	// 窗口是 MyGo 原生 UI：DPI 感知与窗口创建都由 MyGo 的后端在 App.Run 里完成。
	if res.FileErr != nil {
		logger.Warn("config file ignored, using flags/env/defaults", "path", res.Path, "error", res.FileErr)
	}
	if res.FileMissing {
		logger.Info("no config file yet; the settings window will create it on first save", "path", res.Path)
	}

	if cfg.Probe {
		return probe(logger)
	}

	logger.Info("starting attention-gateway windows client",
		"version", config.VersionString,
		"runtime", config.RuntimeInfo(),
		"server", cfg.ServerURL,
		"deviceId", cfg.DeviceID,
		"configFile", res.Path,
		"spool", cfg.SpoolPath,
		"activeInterval", cfg.ActiveInterval,
		"idleInterval", cfg.IdleInterval,
		"deepIdleInterval", cfg.DeepIdleInterval,
		"pollInterval", cfg.PollInterval)

	if cfg.Token == "" {
		// server 的 API 强制要求 bearer token；没有 token 时请求会 401，
		// 客户端会把这些信号保留在本地缓存里等配置修好，不丢数据。
		logger.Warn("no bearer token configured; signals will be buffered until it is set (AGW_TOKEN or the settings window)")
	}

	// 生效配置放进 Store：设置窗口保存后原子替换，上报/通知 worker 下一轮就读到新值。
	store := config.NewStoreWithSources(res.Path, res.File, cfg, res.Overrides,
		res.EnvOverrides, res.FlagOverrides)

	client, err := api.NewDynamic(cfg.ServerURL, cfg.Token, cfg.DeviceID, cfg.HTTPTimeout,
		api.WithUserAgent("attention-gateway-windows/"+config.VersionString))
	if err != nil {
		return err
	}

	platform, err := sensor.NewPlatform()
	if err != nil {
		return err
	}
	collector := sensor.New(platform, sensor.WithInputActiveWindow(cfg.InputActiveWindow))
	defer collector.Close()

	queue, err := spool.Open(cfg.SpoolPath, cfg.SpoolMax)
	if err != nil {
		return err
	}
	defer queue.Close()
	if n := queue.Len(); n > 0 {
		logger.Info("recovered buffered signals from previous run", "count", n)
	}

	rep, err := reporter.New(reporter.Options{
		DeviceID: cfg.DeviceID,
		Sampler:  collector,
		Sink:     client,
		Queue:    queue,
		Policy: reporter.Policy{
			Active:            cfg.ActiveInterval,
			Idle:              cfg.IdleInterval,
			DeepIdle:          cfg.DeepIdleInterval,
			DeepIdleThreshold: cfg.DeepIdleThreshold,
			InputActiveWindow: cfg.InputActiveWindow,
		},
		// 每轮从 Store 取最新值：设置窗口保存后立即生效。
		PolicyFn:   func() reporter.Policy { return policyFromConfig(store.Get()) },
		DeviceIDFn: func() string { return store.Get().DeviceID },
		Logger:     logger,
	})
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	quitCtl, quitErr := listenQuitControl()
	if quitErr != nil {
		logger.Warn("graceful quit control unavailable; installers will have to force-stop this process", "error", quitErr)
	}
	if quitCtl != nil {
		defer quitCtl.close()
	}

	notifier := notify.NewPlatformNotifier(logger)
	if os.Getenv("AGW_TEST_FAIL_NOTIFICATIONS") == "1" {
		// 端到端负例测试用故障注入：只在显式设置环境变量时让系统弹窗失败，
		// 正常路径不携带任何行为差异。
		notifier = testFailNotifier{Notifier: notifier}
		logger.Warn("test fault injection enabled: notification display will fail")
	}
	defer notifier.Close()

	deliveryStorePath := filepath.Join(filepath.Dir(cfg.SpoolPath), "delivered-notifications.json")
	deliveryStore, err := notify.OpenDeliveryStore(deliveryStorePath, 0)
	if err != nil {
		return err
	}
	if pending := deliveryStore.PendingAcks(); len(pending) > 0 {
		logger.Info("recovered unconfirmed notification acks", "count", len(pending), "path", deliveryStorePath)
	}

	worker, err := notify.NewWorker(notify.Options{
		DeviceID:      cfg.DeviceID,
		Source:        client,
		Acker:         client,
		Notifier:      notifier,
		PollPeriod:    cfg.PollInterval,
		PollPeriodFn:  func() time.Duration { return store.Get().PollInterval },
		DeviceIDFn:    func() string { return store.Get().DeviceID },
		DeliveryStore: deliveryStore,
		Logger:        logger,
	})
	if err != nil {
		return err
	}
	// 用户点击通知时把状态回报成 read（只有支持的平台实现才会命中）。
	if aware, ok := notifier.(notify.ActivationAware); ok {
		aware.SetOnActivate(worker.HandleActivation)
	}

	// 保存配置后：重建 HTTP 客户端（server/token/device 可能都变了）+ 调整日志级别。
	changes, unsubscribe := store.Subscribe()
	// 第一份是当前配置，启动时无需重复应用。
	<-changes
	reloadDone := make(chan struct{})
	go applyConfigChanges(logger, levelVar, client, changes, reloadDone)
	defer func() {
		unsubscribe()
		<-reloadDone
	}()

	// 图形界面（MyGo 原生 UI）。窗口创建失败不致命：退回「仅命令行模式」，
	// 客户端照常上报，只是没有托盘和设置窗口。
	var hostPtr atomic.Pointer[settings.Host]
	var externalQuit atomic.Bool
	host := startGUI(logger, store, client, rep, queue, worker)
	if host == nil {
		// 无 GUI 时通知只能走独立的 Win32 托盘后备：提前建好，让它的图标
		// 从启动就存在，第一条通知也不必再等初始化。GUI 可用时绝不能提前建，
		// 否则会多出第二个静态托盘图标。
		if aware, ok := notifier.(notify.NotifierEnsurer); ok {
			if err := aware.Ensure(ctx); err != nil {
				logger.Warn("notification fallback initialization failed; notifications will fail until restart", "error", err)
			}
		}
	}
	if host != nil {
		hostPtr.Store(host)
		// Windows 上 MyGo 不把 Ctrl+C/SIGTERM 转成 App.Quit；上下文取消时
		// 必须主动走 Host.Quit，托盘图标才有机会在主事件循环还活着时 Destroy。
		go func() {
			<-ctx.Done()
			host.Quit()
		}()
	}
	if quitCtl != nil {
		go func() {
			quitCtl.wait()
			logger.Info("graceful quit requested")
			externalQuit.Store(true)
			if h := hostPtr.Load(); h != nil {
				h.Quit()
			} else {
				stop()
			}
		}()
		// -quit 可能在 GUI 完成初始化前到达；manual-reset event 不会丢，
		// 这里补上那一次已经发生的请求。
		if externalQuit.Load() && host != nil {
			host.Quit()
		}
	}

	errCh := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); errCh <- rep.Run(ctx) }()
	go func() { defer wg.Done(); errCh <- worker.Run(ctx) }()

	// 图形界面可用时，主线程交给 MyGo 的事件循环（窗口、托盘都在主线程）；
	// 否则只等后台 worker，和命令行模式一样。
	workerDone := make(chan error, 1)
	go func() {
		var runErr error
		select {
		case <-ctx.Done():
			logger.Info("shutdown signal received")
		case runErr = <-errCh:
			logger.Warn("worker stopped unexpectedly", "error", runErr)
		}
		workerDone <- runErr
	}()

	var runErr error
	if host != nil {
		host.Start()
		statusRefresh(ctx, logger, host, client)
		guiErr := host.RunWindowLoop()
		if guiErr != nil {
			logger.Warn("native UI stopped with an error", "error", guiErr)
		}
		// 窗口被关掉（不是隐藏）说明用户要退出。
		host.Quit()
		// Quit 只会让 MyGo 事件循环返回；后台 worker 还在等 ctx。
		// 必须先取消 ctx，再收 workerDone，否则进程会在这里永久等待。
		stop()
	}
	// 无 GUI 的命令行模式不能在启动后立即 stop：进程应继续运行，直到收到退出信号。
	runErr = <-workerDone

	// 等采集和通知循环都退出，再动 spool 和队列，避免关闭后被并发使用。
	waitCh := make(chan struct{})
	go func() { wg.Wait(); close(waitCh) }()
	select {
	case <-waitCh:
	case <-time.After(5 * time.Second):
		logger.Warn("background workers did not stop in time")
	}

	// 退出前尽力把最后一条信号发出去（最多等 3 秒）。
	flushCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	if err := rep.Flush(flushCtx); err != nil {
		logger.Warn("final flush failed, signals stay in local spool", "error", err)
	}
	cancel()

	if err := worker.Close(); err != nil {
		logger.Warn("closing notifier", "error", err)
	}
	logger.Info("stopped")
	return runErr
}

// startGUI 构造设置面板与宿主（托盘 + 窗口）。
//
// 返回 nil 表示图形界面不可用（例如没有可用的显示/图形后端、或 -no-gui），
// 客户端继续以命令行模式运行。
func startGUI(
	logger *slog.Logger,
	store *config.Store,
	client *api.Dynamic,
	rep *reporter.Reporter,
	queue *spool.Spool,
	worker *notify.Worker,
) *settings.Host {
	if store.Get().NoGUI {
		logger.Info("graphical interface disabled (-no-gui); running in command-line mode")
		return nil
	}
	controller, err := settings.NewController(settings.ControllerOptions{
		Store:  store,
		Status: runtimeStatus{client: client, reporter: rep, queue: queue},
		Tester: settings.NewHTTPTester(store.Get().HTTPTimeout),
	})
	if err != nil {
		logger.Warn("settings window unavailable, running in command-line-only mode", "error", err)
		return nil
	}
	// 启动时固定下来的字段（环境变量/命令行）在窗口里显示成只读说明。
	controller.SetLockInfo(lockInfo(store))

	panel := settings.NewPanel(settings.PanelOptions{Controller: controller, Logger: logger})
	host := settings.NewHost(panel, logger, notifyTrayMenu(logger, worker))

	// 托盘状态不能只启动时算一次：通信结果和每次成功上报都会立即刷新；
	// 同时把设置面板 Touch 投递到 UI 线程，避免绕过 MyGo reactive graph 的线程约束。
	refreshStatusUI := func() {
		host.RefreshTray()
		panel.Post(panel.Touch)
	}
	client.SetOnStatsChange(refreshStatusUI)
	rep.SetOnReport(func(time.Time) { refreshStatusUI() })

	// 桌面端在 WhenReady 里打开设置窗口；托盘一直在，关闭窗口即可隐藏。
	if store.Get().ShowSettings || !hasTray(host) {
		mygo.App.WhenReady(host.Open)
	}
	return host
}

// hasTray 报告图形界面是否带托盘（当前实现总是带；保留给以后 -no-tray 之类）。
func hasTray(*settings.Host) bool { return true }

// lockInfo 把「哪些字段被环境变量/命令行固定」整理给设置窗口。
func lockInfo(store *config.Store) map[string]settings.LockInfo {
	info := make(map[string]settings.LockInfo)
	for key, locked := range store.Locks() {
		info[key] = settings.LockInfo{Env: locked.Env, Flag: locked.Flag}
	}
	return info
}

// notifyTrayMenu 在托盘菜单里加「投递待发通知」和积压提示。
func notifyTrayMenu(logger *slog.Logger, worker *notify.Worker) settings.TrayMenu {
	return func(lang settings.Lang) []*mygo.MenuItem {
		label := "Check for notifications"
		if settings.NormalizeLang(string(lang)) == settings.LangZH {
			label = "立即检查待发通知"
		}
		return []*mygo.MenuItem{{
			Label: label,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				go func() {
					if _, err := worker.PollNow(context.Background()); err != nil {
						logger.Warn("manual notification poll failed", "error", err)
					}
				}()
			},
		}}
	}
}

// statusRefresh 周期性把运行时状态推给设置窗口（连接状态、设备数、缓存条数）。
//
// 5 秒一次；窗口关闭（隐藏）时仍刷新，代价是几次内存读，可以忽略。
func statusRefresh(ctx context.Context, logger *slog.Logger, host *settings.Host, client *api.Dynamic) {
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if st, err := client.GatewayStatus(ctx); err == nil {
					client.SetGatewayStatus(st)
				} else {
					client.InvalidateContribution()
				}
				// MyGo 的 reactive graph 不是线程安全的；状态刷新 goroutine
				// 不能直接 Set 信号，必须投递到窗口线程。直接在后台 Touch
				// 会和 UI 帧并发改 graph，真机上表现为间歇性 Context 栈 panic。
				panel := host.Panel()
				panel.Post(panel.Touch)
				// 周期刷新同时兜底更新托盘 tooltip（覆盖久未上报、手动保存配置等非事件路径）。
				host.RefreshTray()
			}
		}
	}()
	_ = logger
}

// applyConfigChanges 响应配置文件保存：热替换 HTTP 客户端和日志级别。
//
// 注意：spool 路径/上限、日志文件路径这类需要重新打开文件句柄的项不热更新，
// 它们要下次启动才生效（设置窗口也没有编辑这些项）。
func applyConfigChanges(logger *slog.Logger, level *slog.LevelVar, client *api.Dynamic,
	changes <-chan config.Config, done chan<- struct{}) {
	defer close(done)
	for eff := range changes {
		if err := client.Apply(eff.ServerURL, eff.Token, eff.DeviceID, eff.HTTPTimeout); err != nil {
			logger.Warn("apply new server settings failed; keeping the previous client", "error", err)
			continue
		}
		if lvl, ok := config.ParseLogLevel(eff.LogLevel); ok {
			level.Set(lvl)
		}
		logger.Info("configuration reloaded from the settings window",
			"server", eff.ServerURL,
			"deviceId", eff.DeviceID,
			"activeInterval", eff.ActiveInterval,
			"idleInterval", eff.IdleInterval,
			"deepIdleInterval", eff.DeepIdleInterval,
			"pollInterval", eff.PollInterval,
			"logLevel", eff.LogLevel)
	}
}

// runtimeStatus 把各个组件的运行状态汇总给设置窗口。
type runtimeStatus struct {
	client   *api.Dynamic
	reporter *reporter.Reporter
	queue    *spool.Spool
}

// Status 实现 settings.StatusSource。
func (s runtimeStatus) Status() settings.Status {
	stats := s.client.Stats()
	return settings.Status{
		Connected:     stats.Connected(),
		LastError:     stats.LastError,
		LastErrorKind: stats.LastErrorKind,
		LastReport:    s.reporter.LastReport(),
		SpoolCount:    s.queue.Len(),
		Devices:       stats.Devices,
		Contribution: settings.Contribution{
			Fetched:    stats.ContributionFetched,
			Supported:  stats.ContributionSupported,
			Present:    stats.ContributionPresent,
			Weight:     stats.Contribution.Weight,
			Reason:     stats.Contribution.ContributionReason,
			State:      stats.Contribution.InferredState,
			ObservedAt: stats.Contribution.ObservedAt,
			ComputedAt: stats.ContributionComputedAt,
		},
	}
}

func policyFromConfig(cfg config.Config) reporter.Policy {
	return reporter.Policy{
		Active:            cfg.ActiveInterval,
		Idle:              cfg.IdleInterval,
		DeepIdle:          cfg.DeepIdleInterval,
		DeepIdleThreshold: cfg.DeepIdleThreshold,
		InputActiveWindow: cfg.InputActiveWindow,
	}
}

// probe 采样一次并打印 JSON，用于安装后自检（不联网）。
func probe(logger *slog.Logger) error {
	snap, err := sensor.SampleOnce(context.Background())
	if errors.Is(err, sensor.ErrUnsupported) {
		return err
	}
	if err != nil {
		// 部分信号源失败时仍然打印其余字段，方便排查。
		logger.Warn("probe finished with errors", "error", err)
	}
	out := struct {
		ObservedAt         time.Time `json:"observedAt"`
		ScreenLocked       bool      `json:"screenLocked"`
		Fullscreen         bool      `json:"fullscreen"`
		IdleSeconds        int       `json:"idleSeconds"`
		InputActive        bool      `json:"inputActive"`
		ForegroundApp      string    `json:"foregroundApp"`
		ForegroundTitle    string    `json:"foregroundTitle"`
		ForegroundCategory string    `json:"foregroundCategory"`
		MicInUse           bool      `json:"micInUse"`
		CameraInUse        bool      `json:"cameraInUse"`
	}{
		ObservedAt:         snap.ObservedAt,
		ScreenLocked:       snap.ScreenLocked,
		Fullscreen:         snap.Fullscreen,
		IdleSeconds:        snap.IdleSeconds,
		InputActive:        snap.InputActive,
		ForegroundApp:      snap.ForegroundApp,
		ForegroundTitle:    snap.ForegroundTitle,
		ForegroundCategory: snap.ForegroundCategory,
		MicInUse:           snap.MicInUse,
		CameraInUse:        snap.CameraInUse,
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return fmt.Errorf("print probe result: %w", err)
	}
	return nil
}

type testFailNotifier struct {
	notify.Notifier
}

func (t testFailNotifier) Show(context.Context, protocol.Notification) error {
	return errors.New("test-injected notification display failure")
}

func newLogger(cfg config.Config, levelVar *slog.LevelVar) (*slog.Logger, func(), error) {
	level, ok := config.ParseLogLevel(cfg.LogLevel)
	if !ok {
		return nil, func() {}, fmt.Errorf("config: unknown log level %q", cfg.LogLevel)
	}
	levelVar.Set(level)

	var (
		w     = os.Stderr
		close = func() {}
	)
	if cfg.LogFile != "" {
		if err := os.MkdirAll(filepath.Dir(cfg.LogFile), 0o700); err != nil {
			return nil, func() {}, fmt.Errorf("create log directory: %w", err)
		}
		f, err := os.OpenFile(cfg.LogFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return nil, func() {}, fmt.Errorf("open log file: %w", err)
		}
		w = f
		close = func() { _ = f.Close() }
	}
	handler := slog.NewTextHandler(w, &slog.HandlerOptions{Level: levelVar})
	return slog.New(handler), close, nil
}
