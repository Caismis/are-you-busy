package settings

import "strings"

// Widgets 是窗口逻辑依赖的最窄控件接口。
//
// 设计参考 sensor 包的做法：Win32 实现只负责「按 ID 读写控件」，
// 表单收集、校验、保存、测试结果处理、语言切换都在 UI 里，
// 因此这些逻辑可以在 Linux 上用 mock 完整测试。
type Widgets interface {
	Text(id ControlID) (string, error)
	SetText(id ControlID, s string) error
	SetEnabled(id ControlID, enabled bool) error
	SelectedIndex(id ControlID) (int, error)
	SetSelectedIndex(id ControlID, index int) error
	SetItems(id ControlID, items []string) error
	SetTitle(title string) error
}

// message 是一段可以随语言切换重新渲染的反馈文本。
type message struct {
	render func(Lang) string
}

func textMessage(key MsgKey, args ...any) message {
	return message{render: func(l Lang) string { return T(l, key, args...) }}
}

func errorMessage(err error) message {
	return message{render: func(l Lang) string { return ErrorMessage(l, err) }}
}

// UI 是窗口的「平台无关大脑」：保存当前语言、最近一次测试结果、反馈文本。
type UI struct {
	ctrl     *Controller
	w        Widgets
	lang     Lang
	msg      message
	lastTest *ConnResult
	testing  bool
}

// NewUI 构造 UI。
func NewUI(ctrl *Controller, w Widgets) *UI {
	return &UI{ctrl: ctrl, w: w, lang: ctrl.Language()}
}

// Init 初始化控件内容：下拉选项、表单值、文案、状态区。
func (u *UI) Init() error {
	if err := u.w.SetItems(FieldLogLevel.Control(), append([]string(nil), LogLevels...)); err != nil {
		return err
	}
	langs := make([]string, 0, len(Languages))
	for _, l := range Languages {
		langs = append(langs, LanguageLabel(l))
	}
	if err := u.w.SetItems(FieldLanguage.Control(), langs); err != nil {
		return err
	}
	if err := u.ApplyForm(u.ctrl.Form()); err != nil {
		return err
	}
	u.msg = textMessage(MsgNoteHint)
	return u.Relabel()
}

// Relabel 按当前语言刷新所有静态文案、反馈和状态区。
func (u *UI) Relabel() error {
	lang := u.lang
	if err := u.w.SetTitle(T(lang, MsgTitle)); err != nil {
		return err
	}
	for f := Field(0); f < Field(fieldCount); f++ {
		if err := u.w.SetText(f.LabelControl(), T(lang, f.LabelKey())); err != nil {
			return err
		}
	}
	buttons := map[ControlID]MsgKey{
		ControlTestButton:     MsgButtonTest,
		ControlSaveButton:     MsgButtonSave,
		ControlDefaultsButton: MsgButtonDefaults,
		ControlCancelButton:   MsgButtonCancel,
	}
	for id, key := range buttons {
		if err := u.w.SetText(id, T(lang, key)); err != nil {
			return err
		}
	}
	if err := u.w.SetText(ControlTokenNote, T(lang, MsgNoteToken)); err != nil {
		return err
	}
	if err := u.renderMessage(); err != nil {
		return err
	}
	if u.testing {
		if err := u.w.SetText(ControlTestResult, T(lang, MsgTestRunning)); err != nil {
			return err
		}
	} else if u.lastTest != nil {
		if err := u.w.SetText(ControlTestResult, u.lastTest.Message(lang)); err != nil {
			return err
		}
	}
	return u.RefreshStatus()
}

// ReadForm 从控件读取一屏表单值。
func (u *UI) ReadForm() (form Form, err error) {
	for _, f := range editableFields() {
		text, err := u.w.Text(f.Control())
		if err != nil {
			return form, &ValidationError{Key: MsgErrReadForm, Args: []any{err.Error()}}
		}
		setFieldText(&form, f, text)
	}
	level, err := u.w.SelectedIndex(FieldLogLevel.Control())
	if err != nil {
		return form, &ValidationError{Key: MsgErrReadForm, Args: []any{err.Error()}}
	}
	langIdx, err := u.w.SelectedIndex(FieldLanguage.Control())
	if err != nil {
		return form, &ValidationError{Key: MsgErrReadForm, Args: []any{err.Error()}}
	}
	form.LogLevelIndex = level
	form.Language = languageAt(langIdx)
	return form, nil
}

// ApplyForm 把表单值写回控件。
func (u *UI) ApplyForm(form Form) error {
	for _, f := range editableFields() {
		if err := u.w.SetText(f.Control(), fieldText(form, f)); err != nil {
			return &ValidationError{Key: MsgErrReadForm, Args: []any{err.Error()}}
		}
	}
	if err := u.w.SetSelectedIndex(FieldLogLevel.Control(), form.LogLevelIndex); err != nil {
		return &ValidationError{Key: MsgErrReadForm, Args: []any{err.Error()}}
	}
	if err := u.w.SetSelectedIndex(FieldLanguage.Control(), LanguageIndex(form.Language)); err != nil {
		return &ValidationError{Key: MsgErrReadForm, Args: []any{err.Error()}}
	}
	return nil
}

