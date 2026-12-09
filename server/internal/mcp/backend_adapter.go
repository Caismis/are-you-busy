package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/attention-gateway/server/internal/notify"
	"github.com/attention-gateway/server/internal/presence"
	"github.com/attention-gateway/server/internal/store"
)

// ServiceBackend 是 Backend 接口的生产实现：把 store / presence / notify 接起来。
//
// 这是 MCP 层唯一的“薄适配器”，不修改后端包；接口不一致时只需要改这里。
type ServiceBackend struct {
	store    *store.Store
	presence *presence.Service
	notify   *notify.Service
	now      func() time.Time
}

// NewServiceBackend 创建生产后端。所有依赖都不能为空。
func NewServiceBackend(st *store.Store, ps *presence.Service, ns *notify.Service) (*ServiceBackend, error) {
	if st == nil {
		return nil, errors.New("mcp: store is required")
	}
	if ps == nil {
		return nil, errors.New("mcp: presence service is required")
	}
	if ns == nil {
		return nil, errors.New("mcp: notify service is required")
	}
	return &ServiceBackend{
		store:    st,
		presence: ps,
		notify:   ns,
		now:      func() time.Time { return time.Now().UTC() },
	}, nil
}

// ---------------------------------------------------------------------------
// 状态
// ---------------------------------------------------------------------------

func (b *ServiceBackend) GetUserStatus(ctx context.Context) (UserStatus, error) {
	return b.userStatus(ctx, false)
}

func (b *ServiceBackend) userStatus(ctx context.Context, saveSnapshot bool) (UserStatus, error) {
	var u presence.UserStatus
	var err error
	if saveSnapshot {
		u, err = b.presence.Status(ctx)
	} else {
		u, err = b.presence.StatusReadOnly(ctx)
	}
	if err != nil {
		return UserStatus{}, err
	}
	return toMCPUserStatus(u), nil
}

func (b *ServiceBackend) SetExplicitState(ctx context.Context, in ExplicitState) (UserStatus, error) {
	var until *time.Time
	if in.Until != nil {
		u := in.Until.UTC()
		until = &u
	}
	_, err := b.store.SetExplicitState(ctx, store.ExplicitState{
		Agent:            in.Agent,
		State:            string(in.State),
		Interruptibility: in.Interruptibility,
		Note:             in.Note,
		Until:            until,
		CreatedAt:        b.now(),
	})
	if err != nil {
		return UserStatus{}, err
	}
	return b.userStatus(ctx, true)
}

func (b *ServiceBackend) ClearExplicitState(ctx context.Context) (UserStatus, error) {
	if _, err := b.store.ClearExplicitState(ctx, b.now()); err != nil {
		return UserStatus{}, err
	}
	return b.userStatus(ctx, true)
}

func toMCPUserStatus(u presence.UserStatus) UserStatus {
	asOf := u.ComputedAt
	return UserStatus{
		State:            UserState(u.State),
		Interruptibility: u.Interruptibility,
		Confidence:       u.Confidence,
		ValidUntil:       u.ValidUntil,
		EstimatedFreeAt:  u.EstimatedFreeAt,
		Reasons:          u.Reasons,
		Source:           StatusSource(u.Source),
		AsOf:             &asOf,
	}
}

// ---------------------------------------------------------------------------
// 通知
// ---------------------------------------------------------------------------

func (b *ServiceBackend) CreateNotification(ctx context.Context, n Notification) (Notification, error) {
	out, err := b.notify.Submit(ctx, notify.SubmitInput{
		SourceAgent:    n.SourceAgent,
		Title:          n.Title,
		Body:           n.Body,
		Priority:       string(n.Priority),
		DeliveryPolicy: string(n.DeliveryPolicy),
		Category:       n.Category,
		TargetDevice:   n.TargetDevice,
		DeliverAfter:   n.DeliverAfter,
		ExpiresAt:      n.ExpiresAt,
		Metadata:       n.Metadata,
	})
	if err != nil {
		return Notification{}, adapterError(err)
	}
	return toMCPNotification(out), nil
}

func (b *ServiceBackend) GetNotification(ctx context.Context, id string) (Notification, error) {
	n, err := b.notify.Get(ctx, id)
	if err != nil {
		return Notification{}, adapterError(err)
	}
	return toMCPNotification(n), nil
}

