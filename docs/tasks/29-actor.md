# Task 29 — the F-5 actor restructure (the rewrite's core promise)

**You own:** `server/channel/` (the whole package — other agents are NOT editing
it now; the stress-test agent adds only `loadgen/stress_test.go`).

Fix every F-5 violation (docs/FINDINGS.md + the full table in QUALITY.md Pass 3):
cross-goroutine Player mutations, unguarded GMLevel read, torn reads, the
split chat state. Direction: **player ownership** — each Player's mutable state
is touched by exactly one goroutine (its session's), everything else goes
through the session/player's inbox (the existing per-session packet channel or
a dedicated actor channel). Specifics:

1. `tellBuddies` / `wornEquips` become messages TO the owning session, applied
   in its loop (or snapshot-based: read a copy taken by the owner).
2. `GMLevel` read + `/find` torn reads: either route through the owner or make
   the read fields immutable-after-enter (set once under lock, then read-only) —
   pick per field, document the choice in a comment.
3. Chat state: fold `hidden`/`chalkboard` back into Player if the owner pattern
   makes the extra mutexes unnecessary; otherwise leave but document why.
4. `save.go`'s shallow-copy under Server.mu: with ownership, saves take a
   consistent snapshot from the owner (send a "snapshot" message that returns
   the serialized row) — removes the fragility.
5. Rules: behavior must not change (all existing tests stay green, e2e included);
   `-race` clean; the stress test (loadgen/stress_test.go, may land while you
   work) must pass; update the QUALITY.md Pass 3 table rows to "resolved" for
   each violation with your commit hash.

Commit as `channel: actor restructure (F-5)` — cite Java for any behavior you
had to preserve.
