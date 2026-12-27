# Task 37 — player→mob combat: attacks, damage, death, exp

**You own:** `server/channel/attack.go` (new) + dispatch cases for
CLOSE_RANGE_ATTACK (0x2C), RANGED_ATTACK (0x2D), MAGIC_ATTACK (0x2E),
TOUCH_MONSTER_ATTACK (0x2F). Another agent handles TAKE_DAMAGE — leave it.
ADD-only dispatch hunks; rebase if collided.

**User-visible bug:** attacking mobs does nothing (no damage).

**Java reference:**
- `net/server/channel/handlers/AbstractDealDamageHandler.java` (964 lines):
  parseDamage (the attack info: skill, targets, per-target damage list),
  applyAttack (the whole flow), MeleeHandler/RangedAttackHandler/
  MagicDamageHandler subclasses, TouchMonsterDamageHandler
- `server/maps/MapleMap.java`: damage/killMonster (~line 1343), broadcastMessage
- `server/life/Monster.java`: damage taken, hp clamping, the death path
- `tools/PacketCreator.java`: attack (closeRangeAttack/rangedAttack/magicAttack
  broadcast shapes), showMonsterHP (the attacker's HP bar), killMonster,
  giveExp? (exp is applied via Character.gainExp + updatePlayerStats)
- `client/Character.java`: gainExp + levelUp (the level-up broadcast)

**Scope:**
1. `attack.go`: parse the three attack packet families EXACTLY as parseDamage
   does (ranged/magic have extra bullets/targets fields — read the Java for
   the layout; the mob oid + damage pairs; the skill id + level). Validate
   loosely (clamp damage > 0, targets exist) — full cheat validation later.
2. Apply: for each (mobOid, damage): find the mob, apply damage (server-side
   hp clamp as Java does), broadcast the attack animation to the map's other
   sessions, send showMonsterHP to the attacker.
3. Kill: at hp 0 — killMonster(withDrops=false): broadcast the death packet,
   remove the mob, schedule respawn (the landed respawn mechanism), give exp
   to the attacker (character exp table — level up flow: the level-up stat
   packet + broadcast; read Character.levelUp's packet set and port the core:
   stat update + effect broadcast).
4. TOUCH_MONSTER_ATTACK: port the simple path if small, else log-only.
5. Tests: fake sessions — attack packet fixtures (hand-built from the Java
   parse order) killing a spawned mob; exp/level assertion on the character
   state; broadcast assertions. Integration: the e2e or a new channel test
   with the real assets spawning a snail and killing it.
6. Live verify: rebuild + restart voyaged, browser: attack a snail on
   goserver; record in the commit.
Commit as `channel: attacks damage, kill, exp`.
