package settings

// 设置窗口的面板：MyGo 原生 UI（github.com/egoist/mygo/ui），按 docs/DESIGN.md 的四段结构组织。
//
//	┌─ 状态条（常驻）──────────────────────────────────────────────┐
//	│ ● 已连接，上报正常 · 细节 · 缓存              [中|EN] │
//	│                                            [测试连接] [保存] │
//	└────────────────────────────────────────────────────────────┘
//	┌─ 必填：连接 ───────────────────────────────────────────────┐
//	│ 网关地址 / 访问凭证（👁 显示隐藏） / 设备标识   左说明 · 右控件 │
//	└────────────────────────────────────────────────────────────┘
//	┌─ 可选：采集节奏 ───────────────────────────────────────────┐
//	│ [活动时][空闲时][离开后] 三个间隔卡片组                       │
//	│ 通知拉取间隔 Slider + 数字读数 · 日志级别 Segmented           │
//	└────────────────────────────────────────────────────────────┘
//	┌─ 危险区（红）──────────────────────────────────────────────┐
//	│ 恢复默认（toast 二次确认，点「保存」后生效）                  │
//	└────────────────────────────────────────────────────────────┘
//
// 视图函数不依赖 *mygo.Window 与 App：ui.NewTester 能在 Linux 上真实渲染，
// 点击、输入、切换语言、保存、测试连接都能断言（见 panel_test.go）。

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// modPrimary 是保存的快捷键：Windows/Linux 上 Ctrl，macOS 上 Cmd。
var modPrimary = ui.Cmd

// Live 是窗口的运行时事件信号：连接状态、缓存条数、测试状态变化时递增。
// 状态条里的文本和颜色绑定它，因此状态刷新只更新状态条，不重建整个表单。
type Live = ui.Signal[int]

// Panel 是新版设置窗口。
type Panel struct {
	ctrl   *Controller
	logger *slog.Logger
	now    func() time.Time
	live   *Live
	// structure 只承载需要重建表单结构的值（语言、启动时固定字段）。
	// 运行状态变化不重建表单，避免定时刷新打断用户正在输入的焦点。
	structure *ui.Signal[string]

	// onClose 关闭窗口（回到托盘），由宿主（mygo 窗口）提供。
	onClose func()
	// onSaved 在保存成功后回调（宿主据此切换系统语言等）。
	onSaved func()

	mu         sync.Mutex
	b          *binder
	ctx        *ui.Context
	lastResult *ConnResult
	liveSeq    int
}

// setCtx 记录窗口的 Context（每次视图运行都会调用）。
func (p *Panel) setCtx(c *ui.Context) {
	p.mu.Lock()
	p.ctx = c
	p.mu.Unlock()
}

// Post 把 fn 投递到窗口线程执行（任何 goroutine 可调用）。
//
// 窗口还没渲染时直接忽略：没有界面就没有要更新的东西。
func (p *Panel) Post(fn func()) {
	p.mu.Lock()
	c := p.ctx
	p.mu.Unlock()
	if c == nil {
		return
	}
	c.Post(fn)
}

// PanelOptions 是 Panel 的构造参数。
type PanelOptions struct {
	Controller *Controller
	Logger     *slog.Logger
	// Now 注入时钟（测试用），默认 time.Now。
	Now func() time.Time
	// OnClose 在用户按「取消」/Esc 时调用（隐藏窗口，回到托盘）。
	OnClose func()
	// OnSaved 在保存成功后调用。
	OnSaved func()
}

// NewPanel 构造 Panel。
func NewPanel(opts PanelOptions) *Panel {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	p := &Panel{
		ctrl:      opts.Controller,
		logger:    logger.With("component", "settings-panel"),
		now:       now,
		live:      ui.NewSignal(0),
		structure: ui.NewSignal(""),
		onClose:   opts.OnClose,
		onSaved:   opts.OnSaved,
	}
	// DynamicOn 的第一次比较基线必须是当前结构；否则第一次后台状态刷新
	// 会把 "" 变成真实快照，无谓地重建表单并打断正在输入的焦点。
	p.structure.Set(p.snapshot())
	return p
}

