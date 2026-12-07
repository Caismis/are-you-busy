package config

import (
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func newTestStore(t *testing.T, o Overrides) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	fileCfg := Default()
	fileCfg.ServerURL = "https://file.example.com"
	fileCfg.Token = "file-token"
	fileCfg.SpoolPath = filepath.Join(filepath.Dir(path), "spool.jsonl")
	if err := SaveFile(path, fileCfg); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}

	// effective = file + env/flag 覆盖
	eff := fileCfg
	if o.Has(KeyToken) {
		eff.Token = "env-token"
	}
	if o.Has(KeyServerURL) {
		eff.ServerURL = "https://env.example.com"
	}
	return NewStore(path, fileCfg, eff, o), path
}

func TestStoreGetAndSave(t *testing.T) {
	ov := Overrides{KeyToken: true}
	store, path := newTestStore(t, ov)

	if got := store.Get().Token; got != "env-token" {
		t.Fatalf("initial token = %q", got)
	}
	changes, cancel := store.Subscribe()
	defer cancel()
	if got := <-changes; got.Token != "env-token" {
		t.Errorf("initial subscription = %q", got.Token)
	}

	form := store.Get()
	form.ServerURL = "https://gui.example.com"
	form.Token = "gui-token" // 被 env 固定，不应写盘也不应生效
	form.ActiveInterval = 30 * time.Second
	form.DeviceID = "gui-device"
	form.LogLevel = "debug"
	form.Language = LangEN

	eff, err := store.Save(form)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if eff.ServerURL != "https://gui.example.com" {
		t.Errorf("effective ServerURL = %q", eff.ServerURL)
	}
	if eff.Token != "env-token" {
		t.Errorf("env token must win after save, got %q", eff.Token)
	}
	if eff.ActiveInterval != 30*time.Second || eff.DeviceID != "gui-device" {
		t.Errorf("effective config not updated: %+v", eff)
	}
	if eff.LogLevel != "debug" || eff.Language != LangEN {
		t.Errorf("log level / language not updated: %+v", eff)
	}
	if got := store.Get(); got.ServerURL != eff.ServerURL {
		t.Errorf("Get() = %q, want %q", got.ServerURL, eff.ServerURL)
	}

	select {
	case got := <-changes:
		if got.ServerURL != "https://gui.example.com" {
			t.Errorf("subscription = %q", got.ServerURL)
		}
	default:
		t.Fatal("no change notification")
	}

	onDisk, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if onDisk.Token != "file-token" {
		t.Errorf("env token leaked into config file: %q", onDisk.Token)
	}
	if onDisk.ServerURL != "https://gui.example.com" || onDisk.ActiveInterval != 30*time.Second {
		t.Errorf("file not updated: %+v", onDisk)
	}
	if onDisk.Language != LangEN {
		t.Errorf("language not persisted: %q", onDisk.Language)
	}
}

func TestStoreSaveRejectsInvalidConfig(t *testing.T) {
	store, path := newTestStore(t, Overrides{})
	before, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	form := store.Get()
	form.ActiveInterval = 10 * time.Minute // 比 idle 还大
	if _, err := store.Save(form); err == nil {
		t.Fatal("Save accepted inverted intervals")
	}
	after, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.ActiveInterval != before.ActiveInterval {
		t.Error("invalid save modified the file")
	}
}

func TestStoreConcurrentAccess(t *testing.T) {
	store, _ := newTestStore(t, Overrides{})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_ = store.Get()
			}
		}()
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				form := store.Get()
				form.ActiveInterval = time.Duration(20+n) * time.Second
				form.IdleInterval = form.ActiveInterval
				if form.IdleInterval < 60*time.Second {
					form.IdleInterval = 60 * time.Second
				}
				form.DeepIdleInterval = 5 * time.Minute
				if _, err := store.Save(form); err != nil {
					t.Errorf("Save: %v", err)
					return
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestStoreSubscribeCancel(t *testing.T) {
	store, _ := newTestStore(t, Overrides{})
	changes, cancel := store.Subscribe()
	<-changes

	cancel()
	cancel() // 允许重复调用

	if _, ok := <-changes; ok {
		t.Error("channel should be closed after cancel")
	}
}
