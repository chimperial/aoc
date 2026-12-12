# Loop state

## Roles

- Human owner: operator
- Agent: coding agent

## Active

- Status: idle
- Last task: Added aoc solve 12 and raced both parts
- Commit: bbae337 (Day 12 solver and race)

## Goal

Run aoc as a standalone Go HTTP app on a Unix socket behind Nginx at
aoc.sondoha.com, with an embedded schema.sql, a GET /healthz endpoint and a
read-only local agent hub. Also provide stdlib-only `aoc leaderboard`,
`aoc day`, `aoc input`, `aoc solve`, `aoc submit`, `aoc race`, `aoc daily`,
`aoc explain` and `aoc wizard` CLIs that cache the configured Advent of Code
private leaderboard, fetch and summarize a day puzzle, fetch and solve both
parts of a day input, submit both parts only inside OpenCode, fast-track one
day from Part One to Part Two across runs, check for new days from day 8 on a
daily 12:00 timer, generate Vietnamese puzzle summaries and solution
explanations at /day/<day>, and save the session cookie in an owner-only file.

## Direction

- Open items: None.

## Recent memory

- Added `aoc solve 12`: parses each room's recursive template and mundane
  maze, measures the distances between the four center openings, and summarizes
  every recursive room as a four-port block. Every non-center boundary opening
  is a dead end, so only center ports connect macro blocks and the enormous
  expanded map never has to be built. Part One is the accepted
  908905322234438-step front-door-to-receiving-department path; Part Two adds no
  new map question and the delivery form's fixed answer is 0. Tests cover the
  puzzle example (19472200), invalid rooms, the summary and the solver range.
- Added `aoc explain 11`: the page tells the sprawling-warehouse story, explains
  the accumulator language with two instruction forms and optional `if acc < Y`
  or `if acc > Y` guards, walks through five approach steps, and pairs Python
  examples for running the program from item 2026 and for reversing it as a
  union of integer intervals. The page is live at /day/11, the index links it,
  and a test pins the exact Vietnamese copy.
- Added `aoc solve 11`: the logistics software is a small accumulator language
  with `acc = acc + X` and `acc = X - acc`, each optionally guarded by
  `if acc < Y` or `if acc > Y`. Part One runs the program once from item number
  2026. Part Two reverses the program from the target item and keeps the set of
  possible starting locations as a union of integer intervals, because each
  instruction is invertible and the skipped branch keeps its value; the union
  stays exact and cheap (about 115k intervals here). Both race submissions were
  accepted; tests cover the puzzle example (3545 and 40), the exact listed
  location IDs, invalid input, the summary and the solver range.
- Added `aoc solve 10`: regions are split on blank lines, robots and shelters
  are paired by minimum total walking distance (breadth-first distances plus the
  Hungarian algorithm), and the per-region minimums are multiplied for Part One.
  Part Two uses broadcast mode, where one direction moves every robot and a
  blocked robot stays put, so each robot becomes a deterministic automaton over
  its own corridor and A* over the joint position with the slowest robot's
  remaining distance as the heuristic finds the fewest instructions. Both race
  submissions were accepted; tests cover the three-region example (48384 and
  11424), a two-shelter assignment, invalid input, the summary and the solver
  range.
- Generated `aoc explain 7`: the page tells the treasure-map story, explains the
  absolute, relative and halfway location rules, walks through three approach
  steps, and pairs Python examples for a straightforward position table and
  doubled coordinates with plain Vietnamese explanations. The generated page is
  served at /day/7 and the index links it; a test pins the exact copy.
- Added `aoc explain 9`: the page tells the ice-cream-parlor story, explains the
  tile and position-weighted print-time rules, walks through five approach
  steps, and pairs Python examples for corner forcing, print time and closed
  loop validation with plain Vietnamese explanations. The generated page is
  served at /day/9 and the index links it.
- Added `aoc solve 9`: each tile is a two-direction trace, so the solver keeps
  the six possible pairs per cell and removes any pair whose edge a neighbor
  cannot share, treating obstructions and the board edge as blockers. Part One
  sums every forced trace's base print time times its position factor.
- Extended the Day 9 solver with Part Two: the repaired board must be one
  closed loop, so the solver searches the remaining pair choices, rejects any
  forced cycle that does not cover every trace, and sums the fully repaired
  board. Both race submissions were accepted; the focused tests cover the two
  puzzle examples and the larger board, invalid input, the summary and the
  two answer levels.
- Scaffolded by gbase create.
- Added `aoc leaderboard`: reads `AOC_SESSION` or an owner-only session file,
  sends a clear User-Agent, caches the JSON for 15 minutes, prints a ranked
  summary, and exits non-zero on missing or invalid cookies and non-200
  responses without echoing secrets, response bodies or filesystem paths.
