#!/usr/bin/env python3
"""Reproducible Android acceptance harness for attention-gateway.

The harness intentionally uses only adb plus the real HTTP server API.  It is
written for a debuggable APK on an emulator, but degrades to SKIP/MANUAL on
physical devices where root-only or emulator-only checks are unavailable.
"""

from __future__ import annotations

from pyconsole import harden_stdio

harden_stdio()

import argparse
import base64
import json
import os
import re
import secrets
import shlex
import sqlite3
import shutil
import socket
import subprocess
import time
import urllib.error
import urllib.request
from datetime import datetime, timedelta, timezone
import xml.etree.ElementTree as ET
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Callable, Iterable



import http.server
import threading


class CountingTestServer:
    """数请求的 mock gateway：/healthz 与 /api/v1/status 各计数，
    响应故意延迟，放大「在飞窗口」让连点去重的断言无歧义。
    只数不写日志噪音；线程守护，stop() 即清。"""

    def __init__(self, delay_seconds: float = 2.5):
        self.delay = delay_seconds
        self.counts_lock = threading.Lock()
        self._counts = {"healthz": 0, "status": 0}
        self.port = 0
        self._server: http.server.ThreadingHTTPServer | None = None
        self._thread: threading.Thread | None = None

    def start(self) -> None:
        outer = self

        class Handler(http.server.BaseHTTPRequestHandler):
            # 必须 HTTP/1.1：1.0 每响应即关连接，OkHttp 连接池复用到已关闭的连接
            # 就会 EOF（tester 刻意 retryOnConnectionFailure=false）——实测抓到过。
            protocol_version = "HTTP/1.1"

            def log_message(self, *args: object) -> None:
                pass

            def do_GET(self) -> None:
                key = None
                if self.path.startswith("/healthz"):
                    key = "healthz"
                elif self.path.startswith("/api/v1/status"):
                    key = "status"
                if key:
                    with outer.counts_lock:
                        outer._counts[key] += 1
                time.sleep(outer.delay)
                body = b"{}"
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

        self._server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.port = self._server.server_address[1]
        self._thread = threading.Thread(target=self._server.serve_forever, daemon=True)
        self._thread.start()

    def counts(self) -> dict[str, int]:
        with self.counts_lock:
            return dict(self._counts)

    def stop(self) -> None:
        if self._server:
            self._server.shutdown()
            self._server.server_close()


ROOT = Path(__file__).resolve().parents[1]
PKG = "com.attentiongateway.android.debug"
ADB_CANDIDATES = [
    os.environ.get("ADB"),
    shutil.which("adb"),
    str(Path.home() / "android-sdk/platform-tools/adb"),
]


def now_ms() -> int:
    return int(time.time() * 1000)


def parse_rfc3339(value: str) -> datetime:
    # Go 的 time.Time JSON 是 RFC3339Nano，小数位会去掉末尾 0；Python 这里只接受
    # 3/6 位小数。统一到微秒，不能因为 ".73963Z" 这种合法时间把设备误判成不存在。
    match = re.fullmatch(
        r"(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:\d{2})",
        value,
    )
    if not match:
        raise ValueError(f"invalid RFC3339 timestamp: {value!r}")
    base, fraction, tz = match.groups()
    micros = (fraction or "").ljust(6, "0")[:6]
    if tz == "Z":
        tz = "+00:00"
    return datetime.fromisoformat(f"{base}.{micros}{tz}")


def shell_quote(s: str) -> str:
    return shlex.quote(s)
def detect_apk_package(apk: Path) -> str | None:
    candidates = [shutil.which("aapt")]
    sdk = Path.home() / "android-sdk/build-tools"
    if sdk.exists():
        candidates.extend(str(p) for p in sorted(sdk.glob("*/aapt"), reverse=True))
    for aapt in candidates:
        if not aapt:
            continue
        try:
            out = subprocess.run(
                [aapt, "dump", "badging", str(apk)],
                text=True,
                capture_output=True,
                timeout=15,
            ).stdout
            m = re.search(r"^package: name='([^']+)'", out, re.M)
            if m:
                return m.group(1)
        except Exception:
            pass
    return None


def free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


@dataclass
class Result:
    name: str
    status: str
    detail: str = ""
    seconds: float = 0.0


class Failure(Exception):
    pass


