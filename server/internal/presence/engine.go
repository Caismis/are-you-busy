package presence

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// Engine 是纯函数式的状态融合器：不持有可变状态，可并发复用。
type Engine struct {
	cfg Config
}

// NewEngine 创建融合引擎，零值配置字段自动补默认值。
func NewEngine(cfg Config) *Engine {
	return &Engine{cfg: cfg.normalized()}
}

// Config 返回已归一化的配置。
func (e *Engine) Config() Config { return e.cfg }

// deviceEval 是单台设备的中间评估结果。
type deviceEval struct {
	deviceID         string
	platform         string
	observedAt       time.Time
	weight           float64 // 新鲜度 0~1
	engagement       float64 // 用户在该设备前的活跃程度 0~1
	state            State
	interruptibility float64
	reasons          []string
	present          bool // 用户是否可能就在这台设备前
	meeting          bool
	score            float64 // 主设备选择用的综合分
}

// Fuse 执行一次融合。优先级：主动状态 > 专注计时器 > 信号推断。
func (e *Engine) Fuse(in Input) UserStatus {
	return e.Explain(in).Status
}

// Explain 执行一次融合，并返回逐设备贡献解释。
// DeviceContributions 与 Status 来自同一次输入和同一套内部评估，不是调用方事后重算。
func (e *Engine) Explain(in Input) FusionExplanation {
	now := in.Now.UTC()
	if in.Now.IsZero() {
		now = time.Now().UTC()
	}
	inferred, hasSignal, contributions := e.infer(now, in.Observations)

	if in.Explicit != nil && in.Explicit.State.Valid() && explicitActive(in.Explicit, now) {
		st := e.explicitStatus(now, *in.Explicit)
		addInferredHint(&st, inferred, hasSignal)
		return FusionExplanation{Status: st, DeviceContributions: contributions}
	}
	if in.Focus != nil && in.Focus.ExpectedEndAt.After(now) {
		st := e.focusStatus(now, *in.Focus)
		addInferredHint(&st, inferred, hasSignal)
		return FusionExplanation{Status: st, DeviceContributions: contributions}
	}
	return FusionExplanation{Status: inferred, DeviceContributions: contributions}
}

// ---------------------------------------------------------------------------
// 信号推断
// ---------------------------------------------------------------------------

