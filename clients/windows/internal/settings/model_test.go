package settings

import (
	"strings"
	"testing"
	"time"

	"github.com/attention-gateway/client-windows/internal/config"
)

func baseConfig() config.Config {
	cfg := config.Default()
	cfg.ServerURL = "https://agw.example.com"
	cfg.DeviceID = "win-test"
	return cfg
}

func TestFormFromConfig(t *testing.T) {
	cfg := baseConfig()
	cfg.ActiveInterval = 25 * time.Second
	cfg.IdleInterval = 65 * time.Second
	cfg.DeepIdleInterval = 6 * time.Minute
	cfg.PollInterval = 12 * time.Second
	cfg.LogLevel = "warn"
	cfg.Language = "en"
	form := FormFromConfig(cfg)
	if form.ServerURL != cfg.ServerURL || form.ActiveSeconds != "25" || form.DeepIdleSeconds != "360" {
		t.Errorf("form = %+v", form)
	}
	if form.LogLevelIndex != 2 || form.Language != LangEN {
		t.Errorf("log/language = %d/%q", form.LogLevelIndex, form.Language)
	}
}

func TestBuildConfigValid(t *testing.T) {
	form := Form{
		ServerURL:       " https://agw.example.com/ ",
		Token:           " tok ",
		DeviceID:        " win-1 ",
		ActiveSeconds:   "20",
		IdleSeconds:     "60",
		DeepIdleSeconds: "300",
		PollSeconds:     "15",
		LogLevelIndex:   0,
		Language:        LangEN,
	}
	cfg, err := BuildConfig(form, baseConfig())
	if err != nil {
		t.Fatalf("BuildConfig: %v", err)
	}
	if cfg.ServerURL != "https://agw.example.com" || cfg.Token != "tok" || cfg.DeviceID != "win-1" {
		t.Errorf("normalization failed: %+v", cfg)
	}
	if cfg.ActiveInterval != 20*time.Second || cfg.PollInterval != 15*time.Second || cfg.LogLevel != "debug" {
		t.Errorf("intervals/log level = %+v", cfg)
	}
	if cfg.Language != string(LangEN) {
		t.Errorf("language = %q", cfg.Language)
	}
	// 非界面字段沿用 base。
	if cfg.SpoolPath != baseConfig().SpoolPath || cfg.SpoolMax != baseConfig().SpoolMax {
		t.Errorf("base fields lost: %+v", cfg)
	}
}

func TestBuildConfigValidation(t *testing.T) {
	base := baseConfig()
	valid := Form{
		ServerURL:       "https://agw.example.com",
		DeviceID:        "win-1",
		ActiveSeconds:   "20",
		IdleSeconds:     "60",
		DeepIdleSeconds: "300",
		PollSeconds:     "15",
		LogLevelIndex:   1,
		Language:        LangZH,
	}
	cases := []struct {
		name  string
		mut   func(*Form)
		key   MsgKey
		field Field
	}{
		{"empty server", func(f *Form) { f.ServerURL = "" }, MsgErrServerRequired, 0},
		{"bad url", func(f *Form) { f.ServerURL = "agw.example.com" }, MsgErrServerURL, 0},
		{"bad scheme", func(f *Form) { f.ServerURL = "ftp://x" }, MsgErrServerURL, 0},
		{"empty device", func(f *Form) { f.DeviceID = "" }, MsgErrDeviceRequired, 0},
		{"non integer", func(f *Form) { f.ActiveSeconds = "20s" }, MsgErrIntervalInteger, FieldActive},
		{"zero", func(f *Form) { f.PollSeconds = "0" }, MsgErrIntervalPositive, FieldPoll},
		{"negative", func(f *Form) { f.IdleSeconds = "-1" }, MsgErrIntervalPositive, FieldIdle},
		{"inverted", func(f *Form) { f.ActiveSeconds = "120" }, MsgErrIntervalOrder, 0},
		{"too aggressive", func(f *Form) {
			f.ActiveSeconds = "4"
			f.IdleSeconds = "60"
		}, MsgErrActiveTooSmall, 0},
		{"bad log level", func(f *Form) { f.LogLevelIndex = 9 }, MsgErrLogLevel, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			form := valid
			tc.mut(&form)
			_, err := BuildConfig(form, base)
			ve, ok := err.(*ValidationError)
			if !ok {
				t.Fatalf("error = %T %v, want *ValidationError", err, err)
			}
			if ve.Key != tc.key {
				t.Errorf("key = %q, want %q", ve.Key, tc.key)
			}
			if tc.field != 0 && (!ve.HasField || ve.Field != tc.field) {
				t.Errorf("field = %v/%v, want %v", ve.HasField, ve.Field, tc.field)
			}
			if msg := ve.Message(LangEN); msg == "" {
				t.Errorf("empty localized message for %q", tc.key)
			}
		})
	}
}

func TestValidationErrorMessagesAreBilingual(t *testing.T) {
	err := &ValidationError{Key: MsgErrIntervalInteger, HasField: true, Field: FieldPoll}
	zh := err.Message(LangZH)
	en := err.Message(LangEN)
	if !strings.Contains(zh, "通知拉取间隔") || !strings.Contains(zh, "整数秒") {
		t.Errorf("zh message = %q", zh)
	}
	if !strings.Contains(en, "Notification poll interval") || !strings.Contains(en, "whole number") {
		t.Errorf("en message = %q", en)
	}
}
