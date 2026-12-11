package reporter

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/attention-gateway/client-windows/internal/protocol"
	"github.com/attention-gateway/client-windows/internal/sensor"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(discardWriter{}, &slog.HandlerOptions{Level: slog.LevelError}))
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

// fakeQueue 是内存队列。
type fakeQueue struct {
	items  []protocol.Signal
	closed bool
}

func (q *fakeQueue) Add(sig protocol.Signal) error {
	if q.closed {
		return errors.New("queue closed")
	}
	q.items = append(q.items, sig)
	return nil
}
func (q *fakeQueue) Pending() []protocol.Signal { return append([]protocol.Signal(nil), q.items...) }
func (q *fakeQueue) Drop(n int) error {
	if n <= 0 || len(q.items) == 0 {
		return nil
	}
	if n >= len(q.items) {
		q.items = nil
		return nil
	}
	q.items = append([]protocol.Signal(nil), q.items[n:]...)
	return nil
}
func (q *fakeQueue) Len() int { return len(q.items) }

// fakeSampler 按顺序返回预设快照。
type fakeSampler struct {
	snaps []sensor.Snapshot
	errs  []error
	i     int
}

func (s *fakeSampler) Sample(ctx context.Context) (sensor.Snapshot, error) {
	if len(s.snaps) == 0 {
		return sensor.Snapshot{}, errors.New("no snapshots configured")
	}
	i := s.i
	if i >= len(s.snaps) {
		i = len(s.snaps) - 1
	}
	s.i++
	var err error
	if len(s.errs) > 0 {
		j := i
		if j >= len(s.errs) {
			j = len(s.errs) - 1
		}
		err = s.errs[j]
	}
	return s.snaps[i], err
}

// permanentErr 模拟 server 返回 400。
type permanentErr struct{ msg string }

func (e permanentErr) Error() string   { return e.msg }
func (e permanentErr) Permanent() bool { return true }

// fakeSink 记录收到的信号。
//
// reject 按 IdleSeconds 指定会被 server 拒绝的信号；批量请求里只要有一条被拒，
// 整个请求返回错误（与 server 的 400 行为一致）。
type fakeSink struct {
	got     []protocol.Signal
	calls   int
	failAll error
	reject  map[int]error
}

func (s *fakeSink) PostSignals(ctx context.Context, sigs []protocol.Signal) error {
	s.calls++
	if s.failAll != nil {
		return s.failAll
	}
	for _, sig := range sigs {
		if err, ok := s.reject[sig.Signals.IdleSeconds]; ok {
			return err
		}
	}
	s.got = append(s.got, sigs...)
	return nil
}

func newTestReporter(t *testing.T, opts Options) (*Reporter, *fakeQueue, *fakeSink) {
	t.Helper()
	if opts.Queue == nil {
		opts.Queue = &fakeQueue{}
	}
	if opts.Sink == nil {
		opts.Sink = &fakeSink{}
	}
	if opts.DeviceID == "" {
		opts.DeviceID = "win-test"
	}
	if opts.Logger == nil {
		opts.Logger = quietLogger()
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC) }
	}
	r, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	q, _ := opts.Queue.(*fakeQueue)
	s, _ := opts.Sink.(*fakeSink)
	return r, q, s
}

func TestTickReportsAndSchedules(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	sampler := &fakeSampler{snaps: []sensor.Snapshot{{
		ObservedAt:         now,
		IdleSeconds:        2,
		InputActive:        true,
		ForegroundApp:      "Code.exe",
		ForegroundCategory: "work",
	}}}
	r, q, sink := newTestReporter(t, Options{Sampler: sampler})

	next, err := r.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if next != DefaultPolicy().Active {
		t.Errorf("next = %v, want %v", next, DefaultPolicy().Active)
	}
	if len(sink.got) != 1 {
		t.Fatalf("sink got %d signals, want 1", len(sink.got))
	}
	got := sink.got[0]
	if got.DeviceID != "win-test" || got.Platform != "windows" {
		t.Errorf("signal identity = %+v", got)
	}
	if got.Signals.ForegroundApp != "Code.exe" || got.Signals.IdleSeconds != 2 {
		t.Errorf("payload = %+v", got.Signals)
	}
	if !got.ObservedAt.Equal(now) {
		t.Errorf("observedAt = %v", got.ObservedAt)
	}
	if q.Len() != 0 {
		t.Errorf("queue should be empty after successful flush, got %d", q.Len())
	}
}

