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
//       that the failure object necessarily fails — generalized from the PR #26
//       pattern in two tiers: (a) owner-liveness (`$_.Owner*(Alive|Responding)`,
//       `OwnerWindowAlive`): a leftover object's owner is dead by definition, so
//       any absence assertion downstream is vacuous; (b) direct-liveness
//       (`.IsAlive`/`.Responding`): flagged only in removal-ish context, because
//       elsewhere the failure object is usually the LIVE thing and the assertion
//       is sound. Covers inline and variable-assignment dataflow forms, and the
//       `.Count -eq 0` / `.Count -lt 1` / `-eq $null` / `-not $x` shapes.
//       Deliberately NOT covered as vacuous: `HasExited`-based process filters —
//       in process-exit assertions the failure object is a running process which
//       passes the filter, so those assertions can fail and are sound.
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
  // Vacuous absence assertions: the filter uses a liveness property that the
  // failure object necessarily fails, so the absence assertion can never see it.
  //
  // Two precision tiers, both requiring an absence assertion shape downstream:
  //  - owner-liveness `$_.Owner*(Alive|Responding)` / OwnerWindowAlive: a
  //    leftover/dead object's owner window is dead BY DEFINITION of "leftover"
  //    — vacuous regardless of assertion naming. Generalized PR #26 pattern.
  //  - direct-liveness `.IsAlive` / `.Responding` on the subject itself:
  //    flagged only when the assertion context is removal-ish, because for
  //    non-cleanup assertions the failure object is usually the LIVE thing
  //    (e.g. a process that failed to exit) which passes the filter — not
  //    vacuous, must not be flagged.
  //
  // `HasExited -eq $false` / `-not $_.HasExited` are deliberately NOT treated
  // as vacuous filters: in process-exit assertions the failure object is a
  // running process, which passes the filter, so the assertion can fail.
  //
  // Dataflow: covers both inline use and the variable-assignment form
  // `$x = @(... | Where-Object ...)`, later asserted as `$x.Count -eq 0`,
  // `$x -eq $null`, or `-not $x` anywhere in the file.
  const findings = [];
  const lines = src.split('\n');
  const OWNER_LIVE = /\$_[\w.]*Owner\w*(?:Alive|Responding)|\$_[\w.]*OwnerWindowAlive/;
  const DIRECT_LIVE = /\$_[\w.]*(?:IsAlive|Responding)\b|\$_[\w.]*OwnerWindowAlive/;
  const ABSENCE_COUNT = /\.Count\s*-eq\s*0|\.Count\s*-lt\s*1|-eq\s*\$null/;

  function absenceContext(hitLine) {
    return lines.slice(Math.max(0, hitLine - 8), hitLine + 8).join('\n');
  }

  function pushFinding(line, text, tier) {
    findings.push({
      line,
      text: text.trim(),
      why: tier === 'owner'
        ? "absence assertion filtered by owner-liveness: a leftover object's owner window is dead by definition, so the filter can never pass the failure object (generalized PR #26 pattern)"
        : 'absence assertion in removal-ish context filtered by subject liveness: dead leftovers necessarily fail this filter',
    });
  }

  function classifyFilter(filterText) {
    if (OWNER_LIVE.test(filterText)) return 'owner';
    if (DIRECT_LIVE.test(filterText)) return 'direct';
    return null;
  }

  // pass 1: single-line filters and assignments. A `$var =` opener owns the
  // next few lines, so multi-line `@( ... | Where-Object ... )` forms stitch
  // into the variable.
  const filters = []; // {line, tier, text}
  const tainted = new Map(); // var -> {line, tier, text}
  lines.forEach((line, i) => {
    const re = /Where-Object\s*\{([^}]*)\}/g;
    let m;
    while ((m = re.exec(line))) {
      const tier = classifyFilter(m[1]);
      if (!tier) continue;
      filters.push({ line: i + 1, tier, text: line });
    }
    const open = line.match(/^\s*\$(\w+)\s*=/);
    if (open && !tainted.has(open[1])) {
      const block = lines.slice(i, Math.min(lines.length, i + 12)).join('\n');
      const wm = block.match(/Where-Object\s*\{([^}]*)\}/);
      if (wm) {
        const tier = classifyFilter(wm[1]);
        if (tier) tainted.set(open[1], { line: i + 1, tier, text: line });
      }
    }
  });

  const reported = new Set();

  // pass 2a: inline form — filter and absence assertion within a small window
  for (const f of filters) {
    const ctx = absenceContext(f.line);
    // a bare comparison is not an assertion: the absence shape must sit on an
    // assertion-verb line (or its immediate continuation), otherwise
    // polling-loop conditions (`while (... $x.Count -eq 0)`) false-positive
    const ctxLines = ctx.split('\n');
    let asserted = false;
    for (let k = 0; k < ctxLines.length; k++) {
      if (/Add-Result|assert|throw/i.test(ctxLines[k])) {
        const pair = ctxLines[k] + '\n' + (ctxLines[k + 1] || '');
        if (ABSENCE_COUNT.test(pair)) { asserted = true; break; }
      }
    }
    if (!asserted) continue;
    const removalish = ABSENCE_HINTS.test(ctx);
    if (f.tier === 'owner' || (f.tier === 'direct' && removalish)) {
      const key = `r1:${f.line}`;
      if (!reported.has(key)) { reported.add(key); pushFinding(f.line, f.text, f.tier); }
    }
  }

  // pass 2b: dataflow form — tainted variable asserted empty anywhere later
  for (const [varName, info] of tainted) {
    const useRe = new RegExp('\\$' + varName + '\\b');
    const absenceRe = new RegExp(
      '\\$' + varName + '\\s*\\.Count\\s*-eq\\s*0|' +
      '\\$' + varName + '\\s*\\.Count\\s*-lt\\s*1|' +
      '\\$' + varName + '\\s*-eq\\s*\\$null|' +
      '-not\\s*\\$' + varName + '\\b'
    );
    lines.forEach((line, i) => {
      if (i + 1 <= info.line) return;
      if (!useRe.test(line) || !absenceRe.test(line)) return;
      // the absence usage must be an actual assertion, not a polling-loop
      // condition waiting for presence (real FP encountered in
      // windows-tray-lifecycle.ps1: `while (... -and $icons.Count -eq 0)` is a
      // wait loop, and the variable is reassigned inside the loop body)
      if (!/Add-Result|assert|throw/i.test(line)) return;
      const ctx = absenceContext(i + 1);
      const removalish = ABSENCE_HINTS.test(ctx);
      if (info.tier === 'owner' || (info.tier === 'direct' && removalish)) {
        const key = `r1:${info.line}`;
        if (!reported.has(key)) { reported.add(key); pushFinding(info.line, info.text, info.tier); }
      }
    });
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
      mustContain: ['OwnerWindowAlive', 'Where-Object'],
      src: `$remaining = @(Parse-TrayButtons | Where-Object { $_.Attention -and $_.OwnerPid -eq $proc.Id -and $_.OwnerWindowAlive })
Add-Result 'tray icons are removed after process exit' ($remaining.Count -eq 0)`,
      expectRules: ['R1-liveness-filtered-absence'],
    },
    {
      name: 'R1 negative fixture: fixed hwnd:uid key matching is NOT flagged',
      mustContain: ['Where-Object', 'Hwnd'],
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
      name: 'R1 dataflow fixture: variable-assignment form with distant assertion is flagged',
      src: `$remaining = @(Parse-TrayButtons | Where-Object { $_.Attention -and $_.OwnerWindowAlive })
Start-Sleep -Seconds 2
$proc.WaitForExit()
Add-Result 'tray icons are removed after process exit' ($remaining.Count -eq 0)`,
      expectRules: ['R1-liveness-filtered-absence'],
    },
    {
      name: 'R1 dataflow fixture: -eq $null assertion shape is flagged',
      src: `$leftover = @(Get-TrayIcons | Where-Object { $_.OwnerWindowAlive })
Add-Result 'dead icons are cleaned after exit' ($leftover -eq $null)`,
      expectRules: ['R1-liveness-filtered-absence'],
    },
    {
      name: 'R1 fixture: direct .Responding filter in removal-ish absence is flagged',
      src: `$dead = @(Get-Windows | Where-Object { $_.Responding })
Add-Result 'windows are cleaned after exit' ($dead.Count -eq 0)`,
      expectRules: ['R1-liveness-filtered-absence'],
    },
    {
      name: 'R1 negative fixture: process-exit assertion with HasExited filter is NOT vacuous and not flagged',
      mustContain: ['HasExited', 'Where-Object'],
      src: `$stillRunning = @(Get-Process agw-agent -ErrorAction SilentlyContinue | Where-Object { -not $_.HasExited })
Add-Result 'tray menu Quit exits the process' ($stillRunning.Count -eq 0)`,
      expectRules: [],
    },
    {
      name: 'R1 negative fixture: dataflow presence detection with liveness filter is NOT flagged',
      src: `$live = @(Parse-TrayButtons | Where-Object { $_.Attention -and $_.OwnerWindowAlive })
Add-Result 'notification area contains live status tray icon' ($live.Count -ge 1)`,
      expectRules: [],
    },
    {
      name: 'R1 negative fixture: direct liveness in non-removal absence (duplicate-instance check) is NOT flagged',
      src: `$extra = @(Get-Process agw-agent -ErrorAction SilentlyContinue | Where-Object { $_.Responding })
Add-Result 'no duplicate agent instances' ($extra.Count -eq 0)`,
      expectRules: [],
    },
    {
      name: 'R1 fixture: owner-liveness variant is flagged even without removal-ish wording',
      src: `$leftover = @(Get-TrayIcons | Where-Object { $_.OwnerWindowResponding })
Add-Result 'notification area is quiet after exit' ($leftover.Count -eq 0)`,
      expectRules: ['R1-liveness-filtered-absence'],
    },
    {
      name: 'R1 dataflow fixture: -not $x assertion shape is flagged',
      src: `$dead = @(Get-TrayIcons | Where-Object { $_.OwnerWindowAlive })
Add-Result 'dead icons are removed after exit' (-not $dead)`,
      expectRules: ['R1-liveness-filtered-absence'],
    },
    {
      name: 'R1 negative fixture: polling-loop count condition is NOT an absence assertion (real FP regression)',
      mustContain: ['OwnerWindowAlive', 'Count -eq 0'],
      src: `function Get-LiveAgentIcons([int]$ProcId) {
    $icons = @(Parse-TrayButtons | Where-Object { $_.Attention -and $_.OwnerPid -eq $ProcId -and $_.OwnerWindowAlive })
    return $icons
}
$icons = @()
while ((Get-Date) -lt $deadline -and $icons.Count -eq 0) {
    $icons = @(Get-LiveAgentIcons $agent.Id)
    if ($icons.Count -eq 0) { Start-Sleep -Milliseconds 200 }
}
Add-Result 'running agent shows exactly one tray icon' ($icons.Count -eq 1)`,
      expectRules: [],
    },
    {
      name: 'R1 regression fixture: inline+dataflow double-hit is reported once, not twice',
      src: `$left = @(Get-Process | Where-Object { $_.Responding })
if ($left -eq $null) { Add-Result "stale leftovers removed" PASS }
Add-Result 'stale leftovers removed' ($left.Count -eq 0)`,
      expectRules: ['R1-liveness-filtered-absence'],
      maxCount: 1,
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
    // fixture integrity guard: a fixture whose key pattern drifted (typo,
    // accidental edit) must fail loudly here instead of silently testing
    // nothing — the same trap as a mutation that silently no-ops
    if (fx.mustContain) {
      let broken = null;
      for (const needle of fx.mustContain) {
        if (!fx.src.includes(needle)) { broken = needle; break; }
      }
      if (broken) {
        fail += 1;
        console.log(`FAIL ${fx.name} - fixture lost its key pattern ${JSON.stringify(broken)}; the fixture itself is broken`);
        continue;
      }
    }
    const findings = auditSource('fixture', fx.src);
    const got = findings.map((f) => f.rule);
    const missing = fx.expectRules.filter((r) => !got.includes(r));
    const extra = fx.expectRules.length === 0 ? got.filter((r) => r !== 'R3-empty-catch') : [];
    let ok = missing.length === 0 && extra.length === 0;
    if (ok && fx.maxCount != null) {
      const total = findings.filter((f) => fx.expectRules.includes(f.rule)).length;
      if (total > fx.maxCount) ok = false;
    }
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
