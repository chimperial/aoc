#!/usr/bin/env bash
# ## Done when
# Run aoc review with gbase-style gates and publish a report.
set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PROJECT_DIR=$(cd "$SCRIPT_DIR/.." && pwd)
cd "$PROJECT_DIR"

GOTMPDIR="${GOTMPDIR:-$PROJECT_DIR/.tmp/review-go-tmp}"
mkdir -p "$GOTMPDIR"
export GOTMPDIR

TMP_DIR="$PROJECT_DIR/.tmp/review"
LOG_DIR="$TMP_DIR/log"
mkdir -p "$LOG_DIR"
REPORT="$TMP_DIR/report.txt"
REVIEWS_DIR="$PROJECT_DIR/docs/agent-hub/reviews"
mkdir -p "$REVIEWS_DIR"

KEEP_MINUTES="${KEEP_MINUTES:-1440}"
[[ "$KEEP_MINUTES" =~ ^[0-9]+$ ]] || exit 1
KEEP_SECONDS=$((KEEP_MINUTES * 60))

DOMAIN='aoc.sondoha.com'
APP_NAME='aoc'
REVIEW_URL_BASE="https://${DOMAIN}/"
REVIEW_URL_BASE="${REVIEW_URL_BASE%/}/"

usage() {
  printf 'usage: %s "<label>" [base-commit]\n' "${0##*/}" >&2
}

if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then
  usage
  exit 1
fi
TASK_LABEL="$1"
[ -n "$TASK_LABEL" ] || TASK_LABEL="none"

if [ "$#" -ge 2 ] && [ -n "${2:-}" ]; then
  BASE="$2"
else
  LATEST_REVIEW_FILE=''
  LATEST_REVIEW_NUM=''
  if [ -d "$REVIEWS_DIR" ]; then
    for _rf in "$REVIEWS_DIR"/*.txt; do
      [ -f "$_rf" ] || continue
      _base=$(basename -- "$_rf")
      case "$_base" in
        [0-9]*.txt) ;;
        *) continue ;;
      esac
      _num=${_base%.txt}
      case "$_num" in ''|*[!0-9]*) continue ;; esac
      _status=$(sed -n 's/^status:[[:space:]]*//p' "$_rf" | head -n 1)
      _status=$(printf '%s' "$_status" | tr '[:upper:]' '[:lower:]')
      [ "$_status" = "pass" ] || continue
      if [ -z "$LATEST_REVIEW_NUM" ] || [ "$_num" -gt "$LATEST_REVIEW_NUM" ]; then
        LATEST_REVIEW_NUM=$_num
        LATEST_REVIEW_FILE=$_rf
      fi
    done
  fi
  LATEST_REVIEW_COMMIT=''
  if [ -n "$LATEST_REVIEW_FILE" ] && [ -f "$LATEST_REVIEW_FILE" ]; then
    LATEST_REVIEW_COMMIT=$(sed -n 's/^commit:[[:space:]]*//p' "$LATEST_REVIEW_FILE" | head -n 1)
    if [ -z "$LATEST_REVIEW_COMMIT" ]; then
      LATEST_REVIEW_COMMIT=$(sed -n 's/^range: [^ ]* ([^()]*\.\.\([^()]*\))$/\1/p' "$LATEST_REVIEW_FILE" | head -n 1)
    fi
  fi
  if [ -n "$LATEST_REVIEW_COMMIT" ] && git rev-parse --verify --quiet "${LATEST_REVIEW_COMMIT}^{commit}" >/dev/null 2>&1; then
    BASE="$LATEST_REVIEW_COMMIT"
  else
    BASE='HEAD~1'
  fi
fi
RANGE="${BASE}..HEAD"
TASK_REPORT="$PROJECT_DIR/.tmp/task-report.txt"
TASK_REPORT_RESULT='PASS'
DIFF_CAP=1500
DIFF_FILE_CAP=150
DIFF_HEAD_LINES=40

if [ "${FULL:-0}" != "1" ]; then
  if ! git rev-parse --verify --quiet HEAD^{commit} >/dev/null 2>&1; then
    usage
    printf 'review.sh: no HEAD commit to review\n' >&2
    exit 1
  fi
  if ! git rev-parse --verify --quiet "${BASE}^{commit}" >/dev/null 2>&1; then
    usage
    printf 'review.sh: invalid base commit: %s\n' "$BASE" >&2
    exit 1
  fi
