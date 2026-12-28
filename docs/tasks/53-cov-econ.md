# Task 53 — coverage: economy.go (the biggest bucket)

**You own ONE new file: `server/channel/coverage_econ_test.go`.** Do NOT edit
economy.go, other *_test.go files, or any other package. If you find a real
bug, write it up in docs/FINDINGS.md and skip (do not fix production code).

economy.go has 1,204 uncovered statements (the largest gap in the repo). Cover
the branching logic by driving it through the test harness rather than by
testing private helpers directly:
- Use the existing harness: `setupEconServer`, `loginEconPlayer`, `newDuo`,
  `memEconomyStore`, `testServer` (see economy_test.go, fake_test.go). Read them
  first.
- Target the uncovered areas shown by `go tool cover -func=coverage.out`:
  MTS operations (browse/list/buy/sell/cart), cash-shop buy/gift paths,
  player-interaction shop states, hired-merchant lifecycle, error branches.
- Prefer table-driven cases asserting exact packet bytes (the repo's style:
  see how economy_test.go asserts with `pkt(...)`).

Goal: raise economy.go coverage toward 90%+. Report the before/after number in
the commit message (`go tool cover -func=coverage.out | grep economy.go | tail -1`).
Commit as `test: economy coverage`.
