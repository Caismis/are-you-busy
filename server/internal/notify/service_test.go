package notify

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"sync"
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
		{SourceAgent: "x"}, // 没有内容
		{Title: strings.Repeat("x", maxTitleRunes+1)},                                           // 标题超长
		{Title: "x", Body: strings.Repeat("x", maxBodyRunes+1)},                                 // 正文超长
		{Title: "x", Metadata: map[string]any{"padding": strings.Repeat("x", maxMetadata)}},     // metadata 超长
		{Title: "x", Priority: "asap"},                                                          // 优先级非法
		{Title: "x", DeliveryPolicy: "whenever"},                                                // 策略非法
		{Title: "x", ExpiresAt: ptr(t0.Add(-time.Minute))},                                      // 已过期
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

	// 从未被领取的通知不能伪造 read/delivered/dismissed；这些回执只可能来自真实领取。
	q := submit(t, svc, SubmitInput{Title: "queued"})
	for _, state := range []string{StateRead, StateDelivered, StateDismissed} {
		if _, err := svc.Ack(ctx, q.ID, AckInput{State: state}); !errors.Is(err, ErrInvalidState) {
			t.Errorf("pre-claim %s err = %v, want ErrInvalidState", state, err)
		}
	}

	// 领取超时重试后，上一轮真实用户 read 仍必须能落库；否则会丢掉用户已读事实。
	claimed, err = svc.ClaimDue(ctx, t0, "win-1", 1, nil)
	if err != nil || len(claimed) != 1 || claimed[0].ID != q.ID {
		t.Fatalf("claim queued notification: %v %v", claimed, err)
	}
	if _, err := svc.RecoverUnconfirmedDeliveries(ctx, t0.Add(deliveryConfirmationTimeout).Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	readQueued, err := svc.Ack(ctx, q.ID, AckInput{State: StateRead})
	if err != nil || readQueued.State != StateRead {
		t.Errorf("read requeued notification = %+v %v, want accepted", readQueued, err)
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
			if got.DeliveredAt == nil {
				t.Errorf("attempt %d: deliveredAt should preserve claim evidence", attempt)
			}
		} else {
			if got.State != StateExpired {
				t.Fatalf("attempt %d: got %q, want expired", attempt, got.State)
			}
		}
	}
}

