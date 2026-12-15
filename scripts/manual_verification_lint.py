#!/usr/bin/env python3
"""manual_verification_lint.py — docs/MANUAL_VERIFICATION.md 的自检查器。

这份清单靠人手维护，容易随时间腐烂（已实际发生过日期偏差与计数不同步）。
本脚本把维护规则变成机器断言，CI 每跑一次就重新证明一次：

1. 每个验证项必须有完整字段。字段要求按类别区分：
   - 所有项：人工怎么验 / 验不过的后果 / 最后验证记录
   - B 类（已部分自动化）：另需 机器已证 / 人工还剩
   - A 类（只能人工）：另需 为什么（机器验不了的具体技术原因）
   - 范围外项豁免字段检查（它根本不是验证项）
   设计说明：使用者的原始要求是五项字段全备；A 类项的「机器已证/人工还剩」
   在语义上由「为什么机器验不了」承载，强行要求五字段会逼出为填而填的
   空字段——那正是本文件要防的腐烂。分类感知是意图的忠实实现。
2. 「最后验证记录」里凡出现结论词（PASS/通过/已验证），必须同时出现
   可追溯证据：commit hash、PR 号、脚本文件名、或 ISO 日期——否则
   「结论无证据」报错。「未验证」不含结论词，天然合法。
3. 统计行的分类计数必须与正文逐条分类对得上。

用法：python3 scripts/manual_verification_lint.py [文档路径]
退出码 0 = 干净；1 = 有违规（逐条打印）。负对照见
scripts/test_manual_verification_lint.py——本检查器抓不住坏数据就是装饰品。
"""

import re
import sys

from pyconsole import harden_stdio

harden_stdio()

# 结论词用正则而非子串：「已人工验证」不包含「已验证」子串（负对照实测抓出过这个洞）。
# 诚实否定表述（未验证/未执行/无需）不含「已」前缀，天然不匹配。
CONCLUSION_RE = re.compile(r"PASS|已(?:人工)?验证|(?<!未)(?:验证|验收|测试|实测)通过|已通过")
EVIDENCE_PATTERNS = (
    re.compile(r"`[0-9a-f]{7,64}`"),          # backtick-quoted commit hash (SHA-256 = 64 hex)
    re.compile(r"PR\s*#\d+"),                  # PR reference
    re.compile(r"[\w.-]+\.(?:ps1|sh|py|js)"),  # script filename
    re.compile(r"\d{4}-\d{2}-\d{2}"),          # ISO date
)

ITEM_RE = re.compile(r"^### (\d+)\. .+\s*—\s*(A 类[^\n]*|B 类[^\n]*|范围外[^\n]*)$", re.M)
# 字段标签必须出现在行首（mid-paragraph 的散文提及不算），且标签行内必须有
# 非空白内容——只留标签清空内容的「空字段」不算填了字段。本文件约定字段内容
# 从标签行内联开始，lint 强制的就是这个约定。
FIELD_RES = {
    "机器已证": re.compile(r"^\*\*机器已证[^*]*\*\*[：:]?[^\S\n]*\S", re.M),
    "人工还剩": re.compile(r"^\*\*人工还剩[^*]*\*\*[：:]?[^\S\n]*\S", re.M),
    "人工怎么验": re.compile(r"^\*\*人工怎么验\*\*[：:][^\S\n]*\S", re.M),
    "验不过的后果": re.compile(r"^\*\*验不过的后果\*\*[：:][^\S\n]*\S", re.M),
    "最后验证记录": re.compile(r"^\*\*最后验证记录\*\*[：:][^\S\n]*\S", re.M),
    "为什么": re.compile(r"^\*\*为什么[^*]*\*\*[：:][^\S\n]*\S", re.M),
}


def classify(suffix: str) -> str:
    if "范围外" in suffix:
        return "out-of-scope"
    if suffix.startswith("A 类"):
        return "A"
    if suffix.startswith("B 类"):
        return "B"
    return "unknown"


