# Task 59 — CI coverage floor (product packages only)

**You own the Makefile `cover-floor` target + `scripts/coverfloor.sh`.** No Go
package edits.

Add a coverage floor that counts PRODUCT code only — excluding the test/wiring
packages (`cmd/`, `testclient/`, `loadgen/`, `parity/`, `script/corpus.go`) —
and fails under a threshold. Pin the threshold at the current product coverage
(81.7%) so it can only ratchet up; document how to raise it.

- `scripts/coverfloor.sh`: run `go test -coverprofile`, compute product-only
  coverage with an awk/python filter matching the exclusion list, print
  `product coverage: NN.N% (floor: FF%)`, exit 1 if below.
- Makefile: `cover-floor: ## fail if product coverage drops below the floor`
- `.github/workflows/ci.yml`: add the `cover-floor` step after tests.
Commit as `quality: product-coverage floor in CI`.
