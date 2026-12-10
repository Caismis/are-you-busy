package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"
)

func (h *apiHarness) currentTime() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

func (h *apiHarness) tick(t *testing.T) {
	t.Helper()
	if _, err := h.srv.deps.Scheduler.Tick(context.Background(), h.currentTime()); err != nil {
		t.Fatalf("scheduler tick: %v", err)
	}
}

func (h *apiHarness) seedIdleDevice() {
	h.recordSignals(map[string]any{
		"deviceId":   "win-1",
		"platform":   "windows",
		"observedAt": baseTime.Add(-5 * time.Second),
		"signals":    json.RawMessage(idleSignalJSON),
	})
}

func (h *apiHarness) createUrgentNotification(t *testing.T, title string) string {
	t.Helper()
	code, body := h.call(http.MethodPost, "/api/v1/notifications", map[string]any{
		"sourceAgent":    "state-machine-e2e",
		"title":          title,
		"priority":       "urgent",
		"deliveryPolicy": "immediate",
		"targetDevice":   "win-1",
	})
	if code != http.StatusCreated {
		t.Fatalf("create %q = %d %v", title, code, body)
	}
	n := obj(body, "notification")
	if got := str(n, "state"); got != "queued" {
		t.Fatalf("created state = %q, want queued", got)
	}
	id := str(n, "id")
	if id == "" {
		t.Fatalf("create %q missing id: %v", title, body)
	}
	return id
}

func (h *apiHarness) getNotification(t *testing.T, id string) map[string]any {
	t.Helper()
	code, body := h.call(http.MethodGet, "/api/v1/notifications/"+id, nil)
	if code != http.StatusOK {
		t.Fatalf("get %s = %d %v", id, code, body)
	}
	return obj(body, "notification")
}

func (h *apiHarness) pullPending(t *testing.T, limit int) []map[string]any {
	t.Helper()
	code, body := h.call(http.MethodGet, fmt.Sprintf("/api/v1/notifications/pending?deviceId=win-1&limit=%d", limit), nil)
	if code != http.StatusOK {
		t.Fatalf("pending = %d %v", code, body)
	}
	items := list(t, body, "notifications")
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		n, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("notification item is not an object: %T %v", item, item)
		}
		out = append(out, n)
	}
	return out
}

func (h *apiHarness) ack(t *testing.T, id, state string) map[string]any {
	t.Helper()
	code, body := h.call(http.MethodPost, "/api/v1/notifications/"+id+"/ack", map[string]any{"state": state})
	if code != http.StatusOK {
		t.Fatalf("ack %s %s = %d %v", id, state, code, body)
	}
	return obj(body, "notification")
}

func requireNotificationState(t *testing.T, n map[string]any, state string) {
	t.Helper()
	if got := str(n, "state"); got != state {
		t.Fatalf("state = %q, want %q; notification=%v", got, state, n)
	}
}

func requireTimestamp(t *testing.T, n map[string]any, key string) {
	t.Helper()
	if str(n, key) == "" {
		t.Fatalf("%s missing in notification=%v", key, n)
	}
}

