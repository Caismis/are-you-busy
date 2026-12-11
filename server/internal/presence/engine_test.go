package presence

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func boolPtr(b bool) *bool { return &b }
func intPtr(i int) *int    { return &i }

func testConfig() Config {
	c := DefaultConfig()
	c.Location = time.UTC
	c.SleepStartHour = 23
	c.SleepEndHour = 7
	return c
}

func at(hour, min int) time.Time {
	return time.Date(2026, 12, 6, hour, min, 0, 0, time.UTC)
}

func obs(device, platform string, observedAt time.Time, sig SignalData) Observation {
	return Observation{DeviceID: device, Platform: platform, ObservedAt: observedAt, Signal: sig}
}

func workSignal() SignalData {
	return SignalData{
		ScreenLocked:       boolPtr(false),
		Fullscreen:         boolPtr(false),
		IdleSeconds:        intPtr(3),
		InputActive:        boolPtr(true),
		ForegroundApp:      "Code.exe",
		ForegroundCategory: "work",
	}
}

func windowsSignal() SignalData {
	return SignalData{
		ScreenLocked:       boolPtr(false),
		Fullscreen:         boolPtr(true),
		IdleSeconds:        intPtr(2),
		InputActive:        boolPtr(true),
		ForegroundApp:      "Code.exe",
		ForegroundCategory: "work",
	}
}

func TestDeepFocusFromFullscreen(t *testing.T) {
	now := at(12, 0)
	eng := NewEngine(testConfig())
	got := eng.Fuse(Input{
		Now:          now,
		Observations: []Observation{obs("win-1", "windows", now.Add(-5*time.Second), windowsSignal())},
	})

	if got.State != StateDeepFocus {
		t.Fatalf("state = %q, want deep_focus (reasons=%v)", got.State, got.Reasons)
	}
	if got.Source != SourceInferred {
		t.Errorf("source = %q, want inferred", got.Source)
	}
	if got.Interruptibility > 0.15 || got.Interruptibility < 0 {
		t.Errorf("interruptibility = %v, want low", got.Interruptibility)
	}
	if got.Confidence <= 0.5 {
		t.Errorf("confidence = %v, want > 0.5", got.Confidence)
	}
	if got.EstimatedFreeAt == nil || !got.EstimatedFreeAt.Equal(now.Add(20*time.Minute)) {
		t.Errorf("estimatedFreeAt = %v, want now+20m", got.EstimatedFreeAt)
	}
	if !got.ValidUntil.After(now) {
		t.Errorf("validUntil = %v, want after now", got.ValidUntil)
	}
	if !got.Busy() {
		t.Errorf("Busy() = false, want true")
	}
	if !containsReason(got.Reasons, "全屏") {
		t.Errorf("reasons = %v, want mention 全屏", got.Reasons)
	}
}

func TestWorkingState(t *testing.T) {
	now := at(12, 0)
	sig := SignalData{
		ScreenLocked:       boolPtr(false),
		Fullscreen:         boolPtr(false),
		IdleSeconds:        intPtr(3),
		ForegroundApp:      "Code.exe",
		ForegroundCategory: "work",
	}
	got := NewEngine(testConfig()).Fuse(Input{Now: now,
		Observations: []Observation{obs("win-1", "windows", now.Add(-time.Second), sig)}})

	if got.State != StateWorking {
		t.Fatalf("state = %q, want working", got.State)
	}
	if got.Interruptibility < 0.2 || got.Interruptibility > 0.55 {
		t.Errorf("interruptibility = %v, want moderate", got.Interruptibility)
	}
	if got.EstimatedFreeAt != nil {
		t.Errorf("estimatedFreeAt = %v, want nil for working", got.EstimatedFreeAt)
	}
}

func TestEntertainmentIsIdle(t *testing.T) {
	now := at(12, 0)
	sig := SignalData{
		ScreenLocked:       boolPtr(false),
		Fullscreen:         boolPtr(false),
		IdleSeconds:        intPtr(10),
		ForegroundApp:      "YouTube.exe",
		ForegroundCategory: "entertainment",
	}
	got := NewEngine(testConfig()).Fuse(Input{Now: now,
		Observations: []Observation{obs("win-1", "windows", now.Add(-time.Second), sig)}})

	if got.State != StateIdle {
		t.Fatalf("state = %q, want idle", got.State)
	}
	if got.Interruptibility < 0.6 {
		t.Errorf("interruptibility = %v, want >= 0.6", got.Interruptibility)
	}
}

