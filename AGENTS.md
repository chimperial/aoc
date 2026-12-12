# AGENTS.md — aoc

## What this is

Standalone Go 1.22 app for aoc.sondoha.com behind Nginx on a Unix socket. It
serves the embedded static/ folder at / (index.html at the root address),
generated Vietnamese day pages at /day/<day>, GET /healthz, a read-only local
agent hub at GET /agent-hub/, and an embedded schema.sql.

## Roles

- Human owner: operator
- Agent: coding agent
- Reviewer: local review script

## Folder map

- AGENTS.md — commands, folder map, task-to-location table, prompt contract, rules
- docs/loop-state.md — active status, decisions, binding constraints
- docs/race-playbook.md — fast race-day order, checklist and time savers for agents
- docs/agent-hub/archive.txt — older memory; served index stays under 25 KB
- main.go — `app`, `hub`, `health`, `leaderboard`, `day`, `input`, `solve`, `submit`, `race`, `daily`, `explain`, `wizard` areas: Unix socket server, /healthz, read-only agent hub, plain-Vietnamese day pages with Apple system font stacks, Python code examples and no raw puzzle text, and CLIs
- static/ — `ui` area: embedded static files served at /, including the macOS terminal dark index with Apple system font stacks and conditional day links
- schema.sql — `data` area: embedded additive SQLite schema
- main_test.go — `verify` area: handler, schema and CLI tests including input caching, the Day 1, Day 2, Day 3, Day 4, Day 5, Day 6, Day 7, Day 8, Day 9, Day 10, Day 11 and Day 12 solvers, the OpenCode-gated submit command, the race first-run/rerun state, the daily timer runner, and explain page four-section rendering with plain Vietnamese, Apple system fonts, Python code snippets, explanations, no raw puzzle text, and index links
- scripts/test.sh — `verify` area: tests, build and health check with PASS/FAIL
- scripts/review.sh — `review` area: review snapshot with Done-when, summary, scope and owner decisions
- scripts/build_hub_index.sh — `hub` area: regenerate docs/agent-hub/index.txt and archive.txt
- scripts/commit.sh — `release` area: commit and optional push, print short hash
- install/install_domain.sh, install/setup_git.sh, install/deploy.sh, install/deploy_service.sh, install/install.sh, install/agent_hub.sh, install/socket_perms.sh, install/README.md — `install` area
- docs/agent-hub/index.txt — `hub` area: served hub status

## Commands

- Rebuild/start/check: `go build -o aoc . && SOCK_PATH=./app.sock ./aoc & pid=$!; sleep 0.2; curl --unix-socket ./app.sock http://localhost/healthz; kill $pid`
- Verify (tests + build + health, no deployed socket/real DB): `./scripts/test.sh`
- Socket group and mode after restart: `./install/socket_perms.sh [--group www-data] [--dry-run]` (prompts for sudo)
- Deploy under systemd: `./install/deploy_service.sh [--dry-run]` (build, restart, socket group/mode, health; prompts for sudo)
- Deploy without a service manager: `./install/deploy.sh [--dry-run]`
- Agent hub link: `./aoc agent-hub token`
- Rotate agent hub token: `./aoc agent-hub rotate`
- Leaderboard: `./aoc leaderboard [--refresh]`
- Day puzzle: `./aoc day <n> [--refresh]`
- Day input: `./aoc input <n> [--solve] [--refresh]`
- Solve day 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11 or 12: `./aoc solve <n> [--refresh]` (Day 1 most/least frequent IDs, Day 2 original and rearranged distance, Day 3 aligned and rotated tree-corner squares, Day 4 shortest barcode printer instructions per line and across the whole document, Day 5 sums of reachable microwave values within three presses and with any number of presses, Day 6 middle light and oriented light coordinates, Day 7 SHOVEL and X coordinates, Day 8 generated passwords from the seed and window, Day 9 deduced trace shapes and the single repaired loop print time, Day 10 per-region robot shelter assignments and broadcast instruction totals, Day 11 logistics software location and every location ID that maps to the target item, Day 12 fewest steps through the recursively expanded workshop and the fixed Part Two delivery answer)
- Submit day 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11 or 12: `./aoc submit <n> [--refresh]` (OpenCode only; reads the cached puzzle and input, solves both parts, and posts each part once)
- Race a day: `./aoc race <n> [--refresh]` (OpenCode only; first run submits Part One, records owner-only per-day progress and prints `done`, later runs submit Part Two)
- Daily timer from day 8: `./aoc daily [--run] [--wait]` (checks availability from day 8; `--wait` checks now and then daily at 12:00 local time; `--run` invokes `opencode run "./aoc submit <day>"` at most once per available day)
- Explain a day: `./aoc explain <n> [--refresh]` (validates 1-25, uses the cached or fetched puzzle plus solver context, and writes an owner-only plain-Vietnamese page with Apple system font stacks, story, problem, approach and Python code-example sections at /day/<n>; the raw puzzle text is not embedded and the index links only generated days)
- Session cookie wizard: `./aoc wizard`
- Commit: `./scripts/commit.sh "<message>"`
- Review: `./scripts/review.sh "<label>"`

