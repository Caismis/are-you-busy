package settings

import (
	"fmt"
	"strings"
	"testing"

	"github.com/attention-gateway/client-windows/internal/config"
)

type mockWidgets struct {
	texts    map[ControlID]string
	enabled  map[ControlID]bool
	selected map[ControlID]int
	items    map[ControlID][]string
	title    string
	failText bool
}

func newMockWidgets() *mockWidgets {
	return &mockWidgets{
		texts:    make(map[ControlID]string),
		enabled:  make(map[ControlID]bool),
		selected: make(map[ControlID]int),
		items:    make(map[ControlID][]string),
	}
}

func (m *mockWidgets) Text(id ControlID) (string, error) {
	v, ok := m.texts[id]
	if !ok {
		return "", fmt.Errorf("control %d not found", id)
	}
	return v, nil
}

func (m *mockWidgets) SetText(id ControlID, s string) error {
	if m.failText {
		return fmt.Errorf("SetText(%d) failed", id)
	}
	m.texts[id] = s
	return nil
}

func (m *mockWidgets) SetEnabled(id ControlID, enabled bool) error {
	m.enabled[id] = enabled
	return nil
}

func (m *mockWidgets) SelectedIndex(id ControlID) (int, error) {
	v, ok := m.selected[id]
	if !ok {
		return -1, fmt.Errorf("control %d has no selection", id)
	}
	return v, nil
}

func (m *mockWidgets) SetSelectedIndex(id ControlID, index int) error {
	m.selected[id] = index
	return nil
}

func (m *mockWidgets) SetItems(id ControlID, items []string) error {
	m.items[id] = append([]string(nil), items...)
	if _, ok := m.selected[id]; !ok {
		m.selected[id] = 0
	}
	return nil
}

func (m *mockWidgets) SetTitle(title string) error {
	m.title = title
	return nil
}

func setupUI(t *testing.T, st Status) (*UI, *mockWidgets, *Controller, *config.Store) {
	t.Helper()
	ctrl, store, _ := newTestController(t, config.Overrides{}, st)
	m := newMockWidgets()
	ui := NewUI(ctrl, m)
	if err := ui.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	return ui, m, ctrl, store
}

func TestUIInit(t *testing.T) {
	st := Status{Connected: true, SpoolCount: 4}
	ui, m, _, _ := setupUI(t, st)

	if m.title != T(LangZH, MsgTitle) {
		t.Errorf("title = %q", m.title)
	}
	if got := m.texts[FieldServer.LabelControl()]; got != T(LangZH, MsgLabelServer) {
		t.Errorf("server label = %q", got)
	}
	if got := m.texts[FieldServer.Control()]; got != "https://file.example.com" {
		t.Errorf("server value = %q", got)
	}
	if len(m.items[FieldLogLevel.Control()]) != len(LogLevels) {
		t.Errorf("log items = %v", m.items[FieldLogLevel.Control()])
	}
	if len(m.items[FieldLanguage.Control()]) != 2 {
		t.Errorf("language items = %v", m.items[FieldLanguage.Control()])
	}
	if !strings.Contains(m.texts[ControlTokenNote], "0600") {
		t.Errorf("token note = %q", m.texts[ControlTokenNote])
	}
	if !strings.Contains(m.texts[ControlStatus], "本地缓存：4 条") {
		t.Errorf("status = %q", m.texts[ControlStatus])
	}
	if m.texts[ControlMessage] != T(LangZH, MsgNoteHint) {
		t.Errorf("message = %q", m.texts[ControlMessage])
	}
	if ui.lastTest != nil {
		t.Error("no test should be recorded yet")
	}
}

func TestUIReadAndApplyForm(t *testing.T) {
	ui, m, _, _ := setupUI(t, Status{})

	form, err := ui.ReadForm()
	if err != nil {
		t.Fatalf("ReadForm: %v", err)
	}
	if form.ServerURL != "https://file.example.com" || form.LogLevelIndex != 1 || form.Language != LangZH {
		t.Errorf("form = %+v", form)
	}

	form.ActiveSeconds = "33"
	form.Language = LangEN
	if err := ui.ApplyForm(form); err != nil {
		t.Fatalf("ApplyForm: %v", err)
	}
	if m.texts[FieldActive.Control()] != "33" {
		t.Errorf("active text = %q", m.texts[FieldActive.Control()])
	}
	if m.selected[FieldLanguage.Control()] != 1 {
		t.Errorf("language selection = %d", m.selected[FieldLanguage.Control()])
	}
}

