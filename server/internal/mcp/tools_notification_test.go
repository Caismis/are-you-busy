package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSendNotificationDefaults(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())

	n := decode[Notification](t, callTool(t, cs, "send_notification", map[string]any{
		"title": "Task finished",
		"body":  "The migration is ready for review.",
	}))
	if n.ID == "" {
		t.Errorf("notification has no id")
	}
	if n.SourceAgent != "tester" {
		t.Errorf("sourceAgent = %q, want tester", n.SourceAgent)
	}
	if n.Priority != PriorityNormal {
		t.Errorf("priority = %q, want normal", n.Priority)
	}
	if n.DeliveryPolicy != DeliveryNextBreakpoint {
		t.Errorf("deliveryPolicy = %q, want next_breakpoint", n.DeliveryPolicy)
	}
	if n.State != NotificationQueued {
		t.Errorf("state = %q, want queued", n.State)
	}
	if !n.CreatedAt.Equal(fixedNow) {
		t.Errorf("createdAt = %s, want %s", n.CreatedAt, fixedNow)
	}
	if n.Body != "The migration is ready for review." {
		t.Errorf("body was not preserved")
	}

	if got, err := backend.GetNotification(context.Background(), n.ID); err != nil || got.ID != n.ID {
		t.Errorf("notification was not persisted: %v", err)
	}
}

func TestSendNotificationFull(t *testing.T) {
	_, _, cs := newTestEnv(t, testConfig())
	deliverAfter := fixedNow.Add(10 * time.Minute)
	expiresAt := fixedNow.Add(2 * time.Hour)

	n := decode[Notification](t, callTool(t, cs, "send_notification", map[string]any{
		"title":          "Approval needed",
		"body":           "Should I deploy to production?",
		"priority":       "urgent",
		"deliveryPolicy": "immediate",
		"category":       "approval",
		"deliverAfter":   deliverAfter.Format(time.RFC3339),
		"expiresAt":      expiresAt.Format(time.RFC3339),
		"targetDevice":   "win-desktop-01",
		"metadata":       map[string]any{"ticket": "OPS-42", "attempt": 1},
	}))
	if n.Priority != PriorityUrgent || n.DeliveryPolicy != DeliveryImmediate {
		t.Errorf("priority/policy = %q/%q", n.Priority, n.DeliveryPolicy)
	}
	if n.Category != "approval" || n.TargetDevice != "win-desktop-01" {
		t.Errorf("category/targetDevice = %q/%q", n.Category, n.TargetDevice)
	}
	if n.DeliverAfter == nil || !n.DeliverAfter.Equal(deliverAfter) {
		t.Errorf("deliverAfter = %v, want %s", n.DeliverAfter, deliverAfter)
	}
	if n.ExpiresAt == nil || !n.ExpiresAt.Equal(expiresAt) {
		t.Errorf("expiresAt = %v, want %s", n.ExpiresAt, expiresAt)
	}
	if n.Metadata["ticket"] != "OPS-42" {
		t.Errorf("metadata = %v", n.Metadata)
	}
}

