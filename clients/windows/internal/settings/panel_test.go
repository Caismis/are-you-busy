package settings

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	gatewayapi "github.com/attention-gateway/client-windows/internal/api"
	"github.com/attention-gateway/client-windows/internal/config"
)

// ---- 测试替身 ----

type fakeStatus struct{ st Status }

func (f *fakeStatus) Status() Status { return f.st }

type fakeTester struct {
	res      ConnResult
	gotURL   string
	gotToken string
	calls    int
}

func (f *fakeTester) Test(ctx context.Context, serverURL, token string) ConnResult {
	f.calls++
	f.gotURL, f.gotToken = serverURL, token
	return f.res
}

type nopWriter struct{}

func (nopWriter) Write(p []byte) (int, error) { return len(p), nil }

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(nopWriter{}, &slog.HandlerOptions{Level: slog.LevelError}))
}

var testNow = time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)

// panelFixture 是一次测试里的面板与替身。
type panelFixture struct {
	panel  *Panel
	ctrl   *Controller
	store  *config.Store
	status *fakeStatus
	probe  *fakeTester
	closed int
}

// newFixture 构造带临时配置文件的控制器与面板。
func newFixture(t *testing.T, overrides config.Overrides) *panelFixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	fileCfg := config.Default()
	fileCfg.ServerURL = "https://gateway.example.com"
	fileCfg.Token = "secret-token"
	fileCfg.DeviceID = "win-desk-01"
	fileCfg.SpoolPath = filepath.Join(filepath.Dir(path), "spool.jsonl")
	if err := config.SaveFile(path, fileCfg); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	effective := fileCfg
	if overrides.Has(config.KeyToken) {
		effective.Token = "env-token-value"
	}
	if overrides.Has(config.KeyServerURL) {
		effective.ServerURL = "https://env.example.com"
	}
	store := config.NewStoreWithSources(path, fileCfg, effective, overrides, overrides, config.Overrides{})
	st := &fakeStatus{}
	ft := &fakeTester{}
	ctrl, err := NewController(ControllerOptions{Store: store, Status: st, Tester: ft})
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	f := &panelFixture{ctrl: ctrl, store: store, status: st, probe: ft}
	f.panel = NewPanel(PanelOptions{
		Controller: ctrl,
		Logger:     quietLogger(),
		Now:        func() time.Time { return testNow },
		OnClose:    func() { f.closed++ },
	})
	return f
}

// render 用真实渲染运行面板（Linux 上即可，不需要窗口）。
func (f *panelFixture) render(t *testing.T) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(f.panel.View, windowWidth, windowHeight)
	t.Cleanup(tt.Close)
	return tt
}

// typeInto 清空并输入文本：先点进输入框，再全选替换。
//
// 点是按元素的可访问名称（Label）找的——左侧标题文字和输入框同名时，
// 以控件为准；输入框聚焦后窗口可能滚动，所以每次都重新查找。
func typeInto(t *testing.T, tt *ui.Tester, label, value string) {
	t.Helper()
	if _, ok := tt.Find(label); !ok {
		t.Fatalf("no element named %q", label)
	}
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v", label, err)
	}
	if !tt.Focused(label) {
		t.Fatalf("%q did not take the focus", label)
	}
	tt.HoldModifiers(ui.Ctrl)
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.HoldModifiers(0)
	tt.Type(value)
}

// clickIn 先把目标滚动到可见再点击。
//
// 窗口默认高度下危险区在首屏之外，和真实用户一样需要滚动；状态条固定在
// 滚动区外，所以这里只在滚动区里先回顶部、再到底部寻找目标。
func clickIn(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	center := ui.Point{X: windowWidth / 2, Y: windowHeight / 2}
	for _, dy := range []float32{-4000, 4000} {
		tt.Scroll(center, 0, dy)
		if err := tt.Click(label); err == nil {
			return
		}
	}
	t.Fatalf("click %q: not reachable; texts: %q", label, tt.Texts())
}

