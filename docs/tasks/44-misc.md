# Task 44 — the long tail: remaining small handlers

**You own:** `server/channel/misc.go` (new) + ONE dispatch hunk. Port every
small handler not owned by other current tasks (check /tmp/missing_handlers.json
and avoid inventory/buffs/social/economy families):
FACE_EXPRESSION, ARAN_COMBO, SKILL_MACRO (macros), KEYMAP_CHANGE, USE_SOLO%
(char info requests: CHAR_INFO_REQUEST covered? check), REPORT,
NEW_YEAR_CARD_REQUEST (158), MONSTER_CARNIVAL (187 — core state machine only),
ADMIN_COMMAND (186: the @command bridge to the landed chat/ commands — wire
CommandsExecutor-style dispatch), MOB_DAMAGE_MOB + MOB_DAMAGE_MOB_FRIENDLY
(mob-vs-mob: port the simple apply path), BEHOLDER, SUMMON_ATTACK (146 —
mechanic summons basic), DUEY/parcel if small, and every tiny handler
(1-50 LOC ones) from the missing list — sweep them ALL.
Tests per family. Update the coverage count in the commit message.
