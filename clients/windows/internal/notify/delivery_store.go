package notify

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/attention-gateway/client-windows/internal/protocol"
)

const defaultDeliveryCacheCapacity = 512

type deliveryEntry struct {
	ID           string     `json:"id"`
	ShownAt      *time.Time `json:"shownAt,omitempty"`
	PendingState string     `json:"pendingState,omitempty"`
	PendingError string     `json:"pendingError,omitempty"`
}

type deliveryStoreFile struct {
	Entries []deliveryEntry `json:"entries"`
}

// DeliveryStore 持久化已展示通知和未确认的 ACK。
//
// server 的确认租约会用重试换不丢通知；客户端必须幂等。这个文件就是
// Windows 侧的幂等记录：进程崩溃或断网后，已经弹过的通知不再弹第二次，
// 未送达的 ACK 也能在下次启动后继续补。
type DeliveryStore struct {
	path     string
	capacity int

	mu      sync.Mutex
	entries []deliveryEntry
}

// OpenDeliveryStore 打开本地投递记录。损坏文件会备份成 .corrupt 后重新开始，
// 因为缓存丢失最多导致一次重复弹窗，不该阻止客户端启动。
func OpenDeliveryStore(path string, capacity int) (*DeliveryStore, error) {
	if path == "" {
		return nil, errors.New("notify: delivery store path is required")
	}
	if capacity <= 0 {
		capacity = defaultDeliveryCacheCapacity
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("notify: create delivery store directory: %w", err)
	}
	s := &DeliveryStore{path: path, capacity: capacity}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *DeliveryStore) load() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("notify: read delivery store: %w", err)
	}
	if len(raw) == 0 {
		return nil
	}
	var file deliveryStoreFile
	if err := json.Unmarshal(raw, &file); err != nil {
		corrupt := s.path + ".corrupt"
		_ = os.Remove(corrupt)
		_ = os.Rename(s.path, corrupt)
		return nil
	}
	seen := make(map[string]bool, len(file.Entries))
	for _, entry := range file.Entries {
		if entry.ID == "" || seen[entry.ID] {
			continue
		}
		seen[entry.ID] = true
		s.entries = append(s.entries, entry)
	}
	s.evictLocked("")
	return nil
}

// Contains 报告这条通知是否已经展示过。
func (s *DeliveryStore) Contains(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.indexLocked(id)
	return i >= 0 && s.entries[i].ShownAt != nil
}

// MarkShown 记录通知已经弹出。重复记录会刷新到最新位置（LRU）。
func (s *DeliveryStore) MarkShown(id string, at time.Time) error {
	if id == "" {
		return errors.New("notify: notification id is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.upsertLocked(id)
	shown := at.UTC()
	entry.ShownAt = &shown
	return s.persistLocked()
}

// SetPendingAck 记录一条还没送达 server 的 ACK。
func (s *DeliveryStore) SetPendingAck(id string, req protocol.AckRequest) error {
	if id == "" {
		return errors.New("notify: notification id is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.upsertLocked(id)
	entry.PendingState = req.State
	entry.PendingError = req.Error
	return s.persistLocked()
}

// ClearPendingAck 在 server 确认收到 ACK 后清掉待重传记录。
// 只有当前 pending 仍是同一个 ACK 时才清除：网络飞行期间用户可能已经产生了更新的 ACK。
func (s *DeliveryStore) ClearPendingAck(id string, req protocol.AckRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.indexLocked(id)
	if i < 0 {
		return nil
	}
	entry := &s.entries[i]
	if entry.PendingState != req.State || entry.PendingError != req.Error {
		return nil
	}
	if entry.ShownAt == nil {
		s.entries = append(s.entries[:i], s.entries[i+1:]...)
	} else {
		entry.PendingState = ""
		entry.PendingError = ""
	}
	return s.persistLocked()
}

// PendingAcks 返回仍需重传的 ACK（按通知 id 去重）。
func (s *DeliveryStore) PendingAcks() map[string]protocol.AckRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]protocol.AckRequest)
	for _, entry := range s.entries {
		if entry.PendingState == "" {
			continue
		}
		out[entry.ID] = protocol.AckRequest{State: entry.PendingState, Error: entry.PendingError}
	}
	return out
}

// Len 返回缓存的通知条数（测试和诊断用）。
func (s *DeliveryStore) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

func (s *DeliveryStore) indexLocked(id string) int {
	for i := range s.entries {
		if s.entries[i].ID == id {
			return i
		}
	}
	return -1
}

func (s *DeliveryStore) upsertLocked(id string) *deliveryEntry {
	if i := s.indexLocked(id); i >= 0 {
		entry := s.entries[i]
		s.entries = append(s.entries[:i], s.entries[i+1:]...)
		s.entries = append(s.entries, entry)
		return &s.entries[len(s.entries)-1]
	}
	s.entries = append(s.entries, deliveryEntry{ID: id})
	s.evictLocked(id)
	return &s.entries[len(s.entries)-1]
}

// evictLocked 优先淘汰最旧的已展示记录。带 pending ACK 的记录不能淘汰：
// 缓存容量只能牺牲去重能力，不能把还没确认的 ACK 意图丢掉。
func (s *DeliveryStore) evictLocked(protectedID string) {
	for len(s.entries) > s.capacity {
		victim := -1
		for i := range s.entries {
			if s.entries[i].PendingState == "" && s.entries[i].ID != protectedID {
				victim = i
				break
			}
		}
		if victim < 0 {
			return
		}
		s.entries = append(s.entries[:victim], s.entries[victim+1:]...)
	}
}

func (s *DeliveryStore) persistLocked() error {
	file := deliveryStoreFile{Entries: append([]deliveryEntry(nil), s.entries...)}
	raw, err := json.Marshal(file)
	if err != nil {
		return fmt.Errorf("notify: marshal delivery store: %w", err)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("notify: write delivery store temp: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("notify: replace delivery store: %w", err)
	}
	return nil
}
