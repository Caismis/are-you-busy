// Package spool 是上报信号的本地断网缓存。
//
// 设计：
//   - 追加写 JSON Lines（一行一条 RawSignal），进程崩溃最多丢最后一行；
//   - 内存里保留一份切片，读取不需要扫盘；
//   - 超过上限时丢最旧的，保证长时间离线不会吃满磁盘；
//   - 文件损坏的行在加载时静默跳过，不影响其余信号。
package spool

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/attention-gateway/client-windows/internal/protocol"
)

// Spool 是一个有界、可持久化的信号队列。
type Spool struct {
	path string
	max  int

	mu         sync.Mutex
	items      []protocol.Signal
	file       *os.File
	closed     bool
	writeCount int
}

// Open 打开（或创建）缓存文件，并把已有内容载入内存。
func Open(path string, max int) (*Spool, error) {
	if path == "" {
		return nil, errors.New("spool: path is required")
	}
	if max <= 0 {
		return nil, fmt.Errorf("spool: max must be positive, got %d", max)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("spool: create directory: %w", err)
	}
	s := &Spool{path: path, max: max}
	if err := s.load(); err != nil {
		return nil, err
	}
	// 加载后立刻按上限裁剪并重写，保证文件不会无限增长。
	if len(s.items) > s.max {
		s.items = s.items[len(s.items)-s.max:]
	}
	if err := s.rewrite(); err != nil {
		return nil, err
	}
	if err := s.reopen(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Spool) load() error {
	f, err := os.Open(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("spool: open: %w", err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var sig protocol.Signal
		if err := json.Unmarshal(line, &sig); err != nil {
			continue // 损坏行直接跳过
		}
		if sig.DeviceID == "" {
			continue
		}
		s.items = append(s.items, sig)
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("spool: scan: %w", err)
	}
	return nil
}

// rewrite 把内存内容整体写回文件（原子替换）。
func (s *Spool) rewrite() error {
	tmp := s.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("spool: create temp: %w", err)
	}
	w := bufio.NewWriter(f)
	for i := range s.items {
		line, err := json.Marshal(s.items[i])
		if err != nil {
			f.Close()
			os.Remove(tmp)
			return fmt.Errorf("spool: marshal: %w", err)
		}
		if _, err := w.Write(append(line, '\n')); err != nil {
			f.Close()
			os.Remove(tmp)
			return fmt.Errorf("spool: write temp: %w", err)
		}
	}
	if err := w.Flush(); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("spool: flush temp: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("spool: close temp: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("spool: replace: %w", err)
	}
	return nil
}

// reopen 重新打开追加句柄（重写文件后必须调用，否则句柄仍指向旧的 inode）。
func (s *Spool) reopen() error {
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("spool: open for append: %w", err)
	}
	s.file = f
	return nil
}

// rewriteAndReopen 重写文件并换新句柄。
func (s *Spool) rewriteAndReopen() error {
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	if err := s.rewrite(); err != nil {
		return err
	}
	return s.reopen()
}

// Add 追加一条信号。超过上限时丢最旧的。
func (s *Spool) Add(sig protocol.Signal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("spool: closed")
	}
	if s.file == nil {
		return errors.New("spool: file is not open")
	}
	line, err := json.Marshal(sig)
	if err != nil {
		return fmt.Errorf("spool: marshal: %w", err)
	}
	buf := append(line, '\n')
	s.writeCount++
	if crashWrite, crashAfter := testCrashInjection(); crashWrite == s.writeCount && crashAfter > 0 && crashAfter < len(buf) {
		// 端到端断电负例专用：显式设置 AGW_TEST_SPOOL_CRASH_* 时，先把第 N 次追加写成
		// 半截 JSONL 并 flush，然后停在进程内等待外部硬杀。正常路径不携带任何行为差异。
		if _, err := s.file.Write(buf[:crashAfter]); err != nil {
			return fmt.Errorf("spool: append crash-injected partial line: %w", err)
		}
		_ = s.file.Sync()
		for {
			time.Sleep(time.Hour)
		}
	}
	if _, err := s.file.Write(buf); err != nil {
		return fmt.Errorf("spool: append: %w", err)
	}
	s.items = append(s.items, sig)

	if len(s.items) > s.max {
		s.items = append([]protocol.Signal(nil), s.items[len(s.items)-s.max:]...)
		// 裁剪必须落盘，否则重启后旧数据又回来了。
		return s.rewriteAndReopen()
	}
	return nil
}

func testCrashInjection() (writeNumber, afterBytes int) {
	writeNumber, _ = strconv.Atoi(os.Getenv("AGW_TEST_SPOOL_CRASH_ON_WRITE"))
	afterBytes, _ = strconv.Atoi(os.Getenv("AGW_TEST_SPOOL_CRASH_AFTER_BYTES"))
	return writeNumber, afterBytes
}

// Pending 返回当前缓存的所有信号（最旧的在前）。
func (s *Spool) Pending() []protocol.Signal {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]protocol.Signal, len(s.items))
	copy(out, s.items)
	return out
}

// truncateAndReopen 清空缓存文件并重新打开追加句柄。
//
// Windows 以 O_APPEND 打开的文件句柄没有 FILE_WRITE_DATA 权限，
// 不能用它直接 Truncate；清空时必须先关闭，再用 O_TRUNC 单独打开一次。
func (s *Spool) truncateAndReopen() error {
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	f, truncErr := os.OpenFile(s.path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if truncErr == nil {
		truncErr = f.Close()
	}
	reopenErr := s.reopen()
	if truncErr != nil {
		return fmt.Errorf("spool: truncate: %w", truncErr)
	}
	return reopenErr
}

// Drop 删除最旧的 n 条信号。
func (s *Spool) Drop(n int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("spool: closed")
	}
	if n <= 0 || len(s.items) == 0 {
		return nil
	}
	if n >= len(s.items) {
		// 常见路径：在线时每轮 flush 后清空。直接截断文件，省一次临时文件重写。
		s.items = nil
		if s.file != nil {
			return s.truncateAndReopen()
		}
		return nil
	}
	s.items = append([]protocol.Signal(nil), s.items[n:]...)
	return s.rewriteAndReopen()
}

// Len 返回缓存条数。
func (s *Spool) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.items)
}

// Close 关闭文件句柄。
func (s *Spool) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.file != nil {
		err := s.file.Close()
		s.file = nil
		return err
	}
	return nil
}