func (e *Engine) infer(now time.Time, observations []Observation) (UserStatus, bool, []DeviceContribution) {
	evals := make([]deviceEval, 0, len(observations))
	excluded := make([]DeviceContribution, 0, len(observations))
	parseErrs := 0
	for _, obs := range observations {
		if obs.ParseErr != "" {
			parseErrs++
			excluded = append(excluded, DeviceContribution{
				DeviceID:           obs.DeviceID,
				ObservedAt:         obs.ObservedAt.UTC(),
				Weight:             0,
				ContributionReason: ContributionInvalidSignal,
			})
			continue
		}
		ev, ok := e.evaluate(now, obs)
		if !ok {
			excluded = append(excluded, DeviceContribution{
				DeviceID:           obs.DeviceID,
				ObservedAt:         obs.ObservedAt.UTC(),
				Weight:             0,
				ContributionReason: ContributionStaleSignal,
			})
			continue
		}
		ev.score = ev.weight * (0.15 + 0.85*ev.engagement)
		evals = append(evals, ev)
	}
	if len(evals) == 0 {
		st := UserStatus{
			State:            StateIdle,
			Interruptibility: 0.4,
			Confidence:       0.05,
			ValidUntil:       now.Add(time.Minute),
			Reasons:          []string{"无任何设备的有效信号，状态未知"},
			Source:           SourceInferred,
			ComputedAt:       now,
		}
		if parseErrs > 0 {
			st.Reasons = []string{"设备信号解析失败，无法判断状态"}
		}
		return st, false, excluded
	}
	sort.SliceStable(evals, func(i, j int) bool { return evals[i].score > evals[j].score })

	// 主设备 = 最活跃的在场设备；若全部不在场，则取最新鲜的设备。
	primaryIdx := 0
	for i := range evals {
		if evals[i].present {
			primaryIdx = i
			break
		}
	}
	primary := evals[primaryIdx]

	var (
		state    State
		intr     float64
		free     *time.Time
		reasons  []string
		decision string
	)
	var focusEval *deviceEval // 任意设备处于全屏专注时，保守地按专注处理
	var meetingEval *deviceEval
	var sleepingEval *deviceEval
	for i := range evals {
		ev := &evals[i]
		if ev.weight < 0.5 {
			continue
		}
		if ev.meeting && meetingEval == nil {
			meetingEval = ev
		}
		if ev.state == StateDeepFocus && ev.engagement >= 0.25 && focusEval == nil {
			focusEval = ev
		}
		if ev.state == StateSleeping && sleepingEval == nil {
			sleepingEval = ev
		}
	}

	switch {
	case meetingEval != nil:
		decision = "meeting"
		state = StateMeeting
		intr = meetingEval.interruptibility
		reasons = append(reasons, meetingEval.reasons...)
		ft := now.Add(e.cfg.MeetingEstimate)
		free = &ft
		reasons = append(reasons, fmt.Sprintf("通话时长未知，按 %s估算恢复时间", humanDuration(e.cfg.MeetingEstimate)))

	case focusEval != nil && primary.present:
		decision = "focus"
		state = StateDeepFocus
		intr = focusEval.interruptibility
		reasons = append(reasons, focusEval.reasons...)
		ft := now.Add(e.cfg.FocusEstimate)
		free = &ft
		reasons = append(reasons, fmt.Sprintf("专注剩余时长未知，按 %s估算", humanDuration(e.cfg.FocusEstimate)))

	case primary.present:
		decision = "primary"
		state = primary.state
		intr = primary.interruptibility
		reasons = append(reasons, primary.reasons...)
		switch state {
		case StateIdle:
			ft := now
			free = &ft
		case StateDeepFocus:
			ft := now.Add(e.cfg.FocusEstimate)
			free = &ft
			reasons = append(reasons, fmt.Sprintf("专注剩余时长未知，按 %s估算", humanDuration(e.cfg.FocusEstimate)))
		}

	case sleepingEval != nil:
		decision = "sleeping"
		state = StateSleeping
		intr = sleepingEval.interruptibility
		reasons = append(reasons, sleepingEval.reasons...)
		ft := e.sleepEndAt(now)
		free = &ft
		reasons = append(reasons, "预计 "+ft.Format(time.RFC3339)+" 起床")

	default:
		decision = "away"
		state = StateAway
		intr = 0.05
		reasons = append(reasons, "所有设备锁屏或长时间无活动")
	}

	// 设备间结论不一致时：置信度下降，并给出人类可读提示。
	agreement := 0.7
	if len(evals) >= 2 {
		minI, maxI := 2.0, -1.0
		for i := range evals {
			if evals[i].weight < 0.4 {
				continue
			}
			if evals[i].interruptibility < minI {
				minI = evals[i].interruptibility
			}
			if evals[i].interruptibility > maxI {
				maxI = evals[i].interruptibility
			}
		}
		if maxI >= 0 {
			agreement = 1 - clamp01(maxI-minI)
			if spread := maxI - minI; spread > 0.4 {
				for i := range evals {
					ev := &evals[i]
					if ev.deviceID != primary.deviceID && ev.weight >= 0.5 && ev.interruptibility != intr {
						reasons = append(reasons, fmt.Sprintf("另一台设备（%s）显示为 %s，结论存在差异", platformLabel(ev.platform), ev.state))
						break
					}
				}
			}
		}
	}

	maxWeight := 0.0
	totalWeight := 0.0
	freshest := time.Time{}
	for i := range evals {
		if evals[i].weight > maxWeight {
			maxWeight = evals[i].weight
		}
		totalWeight += evals[i].weight
		if evals[i].observedAt.After(freshest) {
			freshest = evals[i].observedAt
		}
	}
	coverage := math.Min(1, totalWeight/2)
	confidence := 0.45*maxWeight + 0.25*coverage + 0.30*agreement
	confidence = clamp01(confidence * 0.95) // 推断永远不宣称 100% 确定
	if confidence < 0.05 {
		confidence = 0.05
	}

	validUntil := now.Add(stateValidity(state))
	if !freshest.IsZero() {
		if staleAt := freshest.Add(e.cfg.StaleWindow); staleAt.Before(validUntil) {
			validUntil = staleAt
		}
	}
	if min := now.Add(30 * time.Second); validUntil.Before(min) {
		validUntil = min
	}

	contributions := make([]DeviceContribution, 0, len(observations))
	for i := range evals {
		ev := &evals[i]
		reason := ContributionSupportingSignal
		switch decision {
		case "meeting":
			if ev == meetingEval {
				reason = ContributionMeetingOverride
			}
		case "focus":
			if ev == focusEval {
				reason = ContributionFocusOverride
			}
		case "primary":
			if i == primaryIdx {
				reason = ContributionPrimaryState
			}
		case "sleeping":
			if ev == sleepingEval {
				reason = ContributionSleepingFallback
			}
		case "away":
			reason = ContributionAbsenceEvidence
		}
		contributions = append(contributions, DeviceContribution{
			DeviceID:           ev.deviceID,
			ObservedAt:         ev.observedAt,
			Weight:             ev.weight,
			InferredState:      ev.state,
			ContributionReason: reason,
		})
	}
	contributions = append(contributions, excluded...)

	return UserStatus{
		State:            state,
		Interruptibility: clamp01(intr),
		Confidence:       confidence,
		ValidUntil:       validUntil,
		EstimatedFreeAt:  free,
		Reasons:          dedupe(reasons),
		Source:           SourceInferred,
		ComputedAt:       now,
	}, true, contributions
}

