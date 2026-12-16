#!/usr/bin/env node
// webui-pagination-e2e-probe.js — 分页/正文截断的真实浏览器端到端探针（手动工具，不在 CI）。
//
// 用法：node scripts/webui-pagination-e2e-probe.js <port> <token> [--no-build]
// 前置：造好数据（如 520 条普通通知 + 一条多行正文 + 一条 300+ 字符长正文）。
//
// 关键坑（2026-12-16 实踩，必须传给每个使用者）：webui 静态资源是 **go:embed
// 编译期**打进 server 二进制的。改了 assets 不重建，探针验证的就是旧前端——
// 而且会诚实地报出旧行为（当时 whiteSpace: normal 就是这么被抓到的，不是猜的）。
// 所以本探针默认先 `go build` 重建二进制并退出提醒你重启 server；
// 只有确认运行中的二进制是最新时才用 --no-build。
'use strict';

const fs = require('fs');
const http = require('http');
const net = require('net');
const crypto = require('crypto');
const { spawn, spawnSync } = require('child_process');
const path = require('path');

const [port, token, ...flags] = process.argv.slice(2);
if (!port || !token) {
  console.error('usage: node scripts/webui-pagination-e2e-probe.js <port> <token> [--no-build]');
  process.exit(2);
}

if (!flags.includes('--no-build')) {
  const root = path.resolve(__dirname, '..');
  const out = path.join(require('os').tmpdir(), 'agw-probe-server');
  console.log('rebuilding server binary (embed is compile-time — stale binary means testing the old frontend)...');
  const r = spawnSync('go', ['build', '-o', out, './cmd/agw'], { cwd: path.join(root, 'server'), stdio: 'inherit' });
  if (r.status !== 0) {
    console.error('FAIL: server build failed — refusing to probe possibly-stale embedded assets');
    process.exit(1);
  }
  console.log(`built ${out} — make sure the server under test is restarted from a fresh build, then re-run with --no-build`);
  console.log('(this probe cannot know which binary your running server was started from; the rebuild+restart discipline is the only fix)');
}

function findChrome() {
  for (const p of [process.env.CHROME_PATH, '/opt/.devin/chrome/chrome/linux-156.0.8078.47/chrome-linux64/chrome', '/usr/bin/google-chrome']) {
    if (p && fs.existsSync(p)) return p;
  }
  throw new Error('chrome not found');
}

function httpJson(url, method = 'GET') {
  return new Promise((resolve, reject) => {
    const req = http.request(url, { method }, (res) => {
      let body = '';
      res.setEncoding('utf8');
      res.on('data', (c) => { body += c; });
      res.on('end', () => { try { resolve(JSON.parse(body)); } catch (e) { reject(e); } });
    });
    req.on('error', reject);
    req.end();
  });
}

// 最小 WebSocket 客户端（CDP 用，无 npm 依赖）。
function connectWs(wsUrl) {
  return new Promise((resolve, reject) => {
    const url = new URL(wsUrl);
    const key = crypto.randomBytes(16).toString('base64');
    const sock = net.connect(Number(url.port), url.hostname, () => {
      sock.write(`GET ${url.pathname} HTTP/1.1\r\nHost: ${url.host}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: ${key}\r\nSec-WebSocket-Version: 13\r\n\r\n`);
    });
    let upgraded = false; let buf = Buffer.alloc(0);
    const handlers = new Map(); let idc = 1;
    const api = {
      send(method, params) {
        return new Promise((res2) => {
          const id = idc++;
          handlers.set(id, res2);
          const payload = Buffer.from(JSON.stringify({ id, method, params: params || {} }));
          const mask = crypto.randomBytes(4);
          let header;
          if (payload.length < 126) header = Buffer.from([0x81, 0x80 | payload.length]);
          else if (payload.length < 65536) { header = Buffer.alloc(4); header[0] = 0x81; header[1] = 0xFE; header.writeUInt16BE(payload.length, 2); }
          else { header = Buffer.alloc(10); header[0] = 0x81; header[1] = 0xFF; header.writeBigUInt64BE(BigInt(payload.length), 2); }
          const masked = Buffer.from(payload.map((b, i) => b ^ mask[i % 4]));
          sock.write(Buffer.concat([header, mask, masked]));
        });
      },
    };
    sock.on('data', (d) => {
      buf = Buffer.concat([buf, d]);
      if (!upgraded) {
        const idx = buf.indexOf('\r\n\r\n');
        if (idx === -1) return;
        upgraded = true; buf = buf.slice(idx + 4); resolve(api);
      }
      while (true) {
        if (buf.length < 2) break;
        const len0 = buf[1] & 0x7f; let off = 2; let len = len0;
        if (len0 === 126) { if (buf.length < 4) break; len = buf.readUInt16BE(2); off = 4; }
        else if (len0 === 127) { if (buf.length < 10) break; len = Number(buf.readBigUInt64BE(2)); off = 10; }
        if (buf.length < off + len) break;
        const frame = buf.slice(off, off + len);
        buf = buf.slice(off + len);
        try {
          const msg = JSON.parse(frame.toString('utf8'));
          if (msg.id && handlers.has(msg.id)) { handlers.get(msg.id)(msg); handlers.delete(msg.id); }
        } catch (_) {}
      }
    });
    sock.on('error', reject);
  });
}

