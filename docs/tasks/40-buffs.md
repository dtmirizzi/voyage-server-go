# Task 40 — buffs & skills: SPECIAL_MOVE and the buff engine

**You own:** `server/channel/skills.go` (new) + ONE dispatch hunk. Port:

- SPECIAL_MOVE (SpecialMoveHandler 166): skill cast validation (mp cost,
  cooldown), buff application, monster debuffs (poison etc. core only)
- FACE_EXPRESSION, ARAN_COMBO if trivial
- Java refs: SpecialMoveHandler, client/BuffStat.java, the stat-buff
  engine in Character.java (getBuffEffects/silence/etc. — port the
  v83 subset: attack boosts, haste, iron body, magic guard family),
  tools/packets/... giveBuff packet shapes in PacketCreator.
- Cooldowns: skills table cooldown persistence + cooldown packet.
- Buff expiry: timers clearing buffs + stat re-sync (the actor model's
  session goroutine owns timers — a time.AfterFunc sending a message).
Scope the buff engine to the stat-boost skills a beginner/1st-job
character uses (the user's Noblesse + early jobs); deep 3rd/4th job
buff interactions can be follow-ups IF parity-tested for the core set.
Tests: cast haste → stats change with exact packet bytes → expiry
re-syncs; cooldown blocks recast; mp deducted.
