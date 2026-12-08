#!/usr/bin/env bash
# Build and run aoc as the current user, then verify /healthz.
# With no arguments it locates the app folder from the script's own location.
set -eu

APP_NAME='aoc'

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PROJECT_DIR=$(cd "$SCRIPT_DIR/.." && pwd)

SOCKET="${SOCKET:-$PROJECT_DIR/app.sock}"
SERVICE="$APP_NAME"
LOG_FILE="$PROJECT_DIR/.tmp/deploy.log"
PID_FILE="$PROJECT_DIR/.tmp/deploy.pid"
HEALTH_ATTEMPTS="${DEPLOY_HEALTH_ATTEMPTS:-20}"
HEALTH_INTERVAL="${DEPLOY_HEALTH_INTERVAL:-0.1}"

usage() {
  cat <<'EOF'
Usage: ./install/deploy.sh [--dry-run]

Build the app, run it as the current user, and verify /healthz.
EOF
}

if [ "$#" -gt 1 ] || { [ "$#" -eq 1 ] && [ "$1" != "--dry-run" ]; }; then
  usage >&2
  exit 2
fi

DRY_RUN=0
if [ "${1:-}" = "--dry-run" ]; then
  DRY_RUN=1
fi

if [ "$DRY_RUN" -eq 1 ]; then
  echo "build"
  echo "stop"
  echo "start"
  echo "socket"
  echo "health"
  exit 0
fi

fail_stage() {
  stage=$1
  echo "$stage failed" >&2
  if [ -n "${PID:-}" ]; then
    kill "$PID" >/dev/null 2>&1 || true
    wait "$PID" >/dev/null 2>&1 || true
  fi
  if [ -f "$LOG_FILE" ]; then
    tail -n 5 "$LOG_FILE" 2>/dev/null | sed -E 's#(/[^[:space:]]*)##g' >&2 || true
  fi
  rm -f "$SOCKET"
  exit 1
}

service_active() {
  if ! command -v systemctl >/dev/null 2>&1; then
    return 1
  fi
  if systemctl is-active --quiet "$SERVICE" >/dev/null 2>&1; then
    return 0
  fi
  if systemctl is-active --quiet "$SERVICE.service" >/dev/null 2>&1; then
    return 0
  fi
  if systemctl is-active "$SERVICE" >/dev/null 2>&1; then
    return 0
  fi
  if systemctl is-active "$SERVICE.service" >/dev/null 2>&1; then
    return 0
  fi
  return 1
}

if service_active; then
  echo "a service manager already runs $APP_NAME; run ./install/deploy_service.sh instead, or have the owner stop the service once" >&2
  exit 1
fi

is_app_listener() {
  local pid=$1 cmd
  cmd=$(tr '\0' ' ' < "/proc/$pid/cmdline" 2>/dev/null || true)
  case "$cmd" in
    *"/$APP_NAME"*) return 0 ;;
  esac
  [ "$(ps -o comm= -p "$pid" 2>/dev/null | tr -d ' ')" = "$APP_NAME" ] && return 0
  return 1
}

stop_socket_listeners() {
  local pids pid skip i alive inode fd app_pids
  pids=""
  if command -v lsof >/dev/null 2>&1; then
    pids=$(lsof -t "$SOCKET" 2>/dev/null || true)
  fi
  if [ -z "$pids" ] && [ -S "$SOCKET" ]; then
    inode=$(stat -c '%i' "$SOCKET" 2>/dev/null || true)
    if [ -n "$inode" ]; then
      for fd in /proc/[0-9]*/fd/*; do
        if [ "$(readlink "$fd" 2>/dev/null || true)" = "socket:[$inode]" ]; then
          pid=${fd#/proc/}
          pid=${pid%%/*}
          pids="$pids $pid"
        fi
      done
    fi
  fi
  pids=$(printf '%s\n' $pids | sort -u | tr '\n' ' ')
  [ -n "${pids// /}" ] || return 0

  skip=" "
  pid=$$
  while [ -n "$pid" ] && [ "$pid" != 0 ]; do
    skip="$skip$pid "
    pid=$(ps -o ppid= -p "$pid" 2>/dev/null | tr -d ' ')
  done

  # Only this app's own listener may be stopped; never a web server worker or
  # any other app that happens to hold a Unix socket.
  app_pids=""
  for pid in $pids; do
    case "$skip" in
      *" $pid "*) continue ;;
    esac
    if is_app_listener "$pid"; then
      app_pids="$app_pids $pid"
    fi
  done
  pids=$(printf '%s\n' $app_pids | sort -u | tr '\n' ' ')
  [ -n "${pids// /}" ] || return 0

  for pid in $pids; do
    case "$skip" in
      *" $pid "*) continue ;;
    esac
    kill -TERM "$pid" >/dev/null 2>&1 || true
  done
  for i in $(seq 1 20); do
    alive=0
    for pid in $pids; do
      case "$skip" in
        *" $pid "*) continue ;;
      esac
      if kill -0 "$pid" >/dev/null 2>&1; then
        alive=1
        break
      fi
    done
    [ "$alive" -eq 0 ] && break
    sleep 0.1
  done
  for pid in $pids; do
    case "$skip" in
      *" $pid "*) continue ;;
    esac
    kill -9 "$pid" >/dev/null 2>&1 || true
  done
}

if ! stop_socket_listeners; then
  fail_stage stop
fi

if [ -e "$SOCKET" ] || [ -L "$SOCKET" ]; then
  if ! rm -f "$SOCKET"; then
    fail_stage stop
  fi
fi

cd "$PROJECT_DIR"
if ! go build -o "$APP_NAME" .; then
  fail_stage build
fi

mkdir -p "$PROJECT_DIR/.tmp"
PID=""
nohup env SOCK_PATH="$SOCKET" "$PROJECT_DIR/$APP_NAME" >>"$LOG_FILE" 2>&1 </dev/null &
PID=$!
echo "$PID" > "$PID_FILE"
sleep 0.2
if ! kill -0 "$PID" >/dev/null 2>&1; then
  fail_stage start
fi

for i in $(seq 1 20); do
  if [ -S "$SOCKET" ]; then
    break
  fi
  sleep 0.1
done
if [ ! -S "$SOCKET" ]; then
  fail_stage socket
fi

user_in_www_data() {
  local groups
  groups=$(id -nG 2>/dev/null || true)
  if [ -z "$groups" ]; then
    groups=$(groups 2>/dev/null || true)
  fi
  printf '%s\n' "$groups" | tr ' ' '\n' | grep -qx 'www-data'
}

if user_in_www_data; then
  if ! chgrp www-data "$SOCKET"; then
    fail_stage socket
  fi
  if ! chmod 0660 "$SOCKET"; then
    fail_stage socket
  fi
else
  if ! chmod 0666 "$SOCKET"; then
    fail_stage socket
  fi
fi

ok=0
i=0
while [ "$i" -lt "$HEALTH_ATTEMPTS" ]; do
  if curl --unix-socket "$SOCKET" -fsS --max-time 2 http://127.0.0.1/healthz >/dev/null 2>&1; then
    ok=1
    break
  fi
  sleep "$HEALTH_INTERVAL"
  i=$((i + 1))
done
if [ "$ok" -ne 1 ]; then
  fail_stage health
fi

COMMIT=$(git -C "$PROJECT_DIR" rev-parse --short HEAD 2>/dev/null || true)
if [ -z "$COMMIT" ]; then
  COMMIT=none
fi
printf '%s\n' "$COMMIT"
