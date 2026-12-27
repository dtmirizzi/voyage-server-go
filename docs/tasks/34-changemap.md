# Task 34 — portals: port ChangeMapHandler (the warp)

**You own:** `server/channel/changemap.go` (new) + the Recv_CHANGE_MAP case body
in session.go (replace the log stub) + map-change hooks. Another agent works in
new quest files — do not touch those.

**User-visible bug:** portals do nothing (the handler is a log stub).

**Java reference:**
- `net/server/channel/handlers/ChangeMapHandler.java` (198 lines — THE port)
- `server/maps/MapleMap.java` getClosestPortal/getPortal + spawnpoint logic
- `tools/PacketCreator.java`: getWarpToMap (the map-change packet the client
  needs to change scenes), removePlayerFromMap, spawnPlayerOnMap

**Scope (follow the Java flow exactly):**
1. Parse the packet (read the Java: target map id or -1 + portal name, via
   wheel/spawn point flags).
2. Resolve the target: named portal on the current map → its target map+portal
   (gamemap portal data has target map/portal); the special "spin command"/
   wheel cases can error politely.
3. The warp: build getWarpToMap exactly (channel id, map id, spawnpoint,
   hasWheel byte), switch the player's map + position (spawn at the target
   portal's position + the Java spawn offset logic), broadcast
   removePlayer/spawnPlayer to old/new map occupants, persist map+spawnpoint
   via the existing save path (character row).
4. The client then re-requests map data: handle whatever Recv opcodes the
   Java handles right after a warp (read PlayerLoggedinHandler's post-warp
   sends and MapleMap's sendMapData equivalents — if the enter-world send
   sequence is already factored out, reuse it).
5. Tests: fake-conn session — warp through a real portal of map 130030000
   (use the real assets registry); assert the outbound warp packet bytes and
   the player's map/position state; two players: one warps, the other gets
   the remove-player broadcast.
6. Verify live: after building, start voyaged and use the testclient (or the
   user's browser session on goserver) — record the outcome in the commit.

Commit as `channel: port ChangeMapHandler (portals)`.
