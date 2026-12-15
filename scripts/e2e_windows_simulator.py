#!/usr/bin/env python3
"""Windows 客户端协议模拟器，仅供 e2e-first-run / cross-device 验收使用。

它不是 Windows 平台传感器的替代品：在真实 Windows 主机上验收会运行原生 agent。
在非 Windows 主机上，用户明确要求可用脚本模拟 Windows 配置与协议行为；这个脚本
按同一线协议上报 windows 信号、轮询 pending、去重投递并发送 delivered ACK。
"""
from __future__ import annotations

from pyconsole import harden_stdio

harden_stdio()

import argparse
import json
import os
import signal
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timezone
from pathlib import Path

running = True


def stop(_signum, _frame):
    global running
    running = False


def utcnow() -> str:
    return datetime.now(timezone.utc).isoformat(timespec="milliseconds").replace("+00:00", "Z")


def load_store(path: Path):
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
        return data if isinstance(data.get("entries"), list) else {"entries": []}
    except Exception:
        return {"entries": []}


def save_store(path: Path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_suffix(path.suffix + ".tmp")
    tmp.write_text(json.dumps(data, ensure_ascii=False, indent=2), encoding="utf-8")
    os.replace(tmp, path)


def main() -> int:
    p = argparse.ArgumentParser()
    p.add_argument("--server", required=True)
    p.add_argument("--token", required=True)
    p.add_argument("--device-id", required=True)
    p.add_argument("--store", required=True)
    p.add_argument("--log", required=True)
    p.add_argument("--poll-interval", type=float, default=2.0)
    args = p.parse_args()

    signal.signal(signal.SIGTERM, stop)
    signal.signal(signal.SIGINT, stop)
    base = args.server.rstrip("/")
    store_path = Path(args.store)
    log_path = Path(args.log)
    store = load_store(store_path)
    shown = {x.get("id") for x in store.get("entries", []) if x.get("shownAt")}

    def log(event, **fields):
        row = {"at": utcnow(), "event": event, **fields}
        with log_path.open("a", encoding="utf-8") as f:
            f.write(json.dumps(row, ensure_ascii=False) + "\n")

    def request(method, path, payload=None):
        data = None if payload is None else json.dumps(payload).encode()
        req = urllib.request.Request(base + path, data=data, method=method)
        req.add_header("Authorization", "Bearer " + args.token)
        if payload is not None:
            req.add_header("Content-Type", "application/json")
        with urllib.request.urlopen(req, timeout=5) as res:
            body = res.read().decode()
        return json.loads(body) if body else {}

    log("start", server=base, deviceId=args.device_id, mode="scripted-windows-protocol-simulator")
    next_signal = 0.0
    while running:
        now = time.time()
        if now >= next_signal:
            payload = {
                "deviceId": args.device_id,
                "platform": "windows",
                "observedAt": utcnow(),
                "signals": {
                    "screenLocked": False,
                    "fullscreen": False,
                    "idleSeconds": 2,
                    "inputActive": True,
                    "foregroundApp": "Code.exe",
                    "foregroundCategory": "work",
                    "micInUse": False,
                    "cameraInUse": False,
                },
            }
            try:
                request("POST", "/api/v1/signals", payload)
                log("signal-posted", deviceId=args.device_id)
            except Exception as e:
                log("signal-error", error=str(e))
            next_signal = now + 2.0

        try:
            query = urllib.parse.urlencode({"deviceId": args.device_id})
            body = request("GET", "/api/v1/notifications/pending?" + query)
            for item in body.get("notifications", []):
                nid = item.get("id")
                if not nid or nid in shown:
                    continue
                shown_at = utcnow()
                store["entries"] = [x for x in store.get("entries", []) if x.get("id") != nid]
                store["entries"].append({"id": nid, "shownAt": shown_at})
                save_store(store_path, store)
                shown.add(nid)
                log("notification-shown", id=nid, title=item.get("title", ""), shownAt=shown_at)
                try:
                    request("POST", f"/api/v1/notifications/{urllib.parse.quote(nid, safe='')}/ack", {"state": "delivered"})
                    log("notification-ack", id=nid, state="delivered")
                except Exception as e:
                    log("ack-error", id=nid, error=str(e))
        except urllib.error.HTTPError as e:
            log("poll-http-error", status=e.code, body=e.read().decode(errors="replace")[:300])
        except Exception as e:
            log("poll-error", error=str(e))
        time.sleep(args.poll_interval)

    log("stop")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
