# Task 20 — character persistence: save on disconnect

**You own:** `server/channel/save.go` (new) + minimal hooks in `session.go`
(leaveWorld / close path — coordinate via spec: call `saveCharacter`).

**Reference** (landed): `character/rows.go` (UpdateCharacterSQL builders),
`database/` (pool + account queries). Java: `client/Character.java` saveToDB
(the column set + order), `net/server/task/CharacterAutosaverTask.java`.

## Scope

1. `saveCharacter(ctx, player)`: write the changed character columns to MySQL
   via `database/` — match saveToDB's UPDATE statement column list for the
   fields the channel server actually mutates (map, spawnpoint, position/
   stance from movement, exp/level if changed, hp/mp, meso). Use the
   `character/rows.go` builders if they fit; extend ONLY inside your file if
   not (do not edit character/).
2. Hook into the session teardown: save on clean disconnect AND on error
   disconnect (matching the Java leaveWorld path), with a per-save timeout.
   CRITICAL: only save players whose state loaded successfully (never
   overwrite a good DB row with a half-initialized player).
3. Autosave: a ticker goroutine (interval from `config`, default 1h — env
   override for tests, e.g. 50ms) saving all live players.
4. Tests: integration against the local MySQL (127.0.0.1:3307) — but do NOT
   corrupt live characters: create a THROWAWAY account+character row in the
   test (INSERT directly), mutate it through the save path, assert DB state,
   DELETE the row in cleanup. Skip if VOYAGE_DB unset... it is set — still
   run, the test must be self-cleaning.

Commit as `channel: character persistence`.
