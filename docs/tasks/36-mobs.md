# Task 36 — mobs: spawn, control, move, respawn

**You own:** `server/channel/mobs.go` (new) + mob hooks in the enter-world/warp
placement path + dispatch cases. The quest agent works in questaction.go —
stay out of it. Another agent may edit session.go dispatch — ADD your cases in
one hunk, rebase if needed.

**User-visible bug:** no monsters appear on any map.

**Java reference:**
- `server/maps/MapleMap.java` — mob spawn points from life data, the respawn
  task (mobtime), controller reassignment (getMobController/updateMobObservers)
- `server/life/Monster.java` (2245 lines — port the STATE and spawn-shape
  subset: id, stats from Mob.wz via the data provider, position/fh/stance,
  hp/maxhp, controller link, aggro)
- `tools/PacketCreator.java` spawnMonster/controlMonster (line ~1396:
  spawnMonsterInternal with the newSpawn + control + aggro flags — port the
  byte layout EXACTLY)
- `net/server/channel/handlers/MoveLifeHandler.java` (189 lines — mob movement
  relay + the hp-changed/life-update flows)
- `net/server/channel/handlers/MobDamageMobHandler.java` — SKIP (damage later)

**Scope (visible, moving, respawning mobs — no combat yet):**
1. `mobs.go`: the mob entity (stats read from Mob.wz JSON via the data
   provider: hp, level — the fields the spawn packet needs) + map mob list
   built from gamemap life data (type "m") + per-spawnpoint respawn state.
2. On enter world + after a warp (the object-placement path where NPCs are
   sent): send spawnMonster for every live mob; assign a CONTROLLER (the
   Java's rule: the player who entered, if no other controller — read
   updateMobController) and send them controlMonster instead.
3. Controller reassignment on player leave/warp (the Java's logic).
4. Recv MOB_MOVE (MoveLifeHandler): parse the mob movement command list
   (same movement format as players — reuse movement.Parse with the mob
   variant), update mob state, broadcast to the map's other sessions, plus
   the "life update" end-of-move bytes the Java sends.
5. Respawn: a per-map ticker (or lazy check on the placement path — follow the
   Java's timing model: mobtime seconds, permanent-vs-temp spawn flags) that
   respawns dead/missing mobs and broadcasts the spawn. Kills don't exist
   yet, so respawn mainly covers restarts — still port the mechanism.
6. Tests: enter a real map with mobs from the assets (e.g. 130030002 has no
   mobs — use 100000000 Henesys outskirts... find one via the life data:
   pick a Maple Island map with snails, e.g. map 000000000 neighbors);
   assert spawn packets are sent to the entrant, controlMonster to the
   controller, a MOB_MOVE from one session relays to the other with the
   Java byte shape.
7. Live verify: rebuild, restart voyaged, note in the commit what the browser
   shows (mobs visible and moving = done; document any client quirk).

Commit as `channel: mobs spawn, control, move, respawn`.
