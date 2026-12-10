package mcp

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// UserState 是用户当前所处的状态。
//
// deep_focus / working / idle / away / meeting / sleeping 是可由 Agent 主动设置的状态；
// unknown 是预留在 get_user_status 输出 schema 里的 output-only 取值，表示信号不足。
// 当前 presence 引擎实际不会发出 unknown：信号不足时返回低置信度 idle，并在 reasons 里说明。
type UserState string

const (
	StateDeepFocus UserState = "deep_focus"
	StateWorking   UserState = "working"
	StateIdle      UserState = "idle"
	StateAway      UserState = "away"
	StateMeeting   UserState = "meeting"
	StateSleeping  UserState = "sleeping"
	StateUnknown   UserState = "unknown"
)

var userStates = []UserState{
	StateDeepFocus, StateWorking, StateIdle, StateAway, StateMeeting, StateSleeping,
}

var userStateValues = []any{
	StateDeepFocus, StateWorking, StateIdle, StateAway, StateMeeting, StateSleeping, StateUnknown,
}

// settableUserStateValues 只包含 set_user_state 可设置的值。
// unknown 是预留输出态（信号不足），不能作为输入态出现在该工具的 schema 里。
var settableUserStateValues = []any{
	StateDeepFocus, StateWorking, StateIdle, StateAway, StateMeeting, StateSleeping,
}

// settable 判断该状态能否通过 set_user_state 主动设置。
func (s UserState) settable() bool {
	for _, v := range userStates {
		if s == v {
			return true
		}
	}
	return false
}

// defaultInterruptibility 返回某种状态的默认可打扰程度。
//
// 这个映射只是「没显式给 interruptibility 时」的保守缺省值，不是业务判断：
// 真正的取舍仍由 Agent 根据 get_user_status 的返回自行决定。
func (s UserState) defaultInterruptibility() float64 {
	switch s {
	case StateDeepFocus:
		return 0.05
	case StateWorking:
		return 0.35
	case StateIdle:
		return 0.8
	case StateAway:
		return 0.1
	case StateMeeting:
		return 0.05
	case StateSleeping:
		return 0.0
	default:
		return 0.5
	}
}

// StatusSource 说明状态是推断出来的还是被显式设置的。
type StatusSource string

const (
	SourceInferred StatusSource = "inferred"
	SourceExplicit StatusSource = "explicit"
)

var statusSourceValues = []any{SourceInferred, SourceExplicit}

// UserStatus 是 get_user_status 的返回，也是所有状态类工具的统一输出。
//
// 字段语义见 docs/ARCHITECTURE.md。注意它不是 busy:true/false：
// interruptibility 与 confidence 是连续值，validUntil 之后必须重新查询。
type UserStatus struct {
	State            UserState    `json:"state" jsonschema:"Current state of the user. One of deep_focus, working, idle, away, meeting, sleeping, or the reserved output-only value unknown for insufficient signal. The current server may report low-confidence idle instead when signals are missing."`
	Interruptibility float64      `json:"interruptibility" jsonschema:"How interruptible the user is right now, from 0.0 (do not disturb) to 1.0 (interrupt freely). Decide yourself whether to notify now or later."`
	Confidence       float64      `json:"confidence" jsonschema:"Confidence in this judgement, from 0.0 to 1.0. Low values mean the underlying signals are missing, old, or contradictory."`
	ValidUntil       time.Time    `json:"validUntil" jsonschema:"RFC3339 UTC time after which this judgement should be considered stale. Call get_user_status again before acting on it."`
	EstimatedFreeAt  *time.Time   `json:"estimatedFreeAt" jsonschema:"RFC3339 UTC time when the user is expected to become interruptible again, or null when the server cannot estimate it. This is informational; the server does not act on the estimate automatically."`
	Reasons          []string     `json:"reasons" jsonschema:"Human-readable reasons behind the judgement, for example which app was in the foreground or that a focus timer is running. May be empty."`
	Source           StatusSource `json:"source" jsonschema:"inferred when the status was derived from device signals, explicit when a user or agent set it directly."`
	AsOf             *time.Time   `json:"asOf,omitempty" jsonschema:"RFC3339 UTC time when the status was computed. Absent if the backend did not provide it."`
}

// Priority 是通知优先级。
//
// urgent 专用于「Agent 正在等待用户审批/真实故障」这类延迟会阻塞后续工作的场景，
// 可以打断专注；普通任务完成用 normal 或 low。
type Priority string

