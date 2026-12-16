// WebUI 前端逻辑。
//
// 认证：bearer token 存在 localStorage，首次加载若没有就弹框要。
// 所有请求都带 Authorization 头；401 时清除 token 并重新索要。
// 自动刷新间隔跟随 server 返回的 nextPollAfterSeconds（夹在 5s~30s 之间）。
//
// 设计规范见 docs/DESIGN.md。文案全部走 i18n.js 的 t()，
// 切换语言时由 setLang() 触发 applyStaticI18n() 加一次 loadAll() 重渲染动态区域。
'use strict';

const TOKEN_KEY = ['agw', 'token'].join('_');
const REFRESH_MIN = 5000;
const REFRESH_MAX = 30000;

const $ = (id) => document.getElementById(id);
let token = localStorage.getItem(TOKEN_KEY) || '';
let filterState = '';
// 正文超过此长度时截断显示、可展开。server 允许正文最长 20000 字符——
// 列表轮询渲染全量长正文会把其余通知全推下去，一条长文让列表不可用。
const NOTE_BODY_PREVIEW = 300;
// 首屏只拉 50 条；「加载更多」每次 +50。切筛选必须重置，否则旧筛选
// 累积下来的分页状态会让新筛选的首页直接跳过前 N 条。
let notesLimit = 50;
// server 列表硬上限，从响应的 maxLimit 学，不手抄——server 改了前端跟着对。
let notesMaxLimit = null;
let pollTimer = null;

function toast(msg, kind) {
  const el = $('toast');
  el.textContent = msg;
  el.className = 'toast show' + (kind ? ' ' + kind : '');
  clearTimeout(el._t);
  el._t = setTimeout(() => el.classList.remove('show'), 3200);
}

function ensureToken() {
  if (token) return true;
  const got = window.prompt(t('tokenPrompt'), '');
  if (got) {
    token = got.trim();
    localStorage.setItem(TOKEN_KEY, token);
    return true;
  }
  return false;
}

async function api(path, opts) {
  if (!ensureToken()) throw new Error(t('toastNeedToken'));
  const o = opts || {};
  const headers = Object.assign({ Authorization: 'Bearer ' + token }, o.headers || {});
  if (o.body) headers['Content-Type'] = 'application/json';
  let res;
  let text;
  try {
    res = await fetch(path, {
      method: o.method || 'GET',
      headers,
      body: o.body ? JSON.stringify(o.body) : undefined,
    });
    text = await res.text();
  } catch (fetchErr) {
    throw new Error(AgwErrors.message(t, AgwErrors.classifyFetchError(fetchErr)));
  }
  if (res.status === 401 || res.status === 403) {
    token = '';
    localStorage.removeItem(TOKEN_KEY);
    // 不在这里写状态条：loadAll 并发发多个请求，每个 401 都会经过这里；
    // 统一交给调用方的 catch 显示一次更具体的 tokenInvalid。
    throw new Error(t('tokenInvalid'));
  }
  let data = null;
  if (text) {
    try { data = JSON.parse(text); } catch (_) { data = { raw: text }; }
  }
  if (!res.ok) {
    const kind = AgwErrors.classifyHttp(res.status, data);
    if (kind) throw new Error(AgwErrors.message(t, kind, { status: res.status }));
    throw new Error(apiErrorMessage(data, res.status));
  }
  return data;
}

// setConn 更新状态条：kind 是 ok / err / warn / ''，title 是结论，detail 是细节。
function setConn(kind, title, detail) {
  $('connDot').className = 'dot' + (kind ? ' ' + kind : '');
  $('connText').textContent = title;
  if (detail !== undefined) $('connDetail').textContent = detail;
}

// server 的错误信封是 {error:{code,message}}。直接取 data.error 会在 toast 里变成
// [object Object]；用户需要的是 message，code 只在没有 message 时兜底。
function apiErrorMessage(data, status) {
  const err = data && data.error;
  if (err && typeof err === 'object') return err.message || err.code || ('HTTP ' + status);
  if (typeof err === 'string' && err) return err;
  if (data && typeof data.message === 'string' && data.message) return data.message;
  return 'HTTP ' + status;
}

