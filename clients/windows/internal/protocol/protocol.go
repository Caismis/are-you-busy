// Package protocol 定义 Windows 客户端与 server 之间的线协议（wire format）。
//
// 契约来源：docs/ARCHITECTURE.md「核心数据模型 / 通信协议」。
// 本包只负责序列化与反序列化，不做任何忙碌判断——判断统一在 server 侧。
package protocol

import (
	"encoding/json"
	"fmt"
	"time"
)

// 平台标识，与 ARCHITECTURE.md 的 RawSignal.platform 取值一致。
const PlatformWindows = "windows"

// 通知优先级，与 server store.Priority* 常量一致。
const (
	PriorityUrgent = "urgent"
	PriorityHigh   = "high"
	PriorityNormal = "normal"
	PriorityLow    = "low"
)

// 通知投递结果的 ACK 值。
//
// delivered / read / dismissed 是 server lifecycle state；failed 只是 ACK 输入，
// 不会作为通知状态落库。server 收到 failed 后把通知退回 queued 重试
// （超过最大尝试次数才进入 expired）。用于「弹窗失败」——比直接 ack delivered 更不容易丢通知。
const (
	AckStateDelivered = "delivered"
	AckStateRead      = "read"
	AckStateDismissed = "dismissed"
	AckStateFailed    = "failed"
)

// Signal 是一次原始信号上报，对应 POST /api/v1/signals 的请求体。
//
// 字段名严格按 ARCHITECTURE.md 的示例（camelCase）。
type Signal struct {
	DeviceID   string        `json:"deviceId"`
	Platform   string        `json:"platform"`
	ObservedAt time.Time     `json:"observedAt"`
	Signals    SignalPayload `json:"signals"`
}

// SignalPayload 是客户端观测到的原始信号。
//
// 客户端只上报事实，不做「忙 / 不忙」判断；foregroundCategory 只做进程名粗分类。
type SignalPayload struct {
	// ScreenLocked 表示 Windows 会话是否处于锁屏状态。
	ScreenLocked bool `json:"screenLocked"`
	// Fullscreen 表示前台窗口是否全屏（含演示模式 / D3D 独占全屏）。
	Fullscreen bool `json:"fullscreen"`
	// IdleSeconds 是距最后一次键鼠输入经过的秒数（GetLastInputInfo）。
	IdleSeconds int `json:"idleSeconds"`
	// InputActive 表示采样时刻附近是否有键鼠输入（IdleSeconds 小于阈值）。
	InputActive bool `json:"inputActive"`
	// ForegroundApp 是前台窗口的可执行文件名（如 Code.exe）。锁屏时为空。
	ForegroundApp string `json:"foregroundApp"`
	// ForegroundCategory 是进程名粗分类：work / communication / entertainment / other。
	ForegroundCategory string `json:"foregroundCategory"`
	// MicInUse / CameraInUse 表示系统麦克风 / 摄像头是否被占用（用于判断是否在开会）。
	MicInUse    bool `json:"micInUse"`
	CameraInUse bool `json:"cameraInUse"`
}

// NewSignal 构造一条上报记录，把时间统一成 UTC。
func NewSignal(deviceID string, payload SignalPayload, observedAt time.Time) Signal {
	return Signal{
		DeviceID:   deviceID,
		Platform:   PlatformWindows,
		ObservedAt: observedAt.UTC(),
		Signals:    payload,
	}
}

// DeviceContribution 是 server presence 引擎对一台设备参与当前判断的解释。
// Reason/State 保持 string：server 新增取值时旧客户端应原样展示/忽略，而不是反序列化失败。
type DeviceContribution struct {
	DeviceID           string    `json:"deviceId"`
	ObservedAt         time.Time `json:"observedAt"`
	Weight             float64   `json:"weight"`
	InferredState      string    `json:"inferredState"`
	ContributionReason string    `json:"contributionReason"`
}

// GatewayStatus 是 GET /api/v1/status 中 Windows 客户端关心的部分。
// HasDeviceContributions 区分「旧 server 没有该字段」和「新 server 明确返回空数组」。
type GatewayStatus struct {
	DeviceCount            int
	ComputedAt             time.Time
	ServerTime             time.Time
	DeviceContributions    []DeviceContribution
	HasDeviceContributions bool
}

// ContributionFor 找当前设备的贡献解释。server 每台设备最多一条；重复时取第一条。
func (s GatewayStatus) ContributionFor(deviceID string) (DeviceContribution, bool) {
	for _, c := range s.DeviceContributions {
		if c.DeviceID == deviceID {
			return c, true
		}
	}
	return DeviceContribution{}, false
}

