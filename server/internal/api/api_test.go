package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/attention-gateway/server/internal/breakpoint"
	"github.com/attention-gateway/server/internal/notify"
	"github.com/attention-gateway/server/internal/presence"
	"github.com/attention-gateway/server/internal/store"
)

const testToken = "test-token-abc123"

var baseTime = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

type apiHarness struct {
	t   *testing.T
	ts  *httptest.Server
	srv *Server
	st  *store.Store

	mu  sync.Mutex
	now time.Time
}

func newAPIHarness(t *testing.T) *apiHarness {
	t.Helper()
	st, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	h := &apiHarness{t: t, st: st, now: baseTime}
	clock := func() time.Time {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.now
	}
	st.SetClock(clock)

	pcfg := presence.DefaultConfig()
	pcfg.Location = time.UTC
	ps := presence.NewService(&presence.StoreSource{St: st}, pcfg).
		WithSink(presence.StoreSink{St: st}).
		WithClock(clock)
	ns := notify.New(st).WithClock(clock)
	bcfg := breakpoint.DefaultConfig()
	bcfg.PollInterval = 15 * time.Second
	sch := breakpoint.New(st, ps, ns, bcfg).WithClock(clock)

	srv, err := New(Deps{Store: st, Presence: ps, Notify: ns, Scheduler: sch, Token: testToken})
	if err != nil {
		t.Fatal(err)
	}
	h.srv = srv
	h.ts = httptest.NewServer(srv.Handler())
	t.Cleanup(h.ts.Close)
	return h
}

func (h *apiHarness) advance(d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now = h.now.Add(d)
}

