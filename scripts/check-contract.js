#!/usr/bin/env node
// 跨端线协议契约检查。
//
// server 的 Go DTO / 常量是权威来源。本脚本从 server 源码提取请求字段、
// 枚举值和默认值，再检查 Windows、Android、WebUI 实际会序列化/提交的字段。
// 目标是在 CI 拦住字段名拼错、枚举漂移、单位写错这类线上才暴露的问题。
'use strict';

const fs = require('fs');
const path = require('path');

const root = path.resolve(__dirname, '..');
const failures = [];
let passed = 0;

function read(rel) {
  return fs.readFileSync(path.join(root, rel), 'utf8');
}

function check(name, fn) {
  try {
    fn();
    passed += 1;
    console.log(`PASS ${name}`);
  } catch (err) {
    failures.push(`${name}: ${err.message}`);
    console.error(`FAIL ${name}: ${err.message}`);
  }
}

function assert(cond, msg) {
  if (!cond) throw new Error(msg);
}

function sameSet(actual, expected, what) {
  const a = [...actual].sort();
  const e = [...expected].sort();
  assert(JSON.stringify(a) === JSON.stringify(e),
    `${what} mismatch: actual=[${a.join(',')}] expected=[${e.join(',')}]`);
}

function subset(actual, expected, what) {
  const unknown = actual.filter((x) => !expected.includes(x));
  assert(unknown.length === 0, `${what} has unknown fields: ${unknown.join(', ')}`);
}

function containsAll(actual, expected, what) {
  const missing = expected.filter((x) => !actual.includes(x));
  assert(missing.length === 0, `${what} missing fields: ${missing.join(', ')}`);
}

function extractGoStruct(rel, typeName) {
  const src = read(rel);
  const needle = `type ${typeName} struct {`;
  const start = src.indexOf(needle);
  assert(start >= 0, `${rel}: cannot find type ${typeName}`);
  const end = src.indexOf('\n}', start);
  assert(end > start, `${rel}: cannot parse type ${typeName}`);
  return src.slice(start + needle.length, end);
}

function goJsonFields(rel, typeName) {
  const body = extractGoStruct(rel, typeName);
  const out = [];
  const re = /`[^`]*json:"([^"]+)"/g;
  let m;
  while ((m = re.exec(body))) {
    const name = m[1].split(',')[0];
    if (name !== '-') out.push(name);
  }
  assert(out.length > 0, `${rel}: type ${typeName} has no json fields`);
  return out;
}

function goConstMap(rel) {
  const src = read(rel);
  const map = new Map();
  const re = /^\s*([A-Za-z]\w*)\s+(?:[A-Za-z]\w*\s+)?=\s*(?:"([^"]*)"|(store\.[A-Za-z]\w*))/gm;
  let m;
  while ((m = re.exec(src))) {
    map.set(m[1], m[2] !== undefined ? { kind: 'string', value: m[2] } : { kind: 'ref', value: m[3] });
  }
  return map;
}

function resolveConst(map, name, external) {
  const c = map.get(name);
  assert(c, `missing Go constant ${name}`);
  if (c.kind === 'string') return c.value;
  if (c.kind === 'ref' && c.value.startsWith('store.')) {
    const key = c.value.slice('store.'.length);
    const target = external.get(key);
    assert(target && target.kind === 'string', `cannot resolve ${c.value}`);
    return target.value;
  }
  throw new Error(`cannot resolve Go constant ${name}`);
}

function constValues(map, names, external) {
  return names.map((name) => resolveConst(map, name, external));
}

function extractGoFunction(rel, name) {
  const lines = read(rel).split(/\r?\n/);
  const start = lines.findIndex((line) => line.startsWith('func ') && line.includes(` ${name}(`));
  assert(start >= 0, `${rel}: cannot find func ${name}`);
  for (let end = start + 1; end < lines.length; end++) {
    if (lines[end] === '}') return lines.slice(start, end + 1).join('\n');
  }
  throw new Error(`${rel}: cannot parse end of func ${name}`);
}

function goStringConstBlock(rel, prefix) {
  const src = read(rel);
  const values = [];
  for (const line of src.split('\n')) {
    const m = line.trim().match(/^([A-Za-z]\w*)\s*=\s*"([^"]+)"/);
    if (m && m[1].startsWith(prefix)) values.push(m[2]);
  }
  assert(values.length > 0, `${rel}: no ${prefix} constants found`);
  return values;
}

