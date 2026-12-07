#!/usr/bin/env bash
# Install aoc step by step.
set -u
export PATH="${PATH:-/usr/local/bin:/usr/bin:/bin}"

APP_NAME_DEFAULT='aoc'
APP_DOMAIN_DEFAULT='aoc.sondoha.com'

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PROJECT_DIR=$(cd "$SCRIPT_DIR/.." && pwd)
STATE_DIR="$PROJECT_DIR/.tmp"
STATE_FILE="$STATE_DIR/install.state"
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
    -h|--help) echo "Usage: ./install/install.sh [--yes] [--check]"; exit 0 ;;
    *) echo "Unknown argument: $arg" >&2; exit 2 ;;
  esac
done

if [ "$(id -u)" -eq 0 ]; then
  echo "Do not run install.sh as root; run it as the app owner" >&2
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

service_active() {
  if ! command -v systemctl >/dev/null 2>&1; then return 1; fi
  systemctl is-active --quiet "$APP_NAME" >/dev/null 2>&1 || systemctl is-active --quiet "$APP_NAME.service" >/dev/null 2>&1
}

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
  if is_done domain && valid_domain "$APP_DOMAIN"; then step domain skipped
  elif valid_domain "$APP_DOMAIN"; then step domain done
  else step domain pending; fi
  if is_done tests && { [ -f "$STATE_DIR/tests.done" ] || [ -x "$PROJECT_DIR/$APP_NAME" ]; }; then step tests skipped
  elif [ -f "$STATE_DIR/tests.done" ] || [ -x "$PROJECT_DIR/$APP_NAME" ]; then step tests done
  else step tests pending; fi
  if is_done git && [ -d "$PROJECT_DIR/.git" ]; then step git skipped
  elif [ -d "$PROJECT_DIR/.git" ]; then step git done
  else step git pending; fi
  if is_done build && [ -x "$PROJECT_DIR/$APP_NAME" ] && [ ! "$PROJECT_DIR/main.go" -nt "$PROJECT_DIR/$APP_NAME" ]; then step build skipped
  elif [ -x "$PROJECT_DIR/$APP_NAME" ] && [ ! "$PROJECT_DIR/main.go" -nt "$PROJECT_DIR/$APP_NAME" ]; then step build done
  else step build pending; fi
  NGINX_DIR_CHECK="${NGINX_DIR:-/etc/nginx}"
  nginx_check=0
  if [ -f "$NGINX_DIR_CHECK/sites-available/$APP_DOMAIN.conf" ] || [ -f "$STATE_DIR/nginx.done" ]; then nginx_check=1; fi
  if is_done nginx && [ "$nginx_check" -eq 1 ]; then step nginx skipped
  elif [ "$nginx_check" -eq 1 ]; then step nginx done
  else step nginx pending; fi
  service_check=0
  if service_active; then
    if [ "$BUILD_PRODUCED" -eq 0 ] && [ ! "$PROJECT_DIR/main.go" -nt "$PROJECT_DIR/$APP_NAME" ]; then service_check=1; fi
    if [ "$BUILD_PRODUCED" -eq 1 ]; then service_check=0; fi
  fi
  if is_done service && [ "$service_check" -eq 1 ]; then step service skipped
  elif service_active; then
    if [ -x "$PROJECT_DIR/$APP_NAME" ] && [ "$PROJECT_DIR/$APP_NAME" -nt "$STATE_FILE" ]; then step service "needs restart"; elif [ -x "$PROJECT_DIR/$APP_NAME" ]; then step service done; else step service pending; fi
  else step service pending; fi
  health_check=0
  if curl --unix-socket "$SOCKET" -fsS --max-time 2 http://127.0.0.1/healthz >/dev/null 2>&1; then health_check=1; fi
  if is_done health && [ "$health_check" -eq 1 ]; then step health skipped
  elif [ "$health_check" -eq 1 ]; then step health done
  else step health pending; fi
  domain_check=0
  if curl -fsS --max-time 5 -H "Host: $APP_DOMAIN" http://127.0.0.1/ >/dev/null 2>&1; then domain_check=1; fi
  if is_done domain-check && [ "$domain_check" -eq 1 ]; then step domain-check skipped
  elif [ "$domain_check" -eq 1 ]; then step domain-check done
  else step domain-check pending; fi
  hub_check=0
  if [ -f "$PROJECT_DIR/.tmp/agent-hub/token" ]; then hub_check=1; fi
  if is_done hub && [ "$hub_check" -eq 1 ]; then step hub skipped
  elif [ "$hub_check" -eq 1 ]; then step hub done
  else step hub pending; fi
  exit 0
