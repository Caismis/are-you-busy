package mcp

import (
	"context"
	"testing"
	"time"

	"github.com/attention-gateway/server/internal/notify"
	"github.com/attention-gateway/server/internal/presence"
	"github.com/attention-gateway/server/internal/store"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// newAdapterEnv 用真实 SQLite + presence + notify 打通完整链路。
func newAdapterEnv(t *testing.T) (*ServiceBackend, *store.Store, *sdkmcp.ClientSession) {
	t.Helper()
	st, err := store.OpenMemory()
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	st.SetClock(func() time.Time { return fixedNow })

	clock := func() time.Time { return fixedNow }
	ps := presence.NewService(&presence.StoreSource{St: st}, presence.DefaultConfig()).
		WithSink(presence.StoreSink{St: st}).
		WithClock(clock)
	ns := notify.New(st).WithClock(clock)
	backend, err := NewServiceBackend(st, ps, ns)
	if err != nil {
		t.Fatalf("NewServiceBackend: %v", err)
	}

	_, cs := connectServer(t, backend, testConfig())
	return backend, st, cs
}

func TestServiceBackendStatus(t *testing.T) {
	_, st, cs := newAdapterEnv(t)
	countSnapshots := func() int {
		t.Helper()
		var n int
		if err := st.DB().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM status_snapshots`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	initial := decode[UserStatus](t, callTool(t, cs, "get_user_status", nil))
	if initial.Source != SourceInferred {
		t.Errorf("initial source = %q, want inferred", initial.Source)
	}
	if initial.Reasons == nil {
		t.Errorf("reasons must not be null")
	}
	if got := countSnapshots(); got != 0 {
		t.Fatalf("read-only get_user_status wrote snapshots: %d", got)
	}

	set := decode[UserStatus](t, callTool(t, cs, "set_user_state", map[string]any{
		"state": "meeting",
		"note":  "standup",
	}))
	if set.State != StateMeeting || set.Source != SourceExplicit {
		t.Errorf("explicit status = %+v", set)
	}
	if got := countSnapshots(); got != 1 {
		t.Fatalf("explicit state mutation should save one snapshot, got %d", got)
	}

	cleared := decode[ClearUserStateOutput](t, callTool(t, cs, "clear_user_state", nil))
	if cleared.Status.Source != SourceInferred {
		t.Errorf("source after clear = %q, want inferred", cleared.Status.Source)
	}
}

func TestServiceBackendNotifications(t *testing.T) {
	_, st, cs := newAdapterEnv(t)

	sent := decode[Notification](t, callTool(t, cs, "send_notification", map[string]any{
		"title":          "Review needed",
		"body":           "I need approval before continuing.",
		"priority":       "high",
		"deliveryPolicy": "next_breakpoint",
		"category":       "approval",
		"metadata":       map[string]any{"ticket": "OPS-7"},
	}))
	if sent.ID == "" || sent.State != NotificationQueued {
		t.Fatalf("sent = %+v", sent)
	}
	if sent.SourceAgent != "tester" || sent.Priority != PriorityHigh {
		t.Errorf("sent = %+v", sent)
	}
	if sent.Metadata["ticket"] != "OPS-7" {
		t.Errorf("metadata = %v", sent.Metadata)
	}

	// 直接查库确认适配器真的落库了。
	stored, err := st.GetNotification(context.Background(), sent.ID)
	if err != nil {
		t.Fatalf("stored notification: %v", err)
	}
	if stored.Title != "Review needed" {
		t.Errorf("stored title = %q", stored.Title)
	}

	got := decode[Notification](t, callTool(t, cs, "get_notification", map[string]any{"id": sent.ID}))
	if got.ID != sent.ID {
		t.Errorf("get_notification id = %q", got.ID)
	}

	list := decode[NotificationList](t, callTool(t, cs, "list_notifications", map[string]any{
		"state": "queued", "priority": "high",
	}))
	if list.Count != 1 || list.Notifications[0].ID != sent.ID {
		t.Errorf("list = %+v", list)
	}

	updated := decode[Notification](t, callTool(t, cs, "update_notification", map[string]any{
		"id": sent.ID, "title": "Review needed urgently", "priority": "urgent",
	}))
	if updated.Title != "Review needed urgently" || updated.Priority != PriorityUrgent {
		t.Errorf("updated = %+v", updated)
	}

	cancelled := decode[Notification](t, callTool(t, cs, "cancel_notification", map[string]any{
		"id": sent.ID, "reason": "superseded",
	}))
	if cancelled.State != NotificationCancelled {
		t.Errorf("cancelled state = %q", cancelled.State)
	}

	// 终态不能再更新，错误信息要能指导 Agent。
	expectToolError(t, callTool(t, cs, "update_notification", map[string]any{
		"id": sent.ID, "title": "x",
	}), "only queued or scheduled")

	// 适配器把 store.ErrNotFound 映射成 MCP 层的 not found 语义。
	expectToolError(t, callTool(t, cs, "get_notification", map[string]any{"id": "missing"}),
		"not found", "list_notifications")
}

func TestServiceBackendInboxUnreadCountIsTotalBeyondPageCap(t *testing.T) {
	_, st, cs := newAdapterEnv(t)

	// 超过旧实现的 200 条计数上限：unreadCount 必须是真实总数，而不是当前页或扫描上限。
	for i := 0; i < 205; i++ {
		if _, err := st.CreateMessage(context.Background(), store.Message{
			FromAgent: "dot", ToAgent: "tester", Body: "queued handoff",
		}); err != nil {
			t.Fatalf("CreateMessage %d: %v", i, err)
		}
	}

	inbox := decode[Inbox](t, callTool(t, cs, "get_inbox", map[string]any{"limit": 1}))
	if len(inbox.Messages) != 1 {
		t.Fatalf("page size = %d, want 1", len(inbox.Messages))
	}
	if inbox.UnreadCount != 205 {
		t.Fatalf("unreadCount = %d, want total 205", inbox.UnreadCount)
	}
}

func TestServiceBackendMailbox(t *testing.T) {
	// 身份完全由凭证决定：tester 只能读/ack 自己的 Inbox，dot 的 Inbox 读不到。
	_, st, cs := newAdapterEnv(t)

	msg := decode[Message](t, callTool(t, cs, "send_message", map[string]any{
		"toAgent":  "dot",
		"subject":  "handoff",
		"body":     "Please continue with the client work.",
		"metadata": map[string]any{"issue": 12},
	}))
	if msg.ID == "" || msg.FromAgent != "tester" || msg.ToAgent != "dot" {
		t.Fatalf("message = %+v", msg)
	}
	if msg.State != MessageUnread {
		t.Errorf("state = %q", msg.State)
	}
	if msg.Metadata["issue"] != float64(12) && msg.Metadata["issue"] != 12 {
		t.Errorf("metadata = %v", msg.Metadata)
	}

	// 适配器应自动注册收发双方，list_agents 才能看到他们。
	agents := decode[AgentList](t, callTool(t, cs, "list_agents", nil))
	have := map[string]bool{}
	for _, a := range agents.Agents {
		have[a.AgentID] = true
	}
	if !have["tester"] || !have["dot"] {
		t.Errorf("agents = %+v, want tester and dot", agents.Agents)
	}

	// tester 的 Inbox 是空的：消息发给了 dot。
	inbox := decode[Inbox](t, callTool(t, cs, "get_inbox", nil))
	if inbox.AgentID != "tester" || len(inbox.Messages) != 0 || inbox.UnreadCount != 0 {
		t.Fatalf("tester inbox = %+v, want empty", inbox)
	}

	// tester 不能 ack 发给 dot 的消息。
	expectToolError(t, callTool(t, cs, "ack_message", map[string]any{"id": msg.ID}), "not addressed")
	stored, err := st.GetMessage(context.Background(), msg.ID)
	if err != nil || stored.State != "unread" {
		t.Errorf("stored message = %+v, %v; want untouched", stored, err)
	}
}
