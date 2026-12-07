package mcp

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

// fixedNow 是测试统一使用的“当前时间”。
var fixedNow = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

// mockBackend 是 Backend 的内存实现，带错误注入，供单元测试使用。
type mockBackend struct {
	mu            sync.Mutex
	clock         time.Time
	status        UserStatus
	explicit      *ExplicitState
	notifications []Notification
	messages      []Message
	agents        map[string]Agent
	nextNotif     int
	nextMessage   int
	failures      map[string]error
}

func newMockBackend() *mockBackend {
	return &mockBackend{
		clock: fixedNow,
		status: UserStatus{
			State:            StateWorking,
			Interruptibility: 0.35,
			Confidence:       0.85,
			ValidUntil:       fixedNow.Add(10 * time.Minute),
			EstimatedFreeAt:  nil,
			Reasons:          nil, // 故意留 nil，验证 handler 会归一化成 []
			Source:           SourceInferred,
			AsOf:             ptrTime(fixedNow),
		},
		agents: map[string]Agent{
			"tester": {
				AgentID:      "tester",
				Name:         "Test Agent",
				Platform:     "test",
				Description:  "The calling agent in tests",
				Capabilities: []string{"mcp_events"},
				CreatedAt:    ptrTime(fixedNow.Add(-time.Hour)),
				LastSeenAt:   ptrTime(fixedNow),
			},
			"dot": {
				AgentID:     "dot",
				Name:        "Dot",
				Platform:    "dot",
				Description: "Another agent",
				CreatedAt:   ptrTime(fixedNow.Add(-2 * time.Hour)),
				LastSeenAt:  ptrTime(fixedNow.Add(-time.Minute)),
			},
		},
		failures: map[string]error{},
	}
}

func (m *mockBackend) fail(method string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failures[method] = err
}

func (m *mockBackend) errFor(method string) error {
	if err, ok := m.failures[method]; ok {
		return err
	}
	return nil
}

func (m *mockBackend) statusLocked() UserStatus {
	st := m.status
	st.Reasons = nonNilReasons(st.Reasons)
	if m.explicit != nil {
		st.State = m.explicit.State
		st.Interruptibility = m.explicit.Interruptibility
		st.Source = SourceExplicit
		st.Reasons = []string{"explicit state set by " + m.explicit.Agent}
		if m.explicit.Note != "" {
			st.Reasons = append(st.Reasons, m.explicit.Note)
		}
		if m.explicit.Until != nil {
			st.ValidUntil = *m.explicit.Until
			st.EstimatedFreeAt = m.explicit.Until
		}
	}
	return st
}

func (m *mockBackend) GetUserStatus(context.Context) (UserStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.errFor("GetUserStatus"); err != nil {
		return UserStatus{}, err
	}
	return m.statusLocked(), nil
}

func (m *mockBackend) SetExplicitState(_ context.Context, in ExplicitState) (UserStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.errFor("SetExplicitState"); err != nil {
		return UserStatus{}, err
	}
	if in.State == "" {
		return UserStatus{}, fmt.Errorf("mock: state required")
	}
	copied := in
	if in.Until != nil {
		u := *in.Until
		copied.Until = &u
	}
	m.explicit = &copied
	return m.statusLocked(), nil
}

func (m *mockBackend) ClearExplicitState(context.Context) (UserStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.errFor("ClearExplicitState"); err != nil {
		return UserStatus{}, err
	}
	m.explicit = nil
	return m.statusLocked(), nil
}

func (m *mockBackend) CreateNotification(_ context.Context, n Notification) (Notification, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.errFor("CreateNotification"); err != nil {
		return Notification{}, err
	}
	m.nextNotif++
	n.ID = fmt.Sprintf("n-%03d", m.nextNotif)
	n.State = NotificationQueued
	n.CreatedAt = m.clock
	n.UpdatedAt = m.clock
	n.Attempts = 0
	m.notifications = append(m.notifications, n)
	return n, nil
}

func (m *mockBackend) GetNotification(_ context.Context, id string) (Notification, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.errFor("GetNotification"); err != nil {
		return Notification{}, err
	}
	for _, n := range m.notifications {
		if n.ID == id {
			return n, nil
		}
	}
	return Notification{}, fmt.Errorf("%w: notification %q", ErrNotFound, id)
}

func (m *mockBackend) ListNotifications(_ context.Context, f NotificationFilter) ([]Notification, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.errFor("ListNotifications"); err != nil {
		return nil, err
	}
	out := make([]Notification, 0, len(m.notifications))
	for i := len(m.notifications) - 1; i >= 0; i-- {
		n := m.notifications[i]
		if f.State != "" && n.State != f.State {
			continue
		}
		if f.SourceAgent != "" && n.SourceAgent != f.SourceAgent {
			continue
		}
		if f.Priority != "" && n.Priority != f.Priority {
			continue
		}
		if f.Since != nil && n.CreatedAt.Before(*f.Since) {
			continue
		}
		out = append(out, n)
		if f.Limit > 0 && len(out) >= f.Limit {
			break
		}
	}
	return out, nil
}