func TestNotificationLifecycleNormalPathsE2E(t *testing.T) {
	h := newAPIHarness(t)
	h.seedIdleDevice()

	readID := h.createUrgentNotification(t, "normal-read")
	dismissedID := h.createUrgentNotification(t, "normal-dismissed")

	// 后台调度先把queued提升为scheduled；这一步不代表用户设备已领取。
	h.tick(t)
	for _, id := range []string{readID, dismissedID} {
		n := h.getNotification(t, id)
		requireNotificationState(t, n, "scheduled")
		requireTimestamp(t, n, "scheduledFor")
		if got := num(n, "attempts"); got != 0 {
			t.Fatalf("scheduled attempts = %v, want 0", got)
		}
	}

	// 真实设备拉取时才 delivered；此时还没有 deliveryConfirmedAt。
	pulled := h.pullPending(t, 10)
	if len(pulled) != 2 {
		t.Fatalf("pulled %d notifications, want 2: %v", len(pulled), pulled)
	}
	for _, n := range pulled {
		requireNotificationState(t, n, "delivered")
		requireTimestamp(t, n, "deliveredAt")
		if str(n, "deliveryConfirmedAt") != "" {
			t.Fatalf("delivery confirmed before ACK: %v", n)
		}
		if got := num(n, "attempts"); got != 1 {
			t.Fatalf("attempts = %v, want 1", got)
		}
	}

	// confirmed 不是独立状态：delivered ACK 只写正交的 deliveryConfirmedAt。
	confirmed := h.ack(t, readID, "delivered")
	requireNotificationState(t, confirmed, "delivered")
	requireTimestamp(t, confirmed, "deliveryConfirmedAt")

	read := h.ack(t, readID, "read")
	requireNotificationState(t, read, "read")
	requireTimestamp(t, read, "readAt")
	requireTimestamp(t, read, "deliveryConfirmedAt")

	confirmed = h.ack(t, dismissedID, "delivered")
	requireNotificationState(t, confirmed, "delivered")
	requireTimestamp(t, confirmed, "deliveryConfirmedAt")
	dismissed := h.ack(t, dismissedID, "dismissed")
	requireNotificationState(t, dismissed, "dismissed")
	requireTimestamp(t, dismissed, "dismissedAt")
	requireTimestamp(t, dismissed, "deliveryConfirmedAt")
}

func TestNotificationLeaseRecoveryAndRedeliveryE2E(t *testing.T) {
	h := newAPIHarness(t)
	h.seedIdleDevice()
	id := h.createUrgentNotification(t, "lease-recovery")

	pulled := h.pullPending(t, 1)
	if len(pulled) != 1 {
		t.Fatalf("initial pull = %v, want one notification", pulled)
	}
	requireNotificationState(t, pulled[0], "delivered")

	// 模拟客户端领取后崩溃：不发送任何ACK，后台租约恢复把它重新入队。
	h.advance(2*time.Minute + time.Second)
	h.tick(t)
	recovered := h.getNotification(t, id)
	// Recover 先把它重新入队；同一次后台 Tick 看到窗口打开，又会立刻promote成scheduled。
	// 外部可观察到的稳定状态因此是scheduled，但lastError/attempts证明了中间的租约恢复。
	requireNotificationState(t, recovered, "scheduled")
	requireTimestamp(t, recovered, "deliveredAt")
	if str(recovered, "deliveryConfirmedAt") != "" {
		t.Fatalf("unconfirmed claim unexpectedly confirmed: %v", recovered)
	}
	if str(recovered, "lastError") == "" {
		t.Fatalf("lease recovery should explain the requeue: %v", recovered)
	}

	repulled := h.pullPending(t, 1)
	if len(repulled) != 1 || str(repulled[0], "id") != id {
		t.Fatalf("redelivery pull = %v, want original notification", repulled)
	}
	requireNotificationState(t, repulled[0], "delivered")
	if got := num(repulled[0], "attempts"); got != 2 {
		t.Fatalf("redelivery attempts = %v, want 2", got)
	}
	confirmed := h.ack(t, id, "delivered")
	requireNotificationState(t, confirmed, "delivered")
	requireTimestamp(t, confirmed, "deliveryConfirmedAt")
}

func expireNotificationByFailedAcksE2E(t *testing.T, h *apiHarness, title string) string {
	t.Helper()
	id := h.createUrgentNotification(t, title)
	for attempt := 1; attempt <= 5; attempt++ {
		pulled := h.pullPending(t, 1)
		if len(pulled) != 1 || str(pulled[0], "id") != id {
			t.Fatalf("attempt %d pull = %v, want %s", attempt, pulled, id)
		}
		acked := h.ack(t, id, "failed")
		if attempt < 5 {
			requireNotificationState(t, acked, "queued")
		} else {
			requireNotificationState(t, acked, "expired")
		}
	}
	stored := h.getNotification(t, id)
	requireNotificationState(t, stored, "expired")
	if got := num(stored, "attempts"); got != 5 {
		t.Fatalf("expired attempts = %v, want 5", got)
	}
	return id
}

