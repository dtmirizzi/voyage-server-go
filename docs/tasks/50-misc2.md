# Task 50 — misc sweep 2: pets, wedding, storage, BBS, party search, events

**You own:** `server/channel/misc2.go` (new) + ONE dispatch hunk. Port:
- Pets: PET_AUTO_POT, PET_LOOT (+ the pet movement/food bits if unported)
- Wedding: WEDDING_ACTION, WEDDING_TALK_MORE (core state machine)
- STORAGE (NPC storage — the DB table 010 + the bridge's StorageHandle if
  landed; wire the handler), DUEY_ACTION (parcel mail core)
- BBS_OPERATION (328 — guild BBS core: list/read/write)
- PARTY_SEARCH_START, PARTY_SEARCH_UPDATE
- OWL_ACTION, OWL_WARP (item owl search core)
- ADMIN_SHOP, MAKER_SKILL (maker crafting core), CASHSHOP_SURPRISE,
  FIELD_DAMAGE_MOB, COCONUT, SNOWBALL (event minigames — core states only)
Java: the named handlers. Tests per family, throwaway DB rows. Update the
coverage count. Commit as `channel: misc sweep 2`.
