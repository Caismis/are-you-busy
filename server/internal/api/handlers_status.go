package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/attention-gateway/server/internal/store"
)

const (
	maxSignalsPerRequest = 500
	maxObservedSkew      = 5 * time.Minute
)

type signalRequest struct {
	DeviceID   string          `json:"deviceId"`
	Platform   string          `json:"platform"`
	ObservedAt *time.Time      `json:"observedAt"`
	Signals    json.RawMessage `json:"signals"`
}

// handleSignals 接收原始信号，支持单个对象或对象数组，返回 202。
func (s *Server) handleSignals(w http.ResponseWriter, r *http.Request) {
	limited := http.MaxBytesReader(w, r.Body, MaxBodyBytes)
	body, err := io.ReadAll(limited)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large",
				fmt.Sprintf("request body exceeds %d bytes", MaxBodyBytes))
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_argument", "read request body: "+err.Error())
		return
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_argument", "request body is required")
		return
	}

	var items []signalRequest
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &items); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_argument", "invalid JSON array: "+err.Error())
			return
		}
	} else {
		var one signalRequest
		if err := json.Unmarshal(trimmed, &one); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_argument", "invalid JSON: "+err.Error())
			return
		}
		items = []signalRequest{one}
	}
	if len(items) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_argument", "at least one signal is required")
		return
	}
	if len(items) > maxSignalsPerRequest {
		writeError(w, http.StatusBadRequest, "invalid_argument",
			fmt.Sprintf("too many signals: %d > %d", len(items), maxSignalsPerRequest))
		return
	}

	now := s.deps.Store.Now()
	records := make([]store.Signal, 0, len(items))
	devices := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for i, item := range items {
		deviceID := strings.TrimSpace(item.DeviceID)
		if deviceID == "" {
			writeError(w, http.StatusBadRequest, "invalid_argument",
				fmt.Sprintf("signals[%d]: deviceId is required", i))
			return
		}
		platform := strings.ToLower(strings.TrimSpace(item.Platform))
		if platform == "" {
			platform = "unknown"
		}
		var observed time.Time
		if item.ObservedAt != nil {
			observed = item.ObservedAt.UTC()
			if observed.After(now.Add(maxObservedSkew)) {
				writeError(w, http.StatusBadRequest, "invalid_argument",
					fmt.Sprintf("signals[%d]: observedAt is too far in the future", i))
				return
			}
		}
		payload := bytes.TrimSpace(item.Signals)
		if len(payload) == 0 || bytes.Equal(payload, []byte("null")) {
			payload = []byte("{}")
		}
		if payload[0] != '{' || !json.Valid(payload) {
			writeError(w, http.StatusBadRequest, "invalid_argument",
				fmt.Sprintf("signals[%d]: signals must be a JSON object", i))
			return
		}
		records = append(records, store.Signal{
			DeviceID:   deviceID,
			Platform:   platform,
			ObservedAt: observed,
			Payload:    payload,
		})
		if _, ok := seen[deviceID]; !ok {
			seen[deviceID] = struct{}{}
			devices = append(devices, deviceID)
		}
	}
	if err := s.deps.Store.RecordSignals(r.Context(), records); err != nil {
		s.fail(w, err)
		return
	}
	sort.Strings(devices)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"accepted":  len(records),
		"deviceIds": devices,
	})
}

// handleStatus 返回融合后的用户状态。GET 是安全/只读操作，不能因为查询而写状态历史。
func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	explanation, err := s.deps.Presence.ExplanationReadOnly(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	pending, err := s.deps.Notify.PendingCount(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	devices, err := s.deps.Store.ListDevices(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, statusResponse{
		UserStatus:           explanation.Status,
		ServerTime:           s.deps.Store.Now(),
		PendingNotifications: pending,
		DeviceCount:          len(devices),
		DeviceContributions:  explanation.DeviceContributions,
	})
}

// handleBreakpoint 返回当前投递窗口，供 WebUI 观察；不会领取或改动通知，也不会写 presence 快照。
func (s *Server) handleBreakpoint(w http.ResponseWriter, r *http.Request) {
	now := s.deps.Store.Now()
	res, err := s.deps.Scheduler.Preview(r.Context(), now)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":               res.Status,
		"window":               res.Window,
		"nextPollAfterSeconds": int(res.NextPollAfter.Seconds()),
		"serverTime":           now,
	})
}

// handleDevices 列出已上报过信号的设备。
func (s *Server) handleDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.deps.Store.ListDevices(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]deviceDTO, 0, len(devices))
	for _, d := range devices {
		out = append(out, toDeviceDTO(d))
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out, "count": len(out)})
}
