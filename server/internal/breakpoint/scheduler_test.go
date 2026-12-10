package breakpoint

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/attention-gateway/server/internal/notify"
	"github.com/attention-gateway/server/internal/presence"
	"github.com/attention-gateway/server/internal/store"
)

type harness struct {
	t   *testing.T
	st  *store.Store
	ps  *presence.Service
	ns  *notify.Service
	sch *Scheduler

	mu  sync.Mutex
	now time.Time
}

func newHarness(t *testing.T, base time.Time) *harness {
	t.Helper()
	st, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	h := &harness{t: t, st: st, now: base}
	clock := func() time.Time {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.now
	}
	st.SetClock(clock)

	pcfg := presence.DefaultConfig()
	pcfg.Location = time.UTC
	h.ps = presence.NewService(&presence.StoreSource{St: st}, pcfg).WithClock(clock)
	h.ns = notify.New(st).WithClock(clock)

	cfg := DefaultConfig()
	cfg.PollInterval = 15 * time.Second
	h.sch = New(st, h.ps, h.ns, cfg).WithClock(clock)
	return h
}

func (h *harness) advance(d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now = h.now.Add(d)
}

func (h *harness) at() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

func (h *harness) record(device, platform string, observed time.Time, payload string) {
	h.t.Helper()
	if err := h.st.RecordSignals(context.Background(), []store.Signal{{
		DeviceID: device, Platform: platform, ObservedAt: observed, Payload: []byte(payload),
	}}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) submit(title, priority, policy, target string) store.Notification {
	h.t.Helper()
	n, err := h.ns.Submit(context.Background(), notify.SubmitInput{
		SourceAgent: "test", Title: title, Priority: priority,
		DeliveryPolicy: policy, TargetDevice: target,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *harness) pull(device string, limit int, at time.Time) PullResult {
	h.t.Helper()
	res, err := h.sch.PullAt(context.Background(), device, limit, at)
	if err != nil {
		h.t.Fatal(err)
	}
	return res
}

const (
	workingJSON = `{"screenLocked":false,"fullscreen":false,"idleSeconds":2,"inputActive":true,"foregroundApp":"Code.exe","foregroundCategory":"work"}`
	idleJSON    = `{"screenLocked":false,"fullscreen":false,"idleSeconds":200,"inputActive":false,"foregroundApp":"Code.exe","foregroundCategory":"work"}`
	meetingJSON = `{"screenLocked":false,"fullscreen":false,"idleSeconds":1,"micInUse":true,"foregroundApp":"Teams.exe","foregroundCategory":"communication"}`
	lockedJSON  = `{"screenLocked":true,"idleSeconds":0}`
)

func TestWorkingStateOnlyUrgentPasses(t *testing.T) {
	h := newHarness(t, t0)
	ctx := context.Background()
	h.record("win-1", "windows", t0.Add(-5*time.Second), workingJSON)

	normal := h.submit("普通完成", notify.PriorityNormal, notify.PolicyNextBreakpoint, "")
	res := h.pull("win-1", 20, t0)
	if res.Status.State != presence.StateWorking {
		t.Fatalf("status = %q, want working", res.Status.State)
	}
	if len(res.Notifications) != 0 {
		t.Fatalf("normal delivered during work: %+v", res.Notifications)
	}

	urgent := h.submit("等待审批", notify.PriorityUrgent, notify.PolicyNextBreakpoint, "")
	res = h.pull("win-1", 20, t0)
	if len(res.Notifications) != 1 || res.Notifications[0].ID != urgent.ID {
		t.Fatalf("urgent = %+v, want delivered", res.Notifications)
	}
	if res.Notifications[0].State != store.NotificationDelivered {
		t.Errorf("state = %q, want delivered", res.Notifications[0].State)
	}
	// 普通通知仍在队列。
	got, err := h.ns.Get(ctx, normal.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != notify.StateQueued {
		t.Errorf("normal state = %q, want queued", got.State)
	}
}

func TestUnlockDeliversHigh(t *testing.T) {
	h := newHarness(t, t0)
	h.record("win-1", "windows", t0.Add(-10*time.Second), lockedJSON)
	high := h.submit("重要", notify.PriorityHigh, notify.PolicyNextBreakpoint, "")

	res := h.pull("win-1", 20, t0)
	if len(res.Notifications) != 0 {
		t.Fatalf("high delivered while away: %+v", res.Notifications)
	}

	h.advance(10 * time.Second)
	h.record("win-1", "windows", h.at(), workingJSON)
	res = h.pull("win-1", 20, h.at())
	if !res.Window.Open {
		t.Fatalf("window = %+v, want open after unlock", res.Window)
	}
	if len(res.Notifications) != 1 || res.Notifications[0].ID != high.ID {
		t.Fatalf("notifications = %+v, want high delivered at unlock", res.Notifications)
	}
}

func TestIdleWindowDeliversAndSchedules(t *testing.T) {
	h := newHarness(t, t0)
	ctx := context.Background()
	h.record("win-1", "windows", t0.Add(-5*time.Second), idleJSON)

	first := h.submit("任务一", notify.PriorityNormal, notify.PolicyNextBreakpoint, "")
	res := h.pull("win-1", 20, t0)
	if len(res.Notifications) != 1 || res.Notifications[0].ID != first.ID {
		t.Fatalf("notifications = %+v, want first delivered", res.Notifications)
	}

	second := h.submit("任务二", notify.PriorityNormal, notify.PolicyNextBreakpoint, "")
	if _, err := h.sch.Tick(ctx, t0); err != nil {
		t.Fatal(err)
	}
	scheduled, err := h.ns.Get(ctx, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if scheduled.State != notify.StateScheduled || scheduled.ScheduledFor == nil {
		t.Fatalf("second = %+v, want scheduled", scheduled)
	}

	h.advance(time.Second)
	res = h.pull("win-1", 20, h.at())
	if len(res.Notifications) != 1 || res.Notifications[0].ID != second.ID {
		t.Fatalf("notifications = %+v, want second delivered", res.Notifications)
	}
}

func TestMeetingBlocksNormalButNotUrgent(t *testing.T) {
	h := newHarness(t, t0)
	h.record("win-1", "windows", t0.Add(-5*time.Second), meetingJSON)

	normal := h.submit("普通", notify.PriorityNormal, notify.PolicyNextBreakpoint, "")
	res := h.pull("win-1", 20, t0)
	if res.Status.State != presence.StateMeeting {
		t.Fatalf("status = %q, want meeting", res.Status.State)
	}
	if len(res.Notifications) != 0 {
		t.Fatalf("normal delivered in meeting: %+v", res.Notifications)
	}

	urgent := h.submit("审批", notify.PriorityUrgent, notify.PolicyNextBreakpoint, "")
	res = h.pull("win-1", 20, t0)
	if len(res.Notifications) != 1 || res.Notifications[0].ID != urgent.ID {
		t.Fatalf("urgent = %+v, want delivered", res.Notifications)
	}
	if got, _ := h.ns.Get(context.Background(), normal.ID); got.State != notify.StateQueued {
		t.Errorf("normal state = %q, want queued", got.State)
	}
}

func TestSleepingBlocksEvenUrgent(t *testing.T) {
	night := time.Date(2026, 12, 6, 2, 0, 0, 0, time.UTC)
	h := newHarness(t, night)
	h.record("win-1", "windows", night.Add(-5*time.Second), lockedJSON)
	urgent := h.submit("故障", notify.PriorityUrgent, notify.PolicyImmediate, "")

	res := h.pull("win-1", 20, night)
	if res.Status.State != presence.StateSleeping {
		t.Fatalf("status = %q, want sleeping", res.Status.State)
	}
	if len(res.Notifications) != 0 {
		t.Fatalf("notifications = %+v, want none while sleeping", res.Notifications)
	}
	if got, _ := h.ns.Get(context.Background(), urgent.ID); got.State != notify.StateQueued {
		t.Errorf("urgent state = %q, want queued", got.State)
	}
}

func TestBatchWaitsThenDelivers(t *testing.T) {
	h := newHarness(t, t0)
	h.record("win-1", "windows", t0.Add(-5*time.Second), workingJSON)
	low := h.submit("资讯汇总", notify.PriorityLow, notify.PolicyBatch, "")

	res := h.pull("win-1", 20, t0)
	if len(res.Notifications) != 0 {
		t.Fatalf("low delivered immediately: %+v", res.Notifications)
	}

	h.advance(31 * time.Minute)
	res = h.pull("win-1", 20, h.at())
	if len(res.Notifications) != 1 || res.Notifications[0].ID != low.ID {
		t.Fatalf("low after batch wait = %+v, want delivered", res.Notifications)
	}
}

func TestBatchPolicyHoldsNormalAndHighPriority(t *testing.T) {
	h := newHarness(t, t0)
	h.record("win-1", "windows", t0.Add(-5*time.Second), workingJSON)
	high := h.submit("高优先级汇总", notify.PriorityHigh, notify.PolicyBatch, "")
	normal := h.submit("普通汇总", notify.PriorityNormal, notify.PolicyBatch, "")

	res := h.pull("win-1", 20, t0)
	if len(res.Notifications) != 0 {
		t.Fatalf("batch notifications delivered before window: %+v", res.Notifications)
	}

	h.advance(31 * time.Minute)
	res = h.pull("win-1", 20, h.at())
	if len(res.Notifications) != 2 {
		t.Fatalf("batch notifications after wait = %+v, want two delivered", res.Notifications)
	}
	seen := map[string]bool{}
	for _, n := range res.Notifications {
		seen[n.ID] = true
	}
	if !seen[high.ID] || !seen[normal.ID] {
		t.Fatalf("batch notifications after wait = %+v, want high and normal", res.Notifications)
	}
}

func TestImmediateDeliversInDeepFocus(t *testing.T) {
	h := newHarness(t, t0)
	until := t0.Add(time.Hour)
	if _, err := h.st.SetExplicitState(context.Background(), store.ExplicitState{
		Agent: "user", State: string(presence.StateDeepFocus), Interruptibility: 0.05, Until: &until,
	}); err != nil {
		t.Fatal(err)
	}
	n := h.submit("需要立即知道的错误", notify.PriorityNormal, notify.PolicyImmediate, "")

	res := h.pull("win-1", 20, t0)
	if len(res.Notifications) != 1 || res.Notifications[0].ID != n.ID {
		t.Fatalf("immediate in deep focus = %+v, want delivered", res.Notifications)
	}
}

func TestBatchWaitDoesNotOverrideDeepFocus(t *testing.T) {
	h := newHarness(t, t0)
	until := t0.Add(time.Hour)
	if _, err := h.st.SetExplicitState(context.Background(), store.ExplicitState{
		Agent: "user", State: string(presence.StateDeepFocus), Interruptibility: 0.05, Until: &until,
	}); err != nil {
		t.Fatal(err)
	}
	n := h.submit("深度专注时的汇总", notify.PriorityNormal, notify.PolicyBatch, "")

	h.advance(31 * time.Minute)
	res := h.pull("win-1", 20, h.at())
	if len(res.Notifications) != 0 {
		t.Fatalf("batch wait overrode deep focus: %+v", res.Notifications)
	}
	if got, _ := h.ns.Get(context.Background(), n.ID); got.State != notify.StateQueued {
		t.Errorf("state = %q, want queued", got.State)
	}
}

func TestLowNextBreakpointWaitFallback(t *testing.T) {
	h := newHarness(t, t0)
	h.record("win-1", "windows", t0.Add(-5*time.Second), workingJSON)
	n := h.submit("低优先级完成提示", notify.PriorityLow, notify.PolicyNextBreakpoint, "")

	res := h.pull("win-1", 20, t0)
	if len(res.Notifications) != 0 {
		t.Fatalf("low next_breakpoint delivered before fallback: %+v", res.Notifications)
	}
	h.advance(31 * time.Minute)
	res = h.pull("win-1", 20, h.at())
	if len(res.Notifications) != 1 || res.Notifications[0].ID != n.ID {
		t.Fatalf("low next_breakpoint after wait = %+v, want delivered", res.Notifications)
	}
}

func TestLowNextBreakpointWaitDoesNotOverrideDeepFocus(t *testing.T) {
	h := newHarness(t, t0)
	until := t0.Add(time.Hour)
	if _, err := h.st.SetExplicitState(context.Background(), store.ExplicitState{
		Agent: "user", State: string(presence.StateDeepFocus), Interruptibility: 0.05, Until: &until,
	}); err != nil {
		t.Fatal(err)
	}
	n := h.submit("深度专注时的低优先级提示", notify.PriorityLow, notify.PolicyNextBreakpoint, "")

	h.advance(31 * time.Minute)
	res := h.pull("win-1", 20, h.at())
	if len(res.Notifications) != 0 {
		t.Fatalf("low next_breakpoint wait overrode deep focus: %+v", res.Notifications)
	}
	if got, _ := h.ns.Get(context.Background(), n.ID); got.State != notify.StateQueued {
		t.Errorf("state = %q, want queued", got.State)
	}
}

func TestTargetDeviceRouting(t *testing.T) {
	h := newHarness(t, t0)
	h.record("win-1", "windows", t0.Add(-5*time.Second), idleJSON)
	h.record("android-1", "android", t0.Add(-5*time.Second),
		`{"screenLocked":false,"idleSeconds":3,"foregroundApp":"WeChat","foregroundCategory":"communication"}`)

	n := h.submit("只发手机", notify.PriorityNormal, notify.PolicyNextBreakpoint, "android-1")

	res := h.pull("win-1", 20, t0)
	if len(res.Notifications) != 0 {
		t.Fatalf("windows received phone-targeted notification: %+v", res.Notifications)
	}
	res = h.pull("android-1", 20, t0)
	if len(res.Notifications) != 1 || res.Notifications[0].ID != n.ID {
		t.Fatalf("android = %+v, want delivered", res.Notifications)
	}
}

func TestTickExpiresNotifications(t *testing.T) {
	h := newHarness(t, t0)
	ctx := context.Background()
	h.record("win-1", "windows", t0.Add(-5*time.Second), idleJSON)
	expiring, err := h.ns.Submit(ctx, notify.SubmitInput{
		SourceAgent: "test", Title: "会过期", Priority: notify.PriorityNormal,
		ExpiresAt: ptrTime(t0.Add(time.Hour)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.sch.Tick(ctx, t0); err != nil {
		t.Fatal(err)
	}
	got, _ := h.ns.Get(ctx, expiring.ID)
	if got.State != notify.StateScheduled {
		t.Fatalf("state = %q, want scheduled", got.State)
	}

	h.advance(2 * time.Hour)
	if _, err := h.sch.Tick(ctx, h.at()); err != nil {
		t.Fatal(err)
	}
	got, _ = h.ns.Get(ctx, expiring.ID)
	if got.State != notify.StateExpired {
		t.Fatalf("state = %q, want expired", got.State)
	}
}

func TestTickRecoversUnconfirmedDelivery(t *testing.T) {
	base := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	h := newHarness(t, base)
	ctx := context.Background()
	n := h.submit("审批", notify.PriorityUrgent, notify.PolicyImmediate, "android-1")

	res := h.pull("android-1", 1, base)
	if len(res.Notifications) != 1 {
		t.Fatalf("claimed = %d, want 1", len(res.Notifications))
	}
	h.advance(3 * time.Minute)
	if _, err := h.sch.Tick(ctx, h.at()); err != nil {
		t.Fatal(err)
	}
	got, err := h.ns.Get(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != notify.StateQueued {
		t.Fatalf("state = %q, want queued after confirmation timeout", got.State)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
