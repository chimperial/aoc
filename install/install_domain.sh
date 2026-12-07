#!/usr/bin/env bash
# Install the aoc Nginx reverse-proxy site and systemd service.
# With no arguments it installs aoc.sondoha.com and proxies it to the app's
# ./app.sock Unix socket. Existing config files are backed up first.
set -eu

APP_NAME='aoc'
APP_DOMAIN='aoc.sondoha.com'

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PROJECT_DIR=$(cd "$SCRIPT_DIR/.." && pwd)

NGINX_DIR=/etc/nginx
SERVICE_DIR=/etc/systemd/system
SERVICE_DIR_SET=0
CONFIG_DIR=""
SOCKET="$PROJECT_DIR/app.sock"
OUTPUT=""
DRY_RUN=0
CUSTOM_DIRS=0
RELOAD=1
FIX_SSL=0
GBASE_SITE_ARG=""

usage() {
  cat <<'EOF'
Usage: sudo ./install/install_domain.sh [options]

Install this app's Nginx reverse-proxy site and systemd service. With no
arguments it uses the app's built-in name and domain, the app's ./app.sock
Unix socket, and the system Nginx and systemd directories.

Options:
  --dry-run         Print the Nginx and service configs; change nothing
  --output PATH     Write the Nginx config to PATH; change nothing else
  --config-dir DIR  Use DIR for sites-available/sites-enabled (no root needed)
                    and look for gbase's Nginx site under DIR/sites-available/gbase*
  --gbase-site PATH Read TLS directives from PATH instead of the gbase glob
  --fix-ssl         Back up this app's HTTP-only site and rewrite it with
                    gbase's SSL settings
  --service-dir DIR Use DIR for the systemd unit
                    (default: DIR/systemd/system when --config-dir is set)
  --socket PATH     Proxy to PATH instead of the default ./app.sock
  --no-reload       Write configs without testing or reloading Nginx
  -h, --help        Show this help

Existing Nginx site and service files are copied to a timestamped .bak file
before they are replaced. TLS settings are copied from gbase's own Nginx site;
no certbot or certificate issuance is used. When gbase's site has no SSL
directives the installer fails instead of writing an HTTP-only site, except
under --dry-run where placeholder certificate paths are printed.
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --dry-run) DRY_RUN=1; shift ;;
    --output)
      [ "$#" -ge 2 ] || { echo "Missing value for --output" >&2; exit 2; }
      OUTPUT="$2"; shift 2 ;;
    --config-dir)
      [ "$#" -ge 2 ] || { echo "Missing value for --config-dir" >&2; exit 2; }
      CONFIG_DIR="$2"; shift 2 ;;
    --gbase-site)
      [ "$#" -ge 2 ] || { echo "Missing value for --gbase-site" >&2; exit 2; }
      GBASE_SITE_ARG="$2"; shift 2 ;;
    --fix-ssl) FIX_SSL=1; shift ;;
    --service-dir)
      [ "$#" -ge 2 ] || { echo "Missing value for --service-dir" >&2; exit 2; }
      SERVICE_DIR="$2"; SERVICE_DIR_SET=1; shift 2 ;;
    --socket)
      [ "$#" -ge 2 ] || { echo "Missing value for --socket" >&2; exit 2; }
      SOCKET="$2"; shift 2 ;;
    --no-reload) RELOAD=0; shift ;;
    -h|--help) usage; exit 0 ;;
    --*) echo "Unknown argument: $1" >&2; usage >&2; exit 2 ;;
    *) usage >&2; exit 2 ;;
  esac
done

if ! [[ "$APP_NAME" =~ ^[A-Za-z0-9_-]+$ ]]; then
  echo "invalid app name" >&2
  exit 1
fi

valid_domain() {
  local domain="$1" label
  [ -n "$domain" ] && [ "${#domain}" -le 253 ] || return 1
  [[ "$domain" == *.* ]] || return 1
  local labels=()
  IFS='.' read -r -a labels <<< "$domain"
  for label in "${labels[@]}"; do
    [ -n "$label" ] && [ "${#label}" -le 63 ] || return 1
    [[ "$label" =~ ^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?$ ]] || return 1
  done
}

if ! valid_domain "$APP_DOMAIN"; then
  echo "invalid domain" >&2
  exit 1
fi

