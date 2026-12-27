# Task 18 — wire movement into the channel server

**You own:** `server/channel/moveplayer.go` (new file) and small necessary edits to
`server/channel/session.go` dispatch (ADD cases only — do not restructure other
agents' code; coordinate via this spec).

**Reference** (all landed): `movement/` (parse/apply/encode), `gamemap/` (footholds),
`server/channel/` (session, player, packets, broadcast helpers), Java:
`net/server/channel/handlers/MovePlayerHandler.java` + `AbstractMovementPacketHandler.java`
(apply semantics) and `tools/PacketCreator.java` movePlayer (re-broadcast shape).

## Scope

1. `handleMovePlayer`: parse the movement packet (`movement.Parse`), apply to the
   player's position (stance, fh — port the Java apply rules incl. the "resync if
   fh mismatch" logic), update the player's stored position.
2. Re-broadcast: build the movePlayer packet (cit+movement bytes — read the Java
   PacketCreator.movePlayer) and send to `othersOnMap` players.
3. Map-change detection: if the applied position crosses a portal target per the
   Java handler (usually a separate ChangeMapHandler — SKIP full map change; just
   log it for now).
4. Tests: extend the session fake-conn harness: two sessions on one map, one moves,
   the other receives the broadcast with byte-identical movement payload; position
   state updates; malformed movement packet → connection survives (Java behavior:
   disconnect? read it and match).

Commit as `channel: wire movement`.
