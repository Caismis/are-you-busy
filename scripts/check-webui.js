const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = path.resolve(__dirname, '..');
const dir = path.join(root, 'server/internal/webui/assets');
const required = ['index.html', 'style.css', 'i18n.js', 'errors.js', 'app.js'];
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

// 统一错误语义的行为级检查：HTTP 状态与 server 机器码必须归类成稳定 kind。
const errorsJs = require(path.join(dir, 'errors.js'));
const errorCases = [
  [401, null, 'unauthorized'],
  [403, null, 'unauthorized'],
  [408, null, 'timeout'],
  [500, null, 'server'],
  [503, { error: { code: 'storage_unavailable' } }, 'storage'],
];
for (const [status, body, want] of errorCases) {
  const got = errorsJs.classifyHttp(status, body);
  if (got !== want) fail(`classifyHttp(${status}) = ${got}, want ${want}`);
}
if (errorsJs.classifyFetchError(new TypeError('Failed to fetch')) !== 'network') {
  fail('browser fetch failures must map to network');
}
for (const kind of errorsJs.KINDS) {
  const key = 'err_' + kind;
  if (!(key in zh) || !(key in en)) fail('missing localized error copy ' + key);
}
if (!app.includes('AgwErrors.classifyHttp') || !app.includes('AgwErrors.classifyFetchError')) {
  fail('app.js must use the shared WebUI error classifier');
}

// 机器枚举值不得裸渲染进界面。server 的 state/priority/deliveryPolicy 是英文机器码
// （queued/delivered/urgent/next_breakpoint…），直接 esc() 出去就会在中文界面里
// 露出半截英文——这正是本次修掉的缺陷。这里逐个枚举断言：每种取值在 zh 与 en
// 里都必须有对应文案，且文案不等于 key 本身（t() 找不到 key 时会回退成 key）。
// 枚举值从 Go 常量里读，而不是在 JS 里手抄一份——手抄清单会随 server 增删枚举
// 而悄悄过期，那时这个检查就在验证一份不存在的清单（本项目已经踩过同类坑）。
const storeGo = fs.readFileSync(path.join(root, 'server/internal/store/notifications.go'), 'utf8');
function goConsts(prefix) {
  const out = [];
  for (const m of storeGo.matchAll(new RegExp('^\\s*' + prefix + '[A-Za-z]*\\s*=\\s*"([^"]+)"', 'gm'))) {
    out.push(m[1]);
  }
  return out;
}
// foregroundCategory 是客户端上报的枚举，权威定义在 docs/ARCHITECTURE.md
// （"foregroundCategory 取值：work / communication / entertainment / other"）。
// 从规范文档里读，而不是在 JS 里手抄——理由同上：手抄清单会随规范漂移。
const archDoc = fs.readFileSync(path.join(root, 'docs/ARCHITECTURE.md'), 'utf8');
function archEnum(name) {
  const m = archDoc.match(new RegExp('`' + name + '`\\s*取值：([^\\n]+)'));
  if (!m) return [];
  return [...m[1].matchAll(/`([a-z_]+)`/g)].map((x) => x[1]);
}

const enumFamilies = [
  { label: 'notification state', prefix: 'ns_', values: goConsts('Notification') },
  { label: 'priority', prefix: 'pr_', values: goConsts('Priority') },
  { label: 'delivery policy', prefix: 'pol_', values: goConsts('Policy') },
  { label: 'foreground category', prefix: 'cat_', values: archEnum('foregroundCategory') },
];
for (const fam of enumFamilies) {
  // 空清单意味着正则失效或常量搬家了：此时「全部通过」是最危险的假绿。
  if (!fam.values.length) fail(`could not read ${fam.label} constants from notifications.go`);
}
// 反向：文案里不得残留 server 已删除的枚举（孤儿文案会让界面显示一个不存在的状态）。
for (const fam of enumFamilies) {
  const known = new Set(fam.values);
  for (const key of Object.keys(zh)) {
    if (!key.startsWith(fam.prefix)) continue;
    const value = key.slice(fam.prefix.length);
    if (!known.has(value)) {
      fail(`${key} is an orphan label: no ${fam.label} constant named ${JSON.stringify(value)}`);
    }
  }
}
for (const fam of enumFamilies) {
  for (const v of fam.values) {
    const key = fam.prefix + v;
    if (!(key in zh)) fail(`missing zh label for ${fam.label} ${JSON.stringify(v)} (key ${key})`);
    if (!(key in en)) fail(`missing en label for ${fam.label} ${JSON.stringify(v)} (key ${key})`);
    if (zh[key] === key || en[key] === key) fail(`${key} is a placeholder, not a real label`);
  }
}

// 徽章渲染必须走本地化函数，而不是把机器码直接 esc() 进 HTML。
// 只针对「文本槽」：`">` 收掉 class 属性之后紧跟的就是给用户看的文字。
// class 名里的 esc(n.state) 是正确的（CSS 需要机器码），不能误报。
for (const [pattern, what] of [
  [/'"\s*>\s*'\s*\+\s*esc\(\s*n\.state\s*\)/, 'notification state badge'],
  [/'"\s*>\s*'\s*\+\s*esc\(\s*n\.priority\s*\)/, 'priority badge'],
  // 设备面板的前台分类：曾经直接把 sig.foregroundCategory 推进 bits 数组，
  // 中文界面于是显示「前台 Code.exe · work」。
  [/bits\.push\(\s*sig\.foregroundCategory\s*\)/, 'foreground category'],
]) {
  if (pattern.test(app)) fail(`${what} renders the raw enum value; use the localized label helper`);
}
if (!app.includes('noteStateLabel') || !app.includes('priorityLabel') || !app.includes('policyLabel') || !app.includes('categoryLabel')) {
  fail('app.js must define noteStateLabel/priorityLabel/policyLabel/categoryLabel');
}

if (failed) process.exit(1);
console.log(`webui assets OK; ${zhKeys.length} i18n keys consistent`);
