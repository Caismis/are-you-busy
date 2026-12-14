package notify

import "sync"

// 气球点击判定的平台无关部分。
//
// Shell_NotifyIcon 的回调消息约定（winuser.h / shellapi.h）：
//   - 消息号是 NOTIFYICONDATA.uCallbackMessage，本客户端固定用 WM_USER+1；
//   - lParam 的低 16 位是通知事件码，用户点击气球是 NIN_BALLOONUSERCLICK (0x0405)；
//     高位在 x64 上可能带有符号扩展/零填充以外的垃圾位，必须只取低 16 位。
//
// 这些常量与位解码是纯粹的 wire 协议逻辑，与 Win32 句柄无关，因此刻意放在
// 没有 build tag 的文件里：CI 在 Linux 上就能跑到这部分测试。真正只能在
// Windows 上验证的只剩 wndProc 的接线（消息真的到达隐藏窗口）和 shell 本身
// 是否真的渲染气泡、把物理点击翻译成 NIN_BALLOONUSERCLICK。
const (
	wmAppNotify         = 0x0400 + 1 // WM_USER + 1
	ninBalloonUserClick = 0x0405
)

// clickActivation 保存「当前气泡对应哪条通知、点击后调谁」。
// 独立的细粒度锁即可：它与托盘句柄/图标生命周期没有需要共同保护的不变量。
type clickActivation struct {
	mu        sync.Mutex
	currentID string
	activated func(string)
}

func (c *clickActivation) setCurrent(id string) {
	c.mu.Lock()
	c.currentID = id
	c.mu.Unlock()
}

func (c *clickActivation) setCallback(fn func(string)) {
	c.mu.Lock()
	c.activated = fn
	c.mu.Unlock()
}

// dispatch 处理一条托盘回调消息。返回值表示这条消息是否是气球点击事件
// （无论是否真的有回调被触发）；是点击事件时 wndProc 不应再走默认处理之外的逻辑。
func (c *clickActivation) dispatch(msg uint32, lparam uintptr) bool {
	if msg != wmAppNotify || uint32(lparam)&0xFFFF != ninBalloonUserClick {
		return false
	}
	c.mu.Lock()
	id := c.currentID
	cb := c.activated
	c.mu.Unlock()
	if cb != nil && id != "" {
		go cb(id)
	}
	return true
}
