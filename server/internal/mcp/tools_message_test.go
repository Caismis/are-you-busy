package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestListAgents(t *testing.T) {
	_, _, cs := newTestEnv(t, testConfig())

	list := decode[AgentList](t, callTool(t, cs, "list_agents", nil))
	if list.Count != 2 || len(list.Agents) != 2 {
		t.Fatalf("got %d agents, want 2", list.Count)
	}
	ids := []string{list.Agents[0].AgentID, list.Agents[1].AgentID}
	if ids[0] != "dot" || ids[1] != "tester" {
		t.Errorf("agent ids = %v, want [dot tester]", ids)
	}
	if list.Agents[1].Capabilities[0] != "mcp_events" {
		t.Errorf("capabilities = %v", list.Agents[1].Capabilities)
	}
}

func TestListAgentsEmptyAndError(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())

	backend.mu.Lock()
	backend.agents = map[string]Agent{}
	backend.mu.Unlock()
	empty := decode[AgentList](t, callTool(t, cs, "list_agents", nil))
	if empty.Agents == nil {
		t.Errorf("agents must be [] not null")
	}
	if empty.Count != 0 {
		t.Errorf("count = %d, want 0", empty.Count)
	}

	backend.fail("ListAgents", errors.New("database closed"))
	expectToolError(t, callTool(t, cs, "list_agents", nil), "list_agents", "database closed")
}

func TestSendMessage(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())

	msg := decode[Message](t, callTool(t, cs, "send_message", map[string]any{
		"toAgent":  "dot",
		"subject":  "  build finished  ",
		"body":     "The nightly build passed. You can start the next task.",
		"metadata": map[string]any{"build": 42},
	}))
	if msg.ID == "" {
		t.Errorf("message has no id")
	}
	if msg.FromAgent != "tester" || msg.ToAgent != "dot" {
		t.Errorf("from/to = %q/%q", msg.FromAgent, msg.ToAgent)
	}
	if msg.State != MessageUnread {
		t.Errorf("state = %q, want unread", msg.State)
	}
	if msg.Subject != "build finished" {
		t.Errorf("subject = %q, want trimmed", msg.Subject)
	}
	if msg.CreatedAt.IsZero() {
		t.Errorf("createdAt is zero")
	}

	inbox, err := backend.GetInbox(context.Background(), "dot", true, 10)
	if err != nil || len(inbox.Messages) != 1 || inbox.Messages[0].ID != msg.ID {
		t.Errorf("message not in recipient inbox: %+v, %v", inbox, err)
	}
}

func TestSendMessageNotifier(t *testing.T) {
	notifier := &mockNotifier{}
	cfg := testConfig()
	cfg.Notifier = notifier
	_, _, cs := newTestEnv(t, cfg)

	msg := decode[Message](t, callTool(t, cs, "send_message", map[string]any{
		"toAgent": "dot", "body": "wake up",
	}))
	if notifier.count() != 1 {
		t.Fatalf("notifier called %d times, want 1", notifier.count())
	}
	notifier.mu.Lock()
	notified := notifier.msgs[0]
	notifier.mu.Unlock()
	if notified.ID != msg.ID {
		t.Errorf("notifier got message %q, want %q", notified.ID, msg.ID)
	}
}

func TestSendMessageNotifierFailureIsNonFatal(t *testing.T) {
	notifier := &mockNotifier{err: errors.New("session gone")}
	cfg := testConfig()
	cfg.Notifier = notifier
	_, _, cs := newTestEnv(t, cfg)

	msg := decode[Message](t, callTool(t, cs, "send_message", map[string]any{
		"toAgent": "dot", "body": "still delivered",
	}))
	if msg.ID == "" {
		t.Fatalf("message was not persisted when wake-up failed")
	}
}

func TestSendMessageNotSupportedIsSilent(t *testing.T) {
	notifier := &mockNotifier{err: ErrNotSupported}
	cfg := testConfig()
	cfg.Notifier = notifier
	_, _, cs := newTestEnv(t, cfg)

	decode[Message](t, callTool(t, cs, "send_message", map[string]any{
		"toAgent": "dot", "body": "fallback to inbox",
	}))
}

func TestSendMessageValidation(t *testing.T) {
	_, _, cs := newTestEnv(t, testConfig())

	cases := []struct {
		name string
		args map[string]any
		want []string
	}{
		{"missing toAgent", map[string]any{"body": "x"}, []string{"toAgent"}},
		{"invalid toAgent", map[string]any{"toAgent": "bad agent!", "body": "x"}, []string{"toAgent"}},
		{"missing body", map[string]any{"toAgent": "dot"}, []string{"body"}},
		{"blank body", map[string]any{"toAgent": "dot", "body": "   "}, []string{"body"}},
		{"body too long", map[string]any{"toAgent": "dot", "body": strings.Repeat("x", 10001)}, []string{"body"}},
		{"subject too long", map[string]any{
			"toAgent": "dot", "body": "x", "subject": strings.Repeat("s", 201),
		}, []string{"subject"}},
		{"metadata too large", map[string]any{
			"toAgent": "dot", "body": "x", "metadata": map[string]any{"blob": strings.Repeat("x", 9000)},
		}, []string{"metadata", "too large"}},
		{"send to self", map[string]any{"toAgent": "tester", "body": "x"}, []string{"yourself"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expectToolError(t, callTool(t, cs, "send_message", tc.args), tc.want...)
		})
	}
}

