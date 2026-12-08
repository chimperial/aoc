# Install aoc

This folder enables the domain aoc.sondoha.com for this app. The installer
needs no arguments:

    sudo ./install/install_domain.sh

It writes the Nginx reverse-proxy site and a systemd unit for the app, then
tests and reloads Nginx. The HTTPS block copies the 'ssl_certificate',
'ssl_certificate_key' and other 'ssl_*' directives straight from gbase's own
Nginx site, so the existing wildcard certificate is reused. No certbot or other
certificate issuance runs here. No path or secret is printed by gbase itself.

## What it writes

- Nginx site: /etc/nginx/sites-available/aoc.sondoha.com.conf
  (enabled in /etc/nginx/sites-enabled) proxying to the app's Unix socket over
  HTTPS, with an HTTP server block that redirects to HTTPS.
- systemd unit: /etc/systemd/system/aoc.service
  running the app binary in this folder.

## TLS

The installer reads gbase's own Nginx site, by default
/etc/nginx/sites-available/gbase*, and copies its 'ssl_certificate',
'ssl_certificate_key' and other 'ssl_*' directives into the app's site. That
reuses the existing wildcard certificate. No certificate is requested or
issued. If no SSL directives can be read, the installer stops instead of
writing an HTTP-only site; '--dry-run' prints placeholder certificate paths
instead so the rendered config can still be inspected.

To repair an existing HTTP-only site for this app's domain, run:

    sudo ./install/install_domain.sh --fix-ssl

It backs the current site up to a timestamped '.bak' sibling and rewrites it
with gbase's SSL settings.

## Socket

The default socket is this app folder's ./app.sock, matching the app's own
SOCK_PATH default. Override it with --socket when the app runs elsewhere.

The service creates the socket with its own umask. After starting or
restarting the app, set its group and mode so Nginx can read it:

    ./install/socket_perms.sh

It defaults to group www-data and mode 0660, prompts for sudo unless run as
root, and refuses to touch anything that is not a Unix socket. Use
`--group NAME`, `--socket PATH` or `--dry-run` to override or preview. Run it
again after every restart because the socket is recreated.

## Backups

Before an existing Nginx site or systemd unit is replaced, the installer
copies it to a timestamped sibling with a .bak suffix, for example
aoc.sondoha.com.conf.20260101T000000Z.bak. Earlier backups are never removed.

## Git

Before the first commit, run the zero-argument setup from the app folder:

    ./install/setup_git.sh

It initializes a standalone repository on branch main, writes a .gitignore,
adds scripts/commit.sh, creates the first commit only when git user.name and
user.email are already configured, and sets origin to
git@github.com:chimperial/aoc.git when missing. It never creates a
GitHub repository, installs an SSH key, uses a token or pushes; create that
repository by hand. An existing .git, .gitignore, scripts/commit.sh and origin
are kept, and rerunning changes nothing.

## Options

    ./install/install_domain.sh --dry-run            # print both configs
    ./install/install_domain.sh --output FILE        # write Nginx config only
    ./install/install_domain.sh --config-dir DIR     # use DIR for Nginx sites
    ./install/install_domain.sh --gbase-site PATH    # read TLS from PATH
    ./install/install_domain.sh --fix-ssl            # repair an HTTP-only site
    ./install/install_domain.sh --service-dir DIR    # use DIR for the unit
    ./install/install_domain.sh --socket PATH        # proxy to PATH
    ./install/install_domain.sh --no-reload          # do not touch Nginx

--dry-run and --output change nothing else and need no root. --config-dir
implies --service-dir DIR/systemd/system, skips Nginx reload, and looks for
gbase's site under DIR/sites-available/gbase*, so offline tests can verify
config generation, SSL copying and backup creation without root.

## Deploy

If a service manager runs this app (the systemd unit written by
install/install_domain.sh), rerun it with:

    ./install/deploy_service.sh

It builds the binary in this folder, restarts aoc.service, sets the socket
group to www-data and mode 0660, and verifies /healthz. It prompts for sudo
unless run as root. Use --dry-run to print the steps without changing
anything. Embedded static/ files need this rebuild and restart to change.

For a manual background run without a service manager, use:

    ./install/deploy.sh

It stops only this app's own socket listener, builds, starts the app in the
background, sets socket permissions, verifies /healthz and prints only the
short commit hash. Use --dry-run to print the steps without building or
restarting. It refuses to run while a service manager owns the app; use
deploy_service.sh in that case.

## After installing

    go build -o aoc .
    sudo systemctl enable --now aoc
    curl http://127.0.0.1/healthz -H 'Host: aoc.sondoha.com'

Nginx and TLS certificates remain a server responsibility, as does DNS for
aoc.sondoha.com.

## Agent hub

The app binary answers two commands without starting the server:

    ./aoc agent-hub token
    ./aoc agent-hub rotate

'token' prints the planner URL using the app's domain and stored token. 'rotate'
writes a new owner-only token and prints the new URL; the old URL stops working
immediately and no service restart is needed.