// Live 返回窗口的事件信号。
func (p *Panel) Live() *Live { return p.live }

// Touch 通知窗口「当前值可能变了」。
//
// live 每次都递增，让状态条绑定刷新；structure 只有语言或固定字段说明
// 变化时才变，DynamicOn 因此只在需要重排表单结构时重建。
func (p *Panel) Touch() {
	p.mu.Lock()
	p.liveSeq++
	seq := p.liveSeq
	p.mu.Unlock()
	p.live.Set(seq)
	p.structure.Set(p.snapshot())
}

// snapshot 是表单结构的可比较表示；运行状态不在里面。
func (p *Panel) snapshot() string {
	lang := p.lang()
	var locks []string
	for _, f := range []Field{FieldServer, FieldToken, FieldDevice, FieldActive, FieldIdle, FieldDeepIdle, FieldPoll, FieldLogLevel} {
		locks = append(locks, p.ctrl.LockedBy(f, lang))
	}
	return strings.Join([]string{
		string(lang),
		strings.Join(locks, "|"),
	}, "\x00")
}

// binder 是一次视图运行里创建的全部信号（只在窗口线程访问）。
type binder struct {
	server, token, device *ui.Signal[string]
	// 三个间隔：字符串（文本框）与数字（Slider）双向同步。
	active, idle, deepIdle          *ui.Signal[string]
	activeNum, idleNum, deepIdleNum *ui.Signal[float64]
	poll                            *ui.Signal[string]
	pollNum                         *ui.Signal[float64]
	logIdx                          *ui.Signal[int]
	langIdx                         *ui.Signal[int]
	showToken, testing              *ui.Signal[bool]
	// time 让状态条跟着窗口时钟刷新（测试里是 Tester 的虚拟时钟）。
	time *ticker
	// scroll 持有滚动位置：语言切换触发结构重建时 ScrollView 本身也会重建，
	// 但用户的滚动位置不能丢。
	scroll *ui.ScrollState
}

// View 是窗口的视图函数：只运行一次，之后由信号驱动更新。
func (p *Panel) View() {
	// 记下窗口的 Context：后台 goroutine（连接测试、定时刷新）要把结果送回
	// 窗口线程，必须用它 Post；ui.Current 只在窗口线程上调用。
	p.setCtx(ui.Current())
	draft := p.ctrl.Draft()
	b := &binder{
		time:        newClock(p.now),
		server:      ui.NewSignal(draft.ServerURL),
		token:       ui.NewSignal(draft.Token),
		device:      ui.NewSignal(draft.DeviceID),
		active:      ui.NewSignal(draft.Active),
		idle:        ui.NewSignal(draft.Idle),
		deepIdle:    ui.NewSignal(draft.DeepIdle),
		activeNum:   ui.NewSignal(parseSecondsOr(draft.Active, IntervalActive.Min)),
		idleNum:     ui.NewSignal(parseSecondsOr(draft.Idle, IntervalIdle.Min)),
		deepIdleNum: ui.NewSignal(parseSecondsOr(draft.DeepIdle, IntervalDeepIdle.Min)),
		poll:        ui.NewSignal(draft.Poll),
		pollNum:     ui.NewSignal(parseSecondsOr(draft.Poll, 15)),
		logIdx:      ui.NewSignal(logLevelIndex(draft.LogLevel)),
		langIdx:     ui.NewSignal(LanguageIndex(draft.Language)),
		showToken:   ui.NewSignal(false),
		testing:     ui.NewSignal(false),
		scroll:      ui.NewScrollState(),
	}
	p.mu.Lock()
	p.b = b
	p.mu.Unlock()
	// 控件信号跟窗口同生命周期：窗口关闭时清掉，重开时重建。
	ui.OnCleanup(func() {
		p.mu.Lock()
		if p.b == b {
			p.b = nil
		}
		p.mu.Unlock()
	})

	bindInterval(b.active, b.activeNum)
	bindInterval(b.idle, b.idleNum)
	bindInterval(b.deepIdle, b.deepIdleNum)
	bindInterval(b.poll, b.pollNum)

	ui.Shortcut(modPrimary, ui.KeyS, func() { _ = p.Save() })
	ui.Shortcut(0, ui.KeyEscape, func() { p.Close() })

	ui.Column().Style(stPage, s.Padding(space6), s.Gap(space4)).Children(func() {
		// 只有结构信号驱动重建；运行状态走局部绑定。保持单个 Dynamic 重建区，
		// 避开真机在高频重建时见到的 MyGo beta Context 栈 panic。
		ui.DynamicOn(p.structure.Get, func(string) {
			// 状态条固定在滚动区外：它承载连接结论与保存入口，
			// 内容再高也不能随表单一起滚走。
			p.statusBar(b)
			ui.ScrollView().TrackScroll(b.scroll).Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Gap(space4), s.Width(s.Fill)).Children(func() {
					p.connectionCard(b)
					p.cadenceCard(b)
					p.dangerCard()
				})
			})
		})
	})
}