class Runner:
    def __init__(self, args: argparse.Namespace):
        self.args = args
        self.adb = self.find_adb(args.adb)
        self.serial = args.serial or self.only_device()
        self.artifacts = Path(args.artifacts).resolve()
        self.artifacts.mkdir(parents=True, exist_ok=True)
        self.results: list[Result] = []
        self.server_proc: subprocess.Popen[str] | None = None
        self.server_log = self.artifacts / "server.log"
        if args.server_url:
            self.token = os.environ.get("AGW_VERIFY_TOKEN") or os.environ.get("AGW_TOKEN") or ""
        else:
            self.token = args.token or secrets.token_hex(8)
        self.device_id = ""
        self.base_url = args.server_url
        self.app_url = args.app_server_url
        self.port = args.port or free_port()
        self._font_scale: str | None = None
        self._night_mode: str | None = None
        self._app_locale_was_set = False
        self._server_db_initialized = False
        self._network_disabled = False
        self._network_mutated = False
        self._initial_radio_state: tuple[str, str] | None = None
        self._app_mutated = False

    def find_adb(self, explicit: str | None) -> str:
        for candidate in [explicit, *ADB_CANDIDATES]:
            if candidate and Path(candidate).exists():
                return str(candidate)
            if candidate and shutil.which(candidate):
                return candidate
        raise SystemExit("adb not found; pass --adb or install Android platform-tools")

    def adb_cmd(self, *parts: str, timeout: int = 15, check: bool = True) -> str:
        cmd = [self.adb, "-s", self.serial, *parts]
        p = subprocess.run(cmd, text=True, capture_output=True, timeout=timeout)
        if check and p.returncode != 0:
            raise Failure((p.stderr or p.stdout).strip() or f"adb failed: {' '.join(parts)}")
        return p.stdout.strip()

    def write_app_file(self, path: str, content: str) -> None:
        encoded = base64.b64encode(content.encode()).decode()
        inner = f"echo {encoded} | base64 -d > {path}"
        self.shell(f"run-as {PKG} sh -c {shell_quote(inner)}", timeout=15)

    def shell(self, command: str, timeout: int = 15, check: bool = True) -> str:
        return self.adb_cmd("shell", command, timeout=timeout, check=check)

    def shell_stdin(self, script: str, timeout: int = 15, check: bool = True) -> str:
        # 用 stdin 传脚本，避免 token 这类敏感值出现在宿主机 adb 进程参数里。
        p = subprocess.run(
            [self.adb, "-s", self.serial, "shell"],
            input=script,
            text=True,
            capture_output=True,
            timeout=timeout,
        )
        if check and p.returncode != 0:
            raise Failure((p.stderr or p.stdout).strip() or "adb shell stdin failed")
        return p.stdout.strip()

    def only_device(self) -> str:
        out = subprocess.run([self.adb, "devices"], text=True, capture_output=True, check=True).stdout
        devices = [line.split()[0] for line in out.splitlines()[1:] if line.strip().endswith("\tdevice")]
        if len(devices) != 1:
            raise SystemExit(f"expected exactly one adb device, found {len(devices)}; pass --serial")
        return devices[0]

    def is_emulator(self) -> bool:
        model = self.shell("getprop ro.product.model", check=False)
        kernel = self.shell("getprop ro.kernel.qemu", check=False)
        return self.serial.startswith("emulator-") or kernel == "1" or "sdk_gphone" in model

    def prepare_unlocked_device(self) -> None:
        # 前一轮 soak 可能把设备留在锁屏界面。KEYCODE_MENU 只会划开无凭据 keyguard，
        # 不会绕过真实 PIN/密码；仍有凭据时明确失败，不偷偷改用户设备。
        self.shell("input keyevent 224", check=False)  # KEYCODE_WAKEUP
        time.sleep(0.5)
        self.shell("input keyevent 82", check=False)  # KEYCODE_MENU: dismiss swipe keyguard
        deadline = time.time() + 5
        power = trust = ""
        while time.time() < deadline:
            power = self.shell("dumpsys power", check=False)
            trust = self.shell("dumpsys trust", check=False)
            if "mWakefulness=Awake" in power and "deviceLocked=1" not in trust:
                return
            time.sleep(0.4)
        raise SystemExit("adb device is locked; unlock it once or use the stock emulator without an existing screen credential")


    def capture_radio_state(self) -> None:
        if self._initial_radio_state is not None:
            return
        wifi = self.shell("settings get global wifi_on", check=False).strip()
        data = self.shell("settings get global mobile_data", check=False).strip()
        if wifi in ("0", "1") and data in ("0", "1"):
            self._initial_radio_state = (wifi, data)

    def set_network_enabled(self, enabled: bool) -> None:
        self.capture_radio_state()
        self._network_mutated = True
        desired = ("1", "1") if enabled else ("0", "0")
        action = "enable" if enabled else "disable"
        for _ in range(4):
            self.shell(f"svc wifi {action}", check=False)
            self.shell(f"svc data {action}", check=False)
            deadline = time.time() + 8
            while time.time() < deadline:
                wifi = self.shell("settings get global wifi_on", check=False).strip()
                data = self.shell("settings get global mobile_data", check=False).strip()
                if (wifi, data) == desired:
                    if not enabled:
                        return
                    ping = self.shell("ping -c 1 -W 2 10.0.2.2 >/dev/null 2>&1; echo $?", check=False).strip()
                    if ping == "0":
                        return
                time.sleep(0.5)
        raise Failure(f"could not {'restore' if enabled else 'disable'} emulator Wi-Fi/mobile-data connectivity")

    def restore_radio_state(self) -> None:
        desired = self._initial_radio_state or ("1", "1")
        self.shell(f"svc wifi {'enable' if desired[0] == '1' else 'disable'}", check=False)
        self.shell(f"svc data {'enable' if desired[1] == '1' else 'disable'}", check=False)
        self._network_disabled = desired == ("0", "0")
        self._network_mutated = False

    def api(self, method: str, path: str, payload: dict[str, Any] | None = None, timeout: int = 8) -> Any:
        if not self.base_url:
            raise Failure("server URL is not configured")
        data = None if payload is None else json.dumps(payload).encode()
        req = urllib.request.Request(
            self.base_url.rstrip("/") + path,
            data=data,
            method=method,
            headers={"Authorization": f"Bearer {self.token}", "Content-Type": "application/json"},
        )
        try:
            with urllib.request.urlopen(req, timeout=timeout) as resp:
                body = resp.read().decode()
                return json.loads(body) if body else {}
        except urllib.error.HTTPError as e:
            raise Failure(f"{method} {path}: HTTP {e.code}: {e.read().decode(errors='replace')[:200]}")
        except Exception as e:
            raise Failure(f"{method} {path}: {e}")

    def start_server(self) -> None:
        if self.args.server_url:
            self.base_url = self.args.server_url
            if not self.app_url:
                self.app_url = self.args.server_url
            if re.match(r"^https?://(127\.0\.0\.1|localhost)(:|/|$)", self.app_url) and not self.is_emulator():
                raise SystemExit("localhost server URLs are not reachable from a physical phone; use adb reverse or pass --app-server-url")
            return
        if self.server_proc and self.server_proc.poll() is None:
            return
        go = shutil.which("go") or str(Path.home() / "tools/go/bin/go")
        if not Path(go).exists():
            raise SystemExit("Go toolchain not found; pass --server-url and --app-server-url")
        binary = self.artifacts / "agw-server"
        subprocess.run(
            [go, "build", "-o", str(binary), "./cmd/agw"],
            cwd=ROOT / "server",
            check=True,
            text=True,
            capture_output=True,
            timeout=180,
        )
        db = self.artifacts / "agw-verify.db"
        if db.exists() and not self._server_db_initialized:
            db.unlink()
        self._server_db_initialized = True
        log = self.server_log.open("a")
        env = os.environ.copy()
        env.update({
            "AGW_TOKEN": self.token,
            "AGW_ADDR": f"127.0.0.1:{self.port}",
            "AGW_DB": str(db),
            "AGW_TZ": "Asia/Shanghai",
        })
        self.server_proc = subprocess.Popen([str(binary)], stdout=log, stderr=log, text=True, env=env)
        self.base_url = f"http://127.0.0.1:{self.port}"
        if not self.app_url:
            if self.is_emulator():
                self.app_url = f"http://10.0.2.2:{self.port}"
            else:
                self.adb_cmd("reverse", f"tcp:{self.port}", f"tcp:{self.port}", check=False)
                self.app_url = f"http://127.0.0.1:{self.port}"
        deadline = time.time() + 10
        while time.time() < deadline:
            try:
                self.api("GET", "/api/v1/status", timeout=1)
                return
            except Exception:
                time.sleep(0.2)
        raise SystemExit(f"managed server did not start; see {self.server_log}")

    def stop_server(self) -> None:
        if self.server_proc and self.server_proc.poll() is None:
            self.server_proc.terminate()
            try:
                self.server_proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                self.server_proc.kill()
                self.server_proc.wait(timeout=5)

    def check(self, name: str, fn: Callable[[], str | None]) -> bool:
        start = time.time()
        try:
            detail = fn() or ""
            status = "PASS"
        except Exception as e:
            detail = str(e).strip().replace("\n", " | ")[:500]
            status = "FAIL"
        seconds = time.time() - start
        self.results.append(Result(name, status, detail, seconds))
        print(f"{status} {name}" + (f" — {detail}" if detail else ""), flush=True)
        return status == "PASS"

    def skip(self, name: str, reason: str) -> None:
        self.results.append(Result(name, "SKIP", reason, 0))
        print(f"SKIP {name} — {reason}", flush=True)

    def manual(self, name: str, reason: str) -> None:
        self.results.append(Result(name, "MANUAL", reason, 0))
        print(f"MANUAL {name} — {reason}", flush=True)

    # ---------- UI automation helpers ----------

    def ui_xml(self, retries: int = 3) -> ET.Element:
        last = ""
        for _ in range(retries):
            # `/data/local/tmp` 不经过共享外部存储；UI XML 可能含有设置页里的 token。
            # 每次用新文件名：uiautomator 失败时绝不能 cat 到上一轮的过期 UI 状态。
            path = f"/data/local/tmp/agw-ui-{time.time_ns()}.xml"
            out = self.shell(f"uiautomator dump {path} 2>&1", check=False)
            xml = self.shell(f"cat {path} 2>/dev/null; rm -f {path}", check=False)
            if "dumped to:" not in out:
                last = out.strip() or "uiautomator did not write a dump"
            elif xml.startswith("<?xml"):
                try:
                    return ET.fromstring(xml)
                except ET.ParseError as e:
                    last = str(e)
            time.sleep(0.4)
        raise Failure(f"uiautomator dump failed: {last or 'no XML'}")

    def nodes(self) -> list[ET.Element]:
        return list(self.ui_xml().iter("node"))

    def bounds_xy(self, node: ET.Element) -> tuple[int, int, int, int]:
        m = re.fullmatch(r"\[(\d+),(\d+)\]\[(\d+),(\d+)\]", node.get("bounds", ""))
        if not m:
            raise Failure(f"bad bounds: {node.get('bounds')}")
        return tuple(int(x) for x in m.groups())  # type: ignore[return-value]

    def center(self, node: ET.Element) -> tuple[int, int]:
        x1, y1, x2, y2 = self.bounds_xy(node)
        return (x1 + x2) // 2, (y1 + y2) // 2

    def node_texts(self) -> list[str]:
        return [n.get("text", "") for n in self.nodes() if n.get("text")]

    def find_text(self, aliases: str | Iterable[str], contains: bool = True) -> ET.Element:
        needles = [aliases] if isinstance(aliases, str) else list(aliases)
        for n in self.nodes():
            text = n.get("text", "")
            if not text:
                continue
            if any((needle in text) if contains else (needle == text) for needle in needles):
                return n
        raise Failure(f"text not found: {needles}; visible={self.node_texts()[-20:]}")

    def wait_text(self, aliases: str | Iterable[str], timeout: float = 8) -> ET.Element:
        deadline = time.time() + timeout
        last: Exception | None = None
        while time.time() < deadline:
            try:
                return self.find_text(aliases)
            except Exception as e:
                last = e
                time.sleep(0.4)
        raise Failure(f"text not visible within {timeout}s: {aliases}; {last}")

    def tap_node(self, node: ET.Element) -> None:
        x, y = self.center(node)
        self.shell(f"input tap {x} {y}")
        time.sleep(0.3)

    def tap_text(self, aliases: str | Iterable[str], timeout: float = 8) -> None:
        self.tap_node(self.wait_text(aliases, timeout))

    def swipe(self, x1: int, y1: int, x2: int, y2: int, duration_ms: int = 350) -> None:
        self.shell(f"input swipe {x1} {y1} {x2} {y2} {duration_ms}")
        time.sleep(0.4)

    def scroll_down(self) -> None:
        self.swipe(540, 1850, 540, 800, 350)

    def scroll_to_text(self, aliases: str | Iterable[str], max_swipes: int = 7, contains: bool = True) -> ET.Element:
        for _ in range(max_swipes + 1):
            try:
                return self.find_text(aliases, contains=contains)
            except Failure:
                self.scroll_down()
        raise Failure(f"text not found after scrolling: {aliases}")


    def node_on_screen(self, node: ET.Element, require_mostly_visible: bool = False) -> bool:
        try:
            x1, y1, x2, y2 = self.bounds_xy(node)
        except Failure:
            return False
        out = self.shell("wm size", check=False)
        m = re.search(r"(\d+)x(\d+)", out)
        height = int(m.group(2)) if m else 2400
        width = int(m.group(1)) if m else 1080
        if require_mostly_visible:
            return x1 >= 0 and y1 >= 0 and x2 <= width and y2 <= height
        return y2 >= 0 and y1 <= height and x2 >= 0 and x1 <= width

    def tap_exact_text(self, aliases: str | Iterable[str], timeout: float = 8) -> None:
        needles = [aliases] if isinstance(aliases, str) else list(aliases)
        deadline = time.time() + timeout
        while time.time() < deadline:
            try:
                matches = []
                for n in self.nodes():
                    if n.get("text", "") in needles and self.node_on_screen(n, require_mostly_visible=True):
                        matches.append(n)
                if not matches:
                    raise Failure(f"no on-screen exact match: {needles}")
                self.tap_node(matches[-1])
                return
            except Failure:
                time.sleep(0.3)
        raise Failure(f"exact text not tappable: {needles}")


    def tap_system_permission_allow(self, timeout: float = 4) -> bool:
        deadline = time.time() + timeout
        while time.time() < deadline:
            for n in self.nodes():
                if "permissioncontroller" in n.get("package", "") and n.get("text") in ("Allow", "ALLOW", "允许"):
                    self.tap_node(n)
                    return True
            time.sleep(0.3)
        return False

    def launch(self, wait: float = 1.5) -> None:
        self.shell("cmd statusbar collapse", check=False)
        self.shell(f"monkey -p {PKG} -c android.intent.category.LAUNCHER 1 >/dev/null 2>&1", check=False)
        time.sleep(wait)

    def relaunch(self) -> None:
        self.shell(f"am force-stop {PKG}", check=False)
        self.launch()

    def artifact_write(self, name: str, content: str) -> None:
        (self.artifacts / name).write_text(content)

    def screenshot(self, name: str) -> str:
        path = self.artifacts / name
        data = subprocess.check_output([self.adb, "-s", self.serial, "exec-out", "screencap", "-p"], timeout=10)
        path.write_bytes(data)
        return str(path)

    def edit_nodes(self) -> list[ET.Element]:
        return [n for n in self.nodes() if "EditText" in n.get("class", "")]

    def set_edit_text(self, index: int, text: str) -> None:
        edits = self.edit_nodes()
        if len(edits) <= index:
            raise Failure(f"EditText {index} missing; found {len(edits)}")
        self.tap_node(edits[index])
        # MOVE_HOME then repeated FORWARD_DEL. This avoids relying on cursor position.
        self.shell("input keyevent 122")
        delete_loop = "i=0; while [ $i -lt 45 ]; do input keyevent 112 >/dev/null 2>&1; i=$((i+1)); done"
        self.shell(delete_loop, timeout=20)
        escaped = text.replace(" ", "%s")
        self.shell_stdin(f"input text {shell_quote(escaped)}\n", timeout=10)
        time.sleep(0.4)


    def hide_keyboard_if_shown(self) -> None:
        if "mInputShown=true" not in self.shell("dumpsys input_method", check=False):
            return
        self.shell("input keyevent 4", check=False)
        deadline = time.time() + 3
        while time.time() < deadline:
            if "mInputShown=true" not in self.shell("dumpsys input_method", check=False):
                return
            time.sleep(0.2)

    def configure_connection(self, url: str, token: str) -> None:
        self.scroll_to_text(["Change", "修改"], contains=False)
        self.tap_exact_text(["Change", "修改"])
        self.wait_text(["Gateway address", "网关地址"])
        self.set_edit_text(0, url)
        self.set_edit_text(1, token)
        # 软键盘会遮住 AlertDialog 底部的 SAVE；先按键收起键盘，再点保存。
        # 键盘收起动画期间第一次点 SAVE 可能落到旧坐标。不能把「点过」当成「存上」：
        # 验证对话框真的关闭，没关闭就在当前布局上重试。
        for attempt in range(3):
            self.hide_keyboard_if_shown()
            self.tap_exact_text(["SAVE", "保存"])
            time.sleep(0.8)
            texts = self.node_texts()
            if "SAVE" not in texts and "保存" not in texts:
                return
        raise Failure("connection dialog did not close after SAVE; token rotation was not applied")

    def open_connection_dialog(self) -> None:
        self.scroll_to_text(["Change", "修改"], contains=False)
        self.tap_exact_text(["Change", "修改"])
        self.wait_text(["Gateway address", "网关地址"])

    def density(self) -> int:
        out = self.shell("wm density")
        m = re.search(r"(\d+)", out)
        if not m:
            raise Failure(f"cannot parse density: {out}")
        return int(m.group(1))

    def dp_bounds(self, node: ET.Element) -> tuple[float, float]:
        x1, y1, x2, y2 = self.bounds_xy(node)
        scale = self.density() / 160.0
        return (x2 - x1) / scale, (y2 - y1) / scale

    def service_active(self) -> bool:
        out = self.shell(f"dumpsys activity services {PKG}", check=False)
        return (
            "SignalService" in out
            and "isForeground=true" in out
            and "app=ProcessRecord" in out
            and bool(self.shell(f"pidof {PKG}", check=False).strip())
        )

    def wait_service(self, running: bool = True, timeout: float = 10) -> None:
        deadline = time.time() + timeout
        out = ""
        while time.time() < deadline:
            out = self.shell(f"dumpsys activity services {PKG}", check=False)
            if self.service_active() == running:
                return
            time.sleep(0.5)
        raise Failure(f"service running={running} not reached; dumpsys tail={out[-400:]}")

    def grant_notifications(self) -> None:
        self.shell(f"pm grant {PKG} android.permission.POST_NOTIFICATIONS", check=False)
        time.sleep(0.5)

    def revoke_notifications(self) -> None:
        self.shell(f"pm revoke {PKG} android.permission.POST_NOTIFICATIONS", check=False)
        time.sleep(0.5)

    def notification_dump(self) -> str:
        return self.shell("dumpsys notification --noredact", timeout=15, check=False)

    def wait_notification_shade_contains(self, text: str, timeout: float = 8) -> None:
        deadline = time.time() + timeout
        while time.time() < deadline:
            if text in self.notification_dump():
                return
            time.sleep(0.6)
        raise Failure(f"notification not present in system notification manager: {text}")

    def expand_notifications(self) -> None:
        # 长负例跑证期间屏幕可能超时熄灭； dumpsys 仍能证明通知在系统里，
        # 但 input tap 不会落到通知上。只在需要时唤醒/划开无凭据 keyguard。
        power = self.shell("dumpsys power", check=False)
        if "mWakefulness=Awake" not in power:
            self.shell("input keyevent 224", check=False)  # KEYCODE_WAKEUP
            time.sleep(0.5)
        trust = self.shell("dumpsys trust", check=False)
        if "deviceLocked=1" in trust:
            self.shell("input keyevent 82", check=False)  # KEYCODE_MENU: dismiss swipe keyguard
            time.sleep(0.5)
        self.shell("cmd statusbar expand-notifications", check=False)
        time.sleep(1.0)

    def collapse_notifications(self) -> None:
        self.shell("cmd statusbar collapse", check=False)
        time.sleep(0.5)

    def dismiss_notification_by_title(self, title: str) -> None:
        self.expand_notifications()
        node = self.wait_text(title, timeout=5)
        x1, y1, x2, y2 = self.bounds_xy(node)
        y = (y1 + y2) // 2
        self.swipe(620, y, 120, y, 260)
        time.sleep(1.0)
        self.collapse_notifications()

    # ---------- server helpers ----------

    def create_notification(self, title: str, priority: str = "urgent", policy: str = "immediate") -> str:
        payload = {
            "sourceAgent": "android-verify",
            "title": title,
            "body": f"verification body {now_ms()}",
            "priority": priority,
            "deliveryPolicy": policy,
            "targetDevice": self.device_id,
        }
        created = self.api("POST", "/api/v1/notifications", payload)
        notification = created.get("notification", created)
        nid = notification.get("id")
        if not nid:
            raise Failure(f"create notification response lacks id: {created}")
        return str(nid)

    def notification(self, nid: str) -> dict[str, Any]:
        body = self.api("GET", f"/api/v1/notifications/{nid}")
        return dict(body.get("notification", body))

    def wait_notification_pred(self, nid: str, pred: Callable[[dict[str, Any]], bool], timeout: float, description: str) -> dict[str, Any]:
        deadline = time.time() + timeout
        last: dict[str, Any] = {}
        while time.time() < deadline:
            last = self.notification(nid)
            if pred(last):
                return last
            time.sleep(1.5)
        raise Failure(
            f"notification {nid} did not satisfy {description} within {timeout}s; "
            f"state={last.get('state')} error={last.get('lastError')} attempts={last.get('attempts')}"
        )

    def wait_notification_state(self, nid: str, states: str | Iterable[str], timeout: float) -> dict[str, Any]:
        expected = {states} if isinstance(states, str) else set(states)
        deadline = time.time() + timeout
        seen: list[str] = []
        last: dict[str, Any] = {}
        while time.time() < deadline:
            last = self.notification(nid)
            state = str(last.get("state", ""))
            if not seen or seen[-1] != state:
                seen.append(state)
            if state in expected:
                last["_observed_states"] = seen
                return last
            time.sleep(1.5)
        raise Failure(
            f"notification {nid} did not reach {sorted(expected)} within {timeout}s; "
            f"last={last.get('state')} error={last.get('lastError')} attempts={last.get('attempts')} path={'->'.join(seen)}"
        )

    def force_poll_soon(self) -> None:
        # FLUSH causes one immediate tick, but production polling still applies the
        # documented 60-second interval.  The wait helpers therefore observe the next
        # eligible natural poll instead of bypassing the behavior being validated.
        self.shell(
            f"am startservice -n {PKG}/com.attentiongateway.android.service.SignalService "
            "-a com.attentiongateway.android.action.FLUSH >/dev/null 2>&1",
            check=False,
        )

    # ---------- checks ----------

    def install_fresh(self) -> str:
        apk = Path(self.args.apk).resolve()
        if not apk.exists():
            raise Failure(f"APK not found: {apk}")
        self.adb_cmd("install", "-r", str(apk), timeout=180)
        self._app_mutated = True
        # Defensively cancel old JobScheduler entries before wiping app data, so a
        # rerun cannot execute a stale watchdog registration from prior app data.
        self.shell(f"cmd jobscheduler cancel {PKG}", check=False)
        self.shell(f"pm clear {PKG}", check=False)
        self.launch()
        self.wait_text(["Stopped", "已停止"], timeout=10)
        return str(apk)

    def check_light_dark(self) -> str:
        self._night_mode = self.shell("cmd uimode night", check=False)
        self.shell("cmd uimode night no", check=False)
        self.relaunch()
        self.wait_text(["Stopped", "已停止"])
        light = self.screenshot("01-light.png")
        self.shell("cmd uimode night yes", check=False)
        self.relaunch()
        self.wait_text(["Stopped", "已停止"])
        dark = self.screenshot("02-dark.png")
        self.shell("cmd uimode night no", check=False)
        self.relaunch()
        return f"{Path(light).name}, {Path(dark).name}"

    def check_unconfigured_collection_guard(self) -> str:
        self.relaunch()
        self.wait_text(["Not configured", "未配置", "None", "无"], timeout=8)
        switches = [n for n in self.nodes() if n.get("package") == PKG and n.get("class", "").endswith("Switch")]
        if not switches:
            raise Failure("collection switch not found on fresh install")
        self.tap_node(switches[0])
        self.wait_text([
            "Set the gateway address and access token in Connection before starting collection.",
            "请先在「连接」里填好网关地址和访问凭证，再开始采集。",
        ], timeout=8)
        self.tap_exact_text(["OK", "确定"], timeout=5)
        time.sleep(0.8)
        if self.service_active():
            raise Failure("collection service started despite missing gateway configuration")
        switches = [n for n in self.nodes() if n.get("package") == PKG and n.get("class", "").endswith("Switch")]
        if switches and switches[0].get("checked") == "true":
            raise Failure("collection switch remained checked after configuration guard")
        return "empty default gateway is shown as unconfigured; collection stays off and service is not started"

    def check_fixed_status(self) -> str:
        self.relaunch()
        before = self.bounds_xy(self.wait_text(["Stopped", "已停止"]))
        for _ in range(3):
            self.scroll_down()
        after = self.bounds_xy(self.find_text(["Stopped", "已停止"]))
        if before != after:
            raise Failure(f"status bounds moved: {before} -> {after}")
        return str(before)


    def check_legacy_plaintext_token_migration(self) -> str:
        settings_path = f"/data/data/{PKG}/shared_prefs/agw_settings.xml"
        secret_path = f"/data/data/{PKG}/shared_prefs/agw_secrets.xml"
        self.shell(f"am force-stop {PKG}", check=False)
        time.sleep(0.8)
        current = self.shell(f"run-as {PKG} cat {settings_path}", check=False)
        if not current.startswith("<?xml"):
            current = "<?xml version='1.0' encoding='utf-8' standalone='yes' ?>\n<map>\n</map>\n"
        if 'name="token"' in current:
            raise Failure("plaintext token unexpectedly present before migration test")
        seeded = current.replace("</map>", f'    <string name="token">{self.token}</string>\n</map>')
        self.write_app_file(settings_path, seeded)
        self.launch()
        self.wait_text(["Stopped", "已停止"], timeout=10)
        after = self.shell(f"run-as {PKG} cat {settings_path}", check=False)
        if 'name="token"' in after:
            raise Failure("legacy plaintext token key was not removed after migration")
        secrets_xml = self.shell(f"run-as {PKG} cat {secret_path}", check=False)
        encrypted_entries = [
            line for line in secrets_xml.splitlines()
            if "<string name=" in line and "__androidx_security_crypto" not in line
        ]
        if not encrypted_entries:
            raise Failure("legacy plaintext token was removed but no encrypted token entry appeared")
        return "legacy plaintext token migrated to encrypted storage and plaintext key removed"

    def check_wrong_then_correct_connection(self) -> str:
        self.relaunch()
        bad_port = self.port + 17
        bad_url = f"http://10.0.2.2:{bad_port}" if self.is_emulator() else f"http://127.0.0.1:{bad_port}"
        self.configure_connection(bad_url, self.token)
        self.tap_exact_text(["Test connection", "测试连接"])
        self.wait_text(["Can't reach the gateway", "连不上网关"], timeout=12)
        self.configure_connection(self.app_url or "", self.token)
        self.tap_exact_text(["Test connection", "测试连接"])
        self.wait_text(["Connected", "连接成功"], timeout=12)
        return "wrong address rejected; correct address connected"

    def check_wrong_token(self) -> str:
        self.configure_connection(self.app_url or "", "wrong-token")
        self.tap_exact_text(["Test connection", "测试连接"])
        self.wait_text(["Authentication failed", "认证失败"], timeout=12)
        self.configure_connection(self.app_url or "", self.token)
        return "HTTP 401/403 explained as token failure"


    def check_blank_token(self) -> str:
        self.configure_connection(self.app_url or "", "")
        self.tap_exact_text(["Test connection", "测试连接"])
        self.wait_text(["Authentication failed", "认证失败"], timeout=12)
        self.configure_connection(self.app_url or "", self.token)
        return "blank token is treated as authentication failure, not a network error"

    def check_token_masking(self) -> str:
        self.open_connection_dialog()
        edits = self.edit_nodes()
        if len(edits) < 2:
            raise Failure("token field missing")
        token_text = edits[1].get("text", "")
        if self.token in token_text:
            raise Failure("token is visible before pressing Show")
        self.tap_exact_text(["Show", "显示"])
        edits = self.edit_nodes()
        if self.token not in edits[1].get("text", ""):
            raise Failure(f"token not visible after Show: {edits[1].get('text')!r}")
        self.tap_exact_text(["Hide", "隐藏"])
        edits = self.edit_nodes()
        if self.token in edits[1].get("text", ""):
            raise Failure("token still visible after Hide")
        self.tap_exact_text(["CANCEL", "取消"])
        return "masked -> visible -> masked"


    def check_token_persistence_and_encryption(self) -> str:
        self.relaunch()
        self.open_connection_dialog()
        edits = self.edit_nodes()
        if len(edits) < 2 or not edits[1].get("text"):
            raise Failure("token is empty after process restart")
        hint_values = ["Required", "必填"]
        if any(h in edits[1].get("text", "") for h in hint_values):
            raise Failure("token did not persist after process restart")
        self.tap_exact_text(["CANCEL", "取消"])
        settings = self.shell(
            f"run-as {PKG} cat /data/data/{PKG}/shared_prefs/agw_settings.xml",
            check=False,
        )
        secrets_xml = self.shell(
            f"run-as {PKG} cat /data/data/{PKG}/shared_prefs/agw_secrets.xml",
            check=False,
        )
        if not secrets_xml.startswith("<?xml"):
            raise Failure("encrypted shared preferences file missing or unreadable")
        if self.token in settings or self.token in secrets_xml:
            raise Failure("plaintext token found in shared preferences")
        if 'name="token"' in settings:
            raise Failure("legacy plaintext token key remains in agw_settings.xml")
        return "token survives process restart and is not plaintext on disk"


    def check_tampered_token_store_recovers(self) -> str:
        path = f"/data/data/{PKG}/shared_prefs/agw_secrets.xml"
        original = self.shell(f"run-as {PKG} cat {path}", check=False)
        if not original.startswith("<?xml"):
            raise Failure("encrypted shared preferences file missing before tamper test")
        lines = original.splitlines()
        changed = False
        for i, line in enumerate(lines):
            if "<string name=" in line and "__androidx_security_crypto" not in line:
                # Corrupt one ciphertext character while keeping well-formed XML.
                if ">A" not in line:
                    lines[i] = line.replace(">", ">A", 1)
                else:
                    lines[i] = line.replace(">A", ">B", 1)
                changed = True
                break
        if not changed:
            raise Failure("no encrypted token entry found to corrupt")
        corrupted = "\n".join(lines) + "\n"
        self.write_app_file(path, corrupted)
        self.relaunch()
        self.wait_text(["couldn't be decrypted", "无法解密"], timeout=10)
        self.tap_exact_text(["OK", "确定", "好"])
        self.open_connection_dialog()
        edits = self.edit_nodes()
        if len(edits) < 2 or self.token in edits[1].get("text", ""):
            raise Failure("corrupted token was still used")
        self.tap_exact_text(["CANCEL", "取消"])
        self.configure_connection(self.app_url or "", self.token)
        return "tampered ciphertext is cleared without crashing; user is prompted and token can be re-entered"

    def check_touch_targets(self) -> str:
        self.relaunch()
        measured: dict[tuple[str, str], tuple[float, float]] = {}

        def collect_visible() -> None:
            for n in self.nodes():
                cls = n.get("class", "")
                text = n.get("text", "")
                if not (cls.endswith("Button") or cls.endswith("Switch") or "EditText" in cls):
                    continue
                x1, y1, x2, y2 = self.bounds_xy(n)
                # uiautomator clips partially visible nodes to the scroll viewport;
                # clipped bounds are not the control's real touch target.
                if y1 < 340 or y2 > 2300:
                    continue
                key = (cls, text)
                measured[key] = tuple(max(a, b) for a, b in zip(measured.get(key, (0.0, 0.0)), self.dp_bounds(n)))  # type: ignore[assignment]

        for _ in range(7):
            collect_visible()
            self.scroll_down()

        self.relaunch()
        self.open_connection_dialog()
        collect_visible()
        self.tap_exact_text(["CANCEL", "取消"])

        failures = []
        for (cls, text), (w, h) in measured.items():
            if w < 47.5 or h < 47.5:
                failures.append(f"{text or cls}={w:.1f}x{h:.1f}dp")
        if failures:
            raise Failure("; ".join(failures))
        return f"{len(measured)} fully visible controls are at least 48dp"

    def check_max_font(self) -> str:
        self._font_scale = self.shell("settings get system font_scale", check=False).strip() or "1.0"
        self.shell("settings put system font_scale 2.0")
        self.relaunch()
        self.wait_text(["Collection", "采集"], timeout=10)
        label = self.find_text(["Collect activity", "采集活动"])
        x1, _, x2, _ = self.bounds_xy(label)
        if x2 - x1 < 180:
            raise Failure(f"label is squeezed at max font: width={x2-x1}px")
        shot = self.screenshot("03-max-font.png")
        self.shell(f"settings put system font_scale {self._font_scale}")
        self.relaunch()
        return Path(shot).name

    def set_app_locale(self, locales: str) -> None:
        self.shell(f"cmd locale set-app-locales {PKG} --locales {locales}", check=False)
        self._app_locale_was_set = True

    def check_language_switch(self) -> str:
        self.set_app_locale("zh-CN")
        self.relaunch()
        self.wait_text(["已停止", "停止"], timeout=8)
        self.wait_text(["采集"], timeout=8)
        zh = self.screenshot("04-chinese.png")
        self.set_app_locale("en-US")
        self.relaunch()
        self.wait_text(["Stopped"], timeout=8)
        self.wait_text(["Collection"], timeout=8)
        en = self.screenshot("05-english.png")
        self.shell(f"cmd locale set-app-locales {PKG} --locales ''", check=False)
        return f"{Path(zh).name}, {Path(en).name}"

    # ---------- 连点去重 / 通道语言残留（VERIFICATION.md L75/L84 的自动化） ----------

    def agw_channel_names(self) -> dict[str, str]:
        """dumpsys 里本应用通知通道的 id -> 名称前缀（dumpsys 会截断长名称，
        但中英文首字符足以区分语言）。"""
        out = self.shell("dumpsys notification", check=False)
        names: dict[str, str] = {}
        for m in re.finditer(r"mId='(agw_[^']*)', mName=([^,]{1,20})", out):
            names[m.group(1)] = m.group(2).strip()
        if not names:
            raise Failure("no agw_* notification channels found in dumpsys notification")
        return names

    @staticmethod
    def name_language(name: str) -> str:
        if not name:
            return "unknown"
        return "zh" if ord(name[0]) > 0x2E7F else "en"

    def check_channel_names_follow_language_switch(self) -> str:
        """VERIFICATION.md L84「切语言后通知/通道无残留」的自动化断言。

        平台事实（本 harness 实证，API 34 emulator）：同名重建通道**会**更新名称
        和描述——只有 importance 等行为字段锁定。所以「通道名创建后不可变」不是
        不验的理由，正确的行为是语言切换后通道名跟着变。

        反空转设计：整个切换过程**不重启应用进程**（断言 PID 不变）。如果断言
        在进程重启后才绿，那绿的是 Application.onCreate 的旧路径，证明不了
        运行时切换这条链路。
        """
        self.set_app_locale("zh-CN")
        self.relaunch()
        self.wait_text(["采集"], timeout=8)
        zh_names = self.agw_channel_names()
        zh_langs = {self.name_language(n) for n in zh_names.values()}
        if zh_langs != {"zh"}:
            raise Failure(f"channels not uniformly Chinese after zh launch: {zh_names}")

        pid_before = self.shell(f"pidof {PKG}", check=False).strip()
        if not pid_before:
            raise Failure("app process not running before runtime language switch")
        # 运行时切换：不杀进程、不 relaunch。系统给存活进程发配置变更、重建 Activity。
        self.set_app_locale("en-US")
        deadline = time.time() + 15
        en_names: dict[str, str] = {}
        while time.time() < deadline:
            time.sleep(1.0)
            en_names = self.agw_channel_names()
            if all(self.name_language(n) == "en" for n in en_names.values()):
                break
        pid_after = self.shell(f"pidof {PKG}", check=False).strip()
        if pid_before != pid_after:
            raise Failure(
                f"app process restarted during locale switch (pid {pid_before} -> {pid_after}); "
                "test cannot distinguish runtime update from cold-start recreation"
            )
        bad = {k: v for k, v in en_names.items() if self.name_language(v) != "en"}
        if bad:
            raise Failure(
                f"channel names did not follow runtime language switch (process unchanged, pid {pid_before}): "
                f"still non-English {bad}; all={en_names}"
            )
        self.shell(f"cmd locale set-app-locales {PKG} --locales ''", check=False)
        return f"all {len(en_names)} agw_* channels switched zh->en in the same process (pid {pid_before})"

    def check_test_connection_dedup(self) -> str:
        """VERIFICATION.md L75「连点不重复」的自动化断言。

        判定观测量是 **server 侧请求计数**（健康检查+状态探测），不是 UI 表象——
        「点了 5 次只有 1 条」必须证明是因为去重，而不是另外 4 次失败：
        先用单击建立基线（单击真的产生 2 个请求），再连点 5 次要求增量相同。
        mock 响应延迟 2.5s，保证连点落在在飞窗口内；若去重失效，5 次点击
        会产生 ~5 倍请求，信号强、无歧义。负对照（去掉守卫的变异构建）见
        --include-mutation 与本文件头部说明。
        """
        mock = CountingTestServer(delay_seconds=2.5)
        mock.start()
        try:
            url = f"http://10.0.2.2:{mock.port}" if self.is_emulator() else f"http://127.0.0.1:{mock.port}"
            self.relaunch()
            self.configure_connection(url, self.token)
            # 单击基线：证明点击真的落到按钮、请求真的成功发出并被计数
            self.scroll_to_text(["Test connection", "测试连接"], contains=False)
            baseline = mock.counts()
            self.tap_exact_text(["Test connection", "测试连接"])
            self.wait_text(["Connected", "连接成功", "Can't reach", "连不上"], timeout=15)
            after_single = mock.counts()
            d_h = after_single["healthz"] - baseline["healthz"]
            d_s = after_single["status"] - baseline["status"]
            if d_h != 1 or d_s != 1:
                raise Failure(
                    f"single-click baseline broken: healthz +{d_h}, status +{d_s} (expected +1/+1); "
                    "cannot distinguish dedup from click/request failure"
                )

            # 连点 5 次：一次 adb shell 里连续 input tap，间隔 ~50ms，全落在在飞窗口内
            btn = self.find_text(["Test connection", "测试连接"], contains=False)
            x, y = self.center(btn)
            before_rapid = mock.counts()
            taps = "; ".join([f"input tap {x} {y}"] * 5)
            self.shell(taps)
            # 等足够久：任何被误放的额外测试都有时间完成并计数
            time.sleep(6)
            after_rapid = mock.counts()
            rh = after_rapid["healthz"] - before_rapid["healthz"]
            rs = after_rapid["status"] - before_rapid["status"]
            if rh > 1 or rs > 1:
                raise Failure(
                    f"rapid-click dedup violated: 5 rapid clicks produced healthz +{rh}, status +{rs} "
                    f"(expected at most +1/+1 — the in-flight test only)"
                )
            if rh == 0 and rs == 0:
                raise Failure(
                    "rapid clicks produced zero requests — even the initial in-flight test is missing; "
                    "the test cannot tell dedup from total failure"
                )
            return f"single click=+1/+1; 5 rapid clicks=+{rh}/+{rs} (in-flight window 2.5s, server-counted)"
        finally:
            mock.stop()
            # 恢复真实 server 配置，后续检查不受影响
            try:
                self.configure_connection(self.app_url or "", self.token)
            except Exception:
                pass

    def start_collection(self) -> None:
        self.relaunch()
        switches = [n for n in self.nodes() if n.get("class", "").endswith("Switch")]
        if not switches:
            self.scroll_to_text(["Collect activity", "采集活动"])
            switches = [n for n in self.nodes() if n.get("class", "").endswith("Switch")]
        if not switches:
            raise Failure("collection switch not found")
        if switches[0].get("checked") != "true":
            self.tap_node(switches[0])
            time.sleep(0.8)
            # Android 13+ runtime notification permission prompt.  Do not tap a
            # same-named app button while the system dialog is still appearing.
            self.tap_system_permission_allow(timeout=4)
        self.wait_service(True, timeout=12)
        self.wait_text(["Collecting", "采集运行中", "运行中"], timeout=12)
        self.wait_notification_shade_contains("Attention Gateway", timeout=8)

    def capture_device_id(self) -> None:
        self.launch()
        self.scroll_to_text(["Device ID", "设备 ID"])
        for text in self.node_texts():
            if text.startswith("android-"):
                self.device_id = text
                return
        raise Failure("device id not visible in UI")

    def check_presence_contribution_display(self) -> str:
        if not self.device_id:
            raise Failure("device id was not captured")
        deadline = time.time() + 75
        expected_weight = None
        expected_reason = ""
        while time.time() < deadline:
            status = self.api("GET", "/api/v1/status", timeout=5)
            contributions = status.get("deviceContributions")
            if isinstance(contributions, list):
                mine = next((c for c in contributions if c.get("deviceId") == self.device_id), None)
                if mine and isinstance(mine.get("weight"), (int, float)) and mine.get("weight", 0) > 0:
                    expected_weight = int(float(mine["weight"]) * 100 + 0.5)
                    expected_reason = str(mine.get("contributionReason") or "")
                    break
            time.sleep(2)
        if expected_weight is None:
            raise Failure("server did not report a positive-weight contribution for this Android device")

        self.launch()
        self.scroll_to_text(["This device's influence", "本机对判断的影响"])
        deadline = time.time() + 75
        visible = ""
        while time.time() < deadline:
            texts = self.node_texts()
            visible = " | ".join(texts[-35:])
            for prefix in ("Weight ", "权重 "):
                for text in texts:
                    if text.startswith(prefix) and f"{expected_weight}%" in text:
                        reason_visible = any(
                            phrase in text
                            for phrase in (
                                "decides the current state", "contributes to confidence", "triggers the meeting override", "triggers the focus override",
                                "used as the sleep fallback", "used as evidence that you are away",
                                "决定当前状态", "参与置信度计算", "触发会议覆盖", "触发专注覆盖", "作为睡眠兜底", "作为用户不在场的证据",
                            )
                        )
                        if reason_visible:
                            return f"server weight={expected_weight}% reason={expected_reason}; UI shows localized weight and contribution reason"
            time.sleep(2)
        raise Failure(f"positive contribution not shown in diagnostics; visible={visible}")

    def check_service_and_reinstall_restore(self) -> str:
        self.wait_service(True)
        self.adb_cmd("install", "-r", str(Path(self.args.apk).resolve()), timeout=180)
        self.wait_service(True, timeout=20)
        return "foreground service survives reinstall through MY_PACKAGE_REPLACED"


    def check_keepalive_ui_refresh(self) -> str:
        self.shell(f"appops set {PKG} android:get_usage_stats deny", check=False)
        self.relaunch()
        self.scroll_to_text(["Usage access", "使用情况访问"])
        self.wait_text(["Without it only lock state", "不开的话只知道锁没锁屏"], timeout=5)
        button = None
        for _ in range(4):
            nodes = self.nodes()
            usage_index = None
            for i, n in enumerate(nodes):
                if n.get("text") in ("Usage access", "使用情况访问"):
                    usage_index = i
                    break
            if usage_index is not None:
                for n in nodes[usage_index + 1:]:
                    if n.get("class", "").endswith("Button") and self.node_on_screen(n):
                        button = n
                        break
            if button is not None:
                break
            self.scroll_down()
        if button is None:
            raise Failure("usage row action button missing")
        self.tap_node(button)
        time.sleep(1.0)
        self.shell(f"appops set {PKG} android:get_usage_stats allow", check=False)
        self.shell("input keyevent 4", check=False)
        time.sleep(1.0)
        self.launch(wait=0.8)
        self.scroll_to_text(["Usage access", "使用情况访问"])
        self.wait_text(["The gateway can tell which app", "网关能知道你当前在用哪个应用"], timeout=8)
        return "usage-access row refreshes after returning from system settings"

    def check_keepalive_permissions(self) -> str:
        self.grant_notifications()
        self.shell(f"appops set {PKG} android:get_usage_stats allow", check=False)
        self.shell(f"cmd deviceidle whitelist +{PKG}", check=False)
        time.sleep(1)
        appops = self.shell(f"appops get {PKG} android:get_usage_stats", check=False)
        whitelist = self.shell("cmd deviceidle whitelist", check=False)
        notif = self.notification_dump()
        missing = []
        if "allow" not in appops:
            missing.append("usage access")
        if PKG not in whitelist:
            missing.append("battery whitelist")
        if PKG not in notif:
            missing.append("notification runtime state")
        if missing:
            raise Failure(", ".join(missing))
        return "notification permission, usage access and battery exemption are observable via adb"



    def watchdog_job_id(self) -> str:
        # Production uses one fixed JobScheduler id for the direct watchdog job.
        return "42001"

    def ensure_adb_root(self) -> None:
        # adb root can briefly disconnect; tolerate the reconnect delay.
        subprocess.run([self.adb, "-s", self.serial, "root"], text=True, capture_output=True, timeout=10)
        subprocess.run([self.adb, "-s", self.serial, "wait-for-device"], text=True, capture_output=True, timeout=15)
        time.sleep(2)
        uid = self.shell("id -u", check=False).strip()
        if uid != "0":
            raise Failure(f"adb root is unavailable on this emulator image (id -u={uid!r})")

    def check_jobscheduler_watchdog(self) -> str:
        if not self.is_emulator():
            raise Failure("watchdog service manipulation requires adb root on the stock emulator")
        # SignalService 是 exported=false，shell uid 不能 stop 它；Android 只允许
        # root/system 访问未导出组件。这里 root 只改变测试设备的操作权限，
        # 被验证的仍是生产 JobScheduler 执行路径。
        self.ensure_adb_root()
        job_id = self.watchdog_job_id()
        state = self.shell(f"cmd jobscheduler get-job-state {PKG} {job_id}", check=False)
        if not re.search(r"pending|active|ready|waiting", state):
            raise Failure(f"watchdog job {job_id} is not scheduled: {state!r}")
        out = self.shell("dumpsys jobscheduler", timeout=15, check=False)
        match = re.search(
            rf"^\s*JOB #\S+/{re.escape(job_id)}: \S+ {re.escape(PKG)}/com\.attentiongateway\.android\.keepalive\.KeepAliveJobService$",
            out,
            re.M,
        )
        if not match:
            raise Failure(f"watchdog job {job_id} is known to the app but absent from active JobScheduler entries")
        window = out[match.start():match.start() + 1400]
        if "PERIODIC: interval=+15m0s0ms" not in window:
            raise Failure("watchdog job is not the documented 15-minute periodic job")

        def row_window() -> str:
            dump = self.shell("dumpsys jobscheduler", timeout=15, check=False)
            row = re.search(
                rf"^\s*JOB #\S+/{re.escape(job_id)}: \S+ {re.escape(PKG)}/com\.attentiongateway\.android\.keepalive\.KeepAliveJobService$",
                dump,
                re.M,
            )
            return dump[row.start():row.start() + 1800] if row else ""

        def last_success(window_text: str) -> str:
            found = re.search(r"Last successful run: ([^\n]+)", window_text)
            return found.group(1).strip() if found else ""

        before = last_success(window)
        self.shell(f"cmd jobscheduler run -f {PKG} {job_id}", check=False)
        deadline = time.time() + 10
        while time.time() < deadline:
            current_window = row_window()
            current = last_success(current_window)
            if current and current != before:
                break
            time.sleep(0.5)
        else:
            raise Failure("watchdog job is scheduled but a forced production-path execution did not complete")
        # JobService 的 last-success 只说明 onStartJob 返回/结束，不保证它异步发出的
        # startService 已经落到 ServiceRecord。先等这次启动稳定，否则紧跟的 stopservice
        # 可能和尚未送达的 start 命令赛跑，把启动竞态误报成看门狗失败。
        self.wait_service(True, timeout=10)

        # A bare ``am stopservice`` is deliberately different from the app's STOP
        # action: it stops the service without clearing the persisted collection
        # intent.  That creates the exact watchdog condition (user intent on,
        # service absent) and proves onStartJob really can restart SignalService.
        self.shell(
            f"am stopservice -n {PKG}/com.attentiongateway.android.service.SignalService >/dev/null 2>&1",
            check=False,
        )
        self.wait_service(False, timeout=6)
        self.shell(f"cmd jobscheduler run -f {PKG} {job_id}", check=False)
        self.wait_service(True, timeout=15)
        return (
            f"JobScheduler watchdog job {job_id} is scheduled; forced execution completed "
            "and restarted a stopped collection service"
        )

    def check_boot_receiver_enabled(self) -> str:
        out = self.shell(f"dumpsys package {PKG}", timeout=15, check=False)
        if "BootReceiver" not in out or "android.intent.action.BOOT_COMPLETED" not in out:
            raise Failure("boot receiver or BOOT_COMPLETED intent filter not present in package dump")
        if "disabled" in out.lower() and re.search(r"BootReceiver[^\n]*disabled", out, re.I):
            raise Failure("boot receiver is disabled")
        return "receiver is registered/enabled; this is not proof of an OEM autostart whitelist"

    def check_reboot_auto_recovery(self) -> str:
        if not self.is_emulator():
            raise Failure("reboot check is emulator-only")
        if not self.service_active():
            raise Failure("foreground service is not active before reboot")
        before = set(self.shell(f"pidof {PKG}", check=False).split())
        # 清掉历史 boot 日志；否则重复验收时不能把本次 BOOT_COMPLETED 和上一次混在一起。
        clear_log = self.shell("logcat -c 2>&1", check=False).strip()
        if clear_log:
            raise Failure(f"could not clear emulator logcat before reboot evidence capture: {clear_log}")
        subprocess.run([self.adb, "-s", self.serial, "reboot"], text=True, capture_output=True, timeout=8)
        subprocess.run([self.adb, "-s", self.serial, "wait-for-device"], text=True, capture_output=True, timeout=100)
        deadline = time.time() + 100
        booted = ""
        while time.time() < deadline:
            booted = self.shell("getprop sys.boot_completed", check=False).strip()
            if booted == "1":
                break
            time.sleep(1)
        if booted != "1":
            raise Failure("emulator did not finish booting within 100s")
        self.wait_service(True, timeout=75)
        deadline = time.time() + 10
        boot_log = ""
        while time.time() < deadline:
            boot_log = self.shell("logcat -d -s AgwBoot:V 2>&1", check=False)
            if "android.intent.action.BOOT_COMPLETED" in boot_log and "采集开关=true" in boot_log:
                break
            time.sleep(0.5)
        else:
            raise Failure(f"service recovered after reboot, but BootReceiver BOOT_COMPLETED log was not observed: {boot_log[-300:]}")
        after = set(self.shell(f"pidof {PKG}", check=False).split())
        new_pids = sorted(after - before)
        return f"BootReceiver observed BOOT_COMPLETED and recreated foreground service after real emulator reboot; pid {new_pids[0] if new_pids else 'unknown'}"

    def device_last_seen(self) -> datetime:
        data = self.api("GET", "/api/v1/devices", timeout=4)
        for device in data.get("devices", []):
            if device.get("deviceId") == self.device_id:
                raw = device.get("lastSeenAt", "")
                try:
                    return parse_rfc3339(raw)
                except ValueError:
                    break
        raise Failure(f"device {self.device_id} has no server-visible lastSeenAt")

    def check_locked_screen_soak(self) -> str:
        if not self.is_emulator():
            raise Failure("credential-mutating lock-screen soak is emulator-only")
        if not self.device_id:
            raise Failure("device id was not captured")
        trust = self.shell("dumpsys trust", check=False)
        if "deviceLocked=1" in trust:
            raise Failure("emulator already has a lock credential; refusing to mutate it")
        pin = "0000"
        pin_set = False
        woke = True
        disabled_before = "true" in self.shell("cmd lock_settings get-disabled 2>&1", check=False).lower()
        try:
            out = self.shell(f"cmd lock_settings set-pin {pin} 2>&1", check=False)
            if "Pin set" not in out:
                raise Failure(f"could not set temporary emulator PIN: {out}")
            pin_set = True
            self.shell("input keyevent 224", check=False)  # KEYCODE_WAKEUP
            time.sleep(0.8)
            before = self.device_last_seen()
            self.shell("input keyevent 223", check=False)  # KEYCODE_SLEEP
            deadline = time.time() + 8
            while time.time() < deadline:
                power = self.shell("dumpsys power", check=False)
                trust = self.shell("dumpsys trust", check=False)
                if "mWakefulness=Asleep" in power and "deviceLocked=1" in trust:
                    break
                time.sleep(0.4)
            else:
                raise Failure("emulator did not enter asleep+deviceLocked state")
            woke = False

            started = time.time()
            deadline = started + 15 * 60
            samples = 0
            while time.time() < deadline:
                if not self.service_active():
                    self.artifact_write("locked-soak-services.txt", self.shell(f"dumpsys activity services {PKG}", check=False))
                    raise Failure("foreground service disappeared during locked-screen soak")
                samples += 1
                time.sleep(min(30, max(1, deadline - time.time())))

            after = self.device_last_seen()
            if after <= before:
                raise Failure(f"server lastSeenAt did not advance during soak: before={before.isoformat()} after={after.isoformat()}")
            return f"service stayed foreground for 15 minutes asleep+locked; server heartbeat advanced ({samples} samples)"
        finally:
            if not woke:
                self.shell("input keyevent 224", check=False)
                time.sleep(0.8)
            if pin_set:
                clear = self.shell(f"cmd lock_settings clear --old {pin} 2>&1", check=False)
                if "cleared" not in clear.lower():
                    raise Failure(f"temporary emulator PIN could not be cleared: {clear}")
                if disabled_before:
                    self.shell("cmd lock_settings set-disabled true", check=False)

    def check_process_death_restart(self) -> str:
        if not self.is_emulator():
            raise Failure("rooted process kill check is emulator-only")
        self.ensure_adb_root()
        # Repeated harness runs would otherwise hit Android's exponential crashed-service
        # backoff and measure test history instead of the recovery path. This emulator-only
        # setting is restored in finally.
        self.shell(f"cmd activity service-restart-backoff disable {PKG}", check=False)
        try:
            before = set(self.shell(f"pidof {PKG}", check=False).split())
            if not before:
                raise Failure("app process not running before SIGKILL")
            pid = sorted(before)[0]
            self.shell(f"kill -9 {pid}", check=False)

            # SIGKILL looks like a crash, not like low-memory reclaim. Give START_STICKY
            # a bounded chance, then execute the already-scheduled watchdog job once as
            # a controlled substitute for waiting its 15-minute period.
            deadline = time.time() + 25
            while time.time() < deadline:
                time.sleep(1)
                now = set(self.shell(f"pidof {PKG}", check=False).split())
                if now - before and self.service_active():
                    return f"stock START_STICKY recreated process after SIGKILL; pid {sorted(now - before)[0]}"

            try:
                job_id = self.watchdog_job_id()
            except Failure as e:
                raise Failure(f"process did not restart and watchdog job id could not be read: {e}")
            self.shell(f"cmd jobscheduler run -f {PKG} {job_id}", check=False)
            deadline = time.time() + 35
            while time.time() < deadline:
                time.sleep(1)
                now = set(self.shell(f"pidof {PKG}", check=False).split())
                if now - before and self.service_active():
                    return f"SIGKILLed process recovered when scheduled watchdog job executed; pid {sorted(now - before)[0]}"
            self.artifact_write("sigkill-services.txt", self.shell(f"dumpsys activity services {PKG}", check=False))
            self.artifact_write("sigkill-jobs.txt", self.shell("dumpsys jobscheduler", timeout=15, check=False)[-12000:])
            raise Failure("neither START_STICKY nor force-run watchdog restored service after SIGKILL")
        finally:
            self.shell(f"cmd activity service-restart-backoff enable {PKG}", check=False)

    def e2e_normal_delivery_and_dismiss(self) -> str:
        title = f"AGW-E2E-DISMISS-{now_ms()}"
        nid = self.create_notification(title)
        self.force_poll_soon()
        # A notification created just after a poll can wait one 60-second poll
        # interval plus up to one 20-second active heartbeat before the next check.
        item = self.wait_notification_state(nid, "delivered", timeout=100)
        self.wait_notification_shade_contains(title, timeout=8)
        self.dismiss_notification_by_title(title)
        item2 = self.wait_notification_state(nid, "dismissed", timeout=25)
        return f"delivered then dismissed; observed {'->'.join(item2.get('_observed_states', []))}; attempts={item.get('attempts')}"

    def e2e_permission_toggle(self) -> str:
        self.revoke_notifications()
        title = f"AGW-E2E-PERM-{now_ms()}"
        nid = self.create_notification(title)
        self.force_poll_soon()
        self.wait_notification_pred(
            nid,
            lambda item: item.get("state") in ("queued", "scheduled")
            and int(item.get("attempts") or 0) > 0
            and "permission" in str(item.get("lastError", "")),
            timeout=100,
            description="permission-failed requeue",
        )
        self.grant_notifications()
        self.force_poll_soon()
        delivered = self.wait_notification_state(nid, "delivered", timeout=115)
        self.wait_notification_shade_contains(title, timeout=8)
        return f"failed ACK requeued, then delivered after grant; attempts={delivered.get('attempts')}"


    def e2e_network_reconnect(self) -> str:
        # 先用一条 warmup 通知建立确定的新鲜 poll watermark。这样断网/恢复发生在
        # 60 秒亮屏周期内，后面的快速 delivered 不可能来自自然轮询。
        warmup_title = f"AGW-E2E-WIFI-WARM-{now_ms()}"
        warmup_id = self.create_notification(warmup_title)
        self.force_poll_soon()
        self.wait_notification_state(warmup_id, "delivered", timeout=100)
        self.wait_notification_shade_contains(warmup_title, timeout=8)

        self._network_disabled = True
        self.set_network_enabled(False)
        # 离线划掉 warmup：dismissed ACK 必须先留在本地 outbox，server 不能提前收到。
        self.dismiss_notification_by_title(warmup_title)
        time.sleep(2)
        outbox = self.shell(f"run-as {PKG} cat /data/data/{PKG}/files/outbox.json", check=False)
        if warmup_id not in outbox or "dismissed" not in outbox:
            raise Failure("offline dismissal was not queued in the local outbox before reconnect")
        warmup_offline = self.notification(warmup_id)
        if warmup_offline.get("state") != "delivered":
            raise Failure(f"offline dismissal reached server before reconnect: {warmup_offline.get('state')}")
        title = f"AGW-E2E-WIFI-{now_ms()}"
        nid = self.create_notification(title)
        self.force_poll_soon()
        time.sleep(8)
        offline = self.notification(nid)
        if offline.get("state") not in ("queued", "scheduled"):
            raise Failure(f"notification changed while device network was off: {offline.get('state')}")
        self.set_network_enabled(True)
        self._network_disabled = False

        # warmup 刚建立过 poll watermark，60 秒亮屏周期此刻必然还未到期。
        # 这里不主动 FLUSH/改 watermark：20 秒内 warmup ACK 送达且新通知 delivered，
        # 只能来自网络恢复回调的强制补发/补拉，而不是碰巧等到下一轮自然轮询。
        warm = self.wait_notification_state(warmup_id, "dismissed", timeout=20)
        item = self.wait_notification_state(nid, "delivered", timeout=20)
        self.wait_notification_shade_contains(title, timeout=8)
        return (
            "queued through device network outage; network-recovery callback flushed offline ACK and pulled within 20s; "
            f"warm attempts={warm.get('attempts')}, new attempts={item.get('attempts')}"
        )

    def e2e_server_outage(self) -> str:
        if self.args.server_url:
            raise Failure("requires managed server; use without --server-url")
        # On emulator, hold the device offline while creating the notification.  That
        # makes the setup deterministic: the client cannot claim it before the server
        # goes down, so a later delivered state must mean recovery after restart.
        isolate_network = self.is_emulator()
        if isolate_network:
            self._network_disabled = True
            self.set_network_enabled(False)
        title = f"AGW-E2E-NET-{now_ms()}"
        nid = self.create_notification(title)
        initial = self.notification(nid)
        if initial.get("state") not in ("queued", "scheduled"):
            raise Failure(f"notification left queue before outage setup: {initial.get('state')}")
        self.stop_server()
        if isolate_network:
            self.set_network_enabled(True)
            self._network_disabled = False
        self.force_poll_soon()
        time.sleep(8)
        self.start_server()
        item = self.wait_notification_state(nid, "delivered", timeout=100)
        self.wait_notification_shade_contains(title, timeout=8)
        return f"queued through server outage, delivered after restart; attempts={item.get('attempts')}"


    def rewrite_claim_as_unconfirmed(self, notification_id: str) -> None:
        """Backdate one managed-server claim as if the device died before any ACK.

        This deliberately uses the server database as a fault-injection point.  The
        Android client and server scheduler themselves still execute normally.
        """
        if self.args.server_url:
            raise Failure("requires managed server database; use without --server-url")
        db = self.artifacts / "agw-verify.db"
        stale = (datetime.now(timezone.utc) - timedelta(minutes=3)).strftime("%Y-%m-%dT%H:%M:%S.%fZ")
        conn = sqlite3.connect(db, timeout=5)
        try:
            cur = conn.execute(
                "UPDATE notifications SET delivered_at = ?, updated_at = ?, delivery_confirmed_at = NULL WHERE id = ? AND state = 'delivered'",
                (stale, stale, notification_id),
            )
            conn.commit()
            if cur.rowcount != 1:
                raise Failure(f"fault injection updated {cur.rowcount} rows")
        finally:
            conn.close()

    def e2e_unconfirmed_delivery_recovery(self) -> str:
        if self.args.server_url:
            raise Failure("requires managed server database; use without --server-url")
        title = f"AGW-E2E-LEASE-{now_ms()}"
        nid = self.create_notification(title)
        self.force_poll_soon()
        # Same worst-case alignment as normal delivery: one 60-second poll
        # interval plus one active heartbeat boundary.
        initial = self.wait_notification_state(nid, "delivered", timeout=100)
        self.wait_notification_shade_contains(title, timeout=8)
        initial_attempts = int(initial.get("attempts") or 0)

        # Claim itself already writes state=delivered.  Wait for the client's
        # explicit confirmation ACK before the fault injection, otherwise the
        # test would race that legitimate ACK.
        confirmed = initial
        confirm_deadline = time.time() + 35
        while time.time() < confirm_deadline:
            confirmed = self.notification(nid)
            if confirmed.get("deliveryConfirmedAt"):
                break
            time.sleep(2)
        else:
            raise Failure(
                "initial delivered ACK was not confirmed before fault injection; "
                f"deliveredAt={confirmed.get('deliveredAt')} confirmedAt={confirmed.get('deliveryConfirmedAt')}"
            )
        self.rewrite_claim_as_unconfirmed(nid)

        deadline = time.time() + 125
        last = initial
        while time.time() < deadline:
            last = self.notification(nid)
            if (
                int(last.get("attempts") or 0) > initial_attempts
                and last.get("state") == "delivered"
                and bool(last.get("deliveryConfirmedAt"))
            ):
                return (
                    "server requeued an unconfirmed claim, client suppressed the duplicate popup "
                    f"but confirmed it; attempts={last.get('attempts')}"
                )
            time.sleep(4)
        raise Failure(
            "unconfirmed claim was not re-claimed and confirmed; "
            f"state={last.get('state')} attempts={last.get('attempts')} deliveredAt={last.get('deliveredAt')} confirmedAt={last.get('deliveryConfirmedAt')}"
        )

    def e2e_urgent_vs_breakpoint(self) -> str:
        # Deep focus is the deterministic server-side state in which the normal
        # breakpoint gate is closed while urgent remains deliverable.  Android
        # cannot provide continuous mouse/keyboard idleness, so using explicit
        # state avoids a multi-minute and inherently ambiguous setup.
        previous = self.api("GET", "/api/v1/state")
        previous_override = previous.get("explicitState") if previous.get("active") else None
        until = datetime.now(timezone.utc) + timedelta(minutes=6)
        self.api("POST", "/api/v1/state", {
            "state": "deep_focus",
            "interruptibility": 0.0,
            "agent": "android-verify",
            "until": until.isoformat().replace("+00:00", "Z"),
        })
        stamp = now_ms()
        urgent_title = f"AGW-E2E-URGENT-{stamp}"
        normal_title = f"AGW-E2E-NORMAL-{stamp}"
        try:
            urgent = self.create_notification(urgent_title, priority="urgent", policy="immediate")
            normal = self.create_notification(normal_title, priority="normal", policy="next_breakpoint")
            self.force_poll_soon()
            u = self.wait_notification_state(urgent, "delivered", timeout=130)
            self.wait_notification_shade_contains(urgent_title, timeout=8)
            n_mid = self.notification(normal)
            if n_mid.get("state") not in ("queued", "scheduled"):
                raise Failure(f"normal notification delivered while deep-focus gate was closed: {n_mid.get('state')}")

            # Create a real Android-side breakpoint after clearing the override:
            # switch away to Settings and back, then wait for the uploaded signal.
            self.api("DELETE", "/api/v1/state")
            self.shell("am start -a android.settings.SETTINGS >/dev/null 2>&1", check=False)
            time.sleep(0.8)
            self.launch(wait=0.8)
            self.force_poll_soon()
            deadline = time.time() + 120
            state = None
            while time.time() < deadline:
                state = self.notification(normal).get("state")
                if state == "delivered":
                    self.wait_notification_shade_contains(normal_title, timeout=8)
                    return (
                        "urgent became deliverable on the next documented poll while normal was gated in deep focus; "
                        f"normal waited for Android app-switch breakpoint (urgent attempts={u.get('attempts')})"
                    )
                time.sleep(4)
            raise Failure(f"normal notification did not arrive at app-switch breakpoint; state={state}")
        finally:
            try:
                self.api("DELETE", "/api/v1/state", timeout=3)
            except Exception:
                pass
            if previous_override:
                # 外部网关可能本来就有用户/Agent 的主动状态。测试覆盖它之前先快照，
                # 清理测试 override 后恢复；若原 override 已自然过期则不用再恢复。
                until_text = previous_override.get("until")
                restore = True
                if until_text:
                    try:
                        until_dt = parse_rfc3339(str(until_text))
                        restore = until_dt > datetime.now(timezone.utc)
                    except ValueError:
                        restore = False
                if restore:
                    payload = {
                        "state": previous_override.get("state"),
                        "interruptibility": previous_override.get("interruptibility"),
                        "note": previous_override.get("note") or "",
                        "agent": previous_override.get("agent") or "user",
                    }
                    if until_text:
                        payload["until"] = until_text
                    try:
                        self.api("POST", "/api/v1/state", payload, timeout=3)
                    except Exception:
                        pass

    def run(self) -> int:
        self.prepare_unlocked_device()
        self.start_server()
        print(f"device={self.serial} emulator={self.is_emulator()} server={self.base_url} app_url={self.app_url}")
        print(f"artifacts={self.artifacts}")

        self.check("install fresh APK and launch", self.install_fresh)
        if self.args.only:
            only_map = {
                "test-connection-dedup": self.check_test_connection_dedup,
                "channel-language": self.check_channel_names_follow_language_switch,
            }
            fn = only_map.get(self.args.only)
            if fn is None:
                raise Failure(f"unknown --only check: {self.args.only}; choices: {sorted(only_map)}")
            self.check(self.args.only, fn)
            return self.finish()
        self.check("unconfigured collection is blocked with guidance", self.check_unconfigured_collection_guard)
        self.check("light and dark main screens render", self.check_light_dark)
        self.check("status bar remains fixed while content scrolls", self.check_fixed_status)
        self.check("legacy plaintext token migrates encrypted", self.check_legacy_plaintext_token_migration)
        self.check("wrong and correct gateway addresses are distinguished", self.check_wrong_then_correct_connection)
        self.check("rapid-clicking test connection does not duplicate requests", self.check_test_connection_dedup)
        self.check("wrong token is rejected with actionable error", self.check_wrong_token)
        self.check("blank token is rejected with actionable error", self.check_blank_token)
        self.check("access token masking toggle", self.check_token_masking)
        self.check("token persists encrypted across process restart", self.check_token_persistence_and_encryption)
        self.check("tampered token store recovers without crashing", self.check_tampered_token_store_recovers)
        self.check("touch targets are at least 48dp", self.check_touch_targets)
        self.check("maximum font keeps controls visible", self.check_max_font)
        self.check("per-app language switches completely", self.check_language_switch)
        self.check("notification channel names follow runtime language switch", self.check_channel_names_follow_language_switch)

        self.check("collection starts foreground service and persistent notification", lambda: (self.start_collection(), "started")[1])
        self.check("device id is exposed for server correlation", lambda: (self.capture_device_id(), self.device_id)[1])
        self.check("presence contribution uses server explanation", self.check_presence_contribution_display)
        self.check("MY_PACKAGE_REPLACED reinstall restores collection", self.check_service_and_reinstall_restore)
        self.check("keep-alive row refreshes after system settings return", self.check_keepalive_ui_refresh)
        self.check("battery/usage/notification states are adb-observable", self.check_keepalive_permissions)
        if self.is_emulator():
            self.check("JobScheduler watchdog is scheduled", self.check_jobscheduler_watchdog)
        else:
            self.skip("JobScheduler watchdog is scheduled", "stopping the non-exported service requires adb root; run this check on the stock emulator")
        self.check("boot receiver can be inspected with dumpsys", self.check_boot_receiver_enabled)
        if self.is_emulator():
            self.check("SIGKILLed process recovers through watchdog path", self.check_process_death_restart)
        else:
            self.skip("SIGKILLed process recovers through watchdog path", "requires a rootable emulator")

        if self.device_id:
            self.check("E2E urgent delivery and user swipe dismissal", self.e2e_normal_delivery_and_dismiss)
            self.check("E2E permission denial requeues and grant delivers", self.e2e_permission_toggle)
            if self.is_emulator():
                self.check("E2E device network reconnect does not lose notification", self.e2e_network_reconnect)
            else:
                self.skip("E2E device network reconnect does not lose notification", "not safe to toggle radios on a physical phone")
            if self.args.server_url:
                self.skip("E2E server outage does not silently lose notification", "external server cannot be stopped by this harness")
            else:
                self.check("E2E server outage does not silently lose notification", self.e2e_server_outage)
            if self.args.server_url:
                self.skip("E2E claim-without-ACK recovery", "requires managed server database fault injection")
            else:
                self.check("E2E claim-without-ACK recovery", self.e2e_unconfirmed_delivery_recovery)
            if self.args.skip_breakpoint_wait:
                self.skip("E2E urgent immediate vs normal breakpoint", "disabled by --skip-breakpoint-wait")
            else:
                self.check("E2E urgent immediate vs normal breakpoint", self.e2e_urgent_vs_breakpoint)
        else:
            self.skip("notification E2E checks", "device id was not captured")

        if self.is_emulator():
            self.check("phone reboot auto-recovery", self.check_reboot_auto_recovery)
        else:
            self.skip("phone reboot auto-recovery", "not safe to reboot a physical phone from the acceptance harness")

        if self.args.include_soak:
            if self.is_emulator():
                self.check("15-minute locked-screen keep-alive soak", self.check_locked_screen_soak)
            else:
                self.skip("15-minute locked-screen keep-alive soak", "credential-mutating lock-screen soak is emulator-only")
        else:
            self.skip(
                "15-minute locked-screen keep-alive soak",
                "automated but opt-in: pass --include-soak; it costs exactly 15 minutes and temporarily sets emulator PIN 0000",
            )
        self.manual(
            "OEM autostart whitelist behavior",
            "Xiaomi/Huawei/OPPO/vivo whitelist state is OEM-private and absent from stock emulator; verify per KEEP_ALIVE.md",
        )

        return self.finish()

    def finish(self) -> int:
        fails = [r for r in self.results if r.status == "FAIL"]
        passes = sum(1 for r in self.results if r.status == "PASS")
        print(f"\nSUMMARY PASS={passes} FAIL={len(fails)} SKIP={sum(1 for r in self.results if r.status == 'SKIP')} MANUAL={sum(1 for r in self.results if r.status == 'MANUAL')}")
        report = self.artifacts / "android-verify-results.json"
        report.write_text(json.dumps([r.__dict__ for r in self.results], ensure_ascii=False, indent=2))
        print(f"report={report}")
        return 1 if fails else 0


    def disable_collection_preference(self) -> None:
        """Best-effort cleanup for debuggable APKs: do not leave collection armed after verification."""
        path = f"/data/data/{PKG}/shared_prefs/agw_settings.xml"
        xml = self.shell(f"run-as {PKG} cat {path}", check=False)
        if not xml.startswith("<?xml"):
            return
        true_tag = '<boolean name="collection_enabled" value="true" />'
        false_tag = '<boolean name="collection_enabled" value="false" />'
        if true_tag in xml:
            xml = xml.replace(true_tag, false_tag, 1)
        elif false_tag not in xml:
            xml = xml.replace("</map>", f"    {false_tag}\n</map>")
        self.write_app_file(path, xml)

    def cleanup(self) -> None:
        try:
            if self._network_mutated:
                self.restore_radio_state()
        except Exception:
            pass
        try:
            # 只有在验收真正重装/清空过应用后才清理采集状态。设备锁定等前置失败
            # 可能发生在用户已配置好的 debug install 上，拒绝运行不能把人家的采集停掉。
            if self._app_mutated:
                self.shell(f"am force-stop {PKG}", check=False)
                self.disable_collection_preference()
        except Exception:
            pass
        try:
            if self._font_scale:
                self.shell(f"settings put system font_scale {self._font_scale}", check=False)
        except Exception:
            pass
        try:
            if self._app_locale_was_set:
                self.shell(f"cmd locale set-app-locales {PKG} --locales ''", check=False)
        except Exception:
            pass
        try:
            # 只有主题检查真的读取过原值才恢复；读取失败/未运行主题检查时不能把用户设备改成 auto。
            if self._night_mode is not None:
                raw_mode = self._night_mode.lower()
                mode = "yes" if "yes" in raw_mode else "no" if "no" in raw_mode else "auto" if "auto" in raw_mode else None
                if mode:
                    self.shell(f"cmd uimode night {mode}", check=False)
        except Exception:
            pass
        self.stop_server()


