# Race Day Playbook

How to take a new Advent of Code day from unlock to two accepted answers with
the least wasted time. The critical path is:

1. Part One solver
2. submit Part One
3. read Part Two
4. Part Two solver
5. submit Part Two

Tests, explain pages, docs and review come after the submissions. Do not let
them block the race.

## Before unlock

- Run `./scripts/test.sh` and confirm it prints `PASS`; fix any drift before
  the day starts.
- Confirm the session cookie works with `./aoc day <previous-day>` and that
  `OPENCODE` or an OpenCode session id is set.
- Know how you will read the deployed socket for review. If the owner is not
  in the `www-data` group, review can wait for the owner or run with a
  non-existent `APP_SOCKET` to skip the deployed-socket gate.
- Keep a scratch area such as `/tmp/opencode` for quick Python checks.
- Skim the previous solver for the local style: pure `solveDayN(text)` plus a
  small summary function, parser errors with generic messages, and tests using
  a small example.

## At unlock

Fetch the puzzle and input in parallel:

```sh
./aoc day N --refresh
./aoc input N --refresh
```

Read the puzzle and write the Part One algorithm in Python first. Verify it on
the example before touching Go. This is usually faster than a compile/edit
loop and catches index and off-by-one mistakes early.

Then:

1. Add day `N` to `dayHasSolver` and the `solve`/`solveDayAnswers` switch paths.
2. Update the usage strings and submit/race day range.
3. Implement only Part One.
4. Verify with:

```sh
go build -o aoc .
./aoc input N --solve
```

5. Submit immediately:

```sh
./aoc race N
```

Part One is recorded as `done` and the owner-only race state is saved. If the
submission fails, the state is not marked complete, so a rerun is safe.

## Reading Part Two

The day page is cached for one hour, so the cached page may still contain only
Part One. Refresh it after Part One is accepted:

```sh
./aoc day N --refresh
```

Read Part Two. If it adds more input, fetch that too:

```sh
./aoc input N --refresh
```

Reuse the parser where possible. Implement Part Two, verify with
`./aoc input N --solve`, then submit the next part:

```sh
./aoc race N
```

Because Part One is complete, this run targets Part Two only.

## What to do after both submissions

Only now spend time on the slower work:

- Add focused tests: the puzzle example, one invalid-input case, the summary,
  and `solveDayAnswers` levels.
- Add the explain-page story, problem, approach and one or two Python examples
  if the day should have a page.
- Update `AGENTS.md`, `docs/loop-state.md` and the generated hub files once.
- Run `./scripts/test.sh`, commit with `./scripts/commit.sh`, then review.

Use targeted tests while iterating:

```sh
go test -run 'DayN|Day N' ./...
```

Run the full suite once before the commit.

## Time savers

- Derive the algorithm in Python and prove it on the example first.
- Keep the solver pure: text in, values out. No network, files or globals.
- Reuse prior-day building blocks: line parsing, integer maps, BFS/DFS,
  modular arithmetic, grid helpers.
- For enormous positions or strings, look for a closed form or a backwards
  walk before allocating anything. Day 8 Part Two needed exactly this.
- Submit Part One as soon as it compiles and matches the example. Do not wait
  for tests, explain content or docs.
- Do not generate an explain page on the critical path. It can wait until both
  answers are accepted, or be skipped for the day.
- While one part is being submitted, keep the next algorithm sketch ready.
- After submissions, batch documentation edits instead of committing each one.
- Run the full test suite and review once, not after every small edit.

## Common pitfalls

- Stale day cache: Part Two is missing until `aoc day N --refresh`.
- Stale input cache: Part Two may add fields; use `aoc input N --refresh`.
- Race state: Part One is only marked complete after a correct submission.
- Answer formatting matters: keep the exact string or integer form the solver
  prints; do not add separators or labels.
- Review needs read access to the deployed socket. If the owner lacks it, the
  local review can use a non-existent `APP_SOCKET`; the owner can run the real
  deploy review later.