func TestTickBuffersWhenOfflineAndRecovers(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	sampler := &fakeSampler{snaps: []sensor.Snapshot{
		{ObservedAt: now, IdleSeconds: 1, InputActive: true},
		{ObservedAt: now.Add(time.Minute), IdleSeconds: 61},
	}}
	queue := &fakeQueue{}
	sink := &fakeSink{failAll: errors.New("network unreachable")}
	r, _, _ := newTestReporter(t, Options{Sampler: sampler, Queue: queue, Sink: sink})

	if _, err := r.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if queue.Len() != 1 {
		t.Fatalf("offline tick should buffer one signal, got %d", queue.Len())
	}
	if len(sink.got) != 0 {
		t.Fatalf("sink should not have accepted anything: %v", sink.got)
	}

	// 网络恢复：同一轮把积压的 2 条一次性批量补报。
	sink.failAll = nil
	if _, err := r.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if queue.Len() != 0 {
		t.Errorf("queue should drain after recovery, got %d", queue.Len())
	}
	if len(sink.got) != 2 {
		t.Fatalf("sink got %d signals, want 2", len(sink.got))
	}
	if !sink.got[0].ObservedAt.Equal(now) || !sink.got[1].ObservedAt.Equal(now.Add(time.Minute)) {
		t.Errorf("retransmit order broken: %+v", sink.got)
	}
}

func TestFlushDropsPermanentlyRejectedSignals(t *testing.T) {
	queue := &fakeQueue{items: []protocol.Signal{
		protocol.NewSignal("d", protocol.SignalPayload{IdleSeconds: 0}, time.Now()),
		protocol.NewSignal("d", protocol.SignalPayload{IdleSeconds: 1}, time.Now()),
	}}
	sink := &fakeSink{reject: map[int]error{0: permanentErr{"bad request"}}}
	r, _, _ := newTestReporter(t, Options{
		Sampler: &fakeSampler{snaps: []sensor.Snapshot{{ObservedAt: time.Now()}}},
		Queue:   queue,
		Sink:    sink,
	})
	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if queue.Len() != 0 {
		t.Errorf("permanently rejected signal should be dropped, queue = %d", queue.Len())
	}
	if len(sink.got) != 1 || sink.got[0].Signals.IdleSeconds != 1 {
		t.Errorf("only the good signal should be delivered, got %+v", sink.got)
	}
}

func TestFlushStopsOnRetryableError(t *testing.T) {
	queue := &fakeQueue{items: []protocol.Signal{
		protocol.NewSignal("d", protocol.SignalPayload{}, time.Now()),
		protocol.NewSignal("d", protocol.SignalPayload{}, time.Now()),
	}}
	boom := errors.New("timeout")
	sink := &fakeSink{failAll: boom}
	r, _, _ := newTestReporter(t, Options{
		Sampler: &fakeSampler{snaps: []sensor.Snapshot{{ObservedAt: time.Now()}}},
		Queue:   queue,
		Sink:    sink,
	})
	err := r.Flush(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("Flush err = %v, want %v", err, boom)
	}
	if queue.Len() != 2 {
		t.Errorf("queue should keep both signals, got %d", queue.Len())
	}
}

func TestFlushBatchesAndRespectsLimit(t *testing.T) {
	var items []protocol.Signal
	for i := 0; i < 5; i++ {
		items = append(items, protocol.NewSignal("d", protocol.SignalPayload{IdleSeconds: i}, time.Now()))
	}
	queue := &fakeQueue{items: items}
	sink := &fakeSink{}
	r, _, _ := newTestReporter(t, Options{
		Sampler:    &fakeSampler{snaps: []sensor.Snapshot{{ObservedAt: time.Now()}}},
		Queue:      queue,
		Sink:       sink,
		FlushBatch: 2,
		FlushLimit: 4,
	})
	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if len(sink.got) != 4 || queue.Len() != 1 {
		t.Fatalf("got %d sent, %d queued; want 4/1", len(sink.got), queue.Len())
	}
	if sink.calls != 2 {
		t.Errorf("calls = %d, want 2 batches of 2", sink.calls)
	}
}