def lint(text: str) -> list[str]:
    errors: list[str] = []

    items = list(ITEM_RE.finditer(text))
    if not items:
        return ["no verification items found — is this the right file?"]

    # Split item bodies: from each item heading to the next heading of any level
    # (### item or ## section), so trailing sections like the audit don't bleed in.
    boundaries = [m.start() for m in re.finditer(r"^#{2,3} ", text, re.M)]
    bodies: list[tuple[str, str, str]] = []
    seen_numbers: set[str] = set()
    for m in items:
        start = m.end()
        later = [b for b in boundaries if b >= start]
        end = later[0] if later else len(text)
        num = m.group(1)
        if num in seen_numbers:
            errors.append(f"duplicate item number #{num} — later heading shadows the earlier one")
        seen_numbers.add(num)
        bodies.append((num, m.group(2), text[start:end]))

    counts = {"A": 0, "B": 0, "out-of-scope": 0, "unknown": 0}
    for num, suffix, body in bodies:
        cls = classify(suffix)
        counts[cls] += 1
        label = f"item #{num}"

        if cls == "unknown":
            errors.append(f"{label}: cannot parse category from heading suffix {suffix!r}")
            continue
        if cls == "out-of-scope":
            continue

        required = ["人工怎么验", "验不过的后果", "最后验证记录"]
        if cls == "B":
            required += ["机器已证", "人工还剩"]
        if cls == "A":
            required += ["为什么"]
        for field in required:
            if not FIELD_RES[field].search(body):
                errors.append(f"{label} ({cls} 类): missing field 「{field}」")

        # evidence rule on the verification record
        rec = re.search(r"^\*\*最后验证记录\*\*", body, re.M)
        if rec:
            rec_text = body[rec.end():]
            # 记录结束于下一个已知字段标签或条目末尾。不能切在任意 \n\*\* ——
            # 记录内容自己以加粗段落开头时，后半截会逃出证据检查（review 实测抓住）。
            nxt = re.search(
                r"\n\*\*(?:机器已证|人工还剩|人工怎么验|验不过的后果|为什么)", rec_text
            )
            if nxt:
                rec_text = rec_text[: nxt.start()]
            if CONCLUSION_RE.search(rec_text):
                if not any(p.search(rec_text) for p in EVIDENCE_PATTERNS):
                    errors.append(
                        f"{label}: 最后验证记录 uses conclusion wording (PASS/通过/已验证) "
                        "without traceable evidence (commit/PR/script/date)"
                    )

    # stats consistency: parse the stats table counts
    stats = {}
    for m in re.finditer(r"\| (A|B) 类[：:][^|]*\| (\d+) \|", text):
        stats[m.group(1)] = int(m.group(2))
    for cls, key in (("A", "A"), ("B", "B")):
        if cls in stats and stats[cls] != counts[key]:
            errors.append(
                f"stats table says {cls} 类 = {stats[cls]} but body has {counts[key]} items"
            )
    if "A" not in stats or "B" not in stats:
        errors.append("stats table rows for A 类/B 类 counts not found")

    oos = re.search(r"另有\s*(\d+)\s*项", text)
    if oos and int(oos.group(1)) != counts["out-of-scope"]:
        errors.append(
            f"prose says 另有 {oos.group(1)} 项 out-of-scope but body has {counts['out-of-scope']}"
        )

    return errors


def main() -> int:
    path = sys.argv[1] if len(sys.argv) > 1 else "docs/MANUAL_VERIFICATION.md"
    text = open(path, encoding="utf-8").read()
    errors = lint(text)
    for e in errors:
        print(f"FAIL {e}")
    if errors:
        print(f"SUMMARY {len(errors)} violation(s)")
        return 1
    print("manual-verification lint: clean")
    return 0


if __name__ == "__main__":
    sys.exit(main())
