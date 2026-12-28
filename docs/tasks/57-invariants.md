# Task 57 — the invariance harness (property-based + temporal invariants)

**You own a NEW package `invariants/` + add `pgregory.net/rapid` ONLY to go.mod
(your first commit).** Do not edit other packages (report bugs in FINDINGS.md).

Build the invariance layer for the Go server. Three parts:

1. **Property-based (rapid)** `invariants/props_test.go`:
   - movement: random command streams -> Encode -> Parse -> equal (for all kinds)
   - net/packet: random writes -> read -> equal, incl. odd lengths/negatives
   - character exp: random gains -> level/exp never decrease, exp within band
   - inventory: random add/remove sequences -> slot counts never exceed limits,
     item quantity never negative
   - wz: random node tree -> Write -> Read -> equal
   Write these as rapid property tests with good generators.

2. **Temporal invariant monitor** `invariants/monitor.go`:
   `always(cond)` / `eventually(cond).within(d)` in the spirit of Bombadil.
   A monitor subscribes to the in-process server's packet stream (use the
   testclient/`testServer` harness) and asserts invariants over the event
   sequence. Ship these invariant checks, each a test:
   - `hp ∈ [0, maxHP]` always, for every stat packet
   - `meso >= 0` always
   - a mob has at most one controller at a time
   - a character is on exactly one map
   - eventually: after a clean disconnect, the character row is persisted
   Document the API so new invariants are easy to add.

3. **Wire into CI**: a Makefile target `invariants` running the package.

Cite the invariant's intent in comments. Commit as `invariants: property + temporal harness`.
