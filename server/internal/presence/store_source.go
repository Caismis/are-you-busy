package presence

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/attention-gateway/server/internal/store"
)

// StoreSource 把 store.Store 适配成 SnapshotSource。
type StoreSource struct {
	St *store.Store
}

// Observations 读取每台设备最新信号并解析为 Observation。
// 单条信号 JSON 损坏不会让整个状态查询失败，而是标记 ParseErr。
func (s *StoreSource) Observations(ctx context.Context) ([]Observation, error) {
	// devices 表本身就是每台设备一行的新近观测索引。直接扫 raw_signals 会随历史
	// 信号总量退化；presence 每次轮询都走这条热路径，只需要最新一行。
	devices, err := s.St.ListDevices(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Observation, 0, len(devices))
	for _, device := range devices {
		obs := Observation{
			DeviceID:   device.DeviceID,
			Platform:   device.Platform,
			ObservedAt: device.LastObservedAt.UTC(),
		}
		data, perr := ParseSignalData(device.LastPayload)
		if perr != nil {
			obs.ParseErr = perr.Error()
		} else {
			obs.Signal = data
		}
		out = append(out, obs)
	}
	return out, nil
}

// ExplicitState 读取当前有效的主动状态；不存在时返回 (nil, nil)。
func (s *StoreSource) ExplicitState(ctx context.Context) (*ExplicitState, error) {
	exp, err := s.St.ActiveExplicitState(ctx, s.St.Now())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	out := &ExplicitState{
		State:            State(exp.State),
		Interruptibility: exp.Interruptibility,
		Note:             exp.Note,
		By:               exp.Agent,
		Until:            exp.Until,
		SetAt:            exp.CreatedAt,
	}
	return out, nil
}

// FocusTimer 读取进行中的专注计时器；不存在时返回 (nil, nil)。
func (s *StoreSource) FocusTimer(ctx context.Context) (*FocusTimer, error) {
	f, err := s.St.ActiveFocusTimer(ctx, s.St.Now())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &FocusTimer{
		ID:            f.ID,
		Label:         f.Label,
		StartedAt:     f.StartedAt,
		ExpectedEndAt: f.ExpectedEndAt,
	}, nil
}

// StoreSink 把状态快照写入 store 的 status_snapshots 表。
type StoreSink struct {
	St *store.Store
}

// SaveStatus 实现 SnapshotSink。
func (s StoreSink) SaveStatus(ctx context.Context, st UserStatus) error {
	payload, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = s.St.SaveStatusSnapshot(ctx, store.StatusSnapshot{
		ComputedAt: st.ComputedAt,
		State:      string(st.State),
		Source:     string(st.Source),
		Payload:    payload,
	})
	return err
}
