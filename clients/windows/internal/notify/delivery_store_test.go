package notify

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/attention-gateway/client-windows/internal/protocol"
)

func openDeliveryStore(t *testing.T, capacity int) (*DeliveryStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nested", "delivered.json")
	store, err := OpenDeliveryStore(path, capacity)
	if err != nil {
		t.Fatalf("OpenDeliveryStore: %v", err)
	}
	return store, path
}

func TestDeliveryStorePersistsShownAndPendingAck(t *testing.T) {
	store, path := openDeliveryStore(t, 10)
	shownAt := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	if err := store.MarkShown("n1", shownAt); err != nil {
		t.Fatalf("MarkShown: %v", err)
	}
	if err := store.SetPendingAck("n1", protocol.NewAck(protocol.AckStateDelivered, "")); err != nil {
		t.Fatalf("SetPendingAck: %v", err)
	}

	reopened, err := OpenDeliveryStore(path, 10)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if !reopened.Contains("n1") {
		t.Fatal("shown id missing after reopen")
	}
	pending := reopened.PendingAcks()
	if pending["n1"].State != protocol.AckStateDelivered {
		t.Fatalf("pending acks = %+v", pending)
	}
	if err := reopened.ClearPendingAck("n1", protocol.NewAck(protocol.AckStateDelivered, "")); err != nil {
		t.Fatalf("ClearPendingAck: %v", err)
	}

	again, err := OpenDeliveryStore(path, 10)
	if err != nil {
		t.Fatalf("reopen after clear: %v", err)
	}
	if !again.Contains("n1") {
		t.Fatal("shown id should survive clearing only the pending ack")
	}
	if len(again.PendingAcks()) != 0 {
		t.Fatalf("pending acks after clear = %+v", again.PendingAcks())
	}
}

func TestDeliveryStoreEvictsOldest(t *testing.T) {
	store, _ := openDeliveryStore(t, 2)
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	for _, id := range []string{"n1", "n2", "n3"} {
		if err := store.MarkShown(id, at); err != nil {
			t.Fatalf("MarkShown %s: %v", id, err)
		}
	}
	if store.Contains("n1") || !store.Contains("n2") || !store.Contains("n3") {
		t.Fatalf("unexpected eviction state; len=%d", store.Len())
	}
}

func TestDeliveryStoreNeverEvictsPendingAck(t *testing.T) {
	store, path := openDeliveryStore(t, 2)
	if err := store.SetPendingAck("pending", protocol.NewAck(protocol.AckStateDelivered, "")); err != nil {
		t.Fatalf("SetPendingAck: %v", err)
	}
	if err := store.MarkShown("old", time.Now()); err != nil {
		t.Fatalf("MarkShown old: %v", err)
	}
	if err := store.MarkShown("new", time.Now()); err != nil {
		t.Fatalf("MarkShown new: %v", err)
	}

	reopened, err := OpenDeliveryStore(path, 2)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if len(reopened.PendingAcks()) != 1 {
		t.Fatalf("pending ack was evicted: %#v", reopened.PendingAcks())
	}
}

func TestDeliveryStoreOverflowsRatherThanDroppingNewRecord(t *testing.T) {
	store, _ := openDeliveryStore(t, 1)
	if err := store.SetPendingAck("pending", protocol.NewAck(protocol.AckStateDelivered, "")); err != nil {
		t.Fatalf("SetPendingAck: %v", err)
	}
	if err := store.MarkShown("new", time.Now()); err != nil {
		t.Fatalf("MarkShown new: %v", err)
	}
	if !store.Contains("new") {
		t.Fatal("new shown record must not be evicted into the wrong entry")
	}
	if len(store.PendingAcks()) != 1 {
		t.Fatalf("existing pending ack corrupted: %#v", store.PendingAcks())
	}
}

func TestDeliveryStoreCorruptFileStartsEmpty(t *testing.T) {
	_, path := openDeliveryStore(t, 10)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := OpenDeliveryStore(path, 10)
	if err != nil {
		t.Fatalf("OpenDeliveryStore corrupt: %v", err)
	}
	if store.Len() != 0 {
		t.Fatalf("Len = %d, want 0", store.Len())
	}
	if _, err := os.Stat(path + ".corrupt"); err != nil {
		t.Fatalf("corrupt backup missing: %v", err)
	}
}

