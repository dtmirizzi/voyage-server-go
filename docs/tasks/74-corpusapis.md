# Task 74 — the 4 script APIs the upstream pull added

The Voyage-Server pull brought new scripts that use 4 APIs the Go script bridge
does not have. `go test -run TestScriptCorpus ./parity/` shows 18 api_gaps from
them. Port each (Java reference in ~/voyage-monorepo/apps/Voyage-Server):

1. `getAreaInfo(area)` — `client/Character.java:9925`. The stored area info string
   for an area, "" when none. Add to the script character binding next to the
   existing `containsAreaInfo` (`script/character.go` / `script/interaction.go`,
   the channel side is `npcTalk.ContainsAreaInfo` / `t.areaInfo`).
2. `startMapEffect(text, effectId, durationMs)` — a **map** method, called as
   `eim.getMapInstance(id).startMapEffect(...)` and `cm.getMap().startMapEffect(...)`.
   Find `MapleMap.java startMapEffect` and the effect packet it broadcasts
   (`PacketCreator.getMapEffect` / `Send_MAP_EFFECT`), and add it to the script
   `Map` interface + `script/maphandle.go` + the channel's map wrapper.
3. `invokeScriptFunction(name, ...args)` — `server/events/EventInstance.java`.
   It runs a function of the event's script by name with the given arguments.
   It is listed in `script/event.go` `eventNotPorted`; implement it through the
   event manager's script runtime (see `eventHandle`).
4. `stream` — scripts call Java's `List.stream()`: `.filter(...)`, `.anyMatch(...)`,
   `.toList()`, `.count()`, `.forEach(...)`. The lists scripts get back (such as
   `party.getMembers()`) are Go slices; give the script runtimes a small `stream()`
   shim returning a chainable object over the same elements. Keep it in `script/`
   (the runtime setup), so every runtime has it.

After each, re-run `go test -run TestScriptCorpus ./parity/` and
`VOYAGE_UPDATE_CORPUS_BASELINE=1 go test -run TestScriptCorpus ./parity/` when the
gaps are gone, so the committed baseline reflects the recovered state. Commit as
`script: port the remaining corpus APIs`.