fi

mkdir -p "$PROJECT_DIR/.tmp"
STAMP=$(date -u +%Y%m%d%H%M%S)
OUT="$REVIEWS_DIR/${STAMP}.txt"
_n=0
while [ -e "$OUT" ]; do
  _n=$((_n + 1))
  OUT="$REVIEWS_DIR/${STAMP}${_n}.txt"
done
STAMP_BASE=$(basename "$OUT" .txt)

run_step() {
  local log="$1"
  shift
  if "$@" > "$log" 2>&1; then
    printf 'PASS'
  else
    printf 'FAIL'
  fi
}

first_failing_line() {
  awk '
    /^[[:space:]]*(FAIL([[:space:]]|:|$)|--- FAIL:|error:|panic:|fatal:)/ {
      line=$0
      sub(/^[[:space:]]+/, "", line)
      sub(/^---[[:space:]]+/, "", line)
      sub(/^FAIL[[:space:]:]*[[:space:]]*/, "", line)
      if (line == "") line="failure marker only"
      print line
      found=1
      exit
    }
    /^[[:space:]]*[^[:space:]].*\.go:[0-9]+:[0-9]+:/ {
      sub(/^[[:space:]]+/, "")
      print
      found=1
      exit
    }
    first == "" && NF { first=$0 }
    END { if (!found && first != "") { sub(/^[[:space:]]+/, "", first); print first } }
  ' "$1"
}

print_gate() {
  local gate="$1" result="$2" log="$3" detail
  case "$result" in
    skipped)
      printf '%s: skipped (no script)\n' "$gate"
      return
      ;;
    PASS)
      printf '%s: PASS\n' "$gate"
      return
      ;;
  esac
  detail=$(first_failing_line "$log")
  [ -n "$detail" ] || detail="no failing line in ${log##*/}"
  printf '%s: FAIL %s\n' "$gate" "$detail"
}

# Build and test gates always run.
BUILD_RESULT=$(run_step "$LOG_DIR/build.log" go build ./...)
TEST_RESULT=$(run_step "$LOG_DIR/test.log" go test ./...)

# Compliance gate only if the child has the script.
if [ -x "$PROJECT_DIR/scripts/check_agents_compliance.sh" ]; then
  COMPLIANCE_RESULT=$(run_step "$LOG_DIR/compliance.log" "$PROJECT_DIR/scripts/check_agents_compliance.sh")
else
  COMPLIANCE_RESULT='skipped'
fi

# Smoke gate: child's health check.
if [ -x "$PROJECT_DIR/scripts/smoke_app.sh" ]; then
  SMOKE_RESULT=$(run_step "$LOG_DIR/smoke.log" "$PROJECT_DIR/scripts/smoke_app.sh")
elif [ -x "$PROJECT_DIR/scripts/verify.sh" ]; then
  SMOKE_RESULT=$(run_step "$LOG_DIR/smoke.log" "$PROJECT_DIR/scripts/verify.sh")
else
  SMOKE_RESULT='skipped'
fi

# Live gate only if the child has deploy_live.sh.
if [ -x "$PROJECT_DIR/scripts/deploy_live.sh" ]; then
  LIVE_RESULT=$(run_step "$LOG_DIR/live.log" "$PROJECT_DIR/scripts/deploy_live.sh" --check)
  LIVE_VERSION=$(sed -n 's/^live version:[[:space:]]*//p' "$LOG_DIR/live.log" | head -n 1)
  [ -n "$LIVE_VERSION" ] || LIVE_VERSION='unknown'
else
  LIVE_RESULT='skipped'
  LIVE_VERSION='skipped'
fi

