#!/usr/bin/env node
// Negative-control harness for check-contract.js.
//
// Method (see docs/NEGATIVE_CONTROL.md): before trusting the contract
// checker's green, prove it goes red when the contracts are actually broken.
// This harness materializes a clean git worktree of HEAD, applies one
// deliberate mutation at a time, and requires the checker to fail each time
// with output that points at the right area. It also verifies the baseline
// unmutated copy passes, so a red mutation result cannot be caused by a
// broken harness.
//
// What this proves: for the mutated surface (server DTO fields, Android
// participation predicate, WebUI error enums, file deletion), the checker is
// fail-closed — mutations and even missing files cannot pass silently.
// What it does NOT prove: mutations in shapes not covered here (e.g. renamed
// symbols that keep the same literal shape, or behavior drift invisible to
// static checks) — those remain the known limits of static contract checks.
'use strict';

const fs = require('fs');
const os = require('os');
const path = require('path');
const { execFileSync } = require('child_process');

const root = path.resolve(__dirname, '..');
const results = [];
let failed = false;

function report(name, pass, detail = '') {
  results.push({ name, pass });
  if (!pass) failed = true;
  console.log(`${pass ? 'PASS' : 'FAIL'} ${name}${detail ? ` - ${detail}` : ''}`);
}

function run(cmd, args, opts = {}) {
  return execFileSync(cmd, args, { encoding: 'utf8', cwd: root, ...opts });
}

function runChecker(cwd) {
  try {
    const out = execFileSync('node', [path.join(cwd, 'scripts', 'check-contract.js')], {
      encoding: 'utf8',
      cwd,
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    return { code: 0, out };
  } catch (err) {
    return {
      code: typeof err.status === 'number' ? err.status : 1,
      out: `${err.stdout || ''}\n${err.stderr || ''}`,
    };
  }
}

const mutations = [
  {
    name: 'server DTO field rename is detected',
    file: 'server/internal/api/dto.go',
    apply: (src) => src.replace('json:"lastObservedAt"', 'json:"last_observed_at"'),
    expect: /device/i,
  },
  {
    name: 'Android participation predicate inversion is detected',
    file: 'clients/android/core/src/main/kotlin/com/attentiongateway/core/api/PresenceContributionDisplay.kt',
    apply: (src) => src.replace('weight > 0.0', 'weight >= 0.0'),
    expect: /weight|participat|contribution/i,
  },
  {
    name: 'WebUI error enum removal is detected',
    file: 'server/internal/webui/assets/errors.js',
    apply: (src) => src.replace("'connection_refused', ", ''),
    expect: /connection_refused|error/i,
  },
  {
    name: 'deleting a checked file fails closed',
    file: 'clients/windows/internal/api/errors.go',
    apply: null, // delete
    expect: /.*/,
  },
];

let worktree = null;
try {
  worktree = fs.mkdtempSync(path.join(os.tmpdir(), 'agw-contract-selftest-'));
  run('git', ['worktree', 'add', '--detach', worktree, 'HEAD']);

  // Test the working-tree checker, not the HEAD copy: the point is to prove
  // the script as it exists in this branch is fail-closed.
  fs.copyFileSync(path.join(root, 'scripts', 'check-contract.js'), path.join(worktree, 'scripts', 'check-contract.js'));

  const baseline = runChecker(worktree);
  report('baseline unmutated copy passes (harness is sound)', baseline.code === 0,
    baseline.code === 0 ? '' : baseline.out.split('\n').slice(-3).join(' | '));

  for (const m of mutations) {
    const target = path.join(worktree, m.file);
    if (m.apply === null) {
      fs.rmSync(target);
    } else {
      const src = fs.readFileSync(target, 'utf8');
      const mutated = m.apply(src);
      if (mutated === src) {
        report(m.name, false, 'mutation did not change the file; the self-test itself is broken');
        continue;
      }
      fs.writeFileSync(target, mutated);
    }
    const res = runChecker(worktree);
    const detected = res.code !== 0 && m.expect.test(res.out);
    report(m.name, detected, detected ? '' : `exit=${res.code} out=${res.out.split('\n').slice(-4).join(' | ').slice(0, 300)}`);
    // restore for the next mutation
    run('git', ['checkout', '--', m.file], { cwd: worktree });
  }
} finally {
  if (worktree) {
    try { run('git', ['worktree', 'remove', '--force', worktree]); } catch { /* best effort */ }
    try { fs.rmSync(worktree, { recursive: true, force: true }); } catch { /* best effort */ }
  }
}

console.log(`\ncontract self-test: ${results.filter((r) => r.pass).length}/${results.length} PASS`);
process.exitCode = failed ? 1 : 0;
