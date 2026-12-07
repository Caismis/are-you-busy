package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 配置文件格式。
//
// 设计取舍：
//   - 间隔用整数秒而不是 Go duration 字符串，和设置窗口的输入框一致，手改也直观；
//   - 字段可以缺省，缺省项沿用默认值（Default），因此升级客户端新增字段不会破坏旧文件；
//   - token 是明文：文件权限设为 0600，设置窗口里也会明确提示用户。
//
// 文件位置：%APPDATA%\attention-gateway\config.json
// （AGW_CONFIG 可覆盖完整路径，测试和便携部署用）。
const (
	fileVersion = 1
	// configDirName 是 %APPDATA% 下的目录名。
	configDirName = "attention-gateway"
	// configFileName 是文件名。
	configFileName = "config.json"
)

// fileDoc 是配置文件的 JSON 结构。
//
// omitempty 只影响写入；读取时零值表示「该项没有配置」，回落到默认值。
type fileDoc struct {
	Version   int    `json:"version"`
	Language  string `json:"language,omitempty"`
	ServerURL string `json:"serverUrl,omitempty"`
	Token     string `json:"token,omitempty"`
	DeviceID  string `json:"deviceId,omitempty"`
	SpoolPath string `json:"spoolPath,omitempty"`
	SpoolMax  int    `json:"spoolMax,omitempty"`

	ActiveIntervalSeconds    int `json:"activeIntervalSeconds,omitempty"`
	IdleIntervalSeconds      int `json:"idleIntervalSeconds,omitempty"`
	DeepIdleIntervalSeconds  int `json:"deepIdleIntervalSeconds,omitempty"`
	DeepIdleThresholdSeconds int `json:"deepIdleThresholdSeconds,omitempty"`
	InputActiveWindowSeconds int `json:"inputActiveWindowSeconds,omitempty"`
	PollIntervalSeconds      int `json:"pollIntervalSeconds,omitempty"`
	HTTPTimeoutSeconds       int `json:"httpTimeoutSeconds,omitempty"`

	LogLevel string `json:"logLevel,omitempty"`
	LogFile  string `json:"logFile,omitempty"`
}

// Path 返回配置文件路径。
//
// 优先使用 AGW_CONFIG；Windows 上落到 %APPDATA%\attention-gateway\config.json，
// 其他平台用 os.UserConfigDir（容器里跑测试时不会污染用户目录）。
func Path() (string, error) {
	if v := strings.TrimSpace(os.Getenv(EnvConfigPath)); v != "" {
		return v, nil
	}
	if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
		return filepath.Join(appData, configDirName, configFileName), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("config: locate config directory: %w", err)
	}
	return filepath.Join(dir, configDirName, configFileName), nil
}

// LoadFile 读取配置文件，并把缺省字段叠加到 Default() 上。
//
// 文件不存在时返回的错误可以用 errors.Is(err, os.ErrNotExist) 判断。
func LoadFile(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		// 保留 os.ErrNotExist，让调用方能区分「首次运行」和「读失败」。
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, fmt.Errorf("config: open %s: %w", path, os.ErrNotExist)
		}
		return Config{}, fmt.Errorf("config: read %s: %w", path, err)
	}

	var doc fileDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return Config{}, fmt.Errorf("config: parse %s: %w", path, err)
	}
	if doc.Version != 0 && doc.Version != fileVersion {
		return Config{}, fmt.Errorf("config: %s has unsupported version %d (want %d)", path, doc.Version, fileVersion)
	}

	cfg := Default()
	applyDoc(&cfg, doc)
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("config: invalid %s: %w", path, err)
	}
	return cfg, nil
}

