#!/usr/bin/env python3
"""manual_verification_lint.py 的负对照测试。

检验器抓不住坏数据就是装饰品。本测试对真实文档做定向变异，
断言 lint 必须变红且报错命中预期规则；未变异的真实文档必须干净。

运行：python3 scripts/test_manual_verification_lint.py（任意目录可跑，无需设备）
"""

import os
import subprocess
import sys
import tempfile

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DOC = os.path.join(REPO, "docs", "MANUAL_VERIFICATION.md")
LINT = os.path.join(REPO, "scripts", "manual_verification_lint.py")

failures = []


def run_lint(text: str) -> tuple[int, str]:
    with tempfile.NamedTemporaryFile("w", suffix=".md", delete=False, encoding="utf-8") as f:
        f.write(text)
        path = f.name
    try:
        proc = subprocess.run(
            [sys.executable, LINT, path], capture_output=True, text=True, timeout=60
        )
        return proc.returncode, proc.stdout
    finally:
        os.unlink(path)


def expect_failure(name: str, text: str, must_contain: str) -> None:
    code, out = run_lint(text)
    if code == 0:
        failures.append(f"{name}: lint PASSED on corrupted document (vacuous checker!)")
    elif must_contain not in out:
        failures.append(
            f"{name}: failed but with wrong diagnosis — expected {must_contain!r} in output, got: {out.strip()[:200]}"
        )
    else:
        print(f"PASS {name}")


def expect_pass(name: str, text: str) -> None:
    code, out = run_lint(text)
    if code != 0:
        failures.append(f"{name}: lint FAILED on healthy document: {out.strip()[:200]}")
    else:
        print(f"PASS {name}")


def mutate_remove_field(text: str) -> str:
    """删掉 #7 的「人工怎么验」字段行。"""
    marker = "**人工怎么验**：`clients/windows/ACCESSIBILITY.md` 第 1 节"
    idx = text.index(marker)
    line_end = text.index("\n", idx)
    return text[:idx] + text[line_end + 1:]


def mutate_evidence_free_conclusion(text: str) -> str:
    """把 #4 的「未验证」改写成无证据的结论词。"""
    target = "**最后验证记录**：未验证。\n\n### 5."
    assert target in text
    return text.replace(target, "**最后验证记录**：已人工验证，没有问题。\n\n### 5.", 1)


def mutate_stats(text: str) -> str:
    """把统计表 A 类计数改错。"""
    assert "| A 类：只能人工 | 6 |" in text
    return text.replace("| A 类：只能人工 | 6 |", "| A 类：只能人工 | 5 |", 1)


def main() -> int:
    real = open(DOC, encoding="utf-8").read()

    expect_pass("healthy document passes lint", real)
    expect_failure("missing required field is caught", mutate_remove_field(real), "missing field")
    expect_failure(
        "evidence-free conclusion is caught",
        mutate_evidence_free_conclusion(real),
        "without traceable evidence",
    )
    expect_failure("stats/body mismatch is caught", mutate_stats(real), "stats table says")

    # 日期本身也算最低限度证据（维护规则允许「明确的环境+日期」）——
    # 变异 2 的反面：有日期的结论不应误报。
    def mutate_conclusion_with_date(text: str) -> str:
        target = "**最后验证记录**：未验证。\n\n### 5."
        # 变异测试必须先断言注入真的发生了——否则测的是没变的文档（用户实测踩过的坑）。
        assert target in text
        return text.replace(
            target,
            "**最后验证记录**：2026-12-10 在 Pixel 6 / Android 14 上人工验证通过。\n\n### 5.",
            1,
        )

    expect_pass("conclusion WITH a date is not a false positive", mutate_conclusion_with_date(real))

    if failures:
        for f in failures:
            print(f"FAIL {f}")
        print(f"SUMMARY PASS=0 FAIL={len(failures)}")
        return 1
    print("SUMMARY PASS=5 FAIL=0")
    return 0


if __name__ == "__main__":
    sys.exit(main())
