package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/attention-gateway/server/internal/presence"
	"github.com/attention-gateway/server/internal/store"
)

// ---------------------------------------------------------------------------
// 主动状态
// ---------------------------------------------------------------------------

type setStateRequest struct {
	State            string     `json:"state"`
	Interruptibility *float64   `json:"interruptibility"`
	Note             string     `json:"note"`
	Until            *time.Time `json:"until"`
	Agent            string     `json:"agent"`
}

// handleSetState 主动设置用户状态（覆盖信号推断结果）。
func (s *Server) handleSetState(w http.ResponseWriter, r *http.Request) {
	var req setStateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	now := s.deps.Store.Now()
	state := presence.State(strings.ToLower(strings.TrimSpace(req.State)))
	if !state.Valid() {
		writeError(w, http.StatusBadRequest, "invalid_argument",
			"state must be one of deep_focus/working/idle/away/meeting/sleeping")
		return
	}
	intr := state.DefaultInterruptibility()
	if req.Interruptibility != nil {
		if *req.Interruptibility < 0 || *req.Interruptibility > 1 {
			writeError(w, http.StatusBadRequest, "invalid_argument",
				"interruptibility must be between 0 and 1")
			return
		}
		intr = *req.Interruptibility
	}
	var until *time.Time
	if req.Until != nil {
		u := req.Until.UTC()
		if !u.After(now) {
			writeError(w, http.StatusBadRequest, "invalid_argument", "until must be in the future")
			return
		}
		until = &u
	}
	by := strings.TrimSpace(req.Agent)
	if by == "" {
		by = "user"
	}
	exp, err := s.deps.Store.SetExplicitState(r.Context(), store.ExplicitState{
		Agent:            by,
		State:            string(state),
		Interruptibility: intr,
		Note:             strings.TrimSpace(req.Note),
		Until:            until,
		CreatedAt:        now,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	status, err := s.deps.Presence.Status(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"explicitState": toExplicitStateDTO(exp),
		"status":        status,
	})
}

// handleGetState 返回当前主动状态。
func (s *Server) handleGetState(w http.ResponseWriter, r *http.Request) {
	exp, err := s.deps.Store.ActiveExplicitState(r.Context(), s.deps.Store.Now())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, map[string]any{"active": false})
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"active":        true,
		"explicitState": toExplicitStateDTO(*exp),
	})
}

// handleClearState 清除主动状态，回到信号推断。
func (s *Server) handleClearState(w http.ResponseWriter, r *http.Request) {
	now := s.deps.Store.Now()
	n, err := s.deps.Store.ClearExplicitState(r.Context(), now)
	if err != nil {
		s.fail(w, err)
		return
	}
	status, err := s.deps.Presence.Status(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cleared": n, "status": status})
}

// ---------------------------------------------------------------------------
// 专注计时器
// ---------------------------------------------------------------------------

type startFocusRequest struct {
	Label           string     `json:"label"`
	DurationSeconds int        `json:"durationSeconds"`
	Until           *time.Time `json:"until"`
}

// handleStartFocus 开始专注计时器（会取消此前的计时器）。
func (s *Server) handleStartFocus(w http.ResponseWriter, r *http.Request) {
	var req startFocusRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	now := s.deps.Store.Now()
	duration := req.DurationSeconds
	if req.Until != nil {
		d := req.Until.Sub(now)
		if d <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_argument", "until must be in the future")
			return
		}
		duration = int(d.Seconds())
	} else if duration <= 0 {
		duration = 25 * 60
	}
	if duration <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_argument", "duration must be positive")
		return
	}
	if duration > 24*3600 {
		writeError(w, http.StatusBadRequest, "invalid_argument", "duration must not exceed 24 hours")
		return
	}
	label := strings.TrimSpace(req.Label)
	if label == "" {
		label = "专注"
	}
	f, err := s.deps.Store.StartFocusTimer(r.Context(), store.FocusTimer{
		Label:           label,
		DurationSeconds: duration,
		StartedAt:       now,
		CreatedAt:       now,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	status, err := s.deps.Presence.Status(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"focusTimer": toFocusTimerDTO(f, now),
		"status":     status,
	})
}

// handleGetFocus 返回当前专注计时器与最近的历史。
func (s *Server) handleGetFocus(w http.ResponseWriter, r *http.Request) {
	now := s.deps.Store.Now()
	var active *focusTimerDTO
	f, err := s.deps.Store.ActiveFocusTimer(r.Context(), now)
	if err == nil {
		dto := toFocusTimerDTO(*f, now)
		active = &dto
	} else if !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	timers, err := s.deps.Store.ListFocusTimers(r.Context(), 20)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]focusTimerDTO, 0, len(timers))
	for _, t := range timers {
		out = append(out, toFocusTimerDTO(t, now))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"active":     active,
		"timers":     out,
		"serverTime": now,
	})
}

// handleCancelFocus 取消指定计时器。
func (s *Server) handleCancelFocus(w http.ResponseWriter, r *http.Request) {
	now := s.deps.Store.Now()
	f, err := s.deps.Store.CancelFocusTimer(r.Context(), r.PathValue("id"), now)
	if err != nil {
		s.fail(w, err)
		return
	}
	status, err := s.deps.Presence.Status(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"focusTimer": toFocusTimerDTO(f, now),
		"status":     status,
	})
}