# Task report gate.
TASK_REPORT_FAIL_LINE=''
if [ -f "$TASK_REPORT" ]; then
  _first_task_commit=$(git rev-list --reverse "$BASE"..HEAD 2>/dev/null | head -n 1)
  if [ -n "$_first_task_commit" ]; then
    _first_task_ts=$(git log -1 --format=%ct "$_first_task_commit" 2>/dev/null || printf '0')
  else
    _first_task_ts=$(git log -1 --format=%ct HEAD 2>/dev/null || printf '0')
  fi
  _report_ts=$(stat -c %Y -- "$TASK_REPORT" 2>/dev/null || printf '0')
  if [ "$_report_ts" -ge "$_first_task_ts" ]; then
    TASK_REPORT_RESULT='PASS'
    _fail_line=$(grep -m1 -E '^[[:space:]]*FAIL' "$TASK_REPORT" 2>/dev/null || true)
    if [ -n "$_fail_line" ]; then
      TASK_REPORT_RESULT='FAIL'
      TASK_REPORT_FAIL_LINE="$_fail_line"
    fi
  else
    TASK_REPORT_RESULT='FAIL'
  fi
else
  TASK_REPORT_RESULT='FAIL'
fi
if [ "$TASK_REPORT_RESULT" = PASS ]; then
  : > "$LOG_DIR/task_report.log"
else
  if [ -n "$TASK_REPORT_FAIL_LINE" ]; then
    printf '%s\n' "$TASK_REPORT_FAIL_LINE" > "$LOG_DIR/task_report.log"
  else
    printf 'FAIL task report missing or stale\n' > "$LOG_DIR/task_report.log"
  fi
fi

# Map check helper.
map_check() {
  local kind="$1" path="$2"
  [ -n "$path" ] || return 0
  if grep -Fq -- "$path" AGENTS.md; then
    printf '%s %s: AGENTS.md=yes\n' "$kind" "$path"
  else
    printf '%s %s: AGENTS.md=no\n' "$kind" "$path"
  fi
}

head_diff() {
  awk -v n="$DIFF_HEAD_LINES" '
    NR <= n { print; next }
    END { if (NR > n) printf "... %d more lines (truncated)\n", NR - n }
  '
}

render_diff() {
  local path="$1" tier="$2" statline
  case "$tier" in
    full) git diff -M --no-color "$RANGE" -- "$path" ;;
    head)
      statline=$(git diff --stat -M "$RANGE" -- "$path" | head -n 1)
      printf '%s\n' "$statline"
      git diff -M --no-color "$RANGE" -- "$path" | head_diff
      ;;
    stat) git diff --stat -M "$RANGE" -- "$path" | head -n 1 ;;
  esac
}

file_changed_lines() {
  local path="$1" added deleted
  IFS=$'\t' read -r added deleted _ < <(git diff --numstat -M "$RANGE" -- "$path" | head -n 1)
  if [ "$added" = "-" ] || [ "$deleted" = "-" ]; then
    printf '%s\n' "$((DIFF_FILE_CAP + 1))"
  else
    printf '%s\n' "$(( ${added:-0} + ${deleted:-0} ))"
  fi
}

emit_diff() {
  local -a paths sizes tiers texts lines
  local path size tier status text text_lines total=0 i
  mapfile -t paths < <(git diff --name-only -M "$RANGE" --)
  if [ "${#paths[@]}" -eq 0 ]; then
    printf 'none\n'
    return
  fi
  for path in "${paths[@]}"; do
    status=$(git diff --name-status -M "$RANGE" -- "$path" | head -n 1 | cut -f1)
    size=$(file_changed_lines "$path")
    case "$status" in
      D*) tier=stat ;;
      A*) tier=head ;;
      *) if [ "$size" -le "$DIFF_FILE_CAP" ]; then tier=full; else tier=head; fi ;;
    esac
    sizes+=("$size")
    tiers+=("$tier")
    text=$(render_diff "$path" "$tier")
    texts+=("$text")
    text_lines=$(printf '%s\n' "$text" | wc -l)
    lines+=("$text_lines")
    total=$((total + text_lines))
  done
  while [ "$total" -gt "$DIFF_CAP" ]; do
    local max_idx=-1 max_lines=-1
    for i in "${!paths[@]}"; do
      if [ "${tiers[$i]}" != stat ] && [ "${lines[$i]}" -gt "$max_lines" ]; then
        max_lines=${lines[$i]}
        max_idx=$i
      fi
    done
    [ "$max_idx" -ge 0 ] || break
    if [ "${tiers[$max_idx]}" = full ]; then
      tiers[$max_idx]=head
    else
      tiers[$max_idx]=stat
    fi
    text=$(render_diff "${paths[$max_idx]}" "${tiers[$max_idx]}")
    texts[$max_idx]="$text"
    text_lines=$(printf '%s\n' "$text" | wc -l)
    total=$((total - lines[$max_idx] + text_lines))
    lines[$max_idx]=$text_lines
  done
  if [ "$total" -gt "$DIFF_CAP" ]; then
    printf 'truncated: diff exceeds overall cap (%s lines).\n' "$DIFF_CAP"
  fi
  for i in "${!paths[@]}"; do
    printf '%s\n' "${texts[$i]}"
  done
}