func TestUISaveHotUpdatesAndPersistsLanguage(t *testing.T) {
	ui, m, _, store := setupUI(t, Status{})
	m.texts[FieldServer.Control()] = "https://gui.example.com"
	m.texts[FieldToken.Control()] = "gui-token"
	m.texts[FieldDevice.Control()] = "win-gui"
	m.texts[FieldActive.Control()] = "30"
	m.texts[FieldIdle.Control()] = "90"
	m.texts[FieldDeepIdle.Control()] = "600"
	m.texts[FieldPoll.Control()] = "20"
	m.selected[FieldLogLevel.Control()] = 3
	m.selected[FieldLanguage.Control()] = 1

	if err := ui.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	cfg := store.Get()
	if cfg.ServerURL != "https://gui.example.com" || cfg.LogLevel != "error" || cfg.Language != string(LangEN) {
		t.Errorf("config = %+v", cfg)
	}
	if ui.lang != LangEN {
		t.Errorf("ui language = %q", ui.lang)
	}
	if !strings.Contains(m.texts[ControlMessage], T(LangEN, MsgSaveOK)) {
		t.Errorf("message = %q", m.texts[ControlMessage])
	}
	// 保存后状态区刷新（可用字段非零时间）。
	if !strings.Contains(m.texts[ControlStatus], "Config file") {
		t.Errorf("status = %q", m.texts[ControlStatus])
	}
}

func TestUISaveValidationErrorShowsFieldName(t *testing.T) {
	ui, m, _, store := setupUI(t, Status{})
	before := store.Get().ActiveInterval
	m.texts[FieldActive.Control()] = "0"

	err := ui.Save()
	if err == nil {
		t.Fatal("Save succeeded with zero interval")
	}
	if store.Get().ActiveInterval != before {
		t.Error("invalid save changed effective config")
	}
	msg := m.texts[ControlMessage]
	if !strings.Contains(msg, "活动上报间隔") || !strings.Contains(msg, "必须大于 0") {
		t.Errorf("message = %q", msg)
	}
}

func TestUIRestoreDefaultsKeepsLanguage(t *testing.T) {
	ui, m, _, _ := setupUI(t, Status{})
	m.selected[FieldLanguage.Control()] = 1
	if err := ui.HandleLanguageChange(); err != nil {
		t.Fatalf("HandleLanguageChange: %v", err)
	}
	m.texts[FieldServer.Control()] = "https://changed.example.com"
	m.texts[FieldActive.Control()] = "77"

	if err := ui.RestoreDefaults(); err != nil {
		t.Fatalf("RestoreDefaults: %v", err)
	}
	if got := m.texts[FieldServer.Control()]; got != config.Default().ServerURL {
		t.Errorf("server = %q", got)
	}
	if got := m.texts[FieldActive.Control()]; got != "20" {
		t.Errorf("active = %q", got)
	}
	if m.selected[FieldLanguage.Control()] != 1 || ui.lang != LangEN {
		t.Errorf("language changed by defaults: %d/%q", m.selected[FieldLanguage.Control()], ui.lang)
	}
	if m.texts[ControlMessage] != T(LangEN, MsgDefaultsFilled) {
		t.Errorf("message = %q", m.texts[ControlMessage])
	}
}