(async () => {
  const chrome = findChrome();
  const cdpPort = 9333;
  const proc = spawn(chrome, [
    '--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check',
    `--remote-debugging-port=${cdpPort}`, '--user-data-dir=/tmp/pagination-probe-profile',
    'about:blank',
  ], { stdio: 'ignore' });
  process.on('exit', () => { try { proc.kill(); } catch (_) {} });
  await new Promise((r) => setTimeout(r, 1800));

  const tab = await httpJson(`http://127.0.0.1:${cdpPort}/json/new?http://127.0.0.1:${port}/ui/`, 'PUT')
    .catch(() => httpJson(`http://127.0.0.1:${cdpPort}/json/new?http://127.0.0.1:${port}/ui/`));
  const ws = await connectWs(tab.webSocketDebuggerUrl);
  const ev = async (expr) => {
    const r = await ws.send('Runtime.evaluate', { expression: expr, awaitPromise: true, returnByValue: true });
    return r.result && r.result.result ? r.result.result.value : undefined;
  };

  await ws.send('Page.enable');
  await ev(`localStorage.setItem('agw_token', ${JSON.stringify(token)}); 'tok'`);
  await ws.send('Page.reload', { ignoreCache: true });
  await new Promise((r) => setTimeout(r, 2500));

  const initial = await ev(`(() => {
    const notes = document.getElementById('notes');
    const more = notes.querySelector('.notes-more');
    return {
      noteCount: document.getElementById('nCount').textContent,
      hintText: more ? more.textContent.trim() : null,
      renderedNotes: notes.querySelectorAll('.note').length,
    };
  })()`);
  console.log('initial:', JSON.stringify(initial));

  // 连点加载更多直到按钮消失或 14 轮——验证上限后按钮消失（不是死按钮）。
  for (let i = 0; i < 14; i++) {
    const has = await ev(`!!document.querySelector('button[data-more]')`);
    if (!has) { console.log('load-more button gone after round', i); break; }
    await ev(`document.querySelector('button[data-more]').click(); 'c'`);
    await new Promise((r) => setTimeout(r, 700));
  }
  await new Promise((r) => setTimeout(r, 1500));
  const capped = await ev(`(() => {
    const notes = document.getElementById('notes');
    const more = notes.querySelector('.notes-more');
    return {
      noteCount: document.getElementById('nCount').textContent,
      renderedNotes: notes.querySelectorAll('.note').length,
      hintAfter: more ? more.textContent.trim() : null,
      deadButton: !!notes.querySelector('button[data-more]'),
    };
  })()`);
  console.log('capped state:', JSON.stringify(capped));

  const shot = await ws.send('Page.captureScreenshot', { format: 'png' });
  if (shot.result && shot.result.data) {
    fs.writeFileSync('/tmp/pagination-e2e.png', Buffer.from(shot.result.data, 'base64'));
    console.log('screenshot: /tmp/pagination-e2e.png');
  }
  proc.kill();
  process.exit(0);
})().catch((e) => { console.error('probe error:', e.message); process.exit(1); });