// bindInterval 把「字符串秒数」和「Slider 数字」双向同步。
// Slider 只产出数字，文本框只产出字符串；两边任一方变化都同步另一方。
func bindInterval(text *ui.Signal[string], num *ui.Signal[float64]) {
	ui.Watch(text.Get, func(v, prev string) {
		if n, err := strconv.Atoi(trimSpace(v)); err == nil && float64(n) != num.Peek() {
			num.Set(float64(n))
		}
	})
	ui.Watch(num.Get, func(v, prev float64) {
		want := strconv.Itoa(int(v))
		if n, err := strconv.Atoi(trimSpace(text.Peek())); err != nil || strconv.Itoa(n) != want {
			text.Set(want)
		}
	})
}

// trayState 用当前生效配置和运行时状态算出与托盘完全一致的五态。
func (p *Panel) trayState(now time.Time) TrayState {
	return ClassifyTray(p.ctrl.store.Get(), p.ctrl.Status(), now)
}

// statusBar 是常驻状态条：第一眼给结论、细节、下一步；操作固定在底部一行。
func (p *Panel) statusBar(b *binder) {
	lang := p.lang()

	ui.Column().Style(stCard, s.Gap(space2)).Children(func() {
		// 第一行：● 结论 · 细节。结论和托盘 tooltip 使用同一个 ClassifyTray 五态，
		// 用户拿托盘和窗口互相印证时不会看到两套说法。
		ui.Row().Style(s.Gap(space2), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Dynamic(func() s.Attr {
				p.live.Get()
				return stStatusDot(statusDotColor(statusColorForTray(p.trayState(b.time.Get()))))
			}))
			ui.Text(func() string {
				p.live.Get()
				return trayStateText(p.lang(), p.trayState(b.time.Get()))
			}).Style(s.Dynamic(func() s.Attr {
				p.live.Get()
				color := statusTextColor(statusColorForTray(p.trayState(b.time.Get())))
				return s.Of(stPlain, s.FontWeight(s.Semibold), s.TextColor(color))
			}))
			ui.Text(func() string {
				// 依赖时钟 + live：相对时间每秒走，状态变化时立即更新。
				p.live.Get()
				return statusDetail(p.lang(), p.ctrl.Status(), b.time.Get())
			}).Style(s.Of(stMuted, s.Grow(1), s.MaxLines(1)))
			ui.Text(func() string {
				p.live.Get()
				return SpoolText(p.lang(), p.ctrl.Status().SpoolCount)
			}).Style(s.Of(stMuted, s.NoShrink(true)))
		})
		// 第二行：下一步。空配置、凭证错误、地址/网络错误、久未上报都直接说
		// 该检查哪一项，而不是只把原始技术错误丢给用户。
		ui.Row().Style(s.Gap(space2), s.Align(s.Start)).Children(func() {
			ui.Text(func() string {
				p.live.Get()
				return nextStepText(p.lang(), p.ctrl.store.Get(), Draft{ServerURL: b.server.Get(), Token: b.token.Get(), DeviceID: b.device.Get()}, p.ctrl.Status(), b.time.Get())
			}).Style(s.Dynamic(func() s.Attr {
				p.live.Get()
				color := statusTextColor(statusColorForTray(p.trayState(b.time.Get())))
				return s.Of(stNextStep, s.TextColor(color), s.Grow(1))
			}))
		})
		// 第三行：presence 贡献。这里显示的是 server 融合判断中的本机角色，
		// 和上面的连接健康状态不是同一概念；连接正常不代表一定参与判断。
		ui.Row().Style(s.Gap(space2), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				p.live.Get()
				return contributionTextForState(p.lang(), p.ctrl.store.Get(), p.ctrl.Status(), b.time.Get())
			}).Style(s.Of(stMuted, s.Grow(1), s.MaxLines(1)))
		})
		// 第四行：语言切换 + 测试连接 + 保存（主按钮）。
		ui.Row().Style(s.Gap(space2), s.Justify(s.End), s.Align(s.Center)).Children(func() {
			ui.Segmented(b.langIdx, LanguageLabel(Languages[0]), LanguageLabel(Languages[1])).
				Label(T(lang, MsgLanguage)).
				OnChange(func() {
					p.ctrl.SetLanguage(Languages[clampIndex(b.langIdx.Peek(), len(Languages))])
					p.Touch()
				})
			ui.Button(func() string {
				if b.testing.Get() {
					return T(p.lang(), MsgTesting)
				}
				return T(p.lang(), MsgTestShort)
			}).Label(T(lang, MsgTest)).
				Disabled(func() bool { return b.testing.Get() }).
				OnClick(func() { p.Test(p.Draft()) })
			ui.PrimaryButton(T(lang, MsgSave)).Label(T(lang, MsgSave)).Style(stPrimaryButton).OnClick(func() { _ = p.Save() })
		})
	})
}