func TestSendMessageBackendError(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())
	backend.fail("SendMessage", errors.New("mailbox unavailable"))

	expectToolError(t, callTool(t, cs, "send_message", map[string]any{"toAgent": "dot", "body": "x"}),
		"send_message", "mailbox unavailable")
}

func TestGetInbox(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())
	seedMessage(t, backend, "dot", "tester", "first")
	second := seedMessage(t, backend, "dot", "tester", "second")

	inbox := decode[Inbox](t, callTool(t, cs, "get_inbox", nil))
	if inbox.AgentID != "tester" {
		t.Errorf("agentId = %q, want tester", inbox.AgentID)
	}
	if len(inbox.Messages) != 2 || inbox.UnreadCount != 2 {
		t.Fatalf("inbox = %d messages / %d unread, want 2/2", len(inbox.Messages), inbox.UnreadCount)
	}
	if inbox.Messages[0].ID != second.ID {
		t.Errorf("messages are not newest-first")
	}

	// 读一条后，默认的 unreadOnly 只返回另一条，但 unreadCount 仍然是 1。
	decode[Message](t, callTool(t, cs, "ack_message", map[string]any{"id": second.ID}))
	inbox = decode[Inbox](t, callTool(t, cs, "get_inbox", nil))
	if len(inbox.Messages) != 1 || inbox.UnreadCount != 1 {
		t.Errorf("after ack: %d messages / %d unread, want 1/1", len(inbox.Messages), inbox.UnreadCount)
	}

	// unreadOnly=false 能读到全部两条。
	full := decode[Inbox](t, callTool(t, cs, "get_inbox", map[string]any{"unreadOnly": false}))
	if len(full.Messages) != 2 {
		t.Errorf("unreadOnly=false returned %d messages, want 2", len(full.Messages))
	}

	// limit 只限制返回条数，不影响 unreadCount。
	limited := decode[Inbox](t, callTool(t, cs, "get_inbox", map[string]any{"limit": 1, "unreadOnly": false}))
	if len(limited.Messages) != 1 {
		t.Errorf("limit=1 returned %d messages", len(limited.Messages))
	}

	// 显式指定别人的收件箱。
	other := decode[Inbox](t, callTool(t, cs, "get_inbox", map[string]any{"agentId": "dot"}))
	if other.AgentID != "dot" || len(other.Messages) != 0 {
		t.Errorf("dot inbox = %+v", other)
	}
}

func TestGetInboxValidation(t *testing.T) {
	_, _, cs := newTestEnv(t, testConfig())

	expectToolError(t, callTool(t, cs, "get_inbox", map[string]any{"agentId": "bad agent!"}), "agentId")
	expectToolError(t, callTool(t, cs, "get_inbox", map[string]any{"limit": 101}), "limit")

	// 没有认证信息、没有默认身份时必须给出可操作的错误。
	_, _, noIdentity := newTestEnv(t, Config{Now: testConfig().Now})
	expectToolError(t, callTool(t, noIdentity, "get_inbox", nil), "agent identity is required")
}

func TestGetInboxBackendError(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())
	backend.fail("GetInbox", errors.New("inbox read failed"))

	expectToolError(t, callTool(t, cs, "get_inbox", nil), "get_inbox", "inbox read failed")
}

func TestAckMessage(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())
	msg := seedMessage(t, backend, "dot", "tester", "please ack")

	acked := decode[Message](t, callTool(t, cs, "ack_message", map[string]any{"id": msg.ID}))
	if acked.State != MessageRead {
		t.Errorf("state = %q, want read", acked.State)
	}
	if acked.ReadAt == nil || acked.ReadAt.IsZero() {
		t.Errorf("readAt is missing")
	}

	// 幂等。
	again := decode[Message](t, callTool(t, cs, "ack_message", map[string]any{"id": msg.ID}))
	if again.State != MessageRead {
		t.Errorf("second ack state = %q, want read", again.State)
	}
}

func TestAckMessageValidation(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())
	msg := seedMessage(t, backend, "dot", "tester", "not yours")

	expectToolError(t, callTool(t, cs, "ack_message", nil), "id")
	expectToolError(t, callTool(t, cs, "ack_message", map[string]any{"id": "missing"}),
		"not found", "get_inbox")
	expectToolError(t, callTool(t, cs, "ack_message", map[string]any{"id": msg.ID, "agentId": "dot"}),
		"not addressed", "dot")
}

func TestAckMessageBackendError(t *testing.T) {
	_, backend, cs := newTestEnv(t, testConfig())
	msg := seedMessage(t, backend, "dot", "tester", "x")
	backend.fail("AckMessage", errors.New("write failed"))

	expectToolError(t, callTool(t, cs, "ack_message", map[string]any{"id": msg.ID}),
		"ack_message", "write failed")
}

func TestSendNotificationRequiresIdentity(t *testing.T) {
	_, _, cs := newTestEnv(t, Config{Now: testConfig().Now})
	expectToolError(t, callTool(t, cs, "send_notification", map[string]any{"title": "x"}),
		"agent identity is required")
}

func seedMessage(t *testing.T, b *mockBackend, from, to, body string) Message {
	t.Helper()
	msg, err := b.SendMessage(context.Background(), Message{
		FromAgent: from,
		ToAgent:   to,
		Body:      body,
	})
	if err != nil {
		t.Fatalf("seed message: %v", err)
	}
	return msg
}
