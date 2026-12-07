package settings

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/attention-gateway/client-windows/internal/config"
)

// newTestStore 构造一个带临时配置文件的 Store。
func newTestStore(t *testing.T, ov config.Overrides) (*config.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	fileCfg := config.Default()
	fileCfg.ServerURL = "https://file.example.com"
	fileCfg.Token = "file-token"
	fileCfg.SpoolPath = filepath.Join(filepath.Dir(path), "spool.jsonl")
	if err := config.SaveFile(path, fileCfg); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	eff := fileCfg
	if ov.Has(config.KeyToken) {
		eff.Token = "env-token"
	}
	if ov.Has(config.KeyServerURL) {
		eff.ServerURL = "https://env.example.com"
	}
	return config.NewStore(path, fileCfg, eff, ov), path
}

type fakeStatus struct{ st Status }

func (f fakeStatus) Status() Status { return f.st }

type fakeTester struct {
	gotServer string
	gotToken  string
	res       ConnResult
}

func (f *fakeTester) Test(ctx context.Context, serverURL, token string) ConnResult {
	f.gotServer = serverURL
	f.gotToken = token
	return f.res
}

func newTestController(t *testing.T, ov config.Overrides, st Status) (*Controller, *config.Store, *fakeTester) {
	t.Helper()
	store, _ := newTestStore(t, ov)
	tester := &fakeTester{}
	ctrl, err := NewController(ControllerOptions{Store: store, Status: fakeStatus{st: st}, Tester: tester})
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	return ctrl, store, tester
}

func validForm() Form {
	return Form{
		ServerURL:       "https://gui.example.com",
		Token:           "gui-token",
		DeviceID:        "win-gui",
		ActiveSeconds:   "30",
		IdleSeconds:     "90",
		DeepIdleSeconds: "600",
		PollSeconds:     "20",
		LogLevelIndex:   2,
		Language:        LangZH,
	}
}

func TestControllerFormDefaultsAndSave(t *testing.T) {
	status := Status{Connected: true, LastReport: time.Date(2026, 12, 7, 3, 0, 0, 0, time.Local), SpoolCount: 3}
	ctrl, store, _ := newTestController(t, config.Overrides{}, status)

	if form := ctrl.Form(); form.ServerURL != "https://file.example.com" {
		t.Errorf("form server = %q", form.ServerURL)
	}
	if form := ctrl.Defaults(); form.ServerURL != config.Default().ServerURL {
		t.Errorf("defaults server = %q", form.ServerURL)
	}

	if _, err := ctrl.Save(validForm()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	cfg := store.Get()
	if cfg.ServerURL != "https://gui.example.com" || cfg.PollInterval != 20*time.Second ||
		cfg.LogLevel != "warn" || cfg.DeviceID != "win-gui" {
		t.Errorf("effective config = %+v", cfg)
	}
	if got := ctrl.Status(); !got.Connected || got.SpoolCount != 3 {
		t.Errorf("status = %+v", got)
	}
}

func TestControllerSaveValidationError(t *testing.T) {
	ctrl, _, _ := newTestController(t, config.Overrides{}, Status{})
	form := validForm()
	form.ActiveSeconds = "600"
	form.IdleSeconds = "60"
	_, err := ctrl.Save(form)
	ve, ok := err.(*ValidationError)
	if !ok || ve.Key != MsgErrIntervalOrder {
		t.Fatalf("error = %v, want interval order", err)
	}
}

func TestControllerOverrides(t *testing.T) {
	ctrl, store, _ := newTestController(t, config.Overrides{config.KeyToken: true}, Status{})
	fields := ctrl.OverrideFields()
	if len(fields) != 1 || fields[0] != FieldToken {
		t.Fatalf("override fields = %v, want token", fields)
	}

	form := validForm()
	form.Token = "changed-in-gui"
	if _, err := ctrl.Save(form); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got := store.Get().Token; got != "env-token" {
		t.Errorf("env token must survive save, got %q", got)
	}
	onDisk, err := config.LoadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if onDisk.Token != "file-token" {
		t.Errorf("env token leaked into file: %q", onDisk.Token)
	}
}

func TestControllerTestUsesFormValues(t *testing.T) {
	ctrl, _, tester := newTestController(t, config.Overrides{}, Status{})
	tester.res = ConnResult{HealthStatus: 200, StatusStatus: 200}
	form := validForm()
	form.ServerURL = " https://live.example.com/ "
	form.Token = " live-token "
	_ = ctrl.Test(context.Background(), form)
	if tester.gotServer != form.ServerURL || tester.gotToken != form.Token {
		t.Errorf("tester got %q / %q", tester.gotServer, tester.gotToken)
	}
}

func TestControllerLanguage(t *testing.T) {
	ctrl, _, _ := newTestController(t, config.Overrides{}, Status{})
	if ctrl.Language() != LangZH {
		t.Errorf("default language = %q", ctrl.Language())
	}
	ctrl.SetLanguage(LangEN)
	if ctrl.Language() != LangEN {
		t.Errorf("language = %q", ctrl.Language())
	}
}

func TestNewControllerValidation(t *testing.T) {
	if _, err := NewController(ControllerOptions{Tester: &fakeTester{}}); err == nil {
		t.Fatal("missing store accepted")
	}
	store, _ := newTestStore(t, config.Overrides{})
	if _, err := NewController(ControllerOptions{Store: store}); err == nil {
		t.Fatal("missing tester accepted")
	}
}
