#!/usr/bin/env bash
# test_dedup_negative_control.sh — 连点去重断言的负对照。
#
# 负对照回答的问题是：「5 次连点只产生 1 倍请求」这个断言，有没有可能
# 在去重逻辑完全失效时依然假绿？证明方法：真的把守卫去掉（变异构建），
# 断言必须变红、且红的原因必须是 dedup violated。变异注入前先断言替换
# 真的发生——静默失败的变异测的是没变的代码（本会话实测踩过的坑）。
#
# 流程：备份源码 → sed 变异（守卫改成 if (false)）→ 构建变异 APK →
# --only=test-connection-dedup 跑断言（预期 FAIL）→ 恢复源码并重建清洁 APK →
# 只有断言按预期变红，本负对照才 PASS。
#
# 运行：bash scripts/test_dedup_negative_control.sh（需要 emulator + 已配置好
# 的 Android 构建环境；耗时约 5-8 分钟，主要是两次 gradle 构建）
set -euo pipefail

export ANDROID_HOME="${ANDROID_HOME:-$HOME/android-sdk}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MAIN_ACTIVITY="$ROOT/clients/android/app/src/main/java/com/attentiongateway/android/ui/MainActivity.kt"
BACKUP="$(mktemp)"
ADB_BIN="${ADB:-$HOME/android-sdk/platform-tools/adb}"

cleanup() {
    if [ -f "$BACKUP" ]; then
        cp "$BACKUP" "$MAIN_ACTIVITY" || true
    fi
}
trap cleanup EXIT

cp "$MAIN_ACTIVITY" "$BACKUP"

echo "== step 1: inject mutation (disable the in-flight guard) =="
python3 - "$MAIN_ACTIVITY" <<'PYEOF'
import sys
path = sys.argv[1]
src = open(path).read()
# 两处都要拆——实测教训：第一次只拆 guard 时断言依然绿，因为
# isEnabled=false 是独立的第二道防线，连点打在禁用按钮上根本不产生点击事件。
# 两道防线同时拆除才能构造出「真的坏掉」的变体。
old1 = "        if (connectionTestInFlight) return\n"
new1 = "        if (false) return  // MUTATION: dedup guard disabled for negative control\n"
old2 = "        btnTestConnection.isEnabled = false\n"
new2 = "        // MUTATION: button stays enabled for negative control\n"
for old, new, label in ((old1, new1, "in-flight guard"), (old2, new2, "button disable")):
    if old not in src:
        print(f"FATAL: mutation anchor not found for {label} — negative control cannot run", file=sys.stderr)
        sys.exit(2)
    src = src.replace(old, new, 1)
open(path, "w").write(src)
print("mutation injected: both dedup defenses disabled (guard + button disable)")
PYEOF

echo "== step 2: build mutant APK =="
cd "$ROOT/clients/android"
./gradlew :app:assembleDebug -q 2>&1 | tail -2 || { echo "FATAL: mutant build failed"; exit 2; }
cd "$ROOT"

echo "== step 3: run dedup assertion against mutant — it MUST go red =="
# 日志必须先删后跑、跑后断言非空：否则 grep 命中的是上次残留，
# 「变异体正确变红」会因为陈年日志而假绿——负对照自己假绿是最糟的位置。
MUTANT_LOG=/tmp/agw-dedup-mutant.log
rm -f "$MUTANT_LOG"
set +e
python3 scripts/android_verify.py --only test-connection-dedup --artifacts /tmp/agw-dedup-mutant > "$MUTANT_LOG" 2>&1
verify_rc=$?
set -e
if [ ! -s "$MUTANT_LOG" ]; then
    echo "NEGATIVE-CONTROL FAIL: verify log missing or empty — this run produced no evidence at all"
    exit 1
fi
# 本次运行标记：日志必须提到本次的 artifacts 目录，证明内容来自这一次执行。
if ! grep -q "agw-dedup-mutant" "$MUTANT_LOG"; then
    echo "NEGATIVE-CONTROL FAIL: log has no this-run marker (artifacts path) — refusing to trust its content"
    exit 1
fi

echo "== step 4: restore source and rebuild clean APK =="
cp "$BACKUP" "$MAIN_ACTIVITY"
rm -f "$BACKUP"
cd "$ROOT/clients/android"
./gradlew :app:assembleDebug -q 2>&1 | tail -2 || echo "WARN: clean rebuild failed; restore manually"
cd "$ROOT"

echo "== verdict =="
if [ $verify_rc -eq 0 ]; then
    echo "NEGATIVE-CONTROL FAIL: dedup assertion PASSED against the mutant build — the assertion is vacuous"
    exit 1
fi
if grep -q "rapid-click dedup violated" "$MUTANT_LOG"; then
    echo "NEGATIVE-CONTROL PASS: mutant build turned the assertion red for the right reason:"
    violated_line="$(grep "rapid-click dedup violated" "$MUTANT_LOG" | head -1)"
    echo "$violated_line"
    exit 0
fi
echo "NEGATIVE-CONTROL FAIL: assertion red but for the wrong reason (not 'dedup violated'):"
grep -i "fail" "$MUTANT_LOG" | head -5 || true
exit 1
