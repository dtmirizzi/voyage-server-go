# Task 46 — script bridge: close the corpus-reported API gaps

**You own:** `script/interaction.go`, `script/manager.go`, `script/bind.go`
edits (the bridge — no one else is in script/) + at most tiny hooks in
server/channel via interfaces you define in script/.

Source of truth: parity/script_corpus_report.json — 361 scripts fail on
missing cm/qm/pi APIs. Close them in priority order (count × user reach):
1. getMap (59): a MapHandle for scripts (map id, name, player count,
   the portal/warp calls scripts use: getMap().spawnMonster? check the
   Java NPCConversationManager.getMap and MapleMap's script-facing
   surface; implement the SAFE subset: id/name/playerCount/returning
   players, warp/getInstanceID passthroughs).
2. getStorage (25): the NPC storage (deposit/withdraw meso+items,
   storage DB table 010) — a StorageHandle with the Java semantics.
3. setCS (15), sendImage (8), isEventLeader (7), getClient (6),
   getEventInstance (102 — needs the EventInstanceManager concept:
   scope a minimal EIM: event name, timer, map set — scripts mostly
   call getEventInstance().<map/player ops>; port those op shapes
   against stub event state until the event system task exists).
4. Whatever else the report lists — aim: corpus api_gap → 0.
For each API: port the Java behavior (cite NPCConversationManager /
AbstractPlayerInteraction lines), fixture tests, and re-run the corpus
harness — the report count must drop; commit per API group.
