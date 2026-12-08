package settings

import (
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
)

// ticker 是「每秒更新一次」的时钟：状态条里「最近上报 N 秒前」这类
// 相对时间用它驱动，窗口能自己走，不需要外部定时器。
type ticker struct {
	sig *ui.Signal[time.Time]
	// onTick 在每次推进后调用（面板用它刷新 live 快照）。
	onTick func()
}

// newClock 构造一个每秒推进的时钟。
//
// 用 ui.Context.After 排定时器（测试里是 Tester 的虚拟时钟），因此测试里
// 不需要 sleep：tt.Advance 就会推进它。
func newClock(now func() time.Time, onTick func()) *ticker {
	sig := ui.NewSignal(now())
	var mu sync.Mutex
	stopped := false
	var tick func()
	tick = func() {
		ui.Current().After(time.Second, func() {
			mu.Lock()
			stop := stopped
			mu.Unlock()
			if stop {
				return
			}
			sig.Set(now())
			if onTick != nil {
				onTick()
			}
			tick()
		})
	}
	tick()
	ui.OnCleanup(func() {
		mu.Lock()
		stopped = true
		mu.Unlock()
	})
	return &ticker{sig: sig, onTick: onTick}
}

// Get 返回当前时间（绑定用）。
func (t *ticker) Get() time.Time { return t.sig.Get() }

// Peek 返回当前时间（不建立依赖）。
func (t *ticker) Peek() time.Time { return t.sig.Peek() }
