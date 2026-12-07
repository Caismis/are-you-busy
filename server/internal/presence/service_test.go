package presence

import (
	"context"
	"testing"
	"time"

	"github.com/attention-gateway/server/internal/store"
)

func TestServiceEndToEnd(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	base := at(12, 0)
	now := base
	st.SetClock(func() time.Time { return now })

	raw := []byte(`{"screenLocked":false,"fullscreen":true,"idleSeconds":2,"inputActive":true,"foregroundApp":"Code.exe","foregroundCategory":"work"}`)
	if err := st.RecordSignals(ctx, []store.Signal{{
		DeviceID: "win-1", Platform: "windows", ObservedAt: base.Add(-5 * time.Second), Payload: raw,
	}}); err != nil {
		t.Fatal(err)
	}

	svc := NewService(&StoreSource{St: st}, testConfig()).
		WithSink(StoreSink{St: st}).
		WithClock(func() time.Time { return now })

	got, err := svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateDeepFocus || got.Source != SourceInferred {
		t.Fatalf("status = %+v, want inferred deep_focus", got)
	}
	snap, err := st.LatestStatusSnapshot(ctx)
	if err != nil {
		t.Fatalf("expected snapshot saved: %v", err)
	}
	if snap.State != string(StateDeepFocus) {
		t.Errorf("snapshot state = %q", snap.State)
	}

	// 同一状态在 60s 内不重复落库。
	before, err := countSnapshots(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Status(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := countSnapshots(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("snapshot count changed %d -> %d within throttle window", before, after)
	}

	// 主动设置覆盖推断。
	until := base.Add(45 * time.Minute)
	if _, err := st.SetExplicitState(ctx, store.ExplicitState{
		Agent: "user", State: string(StateIdle), Interruptibility: 0.9, Note: "在休息", Until: &until,
	}); err != nil {
		t.Fatal(err)
	}
	got, err = svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != SourceExplicit || got.State != StateIdle || got.Interruptibility != 0.9 {
		t.Fatalf("status = %+v, want explicit idle 0.9", got)
	}

	// 清除主动状态后回到推断。
	if _, err := st.ClearExplicitState(ctx, now); err != nil {
		t.Fatal(err)
	}
	got, err = svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != SourceInferred {
		t.Fatalf("source = %q, want inferred after clear", got.Source)
	}

	// 专注计时器覆盖推断。
	if _, err := st.StartFocusTimer(ctx, store.FocusTimer{Label: "写代码", DurationSeconds: 3600}); err != nil {
		t.Fatal(err)
	}
	got, err = svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateDeepFocus || got.Source != SourceExplicit {
		t.Fatalf("status = %+v, want explicit focus timer", got)
	}
	if got.EstimatedFreeAt == nil || !got.EstimatedFreeAt.Equal(base.Add(time.Hour)) {
		t.Fatalf("estimatedFreeAt = %v, want %v", got.EstimatedFreeAt, base.Add(time.Hour))
	}

	// 计时器结束后（时钟推进）回到推断。
	now = base.Add(61 * time.Minute)
	got, err = svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != SourceInferred {
		t.Fatalf("source = %q, want inferred after timer end", got.Source)
	}
}

func TestServiceSkipsMalformedPayload(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	base := at(12, 0)
	st.SetClock(func() time.Time { return base })
	if err := st.RecordSignals(ctx, []store.Signal{{
		DeviceID: "win-1", Platform: "windows", ObservedAt: base, Payload: []byte(`{not json`),
	}}); err != nil {
		t.Fatal(err)
	}
	svc := NewService(&StoreSource{St: st}, testConfig()).WithClock(func() time.Time { return base })
	got, err := svc.Status(ctx)
	if err != nil {
		t.Fatalf("status should not fail on malformed payload: %v", err)
	}
	if got.Confidence > 0.1 {
		t.Errorf("confidence = %v, want low", got.Confidence)
	}
}

func countSnapshots(ctx context.Context, st *store.Store) (int, error) {
	var n int
	err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM status_snapshots`).Scan(&n)
	return n, err
}
