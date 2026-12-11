package settings

// 视觉语言：与 docs/DESIGN.md 和 WebUI 保持同一套设计语言。
//
// 这里只放「取值」：颜色、间距、圆角、字号的语义常量。
// 用到 MyGo 的具体样式（s.Padding(...) 等）放在 visual.go 里，
// 这样本文件可以在 Linux 上直接做单元测试（核对色值与规范一致）。

// 语义色。深浅两套颜色用 s.LightDark 成对定义；本文件保存规范里的十六进制值，
// 供单元测试核对，避免有人随手改色而偏离规范。
const (
	// 强调色（Windows 原生蓝）。
	hexAccent       = "#0F6CBD"
	hexAccentDark   = "#479EF5"
	hexAccentHover  = "#0B5AA0" // 浅色主题下强调色的悬停色（比基准深一档）
	hexAccentHoverD = "#7AB6F8"

	// 语义状态色。
	hexSuccess     = "#14743A"
	hexSuccessDark = "#4ADE80"
	hexWarning     = "#B45309"
	hexWarningDark = "#FBBF24"
	hexDanger      = "#B91C1C"
	hexDangerDark  = "#F87171"

	// 背景、卡片、控件、描边、文字。
	hexBackground     = "#F5F5F5"
	hexBackgroundDark = "#141414"
	hexCard           = "#FFFFFF"
	hexCardDark       = "#1E1E1E"
	hexControl        = "#FFFFFF"
	hexControlDark    = "#2A2A2A"
	hexBorder         = "#E0E0E0"
	hexBorderDark     = "#333333"
	hexText           = "#1A1A1A"
	hexTextDark       = "#EDEDED"
	hexTextMuted      = "#666666"
	hexTextMutedDark  = "#A0A0A0"

	// 危险区专用的淡底色（不铺满，只做卡片底色的极浅着色）。
	hexDangerTint     = "#FDF2F2"
	hexDangerTintDark = "#2A1717"
)

// 基础尺度（DIP）。
const (
	space1 = 4.0
	space2 = 8.0
	space3 = 12.0
	space4 = 16.0
	space6 = 24.0
	space8 = 32.0

	radiusControl = 6.0
	radiusCard    = 8.0

	controlHeight = 32.0

	fontAux   = 12.0
	fontBody  = 14.0
	fontSmall = 16.0
	fontTitle = 20.0

	// 设置窗口的默认尺寸（DIP）：两栏布局，左说明右控件。
	windowWidth  = 760
	windowHeight = 720
	windowMinW   = 560
	windowMinH   = 480

	// 说明栏宽度与控件栏之间的间距。
	textColumnWidth = 260.0
	columnGap       = 24.0
	controlMaxWidth = 360.0
	descriptionMaxW = 300.0
	statusDotSize   = 8.0
)