func TestSendNotificationValidation(t *testing.T) {
	_, _, cs := newTestEnv(t, testConfig())

	cases := []struct {
		name string
		args map[string]any
		want []string
	}{
		{
			name: "missing title",
			args: map[string]any{"body": "no title"},
			want: []string{"title"},
		},
		{
			name: "blank title",
			args: map[string]any{"title": "   "},
			want: []string{"title"},
		},
		{
			name: "title too long",
			args: map[string]any{"title": strings.Repeat("x", 201)},
			want: []string{"title"},
		},
		{
			name: "body too long",
			args: map[string]any{"title": "ok", "body": strings.Repeat("x", 4001)},
			want: []string{"body"},
		},
		{
			name: "invalid priority",
			args: map[string]any{"title": "ok", "priority": "asap"},
			want: []string{"priority", "urgent"},
		},
		{
			name: "invalid delivery policy",
			args: map[string]any{"title": "ok", "deliveryPolicy": "later"},
			want: []string{"deliveryPolicy", "next_breakpoint"},
		},
		{
			name: "expires in the past",
			args: map[string]any{
				"title":     "ok",
				"expiresAt": fixedNow.Add(-time.Minute).Format(time.RFC3339),
			},
			want: []string{"expiresAt", "future"},
		},
		{
			name: "expires before deliverAfter",
			args: map[string]any{
				"title":        "ok",
				"deliverAfter": fixedNow.Add(time.Hour).Format(time.RFC3339),
				"expiresAt":    fixedNow.Add(30 * time.Minute).Format(time.RFC3339),
			},
			want: []string{"expiresAt", "deliverAfter"},
		},
		{
			name: "category too long",
			args: map[string]any{"title": "ok", "category": strings.Repeat("c", 65)},
			want: []string{"category"},
		},
		{
			name: "metadata too large",
			args: map[string]any{"title": "ok", "metadata": map[string]any{"blob": strings.Repeat("x", 9000)}},
			want: []string{"metadata", "too large"},
		},
		{
			name: "invalid agent id",
			args: map[string]any{"title": "ok", "agentId": "bad agent!"},
			want: []string{"agentId"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expectToolError(t, callTool(t, cs, "send_notification", tc.args), tc.want...)
		})
	}
}

func TestSendNotificationBackendError(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())
	backend.fail("CreateNotification", errors.New("queue is full"))

	expectToolError(t, callTool(t, cs, "send_notification", map[string]any{"title": "ok"}),
		"send_notification", "queue is full")
}

func TestGetNotification(t *testing.T) {
	_, _, cs := newTestEnv(t, testConfig())

	sent := decode[Notification](t, callTool(t, cs, "send_notification", map[string]any{"title": "hello"}))
	got := decode[Notification](t, callTool(t, cs, "get_notification", map[string]any{"id": sent.ID}))
	if got.ID != sent.ID || got.Title != "hello" {
		t.Errorf("get_notification returned %+v, want id %s", got, sent.ID)
	}
}

func TestGetNotificationValidation(t *testing.T) {
	_, _, cs := newTestEnv(t, testConfig())

	expectToolError(t, callTool(t, cs, "get_notification", nil), "id")
	expectToolError(t, callTool(t, cs, "get_notification", map[string]any{"id": "nope"}),
		"not found", "list_notifications")
}

func TestListNotifications(t *testing.T) {
	_, _, cs := newTestEnv(t, testConfig())

	first := decode[Notification](t, callTool(t, cs, "send_notification", map[string]any{"title": "first"}))
	second := decode[Notification](t, callTool(t, cs, "send_notification", map[string]any{
		"title": "second", "priority": "urgent",
	}))
	third := decode[Notification](t, callTool(t, cs, "send_notification", map[string]any{
		"title": "third", "priority": "low", "deliveryPolicy": "batch",
	}))

	all := decode[NotificationList](t, callTool(t, cs, "list_notifications", nil))
	if all.Count != 3 || len(all.Notifications) != 3 {
		t.Fatalf("list all = %d/%d, want 3", all.Count, len(all.Notifications))
	}
	if all.Notifications[0].ID != third.ID || all.Notifications[2].ID != first.ID {
		t.Errorf("notifications are not newest-first: %v", []string{
			all.Notifications[0].ID, all.Notifications[1].ID, all.Notifications[2].ID,
		})
	}

	urgent := decode[NotificationList](t, callTool(t, cs, "list_notifications", map[string]any{
		"priority": "urgent",
	}))
	if urgent.Count != 1 || urgent.Notifications[0].ID != second.ID {
		t.Errorf("priority filter returned %+v", urgent)
	}

	limited := decode[NotificationList](t, callTool(t, cs, "list_notifications", map[string]any{"limit": 1}))
	if limited.Count != 1 || limited.Notifications[0].ID != third.ID {
		t.Errorf("limit=1 returned %+v", limited)
	}

	future := fixedNow.Add(time.Minute).Format(time.RFC3339)
	since := decode[NotificationList](t, callTool(t, cs, "list_notifications", map[string]any{"since": future}))
	if since.Count != 0 {
		t.Errorf("since filter returned %d notifications, want 0", since.Count)
	}

	agentFiltered := decode[NotificationList](t, callTool(t, cs, "list_notifications", map[string]any{
		"sourceAgent": "dot",
	}))
	if agentFiltered.Count != 0 {
		t.Errorf("sourceAgent filter returned %d notifications, want 0", agentFiltered.Count)
	}
}