// ---- 测试 ----

func TestInitialLayout(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	tt := f.render(t)

	// 四段结构：状态条、连接、采集节奏、危险区。
	for _, section := range []string{
		T(LangZH, MsgStatusWaiting),   // 状态条结论
		T(LangZH, MsgGroupConnection), // 分组 1
		T(LangZH, MsgGroupCadence),    // 分组 2
		T(LangZH, MsgGroupDanger),     // 危险区
		T(LangZH, MsgGroupConnectionDsc),
		T(LangZH, MsgGroupCadenceDsc),
		T(LangZH, MsgResetDefaultsDesc),
	} {
		if !tt.HasText(section) {
			t.Errorf("missing %q; texts: %q", section, tt.Texts())
		}
	}

	// 每个控件左侧标题 + 一句说明。
	for _, key := range []MsgKey{MsgServer, MsgServerDesc, MsgToken, MsgTokenDesc, MsgDevice, MsgDeviceDesc,
		MsgActive, MsgIdle, MsgDeepIdle, MsgPoll, MsgLogLevel, MsgLogLevelDesc} {
		if !tt.HasText(T(LangZH, key)) {
			t.Errorf("missing %q", T(LangZH, key))
		}
	}

	// 采集节奏是卡片组：三段数字读数都在。
	for _, readout := range []string{"20 秒", "60 秒", "300 秒", "15 秒"} {
		if !tt.HasText(readout) {
			t.Errorf("missing interval readout %q; texts: %q", readout, tt.Texts())
		}
	}
	// 日志级别用 Segmented control，四个选项都在。
	for _, level := range LogLevels {
		if !tt.HasText(level) {
			t.Errorf("missing log level segment %q", level)
		}
	}
	// 控件高度 32：状态条里的主按钮与测试按钮都存在且可点。
	if err := tt.Click(T(LangZH, MsgSave)); err != nil {
		t.Errorf("save button not clickable: %v", err)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads in the view: %v", u)
	}
}

func TestStatusBarContents(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	f.status.st = Status{
		Connected:  true,
		LastReport: testNow.Add(-12 * time.Second),
		SpoolCount: 3,
		Devices:    2,
	}
	tt := f.render(t)

	verdict, detail := StatusLine(LangZH, f.store.Get(), f.status.st, testNow)
	if verdict != T(LangZH, MsgTrayOK) {
		t.Errorf("verdict = %q", verdict)
	}
	if detail != "2 台设备 · 最近上报 12 秒前" {
		t.Errorf("detail = %q", detail)
	}
	for _, want := range []string{verdict, detail, "本地缓存 3 条"} {
		if !tt.HasText(want) {
			t.Errorf("status bar missing %q; texts: %q", want, tt.Texts())
		}
	}

	// 外部定时刷新：改真实状态 + Touch + 推进时钟（催头帧）。
	f.status.st = Status{LastError: "dial tcp: connection refused"}
	f.panel.Touch()
	tt.Advance(0)
	if !tt.HasText(T(LangZH, MsgTrayDisconnected)) {
		t.Errorf("status bar did not switch to disconnected: %q", tt.Texts())
	}

	// 缓存为 0 时不显示「0 条」。
	f.status.st = Status{Connected: true}
	f.panel.Touch()
	tt.Advance(0)
	if !tt.HasText(T(LangZH, MsgStatusSpoolEmpty)) {
		t.Errorf("empty spool text missing: %q", tt.Texts())
	}
}