const (
	PriorityUrgent Priority = "urgent"
	PriorityHigh   Priority = "high"
	PriorityNormal Priority = "normal"
	PriorityLow    Priority = "low"
)

var priorityValues = []any{PriorityUrgent, PriorityHigh, PriorityNormal, PriorityLow}

func (p Priority) valid() bool {
	for _, v := range []Priority{PriorityUrgent, PriorityHigh, PriorityNormal, PriorityLow} {
		if p == v {
			return true
		}
	}
	return false
}

// DeliveryPolicy 是通知的投递策略。
type DeliveryPolicy string

const (
	// DeliveryImmediate 立即投递（仍受用户状态和客户端在线情况影响）。
	DeliveryImmediate DeliveryPolicy = "immediate"
	// DeliveryNextBreakpoint 等到用户出现自然间歇时投递，适合普通任务完成通知；
	// low 有等待兜底，但兜底不能打断会议/专注/离开/睡眠。urgent 优先级会绕过这个等待。
	DeliveryNextBreakpoint DeliveryPolicy = "next_breakpoint"
	// DeliveryBatch 把非 urgent 通知延迟到批量窗口一起投递，不合并内容，适合低价值信息；
	// urgent 优先级会绕过这个等待。
	DeliveryBatch DeliveryPolicy = "batch"
)

var deliveryPolicyValues = []any{DeliveryImmediate, DeliveryNextBreakpoint, DeliveryBatch}

func (p DeliveryPolicy) valid() bool {
	for _, v := range []DeliveryPolicy{DeliveryImmediate, DeliveryNextBreakpoint, DeliveryBatch} {
		if p == v {
			return true
		}
	}
	return false
}

// NotificationState 是通知的生命周期状态。
type NotificationState string

const (
	NotificationQueued    NotificationState = "queued"
	NotificationScheduled NotificationState = "scheduled"
	NotificationDelivered NotificationState = "delivered"
	NotificationRead      NotificationState = "read"
	NotificationDismissed NotificationState = "dismissed"
	NotificationExpired   NotificationState = "expired"
	NotificationCancelled NotificationState = "cancelled"
)

var notificationStateValues = []any{
	NotificationQueued, NotificationScheduled, NotificationDelivered,
	NotificationRead, NotificationDismissed, NotificationExpired, NotificationCancelled,
}

func (s NotificationState) valid() bool {
	for _, v := range []NotificationState{
		NotificationQueued, NotificationScheduled, NotificationDelivered,
		NotificationRead, NotificationDismissed, NotificationExpired, NotificationCancelled,
	} {
		if s == v {
			return true
		}
	}
	return false
}

// mutable 表示该状态的通知还能被 update_notification 修改。
func (s NotificationState) mutable() bool {
	return s == NotificationQueued || s == NotificationScheduled || s == ""
}

// cancellable 表示该状态的通知还能被 cancel_notification 取消。
func (s NotificationState) cancellable() bool {
	return s == NotificationQueued || s == NotificationScheduled
}

// Notification 是通知的完整表示，用于所有通知类工具的输出。
type Notification struct {
	ID                  string            `json:"id" jsonschema:"Server-assigned notification id (UUID)."`
	SourceAgent         string            `json:"sourceAgent" jsonschema:"Id of the agent that submitted the notification."`
	Title               string            `json:"title" jsonschema:"Short notification title."`
	Body                string            `json:"body,omitempty" jsonschema:"Longer notification body; may be empty."`
	Priority            Priority          `json:"priority" jsonschema:"urgent, high, normal, or low."`
	DeliveryPolicy      DeliveryPolicy    `json:"deliveryPolicy" jsonschema:"immediate, next_breakpoint, or batch."`
	Category            string            `json:"category,omitempty" jsonschema:"Optional caller-defined category such as task_done, approval, or error."`
	State               NotificationState `json:"state" jsonschema:"Current lifecycle state: queued, scheduled, delivered, read, dismissed, expired, or cancelled."`
	TargetDevice        string            `json:"targetDevice,omitempty" jsonschema:"Optional device id the notification is targeted at; empty means any device."`
	DeliverAfter        *time.Time        `json:"deliverAfter,omitempty" jsonschema:"RFC3339 UTC earliest delivery time, if one was requested."`
	ExpiresAt           *time.Time        `json:"expiresAt,omitempty" jsonschema:"RFC3339 UTC deadline for completing delivery. Queued or scheduled notifications expire after it; an actively delivered notification is not expired by this field alone."`
	ScheduledFor        *time.Time        `json:"scheduledFor,omitempty" jsonschema:"RFC3339 UTC time the server currently plans to deliver it, if scheduled."`
	DeliveredAt         *time.Time        `json:"deliveredAt,omitempty" jsonschema:"RFC3339 UTC time a device most recently claimed the notification for delivery."`
	DeliveryConfirmedAt *time.Time        `json:"deliveryConfirmedAt,omitempty" jsonschema:"RFC3339 UTC time the client confirmed the delivery, if it has."`
	ReadAt              *time.Time        `json:"readAt,omitempty" jsonschema:"RFC3339 UTC time the user read the notification."`
	DismissedAt         *time.Time        `json:"dismissedAt,omitempty" jsonschema:"RFC3339 UTC time the user dismissed the notification."`
	Attempts            int               `json:"attempts,omitempty" jsonschema:"Number of delivery attempts made so far."`
	LastError           string            `json:"lastError,omitempty" jsonschema:"Last delivery error, if any."`
	Metadata            map[string]any    `json:"metadata,omitempty" jsonschema:"Optional caller-defined JSON object, echoed back unchanged."`
	CreatedAt           time.Time         `json:"createdAt" jsonschema:"RFC3339 UTC creation time."`
	UpdatedAt           time.Time         `json:"updatedAt" jsonschema:"RFC3339 UTC last-modified time."`
}

