// WebUI 前端逻辑。
//
// 认证方式：bearer token 存在 localStorage，页面首次加载若没有 token 就弹框要。
// 所有请求都带 Authorization 头；401 时清除 token 并重新索要。
// 自动刷新间隔跟随 server 返回的 nextPollAfterSeconds（夹在 5s~30s 之间）。
//
// 文案全部走 i18n.js 的 t()，切换语言时由 setLang() 触发 applyStaticI18n()
// 加一次 loadAll() 重渲染动态区域。
'use strict';

const TOKEN_KEY = ['agw', 'token'].join('_');
const REFRESH_MIN = 5000;
const REFRESH_MAX = 30000;

const $ = (id) => document.getElementById(id);
let token = localStorage.getItem(TOKEN_KEY) || '';
let filterState = '';
let pollTimer = null;

function toast(msg, isErr) {
  const el = $('toast');
  el.textContent = msg;
  el.classList.toggle('err', !!isErr);
  el.classList.add('show');
  clearTimeout(el._t);
  el._t = setTimeout(() => el.classList.remove('show'), 2600);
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
  const res = await fetch(path, {
    method: o.method || 'GET',
    headers,
    body: o.body ? JSON.stringify(o.body) : undefined,
  });
  if (res.status === 401 || res.status === 403) {
    token = '';
    localStorage.removeItem(TOKEN_KEY);
    setConn(false, t('authFailed'));
    throw new Error(t('tokenInvalid'));
  }
  const text = await res.text();
  let data = null;
  if (text) {
    try { data = JSON.parse(text); } catch (_) { data = { raw: text }; }
  }
  if (!res.ok) {
    const msg = (data && (data.error || data.message)) || ('HTTP ' + res.status);
    throw new Error(msg);
  }
  return data;
}

