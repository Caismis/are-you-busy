package presence

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/attention-gateway/server/internal/store"
)

// BenchmarkPresenceFusion30Devices 测量 30 台设备、每台 100 条历史信号时一次状态融合的成本。
// 历史量很重要：presence 只应读取每台设备最新观测，不应随 raw_signals 总量线性退化。
func BenchmarkPresenceFusion30Devices(b *testing.B) {
	st, err := store.Open(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	payload := []byte(`{"screenLocked":false,"idleSeconds":3,"inputActive":true,"foregroundApp":"editor","foregroundCategory":"work"}`)
	var signals []store.Signal
	for device := 0; device < 30; device++ {
		for sample := 0; sample < 100; sample++ {
			signals = append(signals, store.Signal{
				DeviceID:   fmt.Sprintf("device-%02d", device),
				Platform:   map[bool]string{true: "android", false: "windows"}[device%2 == 0],
				ObservedAt: base.Add(-time.Duration(sample) * time.Second),
				ReceivedAt: base.Add(-time.Duration(sample) * time.Second),
				Payload:    payload,
			})
		}
	}
	if err := st.RecordSignals(ctx, signals); err != nil {
		b.Fatal(err)
	}
	svc := NewService(&StoreSource{St: st}, Config{}).WithClock(func() time.Time { return base })

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		status, err := svc.ComputeAt(ctx, base)
		if err != nil {
			b.Fatal(err)
		}
		if status.State == "" {
			b.Fatal("empty fused state")
		}
	}
}