// NotificationFilter 是 list_notifications 的查询条件。
type NotificationFilter struct {
	State       NotificationState // 空表示不按状态过滤
	SourceAgent string            // 空表示不按来源过滤
	Priority    Priority          // 空表示不按优先级过滤
	Since       *time.Time        // 只看 createdAt >= Since
	Limit       int               // 1..100
}

// NotificationPatch 描述 update_notification 要修改的字段。
//
// 指针为 nil 表示「不修改」；Metadata 为 nil 表示不修改，空 map 表示清空。
type NotificationPatch struct {
	Title          *string
	Body           *string
	Priority       *Priority
	DeliveryPolicy *DeliveryPolicy
	DeliverAfter   *time.Time
	ExpiresAt      *time.Time
	Metadata       map[string]any
}

// Agent 是注册过的 Agent 身份。
type Agent struct {
	AgentID      string     `json:"agentId" jsonschema:"Stable agent id used as a send_message recipient."`
	Name         string     `json:"name,omitempty" jsonschema:"Human-readable agent name."`
	Platform     string     `json:"platform,omitempty" jsonschema:"Agent platform or runtime, for example dsbot, dot, or grok."`
	Description  string     `json:"description,omitempty" jsonschema:"What this agent does."`
	Capabilities []string   `json:"capabilities,omitempty" jsonschema:"Optional capability tags, such as mcp_events when the agent supports server-initiated wake-ups."`
	CreatedAt    *time.Time `json:"createdAt,omitempty" jsonschema:"RFC3339 UTC time the agent was first seen."`
	LastSeenAt   *time.Time `json:"lastSeenAt,omitempty" jsonschema:"RFC3339 UTC time the agent was last seen."`
}

// MessageState 是 Mailbox 消息的状态。
type MessageState string

const (
	MessageUnread MessageState = "unread"
	MessageRead   MessageState = "read"
)

var messageStateValues = []any{MessageUnread, MessageRead}

// Message 是 Mailbox 中的一条消息。
type Message struct {
	ID        string         `json:"id" jsonschema:"Server-assigned message id (UUID)."`
	FromAgent string         `json:"fromAgent" jsonschema:"Id of the sending agent."`
	ToAgent   string         `json:"toAgent" jsonschema:"Id of the receiving agent."`
	Subject   string         `json:"subject,omitempty" jsonschema:"Optional short subject."`
	Body      string         `json:"body" jsonschema:"Message body."`
	State     MessageState   `json:"state" jsonschema:"unread or read."`
	CreatedAt time.Time      `json:"createdAt" jsonschema:"RFC3339 UTC creation time."`
	ReadAt    *time.Time     `json:"readAt,omitempty" jsonschema:"RFC3339 UTC time the recipient acknowledged the message."`
	Metadata  map[string]any `json:"metadata,omitempty" jsonschema:"Optional caller-defined JSON object, echoed back unchanged."`
}

