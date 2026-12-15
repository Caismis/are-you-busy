#!/usr/bin/env node
// assertion-audit: static "physical exam" for the validation scripts.
//
// Scans scripts/*.ps1 for assertion patterns that are structurally incapable
// of failing — the class of bug that let the dead-tray-icon regression pass
// full green validation in PR #26 (filtering residual icons by
// OwnerWindowAlive, which is necessarily false for exactly the dead icons the
// assertion was supposed to catch).
//
// HONEST SCOPE — what this tool covers:
//   R1  absence-assertions whose filter includes a positive liveness property
//       (OwnerWindowAlive etc.) — the exact PR #26 pattern: a filter that is
//       necessarily false for the failure object makes `.Count -eq 0` vacuous.
//   R2  assertions nested inside `if (Test-Path ...)`-style preconditions
//       whose else branch does not fail — silently skipped when the file or
//       state never appears.
//   R3  `catch { $null }` / empty-catch swallows feeding assertion variables —
//       reported as warnings: legitimate in polling loops, but they also hide
//       permanent misconfiguration as "transient".
//
// What it does NOT cover (and must not be read as covering):
//   - semantically wrong assertions (right syntax, wrong meaning)
//   - assertions comparing against wrong constants or wrong states
//   - timing races, wrong endpoints, wrong scripts entirely
//   - PowerShell control flow beyond simple regex-visible shapes
// A clean run means "no known vacuous patterns", never "all assertions are
// meaningful". Human review remains the only full-coverage mechanism.
//
// Self-test: `--self-test` evaluates embedded fixtures — strings containing
// known-bad patterns must be flagged, the fixed patterns must not be. This is
// the tool's own negative control: a rule that cannot catch its fixture is
// reported as a self-test failure, not silently trusted.
'use strict';

const fs = require('fs');
const path = require('path');

const scriptsDir = path.resolve(__dirname);

const LIVENESS_PROPS = ['OwnerWindowAlive', 'Alive', 'IsRunning', 'Responding', 'HasExited -eq $false'];
const ABSENCE_HINTS = /residual|removed|cleaned|gone|no .*left|cleared|after exit|残留|清理|移除/i;

function lineNumbersOf(src, re) {
  const lines = src.split('\n');
  const hits = [];
  lines.forEach((line, i) => {
    if (re.test(line)) hits.push({ line: i + 1, text: line.trim() });
  });
  return hits;
}

function findR1(src) {
  // A Where-Object filter containing a positive liveness property that feeds
  // an absence assertion (Count -eq 0, -eq $null) or an Add-Result whose name
  // sounds like a removal/residual assertion.
  const findings = [];
  const lines = src.split('\n');
  const windowText = lines.map((l, i) => `${i + 1}: ${l}`).join('\n');
  const filterRe = /Where-Object\s*\{[^}]*(\$_[\w.]*(?:OwnerWindowAlive)[^}]*)\}/g;
  let m;
  while ((m = filterRe.exec(windowText))) {
    const startLine = windowText.slice(0, m.index).split('\n').length;
    // inspect the surrounding 12 lines for absence assertion shapes
    const context = lines.slice(Math.max(0, startLine - 8), startLine + 8).join('\n');
    const absenceShape = /\.Count\s*-eq\s+0|-eq\s+\$null|\.Count\s*-eq\s*\$?0\b/.test(context);
    const namedAbsence = /Add-Result\s+'[^']*'/m.test(context) && ABSENCE_HINTS.test(context);
    if (absenceShape || namedAbsence) {
      findings.push({
        line: startLine,
        text: lines[startLine - 1].trim(),
        why: 'absence assertion filtered by OwnerWindowAlive: the failure object (a dead icon/window) necessarily fails this filter, so the assertion can never see it',
      });
    }
  }
  return findings;
}

