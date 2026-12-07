package settings

import "math"

// 窗口布局常量，单位是 DIP（96 DPI 下的逻辑像素）。
//
// 坐标计算逻辑：
//   - 左侧固定宽度放标签，右侧剩余宽度放输入控件；
//   - 每行高度固定，Token 行下面插一条安全提示；
//   - 底部依次是测试结果、状态区、操作反馈、按钮行；
//   - 所有坐标最后乘 dpi/96 得到物理像素，避免高分屏模糊/过小。
//
// 窗口不可调整大小：固定布局最简单，也不会因为拉伸导致控件错位。
const (
	layoutMargin      = 16.0
	layoutClientWidth = 590.0
	layoutLabelWidth  = 210.0
	layoutInputGap    = 8.0
	layoutRowHeight   = 21.0
	layoutRowGap      = 7.0
	layoutNoteHeight  = 28.0
	layoutNoteGap     = 6.0
	layoutSectionGap  = 8.0
	layoutResultH     = 40.0
	layoutStatusH     = 112.0
	layoutMessageH    = 16.0
	layoutButtonH     = 26.0
	layoutButtonW     = 112.0
	layoutTestButtonW = 128.0
)

// Rect 是控件的物理像素矩形。
type Rect struct {
	X int32
	Y int32
	W int32
	H int32
}

// Layout 是一次布局计算的完整结果。
type Layout struct {
	DPI          int
	Scale        float64
	ClientWidth  int32
	ClientHeight int32
	// RowHeight 是缩放后的单行高度，创建 ComboBox 时要用它算下拉高度。
	RowHeight int32

	Labels     map[Field]Rect
	Inputs     map[Field]Rect
	TokenNote  Rect
	TestResult Rect
	Status     Rect
	Message    Rect
	Buttons    map[ControlID]Rect
}

// ComputeLayout 按 DPI 计算窗口客户区和每个控件的位置。
func ComputeLayout(dpi int) Layout {
	if dpi <= 0 {
		dpi = 96
	}
	scale := float64(dpi) / 96
	// s 把 DIP 坐标转成物理像素，四舍五入保证相邻控件不会因为取整重叠。
	s := func(v float64) int32 { return int32(math.Round(v * scale)) }

	contentW := layoutClientWidth - 2*layoutMargin
	inputW := contentW - layoutLabelWidth - layoutInputGap
	inputX := layoutMargin + layoutLabelWidth + layoutInputGap

	lay := Layout{
		DPI:         dpi,
		Scale:       scale,
		ClientWidth: s(layoutClientWidth),
		RowHeight:   s(layoutRowHeight),
		Labels:      make(map[Field]Rect),
		Inputs:      make(map[Field]Rect),
		Buttons:     make(map[ControlID]Rect),
	}

	y := layoutMargin
	for f := Field(0); f < Field(fieldCount); f++ {
		lay.Labels[f] = Rect{X: s(layoutMargin), Y: s(y), W: s(layoutLabelWidth), H: s(layoutRowHeight)}
		lay.Inputs[f] = Rect{X: s(inputX), Y: s(y), W: s(inputW), H: s(layoutRowHeight)}
		y += layoutRowHeight + layoutRowGap
		if f == FieldToken {
			lay.TokenNote = Rect{X: s(layoutMargin), Y: s(y), W: s(contentW), H: s(layoutNoteHeight)}
			y += layoutNoteHeight + layoutNoteGap
		}
	}

	y += layoutSectionGap
	lay.TestResult = Rect{X: s(layoutMargin), Y: s(y), W: s(contentW), H: s(layoutResultH)}
	y += layoutResultH + layoutRowGap

	lay.Status = Rect{X: s(layoutMargin), Y: s(y), W: s(contentW), H: s(layoutStatusH)}
	y += layoutStatusH + layoutRowGap

	lay.Message = Rect{X: s(layoutMargin), Y: s(y), W: s(contentW), H: s(layoutMessageH)}
	y += layoutMessageH + layoutRowGap

	// 按钮行：测试连接靠左，其余靠右，方便「保存」成为默认动作。
	buttonY := y
	saveX := layoutClientWidth - layoutMargin - layoutButtonW
	cancelX := saveX - layoutInputGap - layoutButtonW
	defaultsX := cancelX - layoutInputGap - layoutButtonW
	lay.Buttons[ControlTestButton] = Rect{X: s(layoutMargin), Y: s(buttonY), W: s(layoutTestButtonW), H: s(layoutButtonH)}
	lay.Buttons[ControlSaveButton] = Rect{X: s(saveX), Y: s(buttonY), W: s(layoutButtonW), H: s(layoutButtonH)}
	lay.Buttons[ControlCancelButton] = Rect{X: s(cancelX), Y: s(buttonY), W: s(layoutButtonW), H: s(layoutButtonH)}
	lay.Buttons[ControlDefaultsButton] = Rect{X: s(defaultsX), Y: s(buttonY), W: s(layoutButtonW), H: s(layoutButtonH)}
	y += layoutButtonH + layoutMargin

	lay.ClientHeight = s(y)
	return lay
}
