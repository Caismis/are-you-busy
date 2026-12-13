package notify

import (
	"testing"
	"time"
)

func TestBalloonClickDispatchFiresCallbackWithCurrentID(t *testing.T) {
	var c clickActivation
	c.setCurrent("n-42")
	fired := make(chan string, 1)
	c.setCallback(func(id string) { fired <- id })

	if !c.dispatch(wmAppNotify, ninBalloonUserClick) {
		t.Fatal("balloon click message was not recognized")
	}
	select {
	case id := <-fired:
		if id != "n-42" {
			t.Fatalf("callback got id %q, want n-42", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("callback did not fire")
	}
}

func TestBalloonClickDispatchDecodesLowWordOnly(t *testing.T) {
	// x64 上 lParam 高位可能带垃圾位；winuser.h 约定事件码只在低 16 位。
	// 0xDEAD0000|0x0405 必须仍识别为点击，否则 64 位 shell 下点击会静默丢失。
	var c clickActivation
	c.setCurrent("n-1")
	fired := make(chan string, 1)
	c.setCallback(func(id string) { fired <- id })

	lparam := uintptr(0xDEAD0000) | uintptr(ninBalloonUserClick)
	if !c.dispatch(wmAppNotify, lparam) {
		t.Fatal("click with garbage high bits in lParam was not recognized")
	}
	select {
	case <-fired:
	case <-time.After(2 * time.Second):
		t.Fatal("callback did not fire")
	}
}

func TestBalloonClickDispatchRejectsOtherMessages(t *testing.T) {
	var c clickActivation
	c.setCurrent("n-1")
	c.setCallback(func(id string) { t.Errorf("callback must not fire for non-click messages") })

	cases := map[string]struct {
		msg    uint32
		lparam uintptr
	}{
		"wrong message number":      {wmAppNotify + 1, ninBalloonUserClick},
		"balloon timeout not click": {wmAppNotify, 0x0404}, // NIN_BALLOONTIMEOUT
		"balloon hide not click":    {wmAppNotify, 0x0403}, // NIN_BALLOONHIDE
		"plain select not click":    {wmAppNotify, 0x0400}, // NIN_SELECT
		"zero":                      {0, 0},
	}
	for name, tc := range cases {
		if c.dispatch(tc.msg, tc.lparam) {
			t.Errorf("%s: dispatch returned true for a non-click message", name)
		}
	}
}

func TestBalloonClickDispatchNoFireWithoutIDOrCallback(t *testing.T) {
	// 点击消息本身仍应被识别（返回 true，wndProc 正确吞掉它），
	// 但没有当前通知或没注册回调时绝不能调用回调。
	var c clickActivation
	called := false
	c.setCallback(func(id string) { called = true })
	if !c.dispatch(wmAppNotify, ninBalloonUserClick) {
		t.Fatal("click message should be recognized even without a current notification")
	}
	time.Sleep(50 * time.Millisecond)
	if called {
		t.Fatal("callback fired despite empty current id")
	}

	var bare clickActivation
	bare.setCurrent("n-7")
	if !bare.dispatch(wmAppNotify, ninBalloonUserClick) {
		t.Fatal("click message should be recognized even without a callback")
	}
}

func TestBalloonClickCallbackIsAsync(t *testing.T) {
	// wndProc 跑在窗口消息线程上：同步执行网络 ACK 会冻结托盘/窗口消息循环，
	// 所以 dispatch 必须异步调用回调。用阻塞回调验证 dispatch 立即返回。
	var c clickActivation
	c.setCurrent("n-1")
	release := make(chan struct{})
	started := make(chan struct{})
	c.setCallback(func(id string) {
		close(started)
		<-release
	})
	c.dispatch(wmAppNotify, ninBalloonUserClick)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("callback never started")
	}
	// dispatch 已经返回（否则本测试根本执行不到这里），关闭释放通道收尾。
	close(release)
}
