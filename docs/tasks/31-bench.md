# Task 31 — benchmark report + findings restore

**You own:** `docs/BENCHMARK.md` (new). (FINDINGS.md restore already done.)

1. Run the loadgen (built in `loadgen/`) with several client counts (10, 50, 100)
   against the in-process Go stack; record p50/p95/p99 login+move+chat latency,
   ops/s, RSS (measure the test binary's own RSS is NOT representative — instead
   run `bin/loadgen` as a process and sample its RSS via `ps`, or boot
   `bin/voyaged -all` and load against the dialed address — the dialed mode is
   the honest one: report BOTH numbers).
2. Write `docs/BENCHMARK.md`: methodology, the numbers, hardware (this Mac),
   the known caveats (in-process vs dialed, think-time), and the plan for the
   Java side-by-side (channel migration against Java is not yet supported by
   the testclient — a login-only Java comparison is possible via loadgen with
   target addr 8484; run it ONLY if it uses throwaway accounts cleanly named
   `bench###` and you document the account rows it leaves in the live DB +
   the exact SQL to delete them; otherwise mark it "not run — pollutes live DB").
3. Commit as `docs: benchmark report`.