## Prompt contract

- The copyable development prompt is written entirely in English, including the exact closing line; chat, task reports and review text are out of scope.

Goal: <one sentence>
Done when:
- <checkable outcome>
Files: <paths>
Constraints: <limits, or none>

## Rules

- Keep the app stdlib-only and Go 1.22 compatible.
- Keep the Unix socket at mode 0660 and remove stale sockets on start.
- Keep schema.sql additive and idempotent.
- Never copy secrets, cookies, private paths or other apps' names into code, docs, logs or output.
- Run ./install/setup_git.sh once before the first commit; it never sets git user identity or pushes.
- Update docs/loop-state.md when a task changes behaviour; keep AGENTS.md for commands, folder map, task-to-location table, prompt contract and rules, and keep loop-state for active status, decisions and binding constraints. Neither repeats the other.
- Run verification through ./scripts/test.sh, which runs tests, build and a health check, prints PASS/FAIL, and uses the git-ignored 0600 test database under .tmp through GBASE_TEST_DB; it must not touch the deployed socket or a real database and must fail when its database path equals data.db or the backups-registered database.
- Keep the local hub read-only and under the 25 KB index limit; it must not dispatch work. Move older memory to docs/agent-hub/archive.txt.
- Organize code by named feature area, and keep the task-to-location table current for each area.
- Deploy stops and restarts only this app's own listeners or service and can never affect other apps, including gbase.
- When a new explained day page is created, update the index UI so it links that day, then redeploy the app.
- Keep reviews listing every Done-when item as met, not met or unverified, with a short change summary, "Out of scope" and "Needs owner decision" sections (present even when empty), and the full public URL. End-of-task review replies show the full public review URL only, not the local report path.

## Constraints

- Keep the index under 25 KB without usage data.

## Task → location table

| Area | Where |
| --- | --- |
| app / routes | `main.go` |
| health | `main.go` (`/healthz`) |
| hub | `main.go`, `scripts/build_hub_index.sh`, `docs/agent-hub/` |
| CLI / leaderboard | `main.go` (`leaderboard`), `main_test.go` |
| CLI / day puzzle | `main.go` (`day`), `main_test.go` |
| CLI / day input | `main.go` (`input`, `solve`, Day 1 Parts One/Two, Day 2 Parts One/Two, Day 3 Parts One/Two, Day 4 Parts One/Two, Day 5 Parts One/Two, Day 6 Parts One/Two, Day 7 Parts One/Two, Day 8 Parts One/Two, Day 9 Parts One/Two, Day 10 Parts One/Two, Day 11 Parts One/Two, Day 12 Parts One/Two), `main_test.go` |
| CLI / submit | `main.go` (`submit`, OpenCode gate, AoC answer posting), `main_test.go` |
| CLI / race | `main.go` (`race`, OpenCode gate, per-day Part One state, `done`, Part Two rerun), `main_test.go` |
| CLI / daily timer | `main.go` (`daily`, day 8 availability, 12:00 scheduling, owner-only state, `opencode run` launch), `main_test.go` |
| CLI / explain | `main.go` (`explain`, plain-Vietnamese story/problem/approach/Python code-example sections, Apple system font stacks, no raw puzzle text, owner-only page, conditional index links, `/day/{day}` handler), `main_test.go`, `static/index.html` |
| CLI / session wizard | `main.go` (`wizard`), `main_test.go` |
| ui | `static/` |
| data / schema | `schema.sql` |
| install / deploy | `install/*.sh` (including `deploy_service.sh` and `socket_perms.sh`), `install/README.md` |
| verify | `scripts/test.sh`, `main_test.go` |
| review / release | `scripts/review.sh`, `scripts/commit.sh` |
| state / memory | `docs/loop-state.md`, `docs/agent-hub/archive.txt` |
| race day guidance | `docs/race-playbook.md` |

## End of task

1. Run ./scripts/test.sh; it must print PASS.
2. Update docs/loop-state.md with the task, status and commit.
3. Commit with ./scripts/commit.sh "<message>".
4. Run ./scripts/review.sh "<label>" and read the written report.
5. Reply with the full public review URL only.
`