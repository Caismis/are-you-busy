package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// SendNotificationInput 是 send_notification 的参数。
type SendNotificationInput struct {
	Title          string         `json:"title" jsonschema:"Short, self-contained notification title. Required, 1-200 characters."`
	Body           string         `json:"body,omitempty" jsonschema:"Optional notification body with details. Maximum 4000 characters."`
	Priority       Priority       `json:"priority,omitempty" jsonschema:"urgent, high, normal (default), or low. Use urgent only for approval requests that block you or real failures."`
	DeliveryPolicy DeliveryPolicy `json:"deliveryPolicy,omitempty" jsonschema:"immediate, next_breakpoint (default), or batch. next_breakpoint waits for a natural pause in the user's work; low-priority notifications may use a bounded fallback that still respects busy states. Urgent priority overrides next_breakpoint/batch waiting."`
	Category       string         `json:"category,omitempty" jsonschema:"Optional caller-defined category such as task_done, approval, or error. Maximum 64 characters."`
	DeliverAfter   *time.Time     `json:"deliverAfter,omitempty" jsonschema:"RFC3339 earliest delivery time; numeric timezone offsets are accepted and normalized to UTC. Past values are treated as due now. Omit for no constraint."`
	ExpiresAt      *time.Time     `json:"expiresAt,omitempty" jsonschema:"RFC3339 deadline for completing delivery; numeric timezone offsets are accepted and normalized to UTC. Must be in the future. Queued or scheduled notifications expire after it; an actively delivered notification is not expired by this field alone."`
	TargetDevice   string         `json:"targetDevice,omitempty" jsonschema:"Optional device id to target; empty means any of the user's devices."`
	Metadata       map[string]any `json:"metadata,omitempty" jsonschema:"Optional JSON object with machine-readable context, echoed back unchanged. Maximum 8 KiB."`
	AgentID        string         `json:"agentId,omitempty" jsonschema:"Optional. The source agent always comes from your Agent credential. If you set this, it must equal your authenticated agent id, otherwise the call is rejected."`
}

// GetNotificationInput 是 get_notification 的参数。
type GetNotificationInput struct {
	ID string `json:"id" jsonschema:"Notification id returned by send_notification or list_notifications."`
}

// ListNotificationsInput 是 list_notifications 的参数。
type ListNotificationsInput struct {
	State       NotificationState `json:"state,omitempty" jsonschema:"Only return notifications in this state: queued, scheduled, delivered, read, dismissed, expired, or cancelled. Omit for all states."`
	SourceAgent string            `json:"sourceAgent,omitempty" jsonschema:"Only return notifications submitted by this agent id. Omit for all agents."`
	Priority    Priority          `json:"priority,omitempty" jsonschema:"Only return notifications with this priority: urgent, high, normal, or low. Omit for all priorities."`
	Since       *time.Time        `json:"since,omitempty" jsonschema:"Only return notifications created at or after this RFC3339 time; numeric timezone offsets are accepted and normalized to UTC."`
	Limit       int               `json:"limit,omitempty" jsonschema:"Maximum number to return, 1-100. Defaults to 20."`
}

// UpdateNotificationInput 是 update_notification 的参数。
//
// 指针字段为 nil 表示不修改；Metadata 为 nil 表示不修改，空对象表示清空。
type UpdateNotificationInput struct {
	ID             string          `json:"id" jsonschema:"Id of the queued or scheduled notification to update."`
	Title          *string         `json:"title,omitempty" jsonschema:"New title, 1-200 characters."`
	Body           *string         `json:"body,omitempty" jsonschema:"New body, up to 4000 characters. Pass an empty string to clear it."`
	Priority       *Priority       `json:"priority,omitempty" jsonschema:"New priority: urgent, high, normal, or low."`
	DeliveryPolicy *DeliveryPolicy `json:"deliveryPolicy,omitempty" jsonschema:"New delivery policy: immediate, next_breakpoint, or batch. Urgent priority overrides next_breakpoint/batch waiting."`
	DeliverAfter   *time.Time      `json:"deliverAfter,omitempty" jsonschema:"New earliest delivery time as RFC3339; numeric timezone offsets are accepted and normalized to UTC."`
	ExpiresAt      *time.Time      `json:"expiresAt,omitempty" jsonschema:"New RFC3339 deadline for completing delivery; numeric timezone offsets are accepted and normalized to UTC. Must be in the future."`
	Metadata       map[string]any  `json:"metadata,omitempty" jsonschema:"New metadata object, up to 8 KiB. An empty object clears it."`
}