snapshot_content() {
  local path="$1"
  if [ -f "$path" ]; then
    cat -- "$path"
  elif git cat-file -e "HEAD:$path" 2>/dev/null; then
    git show "HEAD:$path"
  elif git cat-file -e "$BASE:$path" 2>/dev/null; then
    git show "$BASE:$path"
  else
    return 1
  fi
}

# Deploy isolation (reuse gbase-style runtime capture label).
isolation_runtime_report() {
  local file="$PROJECT_DIR/.tmp/deploy-isolation.txt"
  if [ -s "$file" ]; then
    local label='reused'
    local first_ts=0 first_commit=''
    first_commit=$(git rev-list --reverse "$BASE"..HEAD 2>/dev/null | head -n 1)
    if [ -n "$first_commit" ]; then
      first_ts=$(git log -1 --format=%ct "$first_commit" 2>/dev/null || printf '0')
    else
      first_ts=$(git log -1 --format=%ct HEAD 2>/dev/null || printf '0')
    fi
    local file_ts
    file_ts=$(stat -c %Y -- "$file" 2>/dev/null || printf '0')
    if [ "${first_ts:-0}" -gt 0 ] && [ "${file_ts:-0}" -ge "$first_ts" ]; then
      label='fresh'
    else
      label='reused'
    fi
    printf 'runtime isolation: %s (%s)\n' "$label" "${file#"$PROJECT_DIR"/}"
    sed 's/^/  /' "$file"
  else
    printf 'runtime isolation: unknown (no deploy isolation check captured during this deploy)\n'
  fi
}

# Original child deploy isolation (before/after) kept, writes capture file.
APP_SOCKET="${APP_SOCKET:-$PROJECT_DIR/app.sock}"
GBASE_SOCKET="${GBASE_SOCKET:-}"
DEPLOY_ISOLATION='unverified'
DEPLOY_NOTES='deploy isolation not exercised (app socket unavailable)'
TMP_ISOLATION=$(mktemp -d "$PROJECT_DIR/.tmp/deploy-isolation.XXXXXX")
trap 'rm -rf "$TMP_ISOLATION"' EXIT

