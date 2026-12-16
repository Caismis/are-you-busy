package notify

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/attention-gateway/client-windows/internal/protocol"
)

type captureWriter struct{}

func (captureWriter) Write(p []byte) (int, error) { return len(p), nil }

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(captureWriter{}, &slog.HandlerOptions{Level: slog.LevelError}))
}

// fakeSource 返回预设通知列表。
type fakeSource struct {
	lists      [][]protocol.Notification
	nextAfter  time.Duration
	err        error
	calls      int
	lastDevice string
}

func (s *fakeSource) PendingNotifications(ctx context.Context, deviceID string, displayDwell time.Duration) (protocol.PendingResult, error) {
	s.calls++
	s.lastDevice = deviceID
	if s.err != nil {
		return protocol.PendingResult{}, s.err
	}
	res := protocol.PendingResult{NextPollAfter: s.nextAfter}
	if len(s.lists) == 0 {
		return res, nil
	}
	i := s.calls - 1
	if i >= len(s.lists) {
		i = len(s.lists) - 1
	}
	res.Notifications = s.lists[i]
	return res, nil
}

// fakeAcker 记录 ack，可按 ID 注入失败。
type fakeAcker struct {
	acks    []ackRecord
	failIDs map[string]int // id -> 剩余失败次数
	failAll error
}

type ackRecord struct {
	ID  string
	Req protocol.AckRequest
}

func (a *fakeAcker) AckNotification(ctx context.Context, id string, req protocol.AckRequest) error {
	if a.failAll != nil {
		return a.failAll
	}
	if n, ok := a.failIDs[id]; ok && n > 0 {
		a.failIDs[id] = n - 1
		return errors.New("ack failed")
	}
	a.acks = append(a.acks, ackRecord{id, req})
	return nil
}

func (a *fakeAcker) last() (ackRecord, bool) {
	if len(a.acks) == 0 {
		return ackRecord{}, false
	}
	return a.acks[len(a.acks)-1], true
}

// fakeNotifier 记录弹出的通知。
type fakeNotifier struct {
	shown  []string
	failID string
	closed bool
}

func (n *fakeNotifier) Show(ctx context.Context, notif protocol.Notification) error {
	if notif.ID == n.failID {
		return errors.New("balloon failed")
	}
	n.shown = append(n.shown, notif.ID)
	return nil
}
func (n *fakeNotifier) Close() error { n.closed = true; return nil }

func newTestWorker(t *testing.T, opts Options) (*Worker, *fakeSource, *fakeAcker, *fakeNotifier) {
	t.Helper()
	if opts.DeviceID == "" {
		opts.DeviceID = "win-test"
	}
	if opts.Logger == nil {
		opts.Logger = testLogger()
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC) }
	}
	src, _ := opts.Source.(*fakeSource)
	ack, _ := opts.Acker.(*fakeAcker)
	notif, _ := opts.Notifier.(*fakeNotifier)
	w, err := NewWorker(opts)
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	return w, src, ack, notif
}

func notif(id, priority string) protocol.Notification {
	return protocol.Notification{ID: id, Title: "T " + id, Body: "B", Priority: priority, SourceAgent: "Dot"}
}

func TestPollShowsAndAcks(t *testing.T) {
	src := &fakeSource{lists: [][]protocol.Notification{{notif("n1", "high")}}}
	ack := &fakeAcker{}
	notifier := &fakeNotifier{}
	w, _, _, _ := newTestWorker(t, Options{Source: src, Acker: ack, Notifier: notifier})

	shown, _, err := w.Poll(context.Background())
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if shown != 1 {
		t.Errorf("shown = %d", shown)
	}
	if len(notifier.shown) != 1 || notifier.shown[0] != "n1" {
		t.Fatalf("notifier shown = %v", notifier.shown)
	}
	rec, ok := ack.last()
	if !ok || rec.ID != "n1" {
		t.Fatalf("ack = %v %v", rec, ok)
	}
	if rec.Req.State != protocol.AckStateDelivered {
		t.Errorf("ack req = %+v", rec.Req)
	}
	if rec.Req.Error != "" {
		t.Errorf("unexpected error in ack: %q", rec.Req.Error)
	}
}

