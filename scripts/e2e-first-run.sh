#!/usr/bin/env bash
# 用户视角的「从零到通」最终验收：全新 artifact 目录、数据库和凭证，
# 串起真实 server、Windows agent、Android emulator、WebUI 和两个 MCP Agent。
#
# 复用 e2e-cross-device 的真实客户端 harness，避免把脆弱的模拟器/浏览器驱动逻辑复制两份。
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

if [[ "${1:-}" == "--help" || "${1:-}" == "-h" ]]; then
  cat <<'EOF'
Usage: scripts/e2e-first-run.sh [e2e-cross-device options]

One-command first-run acceptance. It creates a fresh artifact directory, database and credentials, then verifies:
server startup, Agent credential issuance, Windows/Android client connection, notification delivery ACK,
explicit state visibility across WebUI/MCP, and immediate credential revocation.
On a Windows host it runs the real agw-agent; on Linux/macOS it cross-compiles that binary and uses the documented wire-protocol simulator for the Windows side.

Requirements: Go, JDK 17 + Android SDK with a usable emulator/AVD, Node, Chrome/Chromium.
Use --artifacts <dir> to override the default artifacts/e2e-first-run output directory.
EOF
  exit 0
fi

exec bash "$ROOT/scripts/e2e-cross-device.sh" --artifacts "${AGW_FIRST_RUN_ARTIFACTS:-$ROOT/artifacts/e2e-first-run}" "$@"