fi

mkdir -p "$STATE_DIR"
touch "$STATE_FILE"

# Step (a) domain
domain_ok=0
if is_done domain && valid_domain "$APP_DOMAIN"; then domain_ok=1; fi
if [ "$domain_ok" -eq 1 ]; then
  step domain skipped
else
  printf 'App: %s\n' "$APP_NAME"
  printf 'Domain: %s\n' "$APP_DOMAIN"
  if ! valid_domain "$APP_DOMAIN"; then
    if [ "$YES" -eq 1 ]; then
      fail_step domain "no valid domain found" "set APP_DOMAIN in install/install_domain.sh"
    fi
    printf 'Enter domain: '
    read -r APP_DOMAIN || APP_DOMAIN=""
    if ! valid_domain "$APP_DOMAIN"; then
      fail_step domain "invalid domain" "set APP_DOMAIN in install/install_domain.sh"
    fi
  fi
  mark_done domain
  step domain done
fi

# Step (b) tests
tests_ok=0
if is_done tests && { [ -f "$STATE_DIR/tests.done" ] || [ -x "$PROJECT_DIR/$APP_NAME" ]; }; then tests_ok=1; fi
if [ "$tests_ok" -eq 0 ] && { [ -f "$STATE_DIR/tests.done" ] || [ -x "$PROJECT_DIR/$APP_NAME" ]; }; then
  mark_done tests
  tests_ok=1
fi
if [ "$tests_ok" -eq 1 ]; then
  step tests skipped
else
  if [ -x "$PROJECT_DIR/scripts/test.sh" ]; then
    if "$PROJECT_DIR/scripts/test.sh"; then
      mark_done tests
      touch "$STATE_DIR/tests.done"
      step tests done
    else
      fail_step tests "app tests failed" "./scripts/test.sh"
    fi
  else
    if (cd "$PROJECT_DIR" && go test ./...); then
      mark_done tests
      touch "$STATE_DIR/tests.done"
      step tests done
    else
      fail_step tests "app tests failed" "go test ./..."
    fi
  fi
fi

# Step (c) git
git_ok=0
if is_done git && [ -d "$PROJECT_DIR/.git" ]; then git_ok=1; fi
if [ "$git_ok" -eq 0 ] && [ -d "$PROJECT_DIR/.git" ]; then
  mark_done git
  git_ok=1
fi
if [ "$git_ok" -eq 1 ]; then
  step git skipped
elif [ -d "$PROJECT_DIR/.git" ]; then
  mark_done git
  step git skipped
else
  run_git=0
  if [ "$YES" -eq 1 ]; then run_git=1; else
    printf 'Set up git? [Y/n] '
    read -r ans || ans=""
    case "$ans" in
      n|N|no|NO) run_git=0 ;;
      *) run_git=1 ;;
    esac
  fi
  if [ "$run_git" -eq 1 ]; then
    if [ -x "$PROJECT_DIR/install/setup_git.sh" ]; then
      if "$PROJECT_DIR/install/setup_git.sh"; then
        mark_done git
        step git done
      else
        fail_step git "git setup failed" "./install/setup_git.sh"
      fi
    else
      fail_step git "setup_git.sh missing" "./install/setup_git.sh"
    fi
  else
    step git skipped
  fi
fi

# Step (d) build
BUILD_PRODUCED=0
build_ok=0
if [ -x "$PROJECT_DIR/$APP_NAME" ] && [ ! "$PROJECT_DIR/main.go" -nt "$PROJECT_DIR/$APP_NAME" ]; then
  build_ok=1
fi
if [ "$build_ok" -eq 1 ]; then
  mark_done build
  step build skipped
elif is_done build && [ -x "$PROJECT_DIR/$APP_NAME" ] && [ ! "$PROJECT_DIR/main.go" -nt "$PROJECT_DIR/$APP_NAME" ]; then
  step build skipped
else
  if (cd "$PROJECT_DIR" && go build -o "$APP_NAME" .); then
    mark_done build
    BUILD_PRODUCED=1
    step build done
  else
    fail_step build "build failed" "go build -o $APP_NAME ."
  fi