function stripKotlinComments(src) {
  return src.replace(/\/\*[\s\S]*?\*\//g, '').replace(/\/\/.*$/gm, '');
}

function kotlinConstructorFields(rel, className) {
  const src = stripKotlinComments(read(rel));
  const needle = `data class ${className}(`;
  const start = src.indexOf(needle);
  assert(start >= 0, `${rel}: cannot find data class ${className}`);
  const end = src.indexOf(') {', start);
  assert(end > start, `${rel}: cannot parse data class ${className}`);
  const constructor = src.slice(start + needle.length, end);
  const fields = [];
  const fieldRe = /\bval\s+([A-Za-z]\w*)\s*:/g;
  let f;
  while ((f = fieldRe.exec(constructor))) fields.push(f[1]);
  assert(fields.length > 0, `${rel}: ${className} has no constructor fields`);
  return fields;
}

function kotlinEnumSerials(rel, enumName) {
  const src = stripKotlinComments(read(rel));
  const start = src.indexOf(`enum class ${enumName}`);
  assert(start >= 0, `${rel}: cannot find enum ${enumName}`);
  const end = src.indexOf('\n}', start);
  assert(end > start, `${rel}: cannot parse enum ${enumName}`);
  const body = src.slice(start, end);
  const values = [];
  const re = /@SerialName\("([^"]+)"\)/g;
  let m;
  while ((m = re.exec(body))) values.push(m[1]);
  assert(values.length > 0, `${rel}: enum ${enumName} has no @SerialName values`);
  return values;
}

function kotlinConst(rel, name) {
  const src = stripKotlinComments(read(rel));
  const marker = `const val ${name} = "`;
  const start = src.indexOf(marker);
  assert(start >= 0, `${rel}: missing const ${name}`);
  const end = src.indexOf('"', start + marker.length);
  assert(end > start, `${rel}: cannot parse const ${name}`);
  return src.slice(start + marker.length, end);
}

function goConstString(src, name) {
  for (const line of src.split('\n')) {
    const trimmed = line.trim().replace(/^const\s+/, '');
    const eq = trimmed.indexOf('=');
    if (eq < 0 || trimmed.slice(0, eq).trim() !== name) continue;
    const first = trimmed.indexOf('"');
    const last = trimmed.lastIndexOf('"');
    assert(first >= 0 && last > first, `cannot parse Go constant ${name}`);
    return trimmed.slice(first + 1, last);
  }
  throw new Error(`missing Go constant ${name}`);
}

function extractBalancedObject(src, bodyMarker) {
  const marker = src.indexOf(bodyMarker);
  assert(marker >= 0, `missing marker ${bodyMarker}`);
  const open = src.indexOf('{', marker);
  assert(open >= 0, `missing object after ${bodyMarker}`);
  let depth = 0;
  let quote = '';
  let escaped = false;
  for (let i = open; i < src.length; i++) {
    const ch = src[i];
    if (quote) {
      if (escaped) escaped = false;
      else if (ch.charCodeAt(0) === 92) escaped = true;
      else if (ch === quote) quote = '';
      continue;
    }
    if (ch === '"' || ch === "'" || ch === '`') {
      quote = ch;
    } else if (ch === '{') {
      depth += 1;
    } else if (ch === '}') {
      depth -= 1;
      if (depth === 0) return src.slice(open + 1, i);
    }
  }
  throw new Error(`unbalanced object after ${bodyMarker}`);
}

function jsRequestBodyKeys(src, endpointMarker) {
  const endpoint = src.indexOf(endpointMarker);
  assert(endpoint >= 0, `missing endpoint ${endpointMarker}`);
  const body = src.indexOf('body:', endpoint);
  assert(body >= 0, `missing request body for ${endpointMarker}`);
  return jsObjectKeys(src.slice(body), 'body:');
}

function jsObjectKeys(src, bodyMarker) {
  const obj = extractBalancedObject(src, bodyMarker);
  const keys = [];
  const re = /(?:^|,)\s*([A-Za-z_$][\w$]*)\s*:/g;
  let m;
  while ((m = re.exec(obj))) keys.push(m[1]);
  assert(keys.length > 0, `no keys in object after ${bodyMarker}`);
  return keys;
}

function htmlSelectBlock(html, id) {
  const marker = `<select id="${id}">`;
  const start = html.indexOf(marker);
  assert(start >= 0, `index.html: missing select ${id}`);
  const end = html.indexOf('</select>', start);
  assert(end > start, `index.html: cannot parse select ${id}`);
  return html.slice(start + marker.length, end);
}

function htmlSelectValues(html, id) {
  const values = [];
  const optRe = /<option value="([^"]+)"/g;
  let o;
  const block = htmlSelectBlock(html, id);
  while ((o = optRe.exec(block))) values.push(o[1]);
  return values;
}

function htmlSelectedValue(html, id) {
  const selected = htmlSelectBlock(html, id).match(/<option value="([^"]+)"[^>]*selected/);
  assert(selected, `index.html: select ${id} has no selected option`);
  return selected[1];
}

// ---------- server authoritative contract ----------

const serverSignalFields = goJsonFields('server/internal/api/handlers_status.go', 'signalRequest');
const serverCoreSignalFields = goJsonFields('server/internal/presence/types.go', 'SignalData');
const serverAckFields = goJsonFields('server/internal/api/handlers_notifications.go', 'ackRequest');
const serverCreateNotificationFields = goJsonFields('server/internal/api/handlers_notifications.go', 'createNotificationRequest');
const serverFocusFields = goJsonFields('server/internal/api/handlers_control.go', 'startFocusRequest');
const serverNotificationDTOFields = goJsonFields('server/internal/api/dto.go', 'notificationDTO');
const serverPullResponseFields = goJsonFields('server/internal/api/dto.go', 'pullResponse');
const serverAgentDTOFields = goJsonFields('server/internal/api/dto.go', 'agentDTO');
const serverMessageDTOFields = goJsonFields('server/internal/api/dto.go', 'messageDTO');
const serverDeviceDTOFields = goJsonFields('server/internal/api/dto.go', 'deviceDTO');
const presenceUserStatusFields = goJsonFields('server/internal/presence/types.go', 'UserStatus');
const presenceDeviceContributionFields = goJsonFields('server/internal/presence/types.go', 'DeviceContribution');
const mcpTypes = 'server/internal/mcp/types.go';

