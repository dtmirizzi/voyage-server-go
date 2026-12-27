# Task 43 — social systems: party, guild, alliance, buddy, messenger, family

**You own:** `server/channel/social.go` (new) + ONE dispatch hunk. Port:
- PARTY_OPERATION (127): create/invite/accept/leave/expel + party buffs (core: the party list packet)
- GUILD_OPERATION (290): create/join/rank change/emblem BBs-lite — the guild packets + DB (guilds table exists)
- ALLIANCE_OPERATION (230): the alliance superset of guild ops
- BUDDYLIST_MODIFY (216): add/accept/remove — buddies table
- MESSENGER (135): the friend-group chat rooms
- ACCEPT_FAMILY/USE_FAMILY/SEPARATE_FAMILY (+ DENY_*) — the family system core
Java refs: handlers + net/server/guild/, net/server/world/ (party state lives
in World), the DB tables (007-guild, 017-family). Port the state machines at
their Java fidelity for: create/join/leave/list packets for each system.
Tests per system with two fake sessions. Update the coverage count.
