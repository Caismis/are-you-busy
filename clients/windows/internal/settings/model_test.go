package settings

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/attention-gateway/client-windows/internal/config"
)

func TestDictionariesMatch(t *testing.T) {
	zh, en := dictionaries[LangZH], dictionaries[LangEN]
	if len(zh) == 0 {
		t.Fatal("empty dictionary")
	}
	for key := range zh {
		if _, ok := en[key]; !ok {
			t.Errorf("missing English text for %q", key)
		}
	}
	for key := range en {
		if _, ok := zh[key]; !ok {
			t.Errorf("missing Chinese text for %q", key)
		}
	}
	for key, text := range zh {
		if strings.TrimSpace(text) == "" {
			t.Errorf("empty Chinese text for %q", key)
		}
		if !Has(LangZH, key) || !Has(LangEN, key) {
			t.Errorf("Has() lied about %q", key)
		}
	}
}

func TestDesignTokensMatchSpec(t *testing.T) {
	// docs/DESIGN.md 的配色表：改这里必须同步改规范。
	pairs := []struct{ light, dark, wantLight, wantDark string }{
		{hexAccent, hexAccentDark, "#0F6CBD", "#479EF5"},
		{hexSuccess, hexSuccessDark, "#14743A", "#4ADE80"},
		{hexWarning, hexWarningDark, "#B45309", "#FBBF24"},
		{hexDanger, hexDangerDark, "#B91C1C", "#F87171"},
		{hexBackground, hexBackgroundDark, "#F5F5F5", "#141414"},
		{hexCard, hexCardDark, "#FFFFFF", "#1E1E1E"},
		{hexControl, hexControlDark, "#FFFFFF", "#2A2A2A"},
		{hexBorder, hexBorderDark, "#E0E0E0", "#333333"},
		{hexText, hexTextDark, "#1A1A1A", "#EDEDED"},
		{hexTextMuted, hexTextMutedDark, "#666666", "#A0A0A0"},
	}
	for _, p := range pairs {
		if p.light != p.wantLight || p.dark != p.wantDark {
			t.Errorf("%s/%s != spec %s/%s", p.light, p.dark, p.wantLight, p.wantDark)
		}
	}
	// 尺度：控件 32px、控件圆角 6、卡片圆角 8、间距基数为 4 的倍数。
	if controlHeight != 32 || radiusControl != 6 || radiusCard != 8 {
		t.Errorf("control height %.0f / radius %.0f / card radius %.0f", controlHeight, radiusControl, radiusCard)
	}
	for _, sp := range []float64{space1, space2, space3, space4, space6, space8} {
		if int(sp)%4 != 0 {
			t.Errorf("spacing %.0f is not a multiple of 4", sp)
		}
	}
}

func TestBuildConfigValid(t *testing.T) {
	base := config.Default()
	d := Draft{
		ServerURL: " https://gw.example.com/ ",
		Token:     " tok ",
		DeviceID:  " desk ",
		Active:    "20",
		Idle:      "60",
		DeepIdle:  "300",
		Poll:      "15",
		LogLevel:  "WARN",
		Language:  LangEN,
	}
	cfg, err := BuildConfig(d, base)
	if err != nil {
		t.Fatalf("BuildConfig: %v", err)
	}
	if cfg.ServerURL != "https://gw.example.com" || cfg.Token != "tok" || cfg.DeviceID != "desk" {
		t.Errorf("normalization: %+v", cfg)
	}
	if cfg.ActiveInterval != 20*time.Second || cfg.PollInterval != 15*time.Second || cfg.LogLevel != "warn" {
		t.Errorf("intervals/log = %+v", cfg)
	}
	if cfg.Language != string(LangEN) {
		t.Errorf("language = %q", cfg.Language)
	}
	if cfg.SpoolPath != base.SpoolPath {
		t.Error("non-GUI fields should come from base")
	}
}

