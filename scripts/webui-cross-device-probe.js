#!/usr/bin/env node
/* Cross-device WebUI DOM probe. No npm dependencies; uses Chrome DevTools Protocol. */
'use strict';

const fs = require('fs');
const http = require('http');
const os = require('os');
const path = require('path');
const { spawn } = require('child_process');

function usage() {
  console.error('usage: node scripts/webui-cross-device-probe.js <spec.json>');
  process.exit(2);
}

function httpJson(url, method = 'GET') {
  return new Promise((resolve, reject) => {
    const req = http.request(url, { method }, (res) => {
      let body = '';
      res.setEncoding('utf8');
      res.on('data', (c) => { body += c; });
      res.on('end', () => {
        if (res.statusCode < 200 || res.statusCode >= 300) return reject(new Error(`HTTP ${res.statusCode}: ${body}`));
        try { resolve(JSON.parse(body)); } catch (e) { reject(e); }
      });
    });
    req.on('error', reject);
    req.end();
  });
}

function findChrome() {
  const candidates = [];
  if (process.env.CHROME_PATH) candidates.push(process.env.CHROME_PATH);
  if (process.platform === 'win32') {
    candidates.push(
      'C:/devin/chrome/chrome-win64/chrome.exe',
      'C:/Program Files/Google/Chrome/Application/chrome.exe',
      'C:/Program Files (x86)/Google/Chrome/Application/chrome.exe',
    );
  } else if (process.platform === 'darwin') {
    candidates.push('/Applications/Google Chrome.app/Contents/MacOS/Google Chrome');
  } else {
    candidates.push(
      path.join(os.homedir(), '.local/bin/google-chrome'),
      '/usr/bin/google-chrome', '/usr/bin/chromium', '/usr/bin/chromium-browser',
    );
  }
  return candidates.find((p) => p && fs.existsSync(p)) || '';
}

class CDP {
  constructor(wsUrl) {
    this.ws = new WebSocket(wsUrl);
    this.id = 0;
    this.pending = new Map();
    this.events = [];
    this.ready = new Promise((resolve, reject) => {
      this.ws.addEventListener('open', resolve, { once: true });
      this.ws.addEventListener('error', () => reject(new Error('CDP WebSocket error')), { once: true });
    });
    this.ws.addEventListener('message', (ev) => {
      const msg = JSON.parse(ev.data);
      if (msg.id && this.pending.has(msg.id)) {
        const { resolve, reject } = this.pending.get(msg.id);
        this.pending.delete(msg.id);
        if (msg.error) reject(new Error(msg.error.message)); else resolve(msg.result || {});
      } else if (msg.method) {
        this.events.push(msg);
      }
    });
  }
  async send(method, params = {}) {
    await this.ready;
    const id = ++this.id;
    const p = new Promise((resolve, reject) => this.pending.set(id, { resolve, reject }));
    this.ws.send(JSON.stringify({ id, method, params }));
    return p;
  }
  close() { try { this.ws.close(); } catch (_) {} }
}

async function connectPage(cdpBase, url) {
  let target;
  try {
    target = await httpJson(new URL('/json/new?' + encodeURIComponent(url), cdpBase).toString(), 'PUT');
  } catch (_) {
    target = await httpJson(new URL('/json/new?' + encodeURIComponent(url), cdpBase).toString(), 'GET');
  }
  if (!target.webSocketDebuggerUrl) throw new Error('CDP target has no webSocketDebuggerUrl');
  return new CDP(target.webSocketDebuggerUrl);
}

async function main() {
  const specPath = process.argv[2];
  if (!specPath) usage();
  const spec = JSON.parse(fs.readFileSync(specPath, 'utf8'));
  let chromeProc = null;
  let cdpBase = spec.cdp || '';
  let tempProfile = '';

  if (!cdpBase) {
    const chrome = spec.chromePath || findChrome();
    if (!chrome) throw new Error('Chrome/Chromium not found; set chromePath or CHROME_PATH, or pass cdp');
    tempProfile = fs.mkdtempSync(path.join(os.tmpdir(), 'agw-webui-probe-'));
    chromeProc = spawn(chrome, [
      '--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check',
      '--remote-debugging-port=0', '--user-data-dir=' + tempProfile, 'about:blank',
    ], { stdio: 'ignore' });
    const portFile = path.join(tempProfile, 'DevToolsActivePort');
    const deadline = Date.now() + 10000;
    while (Date.now() < deadline && !fs.existsSync(portFile)) await new Promise((r) => setTimeout(r, 100));
    if (!fs.existsSync(portFile)) throw new Error('Chrome did not write DevToolsActivePort');
    const port = fs.readFileSync(portFile, 'utf8').split(/\r?\n/)[0].trim();
    cdpBase = `http://127.0.0.1:${port}`;
  }

  const page = await connectPage(cdpBase, 'about:blank');
  try {
    await page.send('Page.enable');
    await page.send('Runtime.enable');
    await page.send('Page.addScriptToEvaluateOnNewDocument', {
      source: `localStorage.setItem('agw_token', ${JSON.stringify(spec.token)});`,
    });
    await page.send('Page.navigate', { url: spec.url });
    const deadline = Date.now() + (spec.timeoutMs || 15000);
    let evidence = null;
    let last = '';
    while (Date.now() < deadline) {
      const res = await page.send('Runtime.evaluate', {
        returnByValue: true,
        expression: `JSON.stringify({
          bodyClass: document.body ? document.body.className : '',
          stateText: document.getElementById('state')?.textContent || '',
          connText: document.getElementById('connText')?.textContent || '',
          connDetail: document.getElementById('connDetail')?.textContent || '',
          devicesText: document.getElementById('deviceList')?.innerText || '',
          notesText: document.getElementById('notes')?.innerText || '',
          explicitText: document.getElementById('explicit')?.innerText || '',
          ready: !!document.getElementById('state') && !document.getElementById('deviceList')?.innerText.includes('Loading')
        })`,
      });
      last = res.result && res.result.value || '';
      evidence = JSON.parse(last || '{}');
      const ok = evidence.bodyClass && evidence.devicesText;
      if (ok && evidence.bodyClass.includes('s-' + spec.expectedState)) break;
      await new Promise((r) => setTimeout(r, 500));
    }
    evidence.cdpBase = cdpBase;
    process.stdout.write(JSON.stringify(evidence, null, 2) + '\n');
  } finally {
    page.close();
    if (chromeProc) chromeProc.kill();
    if (tempProfile) {
      // Windows can keep the profile locked briefly after Chrome exits; probe
      // output must not fail only because temporary cleanup raced teardown.
      try {
        fs.rmSync(tempProfile, { recursive: true, force: true });
      } catch (_) {}
    }
  }
}

main().catch((e) => {
  console.error(e && e.stack || e);
  process.exit(1);
});