// evaluate 把单台设备的信号翻译成状态与可打扰程度。
func (e *Engine) evaluate(now time.Time, obs Observation) (deviceEval, bool) {
	weight := e.freshness(now.Sub(obs.ObservedAt))
	if weight <= 0 {
		return deviceEval{}, false
	}
	sig := obs.Signal
	ev := deviceEval{
		deviceID:   obs.DeviceID,
		platform:   obs.Platform,
		observedAt: obs.ObservedAt.UTC(),
		weight:     weight,
	}

	locked := sig.ScreenLocked != nil && *sig.ScreenLocked
	mic := sig.MicInUse != nil && *sig.MicInUse
	cam := sig.CameraInUse != nil && *sig.CameraInUse
	idle := -1
	if sig.IdleSeconds != nil {
		idle = *sig.IdleSeconds
	}

	// 活跃程度：idleSeconds 优先，其次 inputActive。
	switch {
	case locked:
		ev.engagement = 0
	case idle >= 0 && idle <= 5:
		ev.engagement = 1.0
	case idle >= 0 && idle <= 60:
		ev.engagement = 0.85
	case idle >= 0 && idle <= 180:
		ev.engagement = 0.6
	case idle >= 0 && idle <= 600:
		ev.engagement = 0.25
	case idle > 600:
		ev.engagement = 0.03
	case sig.InputActive != nil && *sig.InputActive:
		ev.engagement = 0.9
	case sig.InputActive != nil:
		ev.engagement = 0.15
	default:
		ev.engagement = 0.5
	}

	app := strings.TrimSpace(sig.ForegroundApp)
	appLabel := app
	if appLabel == "" {
		appLabel = "未知应用"
	}
	category := strings.ToLower(strings.TrimSpace(sig.ForegroundCategory))
	plat := platformLabel(obs.Platform)

	switch {
	case mic || cam:
		what := "麦克风"
		if mic && cam {
			what = "麦克风与摄像头"
		} else if cam {
			what = "摄像头"
		}
		ev.state = StateMeeting
		ev.interruptibility = 0.04
		ev.meeting = true
		ev.present = true
		ev.reasons = []string{fmt.Sprintf("%s %s 占用，可能在通话中", plat, what)}

	case locked:
		ev.present = false
		if e.inSleepWindow(now) {
			ev.state = StateSleeping
			ev.interruptibility = 0.02
			ev.reasons = []string{fmt.Sprintf("%s 已锁屏，且处于睡眠时段", plat)}
		} else {
			ev.state = StateAway
			ev.interruptibility = 0.05
			ev.reasons = []string{fmt.Sprintf("%s 已锁屏", plat)}
		}

	case idle > 600:
		ev.present = false
		ev.state = StateAway
		ev.interruptibility = 0.05
		ev.reasons = []string{fmt.Sprintf("%s 键鼠空闲 %s", plat, humanDuration(time.Duration(idle)*time.Second))}

	case sig.Fullscreen != nil && *sig.Fullscreen:
		ev.present = true
		ev.state = StateDeepFocus
		ev.interruptibility = 0.08
		ev.reasons = []string{fmt.Sprintf("%s 前台全屏运行 %s", plat, appLabel)}

	default:
		ev.present = true
		switch category {
		case "work":
			ev.state = StateWorking
			ev.interruptibility = 0.32
			ev.reasons = []string{fmt.Sprintf("%s 前台为工作应用 %s", plat, appLabel)}
		case "communication":
			ev.state = StateWorking
			ev.interruptibility = 0.4
			ev.reasons = []string{fmt.Sprintf("%s 前台为通讯应用 %s", plat, appLabel)}
		case "entertainment":
			ev.state = StateIdle
			ev.interruptibility = 0.65
			ev.reasons = []string{fmt.Sprintf("%s 前台为娱乐应用 %s", plat, appLabel)}
		case "other":
			ev.state = StateIdle
			ev.interruptibility = 0.7
			ev.reasons = []string{fmt.Sprintf("%s 前台应用 %s", plat, appLabel)}
		default:
			if ev.engagement >= 0.5 {
				ev.state = StateWorking
				ev.interruptibility = 0.45
				ev.reasons = []string{fmt.Sprintf("%s 有输入活动，前台应用 %s", plat, appLabel)}
			} else {
				ev.state = StateIdle
				ev.interruptibility = 0.6
				ev.reasons = []string{fmt.Sprintf("%s 无输入活动，前台应用 %s", plat, appLabel)}
			}
		}
	}

	// 键鼠停顿但还在工作：状态仍算 working，只是更容易被打断。
	if ev.state == StateWorking && idle > 180 && idle <= 600 {
		ev.interruptibility = math.Max(ev.interruptibility, 0.45)
		ev.reasons = append(ev.reasons, fmt.Sprintf("键鼠已空闲 %s", humanDuration(time.Duration(idle)*time.Second)))
	}
	return ev, true
}

