package settings

import (
	"bytes"
	"image/png"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/attention-gateway/client-windows/internal/config"
)

func configuredConfig() config.Config {
	cfg := config.Default()
	cfg.ServerURL = "https://gateway.example.com"
	cfg.Token = "secret-token"
	cfg.DeviceID = "win-desk-01"
	return cfg
}

func TestClassifyTrayStates(t *testing.T) {
	now := testNow
	tests := []struct {
		name string
		cfg  config.Config
		st   Status
		want TrayState
	}{
		{
			name: "blank token is unconfigured even if no error",
			cfg:  func() config.Config { c := configuredConfig(); c.Token = ""; return c }(),
			st:   Status{},
			want: TrayUnconfigured,
		},
		{
			name: "configured but last communication failed",
			cfg:  configuredConfig(),
			st:   Status{Connected: false, LastError: "connection refused"},
			want: TrayDisconnected,
		},
		{
			name: "configured before first communication is waiting",
			cfg:  configuredConfig(),
			st:   Status{},
			want: TrayWaiting,
		},
		{
			name: "connected without any report is stale",
			cfg:  configuredConfig(),
			st:   Status{Connected: true},
			want: TrayStale,
		},
		{
			name: "connected report older than two deep-idle intervals is stale",
			cfg:  configuredConfig(),
			st:   Status{Connected: true, LastReport: now.Add(-31 * time.Minute)},
			want: TrayStale,
		},
		{
			name: "connected recent report is ok",
			cfg:  configuredConfig(),
			st:   Status{Connected: true, LastReport: now.Add(-5 * time.Minute)},
			want: TrayOK,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyTray(tc.cfg, tc.st, now); got != tc.want {
				t.Fatalf("ClassifyTray = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTraySummaryContentsAndLength(t *testing.T) {
	cfg := configuredConfig()
	st := Status{Connected: true, LastReport: testNow.Add(-12 * time.Second), SpoolCount: 3}
	state, tip := TraySummary(LangZH, cfg, st, testNow)
	if state != TrayOK {
		t.Fatalf("state = %v", state)
	}
	for _, want := range []string{"已连接，上报正常", "最近上报: 12 秒前", "本地缓存 3 条"} {
		if !bytes.Contains([]byte(tip), []byte(want)) {
			t.Errorf("tooltip missing %q: %q", want, tip)
		}
	}
	if n := len(utf16.Encode([]rune(tip))); n >= 128 {
		t.Errorf("tooltip uses %d UTF-16 units, over Windows 128 limit: %q", n, tip)
	}

	st.SpoolCount = 0
	_, emptyTip := TraySummary(LangZH, cfg, st, testNow)
	if !strings.Contains(emptyTip, "本地缓存 0 条") {
		t.Fatalf("empty tray spool should still expose the numeric count, got %q", emptyTip)
	}
}

func TestTrayIconsUseDistinctShapes(t *testing.T) {
	decode := func(state TrayState) [][]uint8 {
		t.Helper()
		data, err := trayIconPNG(state)
		if err != nil {
			t.Fatalf("trayIconPNG(%v): %v", state, err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("decode tray icon: %v", err)
		}
		alpha := make([][]uint8, 32)
		for y := 0; y < 32; y++ {
			alpha[y] = make([]uint8, 32)
			for x := 0; x < 32; x++ {
				_, _, _, a := img.At(x, y).RGBA()
				alpha[y][x] = uint8(a >> 8)
			}
		}
		return alpha
	}
	at := func(a [][]uint8, x, y int) bool { return a[y][x] != 0 }

	ok := decode(TrayOK)
	waiting := decode(TrayWaiting)
	unconfigured := decode(TrayUnconfigured)
	disconnected := decode(TrayDisconnected)
	stale := decode(TrayStale)

	// 这些采样点分别命中各形状的定义差异，不是靠颜色区分。
	if !at(ok, 16, 16) || at(waiting, 16, 16) {
		t.Errorf("circle/ring center pixels do not distinguish normal from waiting")
	}
	if !at(unconfigured, 2, 2) || at(ok, 2, 2) {
		t.Errorf("square corner pixel does not distinguish unconfigured from normal")
	}
	if !at(disconnected, 4, 27) || at(ok, 4, 27) {
		t.Errorf("triangle lower edge pixel does not distinguish disconnected from normal")
	}
	if at(stale, 16, 2) || !at(ok, 16, 2) || !at(stale, 16, 16) {
		t.Errorf("diamond top/center pixels do not distinguish stale from normal")
	}
}

func TestTraySummaryMatchesRenderedSettingsStatus(t *testing.T) {
	// ui.NewTester 在 Linux 上真实渲染同一棵设置 UI；这里验证托盘摘要读的
	// 是同一份运行时状态，而不是另一套会漂移的字段。
	f := newFixture(t, config.Overrides{})
	f.status.st = Status{Connected: true, LastReport: testNow.Add(-12 * time.Second), SpoolCount: 3}
	tt := f.render(t)

	state, tip := TraySummary(LangZH, f.store.Get(), f.status.st, testNow)
	if state != TrayOK {
		t.Fatalf("tray state = %v", state)
	}
	if !tt.HasText(T(LangZH, MsgStatusConnected)) || !tt.HasText("本地缓存 3 条") {
		t.Fatalf("rendered settings status missing expected text: %q", tt.Texts())
	}
	for _, want := range []string{"已连接，上报正常", "本地缓存 3 条"} {
		if !bytes.Contains([]byte(tip), []byte(want)) {
			t.Errorf("tooltip missing rendered-state evidence %q: %q", want, tip)
		}
	}
}
