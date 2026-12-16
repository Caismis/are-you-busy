#!/usr/bin/env node
// 通知列表分页/截断提示的负对照：证明「超过 50 条时用户能看出并加载更多」
// 这个行为真实存在，而不是纸面修复。
//
// 历史缺口：loadAll 固定 limit=50，server 响应没有任何全量计数，超过 50 条
// 的通知在界面上静默消失。修法是 server 加 total 字段 + 前端截断提示与
// 「加载更多」。这个测试钉住的行为：
//   1. total > 本页条数时必须出现截断提示与加载入口，数字必须正确（中/英）；
//   2. total <= 本页条数或 total 缺失（旧 server）时不得出现提示；
//   3. 点「加载更多」后下一次请求 limit 必须增大（50 -> 100）；
//   4. 切筛选后 limit 必须重置回 50——否则旧筛选累积的分页状态会让新筛选
//      首页直接跳过前 N 条；
//   5. fetch 请求确实发到 /api/v1/notifications 且带 limit 参数。
// 用 vm 跑真实 assets，不复制逻辑。事件通过捕获的监听器真实派发，不是直接
// 调内部函数——否则测的是测试自己想象的接线。
'use strict';

const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = path.resolve(__dirname, '..');
const dir = path.join(root, 'server/internal/webui/assets');

let failed = false;
const fail = (msg) => {
  console.error('FAIL: ' + msg);
  failed = true;
};
const pass = (msg) => console.log('PASS: ' + msg);

function makeEl() {
  const el = {
    innerHTML: '', textContent: '', hidden: false, value: '', dataset: {},
    className: '', style: {},
    classList: { toggle() {}, add() {}, remove() {}, contains: () => false },
    _listeners: {},
    addEventListener(type, fn) { (this._listeners[type] = this._listeners[type] || []).push(fn); },
    querySelectorAll: () => [],
    querySelector: () => makeEl(),
    appendChild() {},
  };
  return el;
}

function loadApp(lang, fetchStub) {
  const els = {};
  const document = {
    getElementById: (id) => (els[id] = els[id] || makeEl()),
    querySelectorAll: () => [],
    querySelector: () => makeEl(),
    createElement: () => makeEl(),
    addEventListener() {},
    body: makeEl(),
    documentElement: { lang: lang === 'zh' ? 'zh-CN' : 'en-US' },
  };
  const ctx = {
    document,
    navigator: { language: lang === 'zh' ? 'zh-CN' : 'en-US' },
    localStorage: { getItem: () => 'test-token', setItem() {}, removeItem() {} },
    location: { search: '', hash: '' },
    fetch: fetchStub,
    console,
    setTimeout, clearTimeout, setInterval, clearInterval,
    encodeURIComponent, decodeURIComponent, Date, Math, JSON, Number,
    isFinite, String, Object, Array, Error, Promise, RegExp, TypeError,
  };
  ctx.window = ctx;
  ctx.window.prompt = () => null;
  ctx.window.confirm = () => false;
  vm.createContext(ctx);
  for (const f of ['i18n.js', 'errors.js', 'app.js']) {
    const src = fs.readFileSync(path.join(dir, f), 'utf8');
    vm.runInContext(src, ctx, { filename: f });
  }
  vm.runInContext('this.renderNotes = renderNotes; this.loadAll = loadAll;', ctx);
  return { ctx, els };
}

const note = (i) => ({
  id: 'n' + i, title: 'note ' + i, priority: 'normal', state: 'queued',
  deliveryPolicy: 'next_breakpoint', sourceAgent: 'agent', createdAt: '2026-01-01T00:00:00Z',
  attempts: 0,
});

// ---------- 渲染层：截断提示的出现/消失条件 ----------

