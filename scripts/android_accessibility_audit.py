#!/usr/bin/env python3
"""Focused Android accessibility audit.

This complements scripts/android-verify.sh: it answers the narrower questions
"can assistive technology name every control, does 200% font still fit, are
touch targets large enough, do both themes satisfy WCAG AA contrast, and does
dark mode really render?" on a stock emulator.
"""

from __future__ import annotations

from pyconsole import harden_stdio

harden_stdio()

import argparse
import json
import xml.etree.ElementTree as ET
from pathlib import Path
import struct
import zlib

import android_verify as av


ROOT = av.ROOT
PKG = av.PKG
APP_RES = ROOT / "clients/android/app/src/main/res"
MAIN_ACTIVITY = ROOT / "clients/android/app/src/main/java/com/attentiongateway/android/ui/MainActivity.kt"


def paeth(a: int, b: int, c: int) -> int:
    p = a + b - c
    pa = abs(p - a)
    pb = abs(p - b)
    pc = abs(p - c)
    if pa <= pb and pa <= pc:
        return a
    if pb <= pc:
        return b
    return c


def read_png_rgb(path: Path) -> tuple[int, int, bytes]:
    """Read RGB pixels, using Pillow when available and a stdlib decoder otherwise."""
    try:
        from PIL import Image  # type: ignore
    except ImportError:
        return read_png_rgb_stdlib(path)
    with Image.open(path) as image:
        rgb = image.convert("RGB")
        return rgb.width, rgb.height, rgb.tobytes()


