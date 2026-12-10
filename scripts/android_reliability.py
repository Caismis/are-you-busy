#!/usr/bin/env python3
"""Deep Android reliability fault-injection checks.

This harness complements android_verify.py: instead of broad acceptance coverage,
it injects process death, network loss, corrupted local persistence and cache
capacity boundaries, then checks the real server/APK end-to-end evidence.
"""

from __future__ import annotations

import argparse
import base64
import json
import sqlite3
import time
import uuid
import xml.etree.ElementTree as ET
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

import android_verify as av


ROOT = av.ROOT
PKG = av.PKG
DELIVERED_PREFS = "/data/data/{pkg}/shared_prefs/agw_delivered.xml"
OUTBOX_FILE = "/data/data/{pkg}/files/outbox.json"
OUTBOX_CORRUPT = "/data/data/{pkg}/files/outbox.json.corrupt"
# ACTION_FLUSH 仍然尊重生产的 60 秒通知轮询 watermark。emulator 上 20 秒心跳 jitter、
# 网络恢复/flush 的互斥串行和「刚好错过创建时刻」叠加后，下一次真实 poll 可能超过 100 秒；
# 150s 覆盖这个真实节奏，不把时序边界误判成产品故障。
CLAIM_TIMEOUT = 150


def utc_store_time(dt: datetime | None = None) -> str:
    return (dt or datetime.now(timezone.utc)).strftime("%Y-%m-%dT%H:%M:%S.%fZ")


def instant_key(value: str) -> int:
    return int(av.parse_rfc3339(value).timestamp() * 1000)