const storeConsts = goConstMap('server/internal/store/notifications.go');
const notifyConsts = goConstMap('server/internal/notify/types.go');
const priorities = goStringConstBlock('server/internal/store/notifications.go', 'Priority');
const policies = goStringConstBlock('server/internal/store/notifications.go', 'Policy');

const normalizePriority = extractGoFunction('server/internal/notify/types.go', 'normalizePriority');
const defaultPriorityIdent = normalizePriority.match(/if p == "" \{\s*return (\w+), nil/);
assert(defaultPriorityIdent, 'server: cannot determine default priority');
const defaultPriority = resolveConst(notifyConsts, defaultPriorityIdent[1], storeConsts);

const normalizePolicy = extractGoFunction('server/internal/notify/types.go', 'normalizePolicy');
const defaultPolicyIdent = normalizePolicy.match(/if p == "" \{\s*return (\w+), nil/);
assert(defaultPolicyIdent, 'server: cannot determine default delivery policy');
const defaultPolicy = resolveConst(notifyConsts, defaultPolicyIdent[1], storeConsts);

const ackService = extractGoFunction('server/internal/notify/service.go', 'Ack');
const ackStates = [];
for (const ident of ['StateDelivered', 'StateRead', 'StateDismissed']) {
  if (ackService.includes(`case ${ident}:`)) ackStates.push(resolveConst(notifyConsts, ident, storeConsts));
}
if (ackService.includes('case "failed":')) ackStates.push('failed');
sameSet(ackStates, ['delivered', 'read', 'dismissed', 'failed'], 'server ack states internal invariant');

const mcpConsts = goConstMap(mcpTypes);
const presenceConsts = goConstMap('server/internal/presence/types.go');
const userStateNames = ['StateDeepFocus', 'StateWorking', 'StateIdle', 'StateAway', 'StateMeeting', 'StateSleeping'];
const notificationStateNames = [
  'NotificationQueued', 'NotificationScheduled', 'NotificationDelivered',
  'NotificationRead', 'NotificationDismissed', 'NotificationExpired', 'NotificationCancelled',
];

check('MCP schemas and enums match server domain contract', () => {
  sameSet(constValues(mcpConsts, ['PriorityUrgent', 'PriorityHigh', 'PriorityNormal', 'PriorityLow']), priorities,
    'MCP priority values');
  sameSet(constValues(mcpConsts, ['DeliveryImmediate', 'DeliveryNextBreakpoint', 'DeliveryBatch']), policies,
    'MCP delivery policy values');
  sameSet(constValues(mcpConsts, notificationStateNames), constValues(storeConsts, notificationStateNames),
    'MCP notification state values');
  sameSet(constValues(mcpConsts, userStateNames), constValues(presenceConsts, userStateNames),
    'MCP settable user state values');

  const schema = read('server/internal/mcp/schema.go');
  for (const needle of [
    'withRange(prop(s, "interruptibility"), 0, 1)',
    'withLength(prop(s, "title"), 1, maxTitleLen)',
    'withLength(prop(s, "body"), 0, maxBodyLen)',
    'withDefault(prop(s, "priority"), PriorityNormal)',
    'withDefault(prop(s, "deliveryPolicy"), DeliveryNextBreakpoint)',
    'withLimit(prop(s, "limit"))',
    'prop(s, "state").Enum = settableUserStateValues',
  ]) {
    assert(schema.includes(needle), `server/internal/mcp/schema.go missing contract constraint: ${needle}`);
  }
});

check('MCP response structs match REST and domain response contracts', () => {
  sameSet(goJsonFields(mcpTypes, 'Notification'), serverNotificationDTOFields, 'MCP Notification response fields');
  sameSet(goJsonFields(mcpTypes, 'Agent'), serverAgentDTOFields, 'MCP Agent response fields');
  sameSet(goJsonFields(mcpTypes, 'Message'), serverMessageDTOFields, 'MCP Message response fields');

  sameSet(goJsonFields(mcpTypes, 'UserStatus'),
    ['state', 'interruptibility', 'confidence', 'validUntil', 'estimatedFreeAt', 'reasons', 'source', 'asOf'],
    'MCP UserStatus response fields');
  sameSet(presenceUserStatusFields,
    ['state', 'interruptibility', 'confidence', 'validUntil', 'estimatedFreeAt', 'reasons', 'source', 'computedAt'],
    'REST presence UserStatus response fields');
  sameSet(goJsonFields(mcpTypes, 'NotificationList'), ['notifications', 'count'], 'MCP NotificationList response fields');
  sameSet(goJsonFields(mcpTypes, 'AgentList'), ['agents', 'count'], 'MCP AgentList response fields');
  sameSet(goJsonFields(mcpTypes, 'Inbox'), ['agentId', 'messages', 'unreadCount'], 'MCP Inbox response fields');
  sameSet(goJsonFields(mcpTypes, 'ClearUserStateOutput'), ['status'], 'MCP ClearUserStateOutput response fields');
});

check('presence explanation contract stays explicit and additive', () => {
  sameSet(presenceDeviceContributionFields,
    ['deviceId', 'observedAt', 'weight', 'inferredState', 'contributionReason'],
    'presence DeviceContribution response fields');
  const reasonNames = [
    'ContributionPrimaryState', 'ContributionMeetingOverride', 'ContributionFocusOverride',
    'ContributionSleepingFallback', 'ContributionAbsenceEvidence', 'ContributionSupportingSignal',
    'ContributionStaleSignal', 'ContributionInvalidSignal',
  ];
  sameSet(constValues(presenceConsts, reasonNames), [
    'primary_state', 'meeting_override', 'focus_override', 'sleeping_fallback',
    'absence_evidence', 'supporting_signal', 'stale_signal', 'invalid_signal',
  ], 'presence contribution reason values');

  sameSet(serverDeviceDTOFields, ['deviceId', 'platform', 'firstSeenAt', 'lastSeenAt', 'lastObservedAt', 'signal'],
    'device DTO fields consumed by the WebUI device list');

  const statusHandler = extractGoFunction('server/internal/api/handlers_status.go', 'handleStatus');
  assert(statusHandler.includes('ExplanationReadOnly'), 'status endpoint must use the read-only presence explanation');
  assert(statusHandler.includes('DeviceContributions:'), 'status response must populate deviceContributions');
  assert(!read('server/internal/api/dto.go').includes('deviceContributions,omitempty'),
    'deviceContributions must distinguish new-server empty array from old-server missing field');

  const app = read('server/internal/webui/assets/app.js');
  assert(app.includes('st.deviceContributions'), 'WebUI must read status response field deviceContributions');
  assert(app.includes('c.weight'), 'WebUI must display server-provided contribution weight');
  assert(app.includes('contributionReason'), 'WebUI must display server-provided contribution reason');

  const androidContribution = read('clients/android/core/src/main/kotlin/com/attentiongateway/core/api/PresenceContribution.kt');
  for (const field of ['deviceId', 'observedAt', 'weight', 'inferredState', 'contributionReason']) {
    assert(androidContribution.includes(`val ${field}:`), `Android DeviceContribution missing ${field}`);
  }
  assert(androidContribution.includes('deviceContributions'), 'Android parser must read deviceContributions');
  assert(androidContribution.includes('DeviceContributionLookup(false, null)'),
    'Android parser must treat old servers without deviceContributions as unsupported, not malformed');
  assert(read('clients/android/app/src/main/java/com/attentiongateway/android/net/AgwApiClient.kt').includes('fetchOwnPresenceContribution'),
    'Android API client must expose presence contribution lookup');
  const androidPresenter = read('clients/android/core/src/main/kotlin/com/attentiongateway/core/api/PresenceContributionDisplay.kt');
  assert(androidPresenter.includes('weight > 0.0'), 'Android participation must use the same weight > 0 rule as WebUI/Windows');
  const androidUi = read('clients/android/app/src/main/java/com/attentiongateway/android/ui/MainActivity.kt');
  assert(androidUi.includes('diag_contribution_not_participating'), 'Android UI must explain zero-weight non-participation');
  for (const reason of constValues(presenceConsts, reasonNames)) {
    assert(androidUi.includes(`"${reason}" ->`),
      `Android UI missing exact server contributionReason mapping for ${reason}`);
  }
  assert(androidUi.includes('contrib_reason_unknown'), 'Android UI must keep an unknown-reason fallback for future server enums');
  const androidStrings = read('clients/android/app/src/main/res/values/strings.xml');
  assert(androidStrings.includes('participation is unknown'), 'Android UI must treat missing deviceContributions as unknown on old servers');
  assert(androidStrings.includes('Not influencing the decision · the gateway has no explainable signal'), 'Android UI must treat a missing device entry as non-participation');
  const androidStringsZh = read('clients/android/app/src/main/res/values-zh/strings.xml');
  assert(androidStringsZh.includes('参与度未知'), 'Android zh UI must treat missing deviceContributions as unknown on old servers');
  assert(androidStringsZh.includes('网关没有可解释的本机信号'), 'Android zh UI must treat a missing device entry as non-participation');
});

check('Windows presence contribution consumer matches server contract', () => {
  sameSet(goJsonFields('clients/windows/internal/protocol/protocol.go', 'DeviceContribution'),
    ['deviceId', 'observedAt', 'weight', 'inferredState', 'contributionReason'],
    'Windows DeviceContribution response fields');
  const protocolText = read('clients/windows/internal/protocol/protocol.go');
  assert(protocolText.includes('HasDeviceContributions'), 'Windows must distinguish old-server missing field from explicit empty array');
  assert(protocolText.includes('DecodeGatewayStatus'), 'Windows must decode the status response through a shared protocol type');

  const contributionText = read('clients/windows/internal/settings/contribution.go');
  assert(contributionText.includes('c.Weight > 0'), 'Windows participation must use the same weight > 0 rule as WebUI');
  for (const reason of ['primary_state', 'meeting_override', 'focus_override', 'sleeping_fallback', 'absence_evidence', 'supporting_signal', 'stale_signal', 'invalid_signal']) {
    assert(contributionText.includes(`"${reason}"`), `Windows must localize contribution reason ${reason}`);
  }

  const mainText = read('clients/windows/cmd/agw-agent/main.go');
  assert(mainText.includes('client.GatewayStatus(ctx)'), 'Windows status refresh must fetch the gateway status response');
  assert(mainText.includes('client.SetGatewayStatus(st)'), 'Windows status refresh must retain contribution data');
});

const presenceEngine = read('server/internal/presence/engine.go');
const categories = [];
for (const value of ['work', 'communication', 'entertainment', 'other']) {
  if (presenceEngine.includes(`case "${value}"`)) categories.push(value);
}
sameSet(categories, ['work', 'communication', 'entertainment', 'other'], 'server categories internal invariant');

check('server DTO anchors exist', () => {
  sameSet(serverSignalFields, ['deviceId', 'platform', 'observedAt', 'signals'], 'server signalRequest fields');
  sameSet(serverAckFields, ['state', 'error'], 'server ackRequest fields');
  containsAll(serverCreateNotificationFields, ['sourceAgent', 'title', 'body', 'priority', 'deliveryPolicy', 'category', 'targetDevice', 'deliverAfter', 'expiresAt', 'metadata'], 'server createNotificationRequest fields');
  sameSet(serverFocusFields, ['label', 'durationSeconds', 'until'], 'server startFocusRequest fields');
  sameSet(priorities, ['urgent', 'high', 'normal', 'low'], 'server priority values');
  sameSet(policies, ['immediate', 'next_breakpoint', 'batch'], 'server policy values');
});

// ---------- Windows client ----------

const winProtocol = 'clients/windows/internal/protocol/protocol.go';
const winSignalFields = goJsonFields(winProtocol, 'Signal');
const winPayloadFields = goJsonFields(winProtocol, 'SignalPayload');
const winAckFields = goJsonFields(winProtocol, 'AckRequest');

check('Windows signal request matches server DTO', () => {
  sameSet(winSignalFields, serverSignalFields, 'Windows Signal fields');
  sameSet(winPayloadFields, serverCoreSignalFields, 'Windows SignalPayload fields');
});

check('Windows ack request matches server DTO', () => {
  sameSet(winAckFields, serverAckFields, 'Windows AckRequest fields');
});

check('Windows enum values match server', () => {
  const src = read(winProtocol);
  const winPriorities = [];
  for (const name of ['PriorityUrgent', 'PriorityHigh', 'PriorityNormal', 'PriorityLow']) {
    winPriorities.push(goConstString(src, name));
  }
  sameSet(winPriorities, priorities, 'Windows priority values');

  const winAckStates = [];
  for (const name of ['AckStateDelivered', 'AckStateRead', 'AckStateDismissed', 'AckStateFailed']) {
    winAckStates.push(goConstString(src, name));
  }
  sameSet(winAckStates, ackStates, 'Windows ack state values');

  assert(goConstString(src, 'PlatformWindows') === 'windows', 'Windows platform must serialize as windows');
});

check('Windows notification response fields match server DTO', () => {
  const winNotificationFields = goJsonFields(winProtocol, 'Notification');
  subset(winNotificationFields, serverNotificationDTOFields, 'Windows notification response fields');

  const src = read(winProtocol);
  for (const field of ['notifications', 'nextPollAfterSeconds']) {
    assert(src.includes(`json:"${field}"`), `Windows pending decoder missing ${field}`);
    assert(serverPullResponseFields.includes(field), `server pullResponse missing ${field}`);
  }
});

// ---------- Android client ----------

const androidSignals = 'clients/android/core/src/main/kotlin/com/attentiongateway/core/model/SignalModels.kt';
const androidNotifications = 'clients/android/core/src/main/kotlin/com/attentiongateway/core/model/NotificationModels.kt';
const androidCategoriesFile = 'clients/android/core/src/main/kotlin/com/attentiongateway/core/model/AppCategory.kt';

check('Android signal request matches server DTO', () => {
  const raw = kotlinConstructorFields(androidSignals, 'RawSignal');
  sameSet(raw, serverSignalFields, 'Android RawSignal fields');

  const payload = kotlinConstructorFields(androidSignals, 'SignalPayload');
  containsAll(payload, serverCoreSignalFields, 'Android SignalPayload fields');
  subset(serverCoreSignalFields, payload, 'server core signal fields');
});

check('Android ack request uses server field names', () => {
  const src = stripKotlinComments(read(androidNotifications));
  const ackClass = src.match(/data class NotificationAck\(([\s\S]*?)\)\s*\{/);
  assert(ackClass, 'Android missing NotificationAck constructor');
  const compact = ackClass[1].replace(/\s+/g, ' ');
  assert(compact.includes('@SerialName("state") @JsonNames("action") val action: AckAction'),
    'Android NotificationAck.action must serialize as state');
  const fields = kotlinConstructorFields(androidNotifications, 'NotificationAck');
  assert(fields.includes('error'), 'Android NotificationAck missing error field');
  assert(fields.includes('action'), 'Android NotificationAck missing action property');
  const platform = kotlinConst(androidSignals, 'PLATFORM_ANDROID');
  assert(platform === 'android', `Android platform serializes as ${platform}, want android`);
});

check('Android enum values match server', () => {
  sameSet(kotlinEnumSerials(androidNotifications, 'AckAction'), ackStates, 'Android ack action values');
  sameSet(kotlinEnumSerials(androidNotifications, 'NotificationPriority'), priorities, 'Android priority values');
  sameSet(kotlinEnumSerials(androidCategoriesFile, 'AppCategory'), categories, 'Android app category values');
});

check('Android notification response fields match server DTO', () => {
  const fields = kotlinConstructorFields(androidNotifications, 'PendingNotification');
  subset(fields, serverNotificationDTOFields, 'Android pending notification response fields');

  const parser = read('clients/android/core/src/main/kotlin/com/attentiongateway/core/api/AgwProtocol.kt');
  assert(parser.includes('"notifications"'), 'Android pending parser missing notifications wrapper key');
  assert(serverPullResponseFields.includes('notifications'), 'server pullResponse missing notifications');
});

check('Android self-use artifact keeps fixed debug signature contract', () => {
  const gradle = read('clients/android/app/build.gradle.kts');
  for (const needle of ['selfuse-debug.keystore', 'androiddebugkey', 'signingConfig = signingConfigs.getByName("selfuseDebug")']) {
    assert(gradle.includes(needle), `Android Gradle signing config missing ${needle}`);
  }
  assert(fs.existsSync(path.join(root, 'clients/android/keystore/selfuse-debug.keystore')), 'fixed debug keystore missing');
  assert(read('clients/android/keystore/README.md').includes('不是发布签名'), 'keystore README must state this is not a release signature');

  const build = read('scripts/build-android-release.sh');
  for (const needle of ['versionCode', 'versionName', 'assembleDebug', 'sha256sum', 'apksigner']) {
    assert(build.includes(needle), `build-android-release.sh missing ${needle}`);
  }
  const ci = read('.github/workflows/ci.yml');
  assert(ci.includes('android-release:'), 'CI missing android-release artifact job');
  assert(ci.includes('android-selfuse-apk'), 'CI missing android-selfuse-apk artifact upload');

  const overwrite = read('scripts/test-android-selfuse-overwrite.sh');
  for (const needle of ['firstInstallTime', 'agw_delivered.xml', 'install -r', 'emulator-only']) {
    assert(overwrite.includes(needle), `overwrite install test missing ${needle}`);
  }
});

// ---------- WebUI ----------

check('WebUI request bodies use server field names', () => {
  const app = read('server/internal/webui/assets/app.js');
  subset(jsRequestBodyKeys(app, "api('/api/v1/focus'"), serverFocusFields, 'WebUI focus request');
  subset(jsRequestBodyKeys(app, "api('/api/v1/notifications',"), serverCreateNotificationFields, 'WebUI create notification request');
  assert(app.includes('durationSeconds: minutes * 60'), 'WebUI focus must send durationSeconds, not minutes');
  assert(!app.includes('deviceId=webui'), 'WebUI must not claim notifications using deviceId=webui');
  assert(!app.includes('/api/v1/notifications/pending'), 'WebUI must not call the claiming pending endpoint');
});

check('WebUI response field consumption matches server response bodies', () => {
  const app = read('server/internal/webui/assets/app.js');

  const breakpointHandler = extractGoFunction('server/internal/api/handlers_status.go', 'handleBreakpoint');
  for (const field of ['status', 'window', 'nextPollAfterSeconds', 'serverTime']) {
    assert(breakpointHandler.includes(`"${field}"`), `breakpoint response missing ${field}`);
  }
  assert(app.includes('pull.window'), 'WebUI must read breakpoint response field window');
  assert(app.includes('pull.nextPollAfterSeconds'), 'WebUI must read breakpoint response field nextPollAfterSeconds');

  for (const field of ['state', 'interruptibility', 'confidence', 'estimatedFreeAt', 'reasons', 'source', 'computedAt']) {
    assert(presenceUserStatusFields.includes(field), `status response missing embedded ${field}`);
  }
  assert(app.includes('st.computedAt'), 'WebUI must read status response field computedAt');
  assert(app.includes('st.estimatedFreeAt'), 'WebUI must read status response field estimatedFreeAt');

  const listNotifications = extractGoFunction('server/internal/api/handlers_notifications.go', 'handleListNotifications');
  assert(listNotifications.includes('"notifications": out'), 'notification list response missing notifications');
  assert(listNotifications.includes('"count": len(out)'), 'notification list response missing count');
  assert(app.includes('notes.notifications'), 'WebUI must read notification list response field notifications');

  const stateHandler = extractGoFunction('server/internal/api/handlers_control.go', 'handleGetState');
  assert(stateHandler.includes('"active":') && stateHandler.includes('"explicitState":'),
    'state response must expose active plus explicitState');
  assert(/resp\.active\s*===\s*true\s*&&\s*resp\.explicitState\s*\?\s*resp\.explicitState\s*:\s*null/.test(app),
    'WebUI must read explicit state from explicitState when active is true');

  const focusHandler = extractGoFunction('server/internal/api/handlers_control.go', 'handleGetFocus');
  for (const field of ['active', 'timers', 'serverTime']) {
    assert(focusHandler.includes(`"${field}"`), `focus response missing ${field}`);
  }
  assert(app.includes('resp.active'), 'WebUI must read focus response field active');

  const devicesHandler = extractGoFunction('server/internal/api/handlers_status.go', 'handleDevices');
  assert(devicesHandler.includes('"devices": out'), 'devices response missing devices');
  assert(app.includes('devs.devices'), 'WebUI must read devices response field devices');

  const agentsHandler = extractGoFunction('server/internal/api/handlers_control.go', 'handleListAgents');
  assert(agentsHandler.includes('"agents": out'), 'agents response missing agents');
  assert(app.includes('agents.agents'), 'WebUI must read agents response field agents');
});

check('REST query parameters match client usage', () => {
  const pendingHandler = extractGoFunction('server/internal/api/handlers_notifications.go', 'handlePending');
  assert(pendingHandler.includes('Query().Get("deviceId")'), 'pending endpoint must read deviceId query parameter');
  assert(pendingHandler.includes('queryInt(r, "limit", 20, 100)'), 'pending endpoint must keep limit default/range 20/100');

  const windowsClient = read('clients/windows/internal/api/client.go');
  assert(windowsClient.includes('url.Values{"deviceId": []string{deviceID}}'),
    'Windows pending request must use deviceId query parameter');
  assert(windowsClient.includes('"/api/v1/notifications/pending"'), 'Windows pending path changed');

  const androidPaths = read('clients/android/core/src/main/kotlin/com/attentiongateway/core/api/ApiPaths.kt');
  assert(androidPaths.includes('"/api/v1/notifications/pending?deviceId="'),
    'Android pending request must use deviceId query parameter');
  assert(androidPaths.includes('limit.coerceIn(1, 100)'), 'Android pending limit must stay within server range');

  const listHandler = extractGoFunction('server/internal/api/handlers_notifications.go', 'handleListNotifications');
  for (const param of ['state', 'priority', 'sourceAgent', 'limit']) {
    assert(listHandler.includes(`q.Get("${param}")`) || listHandler.includes(`queryInt(r, "${param}"`),
      `notification list endpoint must read ${param}`);
  }
  // 列表响应必须带 total（同筛选全量条数）：WebUI 靠 total > count 判断截断。
  // 没有它，超过 limit 的通知在界面上静默消失——这是真实修补过的缺口。
  assert(listHandler.includes('"total"'), 'notification list response must include total alongside count');
  const app = read('server/internal/webui/assets/app.js');
  assert(app.includes("'?state='") && app.includes('limit='), 'WebUI notification filters must use state/limit query parameters');
  assert(app.includes('notes.total'), 'WebUI must consume the total field for truncation detection');
  assert(app.includes('data-more'), 'WebUI must render a load-more entry when truncated');
  // server 硬上限必须随响应下发且前端必须消费——否则翻到上限后「加载更多」
  // 变成永远没反应的死按钮（实测过的真实缺陷，total=520 时复现）。
  assert(listHandler.includes('"maxLimit"'), 'notification list response must include maxLimit');
  assert(listHandler.includes('notificationListMaxLimit'), 'list cap must be a named constant, not a magic number');
  assert(app.includes('maxLimit'), 'WebUI must consume maxLimit to cap pagination');
  assert(app.includes('Math.min(notesLimit, notesMaxLimit)'), 'load-more growth must be clamped by the server cap');
  // 前端不得手抄 500：上限只能来自响应，否则 server 改上限时前端不知道。
  const paginationLines = app.split('\n').filter((l) => /notesLimit|data-more|maxLimit/.test(l));
  if (paginationLines.some((l) => /\b500\b/.test(l))) {
    throw new Error('pagination logic must not hardcode 500 — the cap comes from the server response');
  }

  // 正文排防护是内容正确性不是审美：white-space 默认 normal 会把 \n 折叠成
  // 空格，结构化正文在界面上被压成一团——用户看到的和发送者写的不是同一个东西。
  // 静态钉住，防止以后被人「清理 CSS」时静默回退（下一个人删了没有任何测试会红）。
  const css = read('server/internal/webui/assets/style.css');
  const bodyBlock = (css.match(/\.note__body\s*\{[^}]*\}/) || [''])[0];
  assert(bodyBlock.includes('white-space: pre-wrap'), '.note__body must preserve newlines with pre-wrap');
  assert(bodyBlock.includes('overflow-wrap'), '.note__body must wrap unbroken strings');
  // 长正文必须截断渲染（server 允许 20000 字符，全量进列表会让列表不可用）。
  assert(app.includes('NOTE_BODY_PREVIEW'), 'long note bodies must be truncated with an expand entry');
  assert(app.includes('data-body-full'), 'truncated bodies must keep the complete text expandable');
  // 切筛选重置分页是正确性要求：不重置会让新筛选首页跳过前 N 条。
  assert(/filterState = b\.dataset\.state[^;]*;\s*notesLimit = 50/.test(app),
    'filter switch must reset pagination state');
});

check('REST error envelope stays stable', () => {
  sameSet(goJsonFields('server/internal/api/server.go', 'errorBody'), ['error'], 'REST error body fields');
  sameSet(goJsonFields('server/internal/api/server.go', 'errorDetail'), ['code', 'message'], 'REST error detail fields');
  assert(read('server/internal/api/doc.go').includes('{"error": {"code": "invalid_argument", "message": "..."}}'),
    'REST error envelope documentation changed');
});

check('three clients share canonical gateway error semantics', () => {
  const canonical = ['bad_url', 'dns', 'connection_refused', 'timeout', 'unauthorized', 'tls', 'server', 'storage', 'network', 'contract'];
  const doc = read('docs/ERROR_COPY.md');
  const android = read('clients/android/core/src/main/kotlin/com/attentiongateway/core/api/GatewayError.kt');
  const windows = read('clients/windows/internal/api/errors.go');
  const webui = read('server/internal/webui/assets/errors.js');
  for (const kind of canonical) {
    assert(doc.includes('`' + kind + '`'), 'ERROR_COPY.md missing canonical kind ' + kind);
    assert(windows.includes('"' + kind + '"'), 'Windows error classifier missing kind ' + kind);
    assert(webui.includes("'" + kind + "'"), 'WebUI error classifier missing kind ' + kind);
  }
  for (const name of ['BAD_URL', 'DNS', 'CONNECTION_REFUSED', 'TIMEOUT', 'UNAUTHORIZED', 'TLS', 'SERVER', 'STORAGE', 'NETWORK', 'CONTRACT']) {
    assert(android.includes(name), 'Android GatewayErrorKind missing ' + name);
  }
  assert(read('server/internal/api/server.go').includes('"storage_unavailable"'), 'server must expose storage_unavailable for SQLite failures');
  assert(read('server/internal/webui/assets/app.js').includes('AgwErrors.classifyHttp'), 'WebUI app must use shared error classifier');
  assert(read('clients/android/app/src/main/java/com/attentiongateway/android/ui/MainActivity.kt').includes('GatewayErrorKind.DNS'),
    'Android UI must render classified DNS copy');
  assert(read('clients/windows/internal/settings/tester.go').includes('ClassifyError'), 'Windows tester must use classified network errors');
});

check('time fields use RFC3339 UTC end to end', () => {
  const storeSrc = read('server/internal/store/store.go');
  assert(storeSrc.includes('const timeLayout = "2006-01-02T15:04:05.000000Z07:00"'),
    'server store timeLayout changed; notification times may no longer be sortable fixed-width RFC3339');
  assert(storeSrc.includes('return t.UTC().Format(timeLayout)'), 'server store must serialize times in UTC');

  const winSrc = read(winProtocol);
  assert(winSrc.includes('ObservedAt: observedAt.UTC()'), 'Windows signals must be normalized to UTC before upload');
  assert(goJsonFields(winProtocol, 'Notification').includes('expiresAt'), 'Windows must parse notification expiresAt');

  const androidTime = read('clients/android/core/src/main/kotlin/com/attentiongateway/core/time/Rfc3339.kt');
  assert(androidTime.includes('Instant.ofEpochMilli'), 'Android RFC3339 writer must use UTC Instant');
  assert(androidTime.includes('OffsetDateTime.parse'), 'Android RFC3339 parser should tolerate offset-form RFC3339 input');
});

check('WebUI enum values and defaults match server', () => {
  const html = read('server/internal/webui/assets/index.html');
  sameSet(htmlSelectValues(html, 'tPriority'), priorities, 'WebUI priority options');
  sameSet(htmlSelectValues(html, 'tPolicy'), policies, 'WebUI policy options');
  assert(htmlSelectedValue(html, 'tPriority') === defaultPriority,
    `WebUI default priority is ${htmlSelectedValue(html, 'tPriority')}, server default is ${defaultPriority}`);
  assert(htmlSelectedValue(html, 'tPolicy') === defaultPolicy,
    `WebUI default policy is ${htmlSelectedValue(html, 'tPolicy')}, server default is ${defaultPolicy}`);

  const focusHandler = extractGoFunction('server/internal/api/handlers_control.go', 'handleStartFocus');
  assert(/duration = 25 \* 60/.test(focusHandler), 'server focus default changed from 25 minutes');
  assert(/btnFocus25'\)\.addEventListener\('click', \(\) => startFocus\(25\)\)/.test(read('server/internal/webui/assets/app.js')),
    'WebUI 25-minute focus button must match server default unit');
});

console.log(`contract checks: ${passed} passed, ${failures.length} failed`);
if (failures.length) {
  process.exitCode = 1;
}
