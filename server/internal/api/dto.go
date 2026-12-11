package api

import (
	"encoding/json"
	"time"

	"github.com/attention-gateway/server/internal/breakpoint"
	"github.com/attention-gateway/server/internal/presence"
	"github.com/attention-gateway/server/internal/store"
)

// statusResponse 是 GET /api/v1/status 的响应。
// UserStatus 内联展开，便于 MCP/客户端直接读取 state、interruptibility 等字段。
type statusResponse struct {
	presence.UserStatus
	ServerTime           time.Time `json:"serverTime"`
	PendingNotifications int       `json:"pendingNotifications"`
	DeviceCount          int       `json:"deviceCount"`
	// 不用 omitempty：新 server 用空数组明确表达「没有任何设备贡献」，
	// 与旧 server 根本没有这个字段区分开；旧客户端会直接忽略该 additive 字段。
	DeviceContributions []presence.DeviceContribution `json:"deviceContributions"`
}

// pullResponse 是 GET /api/v1/notifications/pending 的响应。
type pullResponse struct {
	Notifications        []notificationDTO   `json:"notifications"`
	Status               presence.UserStatus `json:"status"`
	Window               breakpoint.Window   `json:"window"`
	NextPollAfterSeconds int                 `json:"nextPollAfterSeconds"`
	ServerTime           time.Time           `json:"serverTime"`
}

type notificationDTO struct {
	ID                  string          `json:"id"`
	SourceAgent         string          `json:"sourceAgent"`
	Title               string          `json:"title"`
	Body                string          `json:"body"`
	Priority            string          `json:"priority"`
	DeliveryPolicy      string          `json:"deliveryPolicy"`
	Category            string          `json:"category,omitempty"`
	State               string          `json:"state"`
	TargetDevice        string          `json:"targetDevice,omitempty"`
	DeliverAfter        *time.Time      `json:"deliverAfter"`
	ExpiresAt           *time.Time      `json:"expiresAt"`
	ScheduledFor        *time.Time      `json:"scheduledFor,omitempty"`
	DeliveredAt         *time.Time      `json:"deliveredAt,omitempty"`
	DeliveryConfirmedAt *time.Time      `json:"deliveryConfirmedAt,omitempty"`
	ReadAt              *time.Time      `json:"readAt,omitempty"`
	DismissedAt         *time.Time      `json:"dismissedAt,omitempty"`
	Attempts            int             `json:"attempts"`
	LastError           string          `json:"lastError,omitempty"`
	Metadata            json.RawMessage `json:"metadata,omitempty"`
	CreatedAt           time.Time       `json:"createdAt"`
	UpdatedAt           time.Time       `json:"updatedAt"`
}

func toNotificationDTO(n store.Notification) notificationDTO {
	dto := notificationDTO{
		ID:                  n.ID,
		SourceAgent:         n.SourceAgent,
		Title:               n.Title,
		Body:                n.Body,
		Priority:            n.Priority,
		DeliveryPolicy:      n.DeliveryPolicy,
		Category:            n.Category,
		State:               n.State,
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
		CreatedAt:           n.CreatedAt,
		UpdatedAt:           n.UpdatedAt,
	}
	if len(n.Metadata) > 0 {
		dto.Metadata = json.RawMessage(n.Metadata)
	}
	return dto
}

func toNotificationDTOs(ns []store.Notification) []notificationDTO {
	out := make([]notificationDTO, 0, len(ns))
	for _, n := range ns {
		out = append(out, toNotificationDTO(n))
	}
	return out
}

type explicitStateDTO struct {
	ID               string     `json:"id"`
	Agent            string     `json:"agent"`
	State            string     `json:"state"`
	Interruptibility float64    `json:"interruptibility"`
	Note             string     `json:"note,omitempty"`
	Until            *time.Time `json:"until"`
	CreatedAt        time.Time  `json:"createdAt"`
}

func toExplicitStateDTO(e store.ExplicitState) explicitStateDTO {
	return explicitStateDTO{
		ID:               e.ID,
		Agent:            e.Agent,
		State:            e.State,
		Interruptibility: e.Interruptibility,
		Note:             e.Note,
		Until:            e.Until,
		CreatedAt:        e.CreatedAt,
	}
}

