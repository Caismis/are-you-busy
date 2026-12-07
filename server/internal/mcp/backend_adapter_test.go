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
	ps := presence.NewService(&presence.StoreSource{St: st}, presence.DefaultConfig()).WithClock(clock)
	ns := notify.New(st).WithClock(clock)
	backend, err := NewServiceBackend(st, ps, ns)
	if err != nil {
		t.Fatalf("NewServiceBackend: %v", err)
	}

	_, cs := connectServer(t, backend, testConfig())
	return backend, st, cs
}

func TestServiceBackendStatus(t *testing.T) {
	_, _, cs := newAdapterEnv(t)

	initial := decode[UserStatus](t, callTool(t, cs, "get_user_status", nil))
	if initial.Source != SourceInferred {
		t.Errorf("initial source = %q, want inferred", initial.Source)
	}
	if initial.Reasons == nil {
		t.Errorf("reasons must not be null")
	}

	set := decode[UserStatus](t, callTool(t, cs, "set_user_state", map[string]any{
		"state": "meeting",
		"note":  "standup",
	}))
	if set.State != StateMeeting || set.Source != SourceExplicit {
		t.Errorf("explicit status = %+v", set)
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

func TestServiceBackendMailbox(t *testing.T) {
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

	inbox := decode[Inbox](t, callTool(t, cs, "get_inbox", map[string]any{"agentId": "dot"}))
	if len(inbox.Messages) != 1 || inbox.UnreadCount != 1 {
		t.Fatalf("dot inbox = %+v", inbox)
	}
	if inbox.Messages[0].ID != msg.ID {
		t.Errorf("inbox message id = %q, want %q", inbox.Messages[0].ID, msg.ID)
	}

	// 收件人 ack 成功。
	acked := decode[Message](t, callTool(t, cs, "ack_message", map[string]any{
		"id": msg.ID, "agentId": "dot",
	}))
	if acked.State != MessageRead || acked.ReadAt == nil {
		t.Errorf("acked = %+v", acked)
	}

	// 非收件人不能 ack。
	expectToolError(t, callTool(t, cs, "ack_message", map[string]any{
		"id": msg.ID, "agentId": "tester",
	}), "not addressed")

	// 读过的消息默认不在未读收件箱里，但 unreadOnly=false 能看到。
	unread := decode[Inbox](t, callTool(t, cs, "get_inbox", map[string]any{"agentId": "dot"}))
	if len(unread.Messages) != 0 || unread.UnreadCount != 0 {
		t.Errorf("unread inbox = %+v", unread)
	}
	all := decode[Inbox](t, callTool(t, cs, "get_inbox", map[string]any{
		"agentId": "dot", "unreadOnly": false,
	}))
	if len(all.Messages) != 1 || all.Messages[0].State != MessageRead {
		t.Errorf("all inbox = %+v", all)
	}

	// 数据库里消息状态也应该是 read。
	stored, err := st.GetMessage(context.Background(), msg.ID)
	if err != nil || stored.State != "read" {
		t.Errorf("stored message = %+v, %v", stored, err)
	}
}
