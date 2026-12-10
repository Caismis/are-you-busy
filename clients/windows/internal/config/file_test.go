package config

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func validConfig(t *testing.T) Config {
	t.Helper()
	cfg := Default()
	cfg.ServerURL = "https://agw.example.com"
	cfg.Token = "s3cret"
	cfg.DeviceID = "win-test"
	cfg.SpoolPath = filepath.Join(t.TempDir(), "spool.jsonl")
	return cfg
}

func TestSaveFileRoundTripAndMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "attention-gateway", "config.json")
	cfg := validConfig(t)
	cfg.Language = LangEN
	cfg.ActiveInterval = 25 * time.Second

	if err := SaveFile(path, cfg); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("config file mode = %o, want 600", perm)
		}
	}

	loaded, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if loaded.ServerURL != cfg.ServerURL || loaded.Token != "s3cret" {
		t.Errorf("round trip lost fields: %+v", loaded)
	}
	if loaded.ActiveInterval != 25*time.Second {
		t.Errorf("ActiveInterval = %v, want 25s", loaded.ActiveInterval)
	}
	if loaded.Language != LangEN {
		t.Errorf("Language = %q, want en", loaded.Language)
	}

	// 临时文件必须清理干净。
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("leftover temporary file: %s", e.Name())
		}
	}
}

func TestLoadFilePartialUsesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"serverUrl":"https://agw.example.com","activeIntervalSeconds":30}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if cfg.ServerURL != "https://agw.example.com" {
		t.Errorf("ServerURL = %q", cfg.ServerURL)
	}
	if cfg.ActiveInterval != 30*time.Second {
		t.Errorf("ActiveInterval = %v", cfg.ActiveInterval)
	}
	if cfg.IdleInterval != Default().IdleInterval {
		t.Errorf("IdleInterval = %v, want default", cfg.IdleInterval)
	}
	if cfg.Language != LangZH {
		t.Errorf("Language = %q, want zh", cfg.Language)
	}
}

func TestLoadFileRejectsBadVersionAndInvalidJSON(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"version": `{"version":99}`,
		"json":    `{oops`,
		"values":  `{"serverUrl":"ftp://x"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name+".json")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadFile(path); err == nil {
				t.Fatal("LoadFile succeeded, want error")
			}
		})
	}
}

func TestLoadPriorityFileEnvFlag(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	fileCfg := validConfig(t)
	fileCfg.ServerURL = "https://file.example.com"
	fileCfg.Token = "file-token"
	fileCfg.DeviceID = "file-device"
	fileCfg.ActiveInterval = 30 * time.Second
	if err := SaveFile(path, fileCfg); err != nil {
		t.Fatal(err)
	}

	t.Setenv(EnvConfigPath, path)
	t.Setenv(EnvServerURL, "https://env.example.com")
	t.Setenv(EnvToken, "env-token")
	t.Setenv(EnvDeviceID, "")
	t.Setenv(EnvSpoolPath, "")

	var buf bytes.Buffer
	res, err := LoadAll([]string{"-server=https://flag.example.com", "-active-interval=40s"}, &buf)
	if err != nil {
		t.Fatalf("LoadAll: %v", err)
	}
	if got := res.Config.ServerURL; got != "https://flag.example.com" {
		t.Errorf("flag should beat env, got %q", got)
	}
	if got := res.Config.Token; got != "env-token" {
		t.Errorf("env should beat file, got %q", got)
	}
	if got := res.Config.DeviceID; got != "file-device" {
		t.Errorf("file should beat default, got %q", got)
	}
	if got := res.Config.ActiveInterval; got != 40*time.Second {
		t.Errorf("flag interval = %v, want 40s", got)
	}
	if got := res.File.ActiveInterval; got != 30*time.Second {
		t.Errorf("file snapshot interval = %v, want 30s", got)
	}
	if !res.Overrides.Has(KeyServerURL) || !res.Overrides.Has(KeyToken) || !res.Overrides.Has(KeyActiveInterval) {
		t.Errorf("overrides = %v, want server/token/active flagged", res.Overrides)
	}
	if res.Overrides.Has(KeyDeviceID) {
		t.Error("empty env var must not count as an override")
	}
}

func TestLoadBrokenFileFallsBackToDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"version":99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvConfigPath, path)
	t.Setenv(EnvServerURL, "")
	t.Setenv(EnvToken, "")
	t.Setenv(EnvDeviceID, "")
	t.Setenv(EnvSpoolPath, "")

	var buf bytes.Buffer
	res, err := LoadAll(nil, &buf)
	if err != nil {
		t.Fatalf("LoadAll: %v", err)
	}
	if res.FileErr == nil {
		t.Fatal("FileErr = nil, want warning")
	}
	if !strings.Contains(buf.String(), "ignoring file and falling back to defaults/env/flags") || !strings.Contains(buf.String(), path) {
		t.Errorf("readable fallback warning not printed: %q", buf.String())
	}
	if res.Config.ServerURL != Default().ServerURL {
		t.Errorf("ServerURL = %q, want default", res.Config.ServerURL)
	}
}

func TestLoadMissingFileIsNotAnError(t *testing.T) {
	t.Setenv(EnvConfigPath, filepath.Join(t.TempDir(), "missing.json"))
	for _, kv := range []string{EnvServerURL, EnvToken, EnvDeviceID, EnvSpoolPath} {
		t.Setenv(kv, "")
	}
	var buf bytes.Buffer
	res, err := LoadAll(nil, &buf)
	if err != nil {
		t.Fatalf("LoadAll: %v", err)
	}
	if !res.FileMissing || res.FileErr != nil {
		t.Errorf("FileMissing=%v FileErr=%v", res.FileMissing, res.FileErr)
	}
	if buf.Len() != 0 {
		t.Errorf("missing file should be silent, got %q", buf.String())
	}
}

func TestPathUsesAppData(t *testing.T) {
	appData := t.TempDir()
	t.Setenv(EnvConfigPath, "")
	t.Setenv("APPDATA", appData)
	path, err := Path()
	if err != nil {
		t.Fatalf("Path: %v", err)
	}
	want := filepath.Join(appData, "attention-gateway", "config.json")
	if path != want {
		t.Errorf("Path() = %q, want %q", path, want)
	}

	t.Setenv(EnvConfigPath, "/tmp/elsewhere.json")
	if path, _ := Path(); path != "/tmp/elsewhere.json" {
		t.Errorf("AGW_CONFIG should win, got %q", path)
	}
}

func TestNormalizeLanguage(t *testing.T) {
	cases := map[string]string{"": LangZH, "zh": LangZH, "EN": LangEN, "en-US": LangEN, "fr": LangZH}
	for in, want := range cases {
		if got := NormalizeLanguage(in); got != want {
			t.Errorf("NormalizeLanguage(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateRejectsUnknownLogLevel(t *testing.T) {
	cfg := Default()
	cfg.LogLevel = "verbose"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "log level") {
		t.Fatalf("Validate() = %v, want log level error", err)
	}
}
