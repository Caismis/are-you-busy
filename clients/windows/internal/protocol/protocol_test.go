package protocol

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSignalJSONMatchesArchitecture(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.FixedZone("CST", 8*3600))
	sig := NewSignal("win-desktop-01", SignalPayload{
		ScreenLocked:       false,
		Fullscreen:         true,
		IdleSeconds:        3,
		InputActive:        true,
		ForegroundApp:      "Code.exe",
		ForegroundCategory: "work",
		MicInUse:           false,
		CameraInUse:        true,
	}, at)

	raw, err := json.Marshal(sig)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["deviceId"] != "win-desktop-01" {
		t.Errorf("deviceId = %v", got["deviceId"])
	}
	if got["platform"] != PlatformWindows {
		t.Errorf("platform = %v", got["platform"])
	}
	// 时间必须统一为 UTC。
	if got["observedAt"] != "2026-12-06T04:00:00Z" {
		t.Errorf("observedAt = %v, want UTC RFC3339", got["observedAt"])
	}

	signals, ok := got["signals"].(map[string]any)
	if !ok {
		t.Fatalf("signals is not an object: %T", got["signals"])
	}
	want := map[string]any{
		"screenLocked":       false,
		"fullscreen":         true,
		"idleSeconds":        float64(3),
		"inputActive":        true,
		"foregroundApp":      "Code.exe",
		"foregroundCategory": "work",
		"micInUse":           false,
		"cameraInUse":        true,
	}
	if len(signals) != len(want) {
		t.Errorf("signals has %d fields, want %d: %v", len(signals), len(want), signals)
	}
	for k, v := range want {
		if signals[k] != v {
			t.Errorf("signals[%q] = %v, want %v", k, signals[k], v)
		}
	}
}

func TestDecodePendingVariants(t *testing.T) {
	one := `{"id":"n1","sourceAgent":"Dot","title":"T","body":"B","priority":"high",` +
		`"deliveryPolicy":"immediate","state":"scheduled","createdAt":"2026-12-06T12:00:00Z"}`

	cases := []struct {
		name string
		in   string
		want int
	}{
		{"array", "[" + one + "]", 1},
		{"wrapped", `{"notifications":[` + one + `]}`, 1},
		{"data", `{"data":[` + one + `,` + one + `]}`, 2},
		{"single object", one, 1},
		{"empty array", `[]`, 0},
		{"empty object", `{}`, 0},
		{"whitespace", " \n\t ", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodePending([]byte(tc.in))
			if err != nil {
				t.Fatalf("DecodePending: %v", err)
			}
			if len(got.Notifications) != tc.want {
				t.Fatalf("len = %d, want %d", len(got.Notifications), tc.want)
			}
			if tc.want > 0 {
				if got.Notifications[0].ID != "n1" || got.Notifications[0].Priority != "high" {
					t.Errorf("unexpected notification: %+v", got.Notifications[0])
				}
			}
		})
	}
}

func TestDecodePendingNextPollAfter(t *testing.T) {
	// 这是 server/internal/api/pullResponse 的真实形状。
	in := `{"notifications":[{"id":"n1","priority":"urgent"}],"status":{"state":"working"},` +
		`"window":{"open":false},"nextPollAfterSeconds":45,"serverTime":"2026-12-06T12:00:00Z"}`
	got, err := DecodePending([]byte(in))
	if err != nil {
		t.Fatalf("DecodePending: %v", err)
	}
	if len(got.Notifications) != 1 || got.Notifications[0].ID != "n1" {
		t.Fatalf("notifications = %+v", got.Notifications)
	}
	if got.NextPollAfter != 45*time.Second {
		t.Errorf("NextPollAfter = %v, want 45s", got.NextPollAfter)
	}

	// 没有该字段时为零值。
	plain, err := DecodePending([]byte(`{"notifications":[]}`))
	if err != nil {
		t.Fatalf("DecodePending: %v", err)
	}
	if plain.NextPollAfter != 0 {
		t.Errorf("NextPollAfter = %v, want 0", plain.NextPollAfter)
	}
}