- End-of-task review replies now show the full public review URL only, not the
  local report path; the rule is recorded in AGENTS.md and the served hub.
- Added `aoc wizard`: guides the owner through finding and saving the session
  cookie with hidden input, writes it atomically to a 0600 file, and exits
  non-zero on empty or invalid input without echoing the cookie or a path.
- Added `aoc day <n>`: validates whole day numbers 1-25, reads the saved
  session cookie, sends a clear User-Agent, caches the page in an owner-only
  file for one hour, extracts the readable puzzle text and exits non-zero on
  invalid arguments, missing cookies or non-200 responses without echoing
  secrets, response bodies or filesystem paths.
- Added `aoc input <n>` and `aoc solve 1`: validate day numbers 1-25, read the
  saved session cookie, send a clear User-Agent, cache the day input in an
  owner-only file for 24 hours, and solve day 1 by multiplying the three most
  frequent integer IDs with smaller-ID tie-breaking. Errors stay generic and
  never echo secrets, response bodies or filesystem paths.
- Added `aoc day <n> --refresh`: the optional flag bypasses the one-hour puzzle
  cache, refetches the page through the same generic error path, keeps the
  cache owner-only at mode 0600, and extracts every `day-desc` article,
  including Part Two when it is present.
- Extended the Day 1 solver to print Part One (three most frequent IDs) and
  Part Two (three least frequent IDs) with smaller-ID tie-breaking, checked
  products, and a non-zero exit for fewer than three distinct IDs or overflow.
- Added `aoc solve 2`: follows the roygbv waypoint program from red, treating a
  zero step modulo six as a full lap, ignores whitespace, rejects other
  characters, and prints the total distance.
- Extended `aoc solve 2` with Part Two: repeatedly spends the remaining color
  that gives the longest move from the current waypoint, and prints both the
  original and rearranged distances.
- Added `aoc solve 3` Part One: validates a rectangular tree map of `#` and `.`,
  counts every grid-aligned square whose four corners are trees, and prints the
  total.
- Extended `aoc solve 3` with Part Two: treats every pair of trees as a
  potential diagonal, checks the two derived corners, and splits the diagonal
  count in half so rotated squares are counted once.
- Added `aoc submit <n>`: validates 1-25, runs only when `OPENCODE=1` or an
  OpenCode session id is present, reuses the cached puzzle and input, solves
  both parts for days 1-4, posts each level once to the AoC answer endpoint,
  and stops with a non-zero exit on wrong, too-soon, locked or signed-out
  responses without echoing cookies, response bodies or filesystem paths.
- Added `aoc solve 4` Part One: validates barcodes of six colors and `?`, and
  sums the shortest instruction period per line, where known colors sharing a
  residue modulo the period must agree.
- Extended `aoc solve 4` with Part Two: removes the line breaks and finds the
  shortest instruction period for the single giant barcode.
- Extended `aoc submit` to day 4 and classified the "already complete" level
  response as already solved, so a rerun continues to the next part.
- Added `aoc solve 5` Part One: parses bracketed append, multiply, divide,
  replace, octal and backspace buttons, expands three press layers from 0, and
  sums every distinct reachable value once.
- Extended `aoc solve 5` with Part Two: explores the full closure of values up
  to the four-digit screen limit, treating an over-limit press as no change, and
  sums every reachable value.
- Extended `aoc submit` to day 5; both parts submitted correctly.
- Added `aoc solve 6` Part One: parses the undirected wire list, reconstructs
  the square light grid from distances to two adjacent corners, validates that
  every wire joins orthogonal neighbors, and prints the center light's ID.
- Extended `aoc solve 6` with Part Two: searches the eight rotations and
  reflections plus a translation that place lights 1, 2 and 3 at their required
  coordinates, then prints the coordinates of light 2026.
- Extended `aoc submit` to day 6; both parts submitted correctly.
- Recorded the explain page rule: creating a new explained day page requires
  updating the index UI to link it and redeploying the app.
- Added `install/socket_perms.sh`: after a restart it sets the app socket to
  group www-data and mode 0660, uses sudo only for the ownership change, and
  refuses to touch a path that is not a Unix socket.
- Added `install/deploy_service.sh`: builds, restarts aoc.service, applies the
  socket group and mode, and verifies /healthz. `install/deploy.sh` now points
  to it when a service manager already owns the app.
- Added `aoc race <n>`: validates days 1-25, runs only inside OpenCode, reuses
  the cached puzzle and input, and submits only the next part. The first run
  submits Part One, records completion in an owner-only per-day state file and
  prints `done`; later runs for the same day skip Part One and submit Part Two.
  Errors stay generic, so cookies, response bodies and filesystem paths never
  reach the terminal.