func TestNotificationLeaseRecoveryAttemptsExhaustionExpiresE2E(t *testing.T) {
	h := newAPIHarness(t)
	h.seedIdleDevice()
	id := h.createUrgentNotification(t, "lease-attempts-exhausted")

	for attempt := 1; attempt <= 5; attempt++ {
		pulled := h.pullPending(t, 1)
		if len(pulled) != 1 || str(pulled[0], "id") != id {
			t.Fatalf("lease attempt %d pull = %v, want %s", attempt, pulled, id)
		}
		if got := num(pulled[0], "attempts"); got != float64(attempt) {
			t.Fatalf("lease attempt %d attempts = %v", attempt, got)
		}

		// 每次都是「领取后客户端死亡」：不发任何 ACK，等确认租约到期后让真实调度器恢复。
		h.advance(2*time.Minute + time.Second)
		h.tick(t)
	}

	stored := h.getNotification(t, id)
	requireNotificationState(t, stored, "expired")
	if got := num(stored, "attempts"); got != 5 {
		t.Fatalf("lease-expired attempts = %v, want 5", got)
	}
	if str(stored, "lastError") == "" {
		t.Fatalf("lease exhaustion should explain expiry: %v", stored)
	}
	if pulled := h.pullPending(t, 10); len(pulled) != 0 {
		t.Fatalf("lease-expired notification was pulled again: %v", pulled)
	}
}

func TestNotificationAttemptsExhaustionExpiresE2E(t *testing.T) {
	h := newAPIHarness(t)
	h.seedIdleDevice()
	id := expireNotificationByFailedAcksE2E(t, h, "attempts-exhausted")

	if pulled := h.pullPending(t, 10); len(pulled) != 0 {
		t.Fatalf("expired notification was pulled again: %v", pulled)
	}
	stored := h.getNotification(t, id)
	requireNotificationState(t, stored, "expired")
	requireTimestamp(t, stored, "deliveredAt")
}

func TestNotificationLateTrueAckOverridesAdministrativeExpiryE2E(t *testing.T) {
	h := newAPIHarness(t)
	h.seedIdleDevice()
	deliveredID := expireNotificationByFailedAcksE2E(t, h, "late-delivered")
	readID := expireNotificationByFailedAcksE2E(t, h, "late-read")

	// attempts 用尽形成的 expired 是管理性结论；迟到的真实投递/用户交互证据可以覆盖它。
	delivered := h.ack(t, deliveredID, "delivered")
	requireNotificationState(t, delivered, "delivered")
	requireTimestamp(t, delivered, "deliveryConfirmedAt")

	read := h.ack(t, readID, "read")
	requireNotificationState(t, read, "read")
	requireTimestamp(t, read, "readAt")
	requireTimestamp(t, read, "deliveryConfirmedAt")
}

func TestNotificationLateAckOverridesPostRequeueExpiryE2E(t *testing.T) {
	h := newAPIHarness(t)
	h.seedIdleDevice()

	code, body := h.call(http.MethodPost, "/api/v1/notifications", map[string]any{
		"sourceAgent":    "state-machine-e2e",
		"title":          "late-after-requeue-expiry",
		"priority":       "urgent",
		"deliveryPolicy": "immediate",
		"targetDevice":   "win-1",
		"expiresAt":      baseTime.Add(3 * time.Minute).Format(time.RFC3339Nano),
	})
	if code != http.StatusCreated {
		t.Fatalf("create expiring notification = %d %v", code, body)
	}
	id := str(obj(body, "notification"), "id")

	pulled := h.pullPending(t, 1)
	if len(pulled) != 1 || str(pulled[0], "id") != id {
		t.Fatalf("initial pull = %v, want expiring notification", pulled)
	}

	// 先因领取后无 ACK 被恢复重排队，再因 expiresAt 到期形成管理性 expired。
	h.advance(2*time.Minute + time.Second)
	h.tick(t)
	h.advance(time.Minute)
	h.tick(t)
	stored := h.getNotification(t, id)
	requireNotificationState(t, stored, "expired")
	requireTimestamp(t, stored, "deliveredAt")

	// 但客户端确实展示过，只是 ACK 晚到；真实证据必须覆盖这个管理性结论。
	acked := h.ack(t, id, "delivered")
	requireNotificationState(t, acked, "delivered")
	requireTimestamp(t, acked, "deliveryConfirmedAt")
}

