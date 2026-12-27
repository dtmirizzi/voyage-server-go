# Task 47 — buffs (re-dispatch: task 40 was displaced) + fix F-7

**You own:** `server/channel/skills.go` (new) + ONE dispatch hunk + the
enterworld.go NPC-order fix for F-7.

1. **F-7 (docs/FINDINGS.md, found by the golden diff):** move showNPCs into
   the enterMap packet sequence before FORCED_STAT_RESET, pair each SPAWN_NPC
   with SPAWN_NPC_REQUEST_CONTROLLER (controller assignment), and support
   Recv_NPC_ACTION minimally. Golden test ereve_shinsoo must then match.
2. **Buffs:** SPECIAL_MOVE (SpecialMoveHandler 166 — mp cost, cooldown,
   buff application), CANCEL_BUFF, CANCEL_ITEM_EFFECT (potion-effect cancel).
   The buff engine: stat-boost skills of beginner + 1st-job (attack boost,
   haste, iron body, magic guard), buff expiry via the session goroutine,
   stat re-sync packets, skill cooldown packets + the cooldowns DB table.
   Cite Java: SpecialMoveHandler, BuffStat, Character buff methods,
   PacketCreator giveBuff/updatePlayerStats shapes.
   Tests: cast haste → exact stat packets → expiry re-sync; cooldown
   blocks; golden-test coverage of a buff cast if drivable.
3. Update coverage count + mark F-7 fixed in FINDINGS.md.
Commit as `channel: buffs + F-7 fix`.