// freshness 把信号年龄映射为 0~1 权重。
func (e *Engine) freshness(age time.Duration) float64 {
	if age < 0 {
		age = 0
	}
	switch {
	case age <= e.cfg.FreshWindow:
		return 1
	case age >= e.cfg.StaleWindow:
		return 0
	default:
		span := e.cfg.StaleWindow - e.cfg.FreshWindow
		ratio := float64(age-e.cfg.FreshWindow) / float64(span)
		return 1 - 0.8*ratio // 衰减到 0.2
	}
}

// ---------------------------------------------------------------------------
// 主动状态 / 专注计时器
// ---------------------------------------------------------------------------

func explicitActive(exp *ExplicitState, now time.Time) bool {
	if exp.Until == nil {
		return true
	}
	return exp.Until.After(now)
}

func (e *Engine) explicitStatus(now time.Time, exp ExplicitState) UserStatus {
	intr := exp.Interruptibility
	if intr < 0 || intr > 1 {
		// 0 是合法值（完全别打扰）；只有非法区间才回退默认。
		intr = exp.State.DefaultInterruptibility()
	}
	who := "用户"
	if exp.By != "" && !strings.EqualFold(exp.By, "user") {
		who = exp.By
	}
	reasons := []string{fmt.Sprintf("%s 主动设置状态为 %s", who, exp.State)}
	if exp.Note != "" {
		reasons = append(reasons, exp.Note)
	}
	validUntil := now.Add(30 * time.Minute)
	var free *time.Time
	if exp.Until != nil && exp.Until.After(now) {
		u := exp.Until.UTC()
		free = &u
		validUntil = u
		reasons = append(reasons, "主动设置的有效期至 "+u.Format(time.RFC3339))
	}
	return UserStatus{
		State:            exp.State,
		Interruptibility: clamp01(intr),
		Confidence:       0.95,
		ValidUntil:       validUntil,
		EstimatedFreeAt:  free,
		Reasons:          reasons,
		Source:           SourceExplicit,
		ComputedAt:       now,
	}
}

