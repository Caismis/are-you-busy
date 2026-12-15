#!/usr/bin/env python3
"""manual_verification_lint.py 的负对照测试。

检验器抓不住坏数据就是装饰品。架构说明：**负对照变异作用于一份静态的
合成最小清单，不作用于真实文档**——若锚定真实文档内容（比如「#4 的
最后验证记录是未验证」），那么未来回填验证记录这个清单存在的意义本身
就会让 CI 变红，形成反向激励。真实文档只作阳性对照（必须干净）。

每个变异先断言注入真的发生，再断言 lint 变红且诊断命中——变异静默失败
时测的是没变的文档，会假绿（用户实测踩过的坑）。

运行：python3 scripts/test_manual_verification_lint.py（任意目录可跑，无需设备）
"""

import os
import sys
import tempfile

from pyconsole import harden_stdio, run_capture

harden_stdio()

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DOC = os.path.join(REPO, "docs", "MANUAL_VERIFICATION.md")
LINT = os.path.join(REPO, "scripts", "manual_verification_lint.py")

failures = []

# 合成最小清单：统计行与正文一致、字段齐全、记录诚实。所有变异从它出发。
SYNTHETIC = """# 人工 / 真机验证权威清单

## 统计

| 类别 | 数量 | 说明 |
|---|---|---|
| A 类：只能人工 | 1 | x |
| B 类：已部分自动化 | 1 | x |

### 1. 某项 A 类 — A 类

**为什么**：机器没有接口。

**人工怎么验**：照做某步骤。

**验不过的后果**：用户看到某坏事。

**最后验证记录**：未验证。

### 2. 某项 B 类 — B 类

**机器已证**：脚本 X 断言了某事。

**人工还剩**：只剩发音。

**人工怎么验**：照做某步骤。

**验不过的后果**：用户看到某坏事。

**最后验证记录**：未验证。
"""


def run_lint(text: str) -> tuple[int, str]:
    with tempfile.NamedTemporaryFile("w", suffix=".md", delete=False, encoding="utf-8") as f:
        f.write(text)
        path = f.name
    try:
        # run_capture 显式按 UTF-8 解码：lint 打印的是中文诊断，
        # Windows 的 cp1252/cp936 locale 下直接 text=True 会 UnicodeDecodeError。
        proc = run_capture([sys.executable, LINT, path], timeout=60)
        return proc.returncode, proc.stdout
    finally:
        os.unlink(path)


def mutate(text: str, old: str, new: str, label: str) -> str:
    if old not in text:
        raise AssertionError(f"mutation {label!r} did not apply — anchor text missing")
    return text.replace(old, new, 1)


def expect_failure(name: str, text: str, must_contain: str) -> None:
    code, out = run_lint(text)
    if code == 0:
        failures.append(f"{name}: lint PASSED on corrupted document (vacuous checker!)")
    elif must_contain not in out:
        failures.append(
            f"{name}: failed but with wrong diagnosis — expected {must_contain!r}, got: {out.strip()[:200]}"
        )
    else:
        print(f"PASS {name}")


def expect_pass(name: str, text: str) -> None:
    code, out = run_lint(text)
    if code != 0:
        failures.append(f"{name}: lint FAILED on healthy document: {out.strip()[:200]}")
    else:
        print(f"PASS {name}")


