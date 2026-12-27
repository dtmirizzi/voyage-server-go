# Task 12 — map model: MapleMap from the data provider

**You own:** `gamemap/`. Do NOT touch other packages or go.mod (stdlib + repo
packages `data`, `world` only).

**Java reference** (`~/voyage-monorepo/apps/Voyage-Server/src/main/java/`):
- `server/maps/MapleMap.java`, `MapleMapFactory.java`, `MapleFoothold.java`,
  `FootholdPathFinder.java` (pathfinding — later phase), `MaplePortal.java`,
  `MapleMapObject.java`, `MapleMapLifeFactory` usage
- Real map data: `~/voyage-monorepo/voyage-assets/Map/Map/Map0/000000000.img.json`
  and neighbors; the Etc + String img JSONs for names.

## Scope

1. `gamemap/map.go` — `Map` struct: id, name (from String data), dimensions,
   footholds, portals, spawn points, life (mob/npc spawn lists), BG music,
   field limits — the columns the map .img JSON actually contains (READ a real
   one first; do not guess).
2. `gamemap/foothold.go` — foothold lines (x1,y1,x2,y2, id, group/layer/z),
   the foothold *tree* (bisection) used for "which foothold is under point (x,y)"
   and drop/snipe calculations — port `MapleFoothold` + the search from
   MapleMapFactory.
3. `gamemap/portal.go` — portals: position, target map/portal name, type,
   script name. `gamemap/life.go` — life spawns: mob id/position/fh/mobtime,
   npc id/position.
4. `gamemap/registry.go` — `Registry` loading maps lazily from the data
   provider (folder `Map/Map/Map0..Map9`), with the ID → path mapping the Java
   MapReader uses (mapId → first digits → folder). Cache with TTL-free plain
   map + RWMutex.
5. Tests against the REAL assets (skip if absent):
   - Load map 0 (Maple Island), 100000000 (Henesys), 130030000 (the user's
     current map!): assert portal count, foothold count, life counts vs values
     you read from the JSON.
   - Foothold-under-point: 5 hand-checked points incl. "falls to the lowest fh".

Commit as `gamemap: port map model` etc.