socket_listener_pid() {
  local sock=$1 pid=""
  if command -v lsof >/dev/null 2>&1 && [ -S "$sock" ]; then
    pid=$(lsof -t "$sock" 2>/dev/null | head -n 1 || true)
  fi
  printf '%s' "$pid"
}
http_status_unix() {
  local sock=$1 path=$2
  if [ -S "$sock" ]; then
    curl --unix-socket "$sock" -sS -o /dev/null -w '%{http_code}' --max-time 2 "http://127.0.0.1$path" 2>/dev/null || printf '000'
  else
    printf 'none'
  fi
}
is_app_process() {
  local pid=$1 cmd
  cmd=$(tr '\0' ' ' < "/proc/$pid/cmdline" 2>/dev/null || true)
  case "$cmd" in
    *"/$APP_NAME"*) return 0 ;;
  esac
  return 1
}
is_descendant() {
  local pid=$1 p=$1
  while [ "$p" != 0 ] && [ -n "$p" ]; do
    if [ "$p" = "$$" ]; then return 0; fi
    p=$(ps -o ppid= -p "$p" 2>/dev/null | tr -d ' ')
  done
  return 1
}
is_ancestor() {
  local pid=$1 p=$$
  while [ "$p" != 0 ] && [ -n "$p" ]; do
    if [ "$p" = "$pid" ]; then return 0; fi
    p=$(ps -o ppid= -p "$p" 2>/dev/null | tr -d ' ')
  done
  return 1
}
record_all_pids() {
  local out=$1
  : > "$out"
  for p in $(ls /proc 2>/dev/null | grep -E '^[0-9]+$' || true); do
    [ -d "/proc/$p" ] || continue
    printf '%s\n' "$p" >> "$out"
  done
}
record_protected() {
  local out=$1
  : > "$out"
  if [ -n "$GBASE_SOCKET" ] && [ -S "$GBASE_SOCKET" ]; then
    local gbase_pid gbase_health
    gbase_pid=$(socket_listener_pid "$GBASE_SOCKET")
    gbase_health=$(http_status_unix "$GBASE_SOCKET" /healthz)
    printf 'gbase pid=%s health=%s\n' "${gbase_pid:-none}" "$gbase_health" >> "$out"
  fi

  local nginx_pids
  nginx_pids=$(pgrep -x nginx 2>/dev/null | sort | tr '\n' ' ' || true)
  printf 'nginx pids=%s\n' "${nginx_pids:-none}" >> "$out"

  local db app_name app_path sock app_pid app_health checked=0 skipped=""
  db="${GBASE_DB:-$HOME/gbase/data.db}"
  if [ -f "$db" ] && command -v sqlite3 >/dev/null 2>&1; then
    while IFS='|' read -r app_name app_path; do
      [ -n "$app_name" ] || continue
      [ "$app_name" = "$APP_NAME" ] && continue
      [ "$app_name" = "gbase" ] && continue
      sock="$app_path/app.sock"
      if [ ! -S "$sock" ]; then
        skipped="$skipped $app_name: no socket;"
        continue
      fi
      app_pid=$(socket_listener_pid "$sock")
      app_health=$(http_status_unix "$sock" /healthz)
      printf 'app %s pid=%s health=%s\n' "$app_name" "${app_pid:-none}" "$app_health" >> "$out"
      checked=$((checked + 1))
    done < <(sqlite3 -separator '|' "$db" 'select name, path from apps order by name;' 2>/dev/null)
    printf 'apps other checked=%s skipped=%s\n' "$checked" "${skipped:-none}" >> "$out"
  else
    printf 'apps other checked=unknown skipped=unknown (no gbase database)\n' >> "$out"
  fi
  printf 'app %s socket=%s\n' "$APP_NAME" "$APP_SOCKET" >> "$out"
}

if [ -S "$APP_SOCKET" ]; then
  if [ -n "$GBASE_SOCKET" ] && [ -S "$GBASE_SOCKET" ]; then
    if ! curl --unix-socket "$GBASE_SOCKET" -fsS --max-time 2 http://127.0.0.1/healthz >/dev/null 2>&1; then
      echo "review gate failed: gbase /healthz is not healthy" >&2
      exit 1
    fi
  fi
  if ! curl --unix-socket "$APP_SOCKET" -fsS --max-time 2 http://127.0.0.1/healthz >/dev/null 2>&1; then
    echo "review gate failed: $APP_NAME /healthz is not healthy" >&2
    exit 1
  fi
  record_protected "$TMP_ISOLATION/before.txt"
  record_all_pids "$TMP_ISOLATION/all_before.txt"
  : > "$TMP_ISOLATION/allowed.txt"
  for p in $(cat "$TMP_ISOLATION/all_before.txt"); do
    if is_descendant "$p" || is_ancestor "$p" || is_app_process "$p"; then
      printf '%s\n' "$p" >> "$TMP_ISOLATION/allowed.txt"
      continue
    fi
    cmd=$(tr '\0' ' ' < "/proc/$p/cmdline" 2>/dev/null || true)
    case "$cmd" in
      *agent-hub-expire*) printf '%s\n' "$p" >> "$TMP_ISOLATION/allowed.txt" ;;
    esac
  done
  deploy_rc=0
  if [ -x "$PROJECT_DIR/install/deploy.sh" ]; then
    if ! "$PROJECT_DIR/install/deploy.sh" > "$TMP_ISOLATION/deploy.log" 2>&1; then
      deploy_rc=1
    fi
    cat "$TMP_ISOLATION/deploy.log" >&2 || true
  else
    deploy_rc=0
  fi
  record_protected "$TMP_ISOLATION/after.txt"
  record_all_pids "$TMP_ISOLATION/all_after.txt"
  if [ "$deploy_rc" -ne 0 ]; then
    DEPLOY_ISOLATION='not met'
    DEPLOY_NOTES='deploy failed'
  else
    before_protected=$(cat "$TMP_ISOLATION/before.txt")
    after_protected=$(cat "$TMP_ISOLATION/after.txt")
    stopped=""
    for p in $(cat "$TMP_ISOLATION/all_before.txt"); do
      if grep -qx "$p" "$TMP_ISOLATION/allowed.txt"; then
        continue
      fi
      if [ ! -d "/proc/$p" ]; then
        stopped="$stopped $p"
      fi
    done
    app_ok=0
    if curl --unix-socket "$APP_SOCKET" -fsS --max-time 2 http://127.0.0.1/healthz >/dev/null 2>&1; then app_ok=1; fi
    if [ "$before_protected" = "$after_protected" ] && [ -z "$stopped" ] && [ "$app_ok" -eq 1 ]; then
      DEPLOY_ISOLATION='met'
      DEPLOY_NOTES='protected services unchanged; no unrelated process stopped'
    else
      DEPLOY_ISOLATION='not met'
      DEPLOY_NOTES='protected services changed or unrelated process stopped'
    fi
  fi
  # Write capture file for fresh/reused labeling.
  {
    printf 'deploy-isolation: %s\n' "$DEPLOY_ISOLATION"
    printf 'deploy-isolation notes: %s\n' "$DEPLOY_NOTES"
  } > "$PROJECT_DIR/.tmp/deploy-isolation.txt"
