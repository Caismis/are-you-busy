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
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			if r.Header.Get("Authorization") != "" {
				t.Errorf("healthz must not carry the token")
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/v1/status":
			gotAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"state":"idle"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	res := NewHTTPTester(2*time.Second).Test(context.Background(), server.URL+"/", "tok")
	if !res.OK() {
		t.Fatalf("result = %+v", res)
	}
	if gotAuth != "Bearer tok" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	msg := res.Message(LangZH)
	if !strings.Contains(msg, "连接成功") || !strings.Contains(msg, "ms") {
		t.Errorf("message = %q", msg)
	}
	if en := res.Message(LangEN); !strings.Contains(en, "Connected") {
		t.Errorf("english message = %q", en)
	}
}

func TestHTTPTesterHealthFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	res := NewHTTPTester(2*time.Second).Test(context.Background(), server.URL, "")
	if res.OK() {
		t.Fatal("OK() = true for 500")
	}
	if msg := res.Message(LangEN); !strings.Contains(msg, "/healthz returned 500") {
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
	if res.OK() {
		t.Fatal("OK() = true for 401")
	}
	if res.StatusStatus != http.StatusUnauthorized {
		t.Errorf("status = %d", res.StatusStatus)
	}
	if msg := res.Message(LangEN); !strings.Contains(msg, "Authentication failed") {
		t.Errorf("message = %q", msg)
	}
}

func TestHTTPTesterNetworkAndInputErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := server.URL
	server.Close() // 立即关闭，连接失败

	res := NewHTTPTester(500*time.Millisecond).Test(context.Background(), url, "")
	if res.HealthErr == nil {
		t.Fatalf("HealthErr = nil, result = %+v", res)
	}
	if msg := res.Message(LangZH); !strings.Contains(msg, "连接失败") {
		t.Errorf("message = %q", msg)
	}

	for _, bad := range []string{"", "agw.example.com", "ftp://x", "http://"} {
		res := NewHTTPTester(time.Second).Test(context.Background(), bad, "")
		if res.InputErr == nil {
			t.Errorf("input %q: InputErr = nil", bad)
		}
		if msg := res.Message(LangEN); !strings.Contains(msg, "Cannot test") {
			t.Errorf("input %q message = %q", bad, msg)
		}
	}
}