function esc(s) {
  return String(s == null ? '' : s).replace(/[&<>"']/g, (c) => (
    { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]
  ));
}

function fmtTime(iso) {
  if (!iso) return t('dash');
  const d = new Date(iso);
  if (isNaN(d.getTime())) return t('dash');
  return d.toLocaleTimeString(currentLang === 'zh' ? 'zh-CN' : 'en-GB', { hour12: false });
}

function fmtAgo(iso) {
  if (!iso) return t('neverReported');
  const d = new Date(iso);
  if (isNaN(d.getTime())) return t('dash');
  const sec = Math.round((Date.now() - d.getTime()) / 1000);
  if (sec < 0) return t('inFuture', { t: fmtTime(iso) });
  if (sec < 60) return t('updatedAgo', { n: sec });
  if (sec < 3600) return t('updatedAgoMin', { n: Math.round(sec / 60) });
  return t('updatedAgoHour', { n: Math.round(sec / 3600) });
}

function fmtDur(sec) {
  if (sec == null) return t('dash');
  const m = Math.floor(sec / 60);
  const s = sec % 60;
  if (m >= 60) return t('durHour', { h: Math.floor(m / 60), m: m % 60 });
  return t('durMin', { m: m, s: String(s).padStart(2, '0') });
}

function pct(x) {
  const v = Number(x);
  if (!isFinite(v)) return t('dash');
  return Math.round(v * 100) + '%';
}

function stateLabel(state) {
  return t('s_' + (state || 'idle'));
}

// 通知枚举值必须有本地化文案。这些值是 server 的机器码（queued/delivered/urgent…），
// 直接渲染会在中文界面里露出英文半截；t() 找不到 key 时会回退成 key 本身，
// 所以未知枚举宁可显示原文，也不要显示空白。
function noteStateLabel(state) {
  const key = 'ns_' + (state || '');
  const label = t(key);
  return label === key ? (state || t('dash')) : label;
}

function priorityLabel(priority) {
  const key = 'pr_' + (priority || '');
  const label = t(key);
  return label === key ? (priority || t('dash')) : label;
}

function policyLabel(policy) {
  const key = 'pol_' + (policy || '');
  const label = t(key);
  return label === key ? (policy || t('dash')) : label;
}

// 前台应用分类同样是 server/客户端约定的机器码（work/communication/entertainment/other，
// 见 docs/ARCHITECTURE.md）。中文界面里直接渲染会出现「前台 Code.exe · work」这种
// 半截英文，所以统一走这里；未知取值回退成原文，不要显示空白。
function categoryLabel(category) {
  const key = 'cat_' + (category || '');
  const label = t(key);
  return label === key ? (category || '') : label;
}

const DEVICE_STALE_AFTER_MS = 10 * 60 * 1000;

// server 在 /api/v1/status 的 deviceContributions 里返回 presence 引擎真实使用的新鲜度权重。
// 只有旧 server 没有这个可选字段时才退回 10 分钟边界；embedded WebUI 正常永远走真实权重。
function contributionByDevice(contributions) {
  const out = {};
  if (!Array.isArray(contributions)) return out;
  for (const c of contributions) {
    if (c && c.deviceId) out[c.deviceId] = c;
  }
  return out;
}

function deviceIsCurrent(d, contributions, hasServerContributions, referenceNow) {
  if (!d) return false;
  if (hasServerContributions) {
    const c = contributions[d.deviceId];
    return !!(c && Number(c.weight) > 0);
  }
  // 兼容旧 server 的 fallback：presence.Config.StaleWindow 默认 10 分钟；
  // 参照 serverTime/computedAt，因为信号新旧是 server 侧概念。
  if (!d.lastObservedAt) return false;
  const at = Date.parse(d.lastObservedAt);
  if (!isFinite(at)) return false;
  return referenceNow - at < DEVICE_STALE_AFTER_MS;
}

