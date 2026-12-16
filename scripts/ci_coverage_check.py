#!/usr/bin/env python3
"""ci-coverage-check: verify CI actually runs the checks we think it runs.

Two directions, both required:
  1. every entry in REQUIRED_CHECKS must appear in some `run:` step of
     .github/workflows/ci.yml — a check that was renamed, commented out, or
     dropped silently must be caught here, not discovered after the fact;
  2. every `scripts/<file>` referenced by any `run:` step must exist in the
     repo — a reference to a missing file fails in CI with a confusing error
     (or worse, is skipped silently inside a shell conditional).

Self-test (`--self-test`): feeds mutated workflow copies to the checker —
one with a required step deleted, one referencing a nonexistent script — and
requires each to fail with output pointing at the right area. Each mutation
asserts it actually changed the input (mutation that silently no-ops fails
the self-test itself, not the target). The unmodified copy must pass,
otherwise a red mutation result could come from a broken harness.

Honest scope: this verifies presence and reference integrity of `run:` steps.
It does NOT verify that a step's command actually tests what its name claims,
nor steps expressed as composite shell scripts beyond scanning their text.
"""
import re
import sys
import tempfile
from pathlib import Path

from pyconsole import harden_stdio

harden_stdio()

ROOT = Path(__file__).resolve().parent.parent
CI_YML = ROOT / '.github' / 'workflows' / 'ci.yml'

# (name, substring required in some run step, repo file that must exist)
REQUIRED_CHECKS = [
    ('server full-chain verification', 'verify-server.sh', 'scripts/verify-server.sh'),
    ('agent onboarding verification', 'mcp-agent-onboarding.sh', 'scripts/mcp-agent-onboarding.sh'),
    ('cross-client contract check', 'node scripts/check-contract.js', 'scripts/check-contract.js'),
    ('contract checker negative-control self-test', 'node scripts/check-contract-selftest.js', 'scripts/check-contract-selftest.js'),
    ('assertion audit scan', 'node scripts/assertion-audit.js', 'scripts/assertion-audit.js'),
    ('assertion audit fixture self-test', 'assertion-audit.js --self-test', 'scripts/assertion-audit.js'),
    ('reading-order logic negative-control tests', 'python3 scripts/test_reading_order_logic.py', 'scripts/test_reading_order_logic.py'),
    ('Windows console encoding guard tests', 'python3 scripts/test_pyconsole.py', 'scripts/test_pyconsole.py'),
    ('pyconsole coverage of Chinese-printing scripts', 'python3 scripts/check_pyconsole_coverage.py', 'scripts/check_pyconsole_coverage.py'),
    ('webui asset validation', 'node scripts/check-webui.js', 'scripts/check-webui.js'),
    ('webui enum label rendering', 'node scripts/test-webui-enum-labels.js', 'scripts/test-webui-enum-labels.js'),
    ('webui pagination negative control', 'node scripts/test-webui-pagination.js', 'scripts/test-webui-pagination.js'),
    ('webui note body negative control', 'node scripts/test-webui-note-body.js', 'scripts/test-webui-note-body.js'),
    ('windows release packaging validation', 'build-windows-release.ps1', 'scripts/build-windows-release.ps1'),
    ('CI coverage check itself', 'python3 scripts/ci_coverage_check.py', 'scripts/ci_coverage_check.py'),
    ('CI coverage check self-test', 'ci_coverage_check.py --self-test', 'scripts/ci_coverage_check.py'),
    # windows-native job: `python ` without the 3 is NOT a substring of the
    # ubuntu `python3 ` lines, so these needles pin the windows steps uniquely
    ('pyconsole tests on windows-native runner', 'python scripts/test_pyconsole.py', 'scripts/test_pyconsole.py'),
    ('pyconsole coverage on windows-native runner', 'python scripts/check_pyconsole_coverage.py', 'scripts/check_pyconsole_coverage.py'),
    ('manual verification lint on windows-native runner', 'python scripts/test_manual_verification_lint.py', 'scripts/test_manual_verification_lint.py'),
]


def extract_run_commands(yml_text):
    """Collect the text of every run: step (single-line and block scalar)."""
    commands = []
    lines = yml_text.split('\n')
    i = 0
    while i < len(lines):
        line = lines[i]
        m = re.match(r'^(\s*)-?\s*run:\s*(.*)$', line)
        if m:
            indent, rest = len(m.group(1)), m.group(2)
            if rest and rest not in ('|', '>', '|-', '>-'):
                commands.append(rest)
            elif rest.startswith('|') or rest.startswith('>'):
                block = []
                i += 1
                while i < len(lines):
                    bl = lines[i]
                    if bl.strip() and len(bl) - len(bl.lstrip()) <= indent:
                        i -= 1
                        break
                    block.append(bl)
                    i += 1
                commands.append('\n'.join(block))
        i += 1
    return commands