for (const lang of ['zh', 'en']) {
  const { ctx, els } = loadApp(lang, () => Promise.reject(new Error('no network')));

  // 50/60：必须出现提示，数字正确，有加载入口。
  const list50 = Array.from({ length: 50 }, (_, i) => note(i));
  ctx.renderNotes(list50, 60);
  const htmlTrunc = els['notes'].innerHTML;
  if (!htmlTrunc.includes('data-more')) fail(`${lang}: truncated list (50/60) rendered no load-more entry`);
  if (!/notes-more/.test(htmlTrunc)) fail(`${lang}: truncated list rendered no truncation hint`);
  if (!htmlTrunc.includes('50') || !htmlTrunc.includes('60')) {
    fail(`${lang}: truncation hint does not carry correct numbers (50 of 60)`);
  }
  if (lang === 'zh' && !htmlTrunc.includes('共')) fail('zh: hint is not localized Chinese');
  if (lang === 'en' && !htmlTrunc.includes('of')) fail('en: hint is not localized English');

  // 50/50：不得出现提示。
  ctx.renderNotes(list50, 50);
  if (els['notes'].innerHTML.includes('data-more')) fail(`${lang}: untruncated list (50/50) wrongly shows load-more`);

  // 到达 server 硬上限（500/520, maxLimit=500）：不得再出现可点的「加载更多」——
  // 否则就是死按钮；但必须如实说明上限。
  const list500 = Array.from({ length: 500 }, (_, i) => note(i));
  ctx.renderNotes(list500, 520, 500);
  const htmlCapped = els['notes'].innerHTML;
  if (htmlCapped.includes('data-more')) fail(`${lang}: capped list (500/520, maxLimit 500) still shows a dead load-more button`);
  if (!/notes-more/.test(htmlCapped)) fail(`${lang}: capped list shows no hint at all`);
  if (!htmlCapped.includes('500') || !htmlCapped.includes('520')) {
    fail(`${lang}: capped hint does not carry correct numbers`);
  }
  if (lang === 'zh' && !htmlCapped.includes('最多显示')) fail('zh: capped hint does not state the server limit');
  if (lang === 'en' && !htmlCapped.includes('server limit')) fail('en: capped hint does not state the server limit');

  // 未到上限（450/520, maxLimit 500）：按钮必须还在。
  const list450 = Array.from({ length: 450 }, (_, i) => note(i));
  ctx.renderNotes(list450, 520, 500);
  if (!els['notes'].innerHTML.includes('data-more')) fail(`${lang}: uncapped list (450/520) wrongly hides load-more`);

  // maxLimit 缺失（旧 server）：按未达上限处理，按钮在——向后兼容。
  ctx.renderNotes(list500, 520, undefined);
  if (!els['notes'].innerHTML.includes('data-more')) fail(`${lang}: missing maxLimit wrongly hides load-more`);

  // total 缺失（旧 server 响应）：不得出现提示，也不得崩。
  ctx.renderNotes(list50, undefined);
  if (els['notes'].innerHTML.includes('data-more')) fail(`${lang}: missing total wrongly shows load-more`);

  // 3/3：不截断，无提示。
  ctx.renderNotes([note(0), note(1), note(2)], 3);
  if (els['notes'].innerHTML.includes('data-more')) fail(`${lang}: small list wrongly shows load-more`);

  if (!failed) pass(`${lang}: truncation hint appears exactly when total exceeds page size, with correct numbers`);
}

// ---------- 行为层：加载更多累积、切筛选重置（真实事件派发 + fetch 间谍） ----------