function statusReferenceNow(st) {
  const at = st && (st.serverTime || st.computedAt);
  const parsed = at ? Date.parse(at) : NaN;
  return isFinite(parsed) ? parsed : Date.now();
}

function deviceCountText(list, fallback, contributions, hasServerContributions, referenceNow) {
  if (!list) return String(fallback || 0);
  const active = list.filter((d) => deviceIsCurrent(d, contributions, hasServerContributions, referenceNow)).length;
  return active + '/' + list.length;
}

function contributionLabel(c) {
  if (!c || !c.contributionReason) return t('devContributionUnknown');
  return t('contrib_' + c.contributionReason);
}

// ---------- render ----------

function renderStatus(st, devices) {
  if (!st) return;
  const state = st.state || 'idle';
  document.body.className = 's-' + state;
  $('state').textContent = stateLabel(state);
  $('stateNote').textContent = t('note_' + state);

  const src = t(st.source === 'explicit' ? 'sourceExplicit' : 'sourceInferred');
  const hasServerContributions = Array.isArray(st.deviceContributions);
  const contributions = contributionByDevice(st.deviceContributions);
  const deviceCount = deviceCountText(devices, st.deviceCount || 0, contributions, hasServerContributions, statusReferenceNow(st));
  // 最近上报取设备里最新的那个时间
  let lastReport = null;
  if (devices && devices.length) {
    for (const d of devices) {
      if (d.lastObservedAt && (!lastReport || d.lastObservedAt > lastReport)) {
        lastReport = d.lastObservedAt;
      }
    }
  }
  setConn('ok', t('connected'), t('statusDetail', {
    devices: deviceCount,
    ago: fmtAgo(lastReport || st.computedAt),
    src: src,
  }));

  const iv = Number(st.interruptibility);
  $('gaugeNum').textContent = isFinite(iv) ? iv.toFixed(2) : t('dash');
  $('gaugeBar').style.width =
    (isFinite(iv) ? Math.max(0, Math.min(1, iv)) * 100 : 0) + '%';

  const cf = Number(st.confidence);
  $('conf').textContent = pct(cf);
  $('confBar').style.width =
    (isFinite(cf) ? Math.max(0, Math.min(1, cf)) * 100 : 0) + '%';

  $('freeAt').textContent = st.estimatedFreeAt
    ? t('freeAt', { t: fmtTime(st.estimatedFreeAt) })
    : t('freeAtNone');

  const rs = st.reasons || [];
  $('reasons').innerHTML = rs.length
    ? rs.map((r) => '<li>' + esc(r) + '</li>').join('')
    : '<li class="empty">' + esc(t('noReasons')) + '</li>';

  $('validUntil').textContent = st.validUntil
    ? t('validUntil', { t: fmtTime(st.validUntil) })
    : '';
}

function renderWindow(win, pendingCount) {
  $('pending').textContent = pendingCount == null ? t('dash') : String(pendingCount);
  if (!win) {
    $('windowInfo').textContent = t('windowNone');
    return;
  }
  $('windowInfo').textContent = win.open
    ? t('windowOpen', { q: pct(win.quality) })
    : t('windowClosed');
}

// renderExplicit 渲染主动设置的显式状态。
//
// /api/v1/state 返回 {"active": false} 或 {"active": true, "explicitState": {...}}。
function renderExplicit(resp) {
  const e = resp && resp.active === true && resp.explicitState ? resp.explicitState : null;
  if (!e || !e.state) {
    $('explicit').innerHTML = '';
    return false;
  }
  $('explicit').innerHTML =
    '<span class="tag strong">' + esc(t('explicitTag', { s: stateLabel(e.state) })) + '</span>' +
    '<span class="tag">' + esc(t('interruptible', { p: pct(e.interruptibility) })) + '</span>' +
    (e.until ? '<span class="tag">' + esc(t('until', { t: fmtTime(e.until) })) + '</span>' : '') +
    (e.note ? '<span class="tag">' + esc(e.note) + '</span>' : '');
  return true;
}

