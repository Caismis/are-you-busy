package settings

import "testing"

func TestComputeLayoutDPI96(t *testing.T) {
	lay := ComputeLayout(96)
	if lay.ClientWidth != 590 {
		t.Errorf("ClientWidth = %d, want 590", lay.ClientWidth)
	}
	if lay.ClientHeight < 400 || lay.ClientHeight > 700 {
		t.Errorf("ClientHeight = %d, want 400..700", lay.ClientHeight)
	}
	if len(lay.Labels) != fieldCount || len(lay.Inputs) != fieldCount {
		t.Fatalf("labels/inputs = %d/%d, want %d", len(lay.Labels), len(lay.Inputs), fieldCount)
	}

	var prevY int32
	for f := Field(0); f < Field(fieldCount); f++ {
		label, input := lay.Labels[f], lay.Inputs[f]
		if label.X != 16 || label.W != 210 {
			t.Errorf("field %d label = %+v", f, label)
		}
		if input.X <= label.X+label.W {
			t.Errorf("field %d input overlaps label: %+v %+v", f, label, input)
		}
		if input.X+input.W != lay.ClientWidth-16 {
			t.Errorf("field %d input right edge = %d", f, input.X+input.W)
		}
		if label.Y <= prevY && f > 0 {
			t.Errorf("field %d not below previous row (%d <= %d)", f, label.Y, prevY)
		}
		prevY = label.Y
	}

	// Token 提示必须位于 Token 行和下一行之间。
	if lay.TokenNote.Y <= lay.Inputs[FieldToken].Y+lay.Inputs[FieldToken].H {
		t.Error("token note is not below the token row")
	}
	if lay.TokenNote.Y+lay.TokenNote.H >= lay.Inputs[FieldDevice].Y {
		t.Error("token note overlaps the device row")
	}

	// 区块顺序：字段 → 测试结果 → 状态 → 反馈 → 按钮。
	if !(lay.TestResult.Y > lay.TokenNote.Y && lay.Status.Y > lay.TestResult.Y &&
		lay.Message.Y > lay.Status.Y) {
		t.Error("section order is wrong")
	}
	for id, r := range lay.Buttons {
		if r.X < 0 || r.X+r.W > lay.ClientWidth || r.Y+r.H > lay.ClientHeight {
			t.Errorf("button %d out of bounds: %+v (client %dx%d)", id, r, lay.ClientWidth, lay.ClientHeight)
		}
	}
	if len(lay.Buttons) != 4 {
		t.Errorf("buttons = %d, want 4", len(lay.Buttons))
	}
}

func TestComputeLayoutScalesWithDPI(t *testing.T) {
	base := ComputeLayout(96)
	hi := ComputeLayout(144)
	if hi.Scale != 1.5 {
		t.Errorf("scale = %v, want 1.5", hi.Scale)
	}
	if hi.ClientWidth != 885 {
		t.Errorf("width = %d, want 885", hi.ClientWidth)
	}
	wantH := int32(float64(base.ClientHeight) * 1.5)
	if diff := hi.ClientHeight - wantH; diff < -2 || diff > 2 {
		t.Errorf("height = %d, want about %d", hi.ClientHeight, wantH)
	}
	if hi.RowHeight != 32 {
		t.Errorf("RowHeight = %d, want 32", hi.RowHeight)
	}

	// 无效 DPI 回退 96。
	if lay := ComputeLayout(0); lay.DPI != 96 || lay.ClientWidth != 590 {
		t.Errorf("fallback layout = %+v", lay)
	}
}