fi

verdict_block() {
  local status='pass' failed=''
  for pair in "build:$BUILD_RESULT" "test:$TEST_RESULT" "compliance:$COMPLIANCE_RESULT" "smoke:$SMOKE_RESULT" "live:$LIVE_RESULT" "task report:$TASK_REPORT_RESULT"; do
    gate="${pair%%:*}"
    result="${pair##*:}"
    if [ "$result" = FAIL ]; then
      status='fail'
      [ -z "$failed" ] || failed="$failed,"
      failed="$failed$gate"
    fi
  done
  if [ "$TASK_REPORT_RESULT" != PASS ]; then
    :
  fi
  # task report fail line detail
  if [ "$TASK_REPORT_RESULT" = FAIL ] && [ -n "$TASK_REPORT_FAIL_LINE" ]; then
    if ! printf '%s' "$failed" | grep -q 'task report'; then
      status='fail'
      [ -z "$failed" ] || failed="$failed,"
      failed="${failed}task report: ${TASK_REPORT_FAIL_LINE}"
    else
      failed=$(printf '%s' "$failed" | sed "s/task report/task report: ${TASK_REPORT_FAIL_LINE}/")
    fi
  fi
  [ -n "$failed" ] || failed='none'
  local action='none'
  if [ "$status" != pass ]; then
    if [ -n "$TASK_REPORT_FAIL_LINE" ]; then
      action="fix failed gates: ${TASK_REPORT_FAIL_LINE}"
    else
      action='fix failed gates; see GATES below'
    fi
  fi
  printf 'status: %s\n' "$status"
  printf 'commit: %s\n' "$(git rev-parse --short HEAD)"
  printf 'live_version: %s\n' "$LIVE_VERSION"
  printf 'failed_gates: %s\n' "$failed"
  printf 'next_action: %s\n\n' "$action"
}

