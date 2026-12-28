# Task 63 — coverage second pass (per-area)

**RULES (important — a previous wave lost work to a careless `git add`):**
- `git add <the exact file(s) you created/changed>` — NEVER `git add -A` or `git add .`.
- Before committing, run `git status` and confirm ONLY your files are staged.
- Create ONE new test file with the name assigned to your area (below); if you must
  touch an existing test file, say so in the commit.
- Do not edit production code. Real bugs → docs/FINDINGS.md.

**How to find work:** `go test -count=1 -coverprofile=c.out ./<pkg>/ && go tool cover -func=c.out | awk '$3+0 < 60'`
shows the least-covered functions. Drive them through the existing harnesses
(`setupEconServer`, `newDuo`, `testServer`, `fakeStore`, `newMobMap`) rather than
calling private helpers directly. Assert exact packet bytes (repo style).

**Goal for every area: raise its file(s) toward 85%+.**

| Area | Target file(s) | New test file |
|---|---|---|
| A | `economy.go` (MTS, cash shop, player interaction deep branches) | `server/channel/coverage_econ2_test.go` |
| B | `social.go` (party/guild/alliance/buddy/messenger deeper) | `server/channel/coverage_social2_test.go` |
| C | `misc2.go`, `transfers.go` | `server/channel/coverage_misc2_test.go` |
| D | `store.go`, `wz/reader.go`, `data/node.go` | `server/channel/coverage_store_test.go` + `wz/coverage2_test.go` + `data/coverage_test.go` |
| E | `attack.go`, `inventory.go`, `skills.go`, `cashitem.go`, `drops.go`, `chathandler.go`, `questrules.go` | `server/channel/coverage_gameplay_test.go` |
| F | `invariants/monitor.go`, `script/storage.go` | `invariants/monitor_more_test.go` + `script/storage_test.go` |

Commit as `test: coverage pass 2 (<area>)`. Report the before/after % in the message.