func TestListNotificationsValidation(t *testing.T) {
	_, _, cs := newTestEnv(t, testConfig())

	cases := []struct {
		name string
		args map[string]any
		want []string
	}{
		{"invalid state", map[string]any{"state": "pending"}, []string{"state", "queued"}},
		{"invalid priority", map[string]any{"priority": "asap"}, []string{"priority"}},
		{"limit too large", map[string]any{"limit": 101}, []string{"limit"}},
		{"negative limit", map[string]any{"limit": -1}, []string{"limit"}},
		{"invalid source agent", map[string]any{"sourceAgent": "bad agent!"}, []string{"sourceAgent"}},
		{"bad since", map[string]any{"since": "yesterday"}, []string{"since"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expectToolError(t, callTool(t, cs, "list_notifications", tc.args), tc.want...)
		})
	}
}

func TestUpdateNotification(t *testing.T) {
	_, _, cs := newTestEnv(t, testConfig())
	sent := decode[Notification](t, callTool(t, cs, "send_notification", map[string]any{
		"title": "old title", "body": "old body", "category": "task_done",
	}))

	updated := decode[Notification](t, callTool(t, cs, "update_notification", map[string]any{
		"id":       sent.ID,
		"title":    "new title",
		"body":     "new body",
		"priority": "high",
		"metadata": map[string]any{"revision": 2},
	}))
	if updated.Title != "new title" || updated.Body != "new body" {
		t.Errorf("title/body not updated: %+v", updated)
	}
	if updated.Priority != PriorityHigh {
		t.Errorf("priority = %q, want high", updated.Priority)
	}
	if updated.Category != "task_done" {
		t.Errorf("category changed unexpectedly: %q", updated.Category)
	}
	if updated.Metadata["revision"] != float64(2) && updated.Metadata["revision"] != 2 {
		t.Errorf("metadata = %v", updated.Metadata)
	}
	if updated.DeliveryPolicy != sent.DeliveryPolicy {
		t.Errorf("deliveryPolicy changed unexpectedly")
	}
}

func TestUpdateNotificationCanMoveScheduleAndExpiryTogether(t *testing.T) {
	_, _, cs := newTestEnv(t, testConfig())
	sent := decode[Notification](t, callTool(t, cs, "send_notification", map[string]any{
		"title":        "reschedule me",
		"deliverAfter": fixedNow.Add(time.Hour).Format(time.RFC3339),
		"expiresAt":    fixedNow.Add(2 * time.Hour).Format(time.RFC3339),
	}))

	updated := decode[Notification](t, callTool(t, cs, "update_notification", map[string]any{
		"id":           sent.ID,
		"deliverAfter": fixedNow.Add(150 * time.Minute).Format(time.RFC3339),
		"expiresAt":    fixedNow.Add(3 * time.Hour).Format(time.RFC3339),
	}))
	if updated.DeliverAfter == nil || !updated.DeliverAfter.Equal(fixedNow.Add(150*time.Minute)) {
		t.Fatalf("deliverAfter = %v", updated.DeliverAfter)
	}
	if updated.ExpiresAt == nil || !updated.ExpiresAt.Equal(fixedNow.Add(3*time.Hour)) {
		t.Fatalf("expiresAt = %v", updated.ExpiresAt)
	}
}

