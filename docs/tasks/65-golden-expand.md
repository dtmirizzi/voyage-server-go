# Task 65 — golden differential: expand the scenario set

**You own:** `parity/golden_diff_test.go` (add scenarios) — no other edits except
`docs/FINDINGS.md` for any divergence you find.

The harness (`parity/golden_diff_test.go`) already runs scripted sessions against the
LIVE Java server (8484/7575) and Go and byte-diffs them, masking volatile fields. Add
these scenarios (each a `t.Run` + a scripted flow), using throwaway accounts only:

1. `party_lifecycle` — create a party, invite, the second client accepts, both list the
   party, leave/disband (party opcodes).
2. `shop_buy_sell` — open an NPC shop, buy an item, sell an item (NPC_SHOP).
3. `storage_deposit` — deposit an item + meso into storage, withdraw (STORAGE).
4. `quest_complete` — talk to the Cygnus/Kizan NPC, advance the quest dialog to
   completion (reuse the existing npc_talk scenario's clients).

For each: if a divergence is real, file it in docs/FINDINGS.md; if it is live-state or
timing, add the masking like F-9 did. `go test ./parity/` must pass.
Commit as `parity: golden scenarios (party, shop, storage, quest)`.
