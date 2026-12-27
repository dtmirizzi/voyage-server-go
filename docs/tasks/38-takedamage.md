# Task 38 — mob→player damage: TAKE_DAMAGE + HP sync + death

**You own:** `server/channel/takedamage.go` (new) + the TAKE_DAMAGE (0x30)
dispatch case. Another agent handles the attack opcodes — leave them.

**User-visible bug:** mobs touching the player deal no damage.

**Java reference:**
- `net/server/channel/handlers/TakeDamageHandler.java` (295 lines): mob touch
  damage (from the client packet — v83 computes it client-side), mob skill
  damage, knockback, the elemental/reflect branches
- `client/Character.java`: HP application, the death path (hp 0 → death packet,
  revive-at-return map, hp/mp restore on revive)
- `tools/PacketCreator.java`: updatePlayerStats (the stat update packet the
  client needs to render HP), showHpHealed? (skip), the death packet
  (Character death → SEND_DEATH? find via Java: MapleMap.broadcastMessage +
  the private death packet to the dying player)

**Scope:**
1. `takedamage.go`: parse TAKE_DAMAGE (damage source: mob touch 0xff byte?
  read the Java layout: from, damage, mob skill id/level for skill damage),
  apply to the player's HP (clamped, matching Java), send updatePlayerStats
  with the new HP (the stat update packet shape from PacketCreator
  enableStats/updatePlayerStats — port the exact byte layout).
2. Player death at hp 0: the Java death flow — send the death packet, move
  the player to the return map (gamemap portal data / spawnpoint), restore
  hp/mp per the Java revive rules (50% hp?), broadcast.
3. Buff-state hooks the Java applies (diseases etc.): log-only stubs.
4. Tests: fake session — take-damage fixtures reduce HP with the exact stat
  packet bytes; death at hp 0 relocates and revives; race-clean.
5. Live verify: rebuild + restart, browser test on goserver; note in commit.
Commit as `channel: take damage, hp sync, death/revive`.
