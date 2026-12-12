#!/usr/bin/env bash
# 校验 server API、Android APK 与准备打的 git tag 使用同一个 SemVer。
# 用法：scripts/check-release-version.sh v1.2.3

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TAG="${1:-}"

if [[ ! "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "FAIL: version must be a strict semver tag like v1.2.3; got '${TAG}'" >&2
  exit 1
fi
VERSION="${TAG#v}"

server_version="$(sed -n 's/^[[:space:]]*Version = "\([^"]*\)".*/\1/p' "$ROOT/server/internal/api/server.go" | head -n 1)"
android_name="$(sed -n 's/^[[:space:]]*versionName[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' "$ROOT/clients/android/app/build.gradle.kts" | head -n 1)"
android_code="$(sed -n 's/^[[:space:]]*versionCode[[:space:]]*=[[:space:]]*\([0-9][0-9]*\).*/\1/p' "$ROOT/clients/android/app/build.gradle.kts" | head -n 1)"

fail=0
if [[ "$server_version" != "$VERSION" ]]; then
  echo "FAIL: server/internal/api/server.go Version='$server_version', want '$VERSION'" >&2
  fail=1
fi
if [[ "$android_name" != "$VERSION" ]]; then
  echo "FAIL: Android versionName='$android_name', want '$VERSION'" >&2
  fail=1
fi
if [[ ! "$android_code" =~ ^[0-9]+$ ]]; then
  echo "FAIL: Android versionCode is missing or not numeric: '$android_code'" >&2
  fail=1
fi
if [[ "$fail" -ne 0 ]]; then
  exit 1
fi

echo "PASS: release version $TAG aligned (server=$server_version android=$android_name versionCode=$android_code)"
