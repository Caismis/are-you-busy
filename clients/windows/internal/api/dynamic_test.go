package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/attention-gateway/client-windows/internal/protocol"
)

func TestDynamicAppliesNewEndpointAndTracksStats(t *testing.T) {
	var hits1, hits2 atomic.Int32
	server1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits1.Add(1)
		if got := r.Header.Get("Authorization"); got != "Bearer t1" {
			t.Errorf("Authorization = %q", got)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server1.Close()

	server2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits2.Add(1)
		if got := r.Header.Get("Authorization"); got != "Bearer t2" {
			t.Errorf("Authorization = %q", got)
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server2.Close()

	d, err := NewDynamic(server1.URL, "t1", "dev-1", 2*time.Second)
	if err != nil {
		t.Fatalf("NewDynamic: %v", err)
	}
	sigs := []protocol.Signal{protocol.NewSignal("", protocol.SignalPayload{}, time.Now())}
	if err := d.PostSignals(context.Background(), sigs); err != nil {
		t.Fatalf("PostSignals: %v", err)
	}
	if hits1.Load() != 1 {
		t.Errorf("server1 hits = %d", hits1.Load())
	}
	if !d.Stats().Connected() {
		t.Errorf("stats after success = %+v", d.Stats())
	}

	if err := d.Apply(server2.URL, "t2", "dev-2", 2*time.Second); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if d.DeviceID() != "dev-2" {
		t.Errorf("DeviceID = %q", d.DeviceID())
	}
	err = d.PostSignals(context.Background(), sigs)
	if err == nil {
		t.Fatal("PostSignals succeeded against 500 server")
	}
	if hits2.Load() != 1 {
		t.Errorf("server2 hits = %d", hits2.Load())
	}
	stats := d.Stats()
	if stats.Connected() {
		t.Error("stats should report disconnected after failure")
	}
	if stats.LastError == "" || stats.LastErrorAt.IsZero() {
		t.Errorf("error stats not recorded: %+v", stats)
	}
	if stats.LastErrorKind != ErrServer {
		t.Errorf("error kind = %q, want %q", stats.LastErrorKind, ErrServer)
	}

	// 成功后恢复已连接。
	if err := d.Apply(server1.URL, "t1", "dev-1", 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := d.PostSignals(context.Background(), sigs); err != nil {
		t.Fatal(err)
	}
	if !d.Stats().Connected() {
		t.Errorf("stats should reconnect: %+v", d.Stats())
	}
	if got := d.Stats().LastErrorKind; got != "" {
		t.Errorf("success should clear error kind, got %q", got)
	}

	// 非法参数不能破坏正在使用的 client。
	if err := d.Apply("ftp://bad", "t", "dev", time.Second); err == nil {
		t.Fatal("Apply accepted non-http URL")
	}
	if err := d.Apply(server1.URL, "t", "", time.Second); err == nil {
		t.Fatal("Apply accepted empty device id")
	}
	if err := d.PostSignals(context.Background(), sigs); err != nil {
		t.Fatalf("old client should remain usable: %v", err)
	}
}

func TestDynamicConcurrentApply(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	d, err := NewDynamic(server.URL, "t", "dev", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 50; i++ {
			_ = d.Apply(server.URL, "t", "dev", time.Second)
		}
	}()
	sigs := []protocol.Signal{protocol.NewSignal("dev", protocol.SignalPayload{}, time.Now())}
	for i := 0; i < 50; i++ {
		if err := d.PostSignals(context.Background(), sigs); err != nil {
			t.Fatalf("PostSignals: %v", err)
		}
	}
	<-done
}

func TestDynamicDeviceCount(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/status" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer t" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"deviceCount":4,"pendingNotifications":0}`))
	}))
	defer server.Close()

	d, err := NewDynamic(server.URL, "t", "dev", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	n, err := d.DeviceCount(context.Background())
	if err != nil || n != 4 {
		t.Fatalf("DeviceCount = %d, %v", n, err)
	}
	d.SetDeviceCount(n)
	if got := d.Stats().Devices; got != 4 {
		t.Errorf("stats devices = %d", got)
	}
	// 探测失败不能把「已连接」翻成「未连接」：Stats 只记录上报/拉取的通信。
	if d.Stats().Connected() {
		t.Error("probe should not count as a successful contact by itself")
	}
}

func TestDynamicStatsChangeCallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	d, err := NewDynamic(server.URL, "t", "dev", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	d.SetOnStatsChange(func() { calls.Add(1) })
	sigs := []protocol.Signal{protocol.NewSignal("dev", protocol.SignalPayload{}, time.Now())}
	if err := d.PostSignals(context.Background(), sigs); err != nil {
		t.Fatal(err)
	}
	if calls.Load() == 0 {
		t.Fatal("stats callback did not fire after a communication result")
	}
	before := calls.Load()
	d.SetDeviceCount(2)
	if calls.Load() <= before {
		t.Fatal("stats callback did not fire after device count changed")
	}
}

func TestDynamicGatewayStatusContribution(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/status" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"deviceCount": 2,
			"computedAt": "2026-12-11T12:00:00Z",
			"serverTime": "2026-12-11T12:00:01Z",
			"deviceContributions": [{"deviceId":"dev","observedAt":"2026-12-11T11:59:59Z","weight":1,"inferredState":"working","contributionReason":"primary_state"}]
		}`))
	}))
	defer server.Close()

	d, err := NewDynamic(server.URL, "t", "dev", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	st, err := d.GatewayStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	d.SetGatewayStatus(st)
	stats := d.Stats()
	if stats.Devices != 2 || !stats.ContributionFetched || !stats.ContributionSupported || !stats.ContributionPresent {
		t.Fatalf("stats = %+v", stats)
	}
	if stats.Contribution.Weight != 1 || stats.Contribution.ContributionReason != "primary_state" {
		t.Fatalf("contribution = %+v", stats.Contribution)
	}
	if stats.ContributionComputedAt.IsZero() {
		t.Fatal("computedAt not recorded")
	}
}