func TestUpdateNotificationValidation(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())
	sent := decode[Notification](t, callTool(t, cs, "send_notification", map[string]any{
		"title":        "keep",
		"deliverAfter": fixedNow.Add(time.Hour).Format(time.RFC3339),
	}))

	expectToolError(t, callTool(t, cs, "update_notification", map[string]any{"id": sent.ID}),
		"no fields to update")
	expectToolError(t, callTool(t, cs, "update_notification", map[string]any{"id": "missing", "title": "x"}),
		"not found", "list_notifications")
	expectToolError(t, callTool(t, cs, "update_notification", map[string]any{"id": sent.ID, "title": "   "}),
		"title")
	expectToolError(t, callTool(t, cs, "update_notification", map[string]any{"id": sent.ID, "priority": "asap"}),
		"priority")
	expectToolError(t, callTool(t, cs, "update_notification", map[string]any{
		"id": sent.ID, "expiresAt": fixedNow.Add(-time.Minute).Format(time.RFC3339),
	}), "expiresAt", "future")
	expectToolError(t, callTool(t, cs, "update_notification", map[string]any{
		"id": sent.ID, "expiresAt": fixedNow.Add(30 * time.Minute).Format(time.RFC3339),
	}), "expiresAt", "deliverAfter")

	// 已取消的通知不能再更新。
	decode[Notification](t, callTool(t, cs, "cancel_notification", map[string]any{"id": sent.ID}))
	expectToolError(t, callTool(t, cs, "update_notification", map[string]any{"id": sent.ID, "title": "x"}),
		"only queued or scheduled")

	// 后端错误原样透出。
	backend.fail("UpdateNotification", errors.New("disk full"))
	other := decode[Notification](t, callTool(t, cs, "send_notification", map[string]any{"title": "other"}))
	expectToolError(t, callTool(t, cs, "update_notification", map[string]any{"id": other.ID, "title": "x"}),
		"update_notification", "disk full")
}

func TestCancelNotification(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())
	sent := decode[Notification](t, callTool(t, cs, "send_notification", map[string]any{"title": "cancel me"}))

	cancelled := decode[Notification](t, callTool(t, cs, "cancel_notification", map[string]any{
		"id": sent.ID, "reason": "superseded",
	}))
	if cancelled.State != NotificationCancelled {
		t.Errorf("state = %q, want cancelled", cancelled.State)
	}

	// 幂等。
	again := decode[Notification](t, callTool(t, cs, "cancel_notification", map[string]any{"id": sent.ID}))
	if again.State != NotificationCancelled {
		t.Errorf("second cancel state = %q, want cancelled", again.State)
	}

	// 已投递的通知不能取消。
	delivered := decode[Notification](t, callTool(t, cs, "send_notification", map[string]any{"title": "delivered"}))
	forceNotificationState(backend, delivered.ID, NotificationDelivered)
	expectToolError(t, callTool(t, cs, "cancel_notification", map[string]any{"id": delivered.ID}),
		"delivered", "only queued or scheduled")

	expectToolError(t, callTool(t, cs, "cancel_notification", map[string]any{"id": "missing"}),
		"not found", "list_notifications")
	expectToolError(t, callTool(t, cs, "cancel_notification", map[string]any{
		"id": delivered.ID, "reason": strings.Repeat("x", 501),
	}), "reason")
}

func TestCancelNotificationBackendError(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())
	sent := decode[Notification](t, callTool(t, cs, "send_notification", map[string]any{"title": "x"}))
	backend.fail("CancelNotification", errors.New("cannot write"))

	expectToolError(t, callTool(t, cs, "cancel_notification", map[string]any{"id": sent.ID}),
		"cancel_notification", "cannot write")
}

func forceNotificationState(b *mockBackend, id string, state NotificationState) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.notifications {
		if b.notifications[i].ID == id {
			b.notifications[i].State = state
			return
		}
	}
}