// connectionCard 是「连接」分组。
func (p *Panel) connectionCard(b *binder) {
	lang := p.lang()
	p.card(T(lang, MsgGroupConnection), T(lang, MsgGroupConnectionDsc), func() {
		// 第一行先告诉第一次使用的用户最少还差哪几项；它跟随输入即时变化。
		ui.Text(func() string {
			b.server.Get()
			b.token.Get()
			b.device.Get()
			return requiredProgressText(lang, Draft{ServerURL: b.server.Get(), Token: b.token.Get(), DeviceID: b.device.Get()})
		}).Style(s.Dynamic(func() s.Attr {
			b.server.Get()
			b.token.Get()
			b.device.Get()
			color := colWarning
			if len(missingRequiredNames(lang, b.server.Get(), b.token.Get(), b.device.Get())) == 0 {
				color = colSuccess
			}
			return s.Of(stHint, s.FontWeight(s.Medium), s.TextColor(color))
		}))
		// 网关地址：被固定时显示「由环境变量 AGW_SERVER_URL 设置」而不是输入框。
		p.lockedItemRow(FieldServer, MsgServer, MsgServerDesc, lang, func() {
			ui.TextInput(b.server).Placeholder(T(lang, MsgServerPh)).
				Label(T(lang, MsgServer)).Style(stInput)
		})
		// 访问凭证：眼睛切换显示/隐藏；下面写明明文保存。
		p.lockedItemRow(FieldToken, MsgToken, MsgTokenDesc, lang, func() {
			ui.Row().Style(stTokenRow).Children(func() {
				ui.TextInput(b.token).
					Password(func() bool { return !b.showToken.Get() }).
					Placeholder(T(lang, MsgToken)).
					Label(T(lang, MsgToken)).
					Style(stInput)
				ui.Button(func() string { return eyeGlyph(b.showToken.Get()) }).
					Label(func() string {
						if b.showToken.Get() {
							return T(lang, MsgTokenHide)
						}
						return T(lang, MsgTokenReveal)
					}).Style(stEyeButton).OnClick(func() { b.showToken.Set(!b.showToken.Get()) })
			})
			ui.Text(T(lang, MsgTokenPlain)).Style(stHint)
		})
		// 设备标识。
		p.lockedItemRow(FieldDevice, MsgDevice, MsgDeviceDesc, lang, func() {
			ui.TextInput(b.device).Label(T(lang, MsgDevice)).Style(stInput)
		})
	})
}