func TestDynamicGatewayStatusOldServerAndApplyReset(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"deviceCount":1}`))
	}))
	defer server.Close()

	d, err := NewDynamic(server.URL, "t", "dev", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	st, err := d.GatewayStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	d.SetGatewayStatus(st)
	stats := d.Stats()
	if !stats.ContributionFetched || stats.ContributionSupported || stats.ContributionPresent {
		t.Fatalf("old server contribution stats = %+v", stats)
	}

	if err := d.Apply(server.URL, "t", "other-device", time.Second); err != nil {
		t.Fatal(err)
	}
	stats = d.Stats()
	if stats.ContributionFetched || stats.ContributionSupported || stats.ContributionPresent {
		t.Fatalf("Apply kept stale contribution stats = %+v", stats)
	}
}

func TestDynamicContributionInvalidationIsProbeScoped(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/status" {
			_, _ = w.Write([]byte(`{"deviceCount":1,"deviceContributions":[{"deviceId":"dev","observedAt":"2026-12-11T11:59:59Z","weight":1,"contributionReason":"primary_state"}]}`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	d, err := NewDynamic(server.URL, "t", "dev", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	st, err := d.GatewayStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	d.SetGatewayStatus(st)
	if !d.Stats().ContributionPresent {
		t.Fatal("test setup did not record contribution")
	}
	err = d.PostSignals(context.Background(), []protocol.Signal{protocol.NewSignal("dev", protocol.SignalPayload{}, time.Now())})
	if err == nil {
		t.Fatal("PostSignals unexpectedly succeeded")
	}
	if !d.Stats().ContributionPresent {
		t.Fatal("data-plane POST failure must not discard a still-current status explanation")
	}
	d.InvalidateContribution()
	stats := d.Stats()
	if stats.ContributionFetched || stats.ContributionPresent || stats.ContributionSupported {
		t.Fatalf("status probe invalidation kept stale contribution: %+v", stats)
	}
}
