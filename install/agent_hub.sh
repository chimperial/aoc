#!/usr/bin/env bash
# Set up the unlisted agent hub for aoc.
set -u

APP_NAME_DEFAULT='aoc'
APP_DOMAIN_DEFAULT='aoc.sondoha.com'

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PROJECT_DIR=$(cd "$SCRIPT_DIR/.." && pwd)
STATE_DIR="$PROJECT_DIR/.tmp"
STATE_FILE="$STATE_DIR/agent_hub.state"
SOCKET="$PROJECT_DIR/app.sock"

APP_NAME=""
APP_DOMAIN=""
if [ -f "$PROJECT_DIR/install/install_domain.sh" ]; then
  APP_NAME=$(sed -n "s/^APP_NAME='\([^']*\)'/\1/p" "$PROJECT_DIR/install/install_domain.sh" | head -n 1)
  APP_DOMAIN=$(sed -n "s/^APP_DOMAIN='\([^']*\)'/\1/p" "$PROJECT_DIR/install/install_domain.sh" | head -n 1)
fi
if [ -z "$APP_NAME" ]; then APP_NAME="$APP_NAME_DEFAULT"; fi
if [ -z "$APP_DOMAIN" ]; then APP_DOMAIN="$APP_DOMAIN_DEFAULT"; fi

YES=0
CHECK=0
for arg in "$@"; do
  case "$arg" in
    --yes) YES=1 ;;
    --check) CHECK=1 ;;
    -h|--help) echo "Usage: ./install/agent_hub.sh [--yes] [--check]"; exit 0 ;;
    *) echo "Unknown argument: $arg" >&2; exit 2 ;;
  esac
done

if [ "$(id -u)" -eq 0 ]; then
  echo "Do not run agent_hub.sh as root; run it as the app owner" >&2
  exit 1
fi

valid_domain() {
  local domain="$1" label
  [ -n "$domain" ] || return 1
  [ "${#domain}" -le 253 ] || return 1
  [[ "$domain" == *.* ]] || return 1
  local IFS=.
  for label in $domain; do
    [ -n "$label" ] && [ "${#label}" -le 63 ] || return 1
    [[ "$label" =~ ^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?$ ]] || return 1
  done
  return 0
}

is_done() { grep -qx "$1" "$STATE_FILE" 2>/dev/null; }
mark_done() { grep -qx "$1" "$STATE_FILE" 2>/dev/null || printf '%s\n' "$1" >> "$STATE_FILE"; }

step() { printf '%s: %s\n' "$1" "$2"; }

fail_step() {
  name="$1"; fix="$2"; next="$3"
  printf '%s: failed\n' "$name"
  printf 'Fix: %s\n' "$fix" >&2
  exit 1
}

SUDO_CMD=""
ensure_sudo() {
  if [ -n "$SUDO_CMD" ]; then return 0; fi
  if command -v sudo >/dev/null 2>&1; then
    if [ "$YES" -ne 1 ]; then
      printf 'This step needs sudo. Continue? [Y/n] ' >&2
      read -r ans || ans=""
      case "$ans" in
        n|N|no|NO) return 1 ;;
      esac
    fi
    SUDO_CMD="sudo"
    return 0
  fi
  return 1
}

if [ "$CHECK" -eq 1 ]; then
  if is_done index; then step index skipped; else step index pending; fi
  if is_done token; then step token skipped; else
    if [ -f "$PROJECT_DIR/.tmp/agent-hub/token" ]; then step token done; else step token pending; fi
  fi
  if is_done nginx; then step nginx skipped; else
    NGINX_DIR_CHECK="${NGINX_DIR:-/etc/nginx}"
    if [ -f "$NGINX_DIR_CHECK/sites-available/$APP_DOMAIN.conf" ]; then step nginx done; else step nginx pending; fi
  fi
  if is_done verify; then step verify skipped; else step verify pending; fi
  exit 0
fi

mkdir -p "$STATE_DIR"
touch "$STATE_FILE"

# Step (a) index
if is_done index; then
  step index skipped
else
  if [ -x "$PROJECT_DIR/scripts/build_hub_index.sh" ]; then
    if (cd "$PROJECT_DIR" && ./scripts/build_hub_index.sh); then
      mark_done index
      step index done
    else
      fail_step index "hub index build failed" "./scripts/build_hub_index.sh"
    fi
  else
    fail_step index "build_hub_index.sh missing" "./scripts/build_hub_index.sh"
  fi
fi

# Step (b) token
if is_done token; then
  step token skipped
