package spool

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/attention-gateway/client-windows/internal/protocol"
)

func testSignal(i int) protocol.Signal {
	return protocol.NewSignal("win-test", protocol.SignalPayload{
		IdleSeconds:        i,
		ForegroundApp:      "Code.exe",
		ForegroundCategory: "work",
	}, time.Date(2026, 12, 6, 12, 0, i, 0, time.UTC))
}

func openSpool(t *testing.T, max int) (*Spool, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nested", "signals.jsonl")
	s, err := Open(path, max)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, path
}

func TestAddPendingDrop(t *testing.T) {
	s, _ := openSpool(t, 10)
	for i := 0; i < 3; i++ {
		if err := s.Add(testSignal(i)); err != nil {
			t.Fatalf("Add: %v", err)
		}
	}
	if s.Len() != 3 {
		t.Fatalf("Len = %d", s.Len())
	}
	pending := s.Pending()
	if len(pending) != 3 || pending[0].Signals.IdleSeconds != 0 || pending[2].Signals.IdleSeconds != 2 {
		t.Fatalf("unexpected pending: %+v", pending)
	}
	if err := s.Drop(2); err != nil {
		t.Fatalf("Drop: %v", err)
	}
	if s.Len() != 1 || s.Pending()[0].Signals.IdleSeconds != 2 {
		t.Fatalf("after drop: %+v", s.Pending())
	}
	if err := s.Drop(5); err != nil {
		t.Fatalf("Drop all: %v", err)
	}
	if s.Len() != 0 {
		t.Fatalf("Len = %d, want 0", s.Len())
	}
	// 清空走的截断路径，文件内容也必须真的清掉。
	raw, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(raw) != 0 {
		t.Fatalf("file should be empty after draining, got %q", raw)
	}
}

func TestPersistenceAcrossReopen(t *testing.T) {
	s, path := openSpool(t, 10)
	if err := s.Add(testSignal(7)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	s2, err := Open(path, 10)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()
	pending := s2.Pending()
	if len(pending) != 1 || pending[0].Signals.IdleSeconds != 7 {
		t.Fatalf("pending after reopen: %+v", pending)
	}
	// 重新打开后仍然可以继续追加。
	if err := s2.Add(testSignal(8)); err != nil {
		t.Fatalf("Add after reopen: %v", err)
	}
	if s2.Len() != 2 {
		t.Fatalf("Len = %d", s2.Len())
	}
}

func TestOverflowDropsOldest(t *testing.T) {
	s, path := openSpool(t, 3)
	for i := 0; i < 5; i++ {
		if err := s.Add(testSignal(i)); err != nil {
			t.Fatalf("Add: %v", err)
		}
	}
	pending := s.Pending()
	if len(pending) != 3 {
		t.Fatalf("Len = %d, want 3", len(pending))
	}
	if pending[0].Signals.IdleSeconds != 2 || pending[2].Signals.IdleSeconds != 4 {
		t.Fatalf("unexpected pending: %+v", pending)
	}
	// 落盘内容也必须是裁剪后的。
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if n := strings.Count(string(raw), "\n"); n != 3 {
		t.Fatalf("file has %d lines, want 3", n)
	}
	if !strings.Contains(string(raw), `"idleSeconds":4`) {
		t.Error("newest signal missing from file")
	}
}

func TestCorruptLinesSkipped(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "signals.jsonl")
	content := `{"deviceId":"win-test","platform":"windows","observedAt":"2026-12-06T12:00:00Z","signals":{}}` + "\n" +
		"not json\n" +
		`{"deviceId":"","signals":{}}` + "\n" +
		"\n" +
		`{"deviceId":"win-test","platform":"windows","observedAt":"2026-12-06T12:01:00Z","signals":{"idleSeconds":5}}` + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	s, err := Open(path, 10)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	if s.Len() != 2 {
		t.Fatalf("Len = %d, want 2", s.Len())
	}
}

func TestOpenValidation(t *testing.T) {
	if _, err := Open("", 10); err == nil {
		t.Error("expected error for empty path")
	}
	if _, err := Open(filepath.Join(t.TempDir(), "x.jsonl"), 0); err == nil {
		t.Error("expected error for zero max")
	}
}

func TestClosedSpool(t *testing.T) {
	s, _ := openSpool(t, 5)
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.Add(testSignal(1)); err == nil {
		t.Error("Add on closed spool should fail")
	}
	if err := s.Drop(1); err == nil {
		t.Error("Drop on closed spool should fail")
	}
	if err := s.Close(); err != nil {
		t.Errorf("double Close: %v", err)
	}
}
