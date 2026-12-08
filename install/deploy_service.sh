#!/usr/bin/env bash
# Build, restart the systemd-managed app, set socket permissions and verify
# health. Run this manually; sudo prompts for the restart and ownership change.
set -eu

APP_NAME='aoc'
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PROJECT_DIR=$(cd "$SCRIPT_DIR/.." && pwd)

SERVICE="${SERVICE:-$APP_NAME}"
SOCKET="${SOCKET:-$PROJECT_DIR/app.sock}"
DRY_RUN=0

usage() {
  cat <<'EOF'
Usage: ./install/deploy_service.sh [--dry-run]

Build the app, restart its systemd service, set the socket group and mode
(www-data, 0660) and verify /healthz. Prompts for sudo unless run as root.
EOF
}

if [ "$#" -gt 1 ] || { [ "$#" -eq 1 ] && [ "$1" != "--dry-run" ]; }; then
  usage >&2
  exit 2
fi
if [ "${1:-}" = "--dry-run" ]; then
  DRY_RUN=1
fi

if ! systemctl cat "$SERVICE.service" >/dev/null 2>&1; then
  echo "service $SERVICE.service is not installed; use ./install/deploy.sh for a background run" >&2
  exit 1
fi

if [ "$DRY_RUN" -eq 1 ]; then
  echo 'build'
  echo "restart $SERVICE"
  echo 'socket permissions'
  echo 'health'
  exit 0
fi

cd "$PROJECT_DIR"
if ! go build -o "$APP_NAME" .; then
  echo 'build failed' >&2
  exit 1
fi

SUDO=''
if [ "$(id -u)" -ne 0 ]; then
  if ! command -v sudo >/dev/null 2>&1; then
    echo 'sudo is required to restart the service' >&2
    exit 1
  fi
  SUDO='sudo'
fi

if ! $SUDO systemctl restart "$SERVICE"; then
  echo 'restart failed' >&2
  exit 1
fi

for _ in $(seq 1 40); do
  [ -S "$SOCKET" ] && break
  sleep 0.1
done
if [ ! -S "$SOCKET" ]; then
  echo 'socket is missing after restart' >&2
  exit 1
fi

if ! "$PROJECT_DIR/install/socket_perms.sh"; then
  echo 'socket permissions failed' >&2
  exit 1
fi

if ! $SUDO curl --unix-socket "$SOCKET" -fsS --max-time 2 http://127.0.0.1/healthz >/dev/null 2>&1; then
  echo 'health check failed' >&2
  exit 1
fi

echo 'build, restart, socket permissions and health passed'