if [[ "$SOCKET" != /* ]] || [[ "$SOCKET" == *[$'\n\r']* ]]; then
  echo "socket must be an absolute path" >&2
  exit 1
fi

if [ -n "$CONFIG_DIR" ]; then
  NGINX_DIR="$CONFIG_DIR"
  CUSTOM_DIRS=1
  if [ "$SERVICE_DIR_SET" -eq 0 ]; then
    SERVICE_DIR="$CONFIG_DIR/systemd/system"
  fi
fi

# resolve_gbase_site picks gbase's own Nginx site so this app can reuse the
# existing wildcard certificate without any certificate issuance.
GBASE_SITE=""
resolve_gbase_site() {
  if [ -n "$GBASE_SITE_ARG" ]; then
    if [ ! -f "$GBASE_SITE_ARG" ]; then
      echo "gbase nginx config not found: $GBASE_SITE_ARG" >&2
      exit 1
    fi
    GBASE_SITE="$GBASE_SITE_ARG"
    return 0
  fi
  for candidate in "$NGINX_DIR"/sites-available/gbase*; do
    if [ -f "$candidate" ]; then
      GBASE_SITE="$candidate"
      return 0
    fi
  done
}

# collect_ssl_lines reads complete ssl_* directives from gbase's site config.
SSL_LINES=""
collect_ssl_lines() {
  [ -n "$GBASE_SITE" ] || return 0
  SSL_LINES=$(awk '
    /^[[:space:]]*ssl_[A-Za-z0-9_]+[[:space:]]+[^;]+;[[:space:]]*(#.*)?$/ {
      sub(/^[[:space:]]+/, "")
      sub(/[[:space:]]+$/, "")
      print
    }
  ' "$GBASE_SITE" 2>/dev/null || true)
}

# ssl_block indents the copied directives for the generated 443 server block.
ssl_block() {
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    printf '    %s\n' "$line"
  done <<EOF
$SSL_LINES
EOF
}

resolve_gbase_site
collect_ssl_lines

HAS_CERT=0
HAS_KEY=0
if printf '%s\n' "$SSL_LINES" | grep -Eq '^ssl_certificate[[:space:]]'; then HAS_CERT=1; fi
if printf '%s\n' "$SSL_LINES" | grep -Eq '^ssl_certificate_key[[:space:]]'; then HAS_KEY=1; fi
if [ "$HAS_CERT" -eq 0 ] || [ "$HAS_KEY" -eq 0 ]; then
  if [ "$DRY_RUN" -eq 1 ]; then
    echo "warning: no SSL directives found in gbase nginx config; using placeholders" >&2
    SSL_LINES="ssl_certificate /etc/nginx/ssl/example.com.pem;
ssl_certificate_key /etc/nginx/ssl/example.com.key;"
  else
    echo "no SSL directives found in gbase nginx config; refusing to write an HTTP-only site" >&2
    exit 1
  fi
fi

SUDO=""
if [ "$CUSTOM_DIRS" -eq 0 ] && [ "$(id -u)" -ne 0 ]; then
  if command -v sudo >/dev/null 2>&1; then
    SUDO="sudo"
  else
    echo "root or sudo is required to install the nginx config" >&2
    exit 1
  fi
fi

render_site() {
  cat <<EOF
# Generated by gbase for app $APP_NAME
# Domain: $APP_DOMAIN
# TLS: copied from gbase nginx config; no certificate issuance
server {
    listen 80;
    listen [::]:80;
    server_name $APP_DOMAIN;

    return 301 https://\$host\$request_uri;
}

server {
    listen 443 ssl;
    listen [::]:443 ssl;
    server_name $APP_DOMAIN;

$(ssl_block)

    location / {
        proxy_pass http://unix:$SOCKET:;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_redirect off;
    }

    location ~ /\. {
        deny all;
    }

    client_max_body_size 20M;

    access_log /var/log/nginx/$APP_DOMAIN.access.log;
    error_log  /var/log/nginx/$APP_DOMAIN.error.log;
}
EOF
}

render_service() {
  cat <<EOF
# Generated by gbase for app $APP_NAME
[Unit]
Description=$APP_NAME ($APP_DOMAIN)
After=network.target

[Service]
Type=simple
WorkingDirectory=$PROJECT_DIR
Environment=SOCK_PATH=$SOCKET
ExecStart=$PROJECT_DIR/$APP_NAME
Restart=on-failure
RestartSec=2
KillSignal=SIGTERM
TimeoutStopSec=5

[Install]
WantedBy=multi-user.target
EOF
}

# backup_file copies an existing config to a timestamped .bak sibling and
# never deletes or overwrites an earlier backup.
backup_file() {
  path="$1"
  [ -e "$path" ] || return 0
  stamp=$(date -u +%Y%m%dT%H%M%SZ)
  bak="$path.$stamp.bak"
  n=1
  while [ -e "$bak" ]; do
    bak="$path.$stamp-$n.bak"
    n=$((n + 1))
  done
  $SUDO cp -p "$path" "$bak"
  printf 'backup: %s\n' "$bak" >&2
}

# write_file reads a rendered config on stdin, backs up the target when it
# exists, then installs the new file at mode 0644.
write_file() {
  target="$1"
  tmp=$(mktemp)
  cat > "$tmp"
  $SUDO mkdir -p "$(dirname "$target")"
  backup_file "$target"
  $SUDO install -D -m 0644 "$tmp" "$target"
  rm -f "$tmp"
}

if [ "$DRY_RUN" -eq 1 ]; then
  printf '# nginx site for %s (%s)\n' "$APP_DOMAIN" "$APP_NAME"
  render_site
  printf '\n# systemd service for %s\n' "$APP_NAME"
  render_service
  exit 0
fi

if [ -n "$OUTPUT" ]; then
  render_site | write_file "$OUTPUT"
  echo "wrote domain config for $APP_NAME" >&2
  exit 0
fi

if [ "$FIX_SSL" -eq 1 ]; then
  SITE_AVAILABLE="$NGINX_DIR/sites-available/$APP_DOMAIN.conf"
  if [ ! -f "$SITE_AVAILABLE" ]; then
    echo "no existing nginx site for $APP_DOMAIN to repair" >&2
    exit 1
  fi
  if grep -Eq '^[[:space:]]*ssl_certificate[[:space:]]' "$SITE_AVAILABLE"; then
    printf 'nginx site for %s already uses SSL; nothing to repair\n' "$APP_DOMAIN" >&2
    exit 0
  fi
  render_site | write_file "$SITE_AVAILABLE"
  SITE_ENABLED="$NGINX_DIR/sites-enabled/$APP_DOMAIN.conf"
  $SUDO mkdir -p "$(dirname "$SITE_ENABLED")"
  if [ ! -e "$SITE_ENABLED" ] && [ ! -L "$SITE_ENABLED" ]; then
    $SUDO ln -s "$SITE_AVAILABLE" "$SITE_ENABLED"
  fi
  if [ "$RELOAD" -eq 1 ] && [ "$CUSTOM_DIRS" -eq 0 ] && command -v nginx >/dev/null 2>&1; then
    if $SUDO nginx -t; then
      if command -v systemctl >/dev/null 2>&1; then
        $SUDO systemctl reload nginx || $SUDO nginx -s reload || true
      else
        $SUDO nginx -s reload || true
      fi
    else
      echo "nginx config test failed; config written but not reloaded" >&2
      exit 1
    fi
  fi
  printf 'repaired SSL for %s using gbase nginx settings\n' "$APP_DOMAIN" >&2
  exit 0
fi

SITE_AVAILABLE="$NGINX_DIR/sites-available/$APP_DOMAIN.conf"
SITE_ENABLED="$NGINX_DIR/sites-enabled/$APP_DOMAIN.conf"
SERVICE_FILE="$SERVICE_DIR/$APP_NAME.service"

render_site | write_file "$SITE_AVAILABLE"
render_service | write_file "$SERVICE_FILE"

$SUDO mkdir -p "$(dirname "$SITE_ENABLED")"
if [ ! -e "$SITE_ENABLED" ] && [ ! -L "$SITE_ENABLED" ]; then
  $SUDO ln -s "$SITE_AVAILABLE" "$SITE_ENABLED"
  printf 'linked site\n' >&2
fi

if [ "$RELOAD" -eq 1 ] && [ "$CUSTOM_DIRS" -eq 0 ] && command -v nginx >/dev/null 2>&1; then
  if $SUDO nginx -t; then
    if command -v systemctl >/dev/null 2>&1; then
      $SUDO systemctl reload nginx || $SUDO nginx -s reload || true
    else
      $SUDO nginx -s reload || true
    fi
  else
    echo "nginx config test failed; config written but not reloaded" >&2
    exit 1
  fi
else
  echo "nginx install skipped or config-only run; reload not attempted" >&2
fi

if [ "$CUSTOM_DIRS" -eq 0 ] && command -v systemctl >/dev/null 2>&1; then
  $SUDO systemctl daemon-reload || true
fi

printf 'installed domain %s for %s\n' "$APP_DOMAIN" "$APP_NAME"
printf 'hint: go build -o %s .\n' "$APP_NAME"
printf 'hint: sudo systemctl enable --now %s\n' "$APP_NAME"
