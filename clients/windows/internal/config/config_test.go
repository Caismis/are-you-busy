package config

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// isolateEnv 清空所有配置来源，并把配置文件指到临时目录，
// 保证单元测试不受开发机上的真实配置影响。
func isolateEnv(t *testing.T) {
	t.Helper()
	t.Setenv(EnvServerURL, "")
	t.Setenv(EnvToken, "")
	t.Setenv(EnvDeviceID, "")
	t.Setenv(EnvSpoolPath, "")
	t.Setenv(EnvConfigPath, filepath.Join(t.TempDir(), "config.json"))
}

func load(t *testing.T, args ...string) (Config, error) {
	t.Helper()
	isolateEnv(t)
	var buf bytes.Buffer
	return Load(args, &buf)
}

func TestDefaults(t *testing.T) {
	cfg, err := load(t)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ServerURL != "http://127.0.0.1:8787" {
		t.Errorf("ServerURL = %q", cfg.ServerURL)
	}
	if !strings.HasPrefix(cfg.DeviceID, "win-") {
		t.Errorf("DeviceID = %q", cfg.DeviceID)
	}
	if cfg.ActiveInterval != 20*time.Second {
		t.Errorf("ActiveInterval = %v", cfg.ActiveInterval)
	}
	if cfg.SpoolPath == "" {
		t.Error("SpoolPath is empty")
	}
}

func TestEnvAndFlags(t *testing.T) {
	t.Setenv(EnvServerURL, "https://agw.example.com/")
	t.Setenv(EnvToken, "s3cret")
	t.Setenv(EnvDeviceID, "win-office")
	t.Setenv(EnvSpoolPath, filepath.Join(t.TempDir(), "spool.jsonl"))

	cfg, err := Load([]string{"-active-interval=30s", "-log-level=debug"}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ServerURL != "https://agw.example.com" {
		t.Errorf("ServerURL = %q (trailing slash should be trimmed)", cfg.ServerURL)
	}
	if cfg.Token != "s3cret" || cfg.DeviceID != "win-office" {
		t.Errorf("env not applied: %+v", cfg)
	}
	if cfg.ActiveInterval != 30*time.Second {
		t.Errorf("flag should override default: %v", cfg.ActiveInterval)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q", cfg.LogLevel)
	}
}

func TestValidateRejectsBadConfig(t *testing.T) {
	base := Default()
	cases := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"empty server", func(c *Config) { c.ServerURL = "" }, "server url is required"},
		{"bad scheme", func(c *Config) { c.ServerURL = "ftp://x" }, "http(s)"},
		{"no host", func(c *Config) { c.ServerURL = "http://" }, "no host"},
		{"empty device", func(c *Config) { c.DeviceID = "" }, "device id"},
		{"empty spool", func(c *Config) { c.SpoolPath = "" }, "spool path"},
		{"zero spool max", func(c *Config) { c.SpoolMax = 0 }, "spool max"},
		{"zero interval", func(c *Config) { c.IdleInterval = 0 }, "idle interval"},
		{"inverted intervals", func(c *Config) {
			c.ActiveInterval = 2 * time.Minute
			c.IdleInterval = time.Minute
		}, "active <= idle"},
		{"too aggressive", func(c *Config) { c.ActiveInterval = time.Second }, "too aggressive"},
		{"zero input window", func(c *Config) { c.InputActiveWindow = 0 }, "input window"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			tc.mutate(&cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("Validate() = nil, want error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want containing %q", err, tc.want)
			}
		})
	}
}

func TestUnexpectedArgs(t *testing.T) {
	if _, err := load(t, "serve"); err == nil {
		t.Fatal("expected error for positional args")
	}
}

func TestProbeAndVersionFlags(t *testing.T) {
	cfg, err := load(t, "-probe", "-version")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Probe || !cfg.Version {
		t.Errorf("flags not parsed: %+v", cfg)
	}
}

func TestOverrideSourcesAreTracked(t *testing.T) {
	isolateEnv(t)
	t.Setenv(EnvToken, "env-token")
	res, err := LoadAll([]string{"-server=https://flag.example.com"}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("LoadAll: %v", err)
	}
	if !res.EnvOverrides.Has(KeyToken) || res.FlagOverrides.Has(KeyToken) {
		t.Errorf("token should be env-only: env=%v flag=%v", res.EnvOverrides, res.FlagOverrides)
	}
	if !res.FlagOverrides.Has(KeyServerURL) || res.EnvOverrides.Has(KeyServerURL) {
		t.Errorf("server should be flag-only: env=%v flag=%v", res.EnvOverrides, res.FlagOverrides)
	}

	store := NewStoreWithSources(res.Path, res.File, res.Config, res.Overrides, res.EnvOverrides, res.FlagOverrides)
	locks := store.Locks()
	if l := locks[KeyToken]; !l.Env || l.Flag {
		t.Errorf("token lock = %+v", l)
	}
	if l := locks[KeyServerURL]; l.Env || !l.Flag {
		t.Errorf("server lock = %+v", l)
	}
	if _, ok := locks[KeyDeviceID]; ok {
		t.Errorf("device id should not be locked: %v", locks)
	}
}
