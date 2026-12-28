# Task 61 — server-level benchmark: login + channel throughput

**You own:** `loadgen/bench_test.go` (new) + a short section appended to
`docs/BENCHMARK.md`. No other edits.

Using the existing `loadgen` package (which already has a generator + in-process
stack), add `testing.B` benchmarks:
- BenchmarkLoginFlow: full login→charlist for one synthetic client.
- BenchmarkMovePacket: send N move packets to one in-process channel session.
- BenchmarkConcurrentPlayers: run the generator with k=8, 32, 100 clients and
  report ops/sec (use sub-benchmarks `b.Run(fmt.Sprintf("clients=%d", k), ...)`).

Guarantee determinism (seeded) and no DB dependency (use the in-process stack).
Append a "Go microbenchmarks (this repo)" section to docs/BENCHMARK.md with the
numbers you measure on this machine and the exact command to reproduce.
Commit as `bench: server-level throughput benchmarks`.