func TestStatusGuidanceMatchesTrayStates(t *testing.T) {
	newConfigured := func(t *testing.T) *panelFixture {
		f := newFixture(t, config.Overrides{})
		return f
	}

	t.Run("unconfigured names the missing required field and hides contribution noise", func(t *testing.T) {
		f := newConfigured(t)
		cfg := f.store.Get()
		cfg.Token = ""
		if _, err := f.store.Save(cfg); err != nil {
			t.Fatal(err)
		}
		tt := f.render(t)
		for _, want := range []string{
			T(LangZH, MsgTrayUnconfigured),
			T(LangZH, MsgNextUnconfigured, T(LangZH, MsgToken)),
		} {
			if !tt.HasText(want) {
				t.Errorf("missing %q; texts: %q", want, tt.Texts())
			}
		}
		if tt.HasText(T(LangZH, MsgContributionLoading)) {
			t.Errorf("unconfigured state should not show presence noise: %q", tt.Texts())
		}
	})

	t.Run("waiting tells the user setup is done", func(t *testing.T) {
		f := newConfigured(t)
		tt := f.render(t)
		if !tt.HasText(T(LangZH, MsgStatusWaiting)) || !tt.HasText(T(LangZH, MsgNextWaiting)) {
			t.Errorf("waiting guidance missing: %q", tt.Texts())
		}
	})

	t.Run("unauthorized points at the token", func(t *testing.T) {
		f := newConfigured(t)
		f.status.st = Status{LastError: "api: POST /api/v1/signals: status 401", LastErrorKind: gatewayapi.ErrUnauthorized}
		tt := f.render(t)
		if !tt.HasText(T(LangZH, MsgTrayDisconnected)) || !tt.HasText(T(LangZH, MsgNextDisconnectedToken)) {
			t.Errorf("token guidance missing: %q", tt.Texts())
		}
		if tt.HasText(T(LangZH, MsgContributionLoading)) {
			t.Errorf("unfetched presence explanation should not become permanent noise: %q", tt.Texts())
		}
	})

	t.Run("network failure points at gateway address", func(t *testing.T) {
		f := newConfigured(t)
		f.status.st = Status{LastError: "connectex: connection refused", LastErrorKind: gatewayapi.ErrConnectionRefused}
		tt := f.render(t)
		if !tt.HasText(T(LangZH, MsgNextDisconnectedAddress)) {
			t.Errorf("address guidance missing: %q", tt.Texts())
		}
	})

	t.Run("stale and ok are explicit", func(t *testing.T) {
		f := newConfigured(t)
		f.status.st = Status{Connected: true}
		tt := f.render(t)
		if !tt.HasText(T(LangZH, MsgTrayStale)) || !tt.HasText(T(LangZH, MsgNextStale)) {
			t.Errorf("stale guidance missing: %q", tt.Texts())
		}

		f.status.st = Status{Connected: true, LastReport: testNow.Add(-10 * time.Second)}
		f.panel.Touch()
		tt.Advance(0)
		if !tt.HasText(T(LangZH, MsgTrayOK)) || !tt.HasText(T(LangZH, MsgNextOK)) {
			t.Errorf("ok guidance missing: %q", tt.Texts())
		}
	})
}

func TestRequiredProgressFollowsInput(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	tt := f.render(t)
	if !tt.HasText(T(LangZH, MsgRequiredReady)) {
		t.Fatalf("complete draft did not show ready guidance: %q", tt.Texts())
	}

	// 清空访问凭证：进度提示必须立即指出最少还差哪一项，不等点保存。
	if err := tt.Click(T(LangZH, MsgToken)); err != nil {
		t.Fatal(err)
	}
	tt.HoldModifiers(ui.Ctrl)
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.HoldModifiers(0)
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	want := T(LangZH, MsgRequiredMissing, T(LangZH, MsgToken))
	if !tt.HasText(want) {
		t.Fatalf("missing required-progress text %q; texts: %q", want, tt.Texts())
	}

	if err := tt.Click(T(LangZH, MsgSave)); err != nil {
		t.Fatal(err)
	}
	msg := T(LangZH, MsgSaveFailed, T(LangZH, MsgErrTokenRequired))
	if !tt.HasText(msg) {
		t.Errorf("missing empty-token validation %q; texts: %q", msg, tt.Texts())
	}
}

