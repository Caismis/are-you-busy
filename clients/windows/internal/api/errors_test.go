package api

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

type timeoutTestError struct{}

func (timeoutTestError) Error() string   { return "test timeout" }
func (timeoutTestError) Timeout() bool   { return true }
func (timeoutTestError) Temporary() bool { return false }

func TestClassifyErrorCommonNetworkFailures(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want ErrorKind
	}{
		{"dns", &net.DNSError{Err: "no such host", Name: "gw.local", IsNotFound: true}, ErrDNS},
		{"connection refused", errors.New("dial tcp 127.0.0.1:8787: connect: connection refused"), ErrConnectionRefused},
		{"timeout", timeoutTestError{}, ErrTimeout},
		{"tls", errors.New("remote error: tls: bad certificate"), ErrTLS},
		{"fallback network", errors.New("network is unreachable"), ErrNetwork},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyError(tc.err); got != tc.want {
				t.Fatalf("ClassifyError(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
	if got := ClassifyError(context.DeadlineExceeded); got != ErrTimeout {
		t.Errorf("context deadline = %q, want timeout", got)
	}
}

func TestClassifyErrorRealRefusedConnection(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot allocate loopback port: %v", err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Skip("closed loopback port accepted a connection")
	}
	if got := ClassifyError(err); got != ErrConnectionRefused {
		t.Fatalf("ClassifyError(real refused connection) = %q, want %q: %v", got, ErrConnectionRefused, err)
	}
}

func TestClassifyHTTPServerAndStorage(t *testing.T) {
	if got := ClassifyHTTP(401, ""); got != ErrUnauthorized {
		t.Errorf("401 = %q, want unauthorized", got)
	}
	if got := ClassifyHTTP(500, ""); got != ErrServer {
		t.Errorf("500 = %q, want server", got)
	}
	if got := ClassifyHTTP(408, ""); got != ErrTimeout {
		t.Errorf("408 = %q, want timeout", got)
	}
	body := `{"error":{"code":"storage_unavailable","message":"database unavailable"}}`
	if got := ServerErrorCode(body); got != "storage_unavailable" {
		t.Fatalf("ServerErrorCode = %q", got)
	}
	if got := ClassifyHTTP(503, ServerErrorCode(body)); got != ErrStorage {
		t.Errorf("503 storage = %q, want storage", got)
	}
}
