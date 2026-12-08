#!/usr/bin/env bash
# Set the app's Unix socket group and mode after the service starts.
# The service creates the socket with its own umask, so rerun this after every
# restart to keep the socket at group www-data and mode 0660.
set -eu

APP_NAME='aoc'
DEFAULT_GROUP='www-data'

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PROJECT_DIR=$(cd "$SCRIPT_DIR/.." && pwd)

SOCKET="${SOCKET:-$PROJECT_DIR/app.sock}"
GROUP="${SOCKET_GROUP:-$DEFAULT_GROUP}"
DRY_RUN=0

usage() {
  cat <<'EOF'
Usage: ./install/socket_perms.sh [--group NAME] [--socket PATH] [--dry-run]

Set this app's Unix socket group and mode 0660. Run it after starting or
restarting the app; sudo prompts only when the current user is not root.
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --group)
      [ "$#" -ge 2 ] || { usage >&2; exit 2; }
      GROUP=$2
      shift 2
      ;;
    --socket)
      [ "$#" -ge 2 ] || { usage >&2; exit 2; }
      SOCKET=$2
      shift 2
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      usage >&2
      exit 2
      ;;
  esac
done

[ -n "$GROUP" ] || { echo 'group must not be empty' >&2; exit 2; }

if [ ! -S "$SOCKET" ]; then
  echo "socket is missing; start $APP_NAME first" >&2
  exit 1
fi

if ! command -v getent >/dev/null 2>&1; then
  echo 'getent is required to validate the group' >&2
  exit 1
fi
if ! getent group "$GROUP" >/dev/null 2>&1; then
  echo "group does not exist: $GROUP" >&2
  exit 1
fi

if [ "$DRY_RUN" -eq 1 ]; then
  echo "would set socket group $GROUP and mode 0660"
  exit 0
fi

SUDO=''
if [ "$(id -u)" -ne 0 ]; then
  if ! command -v sudo >/dev/null 2>&1; then
    echo 'sudo is required to change the socket ownership' >&2
    exit 1
  fi
  SUDO='sudo'
fi

$SUDO chgrp "$GROUP" "$SOCKET"
$SUDO chmod 0660 "$SOCKET"

mode=$(stat -c %a "$SOCKET" 2>/dev/null || true)
current_group=$(stat -c %G "$SOCKET" 2>/dev/null || true)
if [ "$mode" != '660' ] || [ "$current_group" != "$GROUP" ]; then
  echo 'socket group or mode did not apply' >&2
  exit 1
fi

echo "socket group $GROUP and mode 0660 set"
