package sensor

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fakePlatform 是可配置的假平台，用来覆盖聚合逻辑。
type fakePlatform struct {
	idle          time.Duration
	idleErr       error
	fg            Foreground
	fgErr         error
	locked        bool
	lockedErr     error
	fullscreen    bool
	fullscreenErr error
	usage         MediaUsage
	usageErr      error
	closed        bool
}

func (f *fakePlatform) Idle() (time.Duration, error)    { return f.idle, f.idleErr }
func (f *fakePlatform) Foreground() (Foreground, error) { return f.fg, f.fgErr }
func (f *fakePlatform) Locked() (bool, error)           { return f.locked, f.lockedErr }
func (f *fakePlatform) Fullscreen() (bool, error)       { return f.fullscreen, f.fullscreenErr }
func (f *fakePlatform) InUse() (MediaUsage, error)      { return f.usage, f.usageErr }
func (f *fakePlatform) Close() error                    { f.closed = true; return nil }

func fixedClock(t time.Time) func() time.Time { return func() time.Time { return t } }

func TestSampleActiveWork(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	p := &fakePlatform{
		idle:       3 * time.Second,
		fg:         Foreground{ProcessName: "Code.exe", Title: "main.go - Visual Studio Code", PID: 42},
		usage:      MediaUsage{Mic: true},
		fullscreen: false,
	}
	c := New(p, WithClock(fixedClock(now)))

	snap, err := c.Sample(context.Background())
	if err != nil {
		t.Fatalf("Sample: %v", err)
	}
	if !snap.ObservedAt.Equal(now) {
		t.Errorf("ObservedAt = %v", snap.ObservedAt)
	}
	if snap.ScreenLocked || snap.Fullscreen {
		t.Errorf("unexpected locked/fullscreen: %+v", snap)
	}
	if snap.IdleSeconds != 3 || !snap.InputActive {
		t.Errorf("idle = %d, inputActive = %v", snap.IdleSeconds, snap.InputActive)
	}
	if snap.ForegroundApp != "Code.exe" || snap.ForegroundCategory != "work" {
		t.Errorf("foreground = %+v", snap)
	}
	if !snap.MicInUse || snap.CameraInUse {
		t.Errorf("media = mic %v camera %v", snap.MicInUse, snap.CameraInUse)
	}
	if snap.ForegroundTitle == "" {
		t.Error("foreground title should be kept")
	}
}

func TestSampleLockedSkipsForeground(t *testing.T) {
	p := &fakePlatform{
		idle:       10 * time.Minute,
		locked:     true,
		fg:         Foreground{ProcessName: "LogonUI.exe"},
		fullscreen: true,
	}
	snap, err := New(p).Sample(context.Background())
	if err != nil {
		t.Fatalf("Sample: %v", err)
	}
	if !snap.ScreenLocked {
		t.Error("expected locked")
	}
	if snap.ForegroundApp != "" || snap.Fullscreen {
		t.Errorf("locked session must not report foreground/fullscreen: %+v", snap)
	}
	if snap.ForegroundCategory != "other" {
		t.Errorf("category = %q", snap.ForegroundCategory)
	}
	if snap.InputActive {
		t.Error("10 minutes idle must not be inputActive")
	}
}

func TestSampleInputActiveThreshold(t *testing.T) {
	cases := []struct {
		idle time.Duration
		want bool
	}{
		{0, true},
		{5 * time.Second, true},
		{5*time.Second + time.Millisecond, false},
		{30 * time.Second, false},
	}
	for _, tc := range cases {
		p := &fakePlatform{idle: tc.idle}
		snap, err := New(p).Sample(context.Background())
		if err != nil {
			t.Fatalf("Sample: %v", err)
		}
		if snap.InputActive != tc.want {
			t.Errorf("idle %v: InputActive = %v, want %v", tc.idle, snap.InputActive, tc.want)
		}
	}
}

func TestSamplePartialFailures(t *testing.T) {
	boom := errors.New("boom")
	p := &fakePlatform{
		idleErr:       boom,
		fgErr:         boom,
		fullscreenErr: boom,
		usageErr:      boom,
		lockedErr:     boom,
	}
	snap, err := New(p).Sample(context.Background())
	if err == nil {
		t.Fatal("expected joined error")
	}
	for _, want := range []string{"lock state", "idle", "foreground", "fullscreen", "media"} {
		if !contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
	// 失败时保持保守默认值。
	if snap.InputActive || snap.MicInUse || snap.CameraInUse || snap.ScreenLocked {
		t.Errorf("failures must keep conservative defaults: %+v", snap)
	}
	if snap.ForegroundCategory != "other" {
		t.Errorf("category = %q", snap.ForegroundCategory)
	}
}

func TestSampleNegativeIdleClamped(t *testing.T) {
	p := &fakePlatform{idle: -3 * time.Second}
	snap, err := New(p).Sample(context.Background())
	if err != nil {
		t.Fatalf("Sample: %v", err)
	}
	if snap.IdleSeconds != 0 {
		t.Errorf("IdleSeconds = %d, want 0", snap.IdleSeconds)
	}
	if snap.InputActive {
		t.Error("negative idle should not be active")
	}
}

func TestSampleContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(&fakePlatform{}).Sample(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestPayloadRoundTrip(t *testing.T) {
	snap := Snapshot{
		ScreenLocked:       true,
		Fullscreen:         true,
		IdleSeconds:        120,
		InputActive:        false,
		ForegroundApp:      "Zoom.exe",
		ForegroundCategory: "communication",
		MicInUse:           true,
		CameraInUse:        true,
	}
	p := snap.Payload()
	if !p.ScreenLocked || !p.Fullscreen || p.IdleSeconds != 120 || p.InputActive {
		t.Errorf("payload = %+v", p)
	}
	if p.ForegroundApp != "Zoom.exe" || p.ForegroundCategory != "communication" {
		t.Errorf("payload foreground = %+v", p)
	}
	if !p.MicInUse || !p.CameraInUse {
		t.Errorf("payload media = %+v", p)
	}
}

func TestCloseIdempotent(t *testing.T) {
	p := &fakePlatform{}
	c := New(p)
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !p.closed {
		t.Error("platform should be closed")
	}
	var nilCollector *Collector
	if err := nilCollector.Close(); err != nil {
		t.Errorf("nil collector Close: %v", err)
	}
}

func TestNilPlatform(t *testing.T) {
	c := New(nil)
	if _, err := c.Sample(context.Background()); err == nil {
		t.Fatal("expected error for nil platform")
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