func TestMeetingDetected(t *testing.T) {
	now := at(12, 0)
	sig := windowsSignal()
	sig.MicInUse = boolPtr(true)
	sig.Fullscreen = boolPtr(false)
	got := NewEngine(testConfig()).Fuse(Input{Now: now,
		Observations: []Observation{obs("win-1", "windows", now.Add(-time.Second), sig)}})

	if got.State != StateMeeting {
		t.Fatalf("state = %q, want meeting (reasons=%v)", got.State, got.Reasons)
	}
	if got.Interruptibility > 0.1 {
		t.Errorf("interruptibility = %v, want <= 0.1", got.Interruptibility)
	}
	if got.EstimatedFreeAt == nil || !got.EstimatedFreeAt.Equal(now.Add(15*time.Minute)) {
		t.Errorf("estimatedFreeAt = %v, want now+15m", got.EstimatedFreeAt)
	}
}

func TestLockedDuringDayIsAway(t *testing.T) {
	now := at(14, 0)
	sig := SignalData{ScreenLocked: boolPtr(true), InputActive: boolPtr(false)}
	got := NewEngine(testConfig()).Fuse(Input{Now: now,
		Observations: []Observation{obs("win-1", "windows", now.Add(-time.Second), sig)}})

	if got.State != StateAway {
		t.Fatalf("state = %q, want away", got.State)
	}
	if got.Interruptibility > 0.1 {
		t.Errorf("interruptibility = %v, want low", got.Interruptibility)
	}
	if got.EstimatedFreeAt != nil {
		t.Errorf("estimatedFreeAt = %v, want nil", got.EstimatedFreeAt)
	}
}

func TestLockedAtNightIsSleeping(t *testing.T) {
	now := at(2, 0)
	sig := SignalData{ScreenLocked: boolPtr(true)}
	got := NewEngine(testConfig()).Fuse(Input{Now: now,
		Observations: []Observation{obs("win-1", "windows", now.Add(-time.Second), sig)}})

	if got.State != StateSleeping {
		t.Fatalf("state = %q, want sleeping", got.State)
	}
	want := at(7, 0)
	if got.EstimatedFreeAt == nil || !got.EstimatedFreeAt.Equal(want) {
		t.Errorf("estimatedFreeAt = %v, want %v", got.EstimatedFreeAt, want)
	}
}

func TestStaleSignalsGiveLowConfidence(t *testing.T) {
	now := at(12, 0)
	got := NewEngine(testConfig()).Fuse(Input{Now: now,
		Observations: []Observation{obs("win-1", "windows", now.Add(-30*time.Minute), windowsSignal())}})

	if got.State != StateIdle {
		t.Fatalf("state = %q, want idle when unknown", got.State)
	}
	if got.Confidence > 0.1 {
		t.Errorf("confidence = %v, want <= 0.1", got.Confidence)
	}
	if !containsReason(got.Reasons, "无任何设备") {
		t.Errorf("reasons = %v, want explicit unknown note", got.Reasons)
	}
}

func TestExplainDeviceContributions(t *testing.T) {
	now := at(12, 0)
	eng := NewEngine(testConfig())
	got := eng.Explain(Input{
		Now: now,
		Observations: []Observation{
			obs("win-1", "windows", now.Add(-5*time.Second), workSignal()),
			obs("android-1", "android", now.Add(-5*time.Minute), SignalData{
				ScreenLocked:       boolPtr(false),
				Fullscreen:         boolPtr(false),
				IdleSeconds:        intPtr(8),
				InputActive:        boolPtr(true),
				ForegroundApp:      "YouTube",
				ForegroundCategory: "entertainment",
			}),
		},
	})

	if got.Status.State != StateWorking {
		t.Fatalf("state = %q, want working", got.Status.State)
	}
	if len(got.DeviceContributions) != 2 {
		t.Fatalf("contributions = %+v, want two devices", got.DeviceContributions)
	}
	byDevice := map[string]DeviceContribution{}
	weightSum := 0.0
	decisive := 0
	for _, c := range got.DeviceContributions {
		byDevice[c.DeviceID] = c
		weightSum += c.Weight
		if c.Weight <= 0 || c.Weight > 1 {
			t.Errorf("%s weight = %v, want in (0,1]", c.DeviceID, c.Weight)
		}
		switch c.ContributionReason {
		case ContributionPrimaryState, ContributionMeetingOverride, ContributionFocusOverride, ContributionSleepingFallback:
			decisive++
		}
	}
	if decisive != 1 {
		t.Errorf("decisive contributions = %d, want exactly one: %+v", decisive, got.DeviceContributions)
	}
	win := byDevice["win-1"]
	if win.ContributionReason != ContributionPrimaryState || win.InferredState != StateWorking || win.Weight != 1 {
		t.Errorf("win contribution = %+v, want primary working weight 1", win)
	}
	android := byDevice["android-1"]
	if android.ContributionReason != ContributionSupportingSignal || android.InferredState != StateIdle {
		t.Errorf("android contribution = %+v, want supporting idle", android)
	}
	if android.Weight >= win.Weight {
		t.Errorf("aged android weight %v should be below fresh primary weight %v", android.Weight, win.Weight)
	}
	if weightSum <= win.Weight {
		t.Errorf("weight sum %v should include supporting device in addition to primary %v", weightSum, win.Weight)
	}
}

