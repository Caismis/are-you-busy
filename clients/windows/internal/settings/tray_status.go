package settings

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/attention-gateway/client-windows/internal/config"
)

// TrayState 是托盘图标/提示要表达的运行状态。
//
// 状态不能只靠颜色：每种状态都有独立形状，tooltip 第一行也明确写出文字。
type TrayState int

const (
	TrayUnconfigured TrayState = iota // 缺 server/token/device 任一项
	TrayDisconnected                  // 已配置，但最近一次通信失败
	TrayStale                         // 通信正常，但信号上报超过容忍窗口
	TrayOK                            // 通信正常且最近有信号上报
	TrayWaiting                       // 已配置，启动后还没有第一次通信结果
)

// TraySummary 把当前配置和运行时状态渲染成托盘状态与 tooltip。
//
// 结果保持短句：Windows tooltip 上限是 128 个 UTF-16 单元，不能塞进技术错误原文。
func TraySummary(lang Lang, cfg config.Config, st Status, now time.Time) (TrayState, string) {
	state := ClassifyTray(cfg, st, now)
	stateText := trayStateText(lang, state)
	lines := []string{
		fmt.Sprintf("%s: %s", T(lang, MsgTrayTitle), stateText),
		fmt.Sprintf("%s: %s", T(lang, MsgTrayLastReport), lastReportText(lang, st.LastReport, now)),
	}
	if contribution := TrayContributionText(lang, st); contribution != "" {
		lines = append(lines, contribution)
	}
	lines = append(lines, traySpoolText(lang, st.SpoolCount))
	return state, strings.Join(lines, "\n")
}

// ClassifyTray 按用户关心的四类问题归纳状态，另保留启动初期的 waiting。
func ClassifyTray(cfg config.Config, st Status, now time.Time) TrayState {
	if cfg.ServerURL == "" || cfg.Token == "" || cfg.DeviceID == "" {
		return TrayUnconfigured
	}
	if !st.Connected {
		if st.LastError == "" && st.LastReport.IsZero() {
			return TrayWaiting
		}
		return TrayDisconnected
	}
	if st.LastReport.IsZero() || now.Sub(st.LastReport) > trayStaleAfter(cfg) {
		return TrayStale
	}
	return TrayOK
}

// trayStaleAfter 是「已连接但最近没上报」的保守容忍窗口。
// 离开后最长一个 deep-idle 周期不上报仍是设计内行为，所以容忍两个完整周期；
// 一分钟下限避免测试/自定义小间隔把短暂抖动误报成异常。
func trayStaleAfter(cfg config.Config) time.Duration {
	d := 2 * cfg.DeepIdleInterval
	if d < time.Minute {
		return time.Minute
	}
	return d
}

// traySpoolText 在托盘里始终显示数字；即使缓存为空，0 也是用户需要的待发条数。
func traySpoolText(lang Lang, n int) string {
	return T(lang, MsgStatusSpool, n)
}

func trayStateText(lang Lang, state TrayState) string {
	switch state {
	case TrayUnconfigured:
		return T(lang, MsgTrayUnconfigured)
	case TrayDisconnected:
		return T(lang, MsgTrayDisconnected)
	case TrayStale:
		return T(lang, MsgTrayStale)
	case TrayOK:
		return T(lang, MsgTrayOK)
	default:
		return T(lang, MsgStatusWaiting)
	}
}

func lastReportText(lang Lang, last time.Time, now time.Time) string {
	if last.IsZero() {
		return T(lang, MsgStatusNever)
	}
	d := now.Sub(last)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return T(lang, MsgStatusLastReportS, strconv.Itoa(int(d.Seconds())))
	case d < time.Hour:
		return T(lang, MsgStatusLastReportM, strconv.Itoa(int(d.Minutes())))
	default:
		return T(lang, MsgStatusLastReportH, strconv.Itoa(int(d.Hours())))
	}
}
