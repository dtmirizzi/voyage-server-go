# Task 64 — coverage pass 3 + golden/PQ expansion

RULES: `git add <exact file>` only (never `-A`). `git status` before committing.
One new test file per area. Never edit production code; bugs → docs/FINDINGS.md.
Use `go tool cover -func` to find the least-covered functions and drive them.

| Area | Target | New file |
|---|---|---|
| A | `economy.go` (752 uncov: MTS, cash shop, player interaction, merchant error branches) | `server/channel/coverage_econ3_test.go` |
| B | `misc2.go` (250) + `social.go` (247) deep branches | `server/channel/coverage_misc3_test.go` |
| C | `store.go` (111) + `transfers.go` (68) + `cashitem.go` (70) | `server/channel/coverage_store2_test.go` |
| D | `attack.go` (84) + `skills.go` (74) + `inventory.go` (75) + `drops.go` (53) + `questrules.go` (43) | `server/channel/coverage_gameplay2_test.go` |

Commit as `test: coverage pass 3 (<area>)` with before/after % in the message.
