package notify

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

func TestTruncateBalloonShortTextUnchanged(t *testing.T) {
	s := "短文本 no truncation"
	if got := truncateBalloon(s, balloonBodyUnits); got != s {
		t.Errorf("short text modified: %q", got)
	}
}

func TestTruncateBalloonExactFitUnchanged(t *testing.T) {
	// 恰好等于上限：不需要省略号，原样通过。
	s := strings.Repeat("a", balloonBodyUnits)
	if got := truncateBalloon(s, balloonBodyUnits); got != s {
		t.Errorf("exact-fit text modified: len %d want %d", utf16Len(got), balloonBodyUnits)
	}
	if got := truncateBalloon(s, balloonBodyUnits); strings.HasSuffix(got, "…") {
		t.Error("exact-fit should not gain ellipsis")
	}
}

func TestTruncateBalloonAddsEllipsisWithinBudget(t *testing.T) {
	s := strings.Repeat("x", 300)
	got := truncateBalloon(s, balloonBodyUnits)
	if !strings.HasSuffix(got, "…") {
		t.Errorf("truncated text must end with ellipsis, got tail %q", got[len(got)-4:])
	}
	if n := utf16Len(got); n > balloonBodyUnits {
		t.Errorf("result %d units exceeds budget %d", n, balloonBodyUnits)
	}
	// 254 内容码元 + 1 省略号 = 255。
	if n := utf16Len(got); n != balloonBodyUnits {
		t.Errorf("result = %d units, want exactly %d (budget-1 content + 1 ellipsis)", n, balloonBodyUnits)
	}
}

func TestTruncateBalloonDoesNotSplitSurrogatePair(t *testing.T) {
	// 构造：253 个 ASCII + 一个 emoji（2 码元，落在 254-255 位）+ 长尾。
	// budget-1 = 254 截断点正好落在 emoji 代理对中间，必须整体退掉 emoji。
	s := strings.Repeat("a", 253) + "😀" + strings.Repeat("b", 50)
	got := truncateBalloon(s, balloonBodyUnits)
	if strings.ContainsRune(got, '�') {
		t.Errorf("replacement char means split surrogate: %q", got[len(got)-6:])
	}
	if strings.Contains(got, "😀") {
		t.Error("half-surrogate emoji should be dropped entirely, not partially kept")
	}
	if !strings.HasSuffix(got, "…") {
		t.Error("must end with ellipsis")
	}
	// 253 个 a + … = 254 码元（emoji 整体退掉后不到 255）。
	if n := utf16Len(got); n != 254 {
		t.Errorf("result = %d units, want 254 (253 ascii + ellipsis)", n)
	}
}

func TestTruncateBalloonTitleBudget(t *testing.T) {
	s := strings.Repeat("标", 100)
	got := truncateBalloon(s, balloonTitleUnits)
	if n := utf16Len(got); n != balloonTitleUnits {
		t.Errorf("title result = %d units, want %d", n, balloonTitleUnits)
	}
	if !strings.HasSuffix(got, "…") {
		t.Error("title truncation must end with ellipsis")
	}
}

func TestTruncateBalloonZeroBudget(t *testing.T) {
	if got := truncateBalloon("abc", 0); got != "" {
		t.Errorf("zero budget = %q, want empty", got)
	}
}