else
  TOKEN_DIR="$PROJECT_DIR/.tmp/agent-hub"
  TOKEN_FILE="$TOKEN_DIR/token"
  mkdir -p "$TOKEN_DIR"
  if [ ! -f "$TOKEN_FILE" ]; then
    if command -v openssl >/dev/null 2>&1; then
      token=$(openssl rand -hex 16)
    else
      token=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
    fi
    printf '%s\n' "$token" > "$TOKEN_FILE"
    chmod 600 "$TOKEN_FILE"
  fi
  if [ ! -r "$TOKEN_FILE" ]; then
    fail_step token "hub token file is missing or unreadable" "./install/agent_hub.sh"
  fi
  mark_done token
  step token done
fi

# Step (c) nginx / domain reachability
NGINX_DIR="${NGINX_DIR:-/etc/nginx}"
nginx_done=0
if is_done nginx; then nginx_done=1; fi
if [ "$nginx_done" -eq 0 ] && [ -f "$NGINX_DIR/sites-available/$APP_DOMAIN.conf" ]; then nginx_done=1; fi
if [ "$nginx_done" -eq 0 ] && [ -f "$STATE_DIR/nginx.done" ]; then nginx_done=1; fi

if [ "$nginx_done" -eq 1 ]; then
  mark_done nginx
  step nginx skipped
else
  if ! ensure_sudo; then
    printf 'sudo ./install/install_domain.sh\n' >&2
    fail_step nginx "sudo is unavailable" "sudo ./install/install_domain.sh"
  fi
  if $SUDO_CMD "$PROJECT_DIR/install/install_domain.sh"; then
    mark_done nginx
    touch "$STATE_DIR/nginx.done"
    step nginx done
  else
    fail_step nginx "nginx install failed" "sudo ./install/install_domain.sh"
  fi
fi

# Step (d) verify
TOKEN_FILE="$PROJECT_DIR/.tmp/agent-hub/token"
TOKEN=$(tr -d '[:space:]' < "$TOKEN_FILE" 2>/dev/null || true)
if is_done verify; then
  step verify skipped
  verify_ok=1
else
  wrong_token="00000000000000000000000000000000"
  good_url="https://${APP_DOMAIN}/agent-hub/${TOKEN}/index.txt"
  wrong_url="https://${APP_DOMAIN}/agent-hub/${wrong_token}/index.txt"
  plain_url="https://${APP_DOMAIN}/agent-hub/index.txt"
  domain_code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 "$good_url" 2>/dev/null || true)
  if [ -z "$domain_code" ] || [ "$domain_code" = "000" ]; then
    printf 'verify: warning: public domain not reachable; hub verification skipped\n'
    printf 'hint: verify DNS for %s and nginx TLS; local health is unaffected\n' "$APP_DOMAIN"
    exit 0
  fi
  if ! curl -fsS --max-time 5 "$good_url" >/dev/null 2>&1; then
    printf 'verify: failed\n' >&2
    printf 'Fix: token URL does not answer\n' >&2
    if [ -f "$TOKEN_FILE" ]; then printf '  token file exists: yes\n' >&2; else printf '  token file exists: no\n' >&2; fi
    if [ -r "$TOKEN_FILE" ]; then printf '  service can read it: yes\n' >&2; else printf '  service can read it: no\n' >&2; fi
    svc_cwd="unknown"
    if command -v pgrep >/dev/null 2>&1; then
      pid=$(pgrep -f "$APP_NAME" 2>/dev/null | head -n 1)
      if [ -n "$pid" ] && [ -r "/proc/$pid/cwd" ]; then
        resolved=$(readlink "/proc/$pid/cwd" 2>/dev/null || true)
        if [ "$resolved" = "$PROJECT_DIR" ]; then svc_cwd="yes"; else svc_cwd="no"; fi
      fi
    fi
    printf '  service working directory is the app folder: %s\n' "$svc_cwd" >&2
    plain_code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 "$plain_url" 2>/dev/null || true)
    if [ "$plain_code" = "404" ]; then printf '  plain path is refused through the domain: yes\n' >&2; else printf '  plain path is refused through the domain: no\n' >&2; fi
    printf '  token URL status code through the domain: %s\n' "$domain_code" >&2
    printf 'Next command: sudo ./install/install_domain.sh\n' >&2
    exit 1
  fi
  if curl -fsS --max-time 5 "$wrong_url" >/dev/null 2>&1; then
    fail_step verify "wrong token is accepted" "./install/install.sh"
  fi
  if curl -fsS --max-time 5 "$plain_url" >/dev/null 2>&1; then
    fail_step verify "plain hub path is still open" "sudo ./install/install_domain.sh"
  fi
  mark_done verify
  step verify done
fi

for s in index token nginx verify; do mark_done "$s"; done
printf 'https://%s/agent-hub/%s/index.txt\n' "$APP_DOMAIN" "$TOKEN"
printf 'Give this URL to the planner.\n'
printf 'See the link again with: ./aoc agent-hub token\n' 
exit 0