// renderFocus 渲染进行中的专注计时器。
//
// /api/v1/focus 返回 {"active": {...}, "timers": [...]}，
// active 为 null 表示没有进行中的计时器（不是整个对象为空）。
function renderFocus(resp) {
  const f = resp && resp.active ? resp.active : null;
  if (!f) {
    $('focus').innerHTML = '';
    return false;
  }
  $('focus').innerHTML =
    '<span class="tag strong">' +
    esc(t('focusTag', { label: f.label || t('focusUnnamed') })) + '</span>' +
    '<span class="tag">' + esc(t('remaining', { d: fmtDur(f.remainingSeconds) })) + '</span>';
  return true;
}

function renderDevices(list, st) {
  const hasServerContributions = !!(st && Array.isArray(st.deviceContributions));
  const contributions = contributionByDevice(st && st.deviceContributions);
  $('devices').textContent = list ? deviceCountText(list, 0, contributions, hasServerContributions, statusReferenceNow(st)) : t('dash');
  if (!list || !list.length) {
    $('deviceList').innerHTML = '<div class="empty">' + esc(t('noDevices')) + '</div>';
    return;
  }
  $('deviceList').innerHTML = list.map((d) => {
    const sig = d.signal || {};
    const current = deviceIsCurrent(d, contributions, hasServerContributions, statusReferenceNow(st));
    const c = contributions[d.deviceId];
    const bits = [];
    if (sig.foregroundApp) bits.push(t('devForeground', { v: sig.foregroundApp }));
    if (sig.foregroundCategory) bits.push(categoryLabel(sig.foregroundCategory));
    if (sig.screenLocked != null) bits.push(t(sig.screenLocked ? 'devLocked' : 'devUnlocked'));
    if (sig.fullscreen) bits.push(t('devFullscreen'));
    if (sig.micInUse || sig.cameraInUse) bits.push(t('devMedia'));

    let contributionText = t('devContributionFallback');
    if (hasServerContributions) {
      contributionText = c
        ? t('devContribution', {
            weight: pct(c.weight),
            state: c.inferredState ? stateLabel(c.inferredState) : t('dash'),
            reason: contributionLabel(c),
          })
        : t('devContributionUnknown');
    }
    return (
      '<div class="item">' +
      '<div class="item__top"><span>' + esc(d.deviceId) + '</span>' +
      '<span class="badge ' + (current ? 'dev-current' : 'dev-stale') + '">' +
      esc((d.platform || 'unknown') + ' · ' + t(current ? 'devCurrent' : 'devStale')) + '</span></div>' +
      '<div class="item__sub">' + esc(bits.join(' · ') || t('devNoDetail')) + '</div>' +
      '<div class="item__sub">' + esc(contributionText) + '</div>' +
      '<div class="item__sub">' + esc(t('devLastReport', { ago: fmtAgo(d.lastObservedAt) })) + '</div>' +
      '</div>'
    );
  }).join('');
}

function renderAgents(list) {
  if (!list || !list.length) {
    $('agentList').innerHTML = '<div class="empty">' + esc(t('noAgents')) + '</div>';
    return;
  }
  $('agentList').innerHTML = list.map((a) => (
    '<div class="item">' +
    '<div class="item__top"><span>' + esc(a.name || a.agentId) + '</span>' +
    '<span class="badge">' + esc(a.platform || t('dash')) + '</span></div>' +
    '<div class="item__sub">' + esc(a.agentId) +
    (a.description ? ' · ' + esc(a.description) : '') + '</div>' +
    '<div class="item__sub">' + esc(t('agentLastSeen', { ago: fmtAgo(a.lastSeenAt) })) + '</div>' +
    '</div>'
  )).join('');
}