// DecodeGatewayStatus 解码 /api/v1/status。未知字段忽略，deviceContributions 缺失时按旧 server 处理。
func DecodeGatewayStatus(data []byte) (GatewayStatus, error) {
	var raw struct {
		DeviceCount         int             `json:"deviceCount"`
		ComputedAt          time.Time       `json:"computedAt"`
		ServerTime          time.Time       `json:"serverTime"`
		DeviceContributions json.RawMessage `json:"deviceContributions"`
	}
	if err := json.Unmarshal(trimSpace(data), &raw); err != nil {
		return GatewayStatus{}, fmt.Errorf("protocol: decode gateway status: %w", err)
	}
	out := GatewayStatus{
		DeviceCount: raw.DeviceCount,
		ComputedAt:  raw.ComputedAt,
		ServerTime:  raw.ServerTime,
	}
	if len(raw.DeviceContributions) > 0 && string(raw.DeviceContributions) != "null" {
		out.HasDeviceContributions = true
		if err := json.Unmarshal(raw.DeviceContributions, &out.DeviceContributions); err != nil {
			return GatewayStatus{}, fmt.Errorf("protocol: decode device contributions: %w", err)
		}
	}
	return out, nil
}

// Notification 是 server 待投递的通知，对应 GET /api/v1/notifications/pending 的列表元素。
//
// 只保留客户端弹窗和 ack 需要的字段；未知字段忽略。
type Notification struct {
	ID             string     `json:"id"`
	SourceAgent    string     `json:"sourceAgent"`
	Title          string     `json:"title"`
	Body           string     `json:"body"`
	Priority       string     `json:"priority"`
	DeliveryPolicy string     `json:"deliveryPolicy"`
	Category       string     `json:"category"`
	State          string     `json:"state"`
	CreatedAt      time.Time  `json:"createdAt"`
	ExpiresAt      *time.Time `json:"expiresAt"`
}

// PendingResult 是 GET /api/v1/notifications/pending 的解码结果。
//
// server 的真实响应（server/internal/api/pullResponse）：
//
//	{"notifications":[...], "status":{...}, "window":{...},
//	 "nextPollAfterSeconds":30, "serverTime":"..."}
//
// 其中 nextPollAfterSeconds 是 breakpoint 调度器建议的下次拉取间隔：
// 没到合适的通知窗口时它会给出较大的值，客户端应该尊重它，别一直打 server。
type PendingResult struct {
	Notifications []Notification
	NextPollAfter time.Duration
}

// DecodePending 解析 pending 接口的响应。
//
// 已按 server 的 pullResponse 对齐；同时保留对纯数组、{"data":[...]}、
// 单个通知对象的兼容，避免 server 后续调整包装时客户端直接坏掉。
func DecodePending(data []byte) (PendingResult, error) {
	var out PendingResult
	trimmed := trimSpace(data)
	if len(trimmed) == 0 {
		return out, nil
	}
	switch trimmed[0] {
	case '[':
		var list []Notification
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return out, fmt.Errorf("protocol: decode pending array: %w", err)
		}
		out.Notifications = list
		return out, nil
	case '{':
		var wrapper struct {
			Notifications        []Notification `json:"notifications"`
			Data                 []Notification `json:"data"`
			NextPollAfterSeconds int            `json:"nextPollAfterSeconds"`
		}
		if err := json.Unmarshal(trimmed, &wrapper); err != nil {
			return out, fmt.Errorf("protocol: decode pending object: %w", err)
		}
		out.NextPollAfter = time.Duration(wrapper.NextPollAfterSeconds) * time.Second
		switch {
		case wrapper.Notifications != nil:
			out.Notifications = wrapper.Notifications
			return out, nil
		case wrapper.Data != nil:
			out.Notifications = wrapper.Data
			return out, nil
		}
		// 可能是直接返回单个通知对象。
		var single Notification
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return out, fmt.Errorf("protocol: decode pending single: %w", err)
		}
		if single.ID != "" {
			out.Notifications = []Notification{single}
		}
		return out, nil
	default:
		return out, fmt.Errorf("protocol: decode pending: unexpected payload %q", snippet(trimmed))
	}
}

// AckRequest 是 POST /api/v1/notifications/{id}/ack 的请求体。
//
// 已与 server 的 ackRequest 对齐：server 只消费 state 与 error；其他客户端可能额外携带
// 本地重传所需的冗余字段，server 会忽略它们。Windows 端只需要这两个字段。
type AckRequest struct {
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// NewAck 构造 ack 请求。
func NewAck(state, errMsg string) AckRequest {
	return AckRequest{State: state, Error: errMsg}
}

// DisplayText 返回弹窗使用的标题与正文，空标题时退化为来源 Agent 名。
func (n Notification) DisplayText() (title, body string) {
	title = n.Title
	if title == "" {
		title = n.SourceAgent
	}
	if title == "" {
		title = "注意力网关通知"
	}
	body = n.Body
	if body == "" {
		body = "来自 " + n.SourceAgent + " 的通知"
	}
	return title, body
}

func trimSpace(b []byte) []byte {
	start := 0
	for start < len(b) && (b[start] == ' ' || b[start] == '\n' || b[start] == '\r' || b[start] == '\t') {
		start++
	}
	end := len(b)
	for end > start && (b[end-1] == ' ' || b[end-1] == '\n' || b[end-1] == '\r' || b[end-1] == '\t') {
		end--
	}
	return b[start:end]
}

func snippet(b []byte) string {
	const max = 32
	if len(b) > max {
		return string(b[:max]) + "..."
	}
	return string(b)
}