func TestMalformedNotificationLogDoesNotExposeTitle(t *testing.T) {
	var logbuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logbuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	secret := "private appointment details"
	src := &fakeSource{lists: [][]protocol.Notification{{protocol.Notification{Title: secret}}}}
	w, _, ack, notifier := newTestWorker(t, Options{
		Source:   src,
		Acker:    &fakeAcker{},
		Notifier: &fakeNotifier{},
		Logger:   logger,
	})

	if _, _, err := w.Poll(context.Background()); err != nil {
		t.Fatalf("Poll: %v", err)
	}
	logs := logbuf.String()
	if strings.Contains(logs, secret) {
		t.Fatalf("log exposed malformed notification title: %q", logs)
	}
	if !strings.Contains(logs, "titleLength") {
		t.Fatalf("log should retain non-content diagnostics, got %q", logs)
	}
	if len(notifier.shown) != 0 || len(ack.acks) != 0 {
		t.Fatalf("malformed notification should neither show nor ack: shown=%v acks=%v", notifier.shown, ack.acks)
	}
}

func TestPollHonorsNextPollAfter(t *testing.T) {
	src := &fakeSource{nextAfter: 45 * time.Second}
	w, _, _, _ := newTestWorker(t, Options{
		Source:   src,
		Acker:    &fakeAcker{},
		Notifier: &fakeNotifier{},
	})
	_, suggested, err := w.Poll(context.Background())
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if suggested != 45*time.Second {
		t.Errorf("suggested = %v, want 45s", suggested)
	}
	if clampPoll(suggested) != 45*time.Second {
		t.Errorf("clampPoll(45s) = %v", clampPoll(suggested))
	}
}

func TestClampPoll(t *testing.T) {
	cases := map[time.Duration]time.Duration{
		0:                minPollPeriod,
		time.Second:      minPollPeriod,
		30 * time.Second: 30 * time.Second,
		time.Hour:        maxPollPeriod,
	}
	for in, want := range cases {
		if got := clampPoll(in); got != want {
			t.Errorf("clampPoll(%v) = %v, want %v", in, got, want)
		}
	}
}

func TestNextPollDelayDoesNotPostponePendingAck(t *testing.T) {
	if got := nextPollDelay(5*time.Minute, 15*time.Second, true); got != pendingAckRetryPeriod {
		t.Fatalf("pending ack delay = %v, want %v", got, pendingAckRetryPeriod)
	}
	if got := nextPollDelay(5*time.Minute, 15*time.Second, false); got != maxPollPeriod {
		t.Fatalf("normal delay = %v, want %v", got, maxPollPeriod)
	}
	if got := nextPollDelay(0, 15*time.Second, true); got != pendingAckRetryPeriod {
		t.Fatalf("configured pending delay = %v, want %v", got, pendingAckRetryPeriod)
	}
	if got := nextPollDelay(0, time.Second, true); got != time.Second {
		t.Fatalf("short configured delay = %v, want 1s", got)
	}
}

func TestPollDeduplicates(t *testing.T) {
	src := &fakeSource{lists: [][]protocol.Notification{
		{notif("n1", "normal")},
		{notif("n1", "normal")}, // server 又返回一次
	}}
	ack := &fakeAcker{}
	notifier := &fakeNotifier{}
	w, _, _, _ := newTestWorker(t, Options{Source: src, Acker: ack, Notifier: notifier})

	if _, _, err := w.Poll(context.Background()); err != nil {
		t.Fatalf("Poll 1: %v", err)
	}
	if _, _, err := w.Poll(context.Background()); err != nil {
		t.Fatalf("Poll 2: %v", err)
	}
	if len(notifier.shown) != 1 {
		t.Errorf("notification shown %d times, want 1", len(notifier.shown))
	}
	if len(ack.acks) != 2 {
		t.Errorf("acked %d times, want original ack plus duplicate confirmation", len(ack.acks))
	}
}

type permanentTestError struct{}

func (permanentTestError) Error() string   { return "permanent rejection" }
func (permanentTestError) Permanent() bool { return true }

func TestPermanentAckRejectionIsNotRetried(t *testing.T) {
	store, _ := openDeliveryStore(t, 10)
	src := &fakeSource{lists: [][]protocol.Notification{{notif("n1", "normal")}}}
	ack := &fakeAcker{failAll: permanentTestError{}}
	w, _, _, _ := newTestWorker(t, Options{
		Source: src, Acker: ack, Notifier: &fakeNotifier{}, DeliveryStore: store,
	})
	if _, _, err := w.Poll(context.Background()); err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if w.hasAnyUnacked() {
		t.Fatal("permanent ack rejection must not enter retry loop")
	}
	if len(store.PendingAcks()) != 0 {
		t.Fatalf("permanent ack rejection left persisted retry: %#v", store.PendingAcks())
	}
}

