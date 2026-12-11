// WebUI 双语文案：中文与英文。
//
// 语言选择顺序：localStorage 里用户手动选的 > 浏览器语言 > 中文。
// 切换语言后立即重渲染，不需要重新拉数据（app.js 的 render* 都调用 t()）。
'use strict';

const I18N = {
  zh: {
    // 静态标签
    refresh: '刷新',
    testConnection: '测试连接',
    currentState: '当前状态',
    stateExplain: '网关把你的设备信号融合成这一个结论，Agent 据此决定要不要打扰你。',
    interruptibility: '可打扰程度',
    meterLow: '别打扰',
    meterHigh: '随时可以',
    reasons: '判断依据',
    reasonsExplain: '网关给出这些理由，你据此判断它猜得对不对。',
    confidence: '置信度',
    pending: '待投递通知',
    devices: '参与状态判断',
    explicitAndFocus: '主动状态 / 专注计时器',
    focusExplain: '手动告诉网关你在忙什么，它会覆盖信号推断的结果。',
    focusNone: '没有进行中的专注时段。',
    focus25: '专注 25 分钟',
    focus60: '60 分钟',
    clearState: '清除状态',
    queue: '通知队列',
    queueExplain: 'Agent 提交的通知在这里排队，等你空闲时投递。',
    deviceAndAgents: '设备与 Agent',
    deviceExplain: '谁在上报信号，谁在调用网关。',
    deviceList: '设备',
    agentList: '已注册 Agent',
    sendTest: '发起测试通知',
    sendExplain: '发一条看投递时机对不对。',
    fieldTitle: '标题',
    fieldBody: '正文（可选）',
    fieldPriority: '优先级',
    fieldPolicy: '投递策略',
    submit: '提交',

    // 筛选项
    f_all: '全部',
    f_queued: '排队中',
    f_scheduled: '已排期',
    f_delivered: '已投递',
    f_read: '已读',
    f_expired: '已过期',
    f_cancelled: '已取消',

    // 占位符
    phTitle: '例如：构建已完成',
    phBody: '可以不填',
    defaultTitle: '测试通知',
    defaultBody: '验证 breakpoint 择时投递',

    // 连接状态
    connecting: '连接中…',
    connected: '已连接',
    needToken: '未配置凭证',

    // 用户状态
    s_deep_focus: '深度专注',
    s_working: '工作中',
    s_idle: '空闲',
    s_away: '离开',
    s_meeting: '会议中',
    s_sleeping: '睡眠中',

    // 状态说明（一句人话）
    note_deep_focus: '你现在专心做一件事，通知会等到你停下来。',
    note_working: '你在工作，普通通知可以等自然间歇。',
    note_idle: '你现在有空，通知可以直接投给你。',
    note_away: '你不在设备前，通知会先攒着。',
    note_meeting: '你在通话中，只有紧急通知会打断你。',
    note_sleeping: '你在休息，通知会等到你起床。',
    note_unknown: '网关还不了解你的状态。',

    // 状态条
    sourceExplicit: '主动设置',
    sourceInferred: '信号推断',
    statusDetail: '{devices} 台设备 · 最近上报 {ago} · 来源{src}',
    updatedAgo: '{n} 秒前',
    updatedAgoMin: '{n} 分钟前',
    updatedAgoHour: '{n} 小时前',
    inFuture: '{t} 之后',
    neverReported: '从未上报',

    // 预计恢复
    freeAt: '预计 {t} 空闲',
    freeAtNone: '空闲时间未知',

    // 窗口
    windowOpen: '窗口已开 {q}',
    windowClosed: '等自然间歇',
    windowNone: '—',

    // 有效期限
    validUntil: '本判断有效至 {t}，之后 Agent 应重新查询。',

    // 主动状态 / 专注
    explicitTag: '主动状态：{s}',
    interruptible: '可打扰 {p}',
    until: '至 {t}',
    focusTag: '专注：{label}',
    focusUnnamed: '未命名',
    remaining: '剩余 {d}',

    // 时长
    durHour: '{h} 小时 {m} 分',
    durMin: '{m} 分 {s} 秒',

    // 通知
    noNotes: '队列是空的。可以用下面的表单发一条测试。',
    noteSource: '来自 {v}',
    notePolicy: '策略 {v}',
    noteCreated: '创建 {t}',
    noteDelivered: '投递 {t}',
    noteRead: '已读 {t}',
    noteAttempts: '尝试 {n} 次',
    noteError: '错误 {e}',
    cancel: '取消',

    // 设备
    noDevices: '还没有设备上报信号。',
    devForeground: '前台 {v}',
    devLocked: '锁屏',
    devUnlocked: '亮屏',
    devFullscreen: '全屏',
    devMedia: '麦克风或摄像头占用',
    devNoDetail: '无明细',
    devCurrent: '参与当前判断',
    devStale: '信号过旧',
    devLastReport: '最后上报 {ago}',

    // Agent
    noAgents: '还没有 Agent 注册。',
    agentLastSeen: '最后活跃 {ago}',

    // 测试连接
    testing: '正在测试…',
    testOk: '连接正常 · 网关延迟 {ms} 毫秒',
    testFailed: '连接失败：{reason}',
    testBadUrl: '网关地址无效，应形如 http://192.168.1.10:8787',
    testAuthFailed: '凭证无效，请检查 token 是否与网关的 AGW_TOKEN 一致',
    testUnreachable: '无法连到网关，请检查地址和端口',
    testTimeout: '连接超时',

    // 操作反馈
    toastFocusStarted: '已开始专注 {n} 分钟',
    toastCleared: '已清除',
    toastSubmitted: '已提交',
    toastCancelled: '已取消',
    toastNeedToken: '需要凭证',
    toastTitleEmpty: '标题不能为空',
    toastFailed: '操作失败',
    lastSubmit: '上次提交：{t}',

    // token 提示框
    tokenPrompt: '请输入 AGW_TOKEN（网关启动时设置的那个 bearer token）：',
    tokenInvalid: '凭证无效或已过期；这里要填设备凭证 AGW_TOKEN，不是 Agent MCP token',

    // 其他
    noReasons: '网关没有给出理由。',
    dash: '—',
    langToggle: 'EN',
  },

  en: {
    refresh: 'Refresh',
    testConnection: 'Test connection',
    currentState: 'Current state',
    stateExplain: 'The gateway fuses your device signals into this one conclusion, and agents use it to decide whether to interrupt you.',
    interruptibility: 'Interruptibility',
    meterLow: 'Do not disturb',
    meterHigh: 'Anytime',
    reasons: 'Why',
    reasonsExplain: 'The gateway gives these reasons so you can judge whether it read you right.',
    confidence: 'Confidence',
    pending: 'Pending notifications',
    devices: 'Contributing devices',
    explicitAndFocus: 'Explicit state / focus timer',
    focusExplain: 'Tell the gateway what you are doing; it overrides what the signals suggest.',
    focusNone: 'No focus session running.',
    focus25: 'Focus 25 min',
    focus60: '60 min',
    clearState: 'Clear state',
    queue: 'Notification queue',
    queueExplain: 'Notifications from agents wait here until you are free.',
    deviceAndAgents: 'Devices and agents',
    deviceExplain: 'Who reports signals, and who calls the gateway.',
    deviceList: 'Devices',
    agentList: 'Registered agents',
    sendTest: 'Send a test notification',
    sendExplain: 'Send one to see whether the timing feels right.',
    fieldTitle: 'Title',
    fieldBody: 'Body (optional)',
    fieldPriority: 'Priority',
    fieldPolicy: 'Delivery policy',
    submit: 'Submit',

    f_all: 'All',
    f_queued: 'Queued',
    f_scheduled: 'Scheduled',
    f_delivered: 'Delivered',
    f_read: 'Read',
    f_expired: 'Expired',
    f_cancelled: 'Cancelled',

    phTitle: 'e.g. build finished',
    phBody: 'optional',
    defaultTitle: 'Test notification',
    defaultBody: 'Verify breakpoint-timed delivery',

    connecting: 'Connecting…',
    connected: 'Connected',
    needToken: 'No credential',

    s_deep_focus: 'Deep focus',
    s_working: 'Working',
    s_idle: 'Idle',
    s_away: 'Away',
    s_meeting: 'In a meeting',
    s_sleeping: 'Sleeping',

    note_deep_focus: 'You are concentrating on one thing, so notifications wait until you pause.',
    note_working: 'You are working, so ordinary notifications can wait for a natural pause.',
    note_idle: 'You are free, so notifications can come straight to you.',
    note_away: 'You are away from your devices, so notifications are held.',
    note_meeting: 'You are on a call, so only urgent notifications interrupt.',
    note_sleeping: 'You are resting, so notifications wait until you wake up.',
    note_unknown: 'The gateway does not know your state yet.',

    sourceExplicit: 'set explicitly',
    sourceInferred: 'inferred from signals',
    statusDetail: '{devices} devices · last report {ago} · source: {src}',
    updatedAgo: '{n}s ago',
    updatedAgoMin: '{n}min ago',
    updatedAgoHour: '{n}h ago',
    inFuture: 'in {t}',
    neverReported: 'never',

    freeAt: 'free around {t}',
    freeAtNone: 'free time unknown',

    windowOpen: 'window open {q}',
    windowClosed: 'waiting for a pause',
    windowNone: '—',

    validUntil: 'Valid until {t}; agents should query again after that.',

    explicitTag: 'Explicit: {s}',
    interruptible: 'interruptible {p}',
    until: 'until {t}',
    focusTag: 'Focus: {label}',
    focusUnnamed: 'unnamed',
    remaining: '{d} left',

    durHour: '{h}h {m}m',
    durMin: '{m}m {s}s',

    noNotes: 'The queue is empty. Use the form below to send a test.',
    noteSource: 'from {v}',
    notePolicy: 'policy {v}',
    noteCreated: 'created {t}',
    noteDelivered: 'delivered {t}',
    noteRead: 'read {t}',
    noteAttempts: '{n} attempts',
    noteError: 'error {e}',
    cancel: 'Cancel',

    noDevices: 'No device has reported yet.',
    devForeground: 'foreground {v}',
    devLocked: 'locked',
    devUnlocked: 'screen on',
    devFullscreen: 'fullscreen',
    devMedia: 'mic or camera in use',
    devNoDetail: 'no detail',
    devCurrent: 'in current status',
    devStale: 'stale signal',
    devLastReport: 'last report {ago}',

    noAgents: 'No agent registered yet.',
    agentLastSeen: 'last seen {ago}',

    testing: 'Testing…',
    testOk: 'Connection fine · gateway latency {ms}ms',
    testFailed: 'Connection failed: {reason}',
    testBadUrl: 'Gateway address is invalid; it should look like http://192.168.1.10:8787',
    testAuthFailed: 'Credential rejected; check that the token matches the gateway AGW_TOKEN',
    testUnreachable: 'Cannot reach the gateway; check the address and port',
    testTimeout: 'Connection timed out',

    toastFocusStarted: 'Focus started for {n} min',
    toastCleared: 'Cleared',
    toastSubmitted: 'Submitted',
    toastCancelled: 'Cancelled',
    toastNeedToken: 'Credential required',
    toastTitleEmpty: 'Title cannot be empty',
    toastFailed: 'Action failed',
    lastSubmit: 'Last submit: {t}',

    tokenPrompt: 'Enter AGW_TOKEN (the bearer token the gateway was started with):',
    tokenInvalid: 'Credential is invalid or expired; use the device credential AGW_TOKEN, not an agent MCP token',

    noReasons: 'The gateway gave no reasons.',
    dash: '—',
    langToggle: '中文',
  },
};