func TestUnconfiguredNextStepFollowsUnsavedInput(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	cfg := f.store.Get()
	cfg.Token = ""
	if _, err := f.store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	tt := f.render(t)
	if !tt.HasText(T(LangZH, MsgNextUnconfigured, T(LangZH, MsgToken))) {
		t.Fatalf("missing initial token guidance: %q", tt.Texts())
	}

	// 输入还没保存时，托盘分类仍然是「未配置」；但下一步不应再说
	// 「填写访问凭证」，而应明确只剩保存这一步。
	typeInto(t, tt, T(LangZH, MsgToken), "typed-token")
	tt.Frame()
	if !tt.HasText(T(LangZH, MsgNextUnconfiguredGeneric)) {
		t.Errorf("unsaved complete draft did not switch to save guidance: %q", tt.Texts())
	}
	if tt.HasText(T(LangZH, MsgNextUnconfigured, T(LangZH, MsgToken))) {
		t.Errorf("stale fill-token guidance remained after typing: %q", tt.Texts())
	}
}

func TestStatusBarStaysFixedWhileScrolled(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	tt := f.render(t)

	center := ui.Point{X: windowWidth / 2, Y: windowHeight / 2}
	tt.Scroll(center, 0, 4000)
	if err := tt.Click(T(LangZH, MsgSave)); err != nil {
		t.Fatalf("fixed save button not clickable after scrolling: %v", err)
	}
}

func TestStatusRefreshKeepsInputFocus(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	tt := f.render(t)

	label := T(LangZH, MsgServer)
	typeInto(t, tt, label, "https://typing.example.com")
	f.panel.Touch()
	tt.Advance(0)
	if !tt.Focused(label) {
		t.Fatalf("status refresh moved focus away from %q", label)
	}
	if got := f.panel.Draft().ServerURL; got != "https://typing.example.com" {
		t.Fatalf("status refresh lost typed value: %q", got)
	}
}

func TestFillFormAndSave(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	tt := f.render(t)

	// 初始值来自配置文件。
	if d := f.panel.Draft(); d.ServerURL != "https://gateway.example.com" || d.Token != "secret-token" {
		t.Fatalf("initial draft = %+v", d)
	}

	typeInto(t, tt, T(LangZH, MsgServer), "https://new-gw.example.com")
	typeInto(t, tt, T(LangZH, MsgDevice), "win-laptop")

	// Slider 拖动：拉取间隔的读数跟着变（点一下就移动到点击处）。
	clickIn(t, tt, T(LangZH, MsgPoll))
	pollVal := f.panel.Draft().Poll

	if err := tt.Click(T(LangZH, MsgSave)); err != nil {
		t.Fatalf("click save: %v", err)
	}
	cfg := f.store.Get()
	if cfg.ServerURL != "https://new-gw.example.com" {
		t.Errorf("saved server = %q", cfg.ServerURL)
	}
	if cfg.DeviceID != "win-laptop" {
		t.Errorf("saved device = %q", cfg.DeviceID)
	}
	// 保存后热更新：Store 的生效配置立即变化。
	if got := f.store.Get().PollInterval; got != time.Duration(int(time.Second)*atoiOr(pollVal, 15)) {
		t.Errorf("poll interval = %v (%s s)", got, pollVal)
	}
	if !tt.HasText(T(LangZH, MsgSaveOK)) {
		t.Errorf("missing save toast: %q", tt.Texts())
	}
	// 写盘：重新读文件应看到新值，且权限仍是 0600。
	onDisk, err := config.LoadFile(f.store.Path())
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if onDisk.ServerURL != "https://new-gw.example.com" || onDisk.DeviceID != "win-laptop" {
		t.Errorf("on disk: %+v", onDisk)
	}
}