// slice 按 UTF-16 码元切：emoji/生僻字/变体选择符是代理对（2 码元），
// 切口落在代理对前半会留下孤立高代理，浏览器渲染成乱码方块。
// 末尾落在高代理（0xD800-0xDBFF）就回退一个码元——宁少一字符，不出乱码。
function previewOf(body) {
  const s = body.slice(0, NOTE_BODY_PREVIEW);
  const last = s.charCodeAt(s.length - 1);
  if (last >= 0xD800 && last <= 0xDBFF) return s.slice(0, -1);
  return s;
}

// 长正文截断：预览与全文都进 DOM（hidden 切换），展开/收起只是翻 hidden——
// 无状态、轮询重渲染不丢展开状态的反面是接受刷新后回到折叠，此处选简单正确。
function bodyHtml(n) {
  if (!n.body) return '';
  if (n.body.length <= NOTE_BODY_PREVIEW) {
    return '<div class="note__body">' + esc(n.body) + '</div>';
  }
  const id = esc(n.id);
  return (
    '<div class="note__body" data-body-short="' + id + '">' + esc(previewOf(n.body)) + '…</div>' +
    '<div class="note__body" data-body-full="' + id + '" hidden>' + esc(n.body) + '</div>' +
    '<button class="note__expand" data-expand="' + id + '">' + esc(t('expand')) + '</button>'
  );
}

function renderNotes(list, total, maxLimit) {
  $('nCount').textContent = list ? String(list.length) : '0';
  if (!list || !list.length) {
    $('notes').innerHTML = '<div class="empty">' + esc(t('noNotes')) + '</div>';
    return;
  }
  $('notes').innerHTML = list.map((n) => {
    const canCancel = n.state === 'queued' || n.state === 'scheduled';
    const meta = [
      t('noteSource', { v: n.sourceAgent || t('dash') }),
      t('notePolicy', { v: policyLabel(n.deliveryPolicy) }),
      t('noteCreated', { t: fmtTime(n.createdAt) }),
    ];
    if (n.deliveredAt) meta.push(t('noteDelivered', { t: fmtTime(n.deliveredAt) }));
    if (n.readAt) meta.push(t('noteRead', { t: fmtTime(n.readAt) }));
    if (n.attempts) meta.push(t('noteAttempts', { n: n.attempts }));
    if (n.lastError) meta.push(t('noteError', { e: n.lastError }));
    return (
      '<div class="note">' +
      '<div class="note__left">' +
      '<div class="note__title">' + esc(n.title) + '</div>' +
      bodyHtml(n) +
      '<div class="note__meta">' + meta.map(esc).join(' · ') + '</div>' +
      '</div>' +
      '<div class="note__right">' +
      '<span class="badge p-' + esc(n.priority) + '">' + esc(priorityLabel(n.priority)) + '</span>' +
      '<span class="badge st-' + esc(n.state) + '">' + esc(noteStateLabel(n.state)) + '</span>' +
      (canCancel
        ? '<button data-cancel="' + esc(n.id) + '">' + esc(t('cancel')) + '</button>'
        : '') +
      '</div>' +
      '</div>'
    );
  }).join('');
  // total 是 server 在同一筛选下的全量条数；total > 本页条数说明数据被截断。
  // 截断时必须明示并给出加载入口——静默只显示 50 条是真实发生过的用户可感知缺口。
  if (typeof total === 'number' && total > list.length) {
    // server 有硬上限（maxLimit 随响应下发）。到达上限仍截断时再显示可点的
    // 「加载更多」就是死按钮——和静默截断同一类缺陷。此时隐藏按钮、如实说明上限：
    // 选隐藏而非禁用，因为禁用暗示「有办法解开」，而硬上限没有任何可执行动作。
    const capped = typeof maxLimit === 'number' && list.length >= maxLimit;
    $('notes').innerHTML +=
      '<div class="notes-more">' +
      esc(capped
        ? t('notesCapped', { shown: list.length, total: total, max: maxLimit })
        : t('notesTruncated', { shown: list.length, total: total })) +
      (capped ? '' : ' <button data-more="1">' + esc(t('loadMore')) + '</button>') +
      '</div>';
  }
}

