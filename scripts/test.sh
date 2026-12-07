#!/usr/bin/env bash
set -eu
cd "$(dirname "${BASH_SOURCE[0]}")/.."
# Every test run uses a dedicated database under .tmp, never the regular
# data.db or deployed socket. The test entry point refuses to start when the
# two database paths match.
export GBASE_TEST_DB="${GBASE_TEST_DB:-$PWD/.tmp/test/app-test.db}"
mkdir -p "$(dirname "$GBASE_TEST_DB")" "$PWD/.tmp/test"
TMP_LOG="$PWD/.tmp/test/app-test.log"
TMP_SOCK="$(mktemp -u "${TMPDIR:-/tmp}/aoc-test.XXXXXX.sock")"
rm -f "$TMP_LOG" "$TMP_SOCK"
fail() { echo "FAIL: $1" >&2; rm -f "$TMP_SOCK"; exit 1; }
go vet ./... || fail "go vet"
go test ./... || fail "go test"
go build -o "$PWD/.tmp/test/aoc" . || fail "go build"
SOCK_PATH="$TMP_SOCK" "$PWD/.tmp/test/aoc" >"$TMP_LOG" 2>&1 & pid=$!
for _ in $(seq 1 40); do
  [ -S "$TMP_SOCK" ] && break
  sleep 0.1
done
[ -S "$TMP_SOCK" ] || { kill "$pid" >/dev/null 2>&1 || true; fail "health socket" ; }
code=$(curl --unix-socket "$TMP_SOCK" -sS -o /dev/null -w '%{http_code}' http://localhost/healthz || true)
kill "$pid" >/dev/null 2>&1 || true
wait "$pid" >/dev/null 2>&1 || true
rm -f "$TMP_SOCK" "$PWD/.tmp/test/aoc" "$TMP_LOG"
rmdir "$PWD/.tmp/test" 2>/dev/null || true
[ "$code" = "200" ] || fail "health check ($code)"
echo "PASS: tests, build, health"
