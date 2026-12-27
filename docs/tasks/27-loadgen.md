# Task 27 — loadgen: the synthetic load generator

**You own:** `loadgen/` (new package). Do not touch other packages.

**Reference** (landed): `testclient/` (client + login flow + e2e harness),
`server/login/`, `server/channel/`, the e2e test in `testclient/e2e_test.go`
(how to boot the stack in-process).

## Scope

1. `loadgen/generator.go` — spawn N synthetic clients (goroutines) against an
   in-process Go stack (or a dialed address): each does the e2e flow
   (login → migrate → move ×20 → chat ×5 → logout) with think-time between
   actions (jittered, e.g. 50-500ms).
2. `loadgen/metrics.go` — per-op latency histograms (login, migrate, move,
   chat), p50/p95/p99, throughput (ops/s), error rate. No external deps:
   simple sorted-slice quantiles.
3. `loadgen/report.go` — print a clean text report (and write JSON to a file).
4. `loadgen/loadgen_test.go` — a test that boots the stack, runs 10 clients,
   asserts zero errors and prints the report (test-marked slow: guard with
   `testing.Short()` skip).
5. A CLI: `cmd/loadgen/main.go` — flags: clients N, ramp seconds, target addr
   (default: boot in-process). NOTE: cmd/ is shared — ADD a new file only,
   do not edit existing files in cmd/voyaged/.

Commit as `loadgen: synthetic load generator`.