// Inbox 是某个 Agent 的收件箱快照。
type Inbox struct {
	AgentID     string    `json:"agentId" jsonschema:"Agent whose inbox this is."`
	Messages    []Message `json:"messages" jsonschema:"Messages matching the query, newest first."`
	UnreadCount int       `json:"unreadCount" jsonschema:"Total number of unread messages in this inbox, regardless of the limit."`
}

// NotificationList 是 list_notifications 的返回。
type NotificationList struct {
	Notifications []Notification `json:"notifications" jsonschema:"Returned notifications, newest first within the backend candidate window."`
	Count         int            `json:"count" jsonschema:"Number of notifications returned in this page."`
}

// AgentList 是 list_agents 的返回。
type AgentList struct {
	Agents []Agent `json:"agents" jsonschema:"Registered agents."`
	Count  int     `json:"count" jsonschema:"Number of agents returned."`
}

// ClearUserStateOutput 是 clear_user_state 的返回。
type ClearUserStateOutput struct {
	Status UserStatus `json:"status" jsonschema:"User status re-evaluated after the explicit state was cleared."`
}

// ---------------------------------------------------------------------------
// 校验辅助
// ---------------------------------------------------------------------------

const (
	maxTitleLen      = 200
	maxBodyLen       = 4000
	maxMessageLen    = 10000
	maxSubjectLen    = 200
	maxNoteLen       = 500
	maxCategoryLen   = 64
	maxDeviceLen     = 128
	maxIDLen         = 128
	maxMetadataBytes = 8 * 1024
	defaultPageLimit = 20
	maxPageLimit     = 100
)

var agentIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// validateAgentID 校验 Agent 标识。
func validateAgentID(field, id string, required bool) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		if required {
			return "", fmt.Errorf("%s is required", field)
		}
		return "", nil
	}
	if !agentIDPattern.MatchString(id) {
		return "", fmt.Errorf("%s %q is invalid: use 1-64 characters from A-Z a-z 0-9 . _ : - and start with a letter or digit", field, id)
	}
	return id, nil
}

// validateRequiredText 校验必填文本，返回去掉首尾空白后的值。
func validateRequiredText(field, v string, max int) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", fmt.Errorf("%s is required and must not be blank", field)
	}
	if n := utf8.RuneCountInString(v); n > max {
		return "", fmt.Errorf("%s is too long: %d characters, maximum is %d", field, n, max)
	}
	return v, nil
}

// validateOptionalText 校验可选文本，不改写原值。
func validateOptionalText(field, v string, max int) error {
	if n := utf8.RuneCountInString(v); n > max {
		return fmt.Errorf("%s is too long: %d characters, maximum is %d", field, n, max)
	}
	return nil
}

// validateOptionalBody 校验可选正文：允许为空，但去掉空白后不能是空白串。
func validateOptionalBody(field, v string, max int) error {
	if err := validateOptionalText(field, v, max); err != nil {
		return err
	}
	if v != "" && strings.TrimSpace(v) == "" {
		return fmt.Errorf("%s must not be whitespace only; omit the field instead", field)
	}
	return nil
}

// validateUnit 校验 [0,1] 之间的浮点数。
func validateUnit(field string, v float64) error {
	if v < 0 || v > 1 {
		return fmt.Errorf("%s must be between 0.0 and 1.0, got %v", field, v)
	}
	return nil
}

// validateLimit 校验分页条数并补默认值。
func validateLimit(v int) (int, error) {
	if v == 0 {
		return defaultPageLimit, nil
	}
	if v < 0 || v > maxPageLimit {
		return 0, fmt.Errorf("limit must be between 1 and %d, got %d", maxPageLimit, v)
	}
	return v, nil
}

// validateMetadata 校验调用方透传的 JSON 对象大小。
func validateMetadata(metadata map[string]any) error {
	if metadata == nil {
		return nil
	}
	b, err := json.Marshal(metadata)
	if err != nil {
		return fmt.Errorf("metadata must be a JSON object: %w", err)
	}
	if len(b) > maxMetadataBytes {
		return fmt.Errorf("metadata is too large: %d bytes, maximum is %d", len(b), maxMetadataBytes)
	}
	return nil
}

// nonNilReasons 保证输出 schema 里的 reasons 是数组而不是 null。
func nonNilReasons(reasons []string) []string {
	if reasons == nil {
		return []string{}
	}
	return reasons
}

// validEnum 生成统一的枚举错误信息。
func validEnum(field string, got string, allowed []string) error {
	return fmt.Errorf("%s %q is invalid: must be one of %s", field, got, strings.Join(allowed, ", "))
}
