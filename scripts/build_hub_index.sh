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
  printf 'status: idle\nlast task: Added the Day 11 solver and raced both parts (done)\nowner: operator\n'
  printf '\n## Direction\n\n'
  printf -- '- Open items: None.\n'
  printf '\n## Recent memory\n\n'
  printf -- '- Scaffolded by gbase create.\n'
  printf -- '- Added `aoc explain <n>`: writes an owner-only plain-Vietnamese page at /day/<n> with Apple system UI and monospace font stacks, story, problem, approach and Python code-example sections, full Vietnamese diacritic support and no raw puzzle text, and the macOS terminal dark index links only generated days.\n'
  printf -- '- Race days submit Part One first, refresh the day page to reveal Part Two, then submit Part Two; tests, explain content, docs and review wait until both answers are accepted.\n'
  printf -- '- `aoc solve 11` executes the accumulator program for Part One and walks it backwards over merged integer intervals for Part Two, so every location ID that maps to the target item is counted without exponential blow-up.\n'
  printf '\n## Standing knowledge\n\n'
  printf '### Working style\n\n- Keep changes small, focused and stdlib-only.\n\n'
  printf '### Prompt contract\n\nGoal: <one sentence>\nDone when:\n- <checkable outcome>\nFiles: <paths>\nConstraints: <limits, or none>\n\n'
  printf '### Rules\n\n- Keep the app stdlib-only and Go 1.22 compatible.\n- Never copy secrets, cookies or private paths into code, docs or logs.\n- Keep the local hub read-only; it must not dispatch work.\n- When a new explained day page is created, update the index UI so it links that day, then redeploy the app.\n- End-of-task review replies show the full public review URL only, not the local report path.\n\n'
  printf '### Constraints\n\n- Never print or leak a registered filesystem path.\n\n'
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
  printf '## Older recent memory\n\n- Scaffolded by gbase create.\n'
  printf -- '- Added `aoc solve 7` Part One: parses absolute, offset and halfway location instructions, solves the connected linear system exactly, and prints the SHOVEL coordinates.\n'
  printf -- '- Extended `aoc solve 7` with Part Two: reports the location literally named `X`, using the same system solver because greedy propagation stalls when only several halfway rules together fix a location.\n'
  printf -- '- Extended `aoc submit` to day 7; both parts submitted correctly.\n'
  printf -- '- Added `aoc daily`: checks the Advent of Code 2026 unlock calendar from day 8, keeps an owner-only state file, runs once per available day, and with `--run` invokes `opencode run "./aoc submit <day>"`; `--wait` repeats at 12:00 local time. Errors stay generic and command output is discarded, so cookies, response bodies and filesystem paths never reach the terminal.\n'
  printf -- '- Added `aoc explain <n>` and refined it into four plain-Vietnamese sections (story, problem, approach, Python code examples) with Apple system UI and monospace fonts, no raw puzzle text, everyday wording, an owner-only page at /day/<n>, and index links only for generated days; later days show a clear fallback. Index font stacks and Python wording are covered by a test.\n'
  printf '\n'
  printf '## Folder map\n\n- AGENTS.md - operating rules\n- main.go - Unix socket server and read-only agent hub\n\n'
  printf '## Task → location table\n\n- Add route or handler -> main.go\n\n'
  printf '## Loop state snapshot\n\n'
  cat docs/loop-state.md
} > "$ARCHIVE"