// cadenceCard 是「采集节奏」分组。
func (p *Panel) cadenceCard(b *binder) {
	lang := p.lang()
	p.card(T(lang, MsgGroupCadence), T(lang, MsgGroupCadenceDsc), func() {
		// 三个间隔是一组：卡片组，而不是三个孤立输入框。
		ui.Row().Style(s.Gap(space3), s.Wrap(true)).Children(func() {
			p.intervalCard(FieldActive, MsgActive, MsgActiveDesc, lang, b.activeNum)
			p.intervalCard(FieldIdle, MsgIdle, MsgIdleDesc, lang, b.idleNum)
			p.intervalCard(FieldDeepIdle, MsgDeepIdle, MsgDeepIdleDesc, lang, b.deepIdleNum)
		})
		// 拉取间隔是数值范围：Slider + 数字读数。
		p.lockedItemRow(FieldPoll, MsgPoll, MsgPollDesc, lang, func() {
			p.sliderRow(b.pollNum, 5, 300, T(lang, MsgPoll), T(lang, MsgPollReadout))
		})
		// 日志级别是 2–4 个互斥选项：Segmented control，而不是下拉框。
		p.lockedItemRow(FieldLogLevel, MsgLogLevel, MsgLogLevelDesc, lang, func() {
			// 分段的可访问名称就是级别名本身（radio 组由 Label 命名）。
			ui.Segmented(b.logIdx, LogLevels...).Label(T(lang, MsgLogLevel))
		})
	})
}

// intervalCard 画一个间隔卡片：标题、一句说明、Slider 与数字读数。
func (p *Panel) intervalCard(f Field, title, desc MsgKey, lang Lang, num *ui.Signal[float64]) {
	r, _ := Range(f)
	ui.Column().Style(stIntervalCard, s.Width(s.Px(200))).Children(func() {
		ui.Text(T(lang, title)).Style(stItemTitle)
		ui.Text(T(lang, desc)).Style(stItemDesc)
		if locked := p.ctrl.LockedBy(f, lang); locked != "" {
			ui.Text(locked).Style(stHint).Label(T(lang, title))
			return
		}
		p.sliderRow(num, r.Min, r.Max, T(lang, title), "%s "+T(lang, MsgUnitSeconds))
	})
}

// sliderRow 画「Slider + 数字读数」一行；读数在范围外时显示「以上」。
func (p *Panel) sliderRow(num *ui.Signal[float64], lo, hi float64, label, readoutFormat string) {
	ui.Row().Style(s.Gap(space3), s.Align(s.Center)).Children(func() {
		ui.Slider(num, lo, hi).Label(label).Style(s.Width(s.Px(160)))
		ui.Text(readout(num.Get, readoutFormat)).Style(s.Of(stPlain, s.MinWidth(s.Px(64))))
	})
}

// readout 把数值信号格式化成读数文字（绑定，不读信号）。
func readout(value func() float64, format string) func() string {
	return func() string { return fmt.Sprintf(format, strconv.Itoa(int(value()))) }
}

// dangerCard 是最后的危险区。
func (p *Panel) dangerCard() {
	lang := p.lang()
	ui.Column().Style(stDangerCard, s.Gap(space3)).Children(func() {
		ui.Row().Style(stRow).Children(func() {
			ui.Column().Style(stTextColumn).Children(func() {
				ui.Text(T(lang, MsgGroupDanger)).Style(s.Of(stGroupTitle, s.TextColor(colDanger)))
				ui.Text(T(lang, MsgResetDefaultsDesc)).Style(stGroupDesc)
			})
			ui.Row().Style(s.Grow(1), s.Justify(s.End), s.Align(s.Center)).Children(func() {
				ui.Button(T(lang, MsgResetDefaults)).Label(T(lang, MsgResetDefaults)).Style(stDangerButton).OnClick(func() { p.ConfirmReset() })
			})
		})
	})
}

// card 画一个分组卡片：标题、一句说明，然后是内容。
func (p *Panel) card(title, desc string, body func()) {
	ui.Column().Style(stCard).Children(func() {
		ui.Column().Style(s.Gap(space1)).Children(func() {
			ui.Text(title).Style(stGroupTitle)
			ui.Text(desc).Style(stGroupDesc)
		})
		body()
	})
}