func TestUnconfirmedDeliveryIsRequeuedAfterAckTimeout(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	n := submit(t, svc, SubmitInput{Title: "审批", Priority: PriorityUrgent})

	claimed, err := svc.ClaimDue(ctx, t0, "android-1", 1, nil)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim: %v %v", claimed, err)
	}
	stored, err := svc.Get(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.DeliveredAt == nil || stored.DeliveryConfirmedAt != nil {
		t.Fatalf("claim confirmation: delivered=%v confirmed=%v", stored.DeliveredAt, stored.DeliveryConfirmedAt)
	}

	changed, err := svc.RecoverUnconfirmedDeliveries(ctx, t0.Add(deliveryConfirmationTimeout).Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if changed != 1 {
		t.Fatalf("changed = %d, want 1", changed)
	}
	got, err := svc.Get(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateQueued || got.DeliveredAt == nil || got.LastError == "" {
		t.Fatalf("recovered = %+v, want queued with preserved claim timestamp and timeout error", got)
	}
}

func TestLateReceiptAfterLeaseRequeueAndNaturalExpiryIsRecorded(t *testing.T) {
	svc, _ := newTestService(t)
	now := t0
	svc.WithClock(func() time.Time { return now })
	ctx := context.Background()
	expires := t0.Add(3 * time.Minute)
	n := submit(t, svc, SubmitInput{Title: "恢复后又自然过期", ExpiresAt: &expires})
	if _, err := svc.ClaimDue(ctx, t0, "android-1", 1, nil); err != nil {
		t.Fatal(err)
	}
	recoveryTime := t0.Add(deliveryConfirmationTimeout).Add(time.Second)
	if _, err := svc.RecoverUnconfirmedDeliveries(ctx, recoveryTime); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ExpireDue(ctx, expires.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	stored, err := svc.Get(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.State != StateExpired || stored.DeliveredAt == nil {
		t.Fatalf("setup = %+v, want expired with preserved claim timestamp", stored)
	}
	now = expires.Add(2 * time.Second)
	acked, err := svc.Ack(ctx, n.ID, AckInput{State: StateRead})
	if err != nil {
		t.Fatalf("late read after lease requeue and natural expiry: %v", err)
	}
	if acked.State != StateRead || acked.ReadAt == nil || acked.DeliveryConfirmedAt == nil {
		t.Fatalf("late read = %+v, want recorded read", acked)
	}
}

func TestDeliveredAckPreventsUnconfirmedRecovery(t *testing.T) {
	svc, _ := newTestService(t)
	now := t0
	svc.WithClock(func() time.Time { return now })
	ctx := context.Background()
	n := submit(t, svc, SubmitInput{Title: "审批", Priority: PriorityUrgent})
	if _, err := svc.ClaimDue(ctx, t0, "android-1", 1, nil); err != nil {
		t.Fatal(err)
	}

	now = now.Add(time.Second)
	acked, err := svc.Ack(ctx, n.ID, AckInput{State: StateDelivered})
	if err != nil {
		t.Fatal(err)
	}
	if acked.DeliveredAt == nil || acked.DeliveryConfirmedAt == nil {
		t.Fatalf("delivered ack did not confirm receipt: %+v", acked)
	}
	changed, err := svc.RecoverUnconfirmedDeliveries(ctx, t0.Add(deliveryConfirmationTimeout).Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if changed != 0 {
		t.Fatalf("changed = %d, want 0", changed)
	}
	got, err := svc.Get(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateDelivered {
		t.Fatalf("state = %q, want delivered", got.State)
	}
}

func TestStaleFailedAckDoesNotUndoConfirmedDelivery(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	n := submit(t, svc, SubmitInput{Title: "审批", Priority: PriorityUrgent})

	if _, err := svc.ClaimDue(ctx, t0, "android-1", 1, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RecoverUnconfirmedDeliveries(ctx, t0.Add(deliveryConfirmationTimeout).Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ClaimDue(ctx, t0.Add(3*time.Minute), "android-2", 1, nil); err != nil {
		t.Fatal(err)
	}
	acked, err := svc.Ack(ctx, n.ID, AckInput{State: StateDelivered})
	if err != nil {
		t.Fatal(err)
	}
	if acked.DeliveryConfirmedAt == nil {
		t.Fatalf("second claim was not confirmed: %+v", acked)
	}

	got, err := svc.Ack(ctx, n.ID, AckInput{State: "failed", Error: "stale first attempt"})
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateDelivered || got.DeliveryConfirmedAt == nil {
		t.Fatalf("stale failure changed confirmed delivery: %+v", got)
	}
}

func TestReadAckSurvivesRecoveryRequeue(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	n := submit(t, svc, SubmitInput{Title: "审批", Priority: PriorityUrgent})
	if _, err := svc.ClaimDue(ctx, t0, "android-1", 1, nil); err != nil {
		t.Fatal(err)
	}
	changed, err := svc.RecoverUnconfirmedDeliveries(ctx, t0.Add(deliveryConfirmationTimeout).Add(time.Second))
	if err != nil || changed != 1 {
		t.Fatalf("recover = %d %v, want 1", changed, err)
	}
	got, err := svc.Ack(ctx, n.ID, AckInput{State: StateRead})
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateRead || got.ReadAt == nil {
		t.Fatalf("read after requeue = %+v, want read", got)
	}
}

func TestDeliveredAckAfterRecoveryRequeueConfirmsOriginalDisplay(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	n := submit(t, svc, SubmitInput{Title: "审批", Priority: PriorityUrgent})
	if _, err := svc.ClaimDue(ctx, t0, "android-1", 1, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RecoverUnconfirmedDeliveries(ctx, t0.Add(deliveryConfirmationTimeout).Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Ack(ctx, n.ID, AckInput{State: StateDelivered})
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateDelivered || got.DeliveryConfirmedAt == nil {
		t.Fatalf("late delivered ack after requeue = %+v, want confirmed delivered", got)
	}
}

func TestLateDeliveredAckDoesNotOverwriteRecovery(t *testing.T) {
	svc, st := newTestService(t)
	ctx := context.Background()
	n := submit(t, svc, SubmitInput{Title: "审批", Priority: PriorityUrgent})
	if _, err := svc.ClaimDue(ctx, t0, "android-1", 1, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RecoverUnconfirmedDeliveries(ctx, t0.Add(deliveryConfirmationTimeout).Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	confirmed, err := st.ConfirmDelivered(ctx, n.ID, t0.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if confirmed {
		t.Fatal("late delivered ack confirmed after recovery had requeued the notification")
	}
	got, err := svc.Get(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateQueued {
		t.Fatalf("state = %q, want queued", got.State)
	}
}

func TestUnconfirmedDeliveryExpiresAfterMaxAttempts(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	n := submit(t, svc, SubmitInput{Title: "审批", Priority: PriorityUrgent})

	for attempt := 1; attempt < maxAttempts; attempt++ {
		if _, err := svc.ClaimDue(ctx, t0, "android-1", 1, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Ack(ctx, n.ID, AckInput{State: "failed", Error: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.ClaimDue(ctx, t0, "android-1", 1, nil); err != nil {
		t.Fatal(err)
	}
	changed, err := svc.RecoverUnconfirmedDeliveries(ctx, t0.Add(deliveryConfirmationTimeout).Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if changed != 1 {
		t.Fatalf("changed = %d, want 1", changed)
	}
	got, err := svc.Get(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateExpired {
		t.Fatalf("state = %q, want expired", got.State)
	}
}

func expireAfterFinalUnconfirmedClaim(t *testing.T, svc *Service, title string) store.Notification {
	t.Helper()
	ctx := context.Background()
	n := submit(t, svc, SubmitInput{Title: title, Priority: PriorityUrgent})
	for attempt := 1; attempt < maxAttempts; attempt++ {
		if _, err := svc.ClaimDue(ctx, t0, "android-1", 1, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Ack(ctx, n.ID, AckInput{State: "failed", Error: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.ClaimDue(ctx, t0, "android-1", 1, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RecoverUnconfirmedDeliveries(ctx, t0.Add(deliveryConfirmationTimeout).Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Get(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateExpired || got.DeliveredAt == nil {
		t.Fatalf("setup state = %+v, want expired after a delivery attempt", got)
	}
	return got
}

func TestLateDeliveredAckAfterRecoveryExpiryIsRecorded(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	n := expireAfterFinalUnconfirmedClaim(t, svc, "审批")

	got, err := svc.Ack(ctx, n.ID, AckInput{State: StateDelivered})
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateDelivered || got.DeliveryConfirmedAt == nil || got.LastError != "" {
		t.Fatalf("late delivered ack after expiry = %+v, want confirmed delivered", got)
	}
}

func TestUserActionsAfterRecoveryExpiryAreRecorded(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	readID := expireAfterFinalUnconfirmedClaim(t, svc, "读我").ID
	dismissedID := expireAfterFinalUnconfirmedClaim(t, svc, "划掉我").ID

	read, err := svc.Ack(ctx, readID, AckInput{State: StateRead})
	if err != nil {
		t.Fatal(err)
	}
	if read.State != StateRead || read.ReadAt == nil || read.DeliveryConfirmedAt == nil {
		t.Fatalf("read after expiry = %+v, want recorded read", read)
	}
	dismissed, err := svc.Ack(ctx, dismissedID, AckInput{State: StateDismissed})
	if err != nil {
		t.Fatal(err)
	}
	if dismissed.State != StateDismissed || dismissed.DismissedAt == nil || dismissed.DeliveryConfirmedAt == nil {
		t.Fatalf("dismissed after expiry = %+v, want recorded dismissed", dismissed)
	}
}

func TestUserActionAfterExplicitFailureExpiryIsRecorded(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	n := submit(t, svc, SubmitInput{Title: "从未弹出"})
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if _, err := svc.ClaimDue(ctx, t0, "android-1", 1, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Ack(ctx, n.ID, AckInput{State: "failed", Error: "notification permission denied"}); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := svc.Get(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.State != StateExpired {
		t.Fatalf("state = %q, want expired", stored.State)
	}
	acked, err := svc.Ack(ctx, n.ID, AckInput{State: StateRead})
	if err != nil {
		t.Fatalf("read after explicit failure expiry: %v", err)
	}
	if acked.State != StateRead || acked.ReadAt == nil {
		t.Fatalf("read after explicit failure expiry = %+v, want recorded read", acked)
	}
}

func TestUserActionAfterNaturalExpiryIsStillRejected(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	n := submit(t, svc, SubmitInput{Title: "没投递就过期", ExpiresAt: ptr(t0.Add(time.Minute))})
	if _, err := svc.ExpireDue(ctx, t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Ack(ctx, n.ID, AckInput{State: StateRead}); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("read never-delivered expired notification err = %v, want ErrInvalidState", err)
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

func TestCannotEditAfterClaimRecoveryRequeue(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	n := submit(t, svc, SubmitInput{Title: "旧标题"})

	claimed, err := svc.ClaimDue(ctx, t0, "android-1", 1, nil)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim: %v %v", claimed, err)
	}
	if _, err := svc.RecoverUnconfirmedDeliveries(ctx, t0.Add(deliveryConfirmationTimeout).Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	stored, err := svc.Get(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.State != StateQueued {
		t.Fatalf("recovered state = %q, want queued", stored.State)
	}
	if _, err := svc.Update(ctx, n.ID, func(x *store.Notification) error {
		x.Title = "新标题"
		return nil
	}); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("update after claim recovery err = %v, want ErrInvalidState", err)
	}
}

func TestScheduleDoesNotOverwriteConcurrentReceipts(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	ids := make([]string, 0, 24)
	for i := 0; i < 24; i++ {
		n := submit(t, svc, SubmitInput{Title: "并发回执"})
		ids = append(ids, n.ID)
	}
	claimed, err := svc.ClaimDue(ctx, t0, "win-1", len(ids), nil)
	if err != nil || len(claimed) != len(ids) {
		t.Fatalf("claim all: %d %v", len(claimed), err)
	}
	if _, err := svc.RecoverUnconfirmedDeliveries(ctx, t0.Add(deliveryConfirmationTimeout).Add(time.Second)); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := svc.Ack(ctx, id, AckInput{State: StateRead}); err != nil {
				t.Errorf("ack read: %v", err)
			}
		}(id)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := svc.Schedule(ctx, ids, t0.Add(time.Minute)); err != nil {
			t.Errorf("schedule: %v", err)
		}
	}()
	wg.Wait()

	for _, id := range ids {
		got, err := svc.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != StateRead || got.ReadAt == nil {
			t.Fatalf("state after concurrent schedule/ack = %+v, want recorded read", got)
		}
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

func TestNotificationStateMachineRandomSequences(t *testing.T) {
	for seed := int64(1); seed <= 25; seed++ {
		t.Run(fmt.Sprintf("seed_%d", seed), func(t *testing.T) {
			st, err := store.OpenMemory()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { st.Close() })

			now := t0
			clock := func() time.Time { return now }
			st.SetClock(clock)
			svc := New(st).WithClock(clock)
			ctx := context.Background()
			rng := rand.New(rand.NewSource(seed))

			ids := make([]string, 0, 12)
			for i := 0; i < 3; i++ {
				n := submit(t, svc, SubmitInput{Title: fmt.Sprintf("initial-%d", i)})
				ids = append(ids, n.ID)
			}

			maxSeenAttempts := map[string]int{}
			everRead := map[string]bool{}
			everDismissed := map[string]bool{}
			everCancelled := map[string]bool{}
			naturallyExpired := map[string]bool{}
			previousStates := map[string]string{}

			assertInvariants := func(step int) {
				t.Helper()
				for _, id := range ids {
					n, err := svc.Get(ctx, id)
					if err != nil {
						t.Fatalf("step %d seed %d get %s: %v", step, seed, id, err)
					}
					where := fmt.Sprintf("step %d seed %d id %s state %+v", step, seed, id, n)

					switch n.State {
					case StateQueued, StateScheduled, StateDelivered, StateRead, StateDismissed, StateExpired, StateCancelled:
					default:
						t.Fatalf("%s: unknown state %q", where, n.State)
					}
					if n.Attempts < 0 || n.Attempts > maxAttempts {
						t.Fatalf("%s: attempts %d outside [0,%d]", where, n.Attempts, maxAttempts)
					}
					if n.Attempts < maxSeenAttempts[id] {
						t.Fatalf("%s: attempts decreased from %d to %d", where, maxSeenAttempts[id], n.Attempts)
					}
					maxSeenAttempts[id] = n.Attempts
					if n.UpdatedAt.Before(n.CreatedAt) {
						t.Fatalf("%s: updatedAt before createdAt", where)
					}
					if n.DeliveryConfirmedAt != nil && n.DeliveredAt == nil {
						t.Fatalf("%s: confirmation without claim evidence", where)
					}
					if n.State == StateScheduled && n.ScheduledFor == nil {
						t.Fatalf("%s: scheduled without scheduledFor", where)
					}
					if n.State == StateDelivered && n.DeliveredAt == nil {
						t.Fatalf("%s: delivered without deliveredAt", where)
					}
					if n.State == StateDelivered && n.DeliveryConfirmedAt == nil && now.Sub(*n.DeliveredAt) >= deliveryConfirmationTimeout {
						t.Fatalf("%s: unconfirmed delivery survived past lease after recovery", where)
					}
					if n.State == StateRead && (n.ReadAt == nil || n.DeliveryConfirmedAt == nil) {
						t.Fatalf("%s: read without read/confirmation timestamps", where)
					}
					if n.State == StateDismissed && (n.DismissedAt == nil || n.ReadAt == nil || n.DeliveryConfirmedAt == nil) {
						t.Fatalf("%s: dismissed without dismissal/read/confirmation timestamps", where)
					}

					if everCancelled[id] && n.State != StateCancelled {
						t.Fatalf("%s: cancelled state reversed", where)
					}
					if everDismissed[id] && n.State != StateDismissed {
						t.Fatalf("%s: dismissed state reversed", where)
					}
					if naturallyExpired[id] && n.State != StateExpired {
						t.Fatalf("%s: naturally expired notification reversed", where)
					}
					if everRead[id] && n.State != StateRead && n.State != StateDismissed {
						t.Fatalf("%s: read evidence reversed to %q", where, n.State)
					}
					if previousStates[id] == StateExpired && (n.State == StateQueued || n.State == StateScheduled) {
						t.Fatalf("%s: expired notification returned to pending state", where)
					}
					if previousStates[id] == StateCancelled && n.State != StateCancelled {
						t.Fatalf("%s: cancelled transition", where)
					}

					if n.State == StateRead {
						everRead[id] = true
					}
					if n.State == StateDismissed {
						everDismissed[id] = true
					}
					if n.State == StateCancelled {
						everCancelled[id] = true
					}
					if n.State == StateExpired && n.DeliveredAt == nil {
						naturallyExpired[id] = true
					}
					previousStates[id] = n.State
				}
			}

			pickID := func() string {
				return ids[rng.Intn(len(ids))]
			}
			for step := 0; step < 120; step++ {
				switch op := rng.Intn(100); {
				case op < 24 && len(ids) < 12:
					in := SubmitInput{SourceAgent: "random-agent", Title: fmt.Sprintf("seed-%d-step-%d", seed, step)}
					if rng.Intn(3) == 0 {
						expires := now.Add(time.Duration(4+rng.Intn(12)) * time.Minute)
						in.ExpiresAt = &expires
					}
					if rng.Intn(4) == 0 {
						deliverAfter := now.Add(time.Duration(rng.Intn(4)) * time.Minute)
						in.DeliverAfter = &deliverAfter
					}
					if n, err := svc.Submit(ctx, in); err == nil {
						ids = append(ids, n.ID)
					} else {
						t.Fatalf("step %d seed %d submit generated input: %v", step, seed, err)
					}
				case op < 35:
					at := now.Add(time.Duration(rng.Intn(3)) * time.Minute)
					_, _ = svc.Schedule(ctx, []string{pickID()}, at)
				case op < 52:
					device := fmt.Sprintf("device-%d", rng.Intn(3))
					_, _ = svc.ClaimDue(ctx, now, device, 1+rng.Intn(3), nil)
				case op < 78:
					states := []string{StateDelivered, StateRead, StateDismissed, "failed"}
					_, _ = svc.Ack(ctx, pickID(), AckInput{State: states[rng.Intn(len(states))], Error: "random failure"})
				case op < 86:
					_, _ = svc.Cancel(ctx, pickID())
				default:
					now = now.Add(time.Duration(15+rng.Intn(166)) * time.Second)
				}

				// 后台调度器持续运行：先处理自然过期，再处理领取确认租约。
				if _, err := svc.ExpireDue(ctx, now); err != nil {
					t.Fatalf("step %d seed %d expire: %v", step, seed, err)
				}
				if _, err := svc.RecoverUnconfirmedDeliveries(ctx, now); err != nil {
					t.Fatalf("step %d seed %d recover: %v", step, seed, err)
				}
				assertInvariants(step)
			}
		})
	}
}

func TestTransitionHelpers(t *testing.T) {
	if !CanTransition(StateQueued, StateDelivered) || !CanTransition(StateDelivered, StateRead) ||
		!CanTransition(StateDelivered, StateExpired) {
		t.Error("expected normal and lease-expiry transitions")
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
