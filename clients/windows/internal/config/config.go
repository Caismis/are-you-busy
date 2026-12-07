// Package config 负责 Windows 客户端的运行配置。
//
// 优先级：命令行 flag > 环境变量 > 默认值。
// 所有时长用 time.Duration；对外暴露的 flag 用秒表示，避免用户写 Go duration 字符串。
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// 环境变量名。AGW_TOKEN 与 server 侧约定一致。
const (
	EnvServerURL = "AGW_SERVER_URL"
	EnvToken     = "AGW_TOKEN"
	EnvDeviceID  = "AGW_DEVICE_ID"
	EnvSpoolPath = "AGW_SPOOL_PATH"
)

// Config 是客户端运行配置。
type Config struct {
	ServerURL string
	Token     string
	DeviceID  string
	SpoolPath string

	// 上报间隔（心跳）。活动时用 ActiveInterval，空闲按 IdleSeconds 分档拉长。
	ActiveInterval   time.Duration
	IdleInterval     time.Duration
	DeepIdleInterval time.Duration
	// DeepIdleThreshold 之后按 DeepIdleInterval 上报（长时间 AFK）。
	DeepIdleThreshold time.Duration
	// InputActiveWindow 内有过键鼠输入就算 inputActive。
	InputActiveWindow time.Duration

	PollInterval time.Duration
	HTTPTimeout  time.Duration

	// SpoolMax 是本地断网缓存的最大条数，超出后丢弃最旧的。
	SpoolMax int

	LogLevel string
	LogFile  string

	// Probe 只采样一次并打印，用于安装后自检。
	Probe   bool
	Version bool
}

// Default 返回默认配置。
func Default() Config {
	return Config{
		ServerURL:         "http://127.0.0.1:8787",
		Token:             "",
		DeviceID:          defaultDeviceID(),
		SpoolPath:         defaultSpoolPath(),
		ActiveInterval:    20 * time.Second,
		IdleInterval:      60 * time.Second,
		DeepIdleInterval:  5 * time.Minute,
		DeepIdleThreshold: 15 * time.Minute,
		InputActiveWindow: 5 * time.Second,
		PollInterval:      15 * time.Second,
		HTTPTimeout:       10 * time.Second,
		SpoolMax:          2000,
		LogLevel:          "info",
	}
}

