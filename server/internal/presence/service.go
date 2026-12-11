package presence

import (
	"context"
	"sync"
	"time"
)

// SnapshotSource 提供计算一次状态所需的全部输入。
// store.Store 通过 StoreSource 适配；测试可用内存实现。
type SnapshotSource interface {
	Observations(ctx context.Context) ([]Observation, error)
	ExplicitState(ctx context.Context) (*ExplicitState, error)
	FocusTimer(ctx context.Context) (*FocusTimer, error)
}

// SnapshotSink 接收每次计算出的状态快照（可选，用于历史与调试）。
type SnapshotSink interface {
	SaveStatus(ctx context.Context, st UserStatus) error
}

// Service 把数据源与融合引擎串起来，供 API 层直接调用。
type Service struct {
	engine *Engine
	src    SnapshotSource
	sink   SnapshotSink
	now    func() time.Time

	mu        sync.Mutex
	lastSaved UserStatus
	savedAt   time.Time
}

// NewService 创建状态服务。src 不能为 nil。
func NewService(src SnapshotSource, cfg Config) *Service {
	return &Service{
		engine: NewEngine(cfg),
		src:    src,
		now:    func() time.Time { return time.Now().UTC() },
	}
}

// WithSink 设置快照落库目标，返回自身便于链式调用。
func (s *Service) WithSink(sink SnapshotSink) *Service {
	s.sink = sink
	return s
}

// WithClock 注入时钟（测试用）。
func (s *Service) WithClock(now func() time.Time) *Service {
	if now != nil {
		s.now = now
	}
	return s
}

// Engine 暴露底层引擎（只读）。
func (s *Service) Engine() *Engine { return s.engine }

// Observations 返回数据源中的最新设备观测，供 breakpoint 检测使用。
func (s *Service) Observations(ctx context.Context) ([]Observation, error) {
	return s.src.Observations(ctx)
}

// Status 用当前时间计算用户状态，并按节流策略保存状态快照。
func (s *Service) Status(ctx context.Context) (UserStatus, error) {
	return s.ComputeAt(ctx, s.now())
}

// StatusReadOnly 用当前时间计算用户状态，但保证不写状态快照。
func (s *Service) StatusReadOnly(ctx context.Context) (UserStatus, error) {
	return s.ComputeReadOnlyAt(ctx, s.now())
}

// ComputeAt 用指定时间计算用户状态，并按节流策略保存状态快照。
func (s *Service) ComputeAt(ctx context.Context, now time.Time) (UserStatus, error) {
	return s.computeAt(ctx, now, true)
}

// ComputeReadOnlyAt 用指定时间计算用户状态，但保证不写状态快照。
// 它供 breakpoint preview 这类观察接口使用；只读端点不能因为被打开就产生历史写入。
func (s *Service) ComputeReadOnlyAt(ctx context.Context, now time.Time) (UserStatus, error) {
	return s.computeAt(ctx, now, false)
}

// ExplanationReadOnly 用当前时间计算用户状态和逐设备贡献解释，但保证不写状态快照。
func (s *Service) ExplanationReadOnly(ctx context.Context) (FusionExplanation, error) {
	return s.ComputeExplanationReadOnlyAt(ctx, s.now())
}

// ComputeExplanationReadOnlyAt 用指定时间计算用户状态和逐设备贡献解释，但保证不写状态快照。
func (s *Service) ComputeExplanationReadOnlyAt(ctx context.Context, now time.Time) (FusionExplanation, error) {
	input, err := s.inputAt(ctx, now)
	if err != nil {
		return FusionExplanation{}, err
	}
	return s.engine.Explain(input), nil
}

func (s *Service) computeAt(ctx context.Context, now time.Time, saveSnapshot bool) (UserStatus, error) {
	now = now.UTC()
	input, err := s.inputAt(ctx, now)
	if err != nil {
		return UserStatus{}, err
	}
	st := s.engine.Fuse(input)

	// 快照落库：状态变化或距上次超过 60s 才写，避免每次查询都产生写入。
	if saveSnapshot && s.sink != nil && s.shouldSave(st, now) {
		if err := s.sink.SaveStatus(ctx, st); err == nil {
			s.mu.Lock()
			s.lastSaved = st
			s.savedAt = now
			s.mu.Unlock()
		}
	}
	return st, nil
}

func (s *Service) inputAt(ctx context.Context, now time.Time) (Input, error) {
	obs, err := s.src.Observations(ctx)
	if err != nil {
		return Input{}, err
	}
	exp, err := s.src.ExplicitState(ctx)
	if err != nil {
		return Input{}, err
	}
	focus, err := s.src.FocusTimer(ctx)
	if err != nil {
		return Input{}, err
	}
	return Input{Now: now.UTC(), Observations: obs, Explicit: exp, Focus: focus}, nil
}

func (s *Service) shouldSave(st UserStatus, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.savedAt.IsZero() || st.State != s.lastSaved.State || st.Source != s.lastSaved.Source {
		return true
	}
	return now.Sub(s.savedAt) >= 60*time.Second
}
