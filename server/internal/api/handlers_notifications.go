package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/attention-gateway/server/internal/notify"
	"github.com/attention-gateway/server/internal/store"
)

type createNotificationRequest struct {
	SourceAgent    string         `json:"sourceAgent"`
	Title          string         `json:"title"`
	Body           string         `json:"body"`
	Priority       string         `json:"priority"`
	DeliveryPolicy string         `json:"deliveryPolicy"`
	Category       string         `json:"category"`
	TargetDevice   string         `json:"targetDevice"`
	DeliverAfter   *time.Time     `json:"deliverAfter"`
	ExpiresAt      *time.Time     `json:"expiresAt"`
	Metadata       map[string]any `json:"metadata"`
}

// handleCreateNotification 创建一条通知。
func (s *Server) handleCreateNotification(w http.ResponseWriter, r *http.Request) {
	var req createNotificationRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	n, err := s.deps.Notify.Submit(r.Context(), notify.SubmitInput{
		SourceAgent:    req.SourceAgent,
		Title:          req.Title,
		Body:           req.Body,
		Priority:       req.Priority,
		DeliveryPolicy: req.DeliveryPolicy,
		Category:       req.Category,
		TargetDevice:   req.TargetDevice,
		DeliverAfter:   req.DeliverAfter,
		ExpiresAt:      req.ExpiresAt,
		Metadata:       req.Metadata,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Location", "/api/v1/notifications/"+n.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"notification": toNotificationDTO(n)})
}

// notificationListMaxLimit 是通知列表查询的硬上限。它必须随响应下发（maxLimit），
// 不能只在 server 内部生效：否则客户端翻到上限后，「加载更多」会变成永远没反应的
// 死按钮——和静默截断是同一类缺陷，只是换了个入口。
const notificationListMaxLimit = 500

// handleListNotifications 查询通知列表。
func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	deviceID := strings.TrimSpace(q.Get("deviceId"))
	if deviceID == "" {
		deviceID = strings.TrimSpace(q.Get("targetDevice"))
	}
	f := store.NotificationFilter{
		States:       splitCSV(q.Get("state")),
		Priorities:   splitCSV(q.Get("priority")),
		SourceAgent:  strings.TrimSpace(q.Get("sourceAgent")),
		TargetDevice: deviceID,
		Limit:        queryInt(r, "limit", 100, notificationListMaxLimit),
	}
	ns, err := s.deps.Notify.List(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	// total 与 count 语义不同：count 是本页条数（受 limit 截断），total 是同一
	// 筛选条件下的全量条数。客户端靠 total > count 判断「数据被截断」并提示，
	// 否则超过 limit 的通知在界面上静默消失。CountNotifications 忽略 Limit，
	// 与列表的 WHERE 完全同源，不会出现两处筛选口径漂移。
	total, err := s.deps.Notify.Count(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := toNotificationDTOs(ns)
	writeJSON(w, http.StatusOK, map[string]any{"notifications": out, "count": len(out), "total": total, "maxLimit": notificationListMaxLimit})
}

// handleGetNotification 查询单条通知。
func (s *Server) handleGetNotification(w http.ResponseWriter, r *http.Request) {
	n, err := s.deps.Notify.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notification": toNotificationDTO(n)})
}

type patchNotificationRequest struct {
	Title          *string         `json:"title"`
	Body           *string         `json:"body"`
	Priority       *string         `json:"priority"`
	DeliveryPolicy *string         `json:"deliveryPolicy"`
	Category       *string         `json:"category"`
	TargetDevice   *string         `json:"targetDevice"`
	DeliverAfter   json.RawMessage `json:"deliverAfter"`
	ExpiresAt      json.RawMessage `json:"expiresAt"`
	Metadata       json.RawMessage `json:"metadata"`
}

// handlePatchNotification 修改待投递通知的内容。
func (s *Server) handlePatchNotification(w http.ResponseWriter, r *http.Request) {
	var req patchNotificationRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	n, err := s.deps.Notify.Update(r.Context(), id, func(n *store.Notification) error {
		if req.Title != nil {
			n.Title = *req.Title
		}
		if req.Body != nil {
			n.Body = *req.Body
		}
		if req.Priority != nil {
			n.Priority = strings.ToLower(strings.TrimSpace(*req.Priority))
		}
		if req.DeliveryPolicy != nil {
			n.DeliveryPolicy = strings.ToLower(strings.TrimSpace(*req.DeliveryPolicy))
		}
		if req.Category != nil {
			n.Category = *req.Category
		}
		if req.TargetDevice != nil {
			n.TargetDevice = *req.TargetDevice
		}
		t, err := parseOptionalTime(req.DeliverAfter)
		if err != nil {
			return fmt.Errorf("%w: deliverAfter: %v", notify.ErrInvalid, err)
		}
		if len(req.DeliverAfter) > 0 {
			n.DeliverAfter = t
		}
		t, err = parseOptionalTime(req.ExpiresAt)
		if err != nil {
			return fmt.Errorf("%w: expiresAt: %v", notify.ErrInvalid, err)
		}
		if len(req.ExpiresAt) > 0 {
			n.ExpiresAt = t
		}
		if len(req.Metadata) > 0 {
			raw := bytes.TrimSpace(req.Metadata)
			if bytes.Equal(raw, []byte("null")) {
				n.Metadata = nil
			} else {
				if len(raw) > 64*1024 {
					return fmt.Errorf("%w: metadata exceeds 65536 bytes", notify.ErrInvalid)
				}
				if len(raw) == 0 || raw[0] != '{' || !json.Valid(raw) {
					return fmt.Errorf("%w: metadata must be a JSON object", notify.ErrInvalid)
				}
				n.Metadata = raw
			}
		}
		return nil
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notification": toNotificationDTO(n)})
}

// parseOptionalTime 解析可选的 RFC3339 时间；null/空返回 nil。
func parseOptionalTime(raw json.RawMessage) (*time.Time, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var t time.Time
	if err := json.Unmarshal(trimmed, &t); err != nil {
		return nil, err
	}
	u := t.UTC()
	return &u, nil
}

// handleCancelNotification 取消通知。
func (s *Server) handleCancelNotification(w http.ResponseWriter, r *http.Request) {
	n, err := s.deps.Notify.Cancel(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notification": toNotificationDTO(n)})
}

type ackRequest struct {
	State string `json:"state"`
	Error string `json:"error"`
}

// handleAck 上报投递结果，推进通知状态机。
func (s *Server) handleAck(w http.ResponseWriter, r *http.Request) {
	var req ackRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	n, err := s.deps.Notify.Ack(r.Context(), r.PathValue("id"), notify.AckInput{
		State: req.State,
		Error: req.Error,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notification": toNotificationDTO(n)})
}

// handlePending 拉取该设备当前可投递的通知（按 breakpoint 门控）。
func (s *Server) handlePending(w http.ResponseWriter, r *http.Request) {
	deviceID := strings.TrimSpace(r.URL.Query().Get("deviceId"))
	if deviceID == "" {
		writeError(w, http.StatusBadRequest, "invalid_argument", "deviceId query parameter is required")
		return
	}
	limit := queryInt(r, "limit", 20, 100)
	// 租约感知封顶：客户端逐条展示通知，每条约占 displayDwell 秒。租约从领取
	// 那一刻起算（delivered_at），一轮领太多时排在后面的条目还没弹出租约就到期，
	// 被恢复任务回收重投、空耗 attempts。安全窗口取租约的 3/4（120s 租约即 90s），
	// 余量吸收 Show 耗时、网络抖动和调度延迟。未上报 dwell 的旧客户端不受限。
	if dwell := queryInt(r, "displayDwellSeconds", 0, 3600); dwell > 0 {
		lease := notify.DeliveryConfirmationTimeout()
		safeWindow := int(lease.Seconds() * 3 / 4)
		if cap := safeWindow / dwell; cap < 1 {
			limit = 1
		} else if cap < limit {
			limit = cap
		}
	}
	res, err := s.deps.Scheduler.Pull(r.Context(), deviceID, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pullResponse{
		Notifications:        toNotificationDTOs(res.Notifications),
		Status:               res.Status,
		Window:               res.Window,
		NextPollAfterSeconds: int(res.NextPollAfter.Seconds()),
		ServerTime:           s.deps.Store.Now(),
	})
}