// ---------- load ----------

async function loadAll() {
  if (!ensureToken()) {
    setConn('warn', t('needToken'), '');
    return;
  }
  try {
    const q = filterState ? ('?state=' + encodeURIComponent(filterState) + '&limit=' + notesLimit)
                          : '?limit=' + notesLimit;
    const [st, pull, notes, devs, agents, focus, explicit] = await Promise.all([
      api('/api/v1/status'),
      api('/api/v1/breakpoint'),
      api('/api/v1/notifications' + q),
      api('/api/v1/devices'),
      api('/api/v1/agents'),
      api('/api/v1/focus').catch(() => null),
      api('/api/v1/state').catch(() => null),
    ]);

    const devList = devs && devs.devices ? devs.devices : devs;
    renderStatus(st, devList);
    renderWindow(pull && pull.window, st.pendingNotifications);
    const hasExplicit = renderExplicit(explicit);
    const hasFocus = renderFocus(focus);
    $('focusEmpty').hidden = hasExplicit || hasFocus;
    if (notes && typeof notes.maxLimit === 'number') notesMaxLimit = notes.maxLimit;
    renderNotes(notes && notes.notifications ? notes.notifications : notes, notes && notes.total, notes && notes.maxLimit);
    renderDevices(devList, st);
    renderAgents(agents && agents.agents ? agents.agents : agents);

    const next = pull && pull.nextPollAfterSeconds
      ? Math.max(REFRESH_MIN, Math.min(REFRESH_MAX, pull.nextPollAfterSeconds * 1000))
      : 10000;
    schedule(next);
  } catch (e) {
    setConn('err', e.message || t('toastFailed'), '');
    schedule(10000);
  }
}

function schedule(ms) {
  clearTimeout(pollTimer);
  pollTimer = setTimeout(loadAll, ms);
}

// ---------- actions ----------

async function act(fn, okMsg) {
  try {
    await fn();
    if (okMsg) toast(okMsg, 'ok');
    await loadAll();
  } catch (e) {
    toast(e.message || t('toastFailed'), 'err');
  }
}

async function startFocus(minutes) {
  await act(
    () => api('/api/v1/focus', {
      method: 'POST',
      body: {
        label: currentLang === 'zh' ? 'WebUI 专注' : 'WebUI focus',
        durationSeconds: minutes * 60,
      },
    }),
    t('toastFocusStarted', { n: minutes }),
  );
}

async function clearState() {
  await act(async () => {
    // 清除主动状态和进行中的专注计时器；两个都忽略「不存在」
    await api('/api/v1/state', { method: 'DELETE' }).catch(() => null);
    await api('/api/v1/focus', { method: 'DELETE' }).catch(() => null);
  }, t('toastCleared'));
}

async function sendTest() {
  const title = $('tTitle').value.trim();
  if (!title) {
    toast(t('toastTitleEmpty'), 'err');
    return;
  }
  await act(
    () => api('/api/v1/notifications', {
      method: 'POST',
      body: {
        sourceAgent: 'webui',
        title: title,
        body: $('tBody').value.trim(),
        priority: $('tPriority').value,
        deliveryPolicy: $('tPolicy').value,
      },
    }),
    t('toastSubmitted'),
  );
  $('sendMsg').textContent = t('lastSubmit', { t: fmtTime(new Date().toISOString()) });
}

async function cancelNote(id) {
  await act(
    () => api('/api/v1/notifications/' + encodeURIComponent(id) + '/cancel', { method: 'POST' }),
    t('toastCancelled'),
  );
}

async function responseErrorData(res) {
  try {
    const text = await res.text();
    return text ? JSON.parse(text) : null;
  } catch (_) {
    return null;
  }
}