const LANG_KEY = 'agw_lang';

function detectLang() {
  try {
    const saved = localStorage.getItem(LANG_KEY);
    if (saved === 'zh' || saved === 'en') return saved;
  } catch (_) { /* localStorage 不可用时退回浏览器语言 */ }
  const nav = (navigator.language || '').toLowerCase();
  return nav.startsWith('zh') ? 'zh' : 'en';
}

let currentLang = detectLang();

// t() 取文案并做 {key} 插值。缺失 key 时返回 key 本身，方便在界面上直接发现漏翻。
function t(key, vars) {
  const dict = I18N[currentLang] || I18N.zh;
  let s = dict[key];
  if (s === undefined) {
    const fallback = I18N.zh[key];
    s = fallback === undefined ? key : fallback;
  }
  if (vars) {
    s = s.replace(/\{(\w+)\}/g, (m, k) => (vars[k] !== undefined ? vars[k] : m));
  }
  return s;
}

function setLang(lang) {
  if (lang !== 'zh' && lang !== 'en') return;
  currentLang = lang;
  try { localStorage.setItem(LANG_KEY, lang); } catch (_) { /* 忽略 */ }
  document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en';
  applyStaticI18n();
}

// applyStaticI18n 把带 data-i18n / data-i18n-placeholder 的元素一次性刷新。
function applyStaticI18n() {
  for (const el of document.querySelectorAll('[data-i18n]')) {
    el.textContent = t(el.dataset.i18n);
  }
  for (const el of document.querySelectorAll('[data-i18n-placeholder]')) {
    el.placeholder = t(el.dataset.i18nPlaceholder);
  }
  const toggle = document.getElementById('langToggle');
  if (toggle) toggle.textContent = t('langToggle');
  document.title = 'Are you busy?';
}
