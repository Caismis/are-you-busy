package notify

import "unicode/utf16"

// copyWide 把字符串（截断后）编码成 UTF-16 写入固定长度缓冲区，并补 NUL。
//
// 这个函数与平台无关，放在这里是为了能在 Linux/CI 上单测截断逻辑：
// 托盘气泡的 szInfoTitle 只有 64 个 UTF-16 单元，szInfo 只有 256 个，
// 中文标题很容易超长，截断时不能把代理对（emoji 等）劈成两半。
func copyWide(dst []uint16, s string) {
	if len(dst) == 0 {
		return
	}
	u := utf16.Encode([]rune(s))
	if len(u) > len(dst)-1 {
		u = u[:len(dst)-1]
		// 不要截断半个代理对。
		if len(u) > 0 && u[len(u)-1] >= 0xD800 && u[len(u)-1] <= 0xDBFF {
			u = u[:len(u)-1]
		}
	}
	n := copy(dst, u)
	dst[n] = 0
}