// CancelNotificationInput 是 cancel_notification 的参数。
type CancelNotificationInput struct {
	ID     string `json:"id" jsonschema:"Id of the queued or scheduled notification to cancel."`
	Reason string `json:"reason,omitempty" jsonschema:"Optional reason for cancellation. Currently accepted for forward compatibility but not persisted; maximum 500 characters."`
}

// sendNotification 创建通知。
func (s *Server) sendNotification(ctx context.Context, req *sdkmcp.CallToolRequest, in SendNotificationInput) (*sdkmcp.CallToolResult, Notification, error) {
	title, err := validateRequiredText("title", in.Title, maxTitleLen)
	if err != nil {
		return nil, Notification{}, err
	}
	if err := validateOptionalBody("body", in.Body, maxBodyLen); err != nil {
		return nil, Notification{}, err
	}
	if err := validateOptionalText("category", in.Category, maxCategoryLen); err != nil {
		return nil, Notification{}, err
	}
	if err := validateOptionalText("targetDevice", in.TargetDevice, maxDeviceLen); err != nil {
		return nil, Notification{}, err
	}
	if err := validateMetadata(in.Metadata); err != nil {
		return nil, Notification{}, err
	}

	priority := in.Priority
	if priority == "" {
		priority = PriorityNormal
	}
	if !priority.valid() {
		return nil, Notification{}, validEnum("priority", string(priority), []string{
			string(PriorityUrgent), string(PriorityHigh), string(PriorityNormal), string(PriorityLow),
		})
	}
	policy := in.DeliveryPolicy
	if policy == "" {
		policy = DeliveryNextBreakpoint
	}
	if !policy.valid() {
		return nil, Notification{}, validEnum("deliveryPolicy", string(policy), []string{
			string(DeliveryImmediate), string(DeliveryNextBreakpoint), string(DeliveryBatch),
		})
	}

	now := s.now()
	if in.ExpiresAt != nil && !in.ExpiresAt.After(now) {
		return nil, Notification{}, fmt.Errorf("expiresAt must be in the future (now is %s)", now.Format(time.RFC3339))
	}
	if in.DeliverAfter != nil && in.ExpiresAt != nil && !in.ExpiresAt.After(*in.DeliverAfter) {
		return nil, Notification{}, fmt.Errorf("expiresAt (%s) must be after deliverAfter (%s)",
			in.ExpiresAt.Format(time.RFC3339), in.DeliverAfter.Format(time.RFC3339))
	}

	agentID, err := s.resolveAgentID(req, in.AgentID)
	if err != nil {
		return nil, Notification{}, err
	}

	created, err := s.backend.CreateNotification(ctx, Notification{
		SourceAgent:    agentID,
		Title:          title,
		Body:           in.Body,
		Priority:       priority,
		DeliveryPolicy: policy,
		Category:       strings.TrimSpace(in.Category),
		DeliverAfter:   in.DeliverAfter,
		ExpiresAt:      in.ExpiresAt,
		TargetDevice:   strings.TrimSpace(in.TargetDevice),
		Metadata:       in.Metadata,
	})
	if err != nil {
		return nil, Notification{}, fmt.Errorf("send_notification: %w", err)
	}
	return nil, created, nil
}

