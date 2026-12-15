#!/usr/bin/env python3
"""真实 server + Windows agent + Android emulator + WebUI + 两个 MCP Agent 的联通验收。"""
from __future__ import annotations

from pyconsole import harden_stdio

harden_stdio()

import argparse
import json
import os
import platform
import re
import secrets
import shutil
import subprocess
import sys
import time
import urllib.error
import urllib.request
from datetime import datetime, timezone
from pathlib import Path
from types import SimpleNamespace

for stream in (sys.stdout, sys.stderr):
    try:
        stream.reconfigure(encoding="utf-8", errors="replace")
    except Exception:
        pass

ROOT = Path(__file__).resolve().parents[1]
IS_WIN = sys.platform == "win32"
EXE = ".exe" if IS_WIN else ""


def ts() -> str:
    return datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ")


def run_cmd(cmd, cwd=None, timeout=300, env=None, input_text=None) -> str:
    p = subprocess.run(
        [str(x) for x in cmd], cwd=str(cwd) if cwd else None, env=env,
        input=input_text, text=True, encoding="utf-8", errors="replace", capture_output=True, timeout=timeout,
    )
    if p.returncode != 0:
        raise RuntimeError(f"command failed ({p.returncode}): {' '.join(map(str, cmd))}\n{p.stdout}\n{p.stderr}")
    return p.stdout


def free_port() -> int:
    import socket
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return int(s.getsockname()[1])


def avd_config_text(avd: str) -> str:
    cfg = Path.home() / ".android" / "avd" / f"{avd}.avd" / "config.ini"
    try:
        return cfg.read_text(encoding="utf-8", errors="replace").replace("\\", "/")
    except OSError:
        return ""


def avd_abi(avd: str) -> str:
    normalized = avd_config_text(avd)
    for abi in ("x86_64", "arm64-v8a", "arm64", "x86"):
        if f"/{abi}/" in normalized:
            return "arm64" if abi == "arm64-v8a" else abi
    return ""


def choose_compatible_avd(avds, requested=None):
    if requested:
        return requested
    host_x86 = platform.machine().lower() in {"amd64", "x86_64", "i386", "i686"}
    preferred = ("x86_64", "x86") if host_x86 else ("arm64",)
    scored = []
    for abi_rank, abi in enumerate(preferred):
        for index, avd in enumerate(avds):
            if avd_abi(avd) != abi:
                continue
            # AOSP ATD images are built for automated device testing and avoid the
            # first-boot Google app initialization load that can destabilize a
            # software-rendered emulator. Users can still force any image with --avd.
            atd_rank = 0 if "/aosp_atd/" in avd_config_text(avd) else 1
            scored.append((abi_rank, atd_rank, index, avd))
    if scored:
        return sorted(scored)[0][3]
    details = ", ".join(f"{avd}({avd_abi(avd) or 'unknown ABI'})" for avd in avds)
    raise RuntimeError(f"no Android Virtual Device matches host CPU architecture; available: {details}")


def which_or(candidates):
    for c in candidates:
        if not c:
            continue
        if shutil.which(str(c)):
            return shutil.which(str(c))
        p = Path(str(c)).expanduser()
        if p.exists():
            return str(p)
    return ""


def go_binary() -> str:
    exe = "go.exe" if IS_WIN else "go"
    found = which_or([
        "go",
        Path.home() / "tools/go/bin" / exe,
        Path.home() / "repos/tools/gotar/go/bin" / exe,
    ])
    if not found:
        raise RuntimeError("go not found in PATH or common local toolchain locations")
    return found


def node_binary() -> str:
    exe = "node.exe" if IS_WIN else "node"
    candidates = ["node", Path("/usr/local/bin") / exe]
    nvm_versions = Path.home() / ".nvm/versions/node"
    if nvm_versions.exists():
        def version_key(path):
            return tuple(int(part) for part in path.name.lstrip("v").split(".") if part.isdigit())
        versions = sorted((p for p in nvm_versions.iterdir() if p.is_dir()), key=version_key, reverse=True)
        candidates.extend(p / "bin" / exe for p in versions)
    found = which_or(candidates)
    if not found:
        raise RuntimeError("node not found in PATH or common local toolchain locations")
    return found


def android_sdk() -> Path | None:
    for raw in [os.environ.get("ANDROID_HOME"), os.environ.get("ANDROID_SDK_ROOT")]:
        if raw and Path(raw).exists():
            return Path(raw)
    candidates = [
        Path.home() / "Android/Sdk",
        Path.home() / "android-sdk",
        Path.home() / "repos/tools/android-sdk",
        Path("/opt/android-sdk"),
    ]
    for c in candidates:
        if c.exists():
            return c
    return None