// Load 从环境变量和命令行参数加载配置。
//
// args 不含程序名（传 os.Args[1:]）；out 用于打印 usage。
func Load(args []string, out io.Writer) (Config, error) {
	cfg := Default()
	applyEnv(&cfg)

	fs := flag.NewFlagSet("agw-agent", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() {
		fmt.Fprintf(out, "注意力网关 Windows 客户端\n\n用法: agw-agent [flags]\n\n")
		fs.PrintDefaults()
	}
	fs.StringVar(&cfg.ServerURL, "server", cfg.ServerURL, "server 地址，例如 https://agw.example.com")
	fs.StringVar(&cfg.Token, "token", cfg.Token, "bearer token（默认读 AGW_TOKEN）")
	fs.StringVar(&cfg.DeviceID, "device-id", cfg.DeviceID, "设备标识，上报时使用")
	fs.StringVar(&cfg.SpoolPath, "spool", cfg.SpoolPath, "本地断网缓存文件路径")
	fs.IntVar(&cfg.SpoolMax, "spool-max", cfg.SpoolMax, "本地缓存最大条数")
	fs.DurationVar(&cfg.ActiveInterval, "active-interval", cfg.ActiveInterval, "活动时上报间隔")
	fs.DurationVar(&cfg.IdleInterval, "idle-interval", cfg.IdleInterval, "空闲时上报间隔")
	fs.DurationVar(&cfg.DeepIdleInterval, "deep-idle-interval", cfg.DeepIdleInterval, "长时间空闲时上报间隔")
	fs.DurationVar(&cfg.DeepIdleThreshold, "deep-idle-threshold", cfg.DeepIdleThreshold, "判定深度空闲的空闲时长")
	fs.DurationVar(&cfg.InputActiveWindow, "input-window", cfg.InputActiveWindow, "inputActive 判定的键鼠输入时间窗")
	fs.DurationVar(&cfg.PollInterval, "poll-interval", cfg.PollInterval, "拉取待投递通知的间隔")
	fs.DurationVar(&cfg.HTTPTimeout, "http-timeout", cfg.HTTPTimeout, "单次 HTTP 请求超时")
	fs.StringVar(&cfg.LogLevel, "log-level", cfg.LogLevel, "日志级别 debug/info/warn/error")
	fs.StringVar(&cfg.LogFile, "log-file", cfg.LogFile, "日志文件路径（默认写 stderr）")
	fs.BoolVar(&cfg.Probe, "probe", false, "只采样一次并打印结果")
	fs.BoolVar(&cfg.Version, "version", false, "打印版本后退出")

	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if fs.NArg() > 0 {
		return Config{}, fmt.Errorf("config: unexpected arguments: %v", strings.Join(fs.Args(), " "))
	}
	cfg.ServerURL = strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
	cfg.DeviceID = strings.TrimSpace(cfg.DeviceID)
	return cfg, cfg.Validate()
}

func applyEnv(cfg *Config) {
	if v := os.Getenv(EnvServerURL); v != "" {
		cfg.ServerURL = v
	}
	if v := os.Getenv(EnvToken); v != "" {
		cfg.Token = v
	}
	if v := os.Getenv(EnvDeviceID); v != "" {
		cfg.DeviceID = v
	}
	if v := os.Getenv(EnvSpoolPath); v != "" {
		cfg.SpoolPath = v
	}
}

// Validate 检查配置自洽性。
func (c Config) Validate() error {
	if c.ServerURL == "" {
		return errors.New("config: server url is required")
	}
	u, err := url.Parse(c.ServerURL)
	if err != nil {
		return fmt.Errorf("config: parse server url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("config: server url must be http(s), got %q", u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("config: server url %q has no host", c.ServerURL)
	}
	if c.DeviceID == "" {
		return errors.New("config: device id is required")
	}
	if c.SpoolPath == "" {
		return errors.New("config: spool path is required")
	}
	if c.SpoolMax <= 0 {
		return fmt.Errorf("config: spool max must be positive, got %d", c.SpoolMax)
	}
	for name, d := range map[string]time.Duration{
		"active interval":     c.ActiveInterval,
		"idle interval":       c.IdleInterval,
		"deep idle interval":  c.DeepIdleInterval,
		"poll interval":       c.PollInterval,
		"http timeout":        c.HTTPTimeout,
		"deep idle threshold": c.DeepIdleThreshold,
		"input window":        c.InputActiveWindow,
	} {
		if d <= 0 {
			return fmt.Errorf("config: %s must be positive", name)
		}
	}
	if !(c.ActiveInterval <= c.IdleInterval && c.IdleInterval <= c.DeepIdleInterval) {
		return fmt.Errorf("config: intervals must satisfy active <= idle <= deep idle, got %v/%v/%v",
			c.ActiveInterval, c.IdleInterval, c.DeepIdleInterval)
	}
	if c.ActiveInterval < 5*time.Second {
		return fmt.Errorf("config: active interval %v is too aggressive (minimum 5s)", c.ActiveInterval)
	}
	if c.InputActiveWindow <= 0 {
		return errors.New("config: input window must be positive")
	}
	return nil
}

func defaultDeviceID() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "desktop"
	}
	return "win-" + host
}

func defaultSpoolPath() string {
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "attention-gateway", "signals.jsonl")
}

// VersionString 返回版本信息（构建时可用 -ldflags 覆盖）。
var VersionString = "dev"

// RuntimeInfo 返回运行时信息，用于日志和 ack 排查。
func RuntimeInfo() string {
	return fmt.Sprintf("go=%s os=%s arch=%s", runtime.Version(), runtime.GOOS, runtime.GOARCH)
}