// lockedItemRow 画两栏行；字段被环境变量/命令行固定时，右栏变成只读说明，
// 而不是一个改了也不生效的输入框。
func (p *Panel) lockedItemRow(f Field, title, desc MsgKey, lang Lang, control func()) {
	ui.Row().Style(stRow).Children(func() {
		ui.Column().Style(stTextColumn).Children(func() {
			ui.Text(T(lang, title)).Style(stItemTitle)
			ui.Text(T(lang, desc)).Style(stItemDesc)
		})
		if locked := p.ctrl.LockedBy(f, lang); locked != "" {
			ui.Column().Style(stControlColumn).Children(func() {
				ui.Text(locked).Style(stLockedValue).Label(T(lang, title))
			})
			return
		}
		ui.Column().Style(stControlColumn).Children(control)
	})
}

// ---- 窗口逻辑入口（宿主、托盘与测试调用） ----

// Draft 返回界面当前值（从控件信号读出）。
func (p *Panel) Draft() Draft {
	d := p.ctrl.Draft()
	d.Language = p.lang()
	p.mu.Lock()
	b := p.b
	p.mu.Unlock()
	if b == nil {
		return d
	}
	d.ServerURL = b.server.Peek()
	d.Token = b.token.Peek()
	d.DeviceID = b.device.Peek()
	d.Active = b.active.Peek()
	d.Idle = b.idle.Peek()
	d.DeepIdle = b.deepIdle.Peek()
	d.Poll = b.poll.Peek()
	d.LogLevel = LogLevels[clampIndex(b.logIdx.Peek(), len(LogLevels))]
	d.ShowToken = b.showToken.Peek()
	return d
}

// ApplyDraft 把草稿写回界面控件（恢复默认、取消时调用）。
func (p *Panel) ApplyDraft(d Draft) error {
	p.mu.Lock()
	b := p.b
	p.mu.Unlock()
	if b == nil {
		return errNoPanel
	}
	b.server.Set(d.ServerURL)
	b.token.Set(d.Token)
	b.device.Set(d.DeviceID)
	b.active.Set(d.Active)
	b.activeNum.Set(parseSecondsOr(d.Active, IntervalActive.Min))
	b.idle.Set(d.Idle)
	b.idleNum.Set(parseSecondsOr(d.Idle, IntervalIdle.Min))
	b.deepIdle.Set(d.DeepIdle)
	b.deepIdleNum.Set(parseSecondsOr(d.DeepIdle, IntervalDeepIdle.Min))
	b.poll.Set(d.Poll)
	b.pollNum.Set(parseSecondsOr(d.Poll, 15))
	b.logIdx.Set(logLevelIndex(d.LogLevel))
	return nil
}

// errNoPanel 表示窗口还没渲染出来。
var errNoPanel = &ValidationError{Key: MsgErrSaveFile}

// Language 返回当前界面语言。
func (p *Panel) Language() Lang { return p.lang() }

// SwitchLanguage 切换界面语言（立即重渲染；下一次保存时持久化）。
func (p *Panel) SwitchLanguage(l Lang) {
	p.ctrl.SetLanguage(l)
	p.mu.Lock()
	b := p.b
	p.mu.Unlock()
	if b != nil {
		b.langIdx.Set(LanguageIndex(l))
	}
	p.Touch()
}

// Testing 报告「测试连接」是否在进行中。
func (p *Panel) Testing() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.b != nil && p.b.testing.Peek()
}

// Save 校验并保存草稿；失败时同时用 toast 告诉用户原因。
func (p *Panel) Save() error {
	d := p.Draft()
	if _, err := p.ctrl.Save(d); err != nil {
		p.showToast(T(p.lang(), MsgSaveFailed, ErrorMessage(p.lang(), err)), "error")
		return err
	}
	p.showToast(T(p.lang(), MsgSaveOK), "")
	p.Touch()
	if p.onSaved != nil {
		p.onSaved()
	}
	return nil
}

// ReadForm 返回当前界面值并用同一套校验检查一遍。
func (p *Panel) ReadForm() (Draft, error) {
	d := p.Draft()
	_, err := BuildConfig(d, p.ctrl.store.Get())
	return d, err
}