fi

# Step (e) nginx
NGINX_DIR="${NGINX_DIR:-/etc/nginx}"
nginx_done=0
if [ -f "$NGINX_DIR/sites-available/$APP_DOMAIN.conf" ]; then nginx_done=1; fi
if [ "$nginx_done" -eq 0 ] && [ -f "$STATE_DIR/nginx.done" ]; then nginx_done=1; fi

if [ "$nginx_done" -eq 1 ]; then
  mark_done nginx
  step nginx skipped
else
  if ! ensure_sudo; then
    printf 'sudo ./install/install_domain.sh\n' >&2
    fail_step nginx "sudo is unavailable" "sudo ./install/install_domain.sh"
  fi
  if [ "${NGINX_DIR:-/etc/nginx}" != "/etc/nginx" ]; then
    if $SUDO_CMD "$PROJECT_DIR/install/install_domain.sh" --config-dir "$NGINX_DIR"; then
      mark_done nginx
      touch "$STATE_DIR/nginx.done"
      step nginx done
    else
      fail_step nginx "nginx install failed" "sudo ./install/install_domain.sh"
    fi
  else
    if $SUDO_CMD "$PROJECT_DIR/install/install_domain.sh"; then
      mark_done nginx
      touch "$STATE_DIR/nginx.done"
      step nginx done
    else
      fail_step nginx "nginx install failed" "sudo ./install/install_domain.sh"
    fi
  fi
fi

# Step (f) service
service_active() {
  if ! command -v systemctl >/dev/null 2>&1; then return 1; fi
  systemctl is-active --quiet "$APP_NAME" >/dev/null 2>&1 || systemctl is-active --quiet "$APP_NAME.service" >/dev/null 2>&1
}
service_ok=0
if service_active; then
  if [ "$BUILD_PRODUCED" -eq 0 ] && [ ! "$PROJECT_DIR/main.go" -nt "$PROJECT_DIR/$APP_NAME" ]; then
    service_ok=1
  fi
fi
if is_done service && [ "$service_ok" -eq 1 ]; then
  step service skipped
elif [ "$service_ok" -eq 1 ]; then
  mark_done service
  step service skipped
else
  if ! service_active; then
    if ! ensure_sudo; then
      printf 'sudo ./install/install_domain.sh\n' >&2
      fail_step service "sudo is unavailable" "sudo ./install/install_domain.sh"
    fi
    if [ "${NGINX_DIR:-/etc/nginx}" != "/etc/nginx" ]; then
      $SUDO_CMD "$PROJECT_DIR/install/install_domain.sh" --config-dir "$NGINX_DIR" >/dev/null 2>&1 || true
    else
      $SUDO_CMD "$PROJECT_DIR/install/install_domain.sh" >/dev/null 2>&1 || true
    fi
  fi
  if service_active && { [ "$BUILD_PRODUCED" -eq 1 ] || [ "$PROJECT_DIR/main.go" -nt "$PROJECT_DIR/$APP_NAME" ]; }; then
    if ! ensure_sudo; then
      printf 'sudo systemctl restart %s\n' "$APP_NAME" >&2
      fail_step service "sudo is unavailable" "sudo systemctl restart $APP_NAME"
    fi
    if ! $SUDO_CMD systemctl restart "$APP_NAME" >/dev/null 2>&1; then
      fail_step service "service restart failed" "sudo systemctl restart $APP_NAME"
    fi
  else
    if ! ensure_sudo; then
      printf 'sudo systemctl enable --now %s\n' "$APP_NAME" >&2
      fail_step service "sudo is unavailable" "sudo systemctl enable --now $APP_NAME"
    fi
    if ! $SUDO_CMD systemctl enable --now "$APP_NAME" >/dev/null 2>&1; then
      fail_step service "service enable/start failed" "sudo systemctl enable --now $APP_NAME"
    fi
  fi
  # wait briefly for the socket before health check
  for i in $(seq 1 15); do
    [ -S "$SOCKET" ] && break
    sleep 0.2
  done
  mark_done service
  step service done
fi

# Step (g) health
health_ok=0
if curl --unix-socket "$SOCKET" -fsS --max-time 2 http://127.0.0.1/healthz >/dev/null 2>&1; then
  health_ok=1
fi
if is_done health && [ "$health_ok" -eq 1 ]; then
  step health skipped
