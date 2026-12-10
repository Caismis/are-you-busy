// Package config 负责 Windows 客户端的运行配置。
//
// 优先级：命令行 flag > 环境变量 > 配置文件 > 默认值。
// 配置文件是 %APPDATA%\attention-gateway\config.json（格式见 file.go），
// 既可以用设置窗口修改，也可以手工编辑；加载失败时会退回默认值继续启动。
//
// 所有时长用 time.Duration；对外暴露的 flag、环境值和配置文件都用秒表示，
// 避免用户写 Go duration 字符串。
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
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

	// EnvConfigPath 覆盖配置文件路径，主要给测试和便携部署使用。
	// 不设置时使用 %APPDATA%\attention-gateway\config.json。
	EnvConfigPath = "AGW_CONFIG"
)

// 配置项键名。用于 JSON 字段、flag 映射，以及判断「这一项是否被环境变量/flag 固定」。
const (
	KeyServerURL         = "serverUrl"
	KeyToken             = "token"
	KeyDeviceID          = "deviceId"
	KeySpoolPath         = "spoolPath"
	KeySpoolMax          = "spoolMax"
	KeyActiveInterval    = "activeInterval"
	KeyIdleInterval      = "idleInterval"
	KeyDeepIdleInterval  = "deepIdleInterval"
	KeyDeepIdleThreshold = "deepIdleThreshold"
	KeyInputActiveWindow = "inputActiveWindow"
	KeyPollInterval      = "pollInterval"
	KeyHTTPTimeout       = "httpTimeout"
	KeyLogLevel          = "logLevel"
	KeyLogFile           = "logFile"
)

// 界面语言（只有设置窗口使用，不影响上报协议）。
const (
	LangZH = "zh"
	LangEN = "en"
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

	// Language 是设置窗口的界面语言（zh / en），会随配置文件持久化。
	Language string

	// Probe 只采样一次并打印，用于安装后自检。
	Probe bool
	// Version 打印版本后退出。
	Version bool
	// ShowSettings 启动时直接打开设置窗口（不持久化）。
	ShowSettings bool
	// NoGUI 不启动图形界面（托盘和设置窗口），仅按命令行/环境变量/配置文件运行。
	NoGUI bool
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
		Language:          LangZH,
	}
}

// LoadResult 是一次完整加载的结果。
//
// File 是磁盘上的配置（叠加默认值），Config 是按优先级合并后的生效配置，
// Overrides 记录哪些键被环境变量或命令行固定（设置窗口据此提示用户）。
type LoadResult struct {
	Config    Config
	File      Config
	Path      string
	Overrides Overrides
	// EnvOverrides / FlagOverrides 把 Overrides 按来源拆开，设置窗口用来显示
	// 「由环境变量 AGW_TOKEN 设置」或「由启动参数 -token 设置」。
	EnvOverrides  Overrides
	FlagOverrides Overrides
	FileErr       error
	FileMissing   bool
}

// Load 从配置文件、环境变量和命令行参数加载配置。
//
// args 不含程序名（传 os.Args[1:]）；out 用于打印 usage 和配置文件告警。
// 配置文件损坏不算致命错误：告警后按默认值继续，保证客户端还能上报。
func Load(args []string, out io.Writer) (Config, error) {
	res, err := LoadAll(args, out)
	if err != nil {
		return Config{}, err
	}
	return res.Config, nil
}

