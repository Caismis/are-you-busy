#!/usr/bin/env bash
# 构建「自用分发」Android APK。
#
# 这里故意构建 debug variant：它使用仓库内公开的固定 debug 签名，任何机器产出的 APK
# 都能互相覆盖安装并保留本机数据。它不是 Google Play / 应用商店意义上的 release 签名。

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GRADLE_FILE="$ROOT/clients/android/app/build.gradle.kts"
OUT_DIR="${1:-$ROOT/artifacts/android-selfuse}"
# 调用方传入相对路径时按调用时的 cwd 解释；脚本稍后会 cd 到 clients/android 构建。
case "$OUT_DIR" in
  /*) ;;
  *) OUT_DIR="$(pwd)/$OUT_DIR" ;;
esac

version_code="$(sed -n 's/^[[:space:]]*versionCode[[:space:]]*=[[:space:]]*\([0-9][0-9]*\).*/\1/p' "$GRADLE_FILE" | head -n 1)"
version_name="$(sed -n 's/^[[:space:]]*versionName[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' "$GRADLE_FILE" | head -n 1)"

if [[ ! "$version_code" =~ ^[0-9]+$ || -z "$version_name" ]]; then
  echo "FAIL: unable to read versionCode/versionName from $GRADLE_FILE" >&2
  exit 1
fi

cd "$ROOT/clients/android"
if [[ -z "${ANDROID_HOME:-}" && -z "${ANDROID_SDK_ROOT:-}" && ! -f local.properties && -d "$HOME/android-sdk" ]]; then
  export ANDROID_HOME="$HOME/android-sdk"
  export ANDROID_SDK_ROOT="$HOME/android-sdk"
fi
./gradlew --no-daemon assembleDebug

src="$ROOT/clients/android/app/build/outputs/apk/debug/app-debug.apk"
if [[ ! -f "$src" ]]; then
  echo "FAIL: APK not found after assembleDebug: $src" >&2
  exit 1
fi

mkdir -p "$OUT_DIR"
artifact="$OUT_DIR/attention-gateway-android-selfuse-v${version_name}-vc${version_code}.apk"
cp "$src" "$artifact"
(
  cd "$OUT_DIR"
  sha256sum "$(basename "$artifact")" > "$(basename "$artifact").sha256"
)

apksigner=""
aapt=""
for sdk_root in "${ANDROID_HOME:-}" "${ANDROID_SDK_ROOT:-}" "$HOME/android-sdk" "/usr/local/lib/android/sdk"; do
  [[ -d "$sdk_root/build-tools" ]] || continue
  candidate="$(find "$sdk_root/build-tools" -maxdepth 2 -type f -name apksigner 2>/dev/null | sort -V | tail -n 1)"
  if [[ -n "$candidate" && -z "$apksigner" ]]; then
    apksigner="$candidate"
  fi
  candidate="$(find "$sdk_root/build-tools" -maxdepth 2 -type f -name aapt 2>/dev/null | sort -V | tail -n 1)"
  if [[ -n "$candidate" && -z "$aapt" ]]; then
    aapt="$candidate"
  fi
  if [[ -n "$apksigner" && -n "$aapt" ]]; then
    break
  fi
done

if [[ -z "$aapt" ]]; then
  echo "FAIL: aapt not found; cannot prove APK versionCode/versionName" >&2
  exit 1
fi
# awk 读完整输出而不是 head 提前关管道；否则 pipefail 下 aapt 收到 SIGPIPE 会误报失败。
badging="$("$aapt" dump badging "$artifact" 2>/dev/null | awk 'NR==1')"
if [[ "$badging" != *"versionCode='$version_code'"* || "$badging" != *"versionName='$version_name'"* ]]; then
  echo "FAIL: APK version metadata mismatch: $badging; want versionCode='$version_code' versionName='$version_name'" >&2
  exit 1
fi

echo "APK: $artifact"
echo "SHA256: $(cut -d' ' -f1 "$artifact.sha256")"
if [[ -n "$apksigner" ]]; then
  "$apksigner" verify --print-certs "$artifact" | sed -n '1,3p'
else
  echo "WARN: apksigner not found; skipped certificate digest printout" >&2
fi