// handleCancelActiveFocus 取消当前计时器（没有则返回 cancelled=false）。
func (s *Server) handleCancelActiveFocus(w http.ResponseWriter, r *http.Request) {
	now := s.deps.Store.Now()
	f, err := s.deps.Store.ActiveFocusTimer(r.Context(), now)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, map[string]any{"cancelled": false})
			return
		}
		s.fail(w, err)
		return
	}
	cancelled, err := s.deps.Store.CancelFocusTimer(r.Context(), f.ID, now)
	if err != nil {
		s.fail(w, err)
		return
	}
	status, err := s.deps.Presence.Status(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"cancelled":  true,
		"focusTimer": toFocusTimerDTO(cancelled, now),
		"status":     status,
	})
}

// ---------------------------------------------------------------------------
// Agent 注册
// ---------------------------------------------------------------------------

type upsertAgentRequest struct {
	Name         string   `json:"name"`
	Platform     string   `json:"platform"`
	Description  string   `json:"description"`
	Capabilities []string `json:"capabilities"`
}

// handleUpsertAgent 注册或更新 Agent。
func (s *Server) handleUpsertAgent(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "invalid_argument", "agent id is required")
		return
	}
	var req upsertAgentRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	var caps []byte
	if len(req.Capabilities) > 0 {
		raw, err := json.Marshal(req.Capabilities)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_argument", "capabilities: "+err.Error())
			return
		}
		caps = raw
	}
	a, err := s.deps.Store.UpsertAgent(r.Context(), store.Agent{
		AgentID:      id,
		Name:         strings.TrimSpace(req.Name),
		Platform:     strings.TrimSpace(req.Platform),
		Description:  strings.TrimSpace(req.Description),
		Capabilities: caps,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent": toAgentDTO(a)})
}

// handleListAgents 列出所有 Agent。
func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := s.deps.Store.ListAgents(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]agentDTO, 0, len(agents))
	for _, a := range agents {
		out = append(out, toAgentDTO(a))
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": out, "count": len(out)})
}

// handleGetAgent 查询单个 Agent。
func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	a, err := s.deps.Store.GetAgent(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent": toAgentDTO(*a)})
}

// ---------------------------------------------------------------------------
// Mailbox
// ---------------------------------------------------------------------------

type createMessageRequest struct {
	FromAgent string         `json:"fromAgent"`
	ToAgent   string         `json:"toAgent"`
	Subject   string         `json:"subject"`
	Body      string         `json:"body"`
	Metadata  map[string]any `json:"metadata"`
}

// handleCreateMessage 投递一条 Mailbox 消息。
func (s *Server) handleCreateMessage(w http.ResponseWriter, r *http.Request) {
	var req createMessageRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	from := strings.TrimSpace(req.FromAgent)
	if from == "" {
		writeError(w, http.StatusBadRequest, "invalid_argument", "fromAgent is required")
		return
	}
	to := strings.TrimSpace(req.ToAgent)
	if to == "" {
		writeError(w, http.StatusBadRequest, "invalid_argument", "toAgent is required")
		return
	}
	if strings.TrimSpace(req.Body) == "" {
		writeError(w, http.StatusBadRequest, "invalid_argument", "body is required")
		return
	}
	var metadata []byte
	if len(req.Metadata) > 0 {
		raw, err := json.Marshal(req.Metadata)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_argument", "metadata: "+err.Error())
			return
		}
		if len(raw) > 64*1024 {
			writeError(w, http.StatusBadRequest, "invalid_argument", "metadata exceeds 65536 bytes")
			return
		}
		metadata = raw
	}
	m, err := s.deps.Store.CreateMessage(r.Context(), store.Message{
		FromAgent: from,
		ToAgent:   to,
		Subject:   strings.TrimSpace(req.Subject),
		Body:      strings.TrimSpace(req.Body),
		Metadata:  metadata,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Location", "/api/v1/messages/"+m.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"message": toMessageDTO(m)})
}

// handleListInbox 返回某个 Agent 的收件箱。
func (s *Server) handleListInbox(w http.ResponseWriter, r *http.Request) {
	agentID := strings.TrimSpace(r.URL.Query().Get("agentId"))
	if agentID == "" {
		writeError(w, http.StatusBadRequest, "invalid_argument", "agentId query parameter is required")
		return
	}
	unread := queryBool(r, "unread", false)
	limit := queryInt(r, "limit", 50, 200)
	msgs, err := s.deps.Store.ListInbox(r.Context(), agentID, unread, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]messageDTO, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, toMessageDTO(m))
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": out, "count": len(out)})
}

// handleAckMessage 标记消息已读。
func (s *Server) handleAckMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if strings.TrimSpace(id) == "" {
		writeError(w, http.StatusBadRequest, "invalid_argument", "message id is required")
		return
	}
	m, err := s.deps.Store.AckMessage(r.Context(), id, s.deps.Store.Now())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": toMessageDTO(m)})
}
