package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/attention-gateway/client-windows/internal/protocol"
)

func TestPostSignal(t *testing.T) {
	var (
		gotPath   string
		gotAuth   string
		gotCT     string
		gotMethod string
		gotBody   map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		gotAuth = r.Header.Get("Authorization")
		gotCT = r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotBody)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	c, err := New(srv.URL, "tok", "win-test", time.Second)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	sig := protocol.NewSignal("win-test", protocol.SignalPayload{IdleSeconds: 1}, time.Now())
	if err := c.PostSignal(context.Background(), sig); err != nil {
		t.Fatalf("PostSignal: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/v1/signals" {
		t.Errorf("request = %s %s", gotMethod, gotPath)
	}
	if gotAuth != "Bearer tok" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotCT != "application/json" {
		t.Errorf("Content-Type = %q", gotCT)
	}
	if gotBody["deviceId"] != "win-test" || gotBody["platform"] != "windows" {
		t.Errorf("body = %v", gotBody)
	}
}

func TestPostSignalFillsDeviceID(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c, _ := New(srv.URL, "", "win-default", time.Second)
	if err := c.PostSignal(context.Background(), protocol.Signal{}); err != nil {
		t.Fatalf("PostSignal: %v", err)
	}
	if body["deviceId"] != "win-default" {
		t.Errorf("deviceId = %v", body["deviceId"])
	}
}

func TestPendingNotifications(t *testing.T) {
	var gotQuery, gotDwell string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/notifications/pending" {
			t.Errorf("path = %s", r.URL.Path)
		}
		gotQuery = r.URL.Query().Get("deviceId")
		gotDwell = r.URL.Query().Get("displayDwellSeconds")
		_, _ = w.Write([]byte(`{"notifications":[{"id":"n1","title":"T","body":"B","priority":"high","state":"scheduled"}],` +
			`"nextPollAfterSeconds":30,"serverTime":"2026-12-06T12:00:00Z"}`))
	}))
	defer srv.Close()

	c, _ := New(srv.URL, "", "win-test", time.Second)
	res, err := c.PendingNotifications(context.Background(), "", 7*time.Second)
	if err != nil {
		t.Fatalf("PendingNotifications: %v", err)
	}
	if gotQuery != "win-test" {
		t.Errorf("deviceId query = %q", gotQuery)
	}
	// dwell 必须上报给 server：它是 server 端租约感知封顶的唯一输入，
	// 丢了它批量上限就退化回默认 20，超租约回收的问题复现。
	if gotDwell != "7" {
		t.Errorf("displayDwellSeconds query = %q, want 7", gotDwell)
	}
	if len(res.Notifications) != 1 || res.Notifications[0].ID != "n1" {
		t.Fatalf("notifications = %+v", res.Notifications)
	}
	if res.NextPollAfter != 30*time.Second {
		t.Errorf("NextPollAfter = %v", res.NextPollAfter)
	}
}

func TestPendingNotificationsNoContent(t *testing.T) {
	var gotDwell string
	hasDwell := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotDwell = r.URL.Query().Get("displayDwellSeconds")
		_, hasDwell = r.URL.Query()["displayDwellSeconds"]
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c, _ := New(srv.URL, "", "win-test", time.Second)
	res, err := c.PendingNotifications(context.Background(), "", 0)
	if err != nil {
		t.Fatalf("PendingNotifications: %v", err)
	}
	if len(res.Notifications) != 0 {
		t.Fatalf("notifications = %+v", res.Notifications)
	}
	// dwell 为零值时不上报，server 端保持旧行为不封顶（兼容路径）。
	if hasDwell {
		t.Errorf("displayDwellSeconds should be absent for zero dwell, got %q", gotDwell)
	}
}

