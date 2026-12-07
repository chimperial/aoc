#!/usr/bin/env bash
# Set up a standalone git repository for this app. With no arguments it
# locates the app folder from the script's own location. It never prints a
# filesystem path, never creates a GitHub repository, never installs an SSH
# key, uses no token and never pushes.
set -eu

APP_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$APP_DIR"

# Derive the app name from the app's own files, never from a stored path.
app_name=""
if [ -f main.go ]; then
  app_name=$(sed -n 's/^[[:space:]]*appName[[:space:]]*=[[:space:]]*"\([A-Za-z0-9_-]*\)".*/\1/p' main.go | head -n 1)
fi
if [ -z "$app_name" ] && [ -f go.mod ]; then
  module_name=$(awk '$1 == "module" { print $2; exit }' go.mod 2>/dev/null || true)
  app_name=${module_name##*/}
fi
if [ -z "$app_name" ] && [ -f AGENTS.md ]; then
  app_name=$(sed -n 's/^# AGENTS\.md[^A-Za-z0-9_-]*\([A-Za-z0-9_-]*\).*/\1/p' AGENTS.md | head -n 1)
fi
if [ -z "$app_name" ]; then
  app_name=$(basename "$APP_DIR")
fi
app_name=$(printf '%s' "$app_name" | sed 's/[^A-Za-z0-9_-]//g')
[ -n "$app_name" ] || app_name=app

# 1. Repository: keep an existing .git, otherwise refuse to nest inside a
# parent repository, then initialize this folder on branch main.
if [ ! -e .git ]; then
  if git rev-parse --git-dir >/dev/null 2>&1; then
    echo "This app is already inside another git repository. Move it out or remove the parent repository before running setup." >&2
    exit 1
  fi
  git init -q -b main
elif ! git rev-parse --git-dir >/dev/null 2>&1; then
  echo "The .git entry is not a usable git repository. Repair it before running setup." >&2
  exit 1
fi

# 2. Create .gitignore only when it is absent. It covers the built binary, the
# Unix socket, SQLite database and journal files, scratch output, backup copies
# and secrets.
if [ ! -f .gitignore ]; then
  cat > .gitignore <<EOF
# Built app binaries
/app
/$app_name

# Unix socket
*.sock

# SQLite database and journal files
*.db
*.db-shm
*.db-wal
*.db-journal
*.sqlite
*.sqlite3

# Scratch and build output
.tmp/

# Backup copies
*.bak
*.bak.*

# Runtime logs and pid files
*.log
*.pid

# Secrets and local environment
.env
.env.*
!.env.example
.inference-key
*.key
*.pem
EOF
fi

# 3. Add scripts/commit.sh before the first commit so it is part of that
# commit. An existing script is left untouched.
if [ ! -f scripts/commit.sh ]; then
  mkdir -p scripts
  cat > scripts/commit.sh <<'COMMIT'
#!/usr/bin/env bash
# Commit all changes with one message, push only when origin exists, and print
# only the short commit hash.
set -eu

if [ "$#" -ne 1 ] || [ -z "$1" ]; then
  echo 'usage: ./scripts/commit.sh "commit message"' >&2
  exit 2
fi

cd "$(dirname "${BASH_SOURCE[0]}")/.."

MESSAGE=$1
git add -A
if ! git diff --cached --quiet; then
  git commit -q -m "$MESSAGE"
fi

if git remote get-url origin >/dev/null 2>&1; then
  git push -q origin HEAD
fi

git rev-parse --short HEAD
COMMIT
  chmod 0755 scripts/commit.sh
fi

# 4. Create the first commit only when the repository has no commit. Never set
# or rewrite the git identity.
if ! git rev-parse --verify HEAD >/dev/null 2>&1; then
  user_name=$(git config user.name || true)
  user_email=$(git config user.email || true)
  if [ -z "$user_name" ] || [ -z "$user_email" ]; then
    echo "Git user.name and user.email must be configured before the first commit; setup will not change them." >&2
    exit 1
  fi
  git add -A
  git commit -q -m "Initial commit"
fi

# 5. Set origin when missing and keep an existing origin. Never push here.
if ! git remote get-url origin >/dev/null 2>&1; then
  git remote add origin "git@github.com:chimperial/${app_name}.git"
fi

printf 'Create the GitHub repository by hand: git@github.com:chimperial/%s.git\n' "$app_name"