func TestNotificationTimeBoundariesParseAsInstants(t *testing.T) {
	// 2026-12-31 23:59:59 和 2027-01-31 23:59:59 是 Asia/Shanghai 的跨天/跨月前一秒。
	// server 输出 UTC，客户端解析后必须保留同一瞬时，按本地时区展示/判断时才能落回正确日期。
	in := `{"notifications":[{"id":"n-boundary","title":"T","createdAt":"2026-12-31T15:59:59Z","expiresAt":"2027-01-31T15:59:59Z"}]}`
	got, err := DecodePending([]byte(in))
	if err != nil {
		t.Fatalf("DecodePending: %v", err)
	}
	if len(got.Notifications) != 1 {
		t.Fatalf("len = %d", len(got.Notifications))
	}
	n := got.Notifications[0]
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	if got := n.CreatedAt.In(shanghai).Format("2006-01-02 15:04:05"); got != "2026-12-31 23:59:59" {
		t.Errorf("createdAt in Asia/Shanghai = %q", got)
	}
	if n.ExpiresAt == nil {
		t.Fatal("expiresAt is nil")
	}
	if got := n.ExpiresAt.In(shanghai).Format("2006-01-02 15:04:05"); got != "2027-01-31 23:59:59" {
		t.Errorf("expiresAt in Asia/Shanghai = %q", got)
	}
	if !n.CreatedAt.Equal(time.Date(2026, 12, 31, 15, 59, 59, 0, time.UTC)) {
		t.Errorf("createdAt instant = %s", n.CreatedAt.Format(time.RFC3339Nano))
	}
}

func TestDecodePendingRejectsGarbage(t *testing.T) {
	for _, in := range []string{`"nope"`, `123`, `[1,2`} {
		if _, err := DecodePending([]byte(in)); err == nil {
			t.Errorf("DecodePending(%q) = nil error, want error", in)
		}
	}
}

func TestNotificationDisplayText(t *testing.T) {
	n := Notification{SourceAgent: "Dot"}
	title, body := n.DisplayText()
	if title != "Dot" {
		t.Errorf("title = %q", title)
	}
	if !strings.Contains(body, "Dot") {
		t.Errorf("body = %q", body)
	}

	n = Notification{}
	title, _ = n.DisplayText()
	if title == "" {
		t.Error("title should never be empty")
	}
}

func TestNewAckMatchesServer(t *testing.T) {
	ack := NewAck(AckStateDelivered, "")
	raw, err := json.Marshal(ack)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(raw) != `{"state":"delivered"}` {
		t.Errorf("ack json = %s, want only state", raw)
	}

	failed := NewAck(AckStateFailed, "balloon failed")
	raw, err = json.Marshal(failed)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"error":"balloon failed"`) {
		t.Errorf("ack json = %s", raw)
	}
}

func TestDecodeGatewayStatusContributions(t *testing.T) {
	data := []byte(`{
		"deviceCount": 2,
		"computedAt": "2026-12-11T12:00:00Z",
		"serverTime": "2026-12-11T12:00:01Z",
		"deviceContributions": [{
			"deviceId": "win-1",
			"observedAt": "2026-12-11T11:59:58Z",
			"weight": 0.75,
			"inferredState": "working",
			"contributionReason": "primary_state"
		}]
	}`)
	st, err := DecodeGatewayStatus(data)
	if err != nil {
		t.Fatal(err)
	}
	if st.DeviceCount != 2 || !st.HasDeviceContributions || len(st.DeviceContributions) != 1 {
		t.Fatalf("status = %+v", st)
	}
	c, ok := st.ContributionFor("win-1")
	if !ok || c.Weight != 0.75 || c.ContributionReason != "primary_state" || c.InferredState != "working" {
		t.Fatalf("contribution = %+v present=%v", c, ok)
	}
	if _, ok := st.ContributionFor("other"); ok {
		t.Fatal("unexpected contribution for another device")
	}
}

func TestDecodeGatewayStatusDistinguishesMissingAndEmptyContributions(t *testing.T) {
	oldServer, err := DecodeGatewayStatus([]byte(`{"deviceCount":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if oldServer.HasDeviceContributions {
		t.Fatal("missing deviceContributions must mean old server")
	}
	newEmpty, err := DecodeGatewayStatus([]byte(`{"deviceCount":1,"deviceContributions":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !newEmpty.HasDeviceContributions || len(newEmpty.DeviceContributions) != 0 {
		t.Fatalf("explicit empty contributions not preserved: %+v", newEmpty)
	}
}