func TestPollSkipsExpired(t *testing.T) {
	past := time.Date(2026, 12, 6, 11, 0, 0, 0, time.UTC)
	n := notif("n-old", "low")
	n.ExpiresAt = &past
	src := &fakeSource{lists: [][]protocol.Notification{{n}}}
	ack := &fakeAcker{}
	notifier := &fakeNotifier{}
	w, _, _, _ := newTestWorker(t, Options{Source: src, Acker: ack, Notifier: notifier})

	shown, _, err := w.Poll(context.Background())
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if shown != 0 || len(notifier.shown) != 0 {
		t.Errorf("expired notification should not be shown: %d %v", shown, notifier.shown)
	}
	rec, ok := ack.last()
	if !ok || rec.ID != "n-old" {
		t.Fatalf("expired notification should still be acked: %v %v", rec, ok)
	}
	if rec.Req.State != protocol.AckStateFailed {
		t.Errorf("state = %q, want failed", rec.Req.State)
	}
	if rec.Req.Error == "" {
		t.Error("ack should carry the reason")
	}
}

func TestPollAcksFailedWhenShowFails(t *testing.T) {
	src := &fakeSource{lists: [][]protocol.Notification{
		{notif("n1", "urgent")},
		{notif("n1", "urgent")}, // server 收到 failed 后重投
	}}
	ack := &fakeAcker{}
	notifier := &fakeNotifier{failID: "n1"}
	w, _, _, _ := newTestWorker(t, Options{Source: src, Acker: ack, Notifier: notifier})

	shown, _, err := w.Poll(context.Background())
	if err == nil {
		t.Fatal("expected show error")
	}
	if shown != 0 {
		t.Errorf("shown = %d", shown)
	}
	rec, ok := ack.last()
	if !ok || rec.ID != "n1" {
		t.Fatalf("failed show must be acked: %v %v", rec, ok)
	}
	if rec.Req.State != protocol.AckStateFailed {
		t.Errorf("state = %q, want failed so server retries", rec.Req.State)
	}
	if rec.Req.Error == "" {
		t.Error("ack should carry the display error")
	}

	// 弹窗失败不标记去重：server 重投时应该再试一次。
	notifier.failID = ""
	shown, _, err = w.Poll(context.Background())
	if err != nil {
		t.Fatalf("Poll 2: %v", err)
	}
	if shown != 1 || len(notifier.shown) != 1 {
		t.Fatalf("retried notification should be shown once, got shown=%d notifier=%v", shown, notifier.shown)
	}
}

func TestDuplicateDeliveryConfirmedWithoutReshow(t *testing.T) {
	src := &fakeSource{lists: [][]protocol.Notification{
		{notif("n1", "normal")},
		{notif("n1", "normal")},
	}}
	ack := &fakeAcker{}
	notifier := &fakeNotifier{}
	w, _, _, _ := newTestWorker(t, Options{Source: src, Acker: ack, Notifier: notifier})

	if _, _, err := w.Poll(context.Background()); err != nil {
		t.Fatalf("Poll 1: %v", err)
	}
	if _, _, err := w.Poll(context.Background()); err != nil {
		t.Fatalf("Poll 2: %v", err)
	}
	if len(notifier.shown) != 1 {
		t.Fatalf("notification should not be re-shown, shown = %v", notifier.shown)
	}
	if len(ack.acks) != 2 {
		t.Fatalf("duplicate delivery should be confirmed exactly once after the original ack, got %+v", ack.acks)
	}
	for i, rec := range ack.acks {
		if rec.ID != "n1" || rec.Req.State != protocol.AckStateDelivered {
			t.Errorf("ack %d = %s %+v, want delivered", i, rec.ID, rec.Req)
		}
	}
}

func TestAckFailureRetriedWithoutReshow(t *testing.T) {
	src := &fakeSource{lists: [][]protocol.Notification{
		{notif("n1", "normal")},
		{notif("n1", "normal")},
	}}
	ack := &fakeAcker{failIDs: map[string]int{"n1": 1}}
	notifier := &fakeNotifier{}
	w, _, _, _ := newTestWorker(t, Options{Source: src, Acker: ack, Notifier: notifier})

	if _, _, err := w.Poll(context.Background()); err != nil {
		t.Fatalf("Poll 1: %v", err)
	}
	if len(ack.acks) != 0 {
		t.Fatalf("ack should have failed on first poll: %+v", ack.acks)
	}
	if _, _, err := w.Poll(context.Background()); err != nil {
		t.Fatalf("Poll 2: %v", err)
	}
	if len(ack.acks) != 1 {
		// 补发上一轮失败的 delivered ACK 本身就是 lease 确认；不需要为重复下发再发一次。
		t.Fatalf("ack should be retried on second poll, got %+v", ack.acks)
	}
	if len(notifier.shown) != 1 {
		t.Errorf("notification should not be re-shown, shown = %v", notifier.shown)
	}
}

