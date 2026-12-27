# Task 52 — the last gaps to 100%

**You own:** script bridge + small additions. Close:

1. **F-8 tail (docs/FINDINGS.md):** implement `script.ItemUser` — the channel
   player's `cm.useItem(id)` path (used by scripts/npc/1101001.js for the
   Cygnus Knight 3rd-job branch, id 2022458). Wire player.useItem to the landed
   inventory item-use logic (server/channel/inventory.go) via an interface the
   script package defines. Mark F-8 fully fixed; re-run the golden diff
   ereve_shinsoo.
2. **Corpus api gaps (parity/script_corpus_report.json, 9 scripts):**
   `getExpedition` (7 scripts — the ExpeditionType concept: scope a minimal
   shim reading ExpeditionType data, the scripts mostly branch on the type),
   `lookupPartyDojo` (1), `spawnNpc` (1). Port the Java method shapes
   (NPCConversationManager / AbstractPlayerInteraction); re-run the corpus;
   api_gap must reach 0 (script_bug entries are the original corpus's own
   bugs — leave them, they are documented).
Commit as `script: final API gaps (useItem, expedition, dojo, spawnNpc)`.
