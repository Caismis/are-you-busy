#!/usr/bin/env python3
"""Negative-control tests for evaluate_reading_order().

Exists because of a standing rule in this repo (docs/NEGATIVE_CONTROL.md): a
check that cannot fail proves nothing. These tests feed synthetic viewport
scans into the pure reading-order logic — no emulator involved — and assert
that each corruption scenario FAILS with a diagnostic that names the actual
problem, while the healthy layout passes. Runnable standalone in CI:

    python3 scripts/test_reading_order_logic.py
"""

from __future__ import annotations

import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

from pyconsole import harden_stdio

harden_stdio()

import android_verify as av  # noqa: E402
from android_accessibility_audit import evaluate_reading_order  # noqa: E402


# 模拟真实 emulator 观察到的布局：状态结论在前，四个分组标题按序，
# diagnostics 要滚动一步才出现（与健康运行时的 steps=[0,0,0,1] 一致）。
HEALTHY_SCANS = [
    [
        "Stopped",
        "Turn on collection below to let the gateway know",
        "Collection",
        "Collect activity",
        "Connection",
        "Gateway address",
    ],
    [
        "Connection",
        "Gateway address",
        "Keep-alive",
        "Notification permission",
    ],
    [
        "Keep-alive",
        "Notification permission",
        "Diagnostics",
        "Server version",
    ],
]

RESULTS: list[tuple[str, bool, str]] = []


def record(name: str, ok: bool, detail: str = "") -> None:
    RESULTS.append((name, ok, detail))
    print(f"{'PASS' if ok else 'FAIL'} {name}" + (f" — {detail}" if detail else ""))


def expect_pass(name: str, scans: list[list[str]]) -> None:
    try:
        detail = evaluate_reading_order(scans)
    except av.Failure as e:
        record(name, False, f"healthy layout rejected: {e}")
        return
    record(name, True, detail)


def expect_failure(name: str, scans: list[list[str]], message_must_contain: str) -> None:
    try:
        detail = evaluate_reading_order(scans)
    except av.Failure as e:
        if message_must_contain in str(e):
            record(name, True, f"failed as required: {e}")
        else:
            record(
                name,
                False,
                f"failed but with the wrong diagnostic — want substring {message_must_contain!r}, got: {e}",
            )
        return
    record(name, False, f"corrupted layout was NOT rejected: {detail}")


def main() -> int:
    # 1. 正常布局必须通过。负对照的前提：阳性路径本身健康。
    expect_pass("healthy layout passes", HEALTHY_SCANS)

    # 2. 删除状态结论区：Collection 变成文档第一个可读文本。
    no_status = [
        ["Collection", "Collect activity", "Connection", "Gateway address"],
        ["Connection", "Keep-alive", "Notification permission"],
        ["Keep-alive", "Diagnostics", "Server version"],
    ]
    expect_failure(
        "missing status conclusion fails",
        no_status,
        "no status conclusion text appears before the Collection group header",
    )

    # 3. 分组顺序颠倒：Connection 出现在 Collection 之前。
    #    关键断言：报错必须说出「reading order violation」，而不是含混的
    #    「header not visible」——诊断性本身就是被测对象。
    reversed_order = [
        [
            "Stopped",
            "Turn on collection below",
            "Connection",
            "Gateway address",
        ],
        ["Connection", "Collection", "Collect activity", "Keep-alive"],
        ["Keep-alive", "Diagnostics", "Server version"],
    ]
    expect_failure(
        "reversed groups fail with an order-violation diagnostic",
        reversed_order,
        "reading order violation",
    )

    # 4. 缺分组：Diagnostics 永远滚不到。
    missing_group = [
        ["Stopped", "Collection", "Collect activity", "Connection"],
        ["Connection", "Keep-alive", "Notification permission"],
    ]
    expect_failure(
        "unreachable group fails",
        missing_group,
        "group headers not reachable by scrolling",
    )

    # 5. 相邻两组颠倒也要抓：keepalive/diagnostics 互换，锚点全在但顺序错。
    swapped_tail = [
        ["Stopped", "Collection", "Connection"],
        ["Connection", "Diagnostics", "Server version"],
        ["Diagnostics", "Keep-alive", "Notification permission"],
    ]
    expect_failure(
        "swapped adjacent groups fail with an order-violation diagnostic",
        swapped_tail,
        "reading order violation",
    )

    # 6. 状态区异常高导致 Collection 不在首屏：这不是顺序问题，必须 PASS。
    #    顺序不变量看的是文档位置而不是视口可见性。
    tall_status = [
        ["Stopped", "Turn on collection below", "extra status line"],
        ["extra status line", "Collection", "Collect activity", "Connection"],
        ["Connection", "Keep-alive"],
        ["Keep-alive", "Diagnostics"],
    ]
    expect_pass("collection below the fold still passes", tall_status)

    fails = [r for r in RESULTS if not r[1]]
    print(f"\nSUMMARY PASS={sum(1 for r in RESULTS if r[1])} FAIL={len(fails)}")
    return 1 if fails else 0


if __name__ == "__main__":
    raise SystemExit(main())