class ReliabilityRunner(av.Runner):
    # ---------- evidence and persistence helpers ----------

    def clear_logcat(self) -> None:
        self.adb_cmd("logcat", "-c", check=False)

    def logcat_lines(self, tags: tuple[str, ...] = ("AgwService", "AgwOutbox", "AgwMain", "SharedPreferencesImpl", "AndroidRuntime")) -> list[str]:
        out = self.adb_cmd("logcat", "-d", "-v", "threadtime", timeout=20, check=False)
        return [line for line in out.splitlines() if any(tag in line for tag in tags)]

    def save_logcat(self, name: str) -> str:
        lines = self.logcat_lines()
        path = self.artifacts / name
        path.write_text("\n".join(lines) + ("\n" if lines else ""))
        return path.name

    def wait_log_contains(self, needle: str, timeout: float = 10) -> str:
        deadline = time.time() + timeout
        while time.time() < deadline:
            for line in self.logcat_lines(("AgwService", "AgwOutbox", "AgwMain", "SharedPreferencesImpl", "AndroidRuntime")):
                if needle in line:
                    return line
            time.sleep(0.5)
        raise av.Failure(f"logcat evidence not seen within {timeout}s: {needle}")

    def app_path(self, template: str) -> str:
        return template.format(pkg=PKG)

    def read_app_file(self, path: str) -> str:
        return self.shell(f"run-as {PKG} cat {path} 2>/dev/null", check=False)

    def write_app_bytes(self, path: str, content: bytes) -> None:
        encoded = base64.b64encode(content).decode()
        inner = f"echo {encoded} | base64 -d > {path}"
        self.shell(f"run-as {PKG} sh -c {av.shell_quote(inner)}", timeout=15)

    def truncate_app_file(self, path: str) -> tuple[int, int]:
        raw = self.read_app_file(path).encode()
        if len(raw) < 8:
            raise av.Failure(f"cannot meaningfully truncate {path}: only {len(raw)} bytes")
        cut = len(raw) // 2
        self.write_app_bytes(path, raw[:cut])
        return len(raw), cut

    def app_file_exists(self, path: str) -> bool:
        out = self.shell(f"run-as {PKG} sh -c 'test -f {path} && echo yes'", check=False)
        return "yes" in out

    def read_outbox(self) -> dict[str, Any]:
        text = self.read_app_file(self.app_path(OUTBOX_FILE))
        if not text.strip():
            return {"items": []}
        return json.loads(text)

    def outbox_items(self) -> list[dict[str, Any]]:
        return list(self.read_outbox().get("items") or [])

    def outbox_ack(self, notification_id: str, action: str) -> dict[str, Any] | None:
        for item in self.outbox_items():
            if item.get("kind") != "ACK":
                continue
            try:
                payload = json.loads(item.get("payload") or "{}")
            except json.JSONDecodeError:
                continue
            wire_action = payload.get("state") or payload.get("action")
            if payload.get("notificationId") == notification_id and wire_action == action:
                return {"item": item, "payload": payload}
        return None

    def outbox_signal_observations(self) -> list[str]:
        observed: list[str] = []
        for item in self.outbox_items():
            if item.get("kind") != "SIGNAL":
                continue
            try:
                payload = json.loads(item.get("payload") or "{}")
            except json.JSONDecodeError:
                continue
            if payload.get("observedAt"):
                observed.append(str(payload["observedAt"]))
        return observed

    def remove_outbox_ack(self, notification_id: str, action: str) -> None:
        # 在进程已停止时精确移除一条 ACK，模拟「用户动作已发生但 ACK 永远丢失」。
        snapshot = self.read_outbox()
        kept: list[dict[str, Any]] = []
        removed = False
        for item in list(snapshot.get("items") or []):
            is_match = False
            if item.get("kind") == "ACK":
                try:
                    payload = json.loads(item.get("payload") or "{}")
                    wire_action = payload.get("state") or payload.get("action")
                    is_match = payload.get("notificationId") == notification_id and wire_action == action
                except json.JSONDecodeError:
                    pass
            if is_match and not removed:
                removed = True
                continue
            kept.append(item)
        if not removed:
            raise av.Failure(f"could not inject ACK loss; {action} ACK for {notification_id} was not in outbox")
        snapshot["items"] = kept
        snapshot["nextAttemptAtMillis"] = 0
        self.write_app_bytes(
            self.app_path(OUTBOX_FILE),
            json.dumps(snapshot, separators=(",", ":")).encode(),
        )

    def db_connect(self) -> sqlite3.Connection:
        if self.args.server_url:
            raise av.Failure("requires managed server database fault injection; use without --server-url")
        return sqlite3.connect(self.artifacts / "agw-verify.db", timeout=5)

    def mark_redeliverable(self, notification_id: str, clear_expiry: bool = False) -> None:
        conn = self.db_connect()
        try:
            expiry_sql = ", expires_at = NULL" if clear_expiry else ""
            cur = conn.execute(
                "UPDATE notifications SET state = 'queued', delivery_confirmed_at = NULL, "
                f"updated_at = ?{expiry_sql} WHERE id = ? AND state IN ('delivered', 'expired')",
                (utc_store_time(), notification_id),
            )
            conn.commit()
            if cur.rowcount != 1:
                raise av.Failure(f"redelivery fault injection updated {cur.rowcount} rows")
        finally:
            conn.close()

    def rewrite_claim_as_unconfirmed(self, notification_id: str, attempts: int | None = None) -> None:
        # server 租约是两分钟。把当前 delivered 行的确认擦掉并把 delivered_at 回拨到租约外，
        # 让后台恢复任务走真实 SQL/状态机路径重新入队；attempts=5 时同一路径会转成 expired。
        stale = datetime.now(timezone.utc).timestamp() - 150
        stale_text = datetime.fromtimestamp(stale, timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.%fZ")
        assignments = "state = 'delivered', delivered_at = ?, delivery_confirmed_at = NULL, updated_at = ?"
        values: list[Any] = [stale_text, utc_store_time()]
        if attempts is not None:
            assignments += ", attempts = ?"
            values.append(attempts)
        values.append(notification_id)
        conn = self.db_connect()
        try:
            cur = conn.execute(
                f"UPDATE notifications SET {assignments} WHERE id = ? AND state = 'delivered'",
                values,
            )
            conn.commit()
            if cur.rowcount != 1:
                raise av.Failure(f"unconfirmed lease fault injection updated {cur.rowcount} rows")
        finally:
            conn.close()

    def force_attempts_exhausted_unconfirmed(self, notification_id: str) -> None:
        # maxAttempts 是 server 内部常量 5；这里不改实现，只注入「最后一次领取也没确认」。
        self.rewrite_claim_as_unconfirmed(notification_id, attempts=5)

    def raw_signal_observations(self) -> list[str]:
        conn = self.db_connect()
        try:
            rows = conn.execute(
                "SELECT observed_at FROM raw_signals WHERE device_id = ?",
                (self.device_id,),
            ).fetchall()
            return [str(row[0]) for row in rows]
        finally:
            conn.close()

    def wait_raw_signal_observed(self, expected: list[str], timeout: float = 25) -> str:
        expected_keys = {instant_key(x) for x in expected}
        deadline = time.time() + timeout
        while time.time() < deadline:
            got = self.raw_signal_observations()
            for value in got:
                try:
                    if instant_key(value) in expected_keys:
                        return value
                except ValueError:
                    continue
            time.sleep(1.5)
        raise av.Failure(f"none of the pre-kill observedAt values reached raw_signals within {timeout}s")

    def wait_network_unusable(self, timeout: float = 10) -> None:
        deadline = time.time() + timeout
        while time.time() < deadline:
            ping = self.shell("ping -c 1 -W 1 10.0.2.2 >/dev/null 2>&1; echo $?", check=False).strip()
            if ping != "0":
                return
            time.sleep(0.4)
        raise av.Failure("emulator network still reached host after radios were disabled")

    def ensure_network_enabled(self) -> None:
        wifi = self.shell("settings get global wifi_on", check=False).strip()
        data = self.shell("settings get global mobile_data", check=False).strip()
        if self._network_disabled or (wifi, data) != ("1", "1"):
            self.set_network_enabled(True)
            self._network_disabled = False

    def dismiss_notification_verified(self, title: str, notification_id: str) -> None:
        # 划通知是真实手势，偶发会没有命中可滑区域。旧脚本不确认手势结果，会把
        # 「没划掉」误判成「ACK 没入队」。这里最多重试三次，并以本地 outbox 和系统通知栏双重确认。
        last_error = ""
        for attempt in range(1, 4):
            try:
                self.dismiss_notification_by_title(title)
            except av.Failure as e:
                last_error = str(e)
            deadline = time.time() + 4
            while time.time() < deadline:
                if self.outbox_ack(notification_id, "dismissed"):
                    shade_deadline = time.time() + 2
                    while time.time() < shade_deadline:
                        if title not in self.notification_dump():
                            return
                        time.sleep(0.3)
                    raise av.Failure(f"dismissed ACK was queued but notification remained visible: {title}")
                time.sleep(0.4)
            last_error = last_error or f"swipe attempt {attempt} did not enqueue dismissed ACK"
        raise av.Failure(f"could not verifiably swipe notification {title}: {last_error}")

    def force_stop(self) -> None:
        self.shell(f"am force-stop {PKG}", check=False)
        deadline = time.time() + 5
        while time.time() < deadline:
            if not self.shell(f"pidof {PKG}", check=False).strip():
                return
            time.sleep(0.3)
        raise av.Failure("am force-stop did not kill the app process")

    def stop_service_and_process(self) -> None:
        self.shell(
            f"am stopservice -n {PKG}/com.attentiongateway.android.service.SignalService >/dev/null 2>&1",
            check=False,
        )
        time.sleep(1)
        if self.shell(f"pidof {PKG}", check=False).strip():
            self.sigkill_process()

    def sigkill_process(self) -> None:
        pid = self.shell(f"pidof {PKG}", check=False).strip().split()[0] if self.shell(f"pidof {PKG}", check=False).strip() else ""
        if not pid:
            raise av.Failure("app process is not running before SIGKILL injection")
        self.shell(f"kill -9 {pid}", check=False)
        deadline = time.time() + 5
        while time.time() < deadline:
            if not self.shell(f"pidof {PKG}", check=False).strip():
                return
            time.sleep(0.3)
        raise av.Failure("SIGKILL did not kill the app process")

    def start_service_directly(self) -> None:
        self.shell(
            f"am startservice -n {PKG}/com.attentiongateway.android.service.SignalService "
            "-a com.attentiongateway.android.action.START >/dev/null 2>&1",
            check=False,
        )
        self.wait_service(True, timeout=15)

    def read_delivered_ids(self) -> list[str]:
        text = self.read_app_file(self.app_path(DELIVERED_PREFS))
        if not text.strip():
            raise av.Failure("delivered-id SharedPreferences file is missing or empty")
        root = ET.fromstring(text)
        for node in root.iter("string"):
            if node.get("name") == "ids":
                raw = node.text or ""
                return [x for x in raw.split("\n") if x.strip()]
        return []

    def read_user_actions(self) -> dict[str, str]:
        text = self.read_app_file(self.app_path(DELIVERED_PREFS))
        if not text.strip():
            return {}
        root = ET.fromstring(text)
        for node in root.iter("string"):
            if node.get("name") != "user_actions":
                continue
            out: dict[str, str] = {}
            for line in (node.text or "").split("\n"):
                if "\t" not in line:
                    continue
                nid, action = line.split("\t", 1)
                if nid.strip() and action.strip():
                    out[nid] = action
            return out
        return {}

    def write_delivered_ids(self, ids: list[str]) -> None:
        joined = "&#10;".join(ids)
        xml = (
            "<?xml version='1.0' encoding='utf-8' standalone='yes' ?>\n"
            "<map>\n"
            f'    <string name="ids">{joined}</string>\n'
            "</map>\n"
        )
        self.write_app_file(self.app_path(DELIVERED_PREFS), xml)

    def wait_confirmed_redelivery(self, nid: str, initial_attempts: int, timeout: float = 115) -> dict[str, Any]:
        return self.wait_notification_pred(
            nid,
            lambda item: item.get("state") == "delivered"
            and int(item.get("attempts") or 0) > initial_attempts
            and bool(item.get("deliveryConfirmedAt")),
            timeout=timeout,
            description="confirmed redelivery",
        )

    # ---------- setup ----------

    def setup_reliability_device(self) -> str:
        if not self.is_emulator():
            raise av.Failure("network radios, force-stop injection and cache-file injection are emulator-only in this harness")
        self.ensure_adb_root()
        self.install_fresh()
        self.grant_notifications()
        self.shell(f"appops set {PKG} android:get_usage_stats allow", check=False)
        self.shell(f"cmd deviceidle whitelist +{PKG}", check=False)
        self.configure_connection(self.app_url or "", self.token)
        self.start_collection()
        self.capture_device_id()
        return f"fresh APK on {self.serial}, real managed server {self.base_url}, deviceId={self.device_id}"

    # ---------- 1. force-stop recovery ----------

    def reliability_force_stop_recovery(self) -> str:
        title = f"AGW-REL-KILL-{av.now_ms()}"
        nid = self.create_notification(title)
        self.force_poll_soon()
        initial = self.wait_notification_state(nid, "delivered", timeout=CLAIM_TIMEOUT)
        self.wait_notification_shade_contains(title, timeout=8)
        initial_attempts = int(initial.get("attempts") or 0)
        self.wait_notification_pred(
            nid,
            lambda item: bool(item.get("deliveryConfirmedAt")),
            timeout=35,
            description="initial delivered confirmation",
        )
        if nid not in self.read_delivered_ids():
            raise av.Failure("initial notification id was not durably persisted in delivered cache before force-stop")

        # 注入：server 因租约/恢复逻辑把同一 id 再次下发；force-stop 后先验证恢复展示，
        # 再在通知仍存活时验证持久化去重挡住第二次重复弹。
        self.mark_redeliverable(nid)
        self.force_stop()
        self.clear_logcat()
        self.start_service_directly()
        self.force_poll_soon()
        redelivered = self.wait_confirmed_redelivery(nid, initial_attempts)
        # force-stop 会清掉系统通知栏；第一次重复下发必须恢复展示一次，否则用户就看不到它。
        self.wait_notification_shade_contains(title, timeout=8)
        restore_line = self.wait_log_contains(f"通知已展示: {nid}", timeout=8)

        # 同一条通知仍在通知栏时再次重复下发，持久化去重才必须 suppress；
        # 这样把「恢复展示一次」和「重复弹两次」明确分开。
        self.mark_redeliverable(nid)
        self.force_poll_soon()
        redelivered = self.wait_confirmed_redelivery(nid, int(redelivered.get("attempts") or 0))
        dedupe_line = self.wait_log_contains(f"重复投递被本地持久化去重抑制，补发 delivered ACK: {nid}", timeout=8)
        shade_count = self.notification_dump().count(title)
        if shade_count != 1:
            raise av.Failure(f"active shade entries for {title} = {shade_count}, expected exactly one after duplicate redelivery")
        dedupe_log = self.save_logcat("reliability-force-stop-dedupe.logcat.txt")

        # 注入：断网后真实划掉通知，使 ACK 和一次采集信号只存在于本地 outbox。
        self._network_disabled = True
        self.set_network_enabled(False)
        self.wait_network_unusable()
        self.dismiss_notification_verified(title, nid)
        # 离线时强制执行一次真实 tick：既让 dismissal ACK 立即尝试并失败，也保证至少有一条
        # 新采集信号先落盘。否则可能碰巧上一轮刚把信号清空，谈不上验证“信号不丢”。
        self.force_poll_soon()
        time.sleep(4)
        ack_before = self.outbox_ack(nid, "dismissed")
        if not ack_before:
            raise av.Failure("offline dismissal ACK was not present in outbox before force-stop")
        observed_before = self.outbox_signal_observations()
        if not observed_before:
            raise av.Failure("no collected signal was present in outbox before force-stop")
        ack_key_before = ack_before["item"].get("id")

        self.force_stop()
        self.clear_logcat()
        self.start_service_directly()
        startup_line = self.wait_log_contains("服务启动：恢复本地队列", timeout=8)
        ack_after = self.outbox_ack(nid, "dismissed")
        if not ack_after or ack_after["item"].get("id") != ack_key_before:
            raise av.Failure("same queued ACK entry did not survive force-stop/restart")
        observed_after = set(self.outbox_signal_observations())
        preserved = [x for x in observed_before if x in observed_after]
        if not preserved:
            raise av.Failure("no pre-kill collected signal survived force-stop/restart")

        # 恢复网络本身也是证据：网络回调必须把这些持久化条目送出去。
        self.clear_logcat()
        self.set_network_enabled(True)
        self._network_disabled = False
        network_line = self.wait_log_contains("网络恢复/切换：开始立即补发队列", timeout=12)
        final = self.wait_notification_state(nid, "dismissed", timeout=25)
        uploaded_observed = self.wait_raw_signal_observed(preserved, timeout=25)
        restart_log = self.save_logcat("reliability-force-stop-restart.logcat.txt")
        return (
            "injected force-stop plus server redelivery and offline dismissal; asserted identical ACK entry id and pre-kill signal observedAt survive restart; "
            f"evidence: restore log '{restore_line.strip()[:95]}', dedupe log '{dedupe_line.strip()[:95]}', startup log '{startup_line.strip()[:95]}', network log '{network_line.strip()[:90]}', "
            f"raw_signals observed_at={uploaded_observed}, attempts={redelivered.get('attempts')}, final={final.get('state')}; logs={dedupe_log},{restart_log}"
        )

    # ---------- 2. network recovery ACK replay ----------

    def reliability_network_ack_replay(self) -> str:
        self.ensure_network_enabled()
        control_title = f"AGW-REL-NET-CONTROL-{av.now_ms()}"
        control_id = self.create_notification(control_title)
        self.force_poll_soon()
        self.wait_notification_state(control_id, "delivered", timeout=CLAIM_TIMEOUT)
        self.wait_notification_shade_contains(control_title, timeout=8)

        self._network_disabled = True
        self.set_network_enabled(False)
        self.wait_network_unusable()
        self.dismiss_notification_verified(control_title, control_id)
        time.sleep(2)
        if not self.outbox_ack(control_id, "dismissed"):
            raise av.Failure("offline control dismissal ACK was not queued locally")
        offline_state = self.notification(control_id).get("state")
        if offline_state != "delivered":
            raise av.Failure(f"offline control ACK reached server before network recovery: {offline_state}")

        race_title = f"AGW-REL-NET-RACE-{av.now_ms()}"
        race_id = self.create_notification(race_title)
        self.force_poll_soon()
        time.sleep(6)
        race_offline_state = self.notification(race_id).get("state")
        if race_offline_state not in ("queued", "scheduled"):
            raise av.Failure(f"race notification moved while network was off: {race_offline_state}")

        # 安全负例：MainActivity 必须是 exported launcher，因此其他应用/adb shell 都能伪造
        # notification id extra。race 此刻从未在本机展示，且外部调用者没有通知点击 token；
        # 伪造 read 不得沉淀成终态证据，也不得入队 ACK，否则第一次真实投递会被本地证据压制。
        self.shell(
            "am start -n "
            f"{PKG}/com.attentiongateway.android.ui.MainActivity --es agw_notification_id {race_id}",
            check=False,
        )
        forged_line = self.wait_log_contains(
            f"ignoring notification read without valid auth: {race_id}",
            timeout=6,
        )
        if self.read_user_actions().get(race_id):
            raise av.Failure("forged read for an unshown notification was persisted as terminal evidence")
        if self.outbox_ack(race_id, "read"):
            raise av.Failure("forged read for an unshown notification was queued as an ACK")

        self.clear_logcat()
        started = time.time()
        self.set_network_enabled(True)
        self._network_disabled = False
        network_line = self.wait_log_contains("网络恢复/切换：开始立即补发队列", timeout=12)
        control = self.wait_notification_state(control_id, "dismissed", timeout=20)
        self.wait_notification_state(race_id, "delivered", timeout=20)
        self.wait_notification_shade_contains(race_title, timeout=8)
        normal_elapsed = time.time() - started
        if normal_elapsed > 20:
            raise av.Failure(f"normal network-recovery ACK/pull took {normal_elapsed:.1f}s, exceeding the 20s callback evidence bound")

        # 第二阶段用刚补拉并真实展示的 race 通知制造用户指出的竞态：用户离线划掉它，
        # 随后 ACK 在本地被精确移除（模拟永远丢失），server 因未确认重入队。
        # 通知栏此时为空，但持久化的 dismissed 用户动作必须优先于 activeNotifications：
        # 不重弹，并应补发同一个 dismissed ACK 把 server 状态修正回来。
        self._network_disabled = True
        self.set_network_enabled(False)
        self.wait_network_unusable()
        self.dismiss_notification_verified(race_title, race_id)
        time.sleep(2)
        if not self.outbox_ack(race_id, "dismissed"):
            raise av.Failure("offline race dismissal ACK was not queued locally")
        persisted_action = self.read_user_actions().get(race_id)
        if persisted_action != "dismissed":
            raise av.Failure(f"dismissed user action was not durably persisted before ACK loss: {persisted_action}")
        self.mark_redeliverable(race_id)
        self.force_stop()
        self.remove_outbox_ack(race_id, "dismissed")
        if self.outbox_ack(race_id, "dismissed"):
            raise av.Failure("ACK-loss fault injection failed; dismissed ACK is still in outbox")
        self.start_service_directly()

        self.clear_logcat()
        race_started = time.time()
        self.set_network_enabled(True)
        self._network_disabled = False
        race_network_line = self.wait_log_contains("网络恢复/切换：开始立即补发队列", timeout=12)
        suppression_line = self.wait_log_contains(f"本地 dismissed 终态证据抑制租约重投，补发该 ACK: {race_id}", timeout=12)
        if race_title in self.notification_dump():
            raise av.Failure(f"dismissed notification reappeared after lease redelivery: {race_title}")
        race_final = self.wait_notification_state(race_id, "dismissed", timeout=20)
        if int(race_final.get("attempts") or 0) < 2:
            raise av.Failure(f"lease redelivery was not claimed before the terminal ACK; attempts={race_final.get('attempts')}")
        race_elapsed = time.time() - race_started
        log_name = self.save_logcat("reliability-network-recovery.logcat.txt")
        return (
            "injected two radio outages: first proved the recovery callback itself replays an offline dismissal ACK and pulls an offline-created notification inside 20s; "
            "then durably swiped the pulled notification, deleted that dismissed ACK locally to simulate permanent ACK loss, and requeued it server-side; "
            "asserted persisted terminal user evidence suppressed re-showing and replayed a dismissed ACK; "
            f"evidence: forged-read rejection '{forged_line.strip()[:70]}', callback log '{network_line.strip()[:80]}', race callback '{race_network_line.strip()[:80]}', suppression log '{suppression_line.strip()[:95]}', "
            f"normal elapsed={normal_elapsed:.1f}s, race elapsed={race_elapsed:.1f}s, control attempts={control.get('attempts')}, race attempts={race_final.get('attempts')}; log={log_name}"
        )


    def expand_notification_group_containing(self, title: str) -> bool:
        """如果目标在系统自动分组的折叠 children_container 里，只点组头的 Expand。"""
        root = self.ui_xml()
        parent = {child: node for node in root.iter("node") for child in list(node)}
        target = None
        for node in root.iter("node"):
            if title in node.get("text", ""):
                target = node
                break
        if target is None:
            return False

        children_container = None
        cursor = target
        while cursor is not None:
            if cursor.get("resource-id") == "com.android.systemui:id/notification_children_container":
                children_container = cursor
                break
            cursor = parent.get(cursor)
        if children_container is None:
            return False

        for node in children_container.iter("node"):
            if node.get("resource-id") != "android:id/expand_button" or node.get("content-desc") != "Expand":
                continue
            # 组头 Expand 的直接上级链先遇到 children_container；单条通知自己的
            # BigText Expand 会先遇到它自己的 expandableNotificationRow，不能点错。
            cursor = parent.get(node)
            group_header_button = False
            while cursor is not None:
                if cursor is children_container:
                    group_header_button = True
                    break
                if cursor.get("resource-id") == "com.android.systemui:id/expandableNotificationRow":
                    break
                cursor = parent.get(cursor)
            if group_header_button:
                x, y = self.center(node)
                self.shell(f"input tap {x} {y}")
                time.sleep(1.2)
                return True
        return False

    def click_notification_verified(self, title: str, notification_id: str) -> None:
        # 真实点开通知（不是直接伪造 am start extra），验证通知里的鉴权 token 能走通 read 路径。
        last_ui_error = ""
        last_tap = ""
        for attempt in range(3):
            self.expand_notifications()
            try:
                self.expand_notification_group_containing(title)
                node = self.wait_text(title, timeout=5)
                # 通知栏展开动画期间 uiautomator 可能读到中间帧坐标；点这种坐标会落在
                # 空白处并把 shade 收回去，下一轮又重复同样的动画竞态。等同一文本的
                # bounds 连续两次稳定后再点。
                stable_node = node
                last_bounds = node.get("bounds", "")
                for _ in range(8):
                    time.sleep(0.35)
                    current = self.find_text(title)
                    current_bounds = current.get("bounds", "")
                    stable_node = current
                    if current_bounds == last_bounds:
                        break
                    last_bounds = current_bounds
                x, y = self.center(stable_node)
                last_tap = f"{x},{y} bounds={stable_node.get('bounds')} pkg={stable_node.get('package')} id={stable_node.get('resource-id')}"
                self.shell(f"input tap {x} {y}")
                time.sleep(0.3)
            except av.Failure as e:
                last_ui_error = str(e)
                if attempt == 2:
                    raise
                continue
            deadline = time.time() + 4
            while time.time() < deadline:
                if self.read_user_actions().get(notification_id) == "read":
                    return
                # read 后的 delete intent 仍可能覆盖成 dismissed；日志证明点击 read 路径已经走通。
                if any(f"已记录 read: {notification_id}" in line for line in self.logcat_lines(("AgwMain",))):
                    return
                time.sleep(0.3)
        try:
            visible = self.node_texts()[-20:] if not last_ui_error else []
        except Exception:
            visible = []
        raise av.Failure(
            f"real notification click did not persist read user action for {notification_id}; "
            f"shadePresent={title in self.notification_dump()}; uiError={last_ui_error}; lastTap={last_tap}; visible={visible}"
        )

    # ---------- 3. corrupted persistence self-heal ----------

    def reliability_corrupted_persistence(self) -> str:
        self.ensure_network_enabled()
        title = f"AGW-REL-CORRUPT-{av.now_ms()}"
        nid = self.create_notification(title)
        self.force_poll_soon()
        initial = self.wait_notification_state(nid, "delivered", timeout=CLAIM_TIMEOUT)
        initial_attempts = int(initial.get("attempts") or 0)
        self.wait_notification_pred(
            nid,
            lambda item: bool(item.get("deliveryConfirmedAt")),
            timeout=35,
            description="initial delivered confirmation",
        )
        if nid not in self.read_delivered_ids():
            raise av.Failure("notification id was not durably persisted before corruption injection")

        # 先让重传队列真实非空：断网心跳会把至少一条 signal 留在 outbox。
        # 否则截断空队列只能证明坏 JSON 不崩溃，证明不了「损坏条目被丢弃」。
        self._network_disabled = True
        self.set_network_enabled(False)
        self.wait_network_unusable()
        self.force_poll_soon()
        time.sleep(4)
        corrupt_signal_count = len(self.outbox_signal_observations())
        if corrupt_signal_count == 0:
            raise av.Failure("outbox had no queued signal before corruption injection")

        # 注入：server 端这条 delivered 从没收到确认；客户端两个持久化文件同时被截成半截。
        self.rewrite_claim_as_unconfirmed(nid)
        self.force_stop()
        outbox_path = self.app_path(OUTBOX_FILE)
        delivered_path = self.app_path(DELIVERED_PREFS)
        outbox_len, outbox_cut = self.truncate_app_file(outbox_path)
        delivered_len, delivered_cut = self.truncate_app_file(delivered_path)

        self.clear_logcat()
        self.start_service_directly()
        outbox_warning = self.wait_log_contains("队列文件损坏", timeout=8)
        prefs_warning = self.wait_log_contains("Cannot read", timeout=8)
        if "agw_delivered.xml" not in prefs_warning:
            raise av.Failure(f"SharedPreferences corruption warning did not name agw_delivered.xml: {prefs_warning}")
        corruption_lines = self.logcat_lines(("AgwOutbox", "SharedPreferencesImpl", "AndroidRuntime"))
        if any("FATAL EXCEPTION" in line for line in corruption_lines):
            raise av.Failure("app crashed after corrupted persistence injection")

        self.set_network_enabled(True)
        self._network_disabled = False
        self.force_poll_soon()
        recovered = self.wait_confirmed_redelivery(nid, initial_attempts, timeout=140)
        # 自愈后必须有新的可解析主文件；损坏的 outbox 原件要隔离成 .corrupt 证据。
        try:
            self.read_outbox()
        except json.JSONDecodeError as e:
            raise av.Failure(f"outbox.json is still invalid after restart: {e}")
        if not self.app_file_exists(self.app_path(OUTBOX_CORRUPT)):
            raise av.Failure("corrupted outbox was not quarantined as outbox.json.corrupt")
        try:
            delivered_ids = self.read_delivered_ids()
        except ET.ParseError as e:
            raise av.Failure(f"agw_delivered.xml is still invalid after recovery: {e}")
        if nid not in delivered_ids:
            raise av.Failure("recovered notification id was not persisted in the rebuilt delivered cache")
        log_name = self.save_logcat("reliability-corruption.logcat.txt")
        return (
            "injected backdated unconfirmed server lease plus half-file truncation of outbox.json and agw_delivered.xml; "
            "asserted no crash, corruption warnings, quarantined outbox, valid rebuilt files, cache contains id, and lease redelivery becomes confirmed; "
            f"evidence: pre-corruption queuedSignals={corrupt_signal_count}, outbox {outbox_len}->{outbox_cut} bytes, delivered-cache {delivered_len}->{delivered_cut} bytes, "
            f"outbox warning '{outbox_warning.strip()[:90]}', prefs warning '{prefs_warning.strip()[:90]}', "
            f"attempts={recovered.get('attempts')}, confirmedAt={recovered.get('deliveryConfirmedAt')}; log={log_name}"
        )

    # ---------- 4. dedupe expiry and capacity boundaries ----------

    def reliability_dedupe_boundaries(self) -> str:
        self.ensure_network_enabled()
        # 三条边界通知先真实弹出。SIGKILL/普通崩溃不会移除系统通知；随后停止服务并杀进程，
        # 再注入 513 条持久化缓存。这样保留在缓存内的 id 仍对应活着的系统通知，
        # 可以精确区分「仍活着应 suppress」和「被 LRU 淘汰后允许重投」。
        stamp = av.now_ms()
        expired_title = f"AGW-REL-EXP-{stamp}"
        cap_in_title = f"AGW-REL-CAP-IN-{stamp}"
        cap_out_title = f"AGW-REL-CAP-OUT-{stamp}"
        expired_id = self.create_notification(expired_title)
        cap_in_id = self.create_notification(cap_in_title)
        cap_out_id = self.create_notification(cap_out_title)
        self.force_poll_soon()
        initial_items = {}
        for nid in (expired_id, cap_in_id, cap_out_id):
            item = self.wait_notification_state(nid, "delivered", timeout=CLAIM_TIMEOUT)
            initial_items[nid] = item
            self.wait_notification_pred(
                nid,
                lambda row: bool(row.get("deliveryConfirmedAt")),
                timeout=35,
                description=f"initial delivered confirmation {nid}",
            )
            if nid not in self.read_delivered_ids():
                raise av.Failure(f"boundary notification id was not durably persisted before cache-boundary injection: {nid}")

        # 注入「最后一次领取没有确认且 attempts 已耗尽」，让 server 的真实租约恢复任务
        # 把这条已经真实弹出过的通知转成 expired。随后再模拟同 id 的迟到重复投递，
        # 本地缓存必须仍认得它是已处理，而不是因为 server 已过期就再弹一次。
        self.force_attempts_exhausted_unconfirmed(expired_id)
        expired_state = self.wait_notification_state(expired_id, "expired", timeout=35)
        if int(expired_state.get("attempts") or 0) < 5:
            raise av.Failure(f"expired boundary notification attempts={expired_state.get('attempts')}, expected lease-exhausted 5")

        self.stop_service_and_process()
        dump_after_kill = self.notification_dump()
        for title in (expired_title, cap_in_title, cap_out_title):
            if title not in dump_after_kill:
                raise av.Failure(f"SIGKILL/service-stop unexpectedly removed active notification: {title}")

        self.mark_redeliverable(expired_id, clear_expiry=True)
        self.mark_redeliverable(cap_in_id)
        self.mark_redeliverable(cap_out_id)

        # 容量边界注入顺序：cap_out 最旧；再加 510 个 filler；expiry id 和 cap_in 是
        # 第 512/513 个。restore 到容量 512 时只淘汰 cap_out，保留 expiry id 与 cap_in。
        fillers = [str(uuid.uuid4()) for _ in range(510)]
        injected_ids = [cap_out_id, *fillers, expired_id, cap_in_id]
        if len(injected_ids) != 513:
            raise av.Failure(f"test construction error: injected {len(injected_ids)} ids")
        self.write_delivered_ids(injected_ids)

        self.clear_logcat()
        self.start_service_directly()
        self.force_poll_soon()
        expired_redelivered = self.wait_confirmed_redelivery(expired_id, int(initial_items[expired_id].get("attempts") or 0))
        cap_in_item = self.wait_confirmed_redelivery(cap_in_id, int(initial_items[cap_in_id].get("attempts") or 0))
        cap_out_item = self.wait_confirmed_redelivery(cap_out_id, int(initial_items[cap_out_id].get("attempts") or 0))
        time.sleep(2)

        lines = self.logcat_lines(("AgwService",))
        for expected in (expired_id, cap_in_id):
            if not any(f"重复投递被本地持久化去重抑制，补发 delivered ACK: {expected}" in line for line in lines):
                raise av.Failure(f"missing duplicate-suppression log for {expected}")
            if any(f"通知已展示: {expected}" in line for line in lines):
                raise av.Failure(f"capacity-retained id was re-shown despite surviving the 512 boundary: {expected}")
        cap_out_show_count = sum(1 for line in lines if f"通知已展示: {cap_out_id}" in line)
        if cap_out_show_count != 1:
            raise av.Failure(f"oldest 513th-boundary id show count after LRU eviction = {cap_out_show_count}, expected exactly one")
        if any(f"重复投递被本地持久化去重抑制，补发 delivered ACK: {cap_out_id}" in line for line in lines):
            raise av.Failure("oldest 513th-boundary id was incorrectly retained/suppressed")

        # 正向/反向安全边界：伪造 extra 必须失败，且不能把仍活着的通知从通知栏清掉；
        # 真实通知点击携带的 token 必须能持久化 read。cap_out 此时仍活着且没有任何用户终态动作。
        self.shell(
            "am start -n "
            f"{PKG}/com.attentiongateway.android.ui.MainActivity --es agw_notification_id {cap_out_id}",
            check=False,
        )
        forged_active_line = self.wait_log_contains(
            f"ignoring notification read without valid auth: {cap_out_id}",
            timeout=6,
        )
        time.sleep(1)
        if cap_out_title not in self.notification_dump():
            raise av.Failure("forged click removed the live notification before authentication")
        if self.read_user_actions().get(cap_out_id):
            raise av.Failure("forged click on a live notification persisted terminal evidence")

        # 轮换 gateway token 后，真实点击仍必须有效：点击签名秘密独立于 server 凭证。
        # 这是升级/换 token 场景；此时不再要求 server 接受后续 ACK，只验证本地 read 证据路径。
        self.launch()
        self.configure_connection(self.app_url or "", "rotated-gateway-token")
        self.click_notification_verified(cap_out_title, cap_out_id)

        delivered_ids = self.read_delivered_ids()
        if len(delivered_ids) != 512:
            raise av.Failure(f"delivered cache size after insertion is {len(delivered_ids)}, expected capacity 512")
        if expired_id not in delivered_ids or cap_in_id not in delivered_ids or cap_out_id not in delivered_ids:
            raise av.Failure("final LRU cache does not contain the three real ids after cap_out display")
        log_name = self.save_logcat("reliability-dedupe-boundaries.logcat.txt")
        return (
            "injected lease-exhausted expiry for a notification that had really been shown, then redelivered that expired id plus a 513-entry persisted LRU cache; "
            "asserted the expired id and id at positions 512/513 suppress live duplicates, the oldest entry is evicted at capacity 512 and is re-shown exactly once, a real click on that notification persists read through the auth-token path, final cache size stays 512; "
            f"evidence: forged-live rejection '{forged_active_line.strip()[:70]}', expired attempts={expired_redelivered.get('attempts')}, cap-in attempts={cap_in_item.get('attempts')}, cap-out attempts={cap_out_item.get('attempts')}, "
            f"cacheSize={len(delivered_ids)}; log={log_name}"
        )

    # ---------- runner ----------

    def cleanup(self) -> None:
        try:
            # 正常路径不会走到物理机 reverse；这里兜底清理启动中断时可能留下的映射。
            self.adb_cmd("reverse", "--remove", f"tcp:{self.port}", check=False)
        except Exception:
            pass
        super().cleanup()

    def run(self) -> int:
        # 先做只读的 emulator 判定；物理机在解锁/启动 server/adb reverse 之前就必须拒绝。
        if not self.is_emulator():
            raise SystemExit("android-reliability is emulator-only: it toggles radios, force-stops the app, and rewrites private cache files")
        self.prepare_unlocked_device()
        self.start_server()
        print(f"device={self.serial} emulator={self.is_emulator()} server={self.base_url} app_url={self.app_url}")
        print(f"artifacts={self.artifacts}")

        setup_ok = self.check("setup fresh APK, real server and collection", self.setup_reliability_device)
        if setup_ok and self.device_id:
            self.check("force-stop restart preserves signals/ACKs and persistent dedupe", self.reliability_force_stop_recovery)
            self.check("network recovery callback replays offline ACK and pulls", self.reliability_network_ack_replay)
            self.check("corrupted outbox/cache self-heals without losing unconfirmed notification", self.reliability_corrupted_persistence)
            self.check("delivered-id dedupe expiry and 512-capacity boundaries", self.reliability_dedupe_boundaries)
        else:
            for name in (
                "force-stop restart preserves signals/ACKs and persistent dedupe",
                "network recovery callback replays offline ACK and pulls",
                "corrupted outbox/cache self-heals without losing unconfirmed notification",
                "delivered-id dedupe expiry and 512-capacity boundaries",
            ):
                self.skip(name, "setup failed")

        fails = [r for r in self.results if r.status == "FAIL"]
        passes = sum(1 for r in self.results if r.status == "PASS")
        print(f"\nSUMMARY PASS={passes} FAIL={len(fails)} SKIP={sum(1 for r in self.results if r.status == 'SKIP')} MANUAL={sum(1 for r in self.results if r.status == 'MANUAL')}")
        report = self.artifacts / "android-reliability-results.json"
        report.write_text(json.dumps([r.__dict__ for r in self.results], ensure_ascii=False, indent=2))
        print(f"report={report}")
        return 1 if fails else 0


def parse_args() -> argparse.Namespace:
    p = argparse.ArgumentParser(description="Deep Android reliability fault-injection checks")
    p.add_argument("--apk", default=str(ROOT / "clients/android/app/build/outputs/apk/debug/app-debug.apk"))
    p.add_argument("--adb", default=None)
    p.add_argument("--serial", default=None)
    p.add_argument("--server-url", default=None, help="external servers are rejected; managed DB fault injection is required")
    p.add_argument("--external-server-is-test", action="store_true")
    p.add_argument("--app-server-url", default=None, help="rejected; the emulator URL is derived from the managed test server")
    p.add_argument("--token", default=None)
    p.add_argument("--port", type=int, default=0)
    p.add_argument("--artifacts", default=str(ROOT / "artifacts/android-reliability"))
    p.add_argument("--package", default=None)
    p.add_argument("--skip-breakpoint-wait", action="store_true", help=argparse.SUPPRESS)
    p.add_argument("--include-soak", action="store_true", help=argparse.SUPPRESS)
    return p.parse_args()


def main() -> int:
    global PKG
    args = parse_args()
    if args.server_url or args.app_server_url:
        raise SystemExit(
            "android-reliability requires a managed server because it injects SQLite lease/expiry faults; "
            "omit --server-url/--app-server-url so the emulator cannot be pointed at a live gateway"
        )
    apk = Path(args.apk).resolve()
    if not apk.exists():
        raise SystemExit(f"APK not found: {apk}; build it first or pass --apk")
    detected = av.detect_apk_package(apk)
    PKG = args.package or detected or PKG
    av.PKG = PKG
    runner = ReliabilityRunner(args)
    try:
        return runner.run()
    finally:
        runner.cleanup()


if __name__ == "__main__":
    raise SystemExit(main())
