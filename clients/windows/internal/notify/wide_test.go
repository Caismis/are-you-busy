package notify

import (
	"testing"
	"unicode/utf16"
)

func decodeWide(dst []uint16) string {
	for i, v := range dst {
		if v == 0 {
			dst = dst[:i]
			break
		}
	}
	return string(utf16.Decode(dst))
}

func TestCopyWideBasic(t *testing.T) {
	buf := make([]uint16, 8)
	copyWide(buf, "hello")
	if got := decodeWide(buf); got != "hello" {
		t.Errorf("got %q", got)
	}
	if buf[5] != 0 {
		t.Error("buffer should be NUL terminated")
	}
}

func TestCopyWideTruncates(t *testing.T) {
	buf := make([]uint16, 8)
	copyWide(buf, "0123456789")
	got := decodeWide(buf)
	if got != "0123456" {
		t.Errorf("got %q, want 7 chars (8 cells incl NUL)", got)
	}
}

func TestCopyWideDoesNotSplitSurrogatePair(t *testing.T) {
	// 每个 emoji 占 2 个 UTF-16 单元；缓冲区 6 单元 → 最多 5 单元 + NUL，
	// 5 是奇数，必须退到 4（两个完整 emoji）。
	buf := make([]uint16, 6)
	copyWide(buf, "😀😀😀")
	got := decodeWide(buf)
	if got != "😀😀" {
		t.Errorf("got %q, want two emoji", got)
	}
}

func TestCopyWideChinese(t *testing.T) {
	buf := make([]uint16, 64)
	long := ""
	for i := 0; i < 100; i++ {
		long += "通"
	}
	copyWide(buf, long)
	got := decodeWide(buf)
	if len([]rune(got)) != 63 {
		t.Errorf("got %d runes, want 63", len([]rune(got)))
	}
}

func TestCopyWideEmpty(t *testing.T) {
	buf := make([]uint16, 4)
	copyWide(buf, "")
	if buf[0] != 0 {
		t.Error("empty string should leave NUL at index 0")
	}
}
