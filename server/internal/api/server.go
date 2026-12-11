package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/attention-gateway/server/internal/breakpoint"
	"github.com/attention-gateway/server/internal/notify"
	"github.com/attention-gateway/server/internal/presence"
	"github.com/attention-gateway/server/internal/store"
	"modernc.org/sqlite"
)

const (
	// Version 是 API 版本标识。
	Version = "0.1.0"
	// MaxBodyBytes 是请求体上限。
	MaxBodyBytes int64 = 2 << 20 // 2 MiB
)

// Deps 是 API 层依赖。全部必填，Token 不能为空。
type Deps struct {
	Store     *store.Store
	Presence  *presence.Service
	Notify    *notify.Service
	Scheduler *breakpoint.Scheduler
	Token     string
	Logger    *slog.Logger
}

// Server 实现 http.Handler。
type Server struct {
	deps    Deps
	token   string
	log     *slog.Logger
	handler http.Handler
}

// New 创建 API 服务。缺少依赖或 Token 为空时返回错误。
func New(d Deps) (*Server, error) {
	if strings.TrimSpace(d.Token) == "" {
		return nil, errors.New("api: bearer token is required; set AGW_TOKEN")
	}
	if d.Store == nil {
		return nil, errors.New("api: store is required")
	}
	if d.Presence == nil {
		return nil, errors.New("api: presence service is required")
	}
	if d.Notify == nil {
		return nil, errors.New("api: notify service is required")
	}
	if d.Scheduler == nil {
		return nil, errors.New("api: breakpoint scheduler is required")
	}
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{deps: d, token: strings.TrimSpace(d.Token), log: logger}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)

	mux.Handle("POST /api/v1/signals", s.auth(s.handleSignals))
	mux.Handle("GET /api/v1/status", s.auth(s.handleStatus))
	mux.Handle("GET /api/v1/breakpoint", s.auth(s.handleBreakpoint))
	mux.Handle("GET /api/v1/notifications/pending", s.auth(s.handlePending))
	mux.Handle("POST /api/v1/notifications/{id}/ack", s.auth(s.handleAck))

	mux.Handle("POST /api/v1/notifications", s.auth(s.handleCreateNotification))
	mux.Handle("GET /api/v1/notifications", s.auth(s.handleListNotifications))
	mux.Handle("GET /api/v1/notifications/{id}", s.auth(s.handleGetNotification))
	mux.Handle("PATCH /api/v1/notifications/{id}", s.auth(s.handlePatchNotification))
	mux.Handle("POST /api/v1/notifications/{id}/cancel", s.auth(s.handleCancelNotification))
	mux.Handle("DELETE /api/v1/notifications/{id}", s.auth(s.handleCancelNotification))

	mux.Handle("POST /api/v1/state", s.auth(s.handleSetState))
	mux.Handle("GET /api/v1/state", s.auth(s.handleGetState))
	mux.Handle("DELETE /api/v1/state", s.auth(s.handleClearState))

	mux.Handle("POST /api/v1/focus", s.auth(s.handleStartFocus))
	mux.Handle("GET /api/v1/focus", s.auth(s.handleGetFocus))
	mux.Handle("DELETE /api/v1/focus/{id}", s.auth(s.handleCancelFocus))
	mux.Handle("DELETE /api/v1/focus", s.auth(s.handleCancelActiveFocus))

	mux.Handle("GET /api/v1/agents", s.auth(s.handleListAgents))
	mux.Handle("PUT /api/v1/agents/{id}", s.auth(s.handleUpsertAgent))
	mux.Handle("GET /api/v1/agents/{id}", s.auth(s.handleGetAgent))

	mux.Handle("POST /api/v1/messages", s.auth(s.handleCreateMessage))
	mux.Handle("GET /api/v1/messages", s.auth(s.handleListInbox))
	mux.Handle("POST /api/v1/messages/{id}/ack", s.auth(s.handleAckMessage))

	mux.Handle("GET /api/v1/devices", s.auth(s.handleDevices))

	s.handler = s.recover(mux)
	return s, nil
}

// Handler 返回带认证与恢复中间件的 http.Handler。
func (s *Server) Handler() http.Handler { return s.handler }

// ServeHTTP 实现 http.Handler。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

func (s *Server) auth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		if header == "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="attention-gateway"`)
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing Authorization header")
			return
		}
		parts := strings.SplitN(header, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="attention-gateway"`)
			writeError(w, http.StatusUnauthorized, "unauthorized", "expected Authorization: Bearer <token>")
			return
		}
		provided := strings.TrimSpace(parts[1])
		if subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) != 1 {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid bearer token")
			return
		}
		next(w, r)
	})
}

func (s *Server) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("api panic", "panic", rec, "method", r.Method, "path", r.URL.Path)
				writeError(w, http.StatusInternalServerError, "internal", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"version": Version,
		"time":    s.deps.Store.Now(),
	})
}

// ---------------------------------------------------------------------------
// 响应与错误
// ---------------------------------------------------------------------------

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: message}})
}

// fail 把 service 层错误映射为 HTTP 状态码。
func (s *Server) fail(w http.ResponseWriter, err error) {
	var sqliteErr *sqlite.Error
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, notify.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error())
	case errors.Is(err, notify.ErrInvalidState):
		writeError(w, http.StatusConflict, "invalid_state", err.Error())
	case errors.Is(err, notify.ErrExpired):
		writeError(w, http.StatusGone, "expired", err.Error())
	case errors.As(err, &sqliteErr):
		// SQLite 故障是运维问题，不是调用方协议错误。机器码稳定，客户端据此给出
		// 检查磁盘/权限/重启网关的本地化指引；具体 SQLite 细节只写服务端日志。
		s.log.Error("api storage error", "err", err)
		writeError(w, http.StatusServiceUnavailable, "storage_unavailable", "gateway database is unavailable")
	default:
		s.log.Error("api internal error", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "internal server error")
	}
}

// decodeJSON 读取并解析 JSON 请求体，失败时已写好响应。
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, MaxBodyBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		switch {
		case errors.Is(err, io.EOF):
			writeError(w, http.StatusBadRequest, "invalid_argument", "request body is required")
		case errors.As(err, &maxErr):
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large",
				fmt.Sprintf("request body exceeds %d bytes", MaxBodyBytes))
		default:
			writeError(w, http.StatusBadRequest, "invalid_argument", "invalid JSON: "+err.Error())
		}
		return false
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid_argument", "request body must contain a single JSON value")
		return false
	}
	return true
}

func queryInt(r *http.Request, name string, def, max int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return def
	}
	var v int
	if _, err := fmt.Sscanf(raw, "%d", &v); err != nil || v <= 0 {
		return def
	}
	if max > 0 && v > max {
		return max
	}
	return v
}

func queryBool(r *http.Request, name string, def bool) bool {
	raw := strings.ToLower(strings.TrimSpace(r.URL.Query().Get(name)))
	switch raw {
	case "1", "true", "yes":
		return true
	case "0", "false", "no":
		return false
	}
	return def
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