func TestExplainKeepsSignalContributionsWhenExplicitStateOverrides(t *testing.T) {
	now := at(12, 0)
	eng := NewEngine(testConfig())
	got := eng.Explain(Input{
		Now:          now,
		Observations: []Observation{obs("win-1", "windows", now.Add(-5*time.Second), workSignal())},
		Explicit: &ExplicitState{
			State:            StateMeeting,
			Interruptibility: 0.02,
			By:               "user",
			SetAt:            now,
		},
	})

	if got.Status.State != StateMeeting || got.Status.Source != SourceExplicit {
		t.Fatalf("status = %+v, want explicit meeting", got.Status)
	}
	if len(got.DeviceContributions) != 1 {
		t.Fatalf("contributions = %+v, want original signal explanation", got.DeviceContributions)
	}
	c := got.DeviceContributions[0]
	if c.ContributionReason != ContributionPrimaryState || c.InferredState != StateWorking || c.Weight != 1 {
		t.Errorf("contribution = %+v, want primary working signal despite explicit override", c)
	}
}

func TestExplainWithoutUsableSignalDoesNotFail(t *testing.T) {
	now := at(12, 0)
	eng := NewEngine(testConfig())

	empty := eng.Explain(Input{Now: now})
	if empty.Status.State != StateIdle || empty.Status.Confidence > 0.1 {
		t.Errorf("empty status = %+v, want low-confidence idle", empty.Status)
	}
	if len(empty.DeviceContributions) != 0 {
		t.Errorf("empty contributions = %+v, want none", empty.DeviceContributions)
	}

	stale := eng.Explain(Input{Now: now, Observations: []Observation{
		obs("old-1", "windows", now.Add(-30*time.Minute), workSignal()),
		{DeviceID: "broken-1", Platform: "android", ObservedAt: now, ParseErr: "invalid JSON"},
	}})
	if len(stale.DeviceContributions) != 2 {
		t.Fatalf("stale/invalid contributions = %+v, want two explanations", stale.DeviceContributions)
	}
	reasons := map[string]ContributionReason{}
	for _, c := range stale.DeviceContributions {
		reasons[c.DeviceID] = c.ContributionReason
		if c.Weight != 0 {
			t.Errorf("%s weight = %v, want zero for excluded signal", c.DeviceID, c.Weight)
		}
		if c.InferredState != "" {
			t.Errorf("%s inferredState = %q, want omitted/empty", c.DeviceID, c.InferredState)
		}
	}
	if reasons["old-1"] != ContributionStaleSignal || reasons["broken-1"] != ContributionInvalidSignal {
		t.Errorf("excluded reasons = %+v", reasons)
	}
}

func TestFreshnessDecayLowersConfidence(t *testing.T) {
	now := at(12, 0)
	eng := NewEngine(testConfig())
	fresh := eng.Fuse(Input{Now: now,
		Observations: []Observation{obs("win-1", "windows", now, windowsSignal())}})
	aged := eng.Fuse(Input{Now: now,
		Observations: []Observation{obs("win-1", "windows", now.Add(-5*time.Minute), windowsSignal())}})

	if aged.Confidence >= fresh.Confidence {
		t.Errorf("aged confidence = %v, want < fresh %v", aged.Confidence, fresh.Confidence)
	}
	if aged.Confidence <= 0 {
		t.Errorf("aged confidence = %v, want > 0 (still inside stale window)", aged.Confidence)
	}
	// 有效期不应超过"信号最晚可用时刻"。
	limit := now.Add(-5 * time.Minute).Add(10 * time.Minute)
	if aged.ValidUntil.After(limit) {
		t.Errorf("validUntil = %v, want <= %v", aged.ValidUntil, limit)
	}
}