func (h *apiHarness) countStatusSnapshots() int {
	h.t.Helper()
	var n int
	if err := h.st.DB().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM status_snapshots`).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *apiHarness) call(method, path string, body any) (int, map[string]any) {
	h.t.Helper()
	status, raw := h.rawCall(method, path, body, h.token())
	var m map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &m); err != nil {
			h.t.Fatalf("%s %s: invalid JSON response %q: %v", method, path, raw, err)
		}
	}
	return status, m
}

func (h *apiHarness) token() string { return testToken }

func (h *apiHarness) rawCall(method, path string, body any, token string) (int, []byte) {
	h.t.Helper()
	var reader io.Reader
	switch b := body.(type) {
	case nil:
		reader = nil
	case []byte:
		reader = bytes.NewReader(b)
	case string:
		reader = bytes.NewReader([]byte(b))
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			h.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, h.ts.URL+path, reader)
	if err != nil {
		h.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := h.ts.Client().Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		h.t.Fatal(err)
	}
	return resp.StatusCode, raw
}

func (h *apiHarness) recordSignals(payload any) {
	h.t.Helper()
	code, body := h.call(http.MethodPost, "/api/v1/signals", payload)
	if code != http.StatusAccepted {
		h.t.Fatalf("record signals: %d %v", code, body)
	}
}

func obj(m map[string]any, key string) map[string]any {
	v, _ := m[key].(map[string]any)
	return v
}

func str(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return v
}

func num(m map[string]any, key string) float64 {
	v, _ := m[key].(float64)
	return v
}

func list(t *testing.T, m map[string]any, key string) []any {
	t.Helper()
	v, ok := m[key].([]any)
	if !ok {
		t.Fatalf("key %q is not a list: %v", key, m[key])
	}
	return v
}

const (
	workingSignalJSON = `{"screenLocked":false,"fullscreen":false,"idleSeconds":2,"inputActive":true,"foregroundApp":"Code.exe","foregroundCategory":"work"}`
	focusSignalJSON   = `{"screenLocked":false,"fullscreen":true,"idleSeconds":1,"inputActive":true,"foregroundApp":"Code.exe","foregroundCategory":"work"}`
	idleSignalJSON    = `{"screenLocked":false,"fullscreen":false,"idleSeconds":200,"inputActive":false,"foregroundApp":"Code.exe","foregroundCategory":"work"}`
)

func TestHealthAndAuth(t *testing.T) {
	h := newAPIHarness(t)

	code, body := h.call(http.MethodGet, "/healthz", nil)
	if code != http.StatusOK || body["ok"] != true {
		t.Fatalf("healthz = %d %v", code, body)
	}

	req, _ := http.NewRequest(http.MethodGet, h.ts.URL+"/api/v1/status", nil)
	resp, err := h.ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no token = %d, want 401", resp.StatusCode)
	}

	code, body = h.rawCodeBody(http.MethodGet, "/api/v1/status", "wrong-token")
	if code != http.StatusUnauthorized {
		t.Errorf("wrong token = %d, want 401", code)
	}
	if obj(body, "error") == nil {
		t.Errorf("error body = %v", body)
	}

	// Basic token 也不行。
	req, _ = http.NewRequest(http.MethodGet, h.ts.URL+"/api/v1/status", nil)
	req.Header.Set("Authorization", "Basic abc")
	resp, err = h.ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("basic scheme = %d, want 401", resp.StatusCode)
	}
}

func TestSQLiteErrorUsesStorageUnavailableEnvelope(t *testing.T) {
	h := newAPIHarness(t)
	_, dbErr := h.st.DB().ExecContext(context.Background(), `SELECT * FROM definitely_missing_table`)
	if dbErr == nil {
		t.Fatal("fixture did not produce a SQLite error")
	}

	rec := httptest.NewRecorder()
	h.srv.fail(rec, fmt.Errorf("status query: %w", dbErr))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if got := obj(body, "error")["code"]; got != "storage_unavailable" {
		t.Fatalf("error.code = %v, want storage_unavailable; body=%v", got, body)
	}
	if obj(body, "error")["message"] == dbErr.Error() {
		t.Fatalf("raw sqlite error leaked to API response: %v", body)
	}
}

func (h *apiHarness) rawCodeBody(method, path, token string) (int, map[string]any) {
	h.t.Helper()
	status, raw := h.rawCall(method, path, nil, token)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return status, m
}

func TestSignalsAndStatus(t *testing.T) {
	h := newAPIHarness(t)

	h.recordSignals(map[string]any{
		"deviceId":   "win-1",
		"platform":   "windows",
		"observedAt": baseTime.Add(-5 * time.Second),
		"signals":    json.RawMessage(focusSignalJSON),
	})

	code, body := h.call(http.MethodGet, "/api/v1/status", nil)
	if code != http.StatusOK {
		t.Fatalf("status = %d %v", code, body)
	}
	if got := str(body, "state"); got != "deep_focus" {
		t.Errorf("state = %q, want deep_focus", got)
	}
	if got := str(body, "source"); got != "inferred" {
		t.Errorf("source = %q", got)
	}
	if num(body, "interruptibility") > 0.15 {
		t.Errorf("interruptibility = %v", num(body, "interruptibility"))
	}
	if num(body, "confidence") <= 0.5 {
		t.Errorf("confidence = %v", num(body, "confidence"))
	}
	if str(body, "validUntil") == "" || str(body, "serverTime") == "" {
		t.Errorf("time fields missing: %v", body)
	}
	if body["estimatedFreeAt"] == nil {
		t.Errorf("estimatedFreeAt = nil, want estimate")
	}
	if len(list(t, body, "reasons")) == 0 {
		t.Errorf("reasons empty")
	}
	if got := num(body, "pendingNotifications"); got != 0 {
		t.Errorf("pendingNotifications = %v", got)
	}
	contributions := list(t, body, "deviceContributions")
	if len(contributions) != 1 {
		t.Fatalf("deviceContributions = %v, want one device", contributions)
	}
	contrib, _ := contributions[0].(map[string]any)
	if str(contrib, "deviceId") != "win-1" || str(contrib, "inferredState") != "deep_focus" ||
		str(contrib, "contributionReason") != "focus_override" {
		t.Errorf("device contribution identity/role = %v", contrib)
	}
	if num(contrib, "weight") != 1 {
		t.Errorf("fresh device weight = %v, want 1", num(contrib, "weight"))
	}
	if str(contrib, "observedAt") == "" {
		t.Errorf("device contribution missing observedAt: %v", contrib)
	}

	// 批量数组。
	code, body = h.call(http.MethodPost, "/api/v1/signals", []map[string]any{
		{"deviceId": "win-1", "platform": "windows", "signals": json.RawMessage(workingSignalJSON)},
		{"deviceId": "android-1", "platform": "android",
			"signals": json.RawMessage(`{"screenLocked":false,"idleSeconds":1,"foregroundCategory":"other"}`)},
	})
	if code != http.StatusAccepted || num(body, "accepted") != 2 {
		t.Fatalf("batch = %d %v", code, body)
	}

	code, body = h.call(http.MethodGet, "/api/v1/devices", nil)
	if code != http.StatusOK || num(body, "count") != 2 {
		t.Fatalf("devices = %d %v", code, body)
	}
}

func TestSignalValidation(t *testing.T) {
	h := newAPIHarness(t)
	cases := []any{
		`{"platform":"windows","signals":{}}`,                                   // 缺 deviceId
		`{"deviceId":"win-1","signals":[]}`,                                     // signals 不是对象
		`{"deviceId":"win-1","signals":{}} trailing`,                            // 非法 JSON
		`{"deviceId":"win-1","observedAt":"2030-01-01T00:00:00Z","signals":{}}`, // 未来太远
		`[]`, // 空数组
	}
	for i, body := range cases {
		code, resp := h.call(http.MethodPost, "/api/v1/signals", body)
		if code != http.StatusBadRequest {
			t.Errorf("case %d: code = %d, want 400 (%v)", i, code, resp)
		}
		if obj(resp, "error") == nil {
			t.Errorf("case %d: missing error body: %v", i, resp)
		}
	}
}

func TestSignalRequestBoundaries(t *testing.T) {
	h := newAPIHarness(t)

	signalArray := func(n int) string {
		var b strings.Builder
		b.WriteByte('[')
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, `{"deviceId":"win-%d","signals":{}}`, i)
		}
		b.WriteByte(']')
		return b.String()
	}

	code, body := h.call(http.MethodPost, "/api/v1/signals", signalArray(maxSignalsPerRequest))
	if code != http.StatusAccepted || num(body, "accepted") != maxSignalsPerRequest {
		t.Fatalf("exactly %d signals = %d %v, want 202", maxSignalsPerRequest, code, body)
	}

	code, body = h.call(http.MethodPost, "/api/v1/signals", signalArray(maxSignalsPerRequest+1))
	if code != http.StatusBadRequest {
		t.Fatalf("%d signals = %d %v, want 400", maxSignalsPerRequest+1, code, body)
	}

	edge := baseTime.Add(maxObservedSkew).UTC().Format(time.RFC3339)
	code, body = h.call(http.MethodPost, "/api/v1/signals", fmt.Sprintf(
		`{"deviceId":"win-edge","platform":"windows","observedAt":%q,"signals":{}}`, edge))
	if code != http.StatusAccepted {
		t.Fatalf("observedAt exactly at skew boundary = %d %v, want 202", code, body)
	}

	code, body = h.call(http.MethodPost, "/api/v1/signals", strings.Repeat(" ", int(MaxBodyBytes)+1))
	if code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize body = %d %v, want 413", code, body)
	}
	if got := obj(body, "error")["code"]; got != "body_too_large" {
		t.Fatalf("oversize error code = %v, want body_too_large", got)
	}
}

func TestBreakpointPreviewDoesNotClaimNotifications(t *testing.T) {
	h := newAPIHarness(t)

	code, body := h.call(http.MethodPost, "/api/v1/notifications", map[string]any{
		"sourceAgent": "grok", "title": "不要偷跑", "priority": "normal",
	})
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, body)
	}
	id := obj(body, "notification")["id"].(string)

	code, body = h.call(http.MethodGet, "/api/v1/breakpoint", nil)
	if code != http.StatusOK {
		t.Fatalf("breakpoint = %d %v", code, body)
	}
	if obj(body, "window") == nil || obj(body, "status") == nil {
		t.Fatalf("breakpoint missing window/status: %v", body)
	}

	code, body = h.call(http.MethodGet, "/api/v1/notifications/"+id, nil)
	if code != http.StatusOK {
		t.Fatalf("get = %d %v", code, body)
	}
	if got := obj(body, "notification")["state"]; got != "queued" {
		t.Errorf("state after preview = %v, want queued", got)
	}
}

func TestPendingDeliversAtBreakpoint(t *testing.T) {
	h := newAPIHarness(t)
	h.recordSignals(map[string]any{
		"deviceId": "win-1", "platform": "windows",
		"observedAt": baseTime.Add(-5 * time.Second),
		"signals":    json.RawMessage(idleSignalJSON),
	})

	code, body := h.call(http.MethodPost, "/api/v1/notifications", map[string]any{
		"sourceAgent": "grok", "title": "任务完成", "body": "报告已生成",
		"priority": "normal",
	})
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, body)
	}
	notification := obj(body, "notification")
	id, _ := notification["id"].(string)
	if id == "" {
		t.Fatal("missing notification id")
	}

	code, body = h.call(http.MethodGet, "/api/v1/notifications/pending?deviceId=win-1", nil)
	if code != http.StatusOK {
		t.Fatalf("pending = %d %v", code, body)
	}
	notifications := list(t, body, "notifications")
	if len(notifications) != 1 {
		t.Fatalf("notifications = %v, want 1", notifications)
	}
	first := notifications[0].(map[string]any)
	if first["id"] != id || first["state"] != "delivered" {
		t.Errorf("notification = %v", first)
	}
	window := obj(body, "window")
	if window["open"] != true {
		t.Errorf("window = %v, want open", window)
	}
	if num(body, "nextPollAfterSeconds") <= 0 {
		t.Errorf("nextPollAfterSeconds = %v", num(body, "nextPollAfterSeconds"))
	}
	status := obj(body, "status")
	if status["state"] != "working" {
		t.Errorf("status = %v", status)
	}

	// 第二次拉取应该为空（已领走）。
	code, body = h.call(http.MethodGet, "/api/v1/notifications/pending?deviceId=win-1", nil)
	if code != http.StatusOK || len(list(t, body, "notifications")) != 0 {
		t.Fatalf("second pending = %d %v", code, body)
	}

	// ack read。
	code, body = h.call(http.MethodPost, "/api/v1/notifications/"+id+"/ack", map[string]any{"state": "read"})
	if code != http.StatusOK {
		t.Fatalf("ack = %d %v", code, body)
	}
	if got := obj(body, "notification")["state"]; got != "read" {
		t.Errorf("acked state = %v", got)
	}

	// 错误 body 的 ack。
	code, body = h.call(http.MethodPost, "/api/v1/notifications/"+id+"/ack", map[string]any{"state": "nonsense"})
	if code != http.StatusBadRequest {
		t.Errorf("bad ack = %d %v", code, body)
	}
	code, body = h.call(http.MethodPost, "/api/v1/notifications/"+id+"/ack", map[string]any{})
	if code != http.StatusBadRequest {
		t.Errorf("missing ack state = %d %v, want 400", code, body)
	}
}

func TestBreakpointPreviewIsPureReadOnly(t *testing.T) {
	h := newAPIHarness(t)

	code, body := h.call(http.MethodPost, "/api/v1/notifications", map[string]any{
		"sourceAgent": "grok", "title": "需要审批", "priority": "urgent", "deliveryPolicy": "immediate",
	})
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, body)
	}
	id := obj(body, "notification")["id"].(string)

	beforeSnapshots := h.countStatusSnapshots()
	for i := 0; i < 2; i++ {
		code, body = h.call(http.MethodGet, "/api/v1/breakpoint", nil)
		if code != http.StatusOK {
			t.Fatalf("breakpoint = %d %v", code, body)
		}
	}
	if after := h.countStatusSnapshots(); after != beforeSnapshots {
		t.Fatalf("breakpoint wrote status snapshots: %d -> %d", beforeSnapshots, after)
	}

	n, err := h.st.GetNotification(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if n.State != store.NotificationQueued || n.Attempts != 0 || n.DeliveredAt != nil || n.DeliveryConfirmedAt != nil {
		t.Fatalf("breakpoint mutated notification: %+v", n)
	}
}

func TestWebUIInitialLoadIsReadOnly(t *testing.T) {
	h := newAPIHarness(t)

	code, body := h.call(http.MethodPost, "/api/v1/notifications", map[string]any{
		"sourceAgent": "grok", "title": "需要审批", "priority": "urgent", "deliveryPolicy": "immediate",
	})
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, body)
	}
	id := obj(body, "notification")["id"].(string)

	// 与 webui/assets/app.js 的 loadAll 首屏请求保持一致。这里故意用一条 urgent+immediate
	// 通知做夹具：只要 WebUI 误调用 pending，它就会立刻变成 delivered。
	beforeSnapshots := h.countStatusSnapshots()
	for _, path := range []string{
		"/api/v1/status",
		"/api/v1/breakpoint",
		"/api/v1/notifications?limit=50",
		"/api/v1/devices",
		"/api/v1/agents",
		"/api/v1/focus",
		"/api/v1/state",
	} {
		code, body = h.call(http.MethodGet, path, nil)
		if code != http.StatusOK {
			t.Fatalf("GET %s = %d %v", path, code, body)
		}
		if path == "/api/v1/status" {
			contributions, ok := body["deviceContributions"].([]any)
			if !ok || len(contributions) != 0 {
				t.Fatalf("status without signals deviceContributions = %#v, want explicit empty array", body["deviceContributions"])
			}
		}
	}
	if after := h.countStatusSnapshots(); after != beforeSnapshots {
		t.Fatalf("WebUI initial load wrote status snapshots: %d -> %d", beforeSnapshots, after)
	}

	n, err := h.st.GetNotification(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if n.State != store.NotificationQueued || n.Attempts != 0 || n.DeliveredAt != nil || n.DeliveryConfirmedAt != nil {
		t.Fatalf("WebUI initial load mutated notification: %+v", n)
	}
}

func TestUrgentInterruptsFocus(t *testing.T) {
	h := newAPIHarness(t)
	h.recordSignals(map[string]any{
		"deviceId": "win-1", "platform": "windows",
		"observedAt": baseTime, "signals": json.RawMessage(focusSignalJSON),
	})
	code, body := h.call(http.MethodPost, "/api/v1/notifications", map[string]any{
		"sourceAgent": "dsbot", "title": "需要审批", "priority": "urgent", "category": "approval",
	})
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, body)
	}
	code, body = h.call(http.MethodGet, "/api/v1/notifications/pending?deviceId=win-1", nil)
	if code != http.StatusOK || len(list(t, body, "notifications")) != 1 {
		t.Fatalf("urgent pending = %d %v", code, body)
	}
}

func TestNotificationLifecycle(t *testing.T) {
	h := newAPIHarness(t)

	code, body := h.call(http.MethodPost, "/api/v1/notifications", map[string]any{
		"sourceAgent": "grok", "title": "旧标题", "priority": "normal",
	})
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, body)
	}
	id := obj(body, "notification")["id"].(string)

	code, body = h.call(http.MethodGet, "/api/v1/notifications/"+id, nil)
	if code != http.StatusOK || obj(body, "notification")["title"] != "旧标题" {
		t.Fatalf("get = %d %v", code, body)
	}

	code, body = h.call(http.MethodPatch, "/api/v1/notifications/"+id, map[string]any{"title": "新标题", "priority": "high"})
	if code != http.StatusOK {
		t.Fatalf("patch = %d %v", code, body)
	}
	if got := obj(body, "notification")["title"]; got != "新标题" {
		t.Errorf("title = %v", got)
	}

	// metadata 的线契约是 JSON 对象；数组/字符串不能落库。
	code, body = h.call(http.MethodPatch, "/api/v1/notifications/"+id, []byte(`{"metadata":["not","an","object"]}`))
	if code != http.StatusBadRequest {
		t.Errorf("array metadata patch = %d %v, want 400", code, body)
	}
	code, body = h.call(http.MethodPatch, "/api/v1/notifications/"+id, map[string]any{"metadata": map[string]any{"revision": 2}})
	if code != http.StatusOK {
		t.Fatalf("object metadata patch = %d %v", code, body)
	}

	code, body = h.call(http.MethodGet, "/api/v1/notifications?state=queued&priority=high", nil)
	if code != http.StatusOK || num(body, "count") != 1 {
		t.Fatalf("list = %d %v", code, body)
	}

	code, body = h.call(http.MethodPost, "/api/v1/notifications/"+id+"/cancel", nil)
	if code != http.StatusOK || obj(body, "notification")["state"] != "cancelled" {
		t.Fatalf("cancel = %d %v", code, body)
	}

	// 取消后不能再修改。
	code, body = h.call(http.MethodPatch, "/api/v1/notifications/"+id, map[string]any{"title": "x"})
	if code != http.StatusConflict {
		t.Errorf("patch cancelled = %d %v, want 409", code, body)
	}

	// 非法优先级 / 缺少内容。
	code, body = h.call(http.MethodPost, "/api/v1/notifications", map[string]any{"title": "x", "priority": "asap"})
	if code != http.StatusBadRequest {
		t.Errorf("bad priority = %d %v", code, body)
	}
	code, body = h.call(http.MethodPost, "/api/v1/notifications", map[string]any{"sourceAgent": "x"})
	if code != http.StatusBadRequest {
		t.Errorf("empty content = %d %v", code, body)
	}

	code, body = h.call(http.MethodGet, "/api/v1/notifications/does-not-exist", nil)
	if code != http.StatusNotFound {
		t.Errorf("missing = %d %v", code, body)
	}
}

func TestStateAndFocus(t *testing.T) {
	h := newAPIHarness(t)
	h.recordSignals(map[string]any{
		"deviceId": "win-1", "platform": "windows",
		"observedAt": baseTime, "signals": json.RawMessage(workingSignalJSON),
	})

	code, body := h.call(http.MethodPost, "/api/v1/state", map[string]any{
		"state": "meeting", "interruptibility": 0.02, "note": "客户电话", "until": baseTime.Add(30 * time.Minute),
	})
	if code != http.StatusOK {
		t.Fatalf("set state = %d %v", code, body)
	}
	status := obj(body, "status")
	if status["source"] != "explicit" || status["state"] != "meeting" {
		t.Errorf("status = %v", status)
	}

	code, body = h.call(http.MethodGet, "/api/v1/state", nil)
	if code != http.StatusOK || body["active"] != true {
		t.Fatalf("get state = %d %v", code, body)
	}
	if explicit := obj(body, "explicitState"); explicit["state"] != "meeting" || explicit["note"] != "客户电话" {
		t.Errorf("explicitState = %v", explicit)
	}

	code, body = h.call(http.MethodDelete, "/api/v1/state", nil)
	if code != http.StatusOK || num(body, "cleared") != 1 {
		t.Fatalf("clear state = %d %v", code, body)
	}
	if obj(body, "status")["source"] != "inferred" {
		t.Errorf("status after clear = %v", obj(body, "status"))
	}

	// 非法状态值。
	code, body = h.call(http.MethodPost, "/api/v1/state", map[string]any{"state": "gaming"})
	if code != http.StatusBadRequest {
		t.Errorf("bad state = %d %v", code, body)
	}

	// 专注计时器。
	code, body = h.call(http.MethodPost, "/api/v1/focus", map[string]any{"label": "写代码", "durationSeconds": 1800})
	if code != http.StatusCreated {
		t.Fatalf("start focus = %d %v", code, body)
	}
	if obj(body, "status")["state"] != "deep_focus" {
		t.Errorf("focus status = %v", obj(body, "status"))
	}
	code, body = h.call(http.MethodGet, "/api/v1/focus", nil)
	if code != http.StatusOK || obj(body, "active") == nil {
		t.Fatalf("get focus = %d %v", code, body)
	}
	if got := num(obj(body, "active"), "remainingSeconds"); got <= 0 {
		t.Errorf("remainingSeconds = %v", got)
	}

	code, body = h.call(http.MethodDelete, "/api/v1/focus", nil)
	if code != http.StatusOK || body["cancelled"] != true {
		t.Fatalf("cancel focus = %d %v", code, body)
	}
	code, body = h.call(http.MethodGet, "/api/v1/status", nil)
	if code != http.StatusOK || str(body, "source") == "explicit" {
		t.Errorf("status still explicit after cancel: %d %v", code, body)
	}
}

func TestAgentsAndMailbox(t *testing.T) {
	h := newAPIHarness(t)

	code, body := h.call(http.MethodPut, "/api/v1/agents/grok", map[string]any{
		"name": "Grok Bot", "platform": "mcp", "description": "x",
		"capabilities": []string{"send_notification"},
	})
	if code != http.StatusOK || obj(body, "agent")["agentId"] != "grok" {
		t.Fatalf("upsert agent = %d %v", code, body)
	}
	code, body = h.call(http.MethodGet, "/api/v1/agents", nil)
	if code != http.StatusOK || num(body, "count") != 1 {
		t.Fatalf("list agents = %d %v", code, body)
	}

	code, body = h.call(http.MethodPost, "/api/v1/messages", map[string]any{
		"fromAgent": "user", "toAgent": "grok", "subject": "帮忙", "body": "看看这个",
	})
	if code != http.StatusCreated {
		t.Fatalf("send message = %d %v", code, body)
	}
	msgID := obj(body, "message")["id"].(string)

	code, body = h.call(http.MethodGet, "/api/v1/messages?agentId=grok&unread=true", nil)
	if code != http.StatusOK || num(body, "count") != 1 {
		t.Fatalf("inbox = %d %v", code, body)
	}

	code, body = h.call(http.MethodPost, "/api/v1/messages/"+msgID+"/ack", nil)
	if code != http.StatusOK || obj(body, "message")["state"] != "read" {
		t.Fatalf("ack message = %d %v", code, body)
	}
	code, body = h.call(http.MethodGet, "/api/v1/messages?agentId=grok&unread=true", nil)
	if code != http.StatusOK || num(body, "count") != 0 {
		t.Fatalf("inbox after ack = %d %v", code, body)
	}
}

func TestPendingRequiresDevice(t *testing.T) {
	h := newAPIHarness(t)
	code, body := h.call(http.MethodGet, "/api/v1/notifications/pending", nil)
	if code != http.StatusBadRequest {
		t.Fatalf("pending without device = %d %v", code, body)
	}
}

// 列表响应必须同时给出 count（本页条数）与 total（同筛选全量条数）。
// WebUI 靠 total > count 判断数据被截断并给出提示/加载入口；如果 total 缺失
// 或恒等于 count，超过 limit 的通知会在界面上静默消失。limit 截断是真实查询，
// 不是mock，所以这个测试在 total 被变异（比如恒写 0 或 =count）时必须变红。
func TestListNotificationsTotalCountsBeyondPageLimit(t *testing.T) {
	h := newAPIHarness(t)
	create := func(title string) {
		code, body := h.call(http.MethodPost, "/api/v1/notifications", map[string]any{
			"sourceAgent": "webui", "title": title, "priority": "normal", "deliveryPolicy": "immediate",
		})
		if code != http.StatusCreated {
			t.Fatalf("create %s = %d %v", title, code, body)
		}
	}
	for i := 0; i < 3; i++ {
		create("截断夹具")
	}

	// limit=2 截断 3 条：count 是本页，total 是全量。
	code, body := h.call(http.MethodGet, "/api/v1/notifications?limit=2", nil)
	if code != http.StatusOK {
		t.Fatalf("list = %d %v", code, body)
	}
	if got := len(list(t, body, "notifications")); got != 2 {
		t.Fatalf("page size = %d, want 2", got)
	}
	total, ok := body["total"].(float64)
	if !ok {
		t.Fatalf("response has no numeric total field: %v", body)
	}
	if int(total) != 3 {
		t.Fatalf("total = %d, want 3 (count beyond page limit)", int(total))
	}
	count, ok := body["count"].(float64)
	if !ok || int(count) != 2 {
		t.Fatalf("count = %v, want 2 (page size, unchanged semantics)", body["count"])
	}
	// maxLimit 必须随响应下发：客户端靠它判断「加载更多」到达 server 硬上限，
	// 否则超过上限后按钮变死按钮。它必须等于 handler 的命名常量而不是手抄数字。
	maxLimit, ok := body["maxLimit"].(float64)
	if !ok {
		t.Fatalf("response has no numeric maxLimit field: %v", body)
	}
	if int(maxLimit) != notificationListMaxLimit {
		t.Fatalf("maxLimit = %d, want the handler constant %d", int(maxLimit), notificationListMaxLimit)
	}

	// 同筛选口径：加 state 过滤后 total 必须跟着筛选走，不是全表计数。
	code, body = h.call(http.MethodGet, "/api/v1/notifications?state=read&limit=1", nil)
	if code != http.StatusOK {
		t.Fatalf("list filtered = %d %v", code, body)
	}
	if total := int(body["total"].(float64)); total != 0 {
		t.Fatalf("filtered total = %d, want 0 (no read notifications yet)", total)
	}

	// 不截断时 total == count，前端此时不得显示截断提示。
	code, body = h.call(http.MethodGet, "/api/v1/notifications?limit=50", nil)
	if code != http.StatusOK {
		t.Fatalf("list full = %d %v", code, body)
	}
	if int(body["total"].(float64)) != 3 || int(body["count"].(float64)) != 3 {
		t.Fatalf("untruncated total/count = %v/%v, want 3/3", body["total"], body["count"])
	}
}

// WebUI 的筛选按钮直接拼 ?state=<枚举> 发给 /api/v1/notifications。
// 这些按钮是硬编码在 index.html 里的，所以每个按钮都必须真能被 server 过滤出来——
// 否则点了以后列表永远为空，而界面上不会有任何报错。
// 这里用真实状态流转造出每种终态，再逐个按钮验证。
func TestWebUIFilterButtonsReturnMatchingNotifications(t *testing.T) {
	h := newAPIHarness(t)

	create := func(title string) string {
		code, body := h.call(http.MethodPost, "/api/v1/notifications", map[string]any{
			"sourceAgent": "webui", "title": title, "priority": "normal", "deliveryPolicy": "immediate",
		})
		if code != http.StatusCreated {
			t.Fatalf("create %s = %d %v", title, code, body)
		}
		return obj(body, "notification")["id"].(string)
	}
	ack := func(id, state string) {
		code, body := h.call(http.MethodPost, "/api/v1/notifications/"+id+"/ack", map[string]any{"state": state})
		if code != http.StatusOK {
			t.Fatalf("ack %s as %s = %d %v", id, state, code, body)
		}
	}

	// delivered 只能由「设备领取」产生（queued -> delivered 是 Claim 写的，不是 ACK 写的），
	// 所以这里必须走真实领取路径，而不是伪造一次 ACK。
	h.recordSignals(map[string]any{
		"deviceId": "win-1", "platform": "windows",
		"observedAt": baseTime.Add(-5 * time.Second),
		"signals":    json.RawMessage(idleSignalJSON),
	})

	claimedID := create("已投递")
	readID := create("已读")
	dismissedID := create("已忽略")
	cancelledID := create("已取消")

	// 先取消：领取会把窗口内所有待投递通知一起写成 delivered，之后再取消就 409 了。
	if code, body := h.call(http.MethodPost, "/api/v1/notifications/"+cancelledID+"/cancel", nil); code != http.StatusOK {
		t.Fatalf("cancel = %d %v", code, body)
	}

	// 领取会把窗口内所有待投递的通知一起写进 delivered，所以这轮领取的断言只看目标那条。
	code, body := h.call(http.MethodGet, "/api/v1/notifications/pending?deviceId=win-1", nil)
	if code != http.StatusOK {
		t.Fatalf("pending = %d %v", code, body)
	}
	claimed := false
	for _, raw := range list(t, body, "notifications") {
		if n := raw.(map[string]any); n["id"] == claimedID {
			claimed = true
			if n["state"] != "delivered" {
				t.Fatalf("claimed notification state = %v, want delivered", n["state"])
			}
		}
	}
	if !claimed {
		t.Fatalf("pending did not claim %s; got %v", claimedID, body)
	}

	// 领取会把当时所有待投递通知一起写走，所以 queued 这条必须在领取之后再创建，
	// 否则它也会变成 delivered，筛不出 queued。
	queuedID := create("排队中")

	// read / dismissed 只能从 delivered 走。
	ack(readID, "read")
	ack(dismissedID, "dismissed")

	// index.html 里的按钮顺序与取值，缺一个都要在这里补上。
	for _, tc := range []struct {
		state string
		want  string
	}{
		{"queued", queuedID},
		{"delivered", claimedID},
		{"read", readID},
		{"dismissed", dismissedID},
		{"cancelled", cancelledID},
	} {
		code, body := h.call(http.MethodGet, "/api/v1/notifications?state="+tc.state+"&limit=50", nil)
		if code != http.StatusOK {
			t.Fatalf("filter %s = %d %v", tc.state, code, body)
		}
		list, _ := body["notifications"].([]any)
		if len(list) != 1 {
			t.Fatalf("filter %s returned %d notifications, want exactly 1: %v", tc.state, len(list), body)
		}
		got := list[0].(map[string]any)
		if got["id"] != tc.want {
			t.Fatalf("filter %s returned id %v, want %s", tc.state, got["id"], tc.want)
		}
		if got["state"] != tc.state {
			t.Fatalf("filter %s returned state %v", tc.state, got["state"])
		}
	}
}

// 租约感知封顶：客户端逐条展示通知，上报 displayDwellSeconds 后 server 必须把
// 本轮领取条数封到租约安全窗口（租约 120s 的 3/4 = 90s）能覆盖的范围，
// 否则排在后面的条目还没弹出就被回收重投、空耗 attempts。
func TestPendingLeaseAwareBatchCap(t *testing.T) {
	seedUrgent := func(h *apiHarness, n int) {
		t.Helper()
		for i := 0; i < n; i++ {
			code, body := h.call(http.MethodPost, "/api/v1/notifications", map[string]any{
				"sourceAgent": "probe", "title": fmt.Sprintf("cap-%02d", i), "body": "x",
				"priority": "urgent", "deliveryPolicy": "immediate",
			})
			if code != http.StatusCreated {
				t.Fatalf("seed %d = %d %v", i, code, body)
			}
		}
	}
	pull := func(h *apiHarness, query string) int {
		t.Helper()
		code, body := h.call(http.MethodGet, "/api/v1/notifications/pending?deviceId=win-1"+query, nil)
		if code != http.StatusOK {
			t.Fatalf("pending = %d %v", code, body)
		}
		return len(list(t, body, "notifications"))
	}

	// dwell 7s：cap = floor(90/7) = 12，默认 limit 20 被封到 12。
	h := newAPIHarness(t)
	seedUrgent(h, 20)
	if got := pull(h, "&displayDwellSeconds=7"); got != 12 {
		t.Errorf("dwell=7 batch = %d, want 12", got)
	}

	// 不上报 dwell：保持旧行为不封顶，默认 limit 20 全给。
	h2 := newAPIHarness(t)
	seedUrgent(h2, 20)
	if got := pull(h2, ""); got != 20 {
		t.Errorf("no-dwell batch = %d, want 20", got)
	}

	// dwell 1s：cap = 90 高于默认 limit 20，仍受 limit 约束。
	h3 := newAPIHarness(t)
	seedUrgent(h3, 20)
	if got := pull(h3, "&displayDwellSeconds=1"); got != 20 {
		t.Errorf("dwell=1 batch = %d, want 20", got)
	}

	// dwell 超过安全窗口：cap 为 0 时至少给 1 条，不能整批卡死。
	h4 := newAPIHarness(t)
	seedUrgent(h4, 20)
	if got := pull(h4, "&displayDwellSeconds=200"); got != 1 {
		t.Errorf("dwell=200 batch = %d, want 1", got)
	}

	// 显式 limit 小于 cap 时不放大。
	h5 := newAPIHarness(t)
	seedUrgent(h5, 20)
	if got := pull(h5, "&displayDwellSeconds=7&limit=5"); got != 5 {
		t.Errorf("dwell=7 limit=5 batch = %d, want 5", got)
	}
}
