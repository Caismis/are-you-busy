package notify

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/attention-gateway/server/internal/store"
)

var t0 = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

func newTestService(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	st, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	st.SetClock(func() time.Time { return t0 })
	svc := New(st).WithClock(func() time.Time { return t0 })
	return svc, st
}

func submit(t *testing.T, svc *Service, in SubmitInput) store.Notification {
	t.Helper()
	if in.SourceAgent == "" {
		in.SourceAgent = "test-agent"
	}
	if in.Title == "" && in.Body == "" {
		in.Title = "hello"
	}
	n, err := svc.Submit(context.Background(), in)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	return n
}

func TestSubmitDefaultsAndValidation(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	n := submit(t, svc, SubmitInput{Title: "任务完成"})
	if n.Priority != PriorityNormal || n.DeliveryPolicy != PolicyNextBreakpoint || n.State != StateQueued {
		t.Fatalf("defaults = %+v", n)
	}

	bad := []SubmitInput{
		{SourceAgent: "x"},                                 // 没有内容
		{Title: "x", Priority: "asap"},                     // 优先级非法
		{Title: "x", DeliveryPolicy: "whenever"},           // 策略非法
		{Title: "x", ExpiresAt: ptr(t0.Add(-time.Minute))}, // 已过期
		{Title: "x", DeliverAfter: ptr(t0.Add(time.Hour)), ExpiresAt: ptr(t0.Add(time.Minute))}, // 顺序错误
		{Title: "x", DeliverAfter: ptr(t0.Add(time.Hour)), ExpiresAt: ptr(t0.Add(time.Hour))},   // 相等没有投递窗口
	}
	for i, in := range bad {
		if _, err := svc.Submit(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("case %d: err = %v, want ErrInvalid", i, err)
		}
	}

	// 审批类建议 urgent（不自动改写）。
	if got := SuggestedPriority(CategoryApproval); got != PriorityUrgent {
		t.Errorf("approval suggestion = %q", got)
	}
}