def main() -> int:
    # 阳性对照：真实文档必须干净
    real = open(DOC, encoding="utf-8").read()
    expect_pass("real document passes lint", real)
    expect_pass("synthetic fixture passes lint", SYNTHETIC)

    # 1. 缺字段被抓
    expect_failure(
        "missing required field is caught",
        mutate(SYNTHETIC, "**人工怎么验**：照做某步骤。\n\n**验不过的后果**：用户看到某坏事。\n\n**最后验证记录**：未验证。\n\n### 2.",
               "**验不过的后果**：用户看到某坏事。\n\n**最后验证记录**：未验证。\n\n### 2.", "remove-field"),
        "missing field",
    )

    # 2. 无证据结论被抓（「已人工验证」不含「已验证」子串——这个洞是真实抓出来过的）
    expect_failure(
        "evidence-free conclusion is caught",
        mutate(SYNTHETIC, "**最后验证记录**：未验证。\n\n### 2.",
               "**最后验证记录**：已人工验证，没问题。\n\n### 2.", "conclusion-no-evidence"),
        "without traceable evidence",
    )

    # 3. 统计与正文不一致被抓
    expect_failure(
        "stats/body mismatch is caught",
        mutate(SYNTHETIC, "| A 类：只能人工 | 1 |", "| A 类：只能人工 | 2 |", "stats"),
        "stats table says",
    )

    # 4. 有日期的结论不误报（维护规则允许「明确的环境+日期」作证据）
    expect_pass(
        "conclusion WITH a date is not a false positive",
        mutate(SYNTHETIC, "**最后验证记录**：未验证。\n\n### 2.",
               "**最后验证记录**：2026-12-10 在 Pixel 6 上人工验证通过。\n\n### 2.", "conclusion-with-date"),
    )

    # 5. 空字段（标签还在、内容清空）被抓
    expect_failure(
        "blank field content is caught",
        mutate(SYNTHETIC, "**人工怎么验**：照做某步骤。", "**人工怎么验**：", "blank-field"),
        "missing field",
    )

    # 6. 完整 64 位 SHA-256 commit hash 算证据（本仓库就是 SHA-256）
    full_hash = "f" * 64
    expect_pass(
        "full SHA-256 commit hash counts as evidence",
        mutate(SYNTHETIC, "**最后验证记录**：未验证。\n\n### 2.",
               f"**最后验证记录**：自动化通过（commit `{full_hash}`）。\n\n### 2.", "full-hash"),
    )

    # 7. 重复条目编号被抓（后写的会遮蔽先写的，先写的字段永远不被检查）
    expect_failure(
        "duplicate item number is caught",
        SYNTHETIC + "\n### 1. 重复编号 — A 类\n\n**最后验证记录**：已验证无证据。\n",
        "duplicate item number",
    )

    # 8. 记录内部的加粗段落不能逃出证据检查
    expect_failure(
        "bold paragraph inside record cannot escape evidence check",
        mutate(SYNTHETIC, "**最后验证记录**：未验证。\n\n### 2.",
               "**最后验证记录**：未验证。\n\n**已人工验证** 没问题。\n\n### 2.", "bold-escape"),
        "without traceable evidence",
    )

    # 9. 「真机验收通过」这类未列出的同义结论词也必须被抓
    expect_failure(
        "alternative success wording (验收通过) is caught",
        mutate(SYNTHETIC, "**最后验证记录**：未验证。\n\n### 2.",
               "**最后验证记录**：真机验收通过。\n\n### 2.", "accept-pass"),
        "without traceable evidence",
    )

    # 10. 范围外计数（散文「另有 N 项」）与正文不一致被抓
    oos_doc = SYNTHETIC.replace("## 统计", "## 统计\n\n另有 1 项（某范围外）是明确的范围外非目标。", 1)
    assert "另有 1 项" in oos_doc
    expect_failure(
        "out-of-scope prose count mismatch is caught",
        oos_doc,
        "out-of-scope",
    )

    # 11. 「尚未验证通过」是否定不是结论——没有证据要求，不应误报
    expect_pass(
        "negated success wording (尚未验证通过) is not a false positive",
        mutate(SYNTHETIC, "**最后验证记录**：未验证。\n\n### 2.",
               "**最后验证记录**：尚未验证通过。\n\n### 2.", "negated-pass"),
    )

    # 12. 标题含破折号不应破坏分类解析（在未污染标题的文档上加一条带破折号标题的项，
    # 统计同步加一，lint 应保持干净）
    dashed = SYNTHETIC.replace(
        "| B 类：已部分自动化 | 1 |", "| B 类：已部分自动化 | 2 |", 1
    ) + "\n### 3. 标题——自带破折号 — B 类\n\n**机器已证**：x。\n\n**人工还剩**：y。\n\n**人工怎么验**：z。\n\n**验不过的后果**：w。\n\n**最后验证记录**：未验证。\n"
    assert "### 3. 标题——自带破折号" in dashed
    expect_pass("em dash inside a title does not break category parsing", dashed)

    if failures:
        for f in failures:
            print(f"FAIL {f}")
        print(f"SUMMARY PASS=0 FAIL={len(failures)}")
        return 1
    print("SUMMARY PASS=13 FAIL=0")
    return 0


if __name__ == "__main__":
    sys.exit(main())
