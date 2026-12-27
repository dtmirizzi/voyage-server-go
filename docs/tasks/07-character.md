# Task 07 — character model: the player aggregate

**You own:** `character/`. Do NOT touch `database/`, `server/`, `cmd/`, `data/`,
`crypto/`, `net/`, or `go.mod` (no new deps — stdlib only).

**Java reference** (read-only, `~/voyage-monorepo/apps/Voyage-Server/src/main/java/`):
- `client/Character.java` (the big aggregate — ~2000 lines) and `client/Stat.java`
- `client/inventory/*` (Inventory, InventoryType, Item, Equip, modifiers)
- `client/Skill.java`, `client/SkillMacro.java`, `client/Job.java`, `client/BuffStat.java`
- DB row shapes: `client/Character.java` loadFromDB / saveToDB (the SQL column mapping)

## Scope — the data model, not the behavior

Port the *state* of a character as Go structs with:

1. `character/character.go` — `Character` struct: identity, stats (str/dex/int/luk,
   hp/mp/max, exp, level, job, fame, meso, ap/sp), appearance (hair/face/skin/gender),
   position (map, spawnpoint), buddy list capacity, guild/party references, the
   misc counters (dojos, PQ points, minigames) exactly matching the `characters`
   table columns. Include `Job` as a typed enum with the v83 job-id constants
   (job ids and branch checks from `client/Job.java` — port `isA`, `getJobStyle` etc.).
2. `character/inventory.go` — `Inventory` (per-type slots, the 24/32 slot logic),
   `Item` (stackables) and `Equip` (the ~25 stat fields: upgradeslots, str..jump,
   locked, vicious, itemlevel, itemexp, ringid). Match the `inventoryitems` +
   `inventoryequipment` column sets.
3. `character/skills.go` — `Skill` (level, masterlevel, expiration), skill macros.
4. `character/rows.go` — row-mapping functions: `ScanCharacterRow` accepting the
   exact column set `SELECT *` on `characters` produces (use `*sql.Row` types via
   an interface so tests don't import database/sql — or do import it, it's stdlib),
   plus the inventory/item/equip scans. Write-side: `UpdateCharacterSQL` builders
   matching saveToDB's column list (string building only — no DB execution here;
   the login agent owns connections).
5. Level/exp math: `character/exp.go` — port `ExpTable` (constants/game/ExpTable.java)
   and stat-calculation basics needed for exp gain (getNeededExp per level; v83 table).

## Testing

- Table tests for Job branch logic (all v83 job transitions).
- Round-trip: struct → row-values → struct for Character/Item/Equip (write a fake
  row provider; the shapes must match the MySQL schema in
  `~/voyage-monorepo/apps/Voyage-Server/src/main/resources/db/tables/002-character.sql`
  and `003-inventory.sql` — read them and assert column coverage in a test).
- ExpTable values spot-checked against Java (level 1, 10, 50, 120, 200).

Commit as `character: port model` etc. Cite Java files everywhere.
