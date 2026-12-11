package settings

import (
	"math"
	"strings"
	"time"
)

// Contribution 是本机在当前网关 presence 判断中的作用。
// Supported/Present/Weight 必须与 WebUI 使用同一语义：
// 只有 server 返回 deviceContributions、其中有本机条目且 Weight > 0，才算参与判断。
type Contribution struct {
	Fetched    bool
	Supported  bool
	Present    bool
	Weight     float64
	Reason     string
	State      string
	ObservedAt time.Time
	ComputedAt time.Time
}

// ContributionParticipating 是三端统一的「参与判断」判定。
// Weight 是 presence 新鲜度权重，不是归一化投票百分比；这里只判断是否为正。
func ContributionParticipating(c Contribution) bool {
	return c.Supported && c.Present && c.Weight > 0
}

// ContributionText 是设置窗口里的完整口径。它必须明确说出「没有影响判断」，
// 不能只显示一个 0% 让用户猜含义。
func ContributionText(lang Lang, st Status) string {
	c := st.Contribution
	switch {
	case !c.Fetched:
		return T(lang, MsgContributionLoading)
	case !c.Supported:
		return T(lang, MsgContributionOldGateway)
	case !c.Present:
		return T(lang, MsgContributionNoDevice)
	case !ContributionParticipating(c):
		return T(lang, MsgContributionNotInfluencing, contributionReasonText(lang, c.Reason))
	default:
		return T(lang, MsgContributionInfluencing, contributionWeightPercent(c.Weight), contributionReasonText(lang, c.Reason))
	}
}

// TrayContributionText 是托盘里的短口径；128 UTF-16 单元装不下完整原因时宁可省略原因。
// 旧 server 或还没读到贡献时不输出这一行，避免把「未知」误写成「未参与」。
func TrayContributionText(lang Lang, st Status) string {
	c := st.Contribution
	if !c.Fetched || !c.Supported {
		return ""
	}
	if !ContributionParticipating(c) {
		return T(lang, MsgTrayContributionNone)
	}
	return T(lang, MsgTrayContributionWeight, contributionWeightPercent(c.Weight))
}

func contributionWeightPercent(weight float64) int {
	return int(math.Round(weight * 100))
}

func contributionReasonText(lang Lang, reason string) string {
	key := MsgContributionReasonUnknown
	switch reason {
	case "primary_state":
		key = MsgContributionReasonPrimary
	case "meeting_override":
		key = MsgContributionReasonMeeting
	case "focus_override":
		key = MsgContributionReasonFocus
	case "sleeping_fallback":
		key = MsgContributionReasonSleeping
	case "absence_evidence":
		key = MsgContributionReasonAbsence
	case "supporting_signal":
		key = MsgContributionReasonSupporting
	case "stale_signal":
		key = MsgContributionReasonStale
	case "invalid_signal":
		key = MsgContributionReasonInvalid
	default:
		// server 以后新增 reason 时，旧客户端仍原样展示枚举值；
		// 只有完全缺失时才说网关未说明原因。
		if trimmed := strings.TrimSpace(reason); trimmed != "" {
			return trimmed
		}
	}
	return T(lang, key)
}