// HandleLanguageChange 响应用户切换界面语言：立即重渲染，不写盘。
func (u *UI) HandleLanguageChange() error {
	idx, err := u.w.SelectedIndex(FieldLanguage.Control())
	if err != nil {
		return err
	}
	u.lang = languageAt(idx)
	u.ctrl.SetLanguage(u.lang)
	return u.Relabel()
}

// Save 读取表单、校验、写文件并热更新。
func (u *UI) Save() error {
	form, err := u.ReadForm()
	if err != nil {
		u.setError(err)
		return err
	}
	if _, err := u.ctrl.Save(form); err != nil {
		u.setError(err)
		return err
	}
	// 正常路径下语言切换已经由 CBN_SELCHANGE 重渲染过；这里再同步一次，
	// 保证「改语言 + 保存」在同一次交互里也不会留下旧语言的文案。
	u.lang = NormalizeLang(string(form.Language))
	u.ctrl.SetLanguage(u.lang)
	u.msg = textMessage(MsgSaveOK)
	return u.Relabel()
}

// RestoreDefaults 把默认值填进表单（语言保持当前选择，避免边填边跳语言）。
func (u *UI) RestoreDefaults() error {
	form := u.ctrl.Defaults()
	form.Language = u.lang
	if err := u.ApplyForm(form); err != nil {
		u.setError(err)
		return err
	}
	u.msg = textMessage(MsgDefaultsFilled)
	if err := u.renderMessage(); err != nil {
		return err
	}
	return nil
}

// Cancel 丢弃未保存的修改，回到当前生效配置（并恢复已保存的语言）。
func (u *UI) Cancel() error {
	form := u.ctrl.Form()
	if err := u.ApplyForm(form); err != nil {
		u.setError(err)
		return err
	}
	u.lang = NormalizeLang(string(form.Language))
	u.ctrl.SetLanguage(u.lang)
	u.msg = textMessage(MsgNoteHint)
	return u.Relabel()
}

// BeginTest 读取表单并进入「测试中」状态；调用方负责在 goroutine 里跑测试。
func (u *UI) BeginTest() (Form, error) {
	form, err := u.ReadForm()
	if err != nil {
		u.setError(err)
		return form, err
	}
	u.testing = true
	if err := u.w.SetEnabled(ControlTestButton, false); err != nil {
		return form, err
	}
	if err := u.w.SetText(ControlTestResult, T(u.lang, MsgTestRunning)); err != nil {
		return form, err
	}
	return form, nil
}

// SetTestResult 展示测试结果并恢复按钮。
func (u *UI) SetTestResult(res ConnResult) error {
	u.testing = false
	u.lastTest = &res
	if err := u.w.SetEnabled(ControlTestButton, true); err != nil {
		return err
	}
	return u.w.SetText(ControlTestResult, res.Message(u.lang))
}

// RefreshStatus 刷新「连接状态 / 最近上报 / 本地缓存 / 配置文件 / 覆盖项」。
func (u *UI) RefreshStatus() error {
	text := statusText(u.lang, u.ctrl.Status(), u.ctrl.ConfigPath(), u.ctrl.OverrideFields())
	return u.w.SetText(ControlStatus, text)
}

func (u *UI) setError(err error) {
	u.msg = errorMessage(err)
	_ = u.renderMessage()
}

func (u *UI) renderMessage() error {
	if u.msg.render == nil {
		return nil
	}
	return u.w.SetText(ControlMessage, u.msg.render(u.lang))
}

// editableFields 返回文本/数字输入框对应的字段（不含两个下拉框）。
func editableFields() []Field {
	return []Field{FieldServer, FieldToken, FieldDevice, FieldActive, FieldIdle, FieldDeepIdle, FieldPoll}
}

// languageAt 把下拉框下标转成语言。
func languageAt(index int) Lang {
	if index >= 0 && index < len(Languages) {
		return Languages[index]
	}
	return LangZH
}

// truncateText 限制静态文本长度，避免超长错误信息把状态区撑爆/截断。
func truncateText(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-1]) + "…"
}

// displayPath 在配置文件路径不可用时给一个占位文本。
func displayPath(path string) string {
	if path == "" {
		return "—"
	}
	return path
}

// statusText 渲染状态区文本（Static 控件，用 \r\n 换行）。
func statusText(lang Lang, st Status, path string, overrides []Field) string {
	var lines []string
	switch {
	case st.Connected:
		lines = append(lines, T(lang, MsgStatusConnected))
	case st.LastError != "":
		lines = append(lines, T(lang, MsgStatusDisconnected, truncateText(st.LastError, 120)))
	default:
		lines = append(lines, T(lang, MsgStatusWaiting))
	}

	last := T(lang, MsgStatusNever)
	if !st.LastReport.IsZero() {
		last = st.LastReport.Local().Format("2006-01-02 15:04:05")
	}
	lines = append(lines, T(lang, MsgStatusLastReport, last))
	lines = append(lines, T(lang, MsgStatusSpool, st.SpoolCount))
	lines = append(lines, T(lang, MsgStatusConfigPath, truncateText(displayPath(path), 200)))

	if len(overrides) > 0 {
		labels := make([]string, 0, len(overrides))
		for _, f := range overrides {
			labels = append(labels, T(lang, f.LabelKey()))
		}
		lines = append(lines, T(lang, MsgStatusOverrides, truncateText(joinList(lang, labels), 200)))
	}
	return strings.Join(lines, "\r\n")
}
