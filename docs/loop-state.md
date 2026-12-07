# Loop state

## Roles

- Human owner: operator
- Agent: coding agent

## Active

- Status: idle
- Last task: none (done)

## Goal

Run aoc as a standalone Go HTTP app on a Unix socket behind Nginx at
aoc.sondoha.com, with an embedded schema.sql, a GET /healthz endpoint and a
read-only local agent hub.

## Direction

- Open items: None.

## Recent memory

- Scaffolded by gbase create.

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

### Constraints

- Never print or leak a registered filesystem path.

### Current decisions

- The local agent hub is read-only and derived from tracked docs.

### Folder map

- AGENTS.md - operating rules
- main.go - Unix socket server and read-only agent hub
- docs/loop-state.md - goal, direction, memory and standing knowledge
- index.txt - served hub memory
- scripts/review.sh - run tests and refresh hub files

### Task → location table

- Add route or handler -> main.go
- Change schema -> schema.sql

## Archive

- Older history lives in archive.txt.
