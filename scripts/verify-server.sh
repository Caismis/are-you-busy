#!/usr/bin/env bash
# Run the server end-to-end validation chain against real gateway processes.
# The audit binaries own their temporary gateway/database instances, so this
# script stays portable across Linux, macOS, and Git Bash on Windows.

set -u -o pipefail

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
SERVER_DIR="$ROOT/server"
TMPDIR_VERIFY=$(mktemp -d "${TMPDIR:-/tmp}/agw-server-verify.XXXXXX")
FAILED=0

cleanup() {
  rm -rf "$TMPDIR_VERIFY"
}
trap cleanup EXIT

pass() {
  printf 'PASS %s\n' "$1"
}

fail() {
  printf 'FAIL %s\n' "$1"
  FAILED=1
}

if ! command -v go >/dev/null 2>&1; then
  echo 'FAIL Go toolchain is not on PATH'
  exit 1
fi

EXE_SUFFIX=
case "$(uname -s 2>/dev/null || printf unknown)" in
  MINGW*|MSYS*|CYGWIN*) EXE_SUFFIX=.exe ;;
esac
AGW_BIN="$TMPDIR_VERIFY/agw$EXE_SUFFIX"

printf 'server directory: %s\n' "$SERVER_DIR"
printf 'temporary directory: %s\n' "$TMPDIR_VERIFY"

printf '\n===== build gateway binary =====\n'
if (cd "$SERVER_DIR" && go build -o "$AGW_BIN" ./cmd/agw); then
  pass 'build gateway binary'
else
  fail 'build gateway binary'
  printf '\n===== summary =====\n'
  echo 'FAIL server verification chain (gateway did not build)'
  exit 1
fi

printf '\n===== mcp-audit (53 checks) =====\n'
if (cd "$SERVER_DIR" && go run ./cmd/mcp-audit "$AGW_BIN"); then
  pass 'mcp-audit (53 checks)'
else
  fail 'mcp-audit (53 checks)'
fi

printf '\n===== mcp-revoke-verify (9 checks) =====\n'
if (cd "$SERVER_DIR" && go run ./cmd/mcp-revoke-verify "$AGW_BIN"); then
  pass 'mcp-revoke-verify (9 checks)'
else
  fail 'mcp-revoke-verify (9 checks)'
fi

printf '\n===== e2e MCP streamable HTTP chain =====\n'
if (cd "$SERVER_DIR" && go run ./cmd/e2e "$AGW_BIN"); then
  pass 'e2e MCP streamable HTTP chain'
else
  fail 'e2e MCP streamable HTTP chain'
fi

printf '\n===== summary =====\n'
if [ "$FAILED" -eq 0 ]; then
  echo 'PASS server verification chain'
  exit 0
fi

echo 'FAIL server verification chain'
exit 1