// Test 用界面上的值测连接：先 /healthz，再带 token 打 /api/v1/status。
// 在后台 goroutine 里跑，结果回到窗口线程后以 toast 呈现。
func (p *Panel) Test(d Draft) {
	p.mu.Lock()
	if p.b == nil || p.b.testing.Peek() {
		p.mu.Unlock()
		return
	}
	p.b.testing.Set(true)
	p.mu.Unlock()
	p.Touch()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res := p.ctrl.Test(ctx, d)
		p.Post(func() { p.ApplyTestResult(res) })
	}()
}

// SetTestResult 把测试结果写回窗口（任意 goroutine 可调用）。
func (p *Panel) SetTestResult(res ConnResult) {
	p.Post(func() { p.ApplyTestResult(res) })
}

// ApplyTestResult 在窗口线程上展示测试结果（toast + 状态条恢复）。
func (p *Panel) ApplyTestResult(res ConnResult) {
	p.mu.Lock()
	if p.b != nil {
		p.b.testing.Set(false)
	}
	p.lastResult = &res
	p.mu.Unlock()
	p.Touch()
	ui.Current().AddToast(ui.Toast{
		ID:          "test-connection",
		Title:       res.Message(p.lang()),
		Description: T(p.lang(), MsgTest),
		Type:        res.ToastType(),
	})
}

// LastResult 返回最近一次测试连接的结果。
func (p *Panel) LastResult() (ConnResult, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lastResult == nil {
		return ConnResult{}, false
	}
	return *p.lastResult, true
}

// ResetDefaults 把默认值填进界面（不确认；点「保存」后才生效）。
func (p *Panel) ResetDefaults() error {
	if err := p.ApplyDraft(p.ctrl.Defaults()); err != nil {
		return err
	}
	p.showToast(T(p.lang(), MsgResetDone), "")
	return nil
}

// ConfirmReset 用带「恢复默认」动作按钮的 toast 二次确认，避免误触。
func (p *Panel) ConfirmReset() {
	lang := p.lang()
	ui.Current().AddToast(ui.Toast{
		ID:       "confirm-reset",
		Title:    T(lang, MsgResetConfirm),
		Action:   T(lang, MsgResetAction),
		Type:     "error",
		OnAction: func() { _ = p.ResetDefaults() },
	})
}

// SetOnClose 注入「关闭窗口」的实现（宿主填入「隐藏窗口」）。
func (p *Panel) SetOnClose(fn func()) { p.onClose = fn }

// SetOnSaved 注入保存成功后的回调（宿主用来同步系统语言等）。
func (p *Panel) SetOnSaved(fn func()) { p.onSaved = fn }

// Close 关闭窗口（回到托盘，不退出进程）。
func (p *Panel) Close() {
	if p.onClose != nil {
		p.onClose()
	}
}

func (p *Panel) showToast(title, kind string) {
	ui.Current().AddToast(ui.Toast{Title: title, Type: kind, ID: title})
}

// ShowToast 在窗口线程上弹一个提示（测试与宿主可用）。
func (p *Panel) ShowToast(title, kind string) { p.showToast(title, kind) }

// lang 返回当前界面语言。
func (p *Panel) lang() Lang { return p.ctrl.Language() }

// ---- 小工具 ----

// clampIndex 把下标夹到 [0, n)。
func clampIndex(i, n int) int {
	if i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
}

// parseSecondsOr 解析正整数秒，失败时用 fallback。
func parseSecondsOr(text string, fallback float64) float64 {
	n, err := strconv.Atoi(trimSpace(text))
	if err != nil || n <= 0 {
		return fallback
	}
	return float64(n)
}

// trimSpace 去掉首尾的 ASCII 空白。
func trimSpace(s string) string {
	start, end := 0, len(s)
	isSpace := func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }
	for start < end && isSpace(s[start]) {
		start++
	}
	for end > start && isSpace(s[end-1]) {
		end--
	}
	return s[start:end]
}

// eyeGlyph 返回显示/隐藏凭证按钮上的图标（用系统 emoji 字体，无需自带图标文件）。
func eyeGlyph(shown bool) string {
	if shown {
		return "🙈"
	}
	return "👁"
}