class Critical(Exception):
    pass


class Harness:
    def __init__(self, args):
        self.args = args
        self.root_artifacts = Path(args.artifacts).resolve()
        self.artifacts = self.root_artifacts / ("run-" + ts() + "-" + secrets.token_hex(3))
        self.artifact_dir_preexisting = self.artifacts.exists()
        self.evidence_dir = self.artifacts / "evidence"
        self.bin_dir = self.artifacts / "bin"
        self.artifacts.mkdir(parents=True, exist_ok=True)
        self.evidence_dir.mkdir(parents=True, exist_ok=True)
        self.bin_dir.mkdir(parents=True, exist_ok=True)
        self.results = []
        self.evidence = {}
        self.procs = []
        self.server_proc = None
        self.windows_proc = None
        self.emulator_proc = None
        self.emulator_started = False
        self.runner = None
        self.port = args.port or free_port()
        self.base = f"http://127.0.0.1:{self.port}"
        self.device_token = secrets.token_hex(24)
        self.db = self.artifacts / "agw.db"
        self.windows_device = "win-cross-device"
        self.agent_a = "cross-agent-a"
        self.agent_b = "cross-agent-b"
        self.android_device = ""
        self.config_a = self.artifacts / "mcp-agent-a.json"
        self.config_b = self.artifacts / "mcp-agent-b.json"
        self.go = go_binary()
        self.node = node_binary()

    def fresh_environment_step(self):
        if self.artifact_dir_preexisting:
            raise RuntimeError(f"artifact directory already existed before the run: {self.artifacts}")
        paths = [self.db, self.config_a, self.config_b]
        existing = [str(p) for p in paths if p.exists()]
        if existing:
            raise RuntimeError(f"first-run artifacts are not fresh: {existing}")
        if len(self.device_token) < 32:
            raise RuntimeError("device token was not independently generated")
        return "fresh artifact directory, fresh SQLite path and random device credential", {
            "artifactDir": str(self.artifacts), "database": str(self.db), "deviceTokenLength": len(self.device_token),
        }

    def log(self, message):
        print(f"INFO {message}", file=sys.stderr, flush=True)

    def record(self, name, status, detail="", evidence=None):
        line = f"{status} {name}" + (f" — {detail}" if detail else "")
        print(line, flush=True)
        item = {"name": name, "status": status, "detail": detail}
        if evidence is not None:
            key = re.sub(r"[^A-Za-z0-9_.-]+", "_", name)
            path = self.evidence_dir / f"{key}.json"
            path.write_text(json.dumps(evidence, ensure_ascii=False, indent=2), encoding="utf-8")
            item["evidence"] = str(path)
            self.evidence[name] = evidence
        self.results.append(item)

    def step(self, name, fn):
        try:
            detail, evidence = fn()
            self.record(name, "PASS", detail, evidence)
        except Exception as e:
            self.record(name, "FAIL", str(e))
            raise Critical(name) from e

    def api(self, method, path, payload=None, token=None, expect=(200,)):
        data = None if payload is None else json.dumps(payload).encode()
        req = urllib.request.Request(self.base + path, data=data, method=method)
        req.add_header("Authorization", "Bearer " + (token or self.device_token))
        if payload is not None:
            req.add_header("Content-Type", "application/json")
        try:
            with urllib.request.urlopen(req, timeout=10) as res:
                body = res.read().decode()
                code = res.status
        except urllib.error.HTTPError as e:
            body = e.read().decode(errors="replace")
            code = e.code
        if code not in expect:
            raise RuntimeError(f"{method} {path}: HTTP {code}: {body}")
        return json.loads(body) if body else {}

    def wait_http(self, path, pred, timeout=30, interval=0.5, what="condition"):
        deadline = time.time() + timeout
        last = None
        while time.time() < deadline:
            try:
                last = self.api("GET", path)
                if pred(last):
                    return last
            except Exception as e:
                last = {"error": str(e)}
            time.sleep(interval)
        raise RuntimeError(f"timeout waiting for {what}; last={last}")

    def build_step(self):
        env = os.environ.copy()
        sdk = android_sdk()
        if sdk and "ANDROID_HOME" not in env:
            env["ANDROID_HOME"] = str(sdk)
        jdk = Path.home() / "repos/tools/jdk17-extract/jdk-17.0.21.1+2"
        if jdk.exists() and "JAVA_HOME" not in env:
            env["JAVA_HOME"] = str(jdk)
            env["PATH"] = str(jdk / "bin") + os.pathsep + env.get("PATH", "")

        def gobuild(cwd, out, pkg, build_env=None):
            run_cmd([self.go, "build", "-o", out, pkg], cwd=cwd, timeout=300, env=build_env)

        agw = self.bin_dir / ("agw" + EXE)
        cred = self.bin_dir / ("agw-cred" + EXE)
        win = self.bin_dir / "agw-windows.exe"
        mcp = self.bin_dir / ("mcpclient" + EXE)
        gobuild(ROOT / "server", agw, "./cmd/agw")
        gobuild(ROOT / "server", cred, "./cmd/agw-agent")
        win_env = env.copy()
        if not IS_WIN:
            win_env.update({"GOOS": "windows", "GOARCH": "amd64"})
        gobuild(ROOT / "clients/windows", win, "./cmd/agw-agent", build_env=win_env)
        gobuild(ROOT / "scripts/mcp-onboarding-client", mcp, ".")
        apk = Path(self.args.apk).resolve()
        if not apk.exists():
            gradle = ROOT / "clients/android" / ("gradlew.bat" if IS_WIN else "gradlew")
            if IS_WIN:
                run_cmd(["cmd", "/c", str(gradle), "assembleDebug"], cwd=ROOT / "clients/android", timeout=900, env=env)
            else:
                run_cmd([gradle, "assembleDebug"], cwd=ROOT / "clients/android", timeout=900, env=env)
        if not apk.exists():
            raise RuntimeError(f"APK not found after assembleDebug: {apk}")
        self.agw_exe, self.cred_exe, self.windows_exe, self.mcp_exe, self.apk = agw, cred, win, mcp, apk
        return "built server/credential tool/Windows client/MCP client and located APK", {
            "agw": str(agw), "credentialTool": str(cred), "windows": str(win), "mcpClient": str(mcp), "apk": str(apk),
        }

    def start_server_step(self):
        log = open(self.artifacts / "server.log", "w", encoding="utf-8")
        env = os.environ.copy()
        env.update({
            "AGW_ADDR": f"127.0.0.1:{self.port}", "AGW_DB": str(self.db),
            "AGW_TOKEN": self.device_token, "AGW_TZ": "Asia/Shanghai",
        })
        self.server_proc = subprocess.Popen([str(self.agw_exe)], cwd=str(self.artifacts), env=env,
                                            stdout=log, stderr=subprocess.STDOUT)
        self.procs.append((self.server_proc, log))
        self.wait_http("/healthz", lambda x: x.get("ok") is True, timeout=15, what="server health")
        return f"server={self.base} db={self.db}", {"base": self.base, "health": self.api("GET", "/healthz")}

    def issue_step(self):
        tokens = {}
        rows = []
        for agent in [self.agent_a, self.agent_b]:
            out = run_cmd([self.cred_exe, "issue", agent, "--db", self.db, "--name", agent, "--platform", "cross-device-e2e"], timeout=30)
            m = re.search(r"^\s*token:\s*(\S+)", out, re.M)
            if not m:
                raise RuntimeError("agw-agent issue output had no one-time token")
            tokens[agent] = m.group(1)
            rows.append({"agent": agent, "tokenLength": len(m.group(1))})
        for agent, cfgpath in [(self.agent_a, self.config_a), (self.agent_b, self.config_b)]:
            cfg = {"mcpServers": {"are-you-busy": {"type": "http", "url": self.base + "/mcp",
                    "headers": {"Authorization": "Bearer " + tokens[agent]}}}}
            cfgpath.write_text(json.dumps(cfg, indent=2), encoding="utf-8")
        return "issued credentials for cross-agent-a and cross-agent-b (tokens not printed)", {"credentials": rows}

    def start_windows_step(self):
        spool_dir = self.artifacts / "windows-spool"
        spool_dir.mkdir(exist_ok=True)
        self.win_spool = spool_dir / "signals.jsonl"
        self.win_delivery = spool_dir / "delivered-notifications.json"
        log_path = self.artifacts / "windows-agent.log"
        env = os.environ.copy()
        config_path = self.artifacts / "windows-config.json"
        env["AGW_CONFIG"] = str(config_path)
        config_path.write_text(json.dumps({
            "server": self.base,
            "deviceId": self.windows_device,
            "token": "redacted",
            "pollInterval": "5s",
        }, indent=2), encoding="utf-8")
        outlog = open(self.artifacts / "windows-agent-stdout.log", "w", encoding="utf-8")
        if IS_WIN:
            mode = "real-windows-agent"
            args = [str(self.windows_exe), "-server", self.base, "-token", self.device_token,
                    "-device-id", self.windows_device, "-spool", str(self.win_spool),
                    "-poll-interval", "5s", "-active-interval", "5s", "-idle-interval", "5s",
                    "-http-timeout", "3s", "-log-level", "debug", "-log-file", str(log_path), "-no-gui"]
        else:
            # e2e-first-run is explicitly allowed to script the Windows side when the host
            # is not Windows. The Windows binary above is still cross-compiled as a build
            # assertion; this simulator then exercises the same wire protocol and ACK contract.
            mode = "scripted-windows-protocol-simulator"
            args = [sys.executable, str(ROOT / "scripts/e2e_windows_simulator.py"),
                    "--server", self.base, "--token", self.device_token,
                    "--device-id", self.windows_device, "--store", str(self.win_delivery),
                    "--log", str(log_path), "--poll-interval", "2"]
        self.windows_proc = subprocess.Popen(args, cwd=str(self.artifacts), env=env,
                                             stdout=outlog, stderr=subprocess.STDOUT)
        self.procs.append((self.windows_proc, outlog))
        time.sleep(1)
        if self.windows_proc.poll() is not None:
            raise RuntimeError(f"Windows client exited early with {self.windows_proc.returncode}; see {log_path}")
        return f"mode={mode} deviceId={self.windows_device} log={log_path}", {
            "mode": mode, "log": str(log_path), "config": str(config_path), "windowsBinary": str(self.windows_exe),
        }

    def find_android_tools(self):
        sdk = android_sdk()
        if not sdk:
            raise RuntimeError("Android SDK not found; set ANDROID_HOME")
        adb = self.args.adb or str(sdk / "platform-tools" / ("adb.exe" if IS_WIN else "adb"))
        emulator = str(sdk / "emulator" / ("emulator.exe" if IS_WIN else "emulator"))
        if not Path(adb).exists():
            raise RuntimeError(f"adb not found: {adb}")
        return sdk, adb, emulator

    def adb_out(self, adb, serial, *parts, timeout=20, check=True):
        p = subprocess.run([adb, "-s", serial, *parts], text=True, capture_output=True, timeout=timeout)
        if check and p.returncode != 0:
            raise RuntimeError((p.stderr or p.stdout).strip() or f"adb {' '.join(parts)} failed")
        return p.stdout.strip()

    def android_step(self):
        sdk, adb, emulator = self.find_android_tools()
        serial = self.args.serial
        if not serial:
            out = subprocess.run([adb, "devices"], text=True, capture_output=True, timeout=10).stdout
            devices = [l.split()[0] for l in out.splitlines()[1:] if l.strip().endswith("\tdevice")]
            if devices:
                serial = devices[0]
        if not serial:
            avds = subprocess.run([emulator, "-list-avds"], text=True, capture_output=True, timeout=20).stdout.split()
            if not avds:
                raise RuntimeError("no adb device and no Android AVD; create an emulator AVD first")
            avd = choose_compatible_avd(avds, self.args.avd)
            log = open(self.artifacts / "emulator.log", "w", encoding="utf-8")
            self.emulator_proc = subprocess.Popen([emulator, "-avd", avd, "-no-snapshot-save", "-no-window", "-no-audio", "-no-boot-anim", "-gpu", "swiftshader_indirect", "-accel", "auto"],
                                                  stdout=log, stderr=subprocess.STDOUT)
            self.emulator_started = True
            self.procs.append((self.emulator_proc, log))
            deadline = time.time() + self.args.boot_timeout
            while time.time() < deadline:
                out = subprocess.run([adb, "devices"], text=True, capture_output=True, timeout=10).stdout
                devices = [l.split()[0] for l in out.splitlines()[1:] if l.strip().endswith("\tdevice")]
                if devices:
                    serial = devices[0]
                    boot = self.adb_out(adb, serial, "shell", "getprop", "sys.boot_completed", check=False).strip()
                    if boot == "1":
                        break
                if self.emulator_proc.poll() is not None:
                    raise RuntimeError(f"emulator exited with {self.emulator_proc.returncode}; see emulator.log")
                time.sleep(2)
            else:
                raise RuntimeError("emulator did not boot in time")
        self.serial = serial
        self.adb_path = adb
        boot_deadline = time.time() + self.args.boot_timeout
        while time.time() < boot_deadline:
            if self.adb_out(adb, serial, "shell", "getprop", "sys.boot_completed", check=False).strip() == "1":
                break
            time.sleep(2)
        else:
            raise RuntimeError("adb device did not reach sys.boot_completed=1")

        sys.path.insert(0, str(ROOT / "scripts"))
        import android_verify
        detected = android_verify.detect_apk_package(self.apk)
        android_verify.PKG = self.args.package or detected or android_verify.PKG
        ns = SimpleNamespace(adb=adb, serial=serial, artifacts=str(self.artifacts / "android"),
                             server_url=self.base, app_server_url=f"http://10.0.2.2:{self.port}",
                             token=self.device_token, port=self.port, apk=str(self.apk), package=android_verify.PKG,
                             skip_breakpoint_wait=True, include_soak=False)
        e2e = self

        class CrossDeviceRunner(android_verify.Runner):
            def wait_text(self, aliases, timeout: float = 8):
                # Cold-starting even a small debug app can take just over ten seconds
                # on a software-rendered Windows emulator. Waiting longer does not
                # weaken the assertion; it only avoids confusing slow emulation with
                # missing UI.
                return super().wait_text(aliases, timeout=max(timeout, 25))

            def wait_service(self, expected: bool, timeout: float = 8):
                return super().wait_service(expected, timeout=max(timeout, 25))

            def wait_notification_shade_contains(self, text: str, timeout: float = 8):
                return super().wait_notification_shade_contains(text, timeout=max(timeout, 20))

            def ui_xml(self, retries: int = 3):
                root = super().ui_xml(retries=max(retries, 15))
                system_anr = None
                wait = None
                for node in root.iter("node"):
                    if node.get("text") == "Process system isn't responding":
                        system_anr = node
                    elif node.get("text") == "Wait":
                        wait = node
                if system_anr is None or wait is None:
                    return root
                # Software-rendered emulation can transiently ANR the system process
                # during first boot/package install. A real user would choose Wait;
                # do exactly that, then return a fresh dump. Never dismiss an ANR for
                # the application under test.
                e2e.log("system process ANR appeared; choosing Wait once")
                self.tap_node(wait)
                time.sleep(2)
                return super().ui_xml(retries=max(retries, 15))

        self.runner = CrossDeviceRunner(ns)
        # Right after sys.boot_completed the accessibility/UIAutomation bridge can
        # still return "null root node"; on a software-rendered first boot the whole
        # system_server can also restart under Google app initialization load. Require
        # several consecutive real XML dumps before driving UI instead of treating one
        # lucky dump as stability.
        ui_deadline = time.time() + 180
        last_ui_error = ""
        consecutive = 0
        while time.time() < ui_deadline:
            try:
                self.runner.ui_xml()
                consecutive += 1
                if consecutive >= 3:
                    break
            except Exception as e:
                last_ui_error = str(e)
                consecutive = 0
            time.sleep(5)
        else:
            raise RuntimeError(f"UIAutomator bridge did not become stable: {last_ui_error}")
        self.runner.prepare_unlocked_device()
        if not self.runner.is_emulator():
            raise RuntimeError(f"device {serial} is not an emulator; this acceptance intentionally requires an emulator")
        self.runner.install_fresh()
        self.runner.configure_connection(f"http://10.0.2.2:{self.port}", self.device_token)
        self.runner.grant_notifications()
        self.runner.start_collection()
        self.runner.capture_device_id()
        self.android_device = self.runner.device_id
        return f"serial={serial} deviceId={self.android_device}", {"serial": serial, "deviceId": self.android_device, "apk": str(self.apk)}

    def devices_step(self):
        def ready(body):
            ids = {d.get("deviceId") for d in body.get("devices", [])}
            return self.windows_device in ids and self.android_device in ids
        body = self.wait_http("/api/v1/devices", ready, timeout=45, what="Windows and Android device signals")
        devices = body.get("devices", [])
        byid = {d.get("deviceId"): d for d in devices}
        platforms = {k: byid[k].get("platform") for k in [self.windows_device, self.android_device]}
        if platforms[self.windows_device] != "windows" or platforms[self.android_device] != "android":
            raise RuntimeError(f"unexpected platforms: {platforms}")
        status = self.api("GET", "/api/v1/status")
        if status.get("deviceCount") != len(devices) or status.get("deviceCount") < 2:
            raise RuntimeError(f"status deviceCount mismatch: {status.get('deviceCount')} vs {len(devices)}")
        return "both clients are online and server fused status counts the same devices", {"devices": body, "status": status}

    def webui_probe(self, expected_state):
        spec = {
            "url": self.base + "/ui/", "token": self.device_token,
            "expectedState": expected_state, "timeoutMs": 20000,
        }
        if self.args.cdp:
            spec["cdp"] = self.args.cdp
        if self.args.chrome_path:
            spec["chromePath"] = self.args.chrome_path
        spec_path = self.artifacts / ("webui-probe-" + expected_state + ".json")
        spec_path.write_text(json.dumps(spec), encoding="utf-8")
        out = run_cmd([self.node, str(ROOT / "scripts/webui-cross-device-probe.js"), spec_path], timeout=40)
        return json.loads(out)

    def fusion_state_step(self):
        # The physical Windows machine cannot be coerced into reliable mic usage and the
        # ATD emulator has no real video app. These two additional probe devices use the
        # same production /api/v1/signals contract while the real clients remain online;
        # they are not mocks of the server or MCP/WebUI consumers.
        fusion_windows = self.windows_device + "-fusion-probe"
        fusion_android = self.android_device + "-fusion-probe"
        observed = datetime.now(timezone.utc).isoformat().replace("+00:00", "Z")
        payload = [
            {"deviceId": fusion_windows, "platform": "windows", "observedAt": observed, "signals": {
                "screenLocked": False, "fullscreen": False, "idleSeconds": 1, "inputActive": True,
                "foregroundApp": "Teams.exe", "foregroundCategory": "communication",
                "micInUse": True, "cameraInUse": False,
            }},
            {"deviceId": fusion_android, "platform": "android", "observedAt": observed, "signals": {
                "screenLocked": False, "screenOn": True, "fullscreen": False, "idleSeconds": 1,
                "inputActive": True, "foregroundApp": "video-player", "foregroundCategory": "entertainment",
                "micInUse": False, "cameraInUse": False,
            }},
        ]
        started = time.time()
        accepted = self.api("POST", "/api/v1/signals", payload, expect=(202,))
        if accepted.get("accepted") != 2:
            raise RuntimeError(f"controlled contradiction signals not accepted: {accepted}")

        rest = self.api("GET", "/api/v1/status")
        bp = self.api("GET", "/api/v1/breakpoint")
        out = run_cmd([self.mcp_exe, "status-pair", "-config-a", self.config_a, "-config-b", self.config_b], timeout=30)
        (self.artifacts / "mcp-status-pair.log").write_text(out, encoding="utf-8")
        m = re.search(r"STATUS_PAIR_EVIDENCE_JSON (\{.*\})\s*$", out, re.S)
        if not m:
            raise RuntimeError("MCP status-pair helper did not emit evidence JSON; see mcp-status-pair.log")
        pair = json.loads(m.group(1))
        webui = self.webui_probe("meeting")
        read_seconds = time.time() - started

        fields = ["state", "source", "interruptibility"]
        rows = {}
        for label, obj in [
            ("rest", rest), ("breakpoint", bp.get("status", {})),
            ("agentA", pair.get("statusA", {})), ("agentB", pair.get("statusB", {})),
        ]:
            rows[label] = {k: obj.get(k) for k in fields}
        expected = {"state": "meeting", "source": "inferred", "interruptibility": 0.04}
        bad = {k: v for k, v in rows.items() if v != expected}
        if bad:
            raise RuntimeError(f"inferred fusion mismatch; expected={expected} bad={bad} all={rows}")
        if "s-meeting" not in webui.get("bodyClass", ""):
            raise RuntimeError(f"WebUI does not show the same inferred meeting state: {webui}")
        reasons = rest.get("reasons", [])
        if not any("差异" in r for r in reasons):
            raise RuntimeError(f"fusion did not report the cross-device disagreement: {reasons}")

        devices = self.api("GET", "/api/v1/devices").get("devices", [])
        byid = {d.get("deviceId"): d for d in devices}

        def embedded_signal(device_id):
            raw = byid.get(device_id, {}).get("signal", {})
            return json.loads(raw) if isinstance(raw, str) else raw
        win_signal = embedded_signal(fusion_windows)
        android_signal = embedded_signal(fusion_android)
        if win_signal.get("micInUse") is not True or android_signal.get("foregroundCategory") != "entertainment":
            raise RuntimeError(f"controlled device evidence mismatch: {win_signal} / {android_signal}")
        if read_seconds > 15:
            raise RuntimeError(f"consumer reads were not part of the same fusion episode: {read_seconds:.1f}s")
        return "conflicting Windows/Android signals fuse once and REST, breakpoint, two MCP agents and WebUI agree", {
            "controlledProbeDevices": [fusion_windows, fusion_android],
            "readWindowSeconds": read_seconds,
            "statusViews": rows,
            "webui": webui,
            "reasons": reasons,
            "realClientsStillPresent": self.windows_device in byid and self.android_device in byid,
        }

    def mcp_step(self):
        prefix = "cross-device " + ts()
        out = run_cmd([self.mcp_exe, "cross-device", "-config-a", self.config_a, "-config-b", self.config_b,
                       "-agent-a", self.agent_a, "-agent-b", self.agent_b,
                       "-android-device", self.android_device, "-windows-device", self.windows_device,
                       "-title-prefix", prefix], timeout=45)
        (self.artifacts / "mcp-cross-device.log").write_text(out, encoding="utf-8")
        m = re.search(r"CROSS_DEVICE_EVIDENCE_JSON (\{.*\})\s*$", out, re.S)
        if not m:
            raise RuntimeError("MCP helper did not emit evidence JSON; see mcp-cross-device.log")
        evidence = json.loads(m.group(1))
        self.mcp_evidence = evidence
        msg = evidence.get("message", {})
        inbox = evidence.get("inboxB", {})
        if not msg.get("id") or msg.get("fromAgent") != self.agent_a or msg.get("toAgent") != self.agent_b:
            raise RuntimeError(f"bad send_message evidence: {msg}")
        if inbox.get("agentId") != self.agent_b or not any(x.get("id") == msg.get("id") for x in inbox.get("messages", [])):
            raise RuntimeError("message not present in agent B inbox")
        ack = evidence.get("ackMessage", {})
        if ack.get("id") != msg.get("id") or ack.get("state") != "read":
            raise RuntimeError(f"ack_message did not mark the message read: {ack}")
        for key in ["statusAfterSetA", "statusAfterSetB"]:
            st = evidence.get(key, {})
            if st.get("state") != "meeting" or st.get("source") != "explicit":
                raise RuntimeError(f"{key} is not the shared explicit meeting state: {st}")
        return "two real MCP agents sent targeted notifications, set state, exchanged and acked a mailbox message", evidence

    def notification_step(self):
        ev = self.mcp_evidence
        android_id = ev.get("androidNotification", {}).get("id")
        windows_id = ev.get("windowsNotification", {}).get("id")
        if not android_id or not windows_id:
            raise RuntimeError("missing notification ids in MCP evidence")

        def delivered(path, nid):
            def pred(n):
                n = n.get("notification", n)
                return n.get("id") == nid and n.get("state") in ("delivered", "read", "dismissed") and bool(n.get("deliveryConfirmedAt"))
            # Android intentionally polls pending notifications at most once per active-screen minute
            # for battery; immediate means ASAP within that pull-based transport, not push/instant.
            return self.wait_http(path, pred, timeout=90, what=f"confirmed delivery {nid}")
        an = delivered("/api/v1/notifications/" + android_id, android_id).get("notification", {})
        wn = delivered("/api/v1/notifications/" + windows_id, windows_id).get("notification", {})
        if an.get("targetDevice") != self.android_device or wn.get("targetDevice") != self.windows_device:
            raise RuntimeError(f"target device mismatch: {an.get('targetDevice')} / {wn.get('targetDevice')}")

        shade = self.adb_out(self.runner.adb, self.serial, "shell", "dumpsys notification --noredact", timeout=20, check=False)
        if ev["androidTitle"] not in shade:
            raise RuntimeError("Android-targeted title not present in system notification manager")
        if ev["windowsTitle"] in shade:
            raise RuntimeError("Windows-targeted title incorrectly appeared on Android")
        store = json.loads(self.win_delivery.read_text(encoding="utf-8")) if self.win_delivery.exists() else {"entries": []}
        entries = {x.get("id"): x for x in store.get("entries", [])}
        if windows_id not in entries or not entries[windows_id].get("shownAt"):
            raise RuntimeError(f"Windows delivery store has no shownAt for {windows_id}: {store}")
        if android_id in entries:
            raise RuntimeError("Android-targeted notification incorrectly appeared in Windows delivery store")
        return "targeted notifications reached only their intended devices and both confirmed delivery", {
            "androidNotification": an, "windowsNotification": wn,
            "windowsStoreEntries": entries, "androidShadeContainsTitle": ev["androidTitle"] in shade,
        }

    def state_step(self):
        ev = self.mcp_evidence
        rest = self.api("GET", "/api/v1/status")
        bp = self.api("GET", "/api/v1/breakpoint")
        fields = ["state", "source", "interruptibility"]
        rows = {}
        for label, obj in [
            ("rest", rest), ("breakpoint", bp.get("status", {})),
            ("agentA", ev.get("statusAfterSetA", {})), ("agentB", ev.get("statusAfterSetB", {})),
        ]:
            rows[label] = {k: obj.get(k) for k in fields}
        expected = {"state": "meeting", "source": "explicit", "interruptibility": 0.2}
        bad = {k: v for k, v in rows.items() if v != expected}
        if bad:
            raise RuntimeError(f"state mismatch; expected={expected} bad={bad} all={rows}")
        return "REST status, breakpoint read model, and both MCP agents observe the same fused explicit state", rows

    def webui_step(self):
        evidence = self.webui_probe("meeting")
        if "s-meeting" not in evidence.get("bodyClass", ""):
            raise RuntimeError(f"WebUI body class does not show meeting: {evidence}")
        haystack = evidence.get("devicesText", "") + evidence.get("notesText", "")
        missing = [x for x in [self.windows_device, self.android_device, self.mcp_evidence["androidTitle"], self.mcp_evidence["windowsTitle"]]
                   if x not in haystack]
        if missing:
            raise RuntimeError(f"WebUI DOM missing expected device/notification evidence {missing}: {evidence}")
        return "real browser DOM shows the same explicit state, both devices and both notification titles", evidence

    def revoke_step(self):
        run_cmd([self.cred_exe, "revoke", self.agent_b, "--db", self.db], timeout=30)
        out = run_cmd([self.mcp_exe, "expect-unauthorized", "-config", self.config_b, "-agent", self.agent_b], timeout=30)
        if "PASS" not in out:
            raise RuntimeError(f"revoked credential check did not pass: {out}")
        return "revoked agent B credential is rejected by the very next MCP request", {"clientOutput": out.strip().splitlines()}

    def run(self):
        try:
            self.step("create fresh first-run environment", self.fresh_environment_step)
            self.step("build real server, clients and MCP helper", self.build_step)
            self.step("start real server", self.start_server_step)
            self.step("issue two independent Agent credentials", self.issue_step)
            self.step("start configured Windows client", self.start_windows_step)
            self.step("boot/configure real Android emulator client", self.android_step)
            self.step("Windows and Android signals reach the same server", self.devices_step)
            self.step("conflicting device signals fuse to one consistent state", self.fusion_state_step)
            self.step("MCP agents perform cross-device actions", self.mcp_step)
            self.step("targeted notifications reach correct devices", self.notification_step)
            self.step("fused explicit state is consistent across REST and MCP", self.state_step)
            self.step("WebUI browser DOM observes the same state", self.webui_step)
            self.step("revoked Agent credential is rejected immediately", self.revoke_step)
        except Critical:
            pass
        finally:
            self.cleanup()
        passed = sum(1 for r in self.results if r["status"] == "PASS")
        failed = sum(1 for r in self.results if r["status"] == "FAIL")
        summary = {"pass": passed, "fail": failed, "artifacts": str(self.artifacts), "results": self.results}
        (self.artifacts / "cross-device-summary.json").write_text(json.dumps(summary, ensure_ascii=False, indent=2), encoding="utf-8")
        print(f"\nSUMMARY: {passed} PASS, {failed} FAIL")
        print(f"artifacts={self.artifacts}")
        return 1 if failed else 0

    def cleanup(self):
        try:
            if self.runner:
                self.runner.cleanup()
        except Exception:
            pass
        try:
            if self.emulator_started and self.serial and getattr(self, "adb_path", None):
                subprocess.run([self.adb_path, "-s", self.serial, "emu", "kill"],
                               capture_output=True, timeout=10)
        except Exception:
            pass
        for proc, log in reversed(self.procs):
            try:
                if proc and proc.poll() is None:
                    proc.terminate()
                    try:
                        proc.wait(timeout=8)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait(timeout=5)
            except Exception:
                pass
            try:
                log.close()
            except Exception:
                pass


def parse_args():
    p = argparse.ArgumentParser(description="real server + Windows + Android emulator + WebUI + MCP cross-device acceptance")
    p.add_argument("--artifacts", default=str(ROOT / "artifacts/cross-device"))
    p.add_argument("--apk", default=str(ROOT / "clients/android/app/build/outputs/apk/debug/app-debug.apk"))
    p.add_argument("--adb", default=None)
    p.add_argument("--serial", default=None)
    p.add_argument("--avd", default=None)
    p.add_argument("--package", default=None)
    p.add_argument("--port", type=int, default=0)
    p.add_argument("--boot-timeout", type=int, default=900, help="Android emulator boot budget; first software-rendered Windows boot can dexopt for several minutes")
    p.add_argument("--cdp", default=os.environ.get("AGW_WEBUI_CDP", ""), help="existing Chrome CDP base URL; otherwise the probe launches local Chrome headless")
    p.add_argument("--chrome-path", default=os.environ.get("CHROME_PATH", ""))
    return p.parse_args()


def main():
    args = parse_args()
    return Harness(args).run()


if __name__ == "__main__":
    raise SystemExit(main())
