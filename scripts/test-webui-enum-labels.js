#!/usr/bin/env node
// 通知枚举徽章的渲染负对照：证明中文界面里不会漏出英文机器码。
//
// 背景：WebUI 的通知列表把 server 的机器码（queued/delivered/urgent/next_breakpoint…）
// 直接渲染进了徽章，中文界面因此出现半截英文。这是真实发生过的缺陷，不是假想。
// 修法是把枚举交给 i18n；这个测试钉住修法本身：
//   1. 真实 app.js 的 renderNotes 对每种枚举都输出本地化文案，而不是机器码原文；
//   2. 中文界面里不得出现任何一个英文机器码字符串；
//   3. 未知枚举必须安全回退成原文，而不是空白或 "undefined"。
// 用 vm 跑真实 assets，不复制渲染逻辑——复制一份就等于测试自己写的副本。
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

function makeEl() {
  return {
    innerHTML: '', textContent: '', hidden: false, value: '', dataset: {},
    classList: { toggle() {}, add() {}, remove() {} },
    querySelectorAll: () => [], addEventListener() {}, appendChild() {},
    querySelector: () => makeEl(),
  };
}

function loadApp(lang) {
  const els = {};
  const document = {
    getElementById: (id) => (els[id] = els[id] || makeEl()),
    querySelectorAll: () => [],
    querySelector: () => makeEl(),
    createElement: () => makeEl(),
    addEventListener() {},
    body: makeEl(),
    documentElement: { lang: 'zh-CN' },
  };
  const ctx = {
    document,
    navigator: { language: lang === 'zh' ? 'zh-CN' : 'en-US' },
    localStorage: { getItem: () => null, setItem() {} },
    location: { search: '', hash: '' },
    fetch: () => Promise.reject(new Error('no network in test')),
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
  vm.runInContext('this.renderNotes = renderNotes; this.renderDevices = renderDevices; this.setLang = setLang;', ctx);
  return { ctx, els };
}

// 枚举值从 Go 常量读，与 check-webui.js 同源：手抄清单会过期。
const storeGo = fs.readFileSync(path.join(root, 'server/internal/store/notifications.go'), 'utf8');
function goConsts(prefix) {
  return [...storeGo.matchAll(new RegExp('^\\s*' + prefix + '[A-Za-z]*\\s*=\\s*"([^"]+)"', 'gm'))].map((m) => m[1]);
}
// foregroundCategory 的权威定义在 docs/ARCHITECTURE.md（客户端上报枚举，不在 notifications.go）。
const archDoc = fs.readFileSync(path.join(root, 'docs/ARCHITECTURE.md'), 'utf8');
const catMatch = archDoc.match(/`foregroundCategory`\s*取值：([^\n]+)/);
const categories = catMatch ? [...catMatch[1].matchAll(/`([a-z_]+)`/g)].map((m) => m[1]) : [];
if (!categories.length) fail('could not read foregroundCategory values from ARCHITECTURE.md');

const states = goConsts('Notification');
const priorities = goConsts('Priority');
const policies = goConsts('Policy');
if (!states.length || !priorities.length || !policies.length) {
  fail('could not read enum constants from notifications.go');
}

const note = (i, over) => Object.assign({
  id: 'n' + i, title: 'note ' + i, priority: 'normal', state: 'queued',
  deliveryPolicy: 'next_breakpoint', sourceAgent: 'agent', createdAt: '2026-01-01T00:00:00Z',
  attempts: 0,
}, over);

function badges(html) {
  return [...html.matchAll(/<span class="badge (p|st)-([a-z_]+)">([^<]*)<\/span>/g)]
    .map((m) => ({ kind: m[1], value: m[2], text: m[3] }));
}

for (const lang of ['zh', 'en']) {
  const { ctx, els } = loadApp(lang);
  const list = [];
  let i = 0;
  for (const s of states) list.push(note(i++, { state: s, priority: 'normal' }));
  for (const p of priorities) list.push(note(i++, { state: 'queued', priority: p }));
  for (const pol of policies) list.push(note(i++, { state: 'queued', deliveryPolicy: pol }));

  ctx.renderNotes(list);
  const html = els['notes'].innerHTML;
  const got = badges(html);

  // 每个枚举都必须渲染出文案，且文案不得等于机器码本身（t() 找不到 key 时回退成 key）。
  for (const s of states) {
    const b = got.find((x) => x.kind === 'st' && x.value === s);
    if (!b) { fail(`${lang}: no state badge rendered for ${s}`); continue; }
    if (b.text === s) fail(`${lang}: state ${s} rendered the raw enum value, not a label`);
    if (!b.text.trim()) fail(`${lang}: state ${s} rendered an empty label`);
  }
  for (const p of priorities) {
    const b = got.find((x) => x.kind === 'p' && x.value === p);
    if (!b) { fail(`${lang}: no priority badge rendered for ${p}`); continue; }
    if (b.text === p) fail(`${lang}: priority ${p} rendered the raw enum value, not a label`);
  }
  // 策略在元信息里以 "策略 X" 的形式出现；中文界面不得出现机器码原文。
  const meta = [...html.matchAll(/<div class="note__meta">([^<]*)<\/div>/g)].map((m) => m[1]);
  for (const pol of policies) {
    const hit = meta.some((m) => m.includes(pol));
    if (hit) fail(`${lang}: delivery policy ${pol} leaked the raw enum value into the meta line`);
  }

  // 中文界面里，任何机器码都不该出现在用户可见文本中。
  if (lang === 'zh') {
    const text = got.map((b) => b.text).join(' | ') + ' || ' + meta.join(' || ');
    for (const code of [...states, ...priorities, ...policies]) {
      // 极短的码（如 low）会与中文以外的内容混淆，这里只查非 ASCII 语境下的泄漏
      if (new RegExp('(^|[\\s|])' + code + '($|[\\s|])').test(text)) {
        fail(`zh: raw enum ${code} leaked into visible text`);
      }
    }
  }

  // 设备面板的前台分类：曾经直接推 sig.foregroundCategory 进 bits，
  // 中文界面于是显示「前台 Code.exe · work」。这里逐个取值钉住。
  const device = (cat) => [{
    deviceId: 'dev-1', platform: 'windows', lastObservedAt: '2026-01-01T00:00:00Z',
    signal: { foregroundApp: 'Code.exe', foregroundCategory: cat, screenLocked: false },
  }];
  for (const cat of categories) {
    ctx.renderDevices(device(cat), null);
    const devHtml = els['deviceList'].innerHTML;
    const plain = devHtml.replace(/<[^>]+>/g, ' ');
    if (lang === 'zh') {
      if (new RegExp('(^|[\\s·])' + cat + '($|[\\s·])').test(plain)) {
        fail(`zh: foreground category ${cat} leaked the raw enum value into the device panel`);
      }
    }
    if (!plain.includes('Code.exe')) fail(`${lang}: device panel lost the foreground app name for ${cat}`);
  }
  // 未知分类安全回退成原文。
  ctx.renderDevices(device('brand_new_category'), null);
  const unknownDev = els['deviceList'].innerHTML;
  if (/undefined/.test(unknownDev)) fail(`${lang}: unknown category rendered "undefined"`);
  if (!unknownDev.includes('brand_new_category')) fail(`${lang}: unknown category did not fall back to its raw value`);

  // 未知枚举必须安全回退成原文，不能变成 undefined 或空白。
  ctx.renderNotes([note(99, { state: 'brand_new_state', priority: 'brand_new_priority' })]);
  const unknownHtml = els['notes'].innerHTML;
  if (/undefined/.test(unknownHtml)) fail(`${lang}: unknown enum rendered "undefined"`);
  if (!unknownHtml.includes('brand_new_state')) fail(`${lang}: unknown state did not fall back to its raw value`);
}

if (failed) process.exit(1);
console.log(`webui enum labels OK: ${states.length} states, ${priorities.length} priorities, ${policies.length} policies, ${categories.length} foreground categories localized in zh+en, unknown enums fall back safely`);
