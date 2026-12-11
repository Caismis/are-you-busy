package settings

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHTTPTesterSuccess(t *testing.T) {
	var gotAuth, gotHealthAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			gotHealthAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
		case "/api/v1/status":
			gotAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"deviceCount":3}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	res := NewHTTPTester(2*time.Second).Test(context.Background(), server.URL+"/", " tok ")
	if !res.OK() {
		t.Fatalf("result = %+v", res)
	}
	if res.Kind() != ResultOK {
		t.Errorf("kind = %v, want OK", res.Kind())
	}
	if gotHealthAuth != "" {
		t.Errorf("healthz must not carry the token, got %q", gotHealthAuth)
	}
	if gotAuth != "Bearer tok" {
		t.Errorf("status Authorization = %q (token should be trimmed)", gotAuth)
	}
	if res.ToastType() != "" {
		t.Errorf("toast type = %q, want normal", res.ToastType())
	}
	msg := res.Message(LangZH)
	if !strings.Contains(msg, "连接成功") || !strings.Contains(msg, "ms") {
		t.Errorf("zh message = %q", msg)
	}
	if en := res.Message(LangEN); !strings.Contains(en, "Connected") {
		t.Errorf("en message = %q", en)
	}
}

// healthz 失败时必须不再测 status：否则地址写错会被误报成 token 错。
func TestHTTPTesterHealthFailureSkipsStatus(t *testing.T) {
	statusHits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/status" {
			statusHits++
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	res := NewHTTPTester(2*time.Second).Test(context.Background(), server.URL, "")
	if res.OK() || res.Kind() != ResultUnreachable {
		t.Fatalf("kind = %v, want unreachable", res.Kind())
	}
	if res.StatusStatus != 0 || res.StatusErr != nil {
		t.Errorf("status should not be probed: %+v", res)
	}
	if statusHits != 0 {
		t.Errorf("/api/v1/status was called %d times after healthz failed", statusHits)
	}
	if res.ToastType() != "error" {
		t.Errorf("toast type = %q, want error", res.ToastType())
	}
	if msg := res.Message(LangEN); !strings.Contains(msg, "server error (HTTP 500)") {
		t.Errorf("message = %q", msg)
	}
}

func TestHTTPTesterAuthFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	res := NewHTTPTester(2*time.Second).Test(context.Background(), server.URL, "wrong")
	if res.Kind() != ResultAuthFailed {
		t.Fatalf("kind = %v, want auth failed", res.Kind())
	}
	if msg := res.Message(LangEN); !strings.Contains(msg, "rejected the token (HTTP 401)") {
		t.Errorf("message = %q", msg)
	}
}

func TestHTTPTesterStorageErrorUsesActionableCopy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"code":"storage_unavailable","message":"sqlite detailed error must stay server-side"}}`))
	}))
	defer server.Close()

	res := NewHTTPTester(2*time.Second).Test(context.Background(), server.URL, "tok")
	if res.StatusServerCode != "storage_unavailable" {
		t.Fatalf("StatusServerCode = %q", res.StatusServerCode)
	}
	msg := res.Message(LangZH)
	if !strings.Contains(msg, "数据库不可用") || !strings.Contains(msg, "磁盘空间") {
		t.Fatalf("storage message = %q", msg)
	}
	if strings.Contains(msg, "sqlite detailed") {
		t.Fatalf("raw sqlite detail leaked into user copy: %q", msg)
	}
}

func TestHTTPTesterNetworkAndInputErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := server.URL
	server.Close()

	res := NewHTTPTester(500*time.Millisecond).Test(context.Background(), url, "")
	if res.Kind() != ResultUnreachable {
		t.Fatalf("kind = %v, want unreachable", res.Kind())
	}
	if msg := res.Message(LangZH); !strings.Contains(msg, "拒绝连接") {
		t.Errorf("message = %q", msg)
	}

	for _, bad := range []string{"", "agw.example.com", "ftp://x", "http://"} {
		res := NewHTTPTester(time.Second).Test(context.Background(), bad, "")
		if res.Kind() != ResultBadInput {
			t.Errorf("input %q: kind = %v, want bad input", bad, res.Kind())
		}
		if msg := res.Message(LangEN); !strings.Contains(msg, "Invalid gateway URL") {
			t.Errorf("input %q message = %q", bad, msg)
		}
	}
}
