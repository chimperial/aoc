#!/usr/bin/env bash
# Regenerate the local agent-hub index and archive from tracked docs.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
mkdir -p docs/agent-hub
INDEX="docs/agent-hub/index.txt"
ARCHIVE="docs/agent-hub/archive.txt"
APP_NAME="aoc"
APP_DOMAIN="aoc.sondoha.com"
{
  printf '%s local agent hub\n' "$APP_NAME"
  printf 'domain: %s\n' "$APP_DOMAIN"
  printf 'index: index.txt\n'
  printf 'archive: archive.txt\n'
  printf 'loop: docs/loop-state.md\n'
  printf 'review: scripts/review.sh\n'
  printf 'policy: read-only status, no dispatch\n'
  printf '\n## Roles\n\n'
  printf -- '- Human owner: operator\n- Agent: coding agent\n'
  printf '\n## Active\n\n'
  printf 'status: idle\nlast task: Revised Day 8 explanation copy (done)\nowner: operator\n'
  printf '\n## Direction\n\n'
  printf -- '- Open items: None.\n'
  printf '\n## Recent memory\n\n'
  printf -- '- Scaffolded by gbase create.\n'
  printf -- '- Added `aoc explain <n>`: writes an owner-only plain-Vietnamese page at /day/<n> with Apple system UI and monospace font stacks, story, problem, approach and Python code-example sections, full Vietnamese diacritic support and no raw puzzle text, and the macOS terminal dark index links only generated days.\n'
  printf -- '- `aoc explain` examples are readable Python snippets paired with plain Vietnamese explanations for days 1-8; days without a solver show a clear fallback note and no introductory "Bốn phần..." line. Equal counts are explained as choosing the smaller ID when two IDs appear the same number of times.\n'
  printf -- '- The index page uses the same Apple system UI and monospace font stacks with Vietnamese diacritic support, and a served-index test guards the font stacks and Python wording.\n'
  printf -- '- Creating a new explained day page requires updating the index UI and redeploying the app.\n'
  printf -- '- `install/socket_perms.sh` sets the app socket group and mode 0660 after a restart.\n'
  printf -- '- `install/deploy_service.sh` builds, restarts the service, applies socket permissions and checks health.\n'
  printf -- '- `aoc solve 8` reads each requested letter by walking the seed extension backwards, so Part Two can use a start of 100000000000000 without building the string.\n'
  printf -- '- Race days submit Part One first, refresh the day page to reveal Part Two, then submit Part Two; tests, explain content, docs and review wait until both answers are accepted.\n'
  printf '\n## Standing knowledge\n\n'
  printf '### Working style\n\n- Keep changes small, focused and stdlib-only.\n\n'
  printf '### Prompt contract\n\nGoal: <one sentence>\nDone when:\n- <checkable outcome>\nFiles: <paths>\nConstraints: <limits, or none>\n\n'
  printf '### Rules\n\n- Keep the app stdlib-only and Go 1.22 compatible.\n- Never copy secrets, cookies or private paths into code, docs or logs.\n- Keep the local hub read-only; it must not dispatch work.\n- When a new explained day page is created, update the index UI so it links that day, then redeploy the app.\n- End-of-task review replies show the full public review URL only, not the local report path.\n\n'
  printf '### Constraints\n\n- Never print or leak a registered filesystem path.\n\n'
  printf '### Current decisions\n\n- The local agent hub is read-only and derived from tracked docs.\n- The daily timer starts at day 8, checks once at startup and then at 12:00 local time, runs `opencode run "./aoc submit <day>"` once per available day, and keeps owner-only state without printing secrets or paths.\n- The explain command loads the puzzle through the one-hour cache or fetch path, writes an owner-only plain-Vietnamese page with four sections (story, problem, approach, concrete code examples), Apple system UI and monospace font stacks with full Vietnamese diacritic support, Python snippets with plain explanations for days 1-8 plus a clear fallback, does not embed the raw puzzle text, and the index links only generated days. A new page also means updating the index UI and redeploying the app.\n- The day 8 solver finds the smallest extension step containing each position and maps it back to the mirrored source index, so Part Two reads the large-offset window without materializing the string.\n- The service recreates the socket with its own umask; `install/socket_perms.sh` sets group www-data and mode 0660 after each restart without restarting the app. When systemd owns the app, `install/deploy_service.sh` builds, restarts, fixes permissions and checks health; `install/deploy.sh` refuses while the service is active.\n\n'
  printf '### Folder map\n\n- main.go, main_test.go, static/index.html, docs/loop-state.md, docs/race-playbook.md, scripts/review.sh, install/socket_perms.sh, install/deploy_service.sh\n\n'
  printf '### Task → location table\n\n- Add route or handler -> main.go\n- Leaderboard, day (including `--refresh`) and wizard -> main.go and main_test.go\n- Input fetch and Day 1/2/3/4/5/6/7/8 solvers -> main.go (`input`, `solve`) and main_test.go\n- Solve and submit both parts inside OpenCode -> main.go (`submit`) and main_test.go\n- Daily day 8+ availability timer and OpenCode submission launch -> main.go (`daily`) and main_test.go\n- Generate a four-part plain-Vietnamese story, problem, approach and Python code-example page at /day/<n> with Apple system fonts, no raw puzzle text, and link only generated days -> main.go (`explain`, `/day/{day}`) and static/index.html\n- Set the socket group and mode after a restart -> install/socket_perms.sh\n- Deploy when systemd owns the app -> install/deploy_service.sh\n- Race-day order, cache traps and speed checklist -> docs/race-playbook.md\n'
  printf '\n## Archive\n\n'
  printf 'archive: archive.txt\nOlder history lives in that file.\n'
  if [ -d docs/agent-hub/reviews ]; then
    for f in docs/agent-hub/reviews/*.txt; do
      [ -e "$f" ] || continue
      printf 'review: review/%s\n' "$(basename "$f")"
    done
  fi
  printf '\n## Loop state snapshot\n\n'
  sed 's# at GET /agent-hub/##' docs/loop-state.md
} > "$INDEX"
{
  printf '# Hub archive\n\nGenerated from tracked docs. Nothing was deleted.\n\n'
  printf '## Older goals\n\nRun %s as a standalone Go HTTP app.\n\n' "$APP_NAME"
  printf '## Older recent memory\n\n- Scaffolded by gbase create.\n\n'
  printf '## Folder map\n\n- AGENTS.md - operating rules\n- main.go - Unix socket server and read-only agent hub\n\n'
  printf '## Task → location table\n\n- Add route or handler -> main.go\n\n'
  printf '## Loop state snapshot\n\n'
  cat docs/loop-state.md
} > "$ARCHIVE"
