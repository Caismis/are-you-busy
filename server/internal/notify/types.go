package notify

import (
	"errors"
	"fmt"
	"strings"

	"github.com/attention-gateway/server/internal/store"
)

// 优先级（与 store 常量保持一致，避免调用方导入两个包）。
const (
	PriorityUrgent = store.PriorityUrgent
	PriorityHigh   = store.PriorityHigh
	PriorityNormal = store.PriorityNormal
	PriorityLow    = store.PriorityLow
)

// 投递策略。
const (
	PolicyImmediate      = store.PolicyImmediate
	PolicyNextBreakpoint = store.PolicyNextBreakpoint
	PolicyBatch          = store.PolicyBatch
)

// 状态。
const (
	StateQueued    = store.NotificationQueued
	StateScheduled = store.NotificationScheduled
	StateDelivered = store.NotificationDelivered
	StateRead      = store.NotificationRead
	StateDismissed = store.NotificationDismissed
	StateExpired   = store.NotificationExpired
	StateCancelled = store.NotificationCancelled
)

// 通知分类（可选，帮助 Agent 表达意图；不填不影响投递）。
const (
	CategoryApproval = "approval" // 等待用户审批
	CategoryTask     = "task"     // 任务完成
	CategoryAlert    = "alert"    // 故障/告警
	CategoryInfo     = "info"     // 资讯/汇总
)

var (
	// ErrInvalid 表示参数非法。
	ErrInvalid = errors.New("notify: invalid input")
	// ErrInvalidState 表示当前状态不允许该操作。
	ErrInvalidState = errors.New("notify: invalid state")
	// ErrExpired 表示通知已过期。
	ErrExpired = errors.New("notify: expired")
)

var priorities = map[string]int{
	PriorityUrgent: 4,
	PriorityHigh:   3,
	PriorityNormal: 2,
	PriorityLow:    1,
}

// PriorityValid 报告优先级是否合法。
func PriorityValid(p string) bool {
	_, ok := priorities[p]
	return ok
}

// PriorityRank 返回优先级数值（越大越紧急），未知返回 0。
func PriorityRank(p string) int { return priorities[p] }

// DeliveryPolicyValid 报告投递策略是否合法。
func DeliveryPolicyValid(p string) bool {
	switch p {
	case PolicyImmediate, PolicyNextBreakpoint, PolicyBatch:
		return true
	}
	return false
}

// transitions 是通知状态机的允许迁移。
var transitions = map[string]map[string]bool{
	StateQueued: {
		StateScheduled: true,
		StateDelivered: true,
		StateRead:      true, // 领取后被重试入队，但用户已读过上一轮展示
		StateCancelled: true,
		StateExpired:   true,
		StateDismissed: true,
	},
	StateScheduled: {
		StateQueued:    true, // 窗口关闭，退回队列
		StateDelivered: true,
		StateRead:      true, // 同上：用户交互可能晚于重试入队到达
		StateCancelled: true,
		StateExpired:   true,
		StateDismissed: true,
	},
	StateDelivered: {
		StateRead:      true,
		StateDismissed: true,
		StateQueued:    true, // 投递失败或领取后无确认，重试
		StateExpired:   true, // 领取后无确认且 attempts 用尽
	},
	StateRead: {
		StateDismissed: true,
	},
	StateDismissed: {},
	StateExpired:   {},
	StateCancelled: {},
}

// CanTransition 报告状态迁移是否合法；同状态视为幂等合法。
func CanTransition(from, to string) bool {
	if from == to {
		return true
	}
	next, ok := transitions[from]
	if !ok {
		return false
	}
	return next[to]
}

// IsTerminal 报告正常迁移里的终态。注意 Service.Ack 对「领取后才 expired」
// 有一个有意例外：迟到的真实投递证据可以覆盖管理性 expired；这不影响 cancelled/dismissed。
func IsTerminal(state string) bool {
	switch state {
	case StateDismissed, StateExpired, StateCancelled:
		return true
	}
	return false
}

// Pending 报告通知是否仍在 queued/scheduled 等待投递；这不等于从未被领取。
func Pending(state string) bool {
	return state == StateQueued || state == StateScheduled
}

// normalizePriority 校验并归一化优先级。
func normalizePriority(p string) (string, error) {
	p = strings.ToLower(strings.TrimSpace(p))
	if p == "" {
		return PriorityNormal, nil
	}
	if !PriorityValid(p) {
		return "", fmt.Errorf("%w: unknown priority %q (want urgent/high/normal/low)", ErrInvalid, p)
	}
	return p, nil
}

// normalizePolicy 校验并归一化投递策略。
func normalizePolicy(p string) (string, error) {
	p = strings.ToLower(strings.TrimSpace(p))
	if p == "" {
		return PolicyNextBreakpoint, nil
	}
	if !DeliveryPolicyValid(p) {
		return "", fmt.Errorf("%w: unknown deliveryPolicy %q (want immediate/next_breakpoint/batch)", ErrInvalid, p)
	}
	return p, nil
}

// SuggestedPriority 根据分类给出建议优先级，供 Agent 参考（不会自动改写）。
//
// 审批类通知会阻塞 Agent 后续工作，建议 urgent；任务完成建议 normal；资讯建议 low。
func SuggestedPriority(category string) string {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case CategoryApproval:
		return PriorityUrgent
	case CategoryAlert:
		return PriorityUrgent
	case CategoryTask:
		return PriorityNormal
	case CategoryInfo:
		return PriorityLow
	}
	return PriorityNormal
}
