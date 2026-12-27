# Task 23 — review wave 3 + concurrency audit

Same rigor as Pass 1/2 (`docs/QUALITY.md`): review wave-3 commits
(gamemap, movement, chat, channel server, wzsrc) — spot-check 3 functions
per package against Java, run the full toolchain, check race-safety.

ADDITIONALLY — the concurrency audit (this is the rewrite's core promise):

1. Map every shared-state surface in `server/channel/`: the players map,
   per-player state mutated by handlers, the broadcast path, session teardown.
   For each: which goroutines touch it, what guards it, what the invariant is.
2. Run `go test -race` with the new e2e test (when task 21 lands) and with a
   stress variant: 10 concurrent sessions moving+chatting on one map (write
   the stress test in `server/channel/` tests or as a quality-owned test file
   `quality/stress_test.go` — package `quality`).
3. Check the actor-model direction: does any handler mutate a Player from
   multiple goroutines? Document each violation in `docs/FINDINGS.md` with
   the reproduction; propose the fix pattern (channel-ownership or mutex)
   per finding.
4. Record everything as Pass 3 in `docs/QUALITY.md`.

Commit as `quality: wave 3 review + concurrency audit`.