func TestBuildConfigErrors(t *testing.T) {
	base := config.Default()
	valid := Draft{
		ServerURL: "https://gw.example.com", Token: "tok", DeviceID: "desk",
		Active: "20", Idle: "60", DeepIdle: "300", Poll: "15", LogLevel: "info",
	}
	cases := []struct {
		name string
		mut  func(*Draft)
		key  MsgKey
	}{
		{"empty server", func(d *Draft) { d.ServerURL = "" }, MsgErrServerRequired},
		{"bad url", func(d *Draft) { d.ServerURL = "gw.example.com" }, MsgErrServerURL},
		{"empty token", func(d *Draft) { d.Token = " " }, MsgErrTokenRequired},
		{"empty device", func(d *Draft) { d.DeviceID = " " }, MsgErrDeviceRequired},
		{"non integer", func(d *Draft) { d.Active = "20s" }, MsgErrIntervalInteger},
		{"zero", func(d *Draft) { d.Poll = "0" }, MsgErrIntervalPositive},
		{"inverted", func(d *Draft) { d.Active = "120" }, MsgErrIntervalOrder},
		{"too fast", func(d *Draft) { d.Active = "4" }, MsgErrActiveTooSmall},
		{"bad log level", func(d *Draft) { d.LogLevel = "verbose" }, MsgErrLogLevel},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := valid
			tc.mut(&d)
			_, err := BuildConfig(d, base)
			ve, ok := err.(*ValidationError)
			if !ok {
				t.Fatalf("error = %T %v, want *ValidationError", err, err)
			}
			if ve.Key != tc.key {
				t.Errorf("key = %q, want %q", ve.Key, tc.key)
			}
			// 错误要说清下一步：中文和英文都不能是空串，也不能把
			// 不需要插入字段名的文案渲染成 fmt 的 EXTRA 诊断。
			zh, en := ve.Message(LangZH), ve.Message(LangEN)
			if zh == "" || en == "" {
				t.Errorf("missing localized message for %q", tc.key)
			}
			if strings.Contains(zh, "%!(EXTRA") || strings.Contains(en, "%!(EXTRA") {
				t.Errorf("message has fmt EXTRA output for %q: zh=%q en=%q", tc.key, zh, en)
			}
			if tc.key == MsgErrTokenRequired && zh != "请填写访问凭证" {
				t.Errorf("token-required message = %q", zh)
			}
		})
	}
}

func TestRangeSnap(t *testing.T) {
	iv := IntervalActive
	if got := iv.snap(3); got != 5 {
		t.Errorf("snap(3) = %v, want 5", got)
	}
	if got := iv.snap(1000); got != iv.Max {
		t.Errorf("snap(1000) = %v, want max", got)
	}
	if got := iv.snap(42); got != 40 {
		t.Errorf("snap(42) = %v, want 40", got)
	}
}

func TestDefaultsKeepLanguage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	fileCfg := config.Default()
	fileCfg.SpoolPath = filepath.Join(filepath.Dir(path), "spool.jsonl")
	if err := config.SaveFile(path, fileCfg); err != nil {
		t.Fatal(err)
	}
	store := config.NewStore(path, fileCfg, fileCfg, config.Overrides{})
	ctrl, err := NewController(ControllerOptions{Store: store, Tester: &fakeTester{}})
	if err != nil {
		t.Fatal(err)
	}
	ctrl.SetLanguage(LangEN)
	d := ctrl.Defaults()
	if d.Language != LangEN {
		t.Errorf("defaults changed the language to %q", d.Language)
	}
	if d.ServerURL != config.Default().ServerURL {
		t.Errorf("server = %q", d.ServerURL)
	}
}

// 窗口默认高度是 720：内容（约 890 DIP）超出时靠滚动到达危险区，
// 所以打开时不会把状态条或连接分组挤出首屏的一半以上。
func TestContentFitsInReasonableScroll(t *testing.T) {
	const contentHeight = 890.0 // 由 Tester 实测（见 panel_test.go 的滚动测试）
	if over := contentHeight - windowHeight; over > windowHeight/2 {
		t.Errorf("content exceeds the window by %.0f, more than half a screen", over)
	}
	if windowWidth < windowMinW || windowHeight < windowMinH {
		t.Errorf("default window %dx%d is under its minimum", windowWidth, windowHeight)
	}
}