// LoadAll 与 Load 相同，但额外返回配置文件来源、覆盖项等元数据。
func LoadAll(args []string, out io.Writer) (LoadResult, error) {
	res := LoadResult{Config: Default(), File: Default(), Overrides: Overrides{},
		EnvOverrides: Overrides{}, FlagOverrides: Overrides{}}

	path, pathErr := Path()
	res.Path = path
	if pathErr != nil {
		// 找不到用户配置目录（例如非 Windows 的受限环境）：不加载文件，继续运行。
		res.FileErr = pathErr
	} else {
		fileCfg, err := LoadFile(path)
		switch {
		case err == nil:
			res.File = fileCfg
		case errors.Is(err, os.ErrNotExist):
			res.FileMissing = true
		default:
			res.FileErr = err
		}
	}
	if out != nil && res.FileErr != nil {
		fmt.Fprintf(out, "%v; ignoring file and falling back to defaults/env/flags\n", res.FileErr)
	}

	// 先套文件值，再套环境变量，最后解析 flag；flag 的默认值就是当前合并结果，
	// 因此三者天然满足 flag > env > file > default。
	cfg := res.File
	applyEnv(&cfg, res.Overrides, res.EnvOverrides)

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
	fs.BoolVar(&cfg.ShowSettings, "show-settings", false, "启动时打开设置窗口（停止托盘图标）")
	fs.BoolVar(&cfg.NoGUI, "no-gui", false, "不启动图形界面（托盘和设置窗口），仅按命令行运行")

	if err := fs.Parse(args); err != nil {
		return LoadResult{}, err
	}
	if fs.NArg() > 0 {
		return LoadResult{}, fmt.Errorf("config: unexpected arguments: %v", strings.Join(fs.Args(), " "))
	}
	fs.Visit(func(f *flag.Flag) {
		if key, ok := flagKeys[f.Name]; ok {
			res.Overrides[key] = true
			res.FlagOverrides[key] = true
		}
	})
	normalize(&cfg)
	res.Config = cfg
	if err := cfg.Validate(); err != nil {
		return LoadResult{}, err
	}
	return res, nil
}

// Overrides 记录被环境变量或命令行固定、从而优先于配置文件的配置项。
type Overrides map[string]bool

// Has 报告某个键是否被环境变量/命令固定。
func (o Overrides) Has(key string) bool { return o[key] }

// HasAny 报告列表中是否有任一键被环境变量/命令行固定（字段级判断用）。
func (o Overrides) HasAny(keys ...string) bool {
	for _, k := range keys {
		if o[k] {
			return true
		}
	}
	return false
}

// NormalizeLanguage 把任意语言标识规范成 zh / en，未知值按中文处理。
func NormalizeLanguage(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case LangEN, "en-us", "en_us", "english":
		return LangEN
	default:
		return LangZH
	}
}

func applyEnv(cfg *Config, overrides, envOnly Overrides) {
	set := func(key, env string) bool {
		v := os.Getenv(env)
		if v == "" {
			return false
		}
		overrides[key] = true
		envOnly[key] = true
		return true
	}
	if v := os.Getenv(EnvServerURL); v != "" && set(KeyServerURL, EnvServerURL) {
		cfg.ServerURL = v
	}
	if v := os.Getenv(EnvToken); v != "" && set(KeyToken, EnvToken) {
		cfg.Token = v
	}
	if v := os.Getenv(EnvDeviceID); v != "" && set(KeyDeviceID, EnvDeviceID) {
		cfg.DeviceID = v
	}
	if v := os.Getenv(EnvSpoolPath); v != "" && set(KeySpoolPath, EnvSpoolPath) {
		cfg.SpoolPath = v
	}
}

// flagKeys 把 flag 名映射到配置项键名。
var flagKeys = map[string]string{
	"server":              KeyServerURL,
	"token":               KeyToken,
	"device-id":           KeyDeviceID,
	"spool":               KeySpoolPath,
	"spool-max":           KeySpoolMax,
	"active-interval":     KeyActiveInterval,
	"idle-interval":       KeyIdleInterval,
	"deep-idle-interval":  KeyDeepIdleInterval,
	"deep-idle-threshold": KeyDeepIdleThreshold,
	"input-window":        KeyInputActiveWindow,
	"poll-interval":       KeyPollInterval,
	"http-timeout":        KeyHTTPTimeout,
	"log-level":           KeyLogLevel,
	"log-file":            KeyLogFile,
}

func normalize(cfg *Config) {
	cfg.ServerURL = strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
	cfg.DeviceID = strings.TrimSpace(cfg.DeviceID)
	cfg.LogLevel = strings.ToLower(strings.TrimSpace(cfg.LogLevel))
	cfg.Language = NormalizeLanguage(cfg.Language)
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
	if _, ok := ParseLogLevel(c.LogLevel); !ok {
		return fmt.Errorf("config: unknown log level %q", c.LogLevel)
	}
	return nil
}

// ParseLogLevel 把日志级别名转成 slog.Level；第二返回值表示是否认识该名称。
func ParseLogLevel(s string) (slog.Level, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug, true
	case "info", "":
		return slog.LevelInfo, true
	case "warn":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	default:
		return slog.LevelInfo, false
	}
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
