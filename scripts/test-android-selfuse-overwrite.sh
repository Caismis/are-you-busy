#!/usr/bin/env bash
# 真实覆盖安装验收：两次独立构建固定签名 APK，安装第一份、注入已投递缓存数据，
# 再用第二份覆盖安装，断言 Android 没丢私有数据。
#
# 该测试会卸载/重装 debug 包，因此只允许 emulator，避免误伤物理机数据。

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT_DIR="${1:-$ROOT/artifacts/android-selfuse-overwrite}"
PKG="com.attentiongateway.android.debug"
ADB_BIN="${ADB:-}"
if [[ -z "$ADB_BIN" ]]; then
  if command -v adb >/dev/null 2>&1; then
    ADB_BIN="$(command -v adb)"
  else
    ADB_BIN="$HOME/android-sdk/platform-tools/adb"
  fi
fi
if [[ ! -x "$ADB_BIN" ]]; then
  echo "FAIL: adb not found at $ADB_BIN" >&2
  exit 1
fi

mapfile -t devices < <("$ADB_BIN" devices | awk 'NR>1 && $2=="device" {print $1}')
if [[ "${#devices[@]}" -ne 1 ]]; then
  echo "FAIL: need exactly one connected adb device, found ${#devices[@]}: ${devices[*]:-none}" >&2
  exit 1
fi
serial="${devices[0]}"
adb() { "$ADB_BIN" -s "$serial" "$@"; }

qemu="$(adb shell getprop ro.kernel.qemu 2>/dev/null | tr -d '\r' || true)"
if [[ "$qemu" != "1" ]]; then
  echo "FAIL: overwrite test uninstalls/reinstalls the debug package and is emulator-only" >&2
  exit 1
fi

rm -rf "$OUT_DIR"
mkdir -p "$OUT_DIR"

echo "build A (incremental output path)"
"$ROOT/scripts/build-android-release.sh" "$OUT_DIR/a" >"$OUT_DIR/build-a.log" 2>&1

echo "clean and build B (independent rebuild)"
(cd "$ROOT/clients/android" && ./gradlew --no-daemon clean >"$OUT_DIR/clean.log" 2>&1)
"$ROOT/scripts/build-android-release.sh" "$OUT_DIR/b" >"$OUT_DIR/build-b.log" 2>&1

apk_a=( "$OUT_DIR"/a/attention-gateway-android-selfuse-*.apk )
apk_b=( "$OUT_DIR"/b/attention-gateway-android-selfuse-*.apk )
if [[ ! -f "${apk_a[0]}" || ! -f "${apk_b[0]}" ]]; then
  echo "FAIL: expected APK artifact missing" >&2
  exit 1
fi

cert_a="$(grep -a 'Signer #1 certificate SHA-256 digest:' "$OUT_DIR/build-a.log" | head -n1 | sed 's/.*digest: //')"
cert_b="$(grep -a 'Signer #1 certificate SHA-256 digest:' "$OUT_DIR/build-b.log" | head -n1 | sed 's/.*digest: //')"
if [[ -z "$cert_a" || "$cert_a" != "$cert_b" ]]; then
  echo "FAIL: rebuilt APK certificate digests differ or missing: A=$cert_a B=$cert_b" >&2
  exit 1
fi
echo "PASS rebuilt APKs use the same certificate: $cert_a"

echo "install A fresh"
adb uninstall "$PKG" >/dev/null 2>&1 || true
adb install "${apk_a[0]}" >"$OUT_DIR/install-a.log" 2>&1
adb shell monkey -p "$PKG" -c android.intent.category.LAUNCHER 1 >/dev/null 2>&1 || true
sleep 2
adb shell am force-stop "$PKG" >/dev/null 2>&1 || true

xml='<?xml version="1.0" encoding="utf-8" standalone="yes" ?><map><string name="ids">overwrite-keep-001</string><string name="user_actions">overwrite-keep-001&#9;dismissed</string></map>'
printf '%s' "$xml" | adb shell "run-as $PKG sh -c 'cat > shared_prefs/agw_delivered.xml'" 2>"$OUT_DIR/seed.err"
seeded="$(adb shell run-as "$PKG" cat "/data/data/$PKG/shared_prefs/agw_delivered.xml" 2>&1 || true)"
printf '%s\n' "$seeded" > "$OUT_DIR/seeded-agw_delivered.xml.log"
if [[ "$seeded" != *overwrite-keep-001* || "$seeded" != *dismissed* ]]; then
  echo "FAIL: could not seed delivered cache; see seeded-agw_delivered.xml.log" >&2
  exit 1
fi
first_before="$(adb shell dumpsys package "$PKG" | grep 'firstInstallTime=' | head -n1 | sed 's/^ *//')"

echo "install independently rebuilt B over A"
adb install -r "${apk_b[0]}" >"$OUT_DIR/install-b.log" 2>&1
if ! grep -q 'Success' "$OUT_DIR/install-b.log"; then
  echo "FAIL: overwrite install failed; see install-b.log" >&2
  exit 1
fi

after="$(adb shell run-as "$PKG" cat "/data/data/$PKG/shared_prefs/agw_delivered.xml" 2>&1 || true)"
printf '%s\n' "$after" > "$OUT_DIR/after-agw_delivered.xml.log"
first_after="$(adb shell dumpsys package "$PKG" | grep 'firstInstallTime=' | head -n1 | sed 's/^ *//')"
last_after="$(adb shell dumpsys package "$PKG" | grep 'lastUpdateTime=' | head -n1 | sed 's/^ *//')"
{
  echo "before $first_before"
  echo "after  $first_after"
  echo "after  $last_after"
} > "$OUT_DIR/package-times.log"

if [[ "$after" != *overwrite-keep-001* || "$after" != *dismissed* ]]; then
  echo "FAIL: delivered cache data missing after overwrite install" >&2
  exit 1
fi
if [[ -z "$first_before" || "$first_before" != "$first_after" ]]; then
  echo "FAIL: firstInstallTime changed; Android treated this as a fresh install rather than data-preserving upgrade" >&2
  exit 1
fi

echo "PASS overwrite install preserved delivered cache ids/user action"
echo "PASS firstInstallTime unchanged: ${first_before#firstInstallTime=}"
echo "artifacts=$OUT_DIR"
