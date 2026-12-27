# Task 32 — stress test for the F-5 restructure validation

**You own:** `loadgen/stress_test.go` (new file ONLY in loadgen/).

10-25 concurrent clients on ONE map, each: enter world, then 30 iterations of
{move, chat} with jittered think-time (10-100ms), then logout. Assert: zero
errors, `-race` clean, all sessions closed, no goroutine leak. Guard with
testing.Short() skip. This test is the acceptance gate for task 29's actor
restructure (the restructure agent runs it while working).
Commit as `loadgen: stress test`.