function setConn(ok, text) {
  const el = $('conn');
  el.classList.toggle('ok', ok);
  el.classList.toggle('err', !ok);
  el.textContent = text;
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
  if (!iso) return t('dash');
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
  if (m >= 60) {
    return t('durHour', { h: Math.floor(m / 60), m: m % 60 });
  }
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

// ---------- render ----------

function renderStatus(st) {
  if (!st) return;
  const state = st.state || 'idle';
  document.body.className = 's-' + state;
  $('state').textContent = stateLabel(state);

  const src = t(st.source === 'explicit' ? 'sourceExplicit' : 'sourceInferred');
  $('source').textContent = t('sourceLine', { src: src, ago: fmtAgo(st.computedAt) });

  const iv = Number(st.interruptibility);
  const shown = isFinite(iv) ? iv : 0;
  $('gaugeNum').textContent = isFinite(iv) ? shown.toFixed(2) : t('dash');
  // 圆周 2πr = 314
  $('gaugeArc').style.strokeDashoffset =
    String(314 - 314 * Math.max(0, Math.min(1, shown)));

  const cf = Number(st.confidence);
  $('conf').textContent = pct(cf);
  $('confBar').style.width =
    (isFinite(cf) ? Math.max(0, Math.min(1, cf)) * 100 : 0) + '%';

  $('freeAt').textContent = st.estimatedFreeAt
    ? t('freeAt', { t: fmtTime(st.estimatedFreeAt) })
    : t('freeAtNone');

  const ul = $('reasons');
  const rs = st.reasons || [];
  ul.innerHTML = rs.length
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
  const kinds = (win.kinds || []).join(' / ');
  $('windowInfo').textContent =
    (win.open ? t('windowOpen', { q: pct(win.quality) }) : t('windowClosed')) +
    (kinds ? ' · ' + kinds : '');
}

function renderExplicit(e) {
  const el = $('explicit');
  if (!e || !e.state) {
    el.innerHTML = '';
    return;
  }
  el.innerHTML =
    '<span class="tag strong">' +
    esc(t('explicitTag', { s: stateLabel(e.state) })) + '</span>' +
    '<span class="tag">' + esc(t('interruptible', { p: pct(e.interruptibility) })) + '</span>' +
    (e.until ? '<span class="tag">' + esc(t('until', { t: fmtTime(e.until) })) + '</span>' : '') +
    (e.note ? '<span class="tag">' + esc(e.note) + '</span>' : '');
}

function renderFocus(f) {
  const el = $('focus');
  if (!f || f.state !== 'active') {
    el.innerHTML = '';
    return;
  }
  el.innerHTML =
    '<span class="tag strong">' +
    esc(t('focusTag', { label: f.label || t('focusUnnamed') })) + '</span>' +
    '<span class="tag">' + esc(t('remaining', { d: fmtDur(f.remainingSeconds) })) + '</span>';
}

function renderDevices(list) {
  $('devices').textContent = list ? String(list.length) : t('dash');
  const el = $('deviceList');
  if (!list || !list.length) {
    el.innerHTML = '<div class="empty">' + esc(t('noDevices')) + '</div>';
    return;
  }
  el.innerHTML = list.map((d) => {
    const sig = d.signal || {};
    const bits = [];
    if (sig.foregroundApp) bits.push(t('devForeground', { v: sig.foregroundApp }));
    if (sig.foregroundCategory) bits.push(sig.foregroundCategory);
    if (sig.screenLocked != null) bits.push(t(sig.screenLocked ? 'devLocked' : 'devUnlocked'));
    if (sig.fullscreen) bits.push(t('devFullscreen'));
    if (sig.micInUse || sig.cameraInUse) bits.push(t('devMedia'));
    return (
      '<div class="item">' +
      '<div class="item-top"><span>' + esc(d.deviceId) + '</span>' +
      '<span class="badge">' + esc(d.platform || 'unknown') + '</span></div>' +
      '<div class="item-sub">' + esc(bits.join(' · ') || t('devNoDetail')) + '</div>' +
      '<div class="item-sub">' + esc(t('devLastReport', { ago: fmtAgo(d.lastObservedAt) })) + '</div>' +
      '</div>'
    );
  }).join('');
}

function renderAgents(list) {
  const el = $('agentList');
  if (!list || !list.length) {
    el.innerHTML = '<div class="empty">' + esc(t('noAgents')) + '</div>';
    return;
  }
  el.innerHTML = list.map((a) => (
    '<div class="item">' +
    '<div class="item-top"><span>' + esc(a.name || a.agentId) + '</span>' +
    '<span class="badge">' + esc(a.platform || t('dash')) + '</span></div>' +
    '<div class="item-sub">' + esc(a.agentId) +
    (a.description ? ' · ' + esc(a.description) : '') + '</div>' +
    '<div class="item-sub">' + esc(t('agentLastSeen', { ago: fmtAgo(a.lastSeenAt) })) + '</div>' +
    '</div>'
  )).join('');
}

function renderNotes(list) {
  $('nCount').textContent = list ? String(list.length) : '0';
  const el = $('notes');
  if (!list || !list.length) {
    el.innerHTML = '<div class="empty">' + esc(t('noNotes')) + '</div>';
    return;
  }
  el.innerHTML = list.map((n) => {
    const canCancel = n.state === 'queued' || n.state === 'scheduled';
    const meta = [
      t('noteSource', { v: n.sourceAgent || t('dash') }),
      t('notePolicy', { v: n.deliveryPolicy || t('dash') }),
      t('noteCreated', { t: fmtTime(n.createdAt) }),
    ];
    if (n.deliveredAt) meta.push(t('noteDelivered', { t: fmtTime(n.deliveredAt) }));
    if (n.readAt) meta.push(t('noteRead', { t: fmtTime(n.readAt) }));
    if (n.attempts) meta.push(t('noteAttempts', { n: n.attempts }));
    if (n.lastError) meta.push(t('noteError', { e: n.lastError }));
    return (
      '<div class="note">' +
      '<div class="note-left">' +
      '<div class="note-title">' + esc(n.title) + '</div>' +
      (n.body ? '<div class="note-body">' + esc(n.body) + '</div>' : '') +
      '<div class="note-meta">' + meta.map(esc).join(' · ') + '</div>' +
      '</div>' +
      '<div class="note-right">' +
      '<span class="badge p-' + esc(n.priority) + '">' + esc(n.priority) + '</span>' +
      '<span class="badge st-' + esc(n.state) + '">' + esc(n.state) + '</span>' +
      (canCancel
        ? '<button data-cancel="' + esc(n.id) + '">' + esc(t('cancel')) + '</button>'
        : '') +
      '</div>' +
      '</div>'
    );
  }).join('');
}

// ---------- load ----------

async function loadAll() {
  if (!ensureToken()) {
    setConn(false, t('needToken'));
    return;
  }
  try {
    const q = filterState ? ('?state=' + encodeURIComponent(filterState) + '&limit=50')
                          : '?limit=50';
    const [st, pull, notes, devs, agents, focus, explicit] = await Promise.all([
      api('/api/v1/status'),
      api('/api/v1/notifications/pending?deviceId=webui'),
      api('/api/v1/notifications' + q),
      api('/api/v1/devices'),
      api('/api/v1/agents'),
      api('/api/v1/focus').catch(() => null),
      api('/api/v1/state').catch(() => null),
    ]);

    renderStatus(st);
    renderWindow(pull && pull.window, st.pendingNotifications);
    renderExplicit(explicit);
    renderFocus(focus);
    renderNotes(notes && notes.notifications ? notes.notifications : notes);
    renderDevices(devs && devs.devices ? devs.devices : devs);
    renderAgents(agents && agents.agents ? agents.agents : agents);

    setConn(true, t('connected') + ' ' + fmtTime(st.serverTime));
    const next = pull && pull.nextPollAfterSeconds
      ? Math.max(REFRESH_MIN, Math.min(REFRESH_MAX, pull.nextPollAfterSeconds * 1000))
      : 10000;
    schedule(next);
  } catch (e) {
    setConn(false, e.message || t('toastFailed'));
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
    if (okMsg) toast(okMsg);
    await loadAll();
  } catch (e) {
    toast(e.message || t('toastFailed'), true);
  }
}

async function startFocus(minutes) {
  await act(
    () => api('/api/v1/focus', {
      method: 'POST',
      body: { label: currentLang === 'zh' ? 'WebUI 专注' : 'WebUI focus', durationSeconds: minutes * 60 },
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
    toast(t('toastTitleEmpty'), true);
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

// ---------- wire ----------

$('refresh').addEventListener('click', () => loadAll());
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
  for (const x of $('filters').querySelectorAll('.chip')) x.classList.toggle('on', x === b);
  loadAll();
});

$('notes').addEventListener('click', (e) => {
  const b = e.target.closest('button[data-cancel]');
  if (!b) return;
  cancelNote(b.dataset.cancel);
});

// 初始化：先刷静态文案，再填表单默认值，最后拉数据。
setLang(currentLang);
$('tTitle').value = t('defaultTitle');
$('tBody').value = t('defaultBody');
loadAll();