func TestUICancelRevertsFormAndLanguage(t *testing.T) {
	ui, m, _, _ := setupUI(t, Status{})
	m.texts[FieldServer.Control()] = "https://draft.example.com"
	m.selected[FieldLanguage.Control()] = 1
	if err := ui.HandleLanguageChange(); err != nil {
		t.Fatal(err)
	}
	if m.title != T(LangEN, MsgTitle) {
		t.Errorf("title = %q", m.title)
	}

	if err := ui.Cancel(); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if got := m.texts[FieldServer.Control()]; got != "https://file.example.com" {
		t.Errorf("server = %q", got)
	}
	if m.selected[FieldLanguage.Control()] != 0 || ui.lang != LangZH {
		t.Errorf("language not reverted: %d/%q", m.selected[FieldLanguage.Control()], ui.lang)
	}
	if m.title != T(LangZH, MsgTitle) {
		t.Errorf("title = %q", m.title)
	}
}

func TestUITestResultFlow(t *testing.T) {
	ui, m, _, _ := setupUI(t, Status{})
	if _, err := ui.BeginTest(); err != nil {
		t.Fatalf("BeginTest: %v", err)
	}
	if m.enabled[ControlTestButton] {
		t.Error("test button should be disabled while testing")
	}
	if m.texts[ControlTestResult] != T(LangZH, MsgTestRunning) {
		t.Errorf("test result = %q", m.texts[ControlTestResult])
	}

	res := ConnResult{HealthStatus: 200, StatusStatus: 200}
	if err := ui.SetTestResult(res); err != nil {
		t.Fatal(err)
	}
	if !m.enabled[ControlTestButton] {
		t.Error("test button should be re-enabled")
	}
	if !strings.Contains(m.texts[ControlTestResult], "连接成功") {
		t.Errorf("test result = %q", m.texts[ControlTestResult])
	}

	// 切换语言后测试结果也要跟着切换。
	m.selected[FieldLanguage.Control()] = 1
	if err := ui.HandleLanguageChange(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.texts[ControlTestResult], "Connected") {
		t.Errorf("test result = %q", m.texts[ControlTestResult])
	}
}

func TestUIStatusDisconnected(t *testing.T) {
	ui, m, _, _ := setupUI(t, Status{LastError: "connection refused", SpoolCount: 2})
	if !strings.Contains(m.texts[ControlStatus], "未连接") ||
		!strings.Contains(m.texts[ControlStatus], "connection refused") {
		t.Errorf("status = %q", m.texts[ControlStatus])
	}
	m.selected[FieldLanguage.Control()] = 1
	if err := ui.HandleLanguageChange(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.texts[ControlStatus], "disconnected") {
		t.Errorf("status = %q", m.texts[ControlStatus])
	}
}

func TestUIReadFormError(t *testing.T) {
	ui, m, _, _ := setupUI(t, Status{})
	delete(m.texts, FieldDevice.Control())
	if _, err := ui.ReadForm(); err == nil {
		t.Fatal("ReadForm succeeded with a missing control")
	}
	if err := ui.Save(); err == nil {
		t.Fatal("Save succeeded with a missing control")
	}
	if !strings.Contains(m.texts[ControlMessage], "读取界面输入失败") {
		t.Errorf("message = %q", m.texts[ControlMessage])
	}
}

func TestUIStatusShowsOverrideHint(t *testing.T) {
	ov := config.Overrides{config.KeyServerURL: true, config.KeyToken: true}
	ctrl, _, _ := newTestController(t, ov, Status{})
	m := newMockWidgets()
	ui := NewUI(ctrl, m)
	if err := ui.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	status := m.texts[ControlStatus]
	if !strings.Contains(status, "以下字段由环境变量/命令行固定") ||
		!strings.Contains(status, "服务器地址") || !strings.Contains(status, "Token") {
		t.Errorf("status = %q", status)
	}

	m.selected[FieldLanguage.Control()] = 1
	if err := ui.HandleLanguageChange(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.texts[ControlStatus], "fixed by environment variables") {
		t.Errorf("status = %q", m.texts[ControlStatus])
	}
}

func TestStatusTextTruncatesLongValues(t *testing.T) {
	long := strings.Repeat("x", 500)
	cases := []Status{
		{LastError: long},
		{Connected: true, LastError: long},
		{},
	}
	for _, st := range cases {
		text := statusText(LangEN, st, long, []Field{FieldServer, FieldIdle})
		if len([]rune(text)) > 600 {
			t.Errorf("status text not truncated (%d runes): %q", len([]rune(text)), text)
		}
	}
}