- Added `aoc solve 8`: reads the seed, password start and password length,
  extends the seed by copying N letters reversed from position N on each step,
  and prints the requested window. Part Two adds 100000000000000 to the start,
  so the solver finds the smallest step containing each position and walks the
  mirror mapping backwards instead of building the enormous string. Day 8 now
  works with `input --solve`, `submit`, `race` and the explain page.
- Added `docs/race-playbook.md`: the race-day order is Part One solver, submit,
  refresh the puzzle to read Part Two, solve Part Two, submit, then tests,
  explain content, docs and review. It records the `--refresh` cache traps, the
  Python-first algorithm check, the no-blocking-submission rule and a copyable
  agent prompt.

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
- When a new explained day page is created, update the index UI so it links
  that day, then redeploy the app.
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
- The wizard hides cookie input, saves atomically with mode 0600, and prints
  only generic errors, never the cookie or a filesystem path.
- Day pages are cached per day in an owner-only file for one hour and reduced
  to the readable puzzle text from every article section, with `--refresh`
  bypassing the cache.
- Day inputs are cached per day in an owner-only file for 24 hours; the day 1
  solver skips invalid tokens, ranks Part One by highest frequency and Part Two
  by lowest frequency, breaks ties by smaller ID, and fails below three
  distinct IDs or on product overflow.
- The day 2 solver treats the six-color waypoint sequence as repeating, uses a
  full lap for same-color instructions, ignores whitespace and rejects any
  other character. Part Two greedily spends the remaining color that moves
  furthest from the current waypoint.
- The day 3 solver requires a rectangular grid of only `#` and `.`. Part One
  counts squares by row distance, so each counted side length is matched by the
  same column distance. Part Two uses tree pairs as diagonals, derives the other
  two corners, and halves the diagonal count to count every rotated square once.
- The submit CLI is limited to OpenCode, reuses the day puzzle and input
  caches, submits part one before part two, and never retries a wrong or
  rate-limited answer; it treats "already solved" as success so part two can
  still continue, and a stopped run exits non-zero.
- The race CLI is limited to OpenCode and days 1-7, reuses the same puzzle and
  input caches, and reads a per-day owner-only race state file. Without Part One
  completion it submits Part One only, saves completion and prints `done`;
  with completion it submits Part Two only. A failed or stopped submission is
  not marked complete, and state errors stay generic.
- The day 4 solver treats a barcode's instruction period as the smallest k
  where every known color at positions sharing a residue modulo k agrees;
  Part One sums that period per line and Part Two first removes all line
  breaks and solves the single giant barcode.
- The day 5 solver validates every bracketed button, expands one press layer
  at a time without revisiting values, and sums each distinct reachable value.
  Part One stops after three presses; Part Two runs the closure while the
  value stays at or below 9999, where an over-limit press does nothing.
- The day 6 solver treats every instruction line as undirected wires,
  reconstructs positions from distances to two adjacent corners, and requires
  the completed graph to be a square grid with only orthogonal edges. Part Two
  tries all eight square symmetries plus the translation fixed by lights 1, 2
  and 3, and reports light 2026's coordinates.
- The day 7 solver stores coordinates doubled so offsets and half coordinates
  stay exact, builds one linear equation per instruction, and solves the system
  modulo a large prime. A target is only reported when its value is a pivot
  that does not depend on any free variable. Part One asks for SHOVEL and Part
  Two for the location named X.
- The day 8 solver reads the seed, password start and length, then reads each
  requested letter by finding the smallest extension step whose string contains
  that position and mapping it back to the mirrored source index in the earlier
  string. Part One uses the given start; Part Two adds 100000000000000, so the
  solver never materializes the enormous string.
- The day 10 solver joins robots to shelters by minimum total distance with the
  Hungarian algorithm, where a blocked move costs nothing and each broadcast
  instruction moves every robot or leaves it in place. Part Two searches the
  joint position with A* and the slowest robot's remaining distance as an
  admissible heuristic; regions whose robots share a corridor are rejected.
- The day 11 solver parses two accumulator instruction forms with an optional
  `if acc < Y` or `if acc > Y` guard. Part One executes the whole program from
  item number 2026. Part Two walks the program backwards and keeps the set of
  starting values as merged integer intervals: each instruction contributes the
  skipped value (when its guard fails) and the inverted value (when its guard
  holds), so the resulting interval union is the exact list of locations.
- The day 12 solver treats each room as a four-port block between the center
  openings of its four mundane walls. Every non-center boundary opening of every
  template is a dead end, so recursive macro blocks connect only through their
  center ports. The solver composes those four-port distance matrices for the
  eight expansions and then runs one grid search across the top-level template;
  the 19^10-pixel map is never materialized. Part Two has no new map question:
  the receiving department only asks for delivery, and its form's fixed answer
  is 0.