type focusTimerDTO struct {
	ID               string     `json:"id"`
	Label            string     `json:"label"`
	DurationSeconds  int        `json:"durationSeconds"`
	StartedAt        time.Time  `json:"startedAt"`
	ExpectedEndAt    time.Time  `json:"expectedEndAt"`
	State            string     `json:"state"`
	CreatedAt        time.Time  `json:"createdAt"`
	EndedAt          *time.Time `json:"endedAt,omitempty"`
	RemainingSeconds int        `json:"remainingSeconds"`
}

func toFocusTimerDTO(f store.FocusTimer, now time.Time) focusTimerDTO {
	remaining := 0
	if f.State == "active" {
		if d := f.ExpectedEndAt.Sub(now); d > 0 {
			remaining = int(d.Seconds())
		}
	}
	return focusTimerDTO{
		ID:               f.ID,
		Label:            f.Label,
		DurationSeconds:  f.DurationSeconds,
		StartedAt:        f.StartedAt,
		ExpectedEndAt:    f.ExpectedEndAt,
		State:            f.State,
		CreatedAt:        f.CreatedAt,
		EndedAt:          f.EndedAt,
		RemainingSeconds: remaining,
	}
}

type agentDTO struct {
	AgentID      string    `json:"agentId"`
	Name         string    `json:"name"`
	Platform     string    `json:"platform"`
	Description  string    `json:"description,omitempty"`
	Capabilities []string  `json:"capabilities"`
	CreatedAt    time.Time `json:"createdAt"`
	LastSeenAt   time.Time `json:"lastSeenAt"`
}

func toAgentDTO(a store.Agent) agentDTO {
	dto := agentDTO{
		AgentID:      a.AgentID,
		Name:         a.Name,
		Platform:     a.Platform,
		Description:  a.Description,
		Capabilities: []string{},
		CreatedAt:    a.CreatedAt,
		LastSeenAt:   a.LastSeenAt,
	}
	if len(a.Capabilities) > 0 {
		var caps []string
		if err := json.Unmarshal(a.Capabilities, &caps); err == nil && caps != nil {
			dto.Capabilities = caps
		}
	}
	return dto
}

type messageDTO struct {
	ID        string          `json:"id"`
	FromAgent string          `json:"fromAgent"`
	ToAgent   string          `json:"toAgent"`
	Subject   string          `json:"subject,omitempty"`
	Body      string          `json:"body"`
	State     string          `json:"state"`
	CreatedAt time.Time       `json:"createdAt"`
	ReadAt    *time.Time      `json:"readAt,omitempty"`
	Metadata  json.RawMessage `json:"metadata,omitempty"`
}

func toMessageDTO(m store.Message) messageDTO {
	dto := messageDTO{
		ID:        m.ID,
		FromAgent: m.FromAgent,
		ToAgent:   m.ToAgent,
		Subject:   m.Subject,
		Body:      m.Body,
		State:     m.State,
		CreatedAt: m.CreatedAt,
		ReadAt:    m.ReadAt,
	}
	if len(m.Metadata) > 0 {
		dto.Metadata = json.RawMessage(m.Metadata)
	}
	return dto
}

type deviceDTO struct {
	DeviceID       string          `json:"deviceId"`
	Platform       string          `json:"platform"`
	FirstSeenAt    time.Time       `json:"firstSeenAt"`
	LastSeenAt     time.Time       `json:"lastSeenAt"`
	LastObservedAt time.Time       `json:"lastObservedAt"`
	Signal         json.RawMessage `json:"signal,omitempty"`
}

func toDeviceDTO(d store.Device) deviceDTO {
	dto := deviceDTO{
		DeviceID:       d.DeviceID,
		Platform:       d.Platform,
		FirstSeenAt:    d.FirstSeenAt,
		LastSeenAt:     d.LastSeenAt,
		LastObservedAt: d.LastObservedAt,
	}
	if len(d.LastPayload) > 0 {
		dto.Signal = json.RawMessage(d.LastPayload)
	}
	return dto
}