func TestFailedShowPendingAckDoesNotCountAsShown(t *testing.T) {
	store, _ := openDeliveryStore(t, 10)
	if err := store.SetPendingAck("n1", protocol.NewAck(protocol.AckStateFailed, "balloon failed")); err != nil {
		t.Fatalf("SetPendingAck: %v", err)
	}
	if store.Contains("n1") {
		t.Fatal("failed show must not mark the notification as shown")
	}
}

func TestPersistentDeduplicationAcrossWorkerRestart(t *testing.T) {
	store, path := openDeliveryStore(t, 10)
	src := &fakeSource{lists: [][]protocol.Notification{{notif("n1", "normal")}}}
	firstNotifier := &fakeNotifier{}
	firstWorker, _, firstAck, _ := newTestWorker(t, Options{
		Source: src, Acker: &fakeAcker{}, Notifier: firstNotifier, DeliveryStore: store,
	})
	if _, _, err := firstWorker.Poll(context.Background()); err != nil {
		t.Fatalf("first Poll: %v", err)
	}
	if len(firstNotifier.shown) != 1 || len(firstAck.acks) != 1 {
		t.Fatalf("first run shown=%v acks=%v", firstNotifier.shown, firstAck.acks)
	}

	reopened, err := OpenDeliveryStore(path, 10)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	restartedSource := &fakeSource{lists: [][]protocol.Notification{{notif("n1", "normal")}}}
	secondNotifier := &fakeNotifier{}
	secondAck := &fakeAcker{}
	secondWorker, _, _, _ := newTestWorker(t, Options{
		Source: restartedSource, Acker: secondAck, Notifier: secondNotifier, DeliveryStore: reopened,
	})
	if _, _, err := secondWorker.Poll(context.Background()); err != nil {
		t.Fatalf("second Poll: %v", err)
	}
	if len(secondNotifier.shown) != 0 {
		t.Fatalf("notification repeated after restart: %v", secondNotifier.shown)
	}
	if len(secondAck.acks) != 1 || secondAck.acks[0].Req.State != protocol.AckStateDelivered {
		t.Fatalf("repeated delivery should be confirmed without reshowing: %+v", secondAck.acks)
	}
}

func TestPendingAckSurvivesWorkerRestart(t *testing.T) {
	store, path := openDeliveryStore(t, 10)
	src := &fakeSource{lists: [][]protocol.Notification{{notif("n1", "normal")}}}
	failingAck := &fakeAcker{failAll: errors.New("offline")}
	firstWorker, _, _, _ := newTestWorker(t, Options{
		Source: src, Acker: failingAck, Notifier: &fakeNotifier{}, DeliveryStore: store,
	})
	if _, _, err := firstWorker.Poll(context.Background()); err != nil {
		t.Fatalf("first Poll: %v", err)
	}
	if len(failingAck.acks) != 0 {
		t.Fatalf("injected offline acker should not record success: %+v", failingAck.acks)
	}

	reopened, err := OpenDeliveryStore(path, 10)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	if pending := reopened.PendingAcks(); pending["n1"].State != protocol.AckStateDelivered {
		t.Fatalf("pending ack missing after restart: %+v", pending)
	}

	recoveredAck := &fakeAcker{}
	secondWorker, _, _, _ := newTestWorker(t, Options{
		Source: &fakeSource{}, Acker: recoveredAck, Notifier: &fakeNotifier{}, DeliveryStore: reopened,
	})
	if _, _, err := secondWorker.Poll(context.Background()); err != nil {
		t.Fatalf("second Poll: %v", err)
	}
	if len(recoveredAck.acks) != 1 || recoveredAck.acks[0].Req.State != protocol.AckStateDelivered {
		t.Fatalf("persisted ack was not retried: %+v", recoveredAck.acks)
	}
	if pending := reopened.PendingAcks(); len(pending) != 0 {
		t.Fatalf("pending ack should be cleared after retry: %+v", pending)
	}
}

type crashBeforeNetworkAcker struct{}

func (crashBeforeNetworkAcker) AckNotification(context.Context, string, protocol.AckRequest) error {
	panic("simulated process crash before network write")
}

