package reporter

import (
	"testing"
	"time"

	"github.com/attention-gateway/client-windows/internal/sensor"
)

func TestPolicyValidate(t *testing.T) {
	if err := DefaultPolicy().Validate(); err != nil {
		t.Fatalf("default policy invalid: %v", err)
	}
	bad := []Policy{
		{},
		{Active: 10 * time.Second, Idle: 5 * time.Second, DeepIdle: time.Minute},
		{Active: time.Second, Idle: time.Second, DeepIdle: time.Second},
		{Active: time.Second, Idle: time.Second, DeepIdle: time.Second, DeepIdleThreshold: -1},
	}
	for i, p := range bad {
		if err := p.Validate(); err == nil {
			t.Errorf("policy %d should be invalid: %+v", i, p)
		}
	}
}

func TestPolicyNext(t *testing.T) {
	p := DefaultPolicy()
	cases := []struct {
		name string
		snap sensor.Snapshot
		want time.Duration
	}{
		{"active input", sensor.Snapshot{InputActive: true, IdleSeconds: 1}, p.Active},
		{"recent input by idle", sensor.Snapshot{IdleSeconds: 3}, p.Active},
		{"short idle", sensor.Snapshot{IdleSeconds: 60}, p.Idle},
		{"long idle", sensor.Snapshot{IdleSeconds: 600}, p.Idle},
		{"deep idle", sensor.Snapshot{IdleSeconds: 3600}, p.DeepIdle},
		{"locked", sensor.Snapshot{ScreenLocked: true, IdleSeconds: 3600}, p.Idle},
		{"fullscreen idle", sensor.Snapshot{Fullscreen: true, IdleSeconds: 3600}, p.Active},
		{"meeting", sensor.Snapshot{MicInUse: true, IdleSeconds: 3600}, p.Active},
		{"camera", sensor.Snapshot{CameraInUse: true}, p.Active},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := p.Next(tc.snap); got != tc.want {
				t.Errorf("Next() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPolicyIntervalsAreBounded(t *testing.T) {
	p := DefaultPolicy()
	// 活动间隔必须在需求建议的 15~30 秒区间内。
	if p.Active < 15*time.Second || p.Active > 30*time.Second {
		t.Errorf("active interval %v outside 15~30s", p.Active)
	}
	if p.Idle <= p.Active || p.DeepIdle <= p.Idle {
		t.Errorf("intervals must grow with idleness: %+v", p)
	}
}

func TestStateTransition(t *testing.T) {
	base := sensor.Snapshot{ForegroundApp: "Code.exe", ForegroundCategory: "work"}
	cases := []struct {
		name string
		cur  sensor.Snapshot
		want bool
	}{
		{"no change", base, false},
		{"lock", sensor.Snapshot{ForegroundApp: "Code.exe", ScreenLocked: true}, true},
		{"still unlocked", sensor.Snapshot{ForegroundApp: "Code.exe", ForegroundCategory: "work"}, false},
		{"fullscreen", sensor.Snapshot{ForegroundApp: "Code.exe", Fullscreen: true}, true},
		{"mic", sensor.Snapshot{ForegroundApp: "Code.exe", MicInUse: true}, true},
		{"camera", sensor.Snapshot{ForegroundApp: "Code.exe", CameraInUse: true}, true},
		{"app switch", sensor.Snapshot{ForegroundApp: "WeChat.exe", ForegroundCategory: "work"}, true},
		{"category change", sensor.Snapshot{ForegroundApp: "Code.exe", ForegroundCategory: "other"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := StateTransition(base, tc.cur); got != tc.want {
				t.Errorf("StateTransition() = %v, want %v", got, tc.want)
			}
		})
	}
}
