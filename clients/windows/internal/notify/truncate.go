package notify

import "unicode/utf16"

// 托盘气泡的硬缓冲限制（NOTIFYICONDATAW，UTF-16 码元，含 NUL 减一）。
// szInfo [256]uint16、szInfoTitle [64]uint16 —— 这是真实系统限制，不是经验值。
const (
	balloonBodyUnits  = 255
	balloonTitleUnits = 63
)

// truncateBalloon 把 s 截到 budget 个 UTF-16 码元以内；超限时末尾追加省略号，
// 让用户能分辨「发送者写完了」和「被系统缓冲区截掉」——静默截断是有损的，
// 而 Windows 客户端没有任何路径能看全文（点击通知只 ack read，不打开详情）。
//
// 执行顺序不能反：先把正文按代理对安全地截到 budget-1 码元，再追加 …（U+2026，
// 占 1 码元）。如果先加省略号再做代理对回退，回退可能把省略号当作可截内容吃掉，
// 或者省略号与半个代理对相邻产生乱码。空省略号（budget<=1）时退化为纯截断。
func truncateBalloon(s string, budget int) string {
	if budget <= 0 {
		return ""
	}
	u := utf16.Encode([]rune(s))
	if len(u) <= budget {
		return s
	}
	if budget == 1 {
		return string(utf16.Decode(u[:1]))
	}
	content := u[:budget-1]
	// 不劈代理对：末尾是高位代理则再退一个码元。
	if len(content) > 0 && content[len(content)-1] >= 0xD800 && content[len(content)-1] <= 0xDBFF {
		content = content[:len(content)-1]
	}
	out := make([]uint16, 0, budget)
	out = append(out, content...)
	out = append(out, '…')
	return string(utf16.Decode(out))
}