func TestNotificationCancelledTerminalE2E(t *testing.T) {
	h := newAPIHarness(t)
	h.seedIdleDevice()
	id := h.createUrgentNotification(t, "cancelled-terminal")

	code, body := h.call(http.MethodPost, "/api/v1/notifications/"+id+"/cancel", nil)
	if code != http.StatusOK {
		t.Fatalf("cancel = %d %v", code, body)
	}
	requireNotificationState(t, obj(body, "notification"), "cancelled")

	// cancel 幂等，但终态不可逆：不能领取，也不能用任何ACK改变。
	code, body = h.call(http.MethodPost, "/api/v1/notifications/"+id+"/cancel", nil)
	if code != http.StatusOK {
		t.Fatalf("idempotent cancel = %d %v", code, body)
	}
	requireNotificationState(t, obj(body, "notification"), "cancelled")
	if pulled := h.pullPending(t, 10); len(pulled) != 0 {
		t.Fatalf("cancelled notification was pulled: %v", pulled)
	}
	for _, state := range []string{"delivered", "read", "dismissed", "failed"} {
		code, body = h.call(http.MethodPost, "/api/v1/notifications/"+id+"/ack", map[string]any{"state": state})
		if code != http.StatusConflict {
			t.Fatalf("ack cancelled as %s = %d %v, want 409", state, code, body)
		}
	}
	requireNotificationState(t, h.getNotification(t, id), "cancelled")
}

func postDeliveredAckConcurrent(client *http.Client, baseURL, token, id string) (int, error) {
	req, err := http.NewRequest(http.MethodPost, baseURL+"/api/v1/notifications/"+id+"/ack", bytes.NewBufferString(`{"state":"delivered"}`))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, nil
}

func TestNotificationAckAndLeaseRecoveryRaceE2E(t *testing.T) {
	h := newAPIHarness(t)
	h.seedIdleDevice()
	const count = 12
	ids := make([]string, 0, count)
	for i := 0; i < count; i++ {
		ids = append(ids, h.createUrgentNotification(t, fmt.Sprintf("race-%02d", i)))
	}
	pulled := h.pullPending(t, count)
	if len(pulled) != count {
		t.Fatalf("initial pull got %d notifications, want %d", len(pulled), count)
	}

	// 到达租约边界的同一时刻，客户端确认和后台恢复并发发生。无论谁先在SQLite中
	// 序列化，最终都必须保留真实确认，不能把通知留在queued/scheduled/expired。
	h.advance(2*time.Minute + time.Second)
	var wg sync.WaitGroup
	results := make(chan error, count+1)
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			code, err := postDeliveredAckConcurrent(h.ts.Client(), h.ts.URL, h.token(), id)
			if err != nil {
				results <- fmt.Errorf("ack %s: %w", id, err)
				return
			}
			if code != http.StatusOK {
				results <- fmt.Errorf("ack %s: HTTP %d", id, code)
			}
		}(id)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := h.srv.deps.Scheduler.Tick(context.Background(), h.currentTime()); err != nil {
			results <- fmt.Errorf("tick: %w", err)
		}
	}()
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Error(err)
		}
	}

	for _, id := range ids {
		n := h.getNotification(t, id)
		requireNotificationState(t, n, "delivered")
		requireTimestamp(t, n, "deliveryConfirmedAt")
	}
}