func TestAckNotification(t *testing.T) {
	var (
		gotPath string
		req     protocol.AckRequest
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c, _ := New(srv.URL, "", "win-test", time.Second)
	ack := protocol.NewAck(protocol.AckStateDelivered, "")
	if err := c.AckNotification(context.Background(), "n-1", ack); err != nil {
		t.Fatalf("AckNotification: %v", err)
	}
	if gotPath != "/api/v1/notifications/n-1/ack" {
		t.Errorf("path = %q", gotPath)
	}
	if req.State != protocol.AckStateDelivered {
		t.Errorf("ack body = %+v", req)
	}
}

func TestAckNotificationEscapesID(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c, _ := New(srv.URL, "", "win-test", time.Second)
	if err := c.AckNotification(context.Background(), "a/b", protocol.NewAck(protocol.AckStateRead, "")); err != nil {
		t.Fatalf("AckNotification: %v", err)
	}
	if gotPath != "/api/v1/notifications/a%2Fb/ack" {
		t.Errorf("path = %q", gotPath)
	}
}

func TestErrorClassification(t *testing.T) {
	cases := []struct {
		status    int
		retryable bool
		permanent bool
	}{
		{400, false, true},
		// token 配置错误不能丢数据：按可重试处理，等配置修好补报。
		{401, true, false},
		{403, true, false},
		{404, false, true},
		{408, true, false},
		{429, true, false},
		{500, true, false},
		{503, true, false},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(`{"error":"nope"}`))
		}))
		c, _ := New(srv.URL, "", "win-test", time.Second)
		err := c.PostSignal(context.Background(), protocol.Signal{DeviceID: "win-test"})
		srv.Close()

		if err == nil {
			t.Fatalf("status %d: expected error", tc.status)
		}
		if got := IsRetryable(err); got != tc.retryable {
			t.Errorf("status %d: IsRetryable = %v, want %v", tc.status, got, tc.retryable)
		}
		if got := IsPermanent(err); got != tc.permanent {
			t.Errorf("status %d: IsPermanent = %v, want %v", tc.status, got, tc.permanent)
		}
		switch tc.status {
		case 401:
			if !IsUnauthorized(err) {
				t.Errorf("status 401: IsUnauthorized = false")
			}
		}
		var he *HTTPError
		if !errors.As(err, &he) || he.StatusCode != tc.status {
			t.Errorf("status %d: not an *HTTPError: %v", tc.status, err)
		}
	}
}

func TestNetworkErrorIsRetryable(t *testing.T) {
	// 指向一个已关闭的端口。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()

	c, _ := New(url, "", "win-test", time.Second)
	err := c.PostSignal(context.Background(), protocol.Signal{DeviceID: "win-test"})
	if err == nil {
		t.Fatal("expected network error")
	}
	if !IsRetryable(err) || IsPermanent(err) {
		t.Errorf("network error should be retryable: %v", err)
	}
	if IsUnauthorized(err) {
		t.Error("network error should not be unauthorized")
	}
}

func TestPostSignalsBatch(t *testing.T) {
	var (
		gotBody []map[string]any
		gotCT   string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCT = r.Header.Get("Content-Type")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode batch: %v", err)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	c, _ := New(srv.URL, "tok", "win-test", time.Second)
	sigs := []protocol.Signal{
		protocol.NewSignal("", protocol.SignalPayload{IdleSeconds: 1}, time.Now()),
		protocol.NewSignal("", protocol.SignalPayload{IdleSeconds: 2}, time.Now()),
	}
	if err := c.PostSignals(context.Background(), sigs); err != nil {
		t.Fatalf("PostSignals: %v", err)
	}
	if gotCT != "application/json" {
		t.Errorf("Content-Type = %q", gotCT)
	}
	if len(gotBody) != 2 {
		t.Fatalf("server got %d signals, want 2", len(gotBody))
	}
	for i, item := range gotBody {
		if item["deviceId"] != "win-test" {
			t.Errorf("signal %d deviceId = %v", i, item["deviceId"])
		}
	}
	if err := c.PostSignals(context.Background(), nil); err != nil {
		t.Errorf("empty batch should be a no-op: %v", err)
	}
}

func TestPostSignalsSingleIsObject(t *testing.T) {
	var raw []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	c, _ := New(srv.URL, "", "win-test", time.Second)
	if err := c.PostSignal(context.Background(), protocol.Signal{DeviceID: "win-test"}); err != nil {
		t.Fatalf("PostSignal: %v", err)
	}
	if len(raw) == 0 || raw[0] != '{' {
		t.Errorf("single signal should be an object, got %.20s", raw)
	}
}

func TestNewValidation(t *testing.T) {
	if _, err := New("", "", "d", time.Second); err == nil {
		t.Error("expected error for empty base url")
	}
	if _, err := New("ftp://x", "", "d", time.Second); err == nil {
		t.Error("expected error for non-http scheme")
	}
	if _, err := New("http://x", "", "", time.Second); err == nil {
		t.Error("expected error for empty device id")
	}
}

func TestBaseURLWithPrefix(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c, err := New(srv.URL+"/gateway/", "", "win-test", time.Second)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := c.PostSignal(context.Background(), protocol.Signal{DeviceID: "win-test"}); err != nil {
		t.Fatalf("PostSignal: %v", err)
	}
	if gotPath != "/gateway/api/v1/signals" {
		t.Errorf("path = %q", gotPath)
	}
}

func TestLargeErrorBodyTruncated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(strings.Repeat("x", 1000)))
	}))
	defer srv.Close()

	c, _ := New(srv.URL, "", "win-test", time.Second)
	err := c.PostSignal(context.Background(), protocol.Signal{DeviceID: "win-test"})
	if err == nil {
		t.Fatal("expected error")
	}
	if len(err.Error()) > 300 {
		t.Errorf("error message should be truncated, got %d chars", len(err.Error()))
	}
}