// applyDoc 把文件里出现的字段叠加到 cfg 上；零值/空串表示未配置。
func applyDoc(cfg *Config, doc fileDoc) {
	if doc.ServerURL != "" {
		cfg.ServerURL = doc.ServerURL
	}
	if doc.Token != "" {
		cfg.Token = doc.Token
	}
	if doc.DeviceID != "" {
		cfg.DeviceID = doc.DeviceID
	}
	if doc.SpoolPath != "" {
		cfg.SpoolPath = doc.SpoolPath
	}
	if doc.SpoolMax > 0 {
		cfg.SpoolMax = doc.SpoolMax
	}
	if doc.ActiveIntervalSeconds > 0 {
		cfg.ActiveInterval = time.Duration(doc.ActiveIntervalSeconds) * time.Second
	}
	if doc.IdleIntervalSeconds > 0 {
		cfg.IdleInterval = time.Duration(doc.IdleIntervalSeconds) * time.Second
	}
	if doc.DeepIdleIntervalSeconds > 0 {
		cfg.DeepIdleInterval = time.Duration(doc.DeepIdleIntervalSeconds) * time.Second
	}
	if doc.DeepIdleThresholdSeconds > 0 {
		cfg.DeepIdleThreshold = time.Duration(doc.DeepIdleThresholdSeconds) * time.Second
	}
	if doc.InputActiveWindowSeconds > 0 {
		cfg.InputActiveWindow = time.Duration(doc.InputActiveWindowSeconds) * time.Second
	}
	if doc.PollIntervalSeconds > 0 {
		cfg.PollInterval = time.Duration(doc.PollIntervalSeconds) * time.Second
	}
	if doc.HTTPTimeoutSeconds > 0 {
		cfg.HTTPTimeout = time.Duration(doc.HTTPTimeoutSeconds) * time.Second
	}
	if doc.LogLevel != "" {
		cfg.LogLevel = doc.LogLevel
	}
	if doc.LogFile != "" {
		cfg.LogFile = doc.LogFile
	}
	cfg.Language = NormalizeLanguage(doc.Language)
}

// docFromConfig 把运行配置转成文件结构。
func docFromConfig(cfg Config) fileDoc {
	return fileDoc{
		Version:                  fileVersion,
		Language:                 NormalizeLanguage(cfg.Language),
		ServerURL:                cfg.ServerURL,
		Token:                    cfg.Token,
		DeviceID:                 cfg.DeviceID,
		SpoolPath:                cfg.SpoolPath,
		SpoolMax:                 cfg.SpoolMax,
		ActiveIntervalSeconds:    int(cfg.ActiveInterval / time.Second),
		IdleIntervalSeconds:      int(cfg.IdleInterval / time.Second),
		DeepIdleIntervalSeconds:  int(cfg.DeepIdleInterval / time.Second),
		DeepIdleThresholdSeconds: int(cfg.DeepIdleThreshold / time.Second),
		InputActiveWindowSeconds: int(cfg.InputActiveWindow / time.Second),
		PollIntervalSeconds:      int(cfg.PollInterval / time.Second),
		HTTPTimeoutSeconds:       int(cfg.HTTPTimeout / time.Second),
		LogLevel:                 cfg.LogLevel,
		LogFile:                  cfg.LogFile,
	}
}

// SaveFile 原子地写入配置文件。
//
// 先写同目录临时文件再 rename，避免写到一半崩溃留下半个 JSON。
// 临时文件一创建就设为 0600；rename 后再 chmod 一次，防止目标文件原本权限更宽。
// 注意：Windows 的权限模型只映射只读位，0600 在 Windows 上不阻止同用户其他进程读取；
// token 明文的安全性最终依赖用户 profile 目录的 ACL，设置窗口会提示这一点。
func SaveFile(path string, cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	doc := docFromConfig(cfg)
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("config: marshal: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("config: create config directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".config-*.json.tmp")
	if err != nil {
		return fmt.Errorf("config: create temporary config file: %w", err)
	}
	tmpName := tmp.Name()
	// 出错路径上尽力清理临时文件；Close/Rename 成功后 Name 已不存在。
	defer func() { _ = os.Remove(tmpName) }()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("config: set config file permissions: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("config: write config file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("config: sync config file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("config: close config file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("config: replace %s: %w", path, err)
	}
	// rename 之后目标文件继承了临时文件的 0600；这里再 chmod 一次是为了
	// 覆盖部分平台/文件系统在替换时保留旧文件属性的情况。
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("config: set config file permissions on %s: %w", path, err)
	}
	return nil
}