func TestHandleActivationAcksRead(t *testing.T) {
	ack := &fakeAcker{}
	w, _, _, _ := newTestWorker(t, Options{
		Source:   &fakeSource{},
		Acker:    ack,
		Notifier: &fakeNotifier{},
	})

	w.HandleActivation("n1")
	rec, ok := ack.last()
	if !ok || rec.ID != "n1" || rec.Req.State != protocol.AckStateRead {
		t.Fatalf("activation ack = %v %+v %v", rec.ID, rec.Req, ok)
	}

	// 空 ID 不应该发请求。
	before := len(ack.acks)
	w.HandleActivation("")
	if len(ack.acks) != before {
		t.Error("empty activation id should be ignored")
	}
}

func TestHandleActivationRetries(t *testing.T) {
	ack := &fakeAcker{failIDs: map[string]int{"n1": 1}}
	w, _, _, _ := newTestWorker(t, Options{Source: &fakeSource{}, Acker: ack, Notifier: &fakeNotifier{}})

	w.HandleActivation("n1")
	if len(ack.acks) != 0 {
		t.Fatalf("ack should have failed: %+v", ack.acks)
	}
	if _, _, err := w.Poll(context.Background()); err != nil {
		t.Fatalf("Poll: %v", err)
	}
	rec, ok := ack.last()
	if !ok || rec.ID != "n1" || rec.Req.State != protocol.AckStateRead {
		t.Fatalf("activation ack not retried: %v %+v %v", rec.ID, rec.Req, ok)
	}
}

func TestPollSourceError(t *testing.T) {
	w, _, _, _ := newTestWorker(t, Options{
		Source:   &fakeSource{err: errors.New("network down")},
		Acker:    &fakeAcker{},
		Notifier: &fakeNotifier{},
	})
	if _, _, err := w.Poll(context.Background()); err == nil {
		t.Fatal("expected error")
	}
}