func TestFlushBatchSizeClampedToServerLimit(t *testing.T) {
	r, err := New(Options{
		DeviceID:   "d",
		Sampler:    &fakeSampler{snaps: []sensor.Snapshot{{ObservedAt: time.Now()}}},
		Sink:       &fakeSink{},
		Queue:      &fakeQueue{},
		Logger:     quietLogger(),
		FlushBatch: 10000,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if r.flushBatch != 500 {
		t.Errorf("flushBatch = %d, want server cap 500", r.flushBatch)
	}
	if r.flushLimit < r.flushBatch {
		t.Errorf("flushLimit %d < flushBatch %d", r.flushLimit, r.flushBatch)
	}
}

func TestPartialSampleFailureStillReports(t *testing.T) {
	now := time.Now()
	sampler := &fakeSampler{
		snaps: []sensor.Snapshot{{ObservedAt: now, ForegroundApp: "Code.exe", ForegroundCategory: "work"}},
		errs:  []error{errors.New("media sensor failed")},
	}
	r, _, sink := newTestReporter(t, Options{Sampler: sampler})
	if _, err := r.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(sink.got) != 1 {
		t.Fatalf("partial failure should still report, got %d", len(sink.got))
	}
}

func TestTotalSampleFailureSkipsReport(t *testing.T) {
	sampler := &fakeSampler{
		snaps: []sensor.Snapshot{{}}, // ObservedAt 为零
		errs:  []error{errors.New("all sensors failed")},
	}
	r, q, sink := newTestReporter(t, Options{Sampler: sampler})
	if _, err := r.Tick(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	if len(sink.got) != 0 || q.Len() != 0 {
		t.Errorf("nothing should be reported: sent=%d queued=%d", len(sink.got), q.Len())
	}
}

func TestRunStopsOnContextCancel(t *testing.T) {
	sampler := &fakeSampler{snaps: []sensor.Snapshot{{ObservedAt: time.Now()}}}
	r, _, _ := newTestReporter(t, Options{
		Sampler: sampler,
		Policy:  Policy{Active: 10 * time.Millisecond, Idle: 10 * time.Millisecond, DeepIdle: 10 * time.Millisecond, DeepIdleThreshold: time.Hour},
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
}

func TestNewValidation(t *testing.T) {
	sampler := &fakeSampler{snaps: []sensor.Snapshot{{ObservedAt: time.Now()}}}
	sink := &fakeSink{}
	q := &fakeQueue{}
	cases := []struct {
		name string
		opts Options
	}{
		{"no device", Options{Sampler: sampler, Sink: sink, Queue: q}},
		{"no sampler", Options{DeviceID: "d", Sink: sink, Queue: q}},
		{"no sink", Options{DeviceID: "d", Sampler: sampler, Queue: q}},
		{"no queue", Options{DeviceID: "d", Sampler: sampler, Sink: sink}},
		{"bad policy", Options{DeviceID: "d", Sampler: sampler, Sink: sink, Queue: q,
			Policy: Policy{Active: time.Second, Idle: time.Second, DeepIdle: time.Second, DeepIdleThreshold: -1}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.opts); err == nil {
				t.Error("expected error")
			}
		})
	}
}

func TestTickUsesDynamicPolicyAndDevice(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	sampler := &fakeSampler{snaps: []sensor.Snapshot{{ObservedAt: now, IdleSeconds: 1, InputActive: true}}}
	hot := Policy{Active: 42 * time.Second, Idle: 60 * time.Second, DeepIdle: 5 * time.Minute,
		DeepIdleThreshold: 15 * time.Minute, InputActiveWindow: 5 * time.Second}
	r, _, sink := newTestReporter(t, Options{
		Sampler:    sampler,
		PolicyFn:   func() Policy { return hot },
		DeviceIDFn: func() string { return "win-hot" },
	})
	reportCallbacks := 0
	r.SetOnReport(func(time.Time) { reportCallbacks++ })

	next, err := r.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if next != hot.Active {
		t.Errorf("next = %v, want dynamic active %v", next, hot.Active)
	}
	if len(sink.got) != 1 || sink.got[0].DeviceID != "win-hot" {
		t.Errorf("signal device id not hot-updated: %+v", sink.got)
	}
	if r.LastReport().IsZero() {
		t.Error("LastReport is zero after a successful tick")
	}
	if reportCallbacks != 1 {
		t.Errorf("report callback count = %d, want 1", reportCallbacks)
	}

	// 动态策略非法时退回构造时的策略，不能拿坏值调度。
	r2, _, _ := newTestReporter(t, Options{
		Sampler:  &fakeSampler{snaps: []sensor.Snapshot{{ObservedAt: now}}},
		PolicyFn: func() Policy { return Policy{} },
	})
	if next, err := r2.Tick(context.Background()); err != nil || next != DefaultPolicy().Active {
		t.Errorf("invalid dynamic policy: next=%v err=%v, want %v", next, err, DefaultPolicy().Active)
	}
}