function findR2(src) {
  // Add-Result / assert inside `if (Test-Path ...)` without a failing else.
  const findings = [];
  const lines = src.split('\n');
  for (let i = 0; i < lines.length; i++) {
    if (/if\s*\(\s*Test-Path\b/.test(lines[i])) {
      // naive brace matching over following lines
      let depth = 0;
      let opened = false;
      let hasAssert = false;
      let hasElseFail = false;
      let end = i;
      for (let j = i; j < Math.min(lines.length, i + 60); j++) {
        const l = lines[j];
        for (const ch of l) {
          if (ch === '{') { depth++; opened = true; }
          if (ch === '}') depth--;
        }
        if (/Add-Result|assert|throw/.test(l) && j > i) hasAssert = true;
        if (/}\s*else\s*{/.test(l) && /Add-Result|throw|\$false/.test(lines.slice(j, j + 4).join('\n'))) hasElseFail = true;
        if (opened && depth === 0) { end = j; break; }
      }
      if (hasAssert && !hasElseFail) {
        findings.push({
          line: i + 1,
          text: lines[i].trim(),
          why: 'assertion gated by Test-Path with no failing else: if the file never appears the check is silently skipped, not failed',
        });
      }
      i = end;
    }
  }
  return findings;
}

function findR3(src) {
  const findings = [];
  for (const hit of lineNumbersOf(src, /catch\s*\{\s*(\$null\s*)?\}/)) {
    findings.push({
      line: hit.line,
      text: hit.text,
      why: 'empty catch swallow: legitimate in polling loops, but a permanent misconfiguration is indistinguishable from a transient error — verify this is inside a retry loop',
      warning: true,
    });
  }
  return findings;
}

function auditSource(name, src) {
  const findings = [];
  for (const f of findR1(src)) findings.push({ rule: 'R1-liveness-filtered-absence', ...f });
  for (const f of findR2(src)) findings.push({ rule: 'R2-testpath-gated-assertion', ...f });
  for (const f of findR3(src)) findings.push({ rule: 'R3-empty-catch', ...f });
  return findings.map((f) => ({ file: name, ...f }));
}

function selfTest() {
  const fixtures = [
    {
      name: 'R1 fixture: PR#26-era vacuous residual assertion is flagged',
      src: `$remaining = @(Parse-TrayButtons | Where-Object { $_.Attention -and $_.OwnerPid -eq $proc.Id -and $_.OwnerWindowAlive })
Add-Result 'tray icons are removed after process exit' ($remaining.Count -eq 0)`,
      expectRules: ['R1-liveness-filtered-absence'],
    },
    {
      name: 'R1 negative fixture: fixed hwnd:uid key matching is NOT flagged',
      src: `$remainingLive = @(Parse-TrayButtons | Where-Object { $_.Attention -and ($iconKeys -contains "$($_.Hwnd):$($_.IconUid)") })
Add-Result 'tray icons are removed after process exit' ($remainingLive.Count -eq 0)`,
      expectRules: [],
    },
    {
      name: 'R1 negative fixture: liveness filter for presence detection is NOT flagged',
      src: `$live = @(Parse-TrayButtons | Where-Object { $_.Attention -and $_.OwnerWindowAlive })
Add-Result 'notification area contains live status tray icon' ($live.Count -ge 1)`,
      expectRules: [],
    },
    {
      name: 'R2 fixture: Test-Path gated assertion without failing else is flagged',
      src: `if (Test-Path $cfgPath) {
    $cfg = Get-Content $cfgPath | ConvertFrom-Json
    Add-Result 'config has device id' ($cfg.deviceId -eq 'x')
}`,
      expectRules: ['R2-testpath-gated-assertion'],
    },
    {
      name: 'R3 fixture: empty catch is flagged as warning',
      src: `try { Invoke-WebRequest -Uri $u } catch { $null }`,
      expectRules: ['R3-empty-catch'],
    },
  ];
  let pass = 0;
  let fail = 0;
  for (const fx of fixtures) {
    const got = auditSource('fixture', fx.src).map((f) => f.rule);
    const missing = fx.expectRules.filter((r) => !got.includes(r));
    const extra = fx.expectRules.length === 0 ? got.filter((r) => r !== 'R3-empty-catch') : [];
    const ok = missing.length === 0 && extra.length === 0;
    if (ok) pass += 1; else fail += 1;
    console.log(`${ok ? 'PASS' : 'FAIL'} ${fx.name}${ok ? '' : ` - got rules: [${got.join(', ')}]`}`);
  }
  console.log(`\nassertion-audit self-test: ${pass}/${pass + fail} PASS`);
  process.exitCode = fail ? 1 : 0;
}

function scan() {
  const files = fs.readdirSync(scriptsDir).filter((f) => f.endsWith('.ps1')).sort();
  let findings = 0;
  let errors = 0;
  for (const f of files) {
    const src = fs.readFileSync(path.join(scriptsDir, f), 'utf8');
    for (const hit of auditSource(f, src)) {
      findings += 1;
      if (!hit.warning) errors += 1;
      const level = hit.warning ? 'WARN' : 'SUSPECT';
      console.log(`${level} ${hit.rule} ${hit.file}:${hit.line}`);
      console.log(`  code: ${hit.text}`);
      console.log(`  why:  ${hit.why}`);
    }
  }
  console.log(`\nscanned ${files.length} scripts: ${errors} suspect, ${findings - errors} warnings`);
  console.log('scope reminder: clean output means "no known vacuous patterns", not "all assertions meaningful" — see header comment');
  process.exitCode = errors ? 1 : 0;
}

if (process.argv.includes('--self-test')) {
  selfTest();
} else {
  scan();
}
