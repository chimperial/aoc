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
