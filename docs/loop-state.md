# Loop state

## Roles

- Human owner: operator
- Agent: coding agent

## Active

- Status: idle
- Last task: Agent hub review URL rule (done)

## Goal

Run aoc as a standalone Go HTTP app on a Unix socket behind Nginx at
aoc.sondoha.com, with an embedded schema.sql, a GET /healthz endpoint and a
read-only local agent hub. Also provide a stdlib-only `aoc leaderboard` CLI
that caches and summarizes the configured Advent of Code private leaderboard.

## Direction

- Open items: None.

## Recent memory

- Scaffolded by gbase create.
- Added `aoc leaderboard`: reads `AOC_SESSION` or an owner-only session file,
  sends a clear User-Agent, caches the JSON for 15 minutes, prints a ranked
  summary, and exits non-zero on missing or invalid cookies and non-200
  responses without echoing secrets, response bodies or filesystem paths.
- End-of-task review replies now show the full public review URL only, not the
  local report path; the rule is recorded in AGENTS.md and the served hub.

## Standing knowledge

### Working style

- Keep changes small, focused and stdlib-only.
- Update docs/loop-state.md when behaviour changes.

### Prompt contract

Goal: <one sentence>
Done when:
- <checkable outcome>
Files: <paths>
Constraints: <limits, or none>

### Rules

- Keep the app stdlib-only and Go 1.22 compatible.
- Keep the Unix socket at mode 0660 and remove stale sockets on start.
- Keep schema.sql additive and idempotent.
- Never copy secrets, cookies or private paths into code, docs or logs.
- Keep the local hub read-only; it must not dispatch work.
- Deploy must never affect other apps.
- End-of-task review replies show the full public review URL only, not the
  local report path.

### Constraints

- Never print or leak a registered filesystem path.

### Current decisions

- The local agent hub is read-only and derived from tracked docs.
- Session cookies are read from the environment or a 0600 file, never from
  arguments; leaderboard errors stay generic and never print cookies, response
  bodies or filesystem paths.
- Leaderboard responses are cached in an owner-only file for 15 minutes.

### Folder map

- AGENTS.md - operating rules
- main.go - Unix socket server, read-only agent hub and leaderboard CLI
- main_test.go - handler, schema and leaderboard tests
- docs/loop-state.md - goal, direction, memory and standing knowledge
- index.txt - served hub memory
- scripts/review.sh - run tests and refresh hub files

### Task → location table

- Add route or handler -> main.go
- Fetch or cache the leaderboard -> main.go (`leaderboard` command)
- Leaderboard cache and error tests -> main_test.go
- Change schema -> schema.sql

## Archive

- Older history lives in archive.txt.