def parse_args() -> argparse.Namespace:
    p = argparse.ArgumentParser(description="Reproducible Android acceptance checks")
    p.add_argument("--apk", default=str(ROOT / "clients/android/app/build/outputs/apk/debug/app-debug.apk"))
    p.add_argument("--adb", default=None)
    p.add_argument("--serial", default=None)
    p.add_argument("--server-url", default=None, help="host-side server URL; skips managed server startup")
    p.add_argument("--external-server-is-test", action="store_true", help="confirm the external gateway is a dedicated test instance; verification claims otherwise untargeted notifications")
    p.add_argument("--app-server-url", default=None, help="URL reachable from Android; defaults to 10.0.2.2 on emulator")
    p.add_argument("--token", default=None, help="managed-server testing token; external servers must use the AGW_TOKEN environment variable")
    p.add_argument("--port", type=int, default=0, help="managed server port; 0 picks a free port")
    p.add_argument("--artifacts", default=str(ROOT / "artifacts/android-verify"))
    p.add_argument("--package", default=None, help="Android package name; default is read from the APK")
    p.add_argument("--skip-breakpoint-wait", action="store_true", help="skip the roughly two-minute breakpoint timing check")
    p.add_argument("--include-soak", action="store_true", help="run the exact 15-minute locked-screen emulator soak; temporarily sets and clears PIN 0000")
    p.add_argument("--only", default=None, help="run a single named check in isolation (install + that check only); used by negative-control drivers")
    return p.parse_args()


def main() -> int:
    global PKG
    args = parse_args()
    if args.server_url and not args.external_server_is_test:
        raise SystemExit(
            "refusing to run against an external gateway unless it is a dedicated test instance; "
            "verification claims untargeted notifications. Use a managed server or pass --external-server-is-test"
        )
    if args.server_url and args.token:
        raise SystemExit("do not pass an external gateway token in argv; export AGW_TOKEN instead")
    if args.server_url and not (os.environ.get("AGW_VERIFY_TOKEN") or os.environ.get("AGW_TOKEN")):
        raise SystemExit("external gateway verification requires AGW_TOKEN (or AGW_VERIFY_TOKEN) in the environment")
    apk = Path(args.apk).resolve()
    if not apk.exists():
        raise SystemExit(f"APK not found: {apk}; build it first or pass --apk")
    detected = detect_apk_package(apk)
    PKG = args.package or detected or PKG
    runner = Runner(args)
    try:
        return runner.run()
    finally:
        runner.cleanup()


if __name__ == "__main__":
    raise SystemExit(main())