- The day 9 solver pins every printed trace to its two directions and keeps the
  six possible pairs for each damaged trace. Arc consistency removes a pair
  when the facing neighbor cannot share that edge, with obstructions and the
  board edge forcing the edge off; Part One sums the forced shapes' base print
  times times `1 + row + 1000*col`. Part Two searches the remaining choices for
  one closed loop, unions forced edges, and rejects a forced cycle unless it
  already covers every trace.
- The daily timer starts at day 8, treats each day as available from its
  midnight Eastern unlock, advances one day at a time from the owner-only state
  file, and never retries a failed day on the same local date. `--wait` checks
  once at startup and then at 12:00 local time. `--run` launches
  `opencode run "./aoc submit <day>"` with output discarded, so secrets,
  response bodies and filesystem paths stay hidden.
- The explain command validates days 1-25, loads the puzzle through the same
  one-hour cache or fetch path, and writes a self-contained plain-Vietnamese
  page under an owner-only generated directory. The page presents four sections
  (story, problem, approach, concrete code examples) with no introductory
  "Bốn phần..." line and no raw puzzle text, using everyday wording such as
  picking the smaller ID when two IDs appear the same number of times. It uses
  Apple system UI and monospace font stacks with full Vietnamese diacritics
  support, plus readable Python code snippets with plain Vietnamese
  explanations for days 1-9 and a clear fallback for later days. The index
  scans that directory on each request, lists all 25 days, and turns only
  generated days into links. The page stays read-only: no dispatch, no cookie
  or path in the page or errors. Creating a new explained day page includes
  updating the index UI and redeploying the app.
- The day 8 explain page uses the revised Vietnamese copy for the story,
  problem, four backward-mapping steps and both Python snippet explanations
  (`extend` and `letter_at`); a test checks the exact wording and keeps raw
  puzzle text, cookies and paths out.
- The service recreates the socket with its own umask, so the owner runs
  `install/socket_perms.sh` after each restart to set group www-data and mode
  0660. The helper does not restart the app and rejects anything that is not a
  Unix socket.
- When a service manager owns the app, the owner deploys with
  `install/deploy_service.sh`: build, restart aoc.service, set socket group and
  mode, then check /healthz. The background `install/deploy.sh` refuses while
  the service is active.

### Folder map

- AGENTS.md - operating rules
- main.go - Unix socket server, read-only agent hub, leaderboard, day, input, solve, submit, race, daily, explain (four-part plain-Vietnamese pages with Apple system font stacks, Python code examples and no raw puzzle text) and wizard CLIs
- main_test.go - handler, schema, leaderboard, day, input, solver, submit, race, daily, explain and wizard tests
- static/index.html - macOS terminal index listing days with conditional links
- docs/loop-state.md - goal, direction, memory and standing knowledge
- docs/race-playbook.md - fast race-day order, checklist and time savers
- index.txt - served hub memory
- scripts/review.sh - run tests and refresh hub files
- install/socket_perms.sh - set the app socket group and mode 0660 after restart
- install/deploy_service.sh - build, restart the service, fix socket permissions and check health

### Task → location table

- Add route or handler -> main.go
- Fetch or cache the leaderboard -> main.go (`leaderboard` command)
- Fetch or cache a day puzzle, including `--refresh` -> main.go (`day` command)
- Fetch or cache a day input and solve day 1 Parts One/Two, day 2 Parts One/Two,
  day 3 Parts One/Two, day 4 Parts One/Two, day 5 Parts One/Two, day 6 Parts
  One/Two, day 7 Parts One/Two, day 8 Parts One/Two, day 9 Parts One/Two,
  day 10 Parts One/Two, day 11 Parts One/Two or day 12 Parts One/Two ->
  main.go (`input` and `solve` commands)
- Solve and submit both parts, with OpenCode gating -> main.go (`submit` command)
- Fast-track the next part per day, with `done` after Part One and owner-only state -> main.go (`race` command)
- Check day 8+ availability and run the daily 12:00 OpenCode timer -> main.go (`daily` command)
- Generate a four-part plain-Vietnamese story, problem, approach and Python code-example page at /day/<n> with Apple system fonts, no raw puzzle text, and link only generated days -> main.go (`explain` command and `/day/{day}` handler), static/index.html
- Save the session cookie -> main.go (`wizard` command)
- Set the socket group and mode after restart -> install/socket_perms.sh
- Deploy when systemd owns the app -> install/deploy_service.sh
- Leaderboard, day, input, solver, submit, race, daily, explain and wizard tests -> main_test.go
- Race-day order, cache traps and speed checklist -> docs/race-playbook.md
- Change schema -> schema.sql

## Archive

- Older history lives in archive.txt.