func TestExplicitStateOverridesInference(t *testing.T) {
	now := at(12, 0)
	until := now.Add(45 * time.Minute)
	got := NewEngine(testConfig()).Fuse(Input{
		Now:          now,
		Observations: []Observation{obs("win-1", "windows", now, workSignal())},
		Explicit: &ExplicitState{
			State:            StateDeepFocus,
			Interruptibility: 0.1,
			Note:             "写设计方案",
			By:               "user",
			Until:            &until,
			SetAt:            now.Add(-5 * time.Minute),
		},
	})

	if got.Source != SourceExplicit || got.State != StateDeepFocus {
		t.Fatalf("got source=%q state=%q, want explicit/deep_focus", got.Source, got.State)
	}
	if got.Confidence < 0.9 {
		t.Errorf("confidence = %v, want >= 0.9", got.Confidence)
	}
	if got.Interruptibility != 0.1 {
		t.Errorf("interruptibility = %v, want 0.1", got.Interruptibility)
	}
	if got.EstimatedFreeAt == nil || !got.EstimatedFreeAt.Equal(until) {
		t.Errorf("estimatedFreeAt = %v, want %v", got.EstimatedFreeAt, until)
	}
	if !containsReason(got.Reasons, "写设计方案") {
		t.Errorf("reasons = %v, want note included", got.Reasons)
	}
	if !containsReason(got.Reasons, "覆盖") {
		t.Errorf("reasons = %v, want override hint", got.Reasons)
	}
}

func TestExpiredExplicitStateIgnored(t *testing.T) {
	now := at(12, 0)
	past := now.Add(-time.Minute)
	got := NewEngine(testConfig()).Fuse(Input{
		Now:          now,
		Observations: []Observation{obs("win-1", "windows", now, windowsSignal())},
		Explicit:     &ExplicitState{State: StateIdle, Until: &past},
	})
	if got.Source != SourceInferred || got.State != StateDeepFocus {
		t.Fatalf("got source=%q state=%q, want inferred/deep_focus", got.Source, got.State)
	}
}

func TestFocusTimerOverridesInference(t *testing.T) {
	now := at(12, 0)
	end := now.Add(30 * time.Minute)
	got := NewEngine(testConfig()).Fuse(Input{
		Now: now,
		// 信号显示在娱乐，但专注计时器优先
		Observations: []Observation{obs("win-1", "windows", now, SignalData{
			ScreenLocked:       boolPtr(false),
			Fullscreen:         boolPtr(false),
			IdleSeconds:        intPtr(5),
			ForegroundCategory: "entertainment",
		})},
		Focus: &FocusTimer{ID: "f1", Label: "写代码", StartedAt: now.Add(-30 * time.Minute), ExpectedEndAt: end},
	})
	if got.Source != SourceExplicit || got.State != StateDeepFocus {
		t.Fatalf("got source=%q state=%q, want explicit/deep_focus", got.Source, got.State)
	}
	if got.EstimatedFreeAt == nil || !got.EstimatedFreeAt.Equal(end) {
		t.Errorf("estimatedFreeAt = %v, want %v", got.EstimatedFreeAt, end)
	}
	if got.ValidUntil.After(end) {
		t.Errorf("validUntil = %v, want <= %v", got.ValidUntil, end)
	}
	if !containsReason(got.Reasons, "写代码") {
		t.Errorf("reasons = %v, want timer label", got.Reasons)
	}
}

func TestMultiDeviceDeepFocusWins(t *testing.T) {
	now := at(12, 0)
	phone := SignalData{
		ScreenLocked:       boolPtr(false),
		IdleSeconds:        intPtr(1),
		ForegroundApp:      "WeChat",
		ForegroundCategory: "communication",
	}
	got := NewEngine(testConfig()).Fuse(Input{Now: now, Observations: []Observation{
		obs("win-1", "windows", now.Add(-2*time.Second), windowsSignal()),
		obs("android-1", "android", now.Add(-time.Second), phone),
	}})
	if got.State != StateDeepFocus {
		t.Fatalf("state = %q, want deep_focus (conservative fusion), reasons=%v", got.State, got.Reasons)
	}
}