// 测试连接：先 /healthz（免认证），通过后再带 token 打 /api/v1/status。
// healthz 失败就不再测 status —— 避免把「地址写错了」显示成「token 错了」。
async function testConnection() {
  const btn = $('btnTest');
  btn.disabled = true;
  const orig = btn.textContent;
  btn.textContent = t('testing');
  try {
    const start = performance.now();
    let res;
    try {
      res = await fetch('/healthz', { method: 'GET' });
    } catch (netErr) {
      throw new Error(AgwErrors.message(t, AgwErrors.classifyFetchError(netErr)));
    }
    if (!res.ok) {
      const kind = AgwErrors.classifyHttp(res.status, await responseErrorData(res));
      throw new Error(kind ? AgwErrors.message(t, kind, { status: res.status }) : t('testFailed', { reason: 'healthz ' + res.status }));
    }

    if (!ensureToken()) throw new Error(t('toastNeedToken'));
    const start2 = performance.now();
    let st;
    try {
      st = await fetch('/api/v1/status', { headers: { Authorization: 'Bearer ' + token } });
    } catch (netErr) {
      throw new Error(AgwErrors.message(t, AgwErrors.classifyFetchError(netErr)));
    }
    if (st.status === 401 || st.status === 403) throw new Error(t('testAuthFailed'));
    if (!st.ok) {
      const kind = AgwErrors.classifyHttp(st.status, await responseErrorData(st));
      throw new Error(kind ? AgwErrors.message(t, kind, { status: st.status }) : t('testFailed', { reason: 'status ' + st.status }));
    }

    const ms = Math.round(performance.now() - start2);
    toast(t('testOk', { ms: ms }), 'ok');
  } catch (e) {
    toast(e.message || t('testFailed', { reason: 'unknown' }), 'err');
  } finally {
    btn.disabled = false;
    btn.textContent = orig;
  }
}

// ---------- wire ----------

$('refresh').addEventListener('click', () => loadAll());
$('btnTest').addEventListener('click', testConnection);
$('btnFocus25').addEventListener('click', () => startFocus(25));
$('btnFocus60').addEventListener('click', () => startFocus(60));
$('btnClear').addEventListener('click', clearState);
$('btnSend').addEventListener('click', sendTest);

$('langToggle').addEventListener('click', () => {
  setLang(currentLang === 'zh' ? 'en' : 'zh');
  // 动态区域要重渲染：状态名、时长、列表里的文案都在 render* 里生成
  loadAll();
});

$('filters').addEventListener('click', (e) => {
  const b = e.target.closest('button[data-state]');
  if (!b) return;
  filterState = b.dataset.state || '';
  notesLimit = 50;
  for (const x of $('filters').querySelectorAll('button')) x.classList.toggle('on', x === b);
  loadAll();
});

$('notes').addEventListener('click', (e) => {
  const more = e.target.closest('button[data-more]');
  if (more) {
    notesLimit += 50;
    if (typeof notesMaxLimit === 'number') notesLimit = Math.min(notesLimit, notesMaxLimit);
    loadAll();
    return;
  }
  const ex = e.target.closest('button[data-expand]');
  if (ex) {
    const id = ex.dataset.expand;
    const short = $('notes').querySelector('[data-body-short="' + id + '"]');
    const full = $('notes').querySelector('[data-body-full="' + id + '"]');
    if (short && full) {
      const expanding = full.hidden;
      full.hidden = !expanding;
      short.hidden = expanding;
      ex.textContent = expanding ? t('collapse') : t('expand');
    }
    return;
  }
  const b = e.target.closest('button[data-cancel]');
  if (!b) return;
  cancelNote(b.dataset.cancel);
});

// 初始化：先刷静态文案，再填表单默认值，最后拉数据。
setLang(currentLang);
$('tTitle').value = t('defaultTitle');
$('tBody').value = t('defaultBody');
loadAll();