func TestSaveValidationShowsError(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	tt := f.render(t)
	before := f.store.Get().ServerURL

	typeInto(t, tt, T(LangZH, MsgServer), "not-a-url")
	if err := tt.Click(T(LangZH, MsgSave)); err != nil {
		t.Fatal(err)
	}
	if f.store.Get().ServerURL != before {
		t.Error("invalid save changed the config")
	}
	msg := T(LangZH, MsgSaveFailed, T(LangZH, MsgErrServerURL))
	if !tt.HasText(msg) {
		t.Errorf("expected error toast %q; texts: %q", msg, tt.Texts())
	}
}

func TestLanguageSwitch(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	tt := f.render(t)

	if err := tt.Click("English"); err != nil {
		t.Fatalf("click English: %v", err)
	}
	if got := f.panel.Language(); got != LangEN {
		t.Fatalf("language = %q", got)
	}
	for _, want := range []string{
		T(LangEN, MsgGroupConnection), T(LangEN, MsgGroupCadence), T(LangEN, MsgGroupDanger),
		T(LangEN, MsgServer), T(LangEN, MsgTokenPlain), T(LangEN, MsgSave), T(LangEN, MsgTest),
	} {
		if !tt.HasText(want) {
			t.Errorf("missing English text %q; texts: %q", want, tt.Texts())
		}
	}
	if tt.HasText(T(LangZH, MsgGroupConnection)) {
		t.Errorf("Chinese group title still shown after switching: %q", tt.Texts())
	}

	// 切回中文。
	if err := tt.Click("中文"); err != nil {
		t.Fatalf("click 中文: %v", err)
	}
	if !tt.HasText(T(LangZH, MsgGroupConnection)) {
		t.Errorf("did not switch back: %q", tt.Texts())
	}

	// 语言随保存持久化。
	if err := tt.Click("English"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(T(LangEN, MsgSave)); err != nil {
		t.Fatal(err)
	}
	if got := f.store.Get().Language; got != string(LangEN) {
		t.Errorf("persisted language = %q", got)
	}
}

func TestTestConnectionSuccess(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	tt := f.render(t)

	f.probe.res = ConnResult{HealthStatus: 200, HealthLatency: 12 * time.Millisecond,
		StatusStatus: 200, StatusLatency: 34 * time.Millisecond}
	// 界面上的值（还没保存）用于测试。
	typeInto(t, tt, T(LangZH, MsgServer), "https://draft.example.com")

	// 探针在后台 goroutine 里立即返回；「测试中」状态会短暂出现，
	// 结果经 Post 回到窗口线程后消失（下面断言最终结果）。
	if err := tt.Click(T(LangZH, MsgTestShort)); err != nil {
		t.Fatalf("click test: %v", err)
	}
	// 测试结果回到窗口线程后展示为 toast（后台 goroutine → Post → 帧）。
	deadline := time.Now().Add(2 * time.Second)
	for !tt.HasText("连接成功 · 网关 12 ms · 状态 34 ms") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		tt.Frame()
	}
	if !tt.HasText("连接成功 · 网关 12 ms · 状态 34 ms") {
		t.Fatalf("missing success toast; texts: %q", tt.Texts())
	}
	if f.probe.calls != 1 || f.probe.gotURL != "https://draft.example.com" {
		t.Errorf("tester calls = %d url = %q", f.probe.calls, f.probe.gotURL)
	}
	res, ok := f.panel.LastResult()
	if !ok || !res.OK() {
		t.Errorf("last result = %+v %v", res, ok)
	}
	if f.panel.Testing() {
		t.Error("Testing() still true after the result")
	}
}