func TestMultiDeviceLockedDesktopActivePhone(t *testing.T) {
	now := at(12, 0)
	locked := SignalData{ScreenLocked: boolPtr(true)}
	phone := SignalData{
		ScreenLocked:       boolPtr(false),
		IdleSeconds:        intPtr(2),
		ForegroundApp:      "WeChat",
		ForegroundCategory: "communication",
	}
	got := NewEngine(testConfig()).Fuse(Input{Now: now, Observations: []Observation{
		obs("win-1", "windows", now.Add(-2*time.Second), locked),
		obs("android-1", "android", now.Add(-time.Second), phone),
	}})
	if got.State != StateWorking {
		t.Fatalf("state = %q, want working from active phone, reasons=%v", got.State, got.Reasons)
	}
	if containsReason(got.Reasons, "已锁屏") {
		t.Errorf("reasons = %v, should be driven by active phone", got.Reasons)
	}
}

func TestParseErrorIsolated(t *testing.T) {
	now := at(12, 0)
	eng := NewEngine(testConfig())
	got := eng.Fuse(Input{Now: now, Observations: []Observation{
		{DeviceID: "win-1", Platform: "windows", ObservedAt: now, ParseErr: "bad json"},
	}})
	if got.Confidence > 0.1 {
		t.Errorf("confidence = %v, want low", got.Confidence)
	}
	if !containsReason(got.Reasons, "解析失败") {
		t.Errorf("reasons = %v, want parse failure note", got.Reasons)
	}
}

func TestWorkingWithLongIdleIsMoreInterruptible(t *testing.T) {
	now := at(12, 0)
	sig := SignalData{
		ScreenLocked:       boolPtr(false),
		Fullscreen:         boolPtr(false),
		IdleSeconds:        intPtr(300),
		ForegroundApp:      "Code.exe",
		ForegroundCategory: "work",
	}
	got := NewEngine(testConfig()).Fuse(Input{Now: now,
		Observations: []Observation{obs("win-1", "windows", now, sig)}})
	if got.State != StateWorking {
		t.Fatalf("state = %q, want working", got.State)
	}
	if got.Interruptibility < 0.45 {
		t.Errorf("interruptibility = %v, want >= 0.45 for paused work", got.Interruptibility)
	}
	if !containsReason(got.Reasons, "空闲") {
		t.Errorf("reasons = %v, want idle note", got.Reasons)
	}
}

func TestJSONContract(t *testing.T) {
	now := at(12, 0)
	st := NewEngine(testConfig()).Fuse(Input{Now: now,
		Observations: []Observation{obs("win-1", "windows", now, windowsSignal())}})
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"state", "interruptibility", "confidence", "validUntil", "estimatedFreeAt", "reasons", "source"} {
		if _, ok := m[key]; !ok {
			t.Errorf("json missing key %q: %s", key, raw)
		}
	}
	// validUntil 必须是 RFC3339（UTC、以 Z 结尾）。
	vu, _ := m["validUntil"].(string)
	if !strings.HasSuffix(vu, "Z") {
		t.Errorf("validUntil = %q, want UTC RFC3339", vu)
	}
	if _, err := time.Parse(time.RFC3339, vu); err != nil {
		t.Errorf("validUntil %q is not RFC3339: %v", vu, err)
	}
}

func containsReason(reasons []string, sub string) bool {
	for _, r := range reasons {
		if strings.Contains(r, sub) {
			return true
		}
	}
	return false
}

func TestExplicitZeroInterruptibilityRespected(t *testing.T) {
	now := at(12, 0)
	got := NewEngine(testConfig()).Fuse(Input{
		Now:          now,
		Observations: []Observation{obs("win-1", "windows", now, windowsSignal())},
		Explicit:     &ExplicitState{State: StateDeepFocus, Interruptibility: 0, By: "user"},
	})
	if got.Interruptibility != 0 {
		t.Errorf("interruptibility = %v, want 0 (0 is a valid 'do not disturb')", got.Interruptibility)
	}
	if want := now.Add(30 * time.Minute); !got.ValidUntil.Equal(want) {
		t.Errorf("validUntil = %v, want %v for indefinite explicit state", got.ValidUntil, want)
	}
}