def read_png_rgb_stdlib(path: Path) -> tuple[int, int, bytes]:
    """Read RGB pixels from a non-interlaced 8-bit PNG using only the stdlib."""
    data = path.read_bytes()
    if not data.startswith(b"\x89PNG\r\n\x1a\n"):
        raise ValueError("not a PNG")
    pos = 8
    width = height = bit_depth = color_type = interlace = None
    idat = bytearray()
    while pos + 8 <= len(data):
        length = struct.unpack(">I", data[pos:pos + 4])[0]
        kind = data[pos + 4:pos + 8]
        payload = data[pos + 8:pos + 8 + length]
        pos += 12 + length
        if kind == b"IHDR":
            width, height, bit_depth, color_type, _compression, _filter, interlace = struct.unpack(">IIBBBBB", payload)
        elif kind == b"IDAT":
            idat.extend(payload)
        elif kind == b"IEND":
            break
    if width is None or height is None or bit_depth != 8 or color_type not in (2, 6) or interlace != 0:
        raise ValueError(f"unsupported PNG format: bit_depth={bit_depth} color_type={color_type} interlace={interlace}")
    channels = 3 if color_type == 2 else 4
    stride = width * channels
    raw = zlib.decompress(bytes(idat))
    expected = height * (stride + 1)
    if len(raw) < expected:
        raise ValueError(f"truncated PNG pixel data: {len(raw)} < {expected}")
    out = bytearray(width * height * 3)
    prev = bytearray(stride)
    src = 0
    dst = 0
    for _y in range(height):
        filt = raw[src]
        src += 1
        row = bytearray(raw[src:src + stride])
        src += stride
        if filt == 1:
            for i in range(channels, stride):
                row[i] = (row[i] + row[i - channels]) & 0xFF
        elif filt == 2:
            for i in range(stride):
                row[i] = (row[i] + prev[i]) & 0xFF
        elif filt == 3:
            for i in range(stride):
                left = row[i - channels] if i >= channels else 0
                row[i] = (row[i] + ((left + prev[i]) // 2)) & 0xFF
        elif filt == 4:
            for i in range(stride):
                left = row[i - channels] if i >= channels else 0
                up = prev[i]
                up_left = prev[i - channels] if i >= channels else 0
                row[i] = (row[i] + paeth(left, up, up_left)) & 0xFF
        elif filt != 0:
            raise ValueError(f"unsupported PNG filter {filt}")
        for x in range(width):
            base = x * channels
            out[dst:dst + 3] = row[base:base + 3]
            dst += 3
        prev = row
    return width, height, bytes(out)


def parse_colors(path: Path) -> dict[str, str]:
    root = ET.parse(path).getroot()
    return {node.attrib["name"]: (node.text or "").strip() for node in root.findall("color")}


def channel_luminance(value: float) -> float:
    return value / 12.92 if value <= 0.04045 else ((value + 0.055) / 1.055) ** 2.4


def relative_luminance(hex_color: str) -> float:
    raw = hex_color.lstrip("#")
    if len(raw) != 6:
        raise ValueError(f"expected #RRGGBB, got {hex_color}")
    rgb = [int(raw[i:i + 2], 16) / 255.0 for i in (0, 2, 4)]
    r, g, b = (channel_luminance(v) for v in rgb)
    return 0.2126 * r + 0.7152 * g + 0.0722 * b


def contrast_ratio(foreground: str, background: str) -> float:
    high, low = sorted((relative_luminance(foreground), relative_luminance(background)), reverse=True)
    return (high + 0.05) / (low + 0.05)


READING_ORDER_ANCHORS = [
    ("collection", {"Collection", "采集"}),
    ("connection", {"Connection", "连接"}),
    ("keepalive", {"Keep-alive", "保活"}),
    ("diagnostics", {"Diagnostics", "诊断"}),
]


def evaluate_reading_order(scans: list[list[str]]) -> str:
    """朗读顺序的纯判定逻辑，与设备无关，可离线负对照。

    输入：scans[i] 是第 i 个滚动位置可见的文本序列（按 accessibility tree 文档
    顺序），且 scans[0] 必须是尚未滚动的首屏——这样 (step=0, index=0) 就是整个
    文档的第一个可读文本。

    判定两条不变量，报错的顺序刻意先顺序后起点：
    1. 分组标题按期望顺序出现：每个标题「首次出现的滚动步 + dump 内文档索引」
       必须单调不减；违反时报 reading order violation 而不是含混的「找不到」。
    2. Collection 不能是文档的第一个可读文本：状态结论必须先于一切分组。
       删除状态区会让 Collection 变成 (0,0)，这正是要抓的回归。

    TalkBack 的滑动遍历按同一棵树的文档顺序进行，所以这是对「朗读顺序正确」
    结构性前提的断言；发音/停顿仍是人工项。
    """
    if not scans or not any(scans):
        raise av.Failure("no viewport text captured")
    found: dict[str, tuple[int, int]] = {}
    for step, texts in enumerate(scans):
        for dump_index, text in enumerate(texts):
            for key, aliases in READING_ORDER_ANCHORS:
                if text in aliases and key not in found:
                    found[key] = (step, dump_index)
    missing = [key for key, _ in READING_ORDER_ANCHORS if key not in found]
    if missing:
        raise av.Failure(f"group headers not reachable by scrolling: {missing}")
    sequence = [found[key] for key, _ in READING_ORDER_ANCHORS]
    for (name_a, _), (name_b, _), pos_a, pos_b in zip(
        READING_ORDER_ANCHORS, READING_ORDER_ANCHORS[1:], sequence, sequence[1:]
    ):
        if pos_b < pos_a:
            raise av.Failure(
                f"reading order violation: {name_b} at step/index {pos_b} appears before {name_a} at {pos_a}"
            )
    if found["collection"] == (0, 0):
        raise av.Failure("no status conclusion text appears before the Collection group header")
    detail = " < ".join(key for key, _ in READING_ORDER_ANCHORS)
    return f"status conclusion first, then {detail}; steps={[found[key][0] for key, _ in READING_ORDER_ANCHORS]}"


class AccessibilityRunner(av.Runner):
    def run(self) -> int:
        if not self.is_emulator():
            raise SystemExit("refusing to run accessibility audit on a physical device; use the stock emulator")
        self.prepare_unlocked_device()
        print(f"device={self.serial} artifacts={self.artifacts}")

        self.check("debug APK is installed without clearing user data", self.install_without_clear)
        self.check("interactive controls expose an accessible name", self.check_accessible_names)
        self.check("state changes are wired to a polite accessibility live region", self.check_live_region_source)
        self.check("touch targets are at least 48dp", self.check_touch_targets_accessibility)
        self.check("200 percent font keeps essential UI visible without overlap", self.check_font_scale_200)
        self.check("light and dark color pairs satisfy WCAG AA contrast", self.check_color_contrast)
        self.check("dark mode renders a materially dark screen", self.check_dark_mode_pixels)
        self.check("accessibility reading order matches the visible section order", self.check_reading_order)
        self.manual(
            "actual TalkBack speech, gestures and live-region announcements",
            "reading order is asserted via the accessibility tree, but uiautomator cannot hear TalkBack; verify speech per clients/android/docs/ACCESSIBILITY.md",
        )

        fails = [r for r in self.results if r.status == "FAIL"]
        passes = sum(1 for r in self.results if r.status == "PASS")
        print(
            f"\nSUMMARY PASS={passes} FAIL={len(fails)} "
            f"SKIP={sum(1 for r in self.results if r.status == 'SKIP')} "
            f"MANUAL={sum(1 for r in self.results if r.status == 'MANUAL')}"
        )
        report = self.artifacts / "android-accessibility-results.json"
        report.write_text(json.dumps([r.__dict__ for r in self.results], ensure_ascii=False, indent=2))
        print(f"report={report}")
        return 1 if fails else 0

    def install_without_clear(self) -> str:
        apk = Path(self.args.apk).resolve()
        if not apk.exists():
            raise av.Failure(f"APK not found: {apk}")
        self.adb_cmd("install", "-r", str(apk), timeout=180)
        self.relaunch()
        self.wait_text(["Collection", "采集"], timeout=10)
        return apk.name

    # ---------- runtime semantic checks ----------

    def interactive_nodes(self) -> dict[tuple[str, str, str], ET.Element]:
        """Collect interactive controls on main and keep-alive screens while scrolling."""
        found: dict[tuple[str, str, str], ET.Element] = {}

        def collect_visible(screen: str) -> None:
            for n in self.nodes():
                if n.get("package") != PKG:
                    continue
                cls = n.get("class", "")
                # ScrollView is focusable for keyboard scrolling, but it is a container rather
                # than a named control. Count only real controls/clickable actions.
                interactive = (
                    n.get("clickable") == "true"
                    or cls.endswith("Button")
                    or cls.endswith("Switch")
                    or "EditText" in cls
                )
                if not interactive:
                    continue
                key = (screen, cls, n.get("text", "") or n.get("content-desc", "") or n.get("resource-id", ""))
                # The same control is seen repeatedly while scrolling. Keep the largest bounds:
                # uiautomator clips a row when only part of it remains inside the scroll viewport,
                # and that clipped rectangle is not the real touch target.
                old = found.get(key)
                if old is not None:
                    try:
                        ox1, oy1, ox2, oy2 = self.bounds_xy(old)
                        nx1, ny1, nx2, ny2 = self.bounds_xy(n)
                        if (nx2 - nx1) * (ny2 - ny1) <= (ox2 - ox1) * (oy2 - oy1):
                            continue
                    except av.Failure:
                        pass
                found[key] = n

        self.relaunch()
        self.wait_text(["Collection", "采集"], timeout=10)
        self.open_connection_dialog()
        collect_visible("connection-dialog")
        self.tap_exact_text(["CANCEL", "取消"], timeout=5)

        self.relaunch()
        self.wait_text(["Collection", "采集"], timeout=10)
        for _ in range(7):
            collect_visible("main")
            self.scroll_down()

        # 打开保活详情页。这个按钮使用独立文案，而不是和连接「修改」共用标签：
        # 200% 字体下控件可能换到下一行，靠几何位置找按钮既脆弱也不是用户语义。
        # 必须先 relaunch 回顶部：scroll_to_text 只会向下滚，而上面的 collect 循环
        # 可能已经把视口滚过这个按钮；按钮在内容里的绝对位置随配置状态变化，不能赌。
        self.relaunch()
        self.wait_text(["Collection", "采集"], timeout=10)
        button = self.scroll_to_text(["View guide", "查看指引"], max_swipes=8)
        self.tap_node(button)
        self.wait_text(["Keep-alive settings", "保活设置"], timeout=8)
        for _ in range(6):
            collect_visible("keepalive")
            self.scroll_down()

        return found

    def check_accessible_names(self) -> str:
        nodes = self.interactive_nodes()
        bad = []
        for (screen, cls, key), node in sorted(nodes.items()):
            name = node.get("content-desc", "") or node.get("text", "")
            # EditText 的 hint 在某些 Android/TalkBack 组合上不会稳定朗读；必须有显式名称。
            if "EditText" in cls:
                name = node.get("content-desc", "")
            if not name.strip():
                bad.append(f"{screen}:{cls or key}")
        if bad:
            raise av.Failure("controls without accessible names: " + "; ".join(bad[:12]))
        return f"{len(nodes)} main/keep-alive controls have text, hint-independent label, or contentDescription"

    def check_live_region_source(self) -> str:
        source = MAIN_ACTIVITY.read_text()
        required = [
            "ACCESSIBILITY_LIVE_REGION_POLITE",
            "switchCollect",
            "contentDescription = getString(R.string.collection_toggle_title)",
        ]
        missing = [item for item in required if item not in source]
        if missing:
            raise av.Failure("missing accessibility wiring: " + ", ".join(missing))
        return "status title is polite live region; collection switch has explicit label"

    # ---------- geometry checks ----------

    def check_touch_targets_accessibility(self) -> str:
        nodes = self.interactive_nodes()
        measured = 0
        failures = []
        for (screen, cls, key), node in sorted(nodes.items()):
            if not ("Button" in cls or "Switch" in cls or "EditText" in cls or node.get("clickable") == "true"):
                continue
            # uiautomator clipping can report a partially off-screen row shorter than reality.
            # The audit only measures nodes whose vertical bounds are within the screen.
            if not self.node_on_screen(node, require_mostly_visible=True):
                continue
            w, h = self.dp_bounds(node)
            measured += 1
            if w < 47.5 or h < 47.5:
                label = node.get("text", "") or node.get("content-desc", "") or cls
                failures.append(f"{screen}:{label}={w:.1f}x{h:.1f}dp")
        if failures:
            raise av.Failure("; ".join(failures[:12]))
        return f"{measured} fully visible controls are at least 48dp"

    def check_font_scale_200(self) -> str:
        self._font_scale = self.shell("settings get system font_scale", check=False).strip() or "1.0"
        self.shell("settings put system font_scale 2.0")
        self.relaunch()
        self.wait_text(["Collection", "采集"], timeout=10)
        self.wait_text(["Connection", "连接"], timeout=10)
        essential = [
            ["Collection", "采集"],
            ["Connection", "连接"],
            ["Keep-alive", "保活"],
            ["Diagnostics", "诊断"],
        ]
        visible = []
        for aliases in essential:
            try:
                node = self.scroll_to_text(aliases, max_swipes=7)
                visible.append(aliases[0])
            except av.Failure:
                pass
        if len(visible) < 4:
            raise av.Failure(f"essential headings missing at fontScale=2.0: got {visible}")

        # 逐屏检查，而不是只看最后一屏：200% 字体下问题最常出现在中间滚动位置。
        self.relaunch()
        self.wait_text(["Collection", "采集"], timeout=10)
        overlaps = []
        for _ in range(7):
            overlaps.extend(self.leaf_text_overlaps())
            self.scroll_down()
        overlaps = sorted(set(overlaps))
        shot = self.screenshot("accessibility-font-200.png")
        self.shell(f"settings put system font_scale {self._font_scale}")
        self.relaunch()
        if overlaps:
            raise av.Failure("overlapping visible leaf text at fontScale=2.0: " + "; ".join(overlaps[:8]))
        return f"all four headings visible; no leaf-text overlap in seven scrolling positions; evidence={Path(shot).name}"

    def leaf_text_overlaps(self) -> list[str]:
        nodes = []
        for n in self.nodes():
            if n.get("package") != PKG or len(list(n)) != 0:
                continue
            text = n.get("text", "")
            if not text.strip():
                continue
            try:
                x1, y1, x2, y2 = self.bounds_xy(n)
            except av.Failure:
                continue
            if x2 > x1 and y2 > y1:
                nodes.append((text, (x1, y1, x2, y2)))
        overlaps = []
        for i in range(len(nodes)):
            ta, a = nodes[i]
            for tb, b in nodes[i + 1:]:
                x = max(0, min(a[2], b[2]) - max(a[0], b[0]))
                y = max(0, min(a[3], b[3]) - max(a[1], b[1]))
                if x * y <= 0:
                    continue
                smaller = min((a[2] - a[0]) * (a[3] - a[1]), (b[2] - b[0]) * (b[3] - b[1]))
                if smaller and x * y / smaller > 0.2:
                    overlaps.append(f"{ta!r}/{tb!r}")
        return overlaps

    # ---------- color/theme checks ----------

    def check_color_contrast(self) -> str:
        light = parse_colors(APP_RES / "values/colors.xml")
        dark = parse_colors(APP_RES / "values-night/colors.xml")
        failures = []
        checked = 0
        content_foregrounds = ["agw_text", "agw_text_secondary", "agw_accent", "agw_success", "agw_warning", "agw_danger"]
        content_backgrounds = ["agw_card", "agw_background", "agw_control"]
        # The fixed status bar only renders main/secondary text plus the collecting state
        # (success/neutral). Warning and danger are card-row states, not status-bar text.
        status_foregrounds = ["agw_text", "agw_text_secondary", "agw_success"]
        for mode, palette in (("light", light), ("dark", dark)):
            pairs = [(fg, bg) for fg in content_foregrounds for bg in content_backgrounds]
            pairs += [(fg, "agw_status_bar") for fg in status_foregrounds]
            for fg, bg in pairs:
                ratio = contrast_ratio(palette[fg], palette[bg])
                checked += 1
                if ratio < 4.5:
                    failures.append(f"{mode} {fg} on {bg}: {ratio:.2f}:1")
            button_ratio = contrast_ratio(palette["agw_card"], palette["agw_accent"])
            checked += 1
            if button_ratio < 4.5:
                failures.append(f"{mode} primary button text on accent: {button_ratio:.2f}:1")
        if failures:
            raise av.Failure("; ".join(failures))
        return f"{checked} foreground/background pairs are at least 4.5:1"

    def mean_luminance(self, screenshot_name: str) -> float:
        path = self.artifacts / screenshot_name
        w, h, rgb = read_png_rgb(path)
        # 避开系统状态栏和底部导航，只看应用内容区。直接对原图像素采样；
        # Pillow 可用时走 C 解码，否则退回标准库 PNG 解码。
        y0 = int(h * 0.12)
        y1 = int(h * 0.90)
        total = 0.0
        count = 0
        for y in range(y0, y1, 4):
            row = y * w * 3
            for x in range(0, w, 4):
                i = row + x * 3
                r, g, b = rgb[i], rgb[i + 1], rgb[i + 2]
                total += 0.2126 * r + 0.7152 * g + 0.0722 * b
                count += 1
        return total / count

    def check_dark_mode_pixels(self) -> str:
        self._night_mode = self.shell("cmd uimode night", check=False)
        self.shell("cmd uimode night no", check=False)
        self.relaunch()
        self.wait_text(["Collection", "采集"], timeout=10)
        light_shot = Path(self.screenshot("accessibility-light.png")).name
        light_mean = self.mean_luminance(light_shot)

        self.shell("cmd uimode night yes", check=False)
        self.relaunch()
        self.wait_text(["Collection", "采集"], timeout=10)
        dark_shot = Path(self.screenshot("accessibility-dark.png")).name
        dark_mean = self.mean_luminance(dark_shot)

        if light_mean < 140:
            raise av.Failure(f"light theme mean luminance unexpectedly low: {light_mean:.1f}")
        if dark_mean > 90:
            raise av.Failure(f"dark theme mean luminance unexpectedly high: {dark_mean:.1f}")
        return f"{light_shot}/{dark_shot}: mean luminance light={light_mean:.1f}, dark={dark_mean:.1f}"

    def check_reading_order(self) -> str:
        # 设备侧只负责采集：relaunch 回到顶部后逐步向下滚动，记录每个滚动位置
        # 可见的文本序列（文档顺序），交给纯逻辑 evaluate_reading_order 判定。
        # 判定逻辑本身由 scripts/test_reading_order_logic.py 做负对照。
        self.relaunch()
        self.wait_text(["Collection", "采集"], timeout=10)
        scans: list[list[str]] = []
        seen: set[str] = set()
        all_alias_texts = {t for _, aliases in READING_ORDER_ANCHORS for t in aliases}
        for step in range(10):
            texts = [(n.get("text") or "").strip() for n in self.nodes() if n.get("package") == PKG]
            scans.append([t for t in texts if t])
            seen |= set(scans[-1]) & all_alias_texts
            if len(seen) == len(all_alias_texts) or step == 9:
                break
            self.scroll_down()
        return evaluate_reading_order(scans)


def parse_args() -> argparse.Namespace:
    p = argparse.ArgumentParser(description="Focused Android accessibility audit")
    p.add_argument("--apk", default=str(ROOT / "clients/android/app/build/outputs/apk/debug/app-debug.apk"))
    p.add_argument("--adb", default=None)
    p.add_argument("--serial", default=None)
    p.add_argument("--artifacts", default=str(ROOT / "artifacts/android-accessibility"))
    return p.parse_args()


def main() -> int:
    global PKG
    args = parse_args()
    apk = Path(args.apk).resolve()
    if not apk.exists():
        raise SystemExit(f"APK not found: {apk}; build it first or pass --apk")
    detected = av.detect_apk_package(apk)
    PKG = detected or PKG
    av.PKG = PKG
    runner_args = argparse.Namespace(
        adb=args.adb,
        serial=args.serial,
        artifacts=args.artifacts,
        server_url=None,
        token=None,
        app_server_url=None,
        port=0,
        apk=args.apk,
    )
    runner = AccessibilityRunner(runner_args)
    try:
        return runner.run()
    finally:
        runner.cleanup()


if __name__ == "__main__":
    raise SystemExit(main())
