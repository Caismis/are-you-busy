package notify

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/attention-gateway/server/internal/store"
)

// BenchmarkClaimDue1000Queued30Devices 测量 1000 条排队通知下，30 台设备同时拉取一轮的墙钟时间。
// 每轮重新填充队列；计时只覆盖并发 pending pull，不覆盖数据准备。
func BenchmarkClaimDue1000Queued30Devices(b *testing.B) {
	st, err := store.Open(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	svc := New(st)
	ctx := context.Background()
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	reset := func() {
		if _, err := st.DB().ExecContext(ctx, `DELETE FROM notifications`); err != nil {
			b.Fatal(err)
		}
		tx, err := st.DB().BeginTx(ctx, nil)
		if err != nil {
			b.Fatal(err)
		}
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO notifications (id, source_agent, title, body, priority, delivery_policy, category, state,
			  target_device, deliver_after, expires_at, scheduled_for, delivered_at, delivery_confirmed_at,
			  read_at, dismissed_at, attempts, last_error, metadata, created_at, updated_at)
			VALUES (?, 'bench-agent', ?, '', ?, 'immediate', '', 'queued', '', NULL, NULL, NULL, NULL, NULL, NULL, NULL, 0, '', NULL, ?, ?)`)
		if err != nil {
			b.Fatal(err)
		}
		priorities := []string{"low", "normal", "high", "urgent"}
		for i := 0; i < 1000; i++ {
			ts := store.FormatTime(base.Add(time.Duration(i) * time.Millisecond))
			if _, err := stmt.ExecContext(ctx, fmt.Sprintf("bench-%04d", i), fmt.Sprintf("bench notification %04d", i), priorities[i%len(priorities)], ts, ts); err != nil {
				b.Fatal(err)
			}
		}
		if err := stmt.Close(); err != nil {
			b.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			b.Fatal(err)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		reset()
		b.StartTimer()

		var wg sync.WaitGroup
		for device := 0; device < 30; device++ {
			wg.Add(1)
			go func(device int) {
				defer wg.Done()
				claimed, err := svc.ClaimDue(ctx, base.Add(time.Minute), fmt.Sprintf("device-%02d", device), 20, nil)
				if err != nil {
					b.Error(err)
					return
				}
				if len(claimed) != 20 {
					b.Errorf("device-%02d claimed %d, want 20", device, len(claimed))
				}
			}(device)
		}
		wg.Wait()
	}
}