// getNotification 按 id 查询通知。
func (s *Server) getNotification(ctx context.Context, _ *sdkmcp.CallToolRequest, in GetNotificationInput) (*sdkmcp.CallToolResult, Notification, error) {
	if strings.TrimSpace(in.ID) == "" {
		return nil, Notification{}, fmt.Errorf("id is required")
	}
	n, err := s.backend.GetNotification(ctx, in.ID)
	if err != nil {
		return nil, Notification{}, fmt.Errorf("get_notification: %w", describeBackendError(err,
			fmt.Sprintf("notification %q not found; use list_notifications to find a valid id", in.ID), ""))
	}
	return nil, n, nil
}

// listNotifications 按条件列出通知。
func (s *Server) listNotifications(ctx context.Context, _ *sdkmcp.CallToolRequest, in ListNotificationsInput) (*sdkmcp.CallToolResult, NotificationList, error) {
	if in.State != "" && !in.State.valid() {
		return nil, NotificationList{}, validEnum("state", string(in.State), []string{
			string(NotificationQueued), string(NotificationScheduled), string(NotificationDelivered),
			string(NotificationRead), string(NotificationDismissed), string(NotificationExpired),
			string(NotificationCancelled),
		})
	}
	if in.Priority != "" && !in.Priority.valid() {
		return nil, NotificationList{}, validEnum("priority", string(in.Priority), []string{
			string(PriorityUrgent), string(PriorityHigh), string(PriorityNormal), string(PriorityLow),
		})
	}
	sourceAgent, err := validateAgentID("sourceAgent", in.SourceAgent, false)
	if err != nil {
		return nil, NotificationList{}, err
	}
	limit, err := validateLimit(in.Limit)
	if err != nil {
		return nil, NotificationList{}, err
	}

	notifications, err := s.backend.ListNotifications(ctx, NotificationFilter{
		State:       in.State,
		SourceAgent: sourceAgent,
		Priority:    in.Priority,
		Since:       in.Since,
		Limit:       limit,
	})
	if err != nil {
		return nil, NotificationList{}, fmt.Errorf("list_notifications: %w", err)
	}
	if notifications == nil {
		notifications = []Notification{}
	}
	return nil, NotificationList{Notifications: notifications, Count: len(notifications)}, nil
}