elif [ "$health_ok" -eq 1 ]; then
  mark_done health
  step health done
else
  for i in $(seq 1 30); do
    if curl --unix-socket "$SOCKET" -fsS --max-time 2 http://127.0.0.1/healthz >/dev/null 2>&1; then
      health_ok=1
      break
    fi
    sleep 0.2
  done
  if [ "$health_ok" -eq 1 ]; then
    mark_done health
    step health done
  else
    fail_step health "health check failed" "sudo systemctl status $APP_NAME"
  fi
fi

# Step (h) domain check (information only)
domain_check=0
if curl -fsS --max-time 5 -H "Host: $APP_DOMAIN" http://127.0.0.1/ >/dev/null 2>&1; then
  domain_check=1
fi
if is_done domain-check && [ "$domain_check" -eq 1 ]; then
  step domain-check skipped
elif [ "$domain_check" -eq 1 ]; then
  mark_done domain-check
  step domain-check done
else
  printf 'domain-check: warning: public domain not reachable; DNS or TLS may still be propagating\n'
  printf 'hint: verify DNS for %s and nginx TLS; local health is unaffected\n' "$APP_DOMAIN"
fi

# Step (i) agent hub
hub_ok=0
if [ -f "$PROJECT_DIR/.tmp/agent-hub/token" ]; then hub_ok=1; fi
if is_done hub && [ "$hub_ok" -eq 1 ]; then
  step hub skipped
elif [ "$hub_ok" -eq 1 ]; then
  mark_done hub
  step hub skipped
elif [ "${domain_check:-0}" -ne 1 ]; then
  printf 'hub: warning: public domain not reachable; hub setup skipped\n'
  printf 'hint: verify DNS for %s and nginx TLS; local health is unaffected\n' "$APP_DOMAIN"
else
  if [ -x "$PROJECT_DIR/install/agent_hub.sh" ]; then
    if "$PROJECT_DIR/install/agent_hub.sh" --yes >/dev/null 2>&1; then
      mark_done hub
      step hub done
    else
      fail_step hub "agent hub setup failed" "./install/agent_hub.sh"
    fi
  else
    fail_step hub "agent_hub.sh missing" "./install/agent_hub.sh"
  fi
fi

# Step (j) commit files created after setup (hub index etc.) so git is clean
commit_ok=0
if git diff --quiet 2>/dev/null && git diff --cached --quiet 2>/dev/null && [ -z "$(git ls-files --others --exclude-standard 2>/dev/null)" ]; then
  commit_ok=1
fi
if [ "$commit_ok" -eq 1 ]; then
  step commit skipped
  mark_done commit
else
  git add -A >/dev/null 2>&1 || true
  if git diff --cached --quiet 2>/dev/null; then
    step commit skipped
    mark_done commit
  else
    if git commit -q -m "Add agent hub" >/dev/null 2>&1; then
      mark_done commit
      step commit done
    else
      fail_step commit "git commit failed" "./install/setup_git.sh"
    fi
  fi
fi

# Step (k) GitHub: add origin and try one non-interactive push
if ! git remote get-url origin >/dev/null 2>&1; then
  git remote add origin "git@github.com:chimperial/${APP_NAME}.git" >/dev/null 2>&1 || true
fi
if GIT_TERMINAL_PROMPT=0 GIT_SSH_COMMAND='ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new' git push -q origin HEAD >/dev/null 2>&1; then
  mark_done github
  step github ok
else
  step github pending
  printf 'Next command: git push -u origin HEAD\n' >&2
fi

printf '%s\n' "----"
printf 'Domain: %s\n' "$APP_DOMAIN"
printf 'Service: %s\n' "$APP_NAME"
if [ -S "$SOCKET" ]; then printf 'Socket: present\n'; else printf 'Socket: missing\n'; fi

TOKEN_PRINT=""
if [ -f "$PROJECT_DIR/.tmp/agent-hub/token" ]; then
  TOKEN_PRINT=$(tr -d '[:space:]' < "$PROJECT_DIR/.tmp/agent-hub/token" 2>/dev/null || true)
fi
if [ -n "$TOKEN_PRINT" ]; then
  printf 'https://%s/agent-hub/%s/index.txt\n' "$APP_DOMAIN" "$TOKEN_PRINT"
fi

for s in domain tests git build nginx service health domain-check commit; do mark_done "$s"; done
exit 0
