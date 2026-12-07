package breakpoint

import (
	"strings"
	"testing"
	"time"

	"github.com/attention-gateway/server/internal/presence"
)

var t0 = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

func bptr(b bool) *bool { return &b }
func iptr(i int) *int   { return &i }

func testDetector() *Detector {
	cfg := DefaultConfig()
	cfg.HoldFor = 2 * time.Minute
	return NewDetector(cfg)
}

func pstatus(state presence.State, intr, conf float64) presence.UserStatus {
	return presence.UserStatus{State: state, Interruptibility: intr, Confidence: conf, Source: presence.SourceInferred}
}

func pobs(device string, at time.Time, sig presence.SignalData) presence.Observation {
	return presence.Observation{DeviceID: device, Platform: "windows", ObservedAt: at, Signal: sig}
}

func workSig(app string, idle int) presence.SignalData {
	return presence.SignalData{
		ScreenLocked:       bptr(false),
		Fullscreen:         bptr(false),
		IdleSeconds:        iptr(idle),
		ForegroundApp:      app,
		ForegroundCategory: "work",
	}
}

func TestUnlockOpensAndHoldsWindow(t *testing.T) {
	d := testDetector()

	locked := presence.SignalData{ScreenLocked: bptr(true)}
	closed := d.Evaluate(t0, []presence.Observation{pobs("win-1", t0.Add(-5*time.Second), locked)}, pstatus(presence.StateAway, 0.05, 0.8))
	if closed.Open {
		t.Fatalf("locked window = %+v, want closed", closed)
	}

	unlocked := workSig("Code.exe", 2)
	t1 := t0.Add(10 * time.Second)
	w := d.Evaluate(t1, []presence.Observation{pobs("win-1", t1, unlocked)}, pstatus(presence.StateWorking, 0.32, 0.8))
	if !w.Open || w.Quality < 0.9 {
		t.Fatalf("unlock window = %+v, want open quality >= .9", w)
	}
	if !hasKind(w.Kinds, KindUnlock) {
		t.Errorf("kinds = %v, want unlock", w.Kinds)
	}

	// 30 秒后没有新事件：窗口靠 hold 保持。
	t2 := t1.Add(30 * time.Second)
	w2 := d.Evaluate(t2, []presence.Observation{pobs("win-1", t2, unlocked)}, pstatus(presence.StateWorking, 0.32, 0.8))
	if !w2.Open || w2.Quality < 0.9 {
		t.Fatalf("held window = %+v, want open via hold", w2)
	}

	// 超过 hold 时长后窗口关闭。
	t3 := t1.Add(3 * time.Minute)
	w3 := d.Evaluate(t3, []presence.Observation{pobs("win-1", t3, unlocked)}, pstatus(presence.StateWorking, 0.32, 0.8))
	if w3.Open {
		t.Fatalf("expired hold window = %+v, want closed", w3)
	}
}

func TestAppSwitchDetected(t *testing.T) {
	d := testDetector()
	prev := workSig("Code.exe", 1)
	d.Evaluate(t0, []presence.Observation{pobs("win-1", t0, prev)}, pstatus(presence.StateWorking, 0.32, 0.8))

	slack := workSig("Slack.exe", 1)
	slack.ForegroundCategory = "communication"
	at := t0.Add(20 * time.Second)
	w := d.Evaluate(at, []presence.Observation{pobs("win-1", at, slack)}, pstatus(presence.StateWorking, 0.4, 0.8))
	if !w.Open || !hasKind(w.Kinds, KindAppSwitch) {
		t.Fatalf("window = %+v, want open app_switch", w)
	}
	if !hasReason(w.Reasons, "Slack.exe") {
		t.Errorf("reasons = %v, want app names", w.Reasons)
	}
}

