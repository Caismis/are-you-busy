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
	"syscall"
	"time"

	"github.com/attention-gateway/client-windows/internal/api"
	"github.com/attention-gateway/client-windows/internal/config"
	"github.com/attention-gateway/client-windows/internal/notify"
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

func run() error {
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

	// 必须在创建任何窗口之前启用 DPI 感知，否则高分屏上整个窗口会被位图拉伸。
	if err := settings.InitDPI(); err != nil && !errors.Is(err, settings.ErrUnsupported) {
		logger.Warn("failed to enable DPI awareness; the window may look blurry on high-DPI screens", "error", err)
	}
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
	store := config.NewStore(res.Path, res.File, cfg, res.Overrides)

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

	notifier := notify.NewPlatformNotifier(logger)
	defer notifier.Close()
	// 启动时就创建托盘图标：否则在第一条通知到来之前，用户点不到图标，
	// 也就打不开设置窗口。
	if aware, ok := notifier.(notify.TrayAware); ok {
		if err := aware.Ensure(ctx); err != nil {
			logger.Warn("tray icon initialization failed; notifications will keep failing until the process restarts", "error", err)
		}
	}

	worker, err := notify.NewWorker(notify.Options{
		DeviceID:     cfg.DeviceID,
		Source:       client,
		Acker:        client,
		Notifier:     notifier,
		PollPeriod:   cfg.PollInterval,
		PollPeriodFn: func() time.Duration { return store.Get().PollInterval },
		DeviceIDFn:   func() string { return store.Get().DeviceID },
		Logger:       logger,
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

	// 设置窗口。创建失败不致命：退回「仅命令行模式」，客户端照常上报。
	if window := startSettingsWindow(ctx, logger, store, client, rep, queue, notifier); window != nil {
		defer func() {
			if err := window.Close(); err != nil {
				logger.Warn("closing settings window", "error", err)
			}
		}()
	}

	errCh := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); errCh <- rep.Run(ctx) }()
	go func() { defer wg.Done(); errCh <- worker.Run(ctx) }()

	var runErr error
	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case runErr = <-errCh:
		logger.Warn("worker stopped unexpectedly", "error", runErr)
	}
	stop()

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

// startSettingsWindow 创建并启动设置窗口，并把它挂到托盘点击上。
//
// 任何一步失败都只记日志：客户端继续以命令行配置运行。
// 返回 nil 表示窗口不可用（调用方继续以命令行模式运行）。
func startSettingsWindow(
	ctx context.Context,
	logger *slog.Logger,
	store *config.Store,
	client *api.Dynamic,
	rep *reporter.Reporter,
	queue *spool.Spool,
	notifier notify.Notifier,
) *settings.Window {
	tester := settings.NewHTTPTester(store.Get().HTTPTimeout)
	controller, err := settings.NewController(settings.ControllerOptions{
		Store:  store,
		Status: runtimeStatus{client: client, reporter: rep, queue: queue},
		Tester: tester,
	})
	if err != nil {
		logger.Warn("settings window unavailable, running in command-line-only mode", "error", err)
		return nil
	}

	window, err := settings.NewWindow(settings.WindowOptions{Controller: controller, Logger: logger})
	if err != nil {
		logger.Warn("settings window unavailable, running in command-line-only mode", "error", err)
		return nil
	}
	if err := window.Start(ctx); err != nil {
		logger.Warn("settings window failed to start, running in command-line-only mode", "error", err)
		return nil
	}

	if aware, ok := notifier.(notify.TrayClickAware); ok {
		aware.SetOnTrayClick(window.Show)
	} else {
		logger.Warn("platform notifier does not support tray clicks; the settings window can only be opened with -show-settings")
	}
	if store.Get().ShowSettings {
		window.Show()
	}
	return window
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
		Connected:  stats.Connected(),
		LastError:  stats.LastError,
		LastReport: s.reporter.LastReport(),
		SpoolCount: s.queue.Len(),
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
