package settings

// 视觉层：把 docs/DESIGN.md 的语义色与尺度写成 MyGo 样式。
//
// 三个原则：
//  1. 跟随系统深浅色：所有颜色都是 s.LightDark 成对定义的，由 MyGo 的主题在绘制时解析；
//  2. 三层视觉：背景 → 卡片 → 控件，不叠阴影、不加渐变；
//  3. 状态色只用在状态点和文字上，不铺满卡片背景（危险区只用极淡的着色）。

import (
	s "github.com/egoist/mygo/style"
)

var (
	// 色板。
	colAccent      = s.LightDark(s.Hex(hexAccent), s.Hex(hexAccentDark))
	colAccentHover = s.LightDark(s.Hex(hexAccentHover), s.Hex(hexAccentHoverD))
	colSuccess     = s.LightDark(s.Hex(hexSuccess), s.Hex(hexSuccessDark))
	colWarning     = s.LightDark(s.Hex(hexWarning), s.Hex(hexWarningDark))
	colDanger      = s.LightDark(s.Hex(hexDanger), s.Hex(hexDangerDark))
	colBackground  = s.LightDark(s.Hex(hexBackground), s.Hex(hexBackgroundDark))
	colCard        = s.LightDark(s.Hex(hexCard), s.Hex(hexCardDark))
	colControl     = s.LightDark(s.Hex(hexControl), s.Hex(hexControlDark))
	colBorder      = s.LightDark(s.Hex(hexBorder), s.Hex(hexBorderDark))
	colText        = s.LightDark(s.Hex(hexText), s.Hex(hexTextDark))
	colTextMuted   = s.LightDark(s.Hex(hexTextMuted), s.Hex(hexTextMutedDark))
	colDangerTint  = s.LightDark(s.Hex(hexDangerTint), s.Hex(hexDangerTintDark))
)

// 结构样式：窗口背景、分组卡片、两栏行。
var (
	// stPage 是窗口根容器：浅灰底，内容整体可随窗口拉伸。
	stPage = s.Of(s.Background(colBackground), s.Height(s.Fill))

	// stCard 是分组卡片：白底、8px 圆角、1px 描边、无阴影。
	stCard = s.Of(
		s.Background(colCard),
		s.Radius(radiusCard),
		s.BorderWidth(1),
		s.BorderColor(colBorder),
		s.Padding(space4, space4, space4, space4),
		s.Gap(space3),
	)

	// stDangerCard 是危险区卡片：卡片底色上叠一层极淡的红色，不用满红。
	stDangerCard = s.Of(stCard, s.Background(colDangerTint), s.BorderColor(colDanger))

	// stRow 是「左说明 / 右控件」的两栏行（Windows 端按 Fluent 2 走两栏）。
	stRow = s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Start),
		s.Gap(columnGap),
	)

	// stTextColumn 是左栏：标题 + 一句说明。
	stTextColumn = s.Of(s.Width(textColumnWidth), s.NoShrink(true), s.Gap(space1))

	// stControlColumn 是右栏：控件在这里按内容宽度排列。
	stControlColumn = s.Of(s.Grow(1), s.MinWidth(0), s.Gap(space2))

	// 排版。
	stGroupTitle = s.Of(s.FontSize(fontSmall), s.FontWeight(s.Semibold), s.TextColor(colText))
	stGroupDesc  = s.Of(s.FontSize(fontAux), s.TextColor(colTextMuted), s.MaxWidth(s.Px(descriptionMaxW)))
	stItemTitle  = s.Of(s.FontSize(fontBody), s.FontWeight(s.Semibold), s.TextColor(colText))
	stItemDesc   = s.Of(s.FontSize(fontAux), s.TextColor(colTextMuted), s.LineHeight(1.35))
	stMuted      = s.Of(s.FontSize(fontAux), s.TextColor(colTextMuted))
	stHint       = s.Of(s.FontSize(fontAux), s.TextColor(colTextMuted), s.LineHeight(1.35))
	stPlain      = s.Of(s.FontSize(fontBody), s.TextColor(colText))
	stNextStep   = s.Of(s.FontSize(fontBody), s.FontWeight(s.Medium), s.LineHeight(1.3))
)

