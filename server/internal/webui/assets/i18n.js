// WebUI 双语文案：中文（默认）与英文。
//
// 语言选择顺序：localStorage 里用户手动选的 > 浏览器语言 > 中文。
// 切换语言后立即重渲染，不需要重新拉数据（数据由 app.js 的 render* 负责，
// 它们都会调用 t() 取文案）。
'use strict';

const I18N = {
  zh: {
    // 静态标签
    refresh: '刷新',
    currentState: '当前状态',
    interruptibility: '可打扰程度',
    confidence: '置信度',
    pending: '待投递通知',
    devices: '在线设备',
    reasons: '判断依据',
    explicitAndFocus: '主动状态 / 专注计时器',
    focus25: '专注 25 分钟',
    focus60: '60 分钟',
    clearState: '清除状态',
    queue: '通知队列',
    deviceList: '设备',
    agentList: '已注册 Agent',
    sendTest: '发起测试通知',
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
    phTitle: '标题，例如：构建已完成',
    phBody: '正文（可选）',
    defaultTitle: '测试通知',
    defaultBody: '验证 breakpoint 择时投递',

    // 连接状态
    connecting: '连接中…',
    connected: '已连接',
    needToken: '未配置 token',
    authFailed: '认证失败',

    // 用户状态
    s_deep_focus: '深度专注',
    s_working: '工作中',
    s_idle: '空闲',
    s_away: '离开',
    s_meeting: '会议中',
    s_sleeping: '睡眠中',

    // 来源
    sourceExplicit: '主动设置',
    sourceInferred: '信号推断',
    sourceLine: '来源 {src} · 更新于 {ago}',
    updatedAgo: '{n} 秒前',
    updatedAgoMin: '{n} 分钟前',
    updatedAgoHour: '{n} 小时前',
    inFuture: '未来 {t}',

    // 预计恢复
    freeAt: '预计恢复 {t}',
    freeAtNone: '预计恢复 —',

    // 窗口
    windowOpen: '窗口已开 {q}',
    windowClosed: '窗口关闭',
    windowNone: '窗口 —',

    // 有效期限
    validUntil: '本判断有效至 {t}（过期后 Agent 应重新查询）',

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
    noNotes: '没有通知。可以用下方表单发一条测试。',
    noteSource: '来源 {v}',
    notePolicy: '策略 {v}',
    noteCreated: '创建 {t}',
    noteDelivered: '投递 {t}',
    noteRead: '已读 {t}',
    noteAttempts: '尝试 {n} 次',
    noteError: '错误 {e}',
    cancel: '取消',

    // 设备
    noDevices: '还没有设备上报信号',
    devForeground: '前台 {v}',
    devLocked: '锁屏',
    devUnlocked: '亮屏',
    devFullscreen: '全屏',
    devMedia: '会议设备占用',
    devNoDetail: '无明细',
    devLastReport: '最后上报 {ago}',

    // Agent
    noAgents: '还没有 Agent 注册',
    agentLastSeen: '最后活跃 {ago}',

    // 操作反馈
    toastFocusStarted: '已开始专注 {n} 分钟',
    toastCleared: '已清除',
    toastSubmitted: '已提交',
    toastCancelled: '已取消',
    toastNeedToken: '需要 token',
    toastTitleEmpty: '标题不能为空',
    toastFailed: '操作失败',
    lastSubmit: '上次提交：{t}',

    // token 提示框
    tokenPrompt: '请输入 AGW_TOKEN（server 启动时设置的那个 bearer token）：',
    tokenInvalid: 'token 无效或已过期',

    // 其他
    noReasons: '无依据',
    loading: '加载中…',
    dash: '—',
    langToggle: 'EN',
  },

  en: {
    refresh: 'Refresh',
    currentState: 'Current state',
    interruptibility: 'Interruptibility',
    confidence: 'Confidence',
    pending: 'Pending notifications',
    devices: 'Devices online',
    reasons: 'Why',
    explicitAndFocus: 'Explicit state / focus timer',
    focus25: 'Focus 25 min',
    focus60: '60 min',
    clearState: 'Clear state',
    queue: 'Notification queue',
    deviceList: 'Devices',
    agentList: 'Registered agents',
    sendTest: 'Send a test notification',
    submit: 'Submit',

    f_all: 'All',
    f_queued: 'Queued',
    f_scheduled: 'Scheduled',
    f_delivered: 'Delivered',
    f_read: 'Read',
    f_expired: 'Expired',
    f_cancelled: 'Cancelled',

    phTitle: 'Title, e.g. build finished',
    phBody: 'Body (optional)',
    defaultTitle: 'Test notification',
    defaultBody: 'Verify breakpoint-timed delivery',

    connecting: 'Connecting…',
    connected: 'Connected',
    needToken: 'No token',
    authFailed: 'Auth failed',

    s_deep_focus: 'Deep focus',
    s_working: 'Working',
    s_idle: 'Idle',
    s_away: 'Away',
    s_meeting: 'In a meeting',
    s_sleeping: 'Sleeping',

    sourceExplicit: 'set explicitly',
    sourceInferred: 'inferred from signals',
    sourceLine: 'Source: {src} · updated {ago}',
    updatedAgo: '{n}s ago',
    updatedAgoMin: '{n}min ago',
    updatedAgoHour: '{n}h ago',
    inFuture: 'in the future at {t}',

    freeAt: 'Free around {t}',
    freeAtNone: 'Free around —',

    windowOpen: 'Window open {q}',
    windowClosed: 'Window closed',
    windowNone: 'Window —',

    validUntil: 'Valid until {t} (agents should re-query after that)',

    explicitTag: 'Explicit: {s}',
    interruptible: 'interruptible {p}',
    until: 'until {t}',
    focusTag: 'Focus: {label}',
    focusUnnamed: 'unnamed',
    remaining: '{d} left',

    durHour: '{h}h {m}m',
    durMin: '{m}m {s}s',

    noNotes: 'No notifications. Use the form below to send one.',
    noteSource: 'from {v}',
    notePolicy: 'policy {v}',
    noteCreated: 'created {t}',
    noteDelivered: 'delivered {t}',
    noteRead: 'read {t}',
    noteAttempts: '{n} attempts',
    noteError: 'error {e}',
    cancel: 'Cancel',

    noDevices: 'No device has reported yet',
    devForeground: 'foreground {v}',
    devLocked: 'locked',
    devUnlocked: 'screen on',
    devFullscreen: 'fullscreen',
    devMedia: 'mic/camera in use',
    devNoDetail: 'no detail',
    devLastReport: 'last report {ago}',

    noAgents: 'No agent registered yet',
    agentLastSeen: 'last seen {ago}',

    toastFocusStarted: 'Focus started for {n} min',
    toastCleared: 'Cleared',
    toastSubmitted: 'Submitted',
    toastCancelled: 'Cancelled',
    toastNeedToken: 'Token required',
    toastTitleEmpty: 'Title cannot be empty',
    toastFailed: 'Action failed',
    lastSubmit: 'Last submit: {t}',

    tokenPrompt: 'Enter AGW_TOKEN (the bearer token the server was started with):',
    tokenInvalid: 'Token is invalid or expired',

    noReasons: 'No reasons',
    loading: 'Loading…',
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

// t() 取文案并做 {key} 插值。
// 缺失 key 时返回 key 本身，方便在界面上直接发现漏翻。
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