- The served hub index must stay under 25 KB. Add short memory lines rather
  than pasting long logs.
- Keep secrets, cookies, response bodies and filesystem paths out of code,
  docs and terminal output.

## Fast checklist

```text
[ ] tests pass before unlock
[ ] fetch day and input with --refresh
[ ] prove Part One in Python on the example
[ ] register day N, implement Part One
[ ] build, input N --solve, race N -> Part One correct
[ ] day N --refresh to read Part Two
[ ] implement Part Two, input N --solve, race N -> Part Two correct
[ ] add focused tests
[ ] add explain content (optional, after submissions)
[ ] update AGENTS, loop-state and hub
[ ] ./scripts/test.sh -> PASS
[ ] commit and review
```

## Copyable agent prompt

```text
Goal: Submit both parts of Advent of Code 2026 day N as fast as possible.
Done when:
- `./aoc input N --solve` matches the puzzle example for both parts.
- `./aoc race N` reports Part One correct, then Part Two correct.
- `./scripts/test.sh` prints PASS and docs/review are updated afterwards.
Files: main.go, main_test.go, AGENTS.md, docs/loop-state.md, docs/race-playbook.md
Constraints: stdlib-only Go 1.22, no secrets or paths in output, submit before tests and docs.
```

## Day 11 lessons

- Part One was a direct interpreter run: parse the two accumulator forms and
  execute them from item number 2026 in one pass.
- Part Two inverted the program. Each instruction is either skipped (value
  unchanged) or applied (value inverted), so walking backwards doubles the
  candidate set. Keeping it as merged integer intervals instead of single
  values avoided exponential blow-up: each step only needs intersections with
  one guard half-line and one affine shift.
- The interval union matched all 40 listed example locations exactly before the
  Go port. The real input produced about 115k intervals and a 15-digit count,
  which fits comfortably in int64 and runs in well under a second.
- Both parts were accepted on their race runs; the day page had to be refreshed
  after Part One to reveal the reverse direction.

## Day 10 lessons

- Part One was a per-region minimum-cost assignment: breadth-first distance
  from every robot to every shelter, then the Hungarian algorithm. In the
  puzzle input each robot could reach exactly one shelter, so the assignment
  was forced, but the general solver stays correct and cheap.
- Part Two switched to broadcast mode, where one direction moves every robot
  and a blocked robot stays put. Each robot became a small deterministic
  automaton over its own corridor; because the corridors never overlap, the
  joint position is enough state.
- A* over the joint state with the slowest robot's remaining distance as the
  heuristic solved every region in well under a second. The Python prototype
  matched all three example totals (21, 16 and 34) before the Go port.
- Both parts were accepted on their first race run; the day page had to be
  refreshed after Part One to reveal broadcast mode.

## Day 9 lessons

- Part One was pure edge consistency: each trace joins two neighbors, so a
  direction is impossible when the facing tile cannot join back.
- Part Two added the single-loop rule. Local consistency still left thousands
  of choices, so a plain max-flow 2-factor was not enough; branching on the
  most constrained cell and rejecting any forced cycle that did not cover the
  whole board found the unique loop quickly.
- The Python prototype proved both examples first. The Go version then ran the
  140x140 input in about eight seconds, fast enough for the race submission.
- The puzzle page was refreshed once after Part One, and the rerun reused the
  saved race state to submit Part Two only.

## Day 8 lessons

- Part One was a direct seed extension; Part Two added 100000000000000 to the
  start, so the string could never be built. The fix was to find the smallest
  extension step containing each position and map it back to the mirrored
  source index.
- The large-offset path was checked against a naive extension on a smaller
  prefix and against the puzzle example before submitting.
- The day page had to be refreshed after Part One to reveal Part Two.
- The second `race` run reused the saved Part One state and submitted only
  Part Two.
- Post-submission work (tests, explain content, docs, review) was the slow
  part, not the submissions. Keep it off the critical path.
