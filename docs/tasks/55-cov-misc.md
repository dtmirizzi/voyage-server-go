# Task 55 — coverage: misc2.go + transfers.go

**You own ONE new file: `server/channel/coverage_misc_test.go`.** No other edits.

Two gaps:
1. `misc2.go` — 381 uncovered (pets, wedding, storage, BBS, owls, maker,
   party search, event minigames). Drive through the harness with fake stores.
2. `transfers.go` — **0% covered, 154 statements** (NAME_TRANSFER,
   WORLD_TRANSFER, CHECK_CHAR_NAME already tested elsewhere, REMOTE_STORE).
   Test every branch: the config-off path, level<10, bad birthday, pending
   request, cooldown, and the success packet bytes. Use `fakeStore` (add the
   transfer history stubs it needs IF absent — it already has them).
Assert exact packet bytes. Commit as `test: misc2 + transfers coverage`.