func TestInputIdleDetected(t *testing.T) {
	d := testDetector()
	sig := workSig("Code.exe", 200)
	w := d.Evaluate(t0, []presence.Observation{pobs("win-1", t0, sig)}, pstatus(presence.StateWorking, 0.45, 0.8))
	if !w.Open || !hasKind(w.Kinds, KindInputIdle) {
		t.Fatalf("window = %+v, want input_idle", w)
	}
	if w.Quality < 0.7 {
		t.Errorf("quality = %v, want >= 0.7", w.Quality)
	}
}

func TestAwayClosesWindow(t *testing.T) {
	d := testDetector()
	sig := workSig("Code.exe", 800)
	w := d.Evaluate(t0, []presence.Observation{pobs("win-1", t0, sig)}, pstatus(presence.StateAway, 0.05, 0.8))
	if w.Open {
		t.Fatalf("away window = %+v, want closed", w)
	}
}

func TestMeetingClosesAndClearsHold(t *testing.T) {
	d := testDetector()
	locked := presence.SignalData{ScreenLocked: bptr(true)}
	d.Evaluate(t0, []presence.Observation{pobs("win-1", t0.Add(-5*time.Second), locked)}, pstatus(presence.StateAway, 0.05, 0.8))
	at := t0.Add(10 * time.Second)
	w := d.Evaluate(at, []presence.Observation{pobs("win-1", at, workSig("Code.exe", 1))}, pstatus(presence.StateWorking, 0.3, 0.8))
	if !w.Open {
		t.Fatalf("expected unlock window open: %+v", w)
	}

	meeting := presence.SignalData{ScreenLocked: bptr(false), MicInUse: bptr(true), IdleSeconds: iptr(1)}
	at2 := at.Add(10 * time.Second)
	w2 := d.Evaluate(at2, []presence.Observation{pobs("win-1", at2, meeting)}, pstatus(presence.StateMeeting, 0.04, 0.8))
	if w2.Open {
		t.Fatalf("meeting window = %+v, want closed", w2)
	}

	// hold 已被清除：之后即使没有新事件也不能继续投递。
	at3 := at2.Add(20 * time.Second)
	w3 := d.Evaluate(at3, []presence.Observation{pobs("win-1", at3, workSig("Code.exe", 1))}, pstatus(presence.StateWorking, 0.3, 0.8))
	if w3.Open {
		t.Fatalf("window after meeting = %+v, want closed", w3)
	}
}

func TestFocusEndDetected(t *testing.T) {
	d := testDetector()
	full := workSig("Code.exe", 1)
	full.Fullscreen = bptr(true)
	d.Evaluate(t0, []presence.Observation{pobs("win-1", t0, full)}, pstatus(presence.StateDeepFocus, 0.08, 0.8))

	at := t0.Add(15 * time.Minute)
	w := d.Evaluate(at, []presence.Observation{pobs("win-1", at, workSig("Code.exe", 2))}, pstatus(presence.StateWorking, 0.32, 0.8))
	if !w.Open || !hasKind(w.Kinds, KindFocusEnd) {
		t.Fatalf("window = %+v, want focus_end", w)
	}
}

func TestIdleStatusOpensWindow(t *testing.T) {
	d := testDetector()
	ent := workSig("YouTube.exe", 10)
	ent.ForegroundCategory = "entertainment"
	w := d.Evaluate(t0, []presence.Observation{pobs("win-1", t0, ent)}, pstatus(presence.StateIdle, 0.65, 0.8))
	if !w.Open || !hasKind(w.Kinds, KindStatusIdle) {
		t.Fatalf("window = %+v, want status_idle", w)
	}
}

func TestNoSignalNoWindow(t *testing.T) {
	d := testDetector()
	w := d.Evaluate(t0, nil, pstatus(presence.StateIdle, 0.4, 0.05))
	if w.Open {
		t.Fatalf("window = %+v, want closed without signals", w)
	}
}

func hasKind(kinds []Kind, want Kind) bool {
	for _, k := range kinds {
		if k == want {
			return true
		}
	}
	return false
}

func hasReason(reasons []string, sub string) bool {
	for _, r := range reasons {
		if strings.Contains(r, sub) {
			return true
		}
	}
	return false
}