func (e *Engine) focusStatus(now time.Time, f FocusTimer) UserStatus {
	end := f.ExpectedEndAt.UTC()
	label := strings.TrimSpace(f.Label)
	if label == "" {
		label = "专注"
	}
	reasons := []string{fmt.Sprintf("专注计时器「%s」剩余 %s", label, humanDuration(end.Sub(now)))}
	return UserStatus{
		State:            StateDeepFocus,
		Interruptibility: 0.05,
		Confidence:       0.95,
		ValidUntil:       end,
		EstimatedFreeAt:  &end,
		Reasons:          reasons,
		Source:           SourceExplicit,
		ComputedAt:       now,
	}
}

func addInferredHint(st *UserStatus, inferred UserStatus, hasSignal bool) {
	if !hasSignal {
		return
	}
	if inferred.State != st.State {
		st.Reasons = append(st.Reasons, fmt.Sprintf("实时信号显示为 %s，已按主动设置覆盖", inferred.State))
	}
}

// ---------------------------------------------------------------------------
// 时间辅助
// ---------------------------------------------------------------------------

func (e *Engine) inSleepWindow(t time.Time) bool {
	start, end := e.cfg.SleepStartHour, e.cfg.SleepEndHour
	if start == end {
		return false
	}
	h := t.In(e.cfg.Location).Hour()
	if start < end {
		return h >= start && h < end
	}
	return h >= start || h < end
}

// sleepEndAt 返回下一次睡眠时段结束时刻（UTC）。
func (e *Engine) sleepEndAt(t time.Time) time.Time {
	loc := e.cfg.Location
	lt := t.In(loc)
	cand := time.Date(lt.Year(), lt.Month(), lt.Day(), e.cfg.SleepEndHour, 0, 0, 0, loc)
	for !cand.After(t) {
		cand = cand.Add(24 * time.Hour)
	}
	return cand.UTC()
}

func stateValidity(s State) time.Duration {
	switch s {
	case StateDeepFocus:
		return 5 * time.Minute
	case StateMeeting:
		return 5 * time.Minute
	case StateWorking:
		return 3 * time.Minute
	case StateIdle:
		return 10 * time.Minute
	case StateAway:
		return 15 * time.Minute
	case StateSleeping:
		return 30 * time.Minute
	}
	return 5 * time.Minute
}

func platformLabel(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "windows", "win":
		return "Windows"
	case "android":
		return "Android"
	case "":
		return "未知设备"
	default:
		return p
	}
}

func humanDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	m := int(d.Round(time.Minute) / time.Minute)
	switch {
	case m < 1:
		return "不到 1 分钟"
	case m < 60:
		return fmt.Sprintf("%d 分钟", m)
	case m%60 == 0:
		return fmt.Sprintf("%d 小时", m/60)
	default:
		return fmt.Sprintf("%d 小时 %d 分钟", m/60, m%60)
	}
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func dedupe(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	if out == nil {
		return []string{}
	}
	return out
}