# The above verdict_block may duplicate task report; simplify by recomputing failed gates cleanly.
# Redefine verdict_block cleanly:
verdict_block() {
  local status='pass' failed=''
  add_fail() {
    status='fail'
    if [ -z "$failed" ]; then failed="$1"; else failed="$failed,$1"; fi
  }
  [ "$BUILD_RESULT" = FAIL ] && add_fail "build"
  [ "$TEST_RESULT" = FAIL ] && add_fail "test"
  [ "$COMPLIANCE_RESULT" = FAIL ] && add_fail "compliance"
  [ "$SMOKE_RESULT" = FAIL ] && add_fail "smoke"
  [ "$LIVE_RESULT" = FAIL ] && add_fail "live"
  if [ "$TASK_REPORT_RESULT" = FAIL ]; then
    if [ -n "$TASK_REPORT_FAIL_LINE" ]; then
      add_fail "task report: ${TASK_REPORT_FAIL_LINE}"
    else
      add_fail "task report"
    fi
  fi
  [ -n "$failed" ] || failed='none'
  local action='none'
  if [ "$status" != pass ]; then
    if [ -n "$TASK_REPORT_FAIL_LINE" ]; then
      action="fix failed gates: ${TASK_REPORT_FAIL_LINE}"
    else
      action='fix failed gates; see GATES below'
    fi
  fi
  printf 'status: %s\n' "$status"
  printf 'commit: %s\n' "$(git rev-parse --short HEAD)"
  printf 'live_version: %s\n' "$LIVE_VERSION"
  printf 'failed_gates: %s\n' "$failed"
  printf 'next_action: %s\n\n' "$action"
}