func TestRunStopsOnCancel(t *testing.T) {
	w, _, _, _ := newTestWorker(t, Options{
		Source:     &fakeSource{},
		Acker:      &fakeAcker{},
		Notifier:   &fakeNotifier{},
		PollPeriod: 10 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	time.Sleep(40 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop")
	}
}

func TestWorkerClose(t *testing.T) {
	notifier := &fakeNotifier{}
	w, _, _, _ := newTestWorker(t, Options{
		Source:   &fakeSource{},
		Acker:    &fakeAcker{},
		Notifier: notifier,
	})
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !notifier.closed {
		t.Error("notifier should be closed")
	}
}

func TestNewWorkerValidation(t *testing.T) {
	src := &fakeSource{}
	ack := &fakeAcker{}
	notifier := &fakeNotifier{}
	cases := []Options{
		{Source: src, Acker: ack, Notifier: notifier},    // no device
		{Acker: ack, Notifier: notifier, DeviceID: "d"},  // no source
		{Source: src, Notifier: notifier, DeviceID: "d"}, // no acker
		{Source: src, Acker: ack, DeviceID: "d"},         // no notifier
	}
	for i, opts := range cases {
		if _, err := NewWorker(opts); err == nil {
			t.Errorf("case %d: expected error", i)
		}
	}
}

func TestPriorityLevel(t *testing.T) {
	cases := map[string]int{
		protocol.PriorityUrgent: 3,
		protocol.PriorityHigh:   2,
		protocol.PriorityNormal: 1,
		protocol.PriorityLow:    1,
		"unknown":               1,
	}
	for p, want := range cases {
		if got := priorityLevel(p); got != want {
			t.Errorf("priorityLevel(%q) = %d, want %d", p, got, want)
		}
	}
}

func TestDynamicPollPeriodAndDevice(t *testing.T) {
	src := &fakeSource{}
	w, _, _, _ := newTestWorker(t, Options{
		Source:       src,
		Acker:        &fakeAcker{},
		Notifier:     &fakeNotifier{},
		PollPeriod:   time.Minute,
		PollPeriodFn: func() time.Duration { return 7 * time.Second },
		DeviceIDFn:   func() string { return "win-hot" },
	})
	if got := w.currentPollPeriod(); got != 7*time.Second {
		t.Errorf("currentPollPeriod = %v, want 7s", got)
	}
	if _, _, err := w.Poll(context.Background()); err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if src.lastDevice != "win-hot" {
		t.Errorf("device id = %q, want hot value", src.lastDevice)
	}

	// 动态值非法（0）时退回构造值。
	w.pollPeriodFn = func() time.Duration { return 0 }
	if got := w.currentPollPeriod(); got != time.Minute {
		t.Errorf("invalid dynamic period = %v, want fallback", got)
	}
}

func TestPollNowAndBacklog(t *testing.T) {
	src := &fakeSource{lists: [][]protocol.Notification{{notif("n1", "high")}}}
	w, _, _, notifier := newTestWorker(t, Options{Source: src, Acker: &fakeAcker{}, Notifier: &fakeNotifier{}})

	shown, err := w.PollNow(context.Background())
	if err != nil || shown != 1 {
		t.Fatalf("PollNow = %d, %v", shown, err)
	}
	if len(notifier.shown) != 1 || notifier.shown[0] != "n1" {
		t.Errorf("shown = %v", notifier.shown)
	}

	w.PendingHint(true)
	if w.Backlog() != 1 {
		t.Errorf("Backlog = %d, want 1", w.Backlog())
	}
	w.PendingHint(false)
	if w.Backlog() != 0 {
		t.Errorf("Backlog = %d, want 0", w.Backlog())
	}
}

// spacingNotifier 记录每次 Show 的真实时间，用于断言连续弹窗之间的间隔。
type spacingNotifier struct {
	times []time.Time
	ids   []string
}

func (n *spacingNotifier) Show(ctx context.Context, notif protocol.Notification) error {
	n.times = append(n.times, time.Now())
	n.ids = append(n.ids, notif.ID)
	return nil
}

func (n *spacingNotifier) Close() error { return nil }

// 一轮拉回多条时必须逐条间隔弹窗：托盘气泡后一条立即替换前一条（真机实测），
// 毫秒级连发会让前 N-1 条在用户没看到的情况下被替换掉——但它们已 ack delivered，
// server 永不重投，静默丢失。这个测试钉住修复后的形态：
// 每条独占至少 displayDwell 的可见时间后才弹下一条。
func TestPollSequencesBatchNotificationsWithDwell(t *testing.T) {
	src := &fakeSource{lists: [][]protocol.Notification{{
		notif("n1", "high"), notif("n2", "normal"), notif("n3", "urgent"),
	}}}
	ack := &fakeAcker{}
	notifier := &spacingNotifier{}
	const dwell = 60 * time.Millisecond
	w, _, _, _ := newTestWorker(t, Options{
		Source: src, Acker: ack, Notifier: notifier, DisplayDwell: dwell,
	})

	shown, _, err := w.Poll(context.Background())
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if shown != 3 {
		t.Fatalf("shown = %d, want 3", shown)
	}
	if len(notifier.ids) != 3 || notifier.ids[0] != "n1" || notifier.ids[1] != "n2" || notifier.ids[2] != "n3" {
		t.Fatalf("shown order = %v", notifier.ids)
	}
	// 核心断言：连续两次弹窗的间隔必须 >= dwell（留 15ms 计时误差余量）。
	// 间隔被变异回 0（或间隔逻辑被删掉）时这里必须变红。
	for i := 1; i < len(notifier.times); i++ {
		gap := notifier.times[i].Sub(notifier.times[i-1])
		if gap < dwell-15*time.Millisecond {
			t.Errorf("gap between show %d and %d = %v, want >= %v: rapid-fire would replace the previous balloon before the user could see it", i, i+1, gap, dwell)
		}
	}
	// 三条都必须 ack delivered——但前提（上面）是每条都真的独占显示了 dwell。
	for _, id := range []string{"n1", "n2", "n3"} {
		found := false
		for _, rec := range ack.acks {
			if rec.ID == id && rec.Req.State == protocol.AckStateDelivered {
				found = true
			}
		}
		if !found {
			t.Errorf("no delivered ack for %s", id)
		}
	}
}

// 生产默认间隔必须覆盖气球自然寿命（真机实测默认配置约 6.5s），
// 否则默认值被调小/归零时多通知场景回到静默丢失。这个测试钉住常量本身，
// 间隔机制的间隔形态由 TestPollSequencesBatchNotificationsWithDwell 钉住。
func TestDefaultDisplayDwellCoversBalloonLifetime(t *testing.T) {
	if defaultDisplayDwell < 6*time.Second {
		t.Errorf("defaultDisplayDwell = %v, below the measured ~6.5s natural balloon lifetime: rapid replacement loses notifications silently", defaultDisplayDwell)
	}
	w, _, _, _ := newTestWorker(t, Options{
		Source: &fakeSource{}, Acker: &fakeAcker{}, Notifier: &fakeNotifier{},
	})
	if w.displayDwell != defaultDisplayDwell {
		t.Errorf("worker displayDwell = %v, want default %v (zero-value options must wire the default)", w.displayDwell, defaultDisplayDwell)
	}
}