func (b *ServiceBackend) ListNotifications(ctx context.Context, f NotificationFilter) ([]Notification, error) {
	filter := store.NotificationFilter{
		SourceAgent: f.SourceAgent,
		Limit:       500, // 先取足够多，再在适配器里按 since / limit 过滤。
	}
	if f.State != "" {
		filter.States = []string{string(f.State)}
	}
	if f.Priority != "" {
		filter.Priorities = []string{string(f.Priority)}
	}
	ns, err := b.notify.List(ctx, filter)
	if err != nil {
		return nil, adapterError(err)
	}
	out := make([]Notification, 0, len(ns))
	for _, n := range ns {
		if f.Since != nil && n.CreatedAt.Before(*f.Since) {
			continue
		}
		out = append(out, toMCPNotification(n))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

func (b *ServiceBackend) UpdateNotification(ctx context.Context, id string, patch NotificationPatch) (Notification, error) {
	out, err := b.notify.Update(ctx, id, func(n *store.Notification) error {
		if patch.Title != nil {
			n.Title = *patch.Title
		}
		if patch.Body != nil {
			n.Body = *patch.Body
		}
		if patch.Priority != nil {
			n.Priority = string(*patch.Priority)
		}
		if patch.DeliveryPolicy != nil {
			n.DeliveryPolicy = string(*patch.DeliveryPolicy)
		}
		if patch.DeliverAfter != nil {
			n.DeliverAfter = patch.DeliverAfter
		}
		if patch.ExpiresAt != nil {
			n.ExpiresAt = patch.ExpiresAt
		}
		if patch.Metadata != nil {
			raw, err := json.Marshal(patch.Metadata)
			if err != nil {
				return err
			}
			n.Metadata = raw
		}
		return nil
	})
	if err != nil {
		return Notification{}, adapterError(err)
	}
	return toMCPNotification(out), nil
}

func (b *ServiceBackend) CancelNotification(ctx context.Context, id string, reason string) (Notification, error) {
	// store 的通知表没有取消原因字段；reason 仅用于 MCP 层审计语义，这里不落库。
	out, err := b.notify.Cancel(ctx, id)
	if err != nil {
		return Notification{}, adapterError(err)
	}
	return toMCPNotification(out), nil
}

func toMCPNotification(n store.Notification) Notification {
	var metadata map[string]any
	if len(n.Metadata) > 0 {
		_ = json.Unmarshal(n.Metadata, &metadata)
	}
	return Notification{
		ID:                  n.ID,
		SourceAgent:         n.SourceAgent,
		Title:               n.Title,
		Body:                n.Body,
		Priority:            Priority(n.Priority),
		DeliveryPolicy:      DeliveryPolicy(n.DeliveryPolicy),
		Category:            n.Category,
		State:               NotificationState(n.State),
		TargetDevice:        n.TargetDevice,
		DeliverAfter:        n.DeliverAfter,
		ExpiresAt:           n.ExpiresAt,
		ScheduledFor:        n.ScheduledFor,
		DeliveredAt:         n.DeliveredAt,
		DeliveryConfirmedAt: n.DeliveryConfirmedAt,
		ReadAt:              n.ReadAt,
		DismissedAt:         n.DismissedAt,
		Attempts:            n.Attempts,
		LastError:           n.LastError,
		Metadata:            metadata,
		CreatedAt:           n.CreatedAt,
		UpdatedAt:           n.UpdatedAt,
	}
}

// ---------------------------------------------------------------------------
// Agent 与 Mailbox
// ---------------------------------------------------------------------------

func (b *ServiceBackend) ListAgents(ctx context.Context) ([]Agent, error) {
	as, err := b.store.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Agent, 0, len(as))
	for _, a := range as {
		out = append(out, toMCPAgent(a))
	}
	return out, nil
}

func (b *ServiceBackend) SendMessage(ctx context.Context, m Message) (Message, error) {
	if err := b.ensureAgent(ctx, m.FromAgent); err != nil {
		return Message{}, adapterError(err)
	}
	if err := b.ensureAgent(ctx, m.ToAgent); err != nil {
		return Message{}, adapterError(err)
	}
	var metadata []byte
	if len(m.Metadata) > 0 {
		raw, err := json.Marshal(m.Metadata)
		if err != nil {
			return Message{}, err
		}
		metadata = raw
	}
	out, err := b.store.CreateMessage(ctx, store.Message{
		FromAgent: m.FromAgent,
		ToAgent:   m.ToAgent,
		Subject:   m.Subject,
		Body:      m.Body,
		State:     string(m.State),
		Metadata:  metadata,
		CreatedAt: b.now(),
	})
	if err != nil {
		return Message{}, adapterError(err)
	}
	return toMCPMessage(out), nil
}

func (b *ServiceBackend) GetInbox(ctx context.Context, agentID string, unreadOnly bool, limit int) (Inbox, error) {
	msgs, err := b.store.ListInbox(ctx, agentID, unreadOnly, limit)
	if err != nil {
		return Inbox{}, adapterError(err)
	}
	out := Inbox{AgentID: agentID, Messages: make([]Message, 0, len(msgs))}
	for _, m := range msgs {
		out.Messages = append(out.Messages, toMCPMessage(m))
	}
	// 未读总数：单用户单进程规模下用未读列表计数，最多数到 200 条。
	unread, err := b.store.ListInbox(ctx, agentID, true, 200)
	if err != nil {
		return Inbox{}, adapterError(err)
	}
	out.UnreadCount = len(unread)
	return out, nil
}

func (b *ServiceBackend) AckMessage(ctx context.Context, id string, agentID string) (Message, error) {
	m, err := b.store.GetMessage(ctx, id)
	if err != nil {
		return Message{}, adapterError(err)
	}
	if agentID != "" && m.ToAgent != agentID {
		return Message{}, fmt.Errorf("%w: message %q is not addressed to %q", ErrConflict, id, agentID)
	}
	out, err := b.store.AckMessage(ctx, id, b.now())
	if err != nil {
		return Message{}, adapterError(err)
	}
	return toMCPMessage(out), nil
}

// ensureAgent 确保 Agent 已注册；已存在时只刷新 last_seen_at，不覆盖其它字段。
func (b *ServiceBackend) ensureAgent(ctx context.Context, id string) error {
	if id == "" {
		return errors.New("mcp: agent id is required")
	}
	if _, err := b.store.GetAgent(ctx, id); err == nil {
		return b.store.TouchAgent(ctx, id, b.now())
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	_, err := b.store.UpsertAgent(ctx, store.Agent{
		AgentID:    id,
		Name:       id,
		Platform:   "mcp",
		CreatedAt:  b.now(),
		LastSeenAt: b.now(),
	})
	return err
}

func toMCPAgent(a store.Agent) Agent {
	var capabilities []string
	if len(a.Capabilities) > 0 {
		_ = json.Unmarshal(a.Capabilities, &capabilities)
	}
	created := a.CreatedAt
	lastSeen := a.LastSeenAt
	return Agent{
		AgentID:      a.AgentID,
		Name:         a.Name,
		Platform:     a.Platform,
		Description:  a.Description,
		Capabilities: capabilities,
		CreatedAt:    &created,
		LastSeenAt:   &lastSeen,
	}
}

func toMCPMessage(m store.Message) Message {
	var metadata map[string]any
	if len(m.Metadata) > 0 {
		_ = json.Unmarshal(m.Metadata, &metadata)
	}
	return Message{
		ID:        m.ID,
		FromAgent: m.FromAgent,
		ToAgent:   m.ToAgent,
		Subject:   m.Subject,
		Body:      m.Body,
		State:     MessageState(m.State),
		CreatedAt: m.CreatedAt,
		ReadAt:    m.ReadAt,
		Metadata:  metadata,
	}
}

// adapterError 把后端包的 sentinel 映射成 MCP 层约定的错误，
// 这样工具层才能给出「用 list_notifications 找合法 id」之类的提示。
func adapterError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	case errors.Is(err, store.ErrConflict),
		errors.Is(err, notify.ErrInvalidState),
		errors.Is(err, notify.ErrExpired):
		return fmt.Errorf("%w: %w", ErrConflict, err)
	}
	return err
}

// compile-time assertion
var _ Backend = (*ServiceBackend)(nil)