def check(yml_text, repo_root):
    """Return list of failure strings; empty means pass."""
    failures = []
    commands = extract_run_commands(yml_text)
    blob = '\n'.join(commands)

    EXACT = {'node scripts/assertion-audit.js', 'python3 scripts/ci_coverage_check.py'}
    for name, needle, script in REQUIRED_CHECKS:
        if needle in EXACT:
            # must exist as a complete run command, not as a substring of a
            # longer one (e.g. the plain scan hidden inside the --self-test
            # step would otherwise fake presence)
            found = any(re.search(re.escape(needle) + r'\s*$', c.strip(), re.M) for c in commands)
        else:
            found = needle in blob
        if not found:
            failures.append(f'required check missing from CI: {name} (looked for {needle!r})')
        if not (repo_root / script).exists():
            failures.append(f'required check script does not exist: {script} (for {name})')

    for m in re.finditer(r'scripts/[\w.\-]+', blob):
        ref = m.group(0)
        # skip references inside comments
        if not (repo_root / ref).exists():
            failures.append(f'CI references missing file: {ref}')

    return failures


def report_failures(failures):
    for f in failures:
        print(f'FAIL {f}')


def self_test():
    original = CI_YML.read_text(encoding='utf-8')
    results = []

    def report(name, ok, detail=''):
        results.append(ok)
        print(f'{"PASS" if ok else "FAIL"} {name}' + (f' - {detail}' if detail and not ok else ''))

    baseline = check(original, ROOT)
    report('baseline unmodified workflow passes (harness is sound)', not baseline, '; '.join(baseline[:2]))

    # mutation 1: delete the contract self-test step
    mut1 = original.replace('run: node scripts/check-contract-selftest.js', 'run: echo mutated-out')
    if mut1 == original:
        report('mutation: deleting a required step is detected', False, 'mutation did not change the input; the self-test itself is broken')
    else:
        fails = check(mut1, ROOT)
        report('mutation: deleting a required step is detected',
               any('contract checker negative-control self-test' in f for f in fails),
               '; '.join(fails[:2]))

    # mutation 2: point a step at a nonexistent script
    mut2 = original.replace('scripts/check-webui.js', 'scripts/check-webui-does-not-exist.js')
    if mut2 == original:
        report('mutation: referencing a missing file is detected', False, 'mutation did not change the input; the self-test itself is broken')
    else:
        fails = check(mut2, ROOT)
        report('mutation: referencing a missing file is detected',
               any('check-webui-does-not-exist.js' in f for f in fails),
               '; '.join(fails[:2]))

    # mutation 3: drop the reading-order step line entirely
    mut3 = '\n'.join(l for l in original.split('\n') if 'test_reading_order_logic' not in l or 'run:' not in l)
    if mut3 == original:
        report('mutation: dropping the reading-order step is detected', False, 'mutation did not change the input; the self-test itself is broken')
    else:
        fails = check(mut3, ROOT)
        report('mutation: dropping the reading-order step is detected',
               any('reading-order' in f for f in fails),
               '; '.join(fails[:2]))

    # mutation 4: delete only the plain scan steps while the --self-test
    # steps remain — the longer command must not fake the shorter one's presence
    mut4 = original.replace('run: node scripts/assertion-audit.js\n', '', 1).replace('run: python3 scripts/ci_coverage_check.py\n', '', 1)
    if mut4 == original:
        report('mutation: scan step hidden inside self-test step is detected', False, 'mutation did not change the input; the self-test itself is broken')
    else:
        fails = check(mut4, ROOT)
        report('mutation: scan step hidden inside self-test step is detected',
               any('assertion audit scan' in f for f in fails) and any('CI coverage check itself' in f for f in fails),
               '; '.join(fails[:2]))

    passed = sum(1 for r in results if r)
    print(f'\nci-coverage self-test: {passed}/{len(results)} PASS')
    return 0 if all(results) else 1


def main():
    if '--self-test' in sys.argv:
        return self_test()
    failures = check(CI_YML.read_text(encoding='utf-8'), ROOT)
    if failures:
        report_failures(failures)
        print(f'\nci-coverage: {len(failures)} FAIL')
        return 1
    print(f'ci-coverage: all {len(REQUIRED_CHECKS)} required checks present in CI, all referenced scripts exist')
    print('scope reminder: presence of a run step, not what the step actually tests — see header docstring')
    return 0


if __name__ == '__main__':
    sys.exit(main())