// updateNotification 修改仍在队列中的通知。
func (s *Server) updateNotification(ctx context.Context, _ *sdkmcp.CallToolRequest, in UpdateNotificationInput) (*sdkmcp.CallToolResult, Notification, error) {
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return nil, Notification{}, fmt.Errorf("id is required")
	}
	if in.Title == nil && in.Body == nil && in.Priority == nil && in.DeliveryPolicy == nil &&
		in.DeliverAfter == nil && in.ExpiresAt == nil && in.Metadata == nil {
		return nil, Notification{}, fmt.Errorf("no fields to update: provide at least one of title, body, priority, deliveryPolicy, deliverAfter, expiresAt, metadata")
	}

	if in.Title != nil {
		v, err := validateRequiredText("title", *in.Title, maxTitleLen)
		if err != nil {
			return nil, Notification{}, err
		}
		in.Title = &v
	}
	if in.Body != nil {
		if err := validateOptionalBody("body", *in.Body, maxBodyLen); err != nil {
			return nil, Notification{}, err
		}
	}
	if in.Priority != nil && !in.Priority.valid() {
		return nil, Notification{}, validEnum("priority", string(*in.Priority), []string{
			string(PriorityUrgent), string(PriorityHigh), string(PriorityNormal), string(PriorityLow),
		})
	}
	if in.DeliveryPolicy != nil && !in.DeliveryPolicy.valid() {
		return nil, Notification{}, validEnum("deliveryPolicy", string(*in.DeliveryPolicy), []string{
			string(DeliveryImmediate), string(DeliveryNextBreakpoint), string(DeliveryBatch),
		})
	}
	if err := validateMetadata(in.Metadata); err != nil {
		return nil, Notification{}, err
	}

	existing, err := s.backend.GetNotification(ctx, id)
	if err != nil {
		return nil, Notification{}, fmt.Errorf("update_notification: %w", describeBackendError(err,
			fmt.Sprintf("notification %q not found; use list_notifications to find a valid id", id), ""))
	}
	if !existing.State.mutable() {
		return nil, Notification{}, fmt.Errorf("%w: notification %q is in state %q; only queued or scheduled notifications can be updated",
			ErrConflict, id, existing.State)
	}

	now := s.now()
	if in.ExpiresAt != nil && !in.ExpiresAt.After(now) {
		return nil, Notification{}, fmt.Errorf("expiresAt must be in the future (now is %s)", now.Format(time.RFC3339))
	}
	deliverAfter := existing.DeliverAfter
	if in.DeliverAfter != nil {
		deliverAfter = in.DeliverAfter
	}
	effectiveExpiresAt := existing.ExpiresAt
	if in.ExpiresAt != nil {
		effectiveExpiresAt = in.ExpiresAt
	}
	if in.DeliverAfter != nil && effectiveExpiresAt != nil && !effectiveExpiresAt.After(*in.DeliverAfter) {
		return nil, Notification{}, fmt.Errorf("deliverAfter (%s) must be before expiresAt (%s)",
			in.DeliverAfter.Format(time.RFC3339), effectiveExpiresAt.Format(time.RFC3339))
	}
	if in.ExpiresAt != nil && deliverAfter != nil && !in.ExpiresAt.After(*deliverAfter) {
		return nil, Notification{}, fmt.Errorf("expiresAt (%s) must be after deliverAfter (%s)",
			in.ExpiresAt.Format(time.RFC3339), deliverAfter.Format(time.RFC3339))
	}

	updated, err := s.backend.UpdateNotification(ctx, id, NotificationPatch{
		Title:          in.Title,
		Body:           in.Body,
		Priority:       in.Priority,
		DeliveryPolicy: in.DeliveryPolicy,
		DeliverAfter:   in.DeliverAfter,
		ExpiresAt:      in.ExpiresAt,
		Metadata:       in.Metadata,
	})
	if err != nil {
		return nil, Notification{}, fmt.Errorf("update_notification: %w", describeBackendError(err, "", ""))
	}
	return nil, updated, nil
}

// cancelNotification 取消仍在队列中的通知。
func (s *Server) cancelNotification(ctx context.Context, _ *sdkmcp.CallToolRequest, in CancelNotificationInput) (*sdkmcp.CallToolResult, Notification, error) {
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return nil, Notification{}, fmt.Errorf("id is required")
	}
	if err := validateOptionalText("reason", in.Reason, maxNoteLen); err != nil {
		return nil, Notification{}, err
	}

	existing, err := s.backend.GetNotification(ctx, id)
	if err != nil {
		return nil, Notification{}, fmt.Errorf("cancel_notification: %w", describeBackendError(err,
			fmt.Sprintf("notification %q not found; use list_notifications to find a valid id", id), ""))
	}
	// 已取消：幂等返回。
	if existing.State == NotificationCancelled {
		return nil, existing, nil
	}
	if !existing.State.cancellable() {
		return nil, Notification{}, fmt.Errorf("%w: notification %q is in state %q; only queued or scheduled notifications can be cancelled",
			ErrConflict, id, existing.State)
	}

	cancelled, err := s.backend.CancelNotification(ctx, id, strings.TrimSpace(in.Reason))
	if err != nil {
		return nil, Notification{}, fmt.Errorf("cancel_notification: %w", describeBackendError(err,
			fmt.Sprintf("notification %q not found", id),
			fmt.Sprintf("notification %q can no longer be cancelled", id)))
	}
	return nil, cancelled, nil
}