async function behavior(lang) {
  const fetchLog = [];
  const page = Array.from({ length: 50 }, (_, i) => note(i));
  const fetchStub = (url) => {
    fetchLog.push(String(url));
    const u = String(url);
    // 形状必须贴近真实 server：devices/agents 缺数组会让 render* 抛错，
    // loadAll 的 catch 把渲染中断——那不是产品 bug，是夹具不像。
    const payload = u.includes('/api/v1/notifications')
      ? { notifications: page, count: 50, total: 120, maxLimit: 500 }
      : u.includes('/api/v1/devices')
        ? { devices: [] }
        : u.includes('/api/v1/agents')
          ? { agents: [] }
          : {};
    return Promise.resolve({ status: 200, ok: true, text: () => Promise.resolve(JSON.stringify(payload)) });
  };
  const { ctx, els } = loadApp(lang, fetchStub);

  await ctx.loadAll();
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));

  const firstNotifReq = fetchLog.find((u) => u.includes('/api/v1/notifications?'));
  if (!firstNotifReq) {
    fail(`${lang}: loadAll never queried /api/v1/notifications`);
    return;
  }
  if (!firstNotifReq.includes('limit=50')) {
    fail(`${lang}: initial request did not use limit=50: ${firstNotifReq}`);
  }

  // 截断提示必须已渲染（50/120）。
  if (!els['notes'].innerHTML.includes('data-more')) {
    fail(`${lang}: after real loadAll with total 120, no load-more entry rendered`);
    return;
  }

  // 点「加载更多」：通过捕获的 click 监听器真实派发。
  const notesClick = (els['notes']._listeners.click || [])[0];
  if (!notesClick) {
    fail(`${lang}: notes click listener not registered`);
    return;
  }
  fetchLog.length = 0;
  const moreTarget = { closest: (sel) => (sel === 'button[data-more]' ? { dataset: { more: '1' } } : null) };
  notesClick({ target: moreTarget });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  const afterMore = fetchLog.find((u) => u.includes('/api/v1/notifications?'));
  if (!afterMore || !afterMore.includes('limit=100')) {
    fail(`${lang}: after load-more click, request did not grow to limit=100: ${afterMore || '(no request)'}`);
  } else {
    pass(`${lang}: load-more click grows the page (limit 50 -> 100)`);
  }

  // 切筛选：limit 必须重置回 50，且带 state 参数。
  const filtersClick = (els['filters']._listeners.click || [])[0];
  if (!filtersClick) {
    fail(`${lang}: filters click listener not registered`);
    return;
  }
  fetchLog.length = 0;
  const filterTarget = { closest: () => ({ dataset: { state: 'read' } }) };
  filtersClick({ target: filterTarget });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  const afterFilter = fetchLog.find((u) => u.includes('/api/v1/notifications?'));
  if (!afterFilter) {
    fail(`${lang}: filter switch produced no notifications request`);
  } else if (!afterFilter.includes('limit=50')) {
    fail(`${lang}: filter switch did not reset pagination to limit=50: ${afterFilter}`);
  } else if (!afterFilter.includes('state=read')) {
    fail(`${lang}: filter switch request missing state param: ${afterFilter}`);
  } else {
    pass(`${lang}: filter switch resets pagination to limit=50 and re-queries with the new filter`);
  }

  // 连点 10 次「加载更多」：notesLimit 必须被 clamp 在 maxLimit(500)，不得涨到 550/600。
  // server 端会把超过上限的请求削回 500——前端若不夹，请求参数会无意义膨胀，
  // 且（更关键的）到达上限后按钮必须在 UI 上消失，不得变死按钮。
  fetchLog.length = 0;
  for (let i = 0; i < 10; i++) {
    notesClick({ target: moreTarget });
    await new Promise((r) => setImmediate(r));
    await new Promise((r) => setImmediate(r));
  }
  const lastReq = fetchLog.filter((u) => u.includes('/api/v1/notifications?')).pop();
  const m = lastReq && lastReq.match(/limit=(\d+)/);
  if (!m) {
    fail(`${lang}: no request after repeated load-more clicks`);
  } else if (Number(m[1]) > 500) {
    fail(`${lang}: notesLimit grew beyond the server cap: limit=${m[1]} (dead-button territory)`);
  } else if (Number(m[1]) !== 500) {
    fail(`${lang}: after 10 clicks limit=${m[1]}, want exactly the cap 500`);
  } else {
    pass(`${lang}: repeated load-more clicks clamp at the server cap (limit=500, never 550+)`);
  }
}

(async () => {
  for (const lang of ['zh', 'en']) await behavior(lang);
  if (failed) {
    console.error('SUMMARY: FAIL');
    process.exit(1);
  }
  console.log('SUMMARY: PASS');
  // loadAll 的 schedule() 留了真实定时器，必须显式退出，否则进程被 poll 定时器吊住。
  process.exit(0);
})();