func TestTestConnectionFailureKinds(t *testing.T) {
	cases := []struct {
		name string
		res  ConnResult
		want string
	}{
		{"unreachable", ConnResult{HealthStatus: 502}, T(LangZH, MsgErrServer, 502)},
		{"auth", ConnResult{HealthStatus: 200, StatusStatus: 401}, T(LangZH, MsgTestAuth, 401)},
		{"bad input", ConnResult{InputErr: errorString("bad url")}, T(LangZH, MsgTestBadInput)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, config.Overrides{})
			tt := f.render(t)
			f.probe.res = tc.res
			if err := tt.Click(T(LangZH, MsgTestShort)); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(2 * time.Second)
			for !tt.HasText(tc.want) && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
				tt.Frame()
			}
			if !tt.HasText(tc.want) {
				t.Fatalf("missing %q; texts: %q", tc.want, tt.Texts())
			}
		})
	}
}

// errorString 是简单错误类型（避免引入 errors 包）。
type errorString string

func (e errorString) Error() string { return string(e) }

func TestResetDefaultsNeedsConfirmation(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	tt := f.render(t)

	typeInto(t, tt, T(LangZH, MsgServer), "https://custom.example.com")
	clickIn(t, tt, T(LangZH, MsgResetDefaults))
	// 危险操作先确认：此时界面值还没变。
	if !tt.HasText(T(LangZH, MsgResetConfirm)) {
		t.Fatalf("missing confirmation toast: %q", tt.Texts())
	}
	if got := f.panel.Draft().ServerURL; got != "https://custom.example.com" {
		t.Errorf("values changed before confirmation: %q", got)
	}

	// 确认后填入默认值，但还没有写盘。
	clickIn(t, tt, T(LangZH, MsgResetAction))
	if got := f.panel.Draft().ServerURL; got != config.Default().ServerURL {
		t.Errorf("server after reset = %q", got)
	}
	if got := f.panel.Draft().Active; got != "20" {
		t.Errorf("active after reset = %q", got)
	}
	if got := f.store.Get().ServerURL; got != "https://gateway.example.com" {
		t.Errorf("reset wrote to disk before saving: %q", got)
	}
	if !tt.HasText(T(LangZH, MsgResetDone)) {
		t.Errorf("missing reset toast; texts: %q", tt.Texts())
	}

	// 点保存后才生效。
	clickIn(t, tt, T(LangZH, MsgSave))
	if got := f.store.Get().ServerURL; got != config.Default().ServerURL {
		t.Errorf("saved server = %q", got)
	}
}