// 控件样式：统一 32px 高、6px 圆角、白底 + 1px 描边，焦点用 2px 强调色。
var (
	stControlFrame = s.Of(
		s.Height(controlHeight),
		s.MinWidth(s.Px(0)),
		s.BorderWidth(1),
		s.BorderColor(colBorder),
		s.Radius(radiusControl),
		s.Background(colControl),
		s.Hover(s.BorderColor(colBorder)),
		s.FocusWithin(s.BorderWidth(2), s.BorderColor(colAccent)),
	)

	stInput = s.Of(
		stControlFrame,
		s.Width(s.Fill),
		s.MaxWidth(s.Px(controlMaxWidth)),
		s.Padding(0, space2, 0, space2),
		s.FontSize(fontBody),
	)

	// stTokenField 是「输入框 + 眼睛按钮」的一行。
	stTokenRow = s.Of(s.Direction(s.Horizontal), s.Gap(space2), s.Align(s.Center))

	stEyeButton = s.Of(
		s.Width(controlHeight),
		s.Height(controlHeight),
		s.Radius(radiusControl),
		s.BorderWidth(1),
		s.BorderColor(colBorder),
		s.Background(colControl),
		s.Hover(s.Background(colBackground)),
	)

	// stLockedValue 显示被环境变量/命令行固定时的只读值。
	stLockedValue = s.Of(
		s.Padding(space1, space2, space1, space2),
		s.Radius(radiusControl),
		s.Background(colBackground),
		s.BorderWidth(1),
		s.BorderColor(colBorder),
		s.MaxWidth(s.Px(controlMaxWidth)),
		s.FontSize(fontBody),
		s.TextColor(colText),
	)

	// 按钮：默认 32px 高、6px 圆角；主按钮用强调色。
	stButton = s.Of(s.Height(controlHeight), s.Radius(radiusControl), s.Padding(0, space3, 0, space3), s.FontSize(fontBody))

	stPrimaryButton = s.Of(
		stButton,
		s.Background(colAccent),
		s.TextColor(s.LightDark(s.Hex("#FFFFFF"), s.Hex("#0A1A26"))),
		s.Hover(s.Background(colAccentHover)),
		s.Focused(s.FontWeight(s.Semibold)),
	)

	stDangerButton = s.Of(
		stButton,
		s.BorderWidth(1),
		s.BorderColor(colDanger),
		s.Background(colCard),
		s.TextColor(colDanger),
		s.Hover(s.Background(colDangerTint)),
	)

	// stIntervalCard 是采集节奏里的三个间隔卡片（同类项成组）。
	stIntervalCard = s.Of(
		s.BorderWidth(1),
		s.BorderColor(colBorder),
		s.Radius(radiusCard),
		s.Padding(space3, space3, space3, space3),
		s.Gap(space2),
		s.Background(colBackground),
	)
)

// stStatusDot 是状态条左侧的语义色圆点：颜色由状态决定，旁边一定有文字。
func stStatusDot(color s.Color) s.Attr {
	return s.Of(
		s.Width(statusDotSize),
		s.Height(statusDotSize),
		s.Radius(statusDotSize/2),
		s.Background(color),
		s.NoShrink(true),
	)
}

// statusDotColor 把状态映射成圆点颜色：绿正常、红断连、黄警告、灰等待。
func statusDotColor(c StatusColor) s.Color {
	switch c {
	case StatusOk:
		return colSuccess
	case StatusBad:
		return colDanger
	case StatusWarn:
		return colWarning
	default:
		return colTextMuted
	}
}

// statusTextColor 让结论文字也带一点点状态语义（仍保持可读的正文颜色）。
func statusTextColor(c StatusColor) s.Color {
	switch c {
	case StatusOk:
		return colSuccess
	case StatusBad:
		return colDanger
	case StatusWarn:
		return colWarning
	default:
		return colTextMuted
	}
}
