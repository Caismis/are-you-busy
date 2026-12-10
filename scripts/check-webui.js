const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = path.resolve(__dirname, '..');
const dir = path.join(root, 'server/internal/webui/assets');
const required = ['index.html', 'style.css', 'i18n.js', 'app.js'];
let failed = false;
const fail = (msg) => {
  console.error('FAIL: ' + msg);
  failed = true;
};

for (const file of required) {
  if (!fs.existsSync(path.join(dir, file))) fail('missing asset ' + file);
}
if (failed) process.exit(1);

const html = fs.readFileSync(path.join(dir, 'index.html'), 'utf8');
const app = fs.readFileSync(path.join(dir, 'app.js'), 'utf8');
// WebUI 的首屏/刷新是观察路径：pending 会领取并把通知写成 delivered，所以只能调用只读 breakpoint。
if (app.includes('/api/v1/notifications/pending')) {
  fail('app.js must not call /api/v1/notifications/pending');
}
if (!app.includes('/api/v1/breakpoint')) {
  fail('app.js must use read-only /api/v1/breakpoint');
}

for (const m of html.matchAll(/(?:src|href)="([^"]+)"/g)) {
  const asset = m[1];
  if (/^(?:https?:)?\/\//.test(asset) || asset.startsWith('/')) continue;
  if (!fs.existsSync(path.join(dir, asset))) fail('index.html references missing asset ' + asset);
}

const source = fs.readFileSync(path.join(dir, 'i18n.js'), 'utf8');
const i18n = vm.runInNewContext(source + '\n;I18N', {
  localStorage: { getItem: () => null },
  navigator: { language: 'en' },
});
const zh = i18n.zh || {};
const en = i18n.en || {};
const zhKeys = Object.keys(zh).sort();
const enKeys = Object.keys(en).sort();
const onlyZh = zhKeys.filter((key) => !(key in en));
const onlyEn = enKeys.filter((key) => !(key in zh));
if (onlyZh.length) fail('i18n keys only in zh: ' + onlyZh.join(', '));
if (onlyEn.length) fail('i18n keys only in en: ' + onlyEn.join(', '));

const placeholders = (s) => Array.from(String(s).matchAll(/\{(\w+)\}/g)).map((m) => m[1]).sort();
for (const key of zhKeys) {
  if (!(key in en)) continue;
  const a = placeholders(zh[key]);
  const b = placeholders(en[key]);
  if (a.join(',') !== b.join(',')) {
    fail(`placeholder mismatch for ${key}: zh=[${a.join(',')}] en=[${b.join(',')}]`);
  }
}

for (const m of html.matchAll(/data-i18n(?:-placeholder)?="([^"]+)"/g)) {
  const key = m[1];
  if (!(key in zh)) fail('index.html data-i18n key missing from zh: ' + key);
  if (!(key in en)) fail('index.html data-i18n key missing from en: ' + key);
}

if (failed) process.exit(1);
console.log(`webui assets OK; ${zhKeys.length} i18n keys consistent`);