write_report() {
  {
    verdict_block
    printf '## GATES\n'
    print_gate build "$BUILD_RESULT" "$LOG_DIR/build.log"
    print_gate test "$TEST_RESULT" "$LOG_DIR/test.log"
    print_gate compliance "$COMPLIANCE_RESULT" "$LOG_DIR/compliance.log"
    print_gate smoke "$SMOKE_RESULT" "$LOG_DIR/smoke.log"
    print_gate live "$LIVE_RESULT" "$LOG_DIR/live.log"
    print_gate 'task report' "$TASK_REPORT_RESULT" "$LOG_DIR/task_report.log"
    if [ "$LIVE_RESULT" != skipped ]; then
      printf 'live version: %s (expected %s)\n' "$LIVE_VERSION" "$(git rev-parse --short HEAD)"
    fi

    printf '\n## Deploy isolation\n'
    printf 'deploy isolation status: %s (%s)\n' "$DEPLOY_ISOLATION" "$DEPLOY_NOTES"
    if [ -f "$TMP_ISOLATION/before.txt" ]; then
      printf 'before:\n'; sed 's/^/  /' "$TMP_ISOLATION/before.txt"
      printf 'after:\n'; sed 's/^/  /' "$TMP_ISOLATION/after.txt"
    fi
    isolation_runtime_report

    printf '\n## TASK\n'
    printf 'app: %s\n' "$APP_NAME"
    printf 'label: %s\n' "$TASK_LABEL"
    base_short=$(git rev-parse --short "$BASE" 2>/dev/null || printf '%s' "$BASE")
    head_short=$(git rev-parse --short HEAD 2>/dev/null || printf 'HEAD')
    stat=$(git diff --stat -M "$RANGE" --)
    printf 'range: %s (%s..%s)\n' "$RANGE" "$base_short" "$head_short"
    printf 'diffstat:\n%s\n' "${stat:-none}"
    if [ -f "$TASK_REPORT" ]; then
      first_task_commit=$(git rev-list --reverse "$BASE"..HEAD 2>/dev/null | head -n 1)
      if [ -n "$first_task_commit" ]; then
        first_task_ts=$(git log -1 --format=%ct "$first_task_commit" 2>/dev/null || printf '0')
      else
        first_task_ts=$(git log -1 --format=%ct HEAD 2>/dev/null || printf '0')
      fi
      report_ts=$(stat -c %Y -- "$TASK_REPORT" 2>/dev/null || printf '0')
      if [ "$report_ts" -ge "$first_task_ts" ]; then
        printf '\ntask-report.txt:\n'
        cat -- "$TASK_REPORT"
        printf '\n'
      else
        printf '\ntask-report.txt: stale (older than this task'\''s first commit), ignored\n'
      fi
    else
      printf '\ntask-report.txt: absent\n'
    fi

    printf '\n## DIFF\n'
    emit_diff

    printf '\n## CHANGED FILES\n'
    mapfile -t changed < <(git diff --name-only -M "$RANGE" --)
    declare -A changed_status=()
    while IFS=$'\t' read -r status path other; do
      case "$status" in
        R*|C*) changed_status["$other"]="${status:0:1}" ;;
        *) changed_status["$path"]="${status:0:1}" ;;
      esac
    done < <(git diff --name-status -M "$RANGE" --)

    if [ "${#changed[@]}" -eq 0 ]; then
      printf 'none\n'
    else
      for path in "${changed[@]}"; do
        if [ "${changed_status[$path]:-}" = "D" ]; then
          printf '%s: deleted\n' "$path"
        elif lines=$(snapshot_content "$path" | wc -l); then
          printf '%s: %s lines\n' "$path" "$((lines))"
        else
          printf '%s: unavailable\n' "$path"
        fi
      done

      printf '\nGo functions for changed .go files:\n'
      found=0
      for path in "${changed[@]}"; do
        case "$path" in
          *.go)
            [ "${changed_status[$path]:-}" = "D" ] && continue
            funcs=$(snapshot_content "$path" | grep -E '^func ' | sed -E 's/^func[[:space:]]+(\([^)]*\)[[:space:]]*)?([A-Za-z_][A-Za-z0-9_]*).*/\2/' || true)
            if [ -n "$funcs" ]; then
              printf '\n### %s\n%s\n' "$path" "$funcs"
              found=1
            fi
            ;;
        esac
      done
      [ "$found" -eq 1 ] || printf 'none\n'

      printf '\nFirst line for changed static/*.js files:\n'
      found=0
      for path in "${changed[@]}"; do
        case "$path" in
          static/*.js)
            [ "${changed_status[$path]:-}" = "D" ] && continue
            first=$(snapshot_content "$path" | head -n 1 || true)
            printf '\n### %s\n%s\n' "$path" "$first"
            found=1
            ;;
        esac
      done
      [ "$found" -eq 1 ] || printf 'none\n'
    fi

    printf '\n## MAP CHECK\n'
    mapfile -t changed < <(git diff --name-status -M "$RANGE" --)
    found=0
    for entry in "${changed[@]}"; do
      IFS=$'\t' read -r status path other <<< "$entry"
      case "$status" in
        A*)
          map_check A "$path"
          found=1
          ;;
        D*)
          map_check D "$path"
          found=1
          ;;
        R*|C*)
          kind="${status:0:1}(old)"
          map_check "$kind" "$path"
          kind="${status:0:1}(new)"
          map_check "$kind" "$other"
          found=1
          ;;
      esac
    done
    [ "$found" -eq 1 ] || printf 'none\n'

    printf '\n## DIRTY\n'
    printf 'dirty file count: %s\n' "$(git status --short | wc -l)"

    printf '\n## Out of scope\n'
    printf 'none\n'

    printf '\n## Needs owner decision\n'
    printf 'none\n'
  } > "$REPORT"

  # Secret scan.
  SECRET_PATTERNS=(
    'sk-[A-Za-z0-9]{20,}'
    'gh[pousr]_[A-Za-z0-9]{20,}'
    'github_pat_[A-Za-z0-9_]{20,}'
    'AKIA[0-9A-Z]{16}'
    'xox[baprs]-[A-Za-z0-9-]{10,}'
    '-----BEGIN [A-Z ]*PRIVATE KEY-----'
    'Bearer [A-Za-z0-9._-]{24,}'
    'gbase_passkey_session=[A-Za-z0-9_-]{24,}'
    'eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}'
  )
  for pattern in "${SECRET_PATTERNS[@]}"; do
    if grep -Eiq -- "$pattern" "$REPORT"; then
      printf 'review.sh: secret-like content detected; aborting\n' >&2
      exit 1
    fi
  done

  TOKEN=''
  if [ -s "$PROJECT_DIR/.tmp/agent-hub/token" ]; then
    TOKEN=$(tr -d '[:space:]' < "$PROJECT_DIR/.tmp/agent-hub/token")
  fi
  if [ -n "$TOKEN" ]; then
    REVIEW_URL="https://${DOMAIN}/agent-hub/${TOKEN}/review/${STAMP_BASE}.txt"
  else
    REVIEW_URL="https://${DOMAIN}/agent-hub/index.txt"
  fi

  mkdir -p "$REVIEWS_DIR"
  cp "$REPORT" "$OUT"
  rm -f "$REPORT"

  printf 'full public URL: %s\n' "$REVIEW_URL"
  printf 'review: %s\n' "${OUT#"$PROJECT_DIR"/}"
}
write_report