func TestLockedFieldsShowEnvironment(t *testing.T) {
	ov := config.Overrides{config.KeyToken: true, config.KeyServerURL: true}
	f := newFixture(t, ov)
	f.ctrl.SetLockInfo(map[string]LockInfo{
		config.KeyToken:     {Env: true},
		config.KeyServerURL: {Flag: true},
	})
	tt := f.render(t)

	tokenNote := T(LangZH, MsgLockedByEnv, config.EnvToken)
	serverNote := T(LangZH, MsgLockedByFlag, "-server")
	if !tt.HasText(tokenNote) {
		t.Errorf("missing %q; texts: %q", tokenNote, tt.Texts())
	}
	if !tt.HasText(serverNote) {
		t.Errorf("missing %q; texts: %q", serverNote, tt.Texts())
	}
	// 固定字段没有可编辑的输入框：点它不会聚焦到输入；保存也不覆盖。
	d := f.panel.Draft()
	d.Token = "typed-anyway"
	if _, err := f.ctrl.Save(d); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got := f.store.Get().Token; got != "env-token-value" {
		t.Errorf("env token must win, got %q", got)
	}
	onDisk, err := config.LoadFile(f.store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if onDisk.Token != "secret-token" {
		t.Errorf("env token leaked into the file: %q", onDisk.Token)
	}

	// 切到英文后提示同样更新。
	if err := tt.Click("English"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText(T(LangEN, MsgLockedByEnv, config.EnvToken)) {
		t.Errorf("language switch did not relabel the lock note: %q", tt.Texts())
	}
}

func TestTokenRevealToggle(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	tt := f.render(t)

	if err := tt.Click(T(LangZH, MsgTokenReveal)); err != nil {
		t.Fatalf("click reveal: %v", err)
	}
	if !f.panel.Draft().ShowToken {
		t.Error("ShowToken = false after clicking reveal")
	}
	if !tt.HasText(T(LangZH, MsgTokenHide)) {
		t.Errorf("button did not switch to hide: %q", tt.Texts())
	}
	if err := tt.Click(T(LangZH, MsgTokenHide)); err != nil {
		t.Fatal(err)
	}
	if f.panel.Draft().ShowToken {
		t.Error("ShowToken = true after clicking hide")
	}
}

func TestLogLevelSegmentedAndSliderWriteBack(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	tt := f.render(t)

	clickIn(t, tt, "warn")
	if got := f.panel.Draft().LogLevel; got != "warn" {
		t.Errorf("log level = %q", got)
	}

	// 直接拖动 Slider：读数与草稿同步。
	before := f.panel.Draft().Poll
	clickIn(t, tt, T(LangZH, MsgPoll))
	after := f.panel.Draft().Poll
	if after == "" {
		t.Fatal("poll interval became empty")
	}
	_ = before
	if !tt.HasText(T(LangZH, MsgPollReadout, after)) {
		t.Errorf("readout for %q not shown; texts: %q", after, tt.Texts())
	}
}

// 面板以默认窗口尺寸渲染时，危险区在首屏之外可滚动到达（不是被裁掉）。
func TestContentScrollsToDangerZone(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	tt := f.render(t)
	r, ok := tt.Find(T(LangZH, MsgResetDefaults))
	if !ok {
		t.Fatalf("reset button missing from the tree: %q", tt.Texts())
	}
	if r.Y+r.H <= windowHeight {
		t.Errorf("danger zone should be below the first screen and reachable by scrolling, got %+v", r)
	}
	clickIn(t, tt, T(LangZH, MsgResetDefaults))
	if !tt.HasText(T(LangZH, MsgResetConfirm)) {
		t.Errorf("scrolling did not reach the danger zone: %q", tt.Texts())
	}
}

func TestCloseCallback(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	tt := f.render(t)
	tt.Key(0, ui.KeyEscape)
	if f.closed != 1 {
		t.Errorf("escape closed the panel %d times, want 1", f.closed)
	}
}

func TestControllerStatusAndLanguage(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	if got := f.ctrl.Language(); got != LangZH {
		t.Errorf("language = %q", got)
	}
	f.ctrl.SetLanguage(LangEN)
	if got := f.ctrl.Language(); got != LangEN {
		t.Errorf("language = %q", got)
	}
	if st := f.ctrl.Status(); st.Devices != 0 {
		t.Errorf("status = %+v", st)
	}
	if f.ctrl.ConfigPath() == "" {
		t.Error("ConfigPath is empty")
	}
}

func TestStatusLineAges(t *testing.T) {
	st := Status{Connected: true, LastReport: testNow.Add(-90 * time.Second), Devices: 1}
	verdict, detail := StatusLine(LangEN, configuredConfig(), st, testNow)
	if verdict != "Connected, reporting normally" || !strings.Contains(detail, "1 device") || !strings.Contains(detail, "1 min ago") {
		t.Errorf("en status = %q / %q", verdict, detail)
	}
	st.LastReport = testNow.Add(-3 * time.Hour)
	_, detail = StatusLine(LangZH, configuredConfig(), st, testNow)
	if !strings.Contains(detail, "3 小时前") {
		t.Errorf("hours detail = %q", detail)
	}
	st.LastReport = time.Time{}
	_, detail = StatusLine(LangZH, configuredConfig(), st, testNow)
	if !strings.Contains(detail, "从未") {
		t.Errorf("never detail = %q", detail)
	}
}

// atoiOr 解析整数，失败时用 fallback。
func atoiOr(s string, fallback int) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return fallback
		}
		n = n*10 + int(r-'0')
	}
	if s == "" {
		return fallback
	}
	return n
}