func TestClaimOrdersByPriority(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	low := submit(t, svc, SubmitInput{Title: "low", Priority: PriorityLow, DeliveryPolicy: PolicyBatch})
	normal := submit(t, svc, SubmitInput{Title: "normal", Priority: PriorityNormal})
	urgent := submit(t, svc, SubmitInput{Title: "urgent", Priority: PriorityUrgent})
	high := submit(t, svc, SubmitInput{Title: "high", Priority: PriorityHigh})

	got, err := svc.ClaimDue(ctx, t0, "win-1", 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != urgent.ID || got[1].ID != high.ID {
		t.Fatalf("first claim = %v", titles(got))
	}
	for _, n := range got {
		if n.State != StateDelivered || n.Attempts != 1 || n.DeliveredAt == nil {
			t.Errorf("claimed = %+v", n)
		}
	}

	got, err = svc.ClaimDue(ctx, t0, "win-1", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != normal.ID || got[1].ID != low.ID {
		t.Fatalf("second claim = %v", titles(got))
	}

	// 再领应为空。
	got, err = svc.ClaimDue(ctx, t0, "win-1", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("third claim = %v, want empty", titles(got))
	}
}

func TestClaimRespectsAllowAndTarget(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	only := submit(t, svc, SubmitInput{Title: "only", Priority: PriorityNormal})
	submit(t, svc, SubmitInput{Title: "phone", Priority: PriorityUrgent, TargetDevice: "android-1"})
	submit(t, svc, SubmitInput{Title: "later", Priority: PriorityUrgent, DeliverAfter: ptr(t0.Add(time.Hour))})

	got, err := svc.ClaimDue(ctx, t0, "win-1", 10, func(n store.Notification) bool {
		return n.Title == "only"
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != only.ID {
		t.Fatalf("claim = %v", titles(got))
	}
}

func TestAckStateMachine(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	n := submit(t, svc, SubmitInput{Title: "审批", Priority: PriorityUrgent})
	claimed, err := svc.ClaimDue(ctx, t0, "win-1", 1, nil)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim: %v %v", claimed, err)
	}

	read, err := svc.Ack(ctx, n.ID, AckInput{State: StateRead})
	if err != nil {
		t.Fatal(err)
	}
	if read.State != StateRead || read.ReadAt == nil {
		t.Fatalf("read = %+v", read)
	}
	// 幂等。
	if again, err := svc.Ack(ctx, n.ID, AckInput{State: StateRead}); err != nil || again.State != StateRead {
		t.Fatalf("idempotent read = %+v %v", again, err)
	}

	dismissed, err := svc.Ack(ctx, n.ID, AckInput{State: StateDismissed})
	if err != nil {
		t.Fatal(err)
	}
	if dismissed.State != StateDismissed || dismissed.DismissedAt == nil {
		t.Fatalf("dismissed = %+v", dismissed)
	}
	if _, err := svc.Cancel(ctx, n.ID); !errors.Is(err, ErrInvalidState) {
		t.Errorf("cancel dismissed err = %v, want ErrInvalidState", err)
	}

	// 未投递的通知不能直接 ack read。
	q := submit(t, svc, SubmitInput{Title: "queued"})
	if _, err := svc.Ack(ctx, q.ID, AckInput{State: StateRead}); !errors.Is(err, ErrInvalidState) {
		t.Errorf("read queued err = %v, want ErrInvalidState", err)
	}
	if _, err := svc.Ack(ctx, q.ID, AckInput{State: "nonsense"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad ack err = %v, want ErrInvalid", err)
	}
}

func TestFailedDeliveryRetriesThenExpires(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	n := submit(t, svc, SubmitInput{Title: "报告"})

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		claimed, err := svc.ClaimDue(ctx, t0, "win-1", 1, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(claimed) != 1 {
			t.Fatalf("attempt %d: no notification claimed", attempt)
		}
		got, err := svc.Ack(ctx, n.ID, AckInput{State: "failed", Error: "device offline"})
		if err != nil {
			t.Fatalf("attempt %d ack failed: %v", attempt, err)
		}
		if attempt < maxAttempts {
			if got.State != StateQueued || got.LastError != "device offline" {
				t.Fatalf("attempt %d: got %+v, want queued with error", attempt, got)
			}
			if got.DeliveredAt != nil {
				t.Errorf("attempt %d: deliveredAt should be cleared", attempt)
			}
		} else {
			if got.State != StateExpired {
				t.Fatalf("attempt %d: got %q, want expired", attempt, got.State)
			}
		}
	}
}

func TestUpdateAndCancel(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	n := submit(t, svc, SubmitInput{Title: "旧标题"})

	updated, err := svc.Update(ctx, n.ID, func(x *store.Notification) error {
		x.Title = "新标题"
		x.Priority = PriorityHigh
		x.State = StateDelivered // 不应生效
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "新标题" || updated.Priority != PriorityHigh || updated.State != StateQueued {
		t.Fatalf("updated = %+v", updated)
	}

	if _, err := svc.Update(ctx, n.ID, func(x *store.Notification) error {
		x.Priority = "bogus"
		return nil
	}); !errors.Is(err, ErrInvalid) {
		t.Errorf("invalid update err = %v, want ErrInvalid", err)
	}

	cancelled, err := svc.Cancel(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.State != StateCancelled {
		t.Fatalf("cancelled = %+v", cancelled)
	}
	if again, err := svc.Cancel(ctx, n.ID); err != nil || again.State != StateCancelled {
		t.Fatalf("idempotent cancel = %v %v", again, err)
	}
	if _, err := svc.Update(ctx, n.ID, nil); !errors.Is(err, ErrInvalidState) {
		t.Errorf("update cancelled err = %v, want ErrInvalidState", err)
	}
	if claimed, _ := svc.ClaimDue(ctx, t0, "win-1", 10, nil); len(claimed) != 0 {
		t.Errorf("cancelled should not be claimed: %v", titles(claimed))
	}
}

func TestExpireDueAndCount(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	submit(t, svc, SubmitInput{Title: "a", ExpiresAt: ptr(t0.Add(time.Hour))})
	submit(t, svc, SubmitInput{Title: "b"})

	if n, err := svc.PendingCount(ctx); err != nil || n != 2 {
		t.Fatalf("pending = %d, %v; want 2", n, err)
	}
	expired, err := svc.ExpireDue(ctx, t0.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if expired != 1 {
		t.Errorf("expired = %d, want 1", expired)
	}
	if n, _ := svc.PendingCount(ctx); n != 1 {
		t.Errorf("pending after expire = %d, want 1", n)
	}
}

func TestTransitionHelpers(t *testing.T) {
	if !CanTransition(StateQueued, StateDelivered) || !CanTransition(StateDelivered, StateRead) {
		t.Error("expected normal transitions")
	}
	if CanTransition(StateRead, StateDelivered) {
		t.Error("read -> delivered must be illegal")
	}
	if !CanTransition(StateRead, StateRead) {
		t.Error("same state should be idempotent")
	}
	if !IsTerminal(StateExpired) || IsTerminal(StateDelivered) {
		t.Error("terminal states wrong")
	}
	if PriorityRank(PriorityUrgent) <= PriorityRank(PriorityHigh) {
		t.Error("urgent must outrank high")
	}
}

func ptr(t time.Time) *time.Time { return &t }

func titles(ns []store.Notification) []string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = n.Title
	}
	return out
}