func (m *mockBackend) UpdateNotification(_ context.Context, id string, patch NotificationPatch) (Notification, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.errFor("UpdateNotification"); err != nil {
		return Notification{}, err
	}
	for i := range m.notifications {
		n := &m.notifications[i]
		if n.ID != id {
			continue
		}
		if !n.State.mutable() {
			return Notification{}, fmt.Errorf("%w: state %s is not mutable", ErrConflict, n.State)
		}
		if patch.Title != nil {
			n.Title = *patch.Title
		}
		if patch.Body != nil {
			n.Body = *patch.Body
		}
		if patch.Priority != nil {
			n.Priority = *patch.Priority
		}
		if patch.DeliveryPolicy != nil {
			n.DeliveryPolicy = *patch.DeliveryPolicy
		}
		if patch.DeliverAfter != nil {
			n.DeliverAfter = patch.DeliverAfter
		}
		if patch.ExpiresAt != nil {
			n.ExpiresAt = patch.ExpiresAt
		}
		if patch.Metadata != nil {
			n.Metadata = patch.Metadata
		}
		n.UpdatedAt = m.clock
		return *n, nil
	}
	return Notification{}, fmt.Errorf("%w: notification %q", ErrNotFound, id)
}

func (m *mockBackend) CancelNotification(_ context.Context, id, _ string) (Notification, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.errFor("CancelNotification"); err != nil {
		return Notification{}, err
	}
	for i := range m.notifications {
		n := &m.notifications[i]
		if n.ID != id {
			continue
		}
		if n.State == NotificationCancelled {
			return *n, nil
		}
		if !n.State.cancellable() {
			return Notification{}, fmt.Errorf("%w: state %s cannot be cancelled", ErrConflict, n.State)
		}
		n.State = NotificationCancelled
		n.UpdatedAt = m.clock
		return *n, nil
	}
	return Notification{}, fmt.Errorf("%w: notification %q", ErrNotFound, id)
}

func (m *mockBackend) ListAgents(context.Context) ([]Agent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.errFor("ListAgents"); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(m.agents))
	for id := range m.agents {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]Agent, 0, len(ids))
	for _, id := range ids {
		out = append(out, m.agents[id])
	}
	return out, nil
}

func (m *mockBackend) SendMessage(_ context.Context, msg Message) (Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.errFor("SendMessage"); err != nil {
		return Message{}, err
	}
	m.nextMessage++
	msg.ID = fmt.Sprintf("m-%03d", m.nextMessage)
	msg.State = MessageUnread
	msg.CreatedAt = m.clock
	m.messages = append(m.messages, msg)
	for _, id := range []string{msg.FromAgent, msg.ToAgent} {
		if a, ok := m.agents[id]; ok {
			a.LastSeenAt = ptrTime(m.clock)
			m.agents[id] = a
		}
	}
	return msg, nil
}

func (m *mockBackend) GetInbox(_ context.Context, agentID string, unreadOnly bool, limit int) (Inbox, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.errFor("GetInbox"); err != nil {
		return Inbox{}, err
	}
	out := Inbox{AgentID: agentID, Messages: []Message{}}
	for i := len(m.messages) - 1; i >= 0; i-- {
		msg := m.messages[i]
		if msg.ToAgent != agentID {
			continue
		}
		if msg.State == MessageUnread {
			out.UnreadCount++
		}
		if unreadOnly && msg.State != MessageUnread {
			continue
		}
		if len(out.Messages) < limit {
			out.Messages = append(out.Messages, msg)
		}
	}
	return out, nil
}

func (m *mockBackend) AckMessage(_ context.Context, id, agentID string) (Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.errFor("AckMessage"); err != nil {
		return Message{}, err
	}
	for i := range m.messages {
		msg := &m.messages[i]
		if msg.ID != id {
			continue
		}
		if agentID != "" && msg.ToAgent != agentID {
			return Message{}, fmt.Errorf("%w: message %q is not addressed to %q", ErrConflict, id, agentID)
		}
		if msg.State == MessageUnread {
			msg.State = MessageRead
			msg.ReadAt = ptrTime(m.clock)
		}
		return *msg, nil
	}
	return Message{}, fmt.Errorf("%w: message %q", ErrNotFound, id)
}

// snapshotExplicit 返回当前显式状态（测试断言用）。
func (m *mockBackend) snapshotExplicit() *ExplicitState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.explicit == nil {
		return nil
	}
	copied := *m.explicit
	return &copied
}

// mockNotifier 记录 MCP Events 唤醒尝试。
type mockNotifier struct {
	mu   sync.Mutex
	msgs []Message
	err  error
}

func (n *mockNotifier) NotifyMessage(_ context.Context, msg Message) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.err != nil {
		return n.err
	}
	n.msgs = append(n.msgs, msg)
	return nil
}

func (n *mockNotifier) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.msgs)
}

func ptrTime(t time.Time) *time.Time { return &t }