func TestPendingAckIsPersistedBeforeNetworkCall(t *testing.T) {
	store, path := openDeliveryStore(t, 10)
	firstWorker, _, _, _ := newTestWorker(t, Options{
		Source:        &fakeSource{lists: [][]protocol.Notification{{notif("n1", "normal")}}},
		Acker:         crashBeforeNetworkAcker{},
		Notifier:      &fakeNotifier{},
		DeliveryStore: store,
	})

	panicked := false
	func() {
		defer func() { panicked = recover() != nil }()
		_, _, _ = firstWorker.Poll(context.Background())
	}()
	if !panicked {
		t.Fatal("test setup should crash inside the ACK network call")
	}

	reopened, err := OpenDeliveryStore(path, 10)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	if pending := reopened.PendingAcks(); pending["n1"].State != protocol.AckStateDelivered {
		t.Fatalf("ACK intent was not persisted before the network call: %+v", pending)
	}

	recoveredAck := &fakeAcker{}
	secondWorker, _, _, _ := newTestWorker(t, Options{
		Source: &fakeSource{}, Acker: recoveredAck, Notifier: &fakeNotifier{}, DeliveryStore: reopened,
	})
	if _, _, err := secondWorker.Poll(context.Background()); err != nil {
		t.Fatalf("restart Poll: %v", err)
	}
	if len(recoveredAck.acks) != 1 {
		t.Fatalf("restart should compensate the persisted ACK once, got %+v", recoveredAck.acks)
	}
}

func TestSuccessfulAckCrashBeforeOutboxClearRetriesOnce(t *testing.T) {
	store, path := openDeliveryStore(t, 10)
	// 这是「网络调用已经成功，但进程在清除 outbox 前崩溃」后的磁盘状态。
	// 重启后重试一次是设计内行为；server 端按 notification id + state 幂等确认。
	if err := store.MarkShown("n1", time.Now()); err != nil {
		t.Fatalf("MarkShown: %v", err)
	}
	if err := store.SetPendingAck("n1", protocol.NewAck(protocol.AckStateDelivered, "")); err != nil {
		t.Fatalf("SetPendingAck: %v", err)
	}

	reopened, err := OpenDeliveryStore(path, 10)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	// serverSide 已经收到崩溃前那次 ACK；同一个 fake 穿过「进程重启」，
	// 用来观察重启后的补偿确实会重复调用一次 server。
	serverSide := &fakeAcker{acks: []ackRecord{{ID: "n1", Req: protocol.NewAck(protocol.AckStateDelivered, "")}}}
	worker, _, _, _ := newTestWorker(t, Options{
		Source: &fakeSource{}, Acker: serverSide, Notifier: &fakeNotifier{}, DeliveryStore: reopened,
	})
	if _, _, err := worker.Poll(context.Background()); err != nil {
		t.Fatalf("first restart Poll: %v", err)
	}
	if len(serverSide.acks) != 2 {
		t.Fatalf("stale outbox entry should produce one idempotent duplicate ACK, got %+v", serverSide.acks)
	}
	if _, _, err := worker.Poll(context.Background()); err != nil {
		t.Fatalf("second restart Poll: %v", err)
	}
	if len(serverSide.acks) != 2 {
		t.Fatalf("idempotent retry must not loop, got %+v", serverSide.acks)
	}
	if !reopened.Contains("n1") {
		t.Fatal("clearing only the stale ACK must not erase the shown record")
	}
}

func TestFailedShowCanBeRedeliveredAfterWorkerRestart(t *testing.T) {
	store, path := openDeliveryStore(t, 10)
	failingNotifier := &fakeNotifier{failID: "n1"}
	firstWorker, _, firstAck, _ := newTestWorker(t, Options{
		Source:        &fakeSource{lists: [][]protocol.Notification{{notif("n1", "normal")}}},
		Acker:         &fakeAcker{},
		Notifier:      failingNotifier,
		DeliveryStore: store,
	})
	if _, _, err := firstWorker.Poll(context.Background()); err == nil {
		t.Fatal("first Poll should report the display failure")
	}
	if rec, ok := firstAck.last(); !ok || rec.Req.State != protocol.AckStateFailed {
		t.Fatalf("display failure should be acked failed, got %v %+v", ok, rec)
	}

	reopened, err := OpenDeliveryStore(path, 10)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	if reopened.Contains("n1") {
		t.Fatal("failed display must not persist a shown record")
	}
	secondNotifier := &fakeNotifier{}
	secondWorker, _, _, _ := newTestWorker(t, Options{
		Source:        &fakeSource{lists: [][]protocol.Notification{{notif("n1", "normal")}}},
		Acker:         &fakeAcker{},
		Notifier:      secondNotifier,
		DeliveryStore: reopened,
	})
	if _, _, err := secondWorker.Poll(context.Background()); err != nil {
		t.Fatalf("redelivery Poll: %v", err)
	}
	if len(secondNotifier.shown) != 1 {
		t.Fatalf("server redelivery after restart should be able to show again, got %v", secondNotifier.shown)
	}
}
