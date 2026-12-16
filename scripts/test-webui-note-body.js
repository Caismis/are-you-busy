#!/usr/bin/env node
// 通知正文渲染的负对照：长正文截断/展开、换行与布局防护。
//
// 背景：server 允许正文最长 20000 字符（notify/service.go maxBodyRunes），
// WebUI 曾原样全量渲染且无 CSS 防护。两个静态可证的后果：
//   1. white-space 默认 normal 把 \n 折叠成空格——结构化正文被压成一团，
//      用户看到的和发送者写的不是同一个东西；
//   2. 20000 字符无截断进列表，一条长正文把其余通知全推下去。
// 这个测试钉住渲染输出层（vm 跑真实 assets）：截断存在、全文可展开、
// 短正文不受影响。CSS 属性（pre-wrap/overflow-wrap）由 check-contract.js
// 静态钉住；浏览器交互由端到端探针实证（证据在 PR 描述）。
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
  return {
    innerHTML: '', textContent: '', hidden: false, value: '', dataset: {},
    className: '', style: {},
    classList: { toggle() {}, add() {}, remove() {}, contains: () => false },
    _listeners: {},
    addEventListener(type, fn) { (this._listeners[type] = this._listeners[type] || []).push(fn); },
    querySelectorAll: () => [], querySelector: () => makeEl(), appendChild() {},
  };
}

function loadApp(lang) {
  const els = {};
  const document = {
    getElementById: (id) => (els[id] = els[id] || makeEl()),
    querySelectorAll: () => [], querySelector: () => makeEl(), createElement: () => makeEl(),
    addEventListener() {}, body: makeEl(),
    documentElement: { lang: lang === 'zh' ? 'zh-CN' : 'en-US' },
  };
  const ctx = {
    document,
    navigator: { language: lang === 'zh' ? 'zh-CN' : 'en-US' },
    localStorage: { getItem: () => 'test-token', setItem() {}, removeItem() {} },
    location: { search: '', hash: '' },
    fetch: () => Promise.reject(new Error('no network in test')),
    console, setTimeout, clearTimeout, setInterval, clearInterval,
    encodeURIComponent, decodeURIComponent, Date, Math, JSON, Number,
    isFinite, String, Object, Array, Error, Promise, RegExp, TypeError,
  };
  ctx.window = ctx;
  ctx.window.prompt = () => null;
  ctx.window.confirm = () => false;
  vm.createContext(ctx);
  for (const f of ['i18n.js', 'errors.js', 'app.js']) {
    vm.runInContext(fs.readFileSync(path.join(dir, f), 'utf8'), ctx, { filename: f });
  }
  vm.runInContext('this.renderNotes = renderNotes; this.previewOf = previewOf;', ctx);
  return { ctx, els };
}

const note = (over) => Object.assign({
  id: 'n1', title: 't', priority: 'normal', state: 'queued',
  deliveryPolicy: 'next_breakpoint', sourceAgent: 'a', createdAt: '2026-01-01T00:00:00Z',
  attempts: 0,
}, over);

for (const lang of ['zh', 'en']) {
  const { ctx, els } = loadApp(lang);

  // 1. 长正文（20000 字符，server 上限）：必须截断，且全文必须以 hidden 形式完整在场。
  const longBody = '长'.repeat(20000);
  ctx.renderNotes([note({ body: longBody })], 1, 500);
  const html = els['notes'].innerHTML;
  const shortMatch = html.match(/data-body-short="[^"]*">([^<]*)</);
  if (!shortMatch) { fail(`${lang}: long body rendered without truncation preview`); continue; }
  if (shortMatch[1].length > 400) fail(`${lang}: preview is ${shortMatch[1].length} chars — effectively untruncated`);
  const fullMatch = html.match(/data-body-full="[^"]*" hidden>([^<]*)</);
  if (!fullMatch) { fail(`${lang}: full body missing or not hidden — expand would have no content`); continue; }
  if (fullMatch[1].length !== 20000) fail(`${lang}: hidden full body is ${fullMatch[1].length} chars, want complete 20000`);
  if (!html.includes('data-expand')) { fail(`${lang}: no expand entry for truncated body`); continue; }
  pass(`${lang}: 20000-char body truncated to preview with complete hidden full text and expand entry`);

  // 2. 短正文：不得截断、不得有展开按钮。
  ctx.renderNotes([note({ body: '步骤 1\n步骤 2' })], 1, 500);
  const htmlShort = els['notes'].innerHTML;
  if (htmlShort.includes('data-expand')) fail(`${lang}: short body wrongly truncated`);
  if (!htmlShort.includes('步骤 1\n步骤 2')) fail(`${lang}: newline in short body does not survive into the DOM`);
  // 换行确实进了 DOM 字符串；浏览器端是否呈现依赖 pre-wrap——那条由 contract 静态钉住。

  // 2b. 代理对安全：第 300 码元落在 emoji（代理对）前半时，预览末尾不得是
  // 孤立高代理——否则浏览器渲染成乱码方块。'a'×299+'😀' 精确构造这个切口。
  {
    const body = 'a'.repeat(299) + '\u{1F600}' + 'b'.repeat(100);
    ctx.renderNotes([note({ body })], 1, 500);
    const m = els['notes'].innerHTML.match(/data-body-short="[^"]*">([^<]*)</);
    if (!m) { fail(`${lang}: surrogate-case body rendered without preview`); } else {
      const preview = m[1].replace(/…$/, '');
      const lastCode = preview.charCodeAt(preview.length - 1);
      if (lastCode >= 0xD800 && lastCode <= 0xDBFF) {
        fail(`${lang}: preview ends with a lone high surrogate (U+${lastCode.toString(16).toUpperCase()}) — renders as mojibake`);
      }
      if (lastCode >= 0xDC00 && lastCode <= 0xDFFF) {
        fail(`${lang}: preview ends with a lone low surrogate — mojibake`);
      }
    }
    // 直接测 previewOf 的四种构造（与用户独立验证过的口径一致）。
    for (const [label, b] of [
      ['emoji-at-299', 'a'.repeat(299) + '\u{1F600}' + 'b'.repeat(100)],
      ['pure-ascii', 'x'.repeat(400)],
      ['chinese', '中'.repeat(400)],
      ['emoji-dense', '\u{1F600}'.repeat(200)],
    ]) {
      const p2 = ctx.previewOf(b);
      const c = p2.charCodeAt(p2.length - 1);
      if (c >= 0xD800 && c <= 0xDBFF) fail(`${lang}: previewOf(${label}) ends with lone high surrogate`);
    }
    if (!failed) pass(`${lang}: surrogate pairs never split at the preview boundary`);
  }

  // 3. 恰好阈值（300）不截断，301 截断——边界诚实。
  ctx.renderNotes([note({ body: 'x'.repeat(300) })], 1, 500);
  if (els['notes'].innerHTML.includes('data-expand')) fail(`${lang}: exactly-300 body wrongly truncated`);
  ctx.renderNotes([note({ body: 'x'.repeat(301) })], 1, 500);
  if (!els['notes'].innerHTML.includes('data-expand')) fail(`${lang}: 301-char body not truncated`);
  if (!failed) pass(`${lang}: truncation boundary exact (300 no, 301 yes); newlines survive into the DOM`);
}

if (failed) {
  console.error('SUMMARY: FAIL');
  process.exit(1);
}
console.log('SUMMARY: PASS');
process.exit(0);
