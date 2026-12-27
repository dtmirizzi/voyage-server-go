# Task 13 — channel server: connection layer + enter-world

**You own:** `server/channel/`. Do NOT touch other packages (you may READ all;
`world`, `character`, `data`, `config`, `database`, `crypto`, `net/*`, `script`,
`gamemap` are all landed).

**Java reference**:
- `net/netty/ChannelServer.java`, `ChannelServerInitializer.java`
- `net/server/channel/handlers/PlayerLoggedinHandler.java` (~500 lines — THE flow)
- `net/server/channel/Channel.java`, `net/server/channel/handlers/PlayerHandler.java`
- `tools/PacketCreator.java`: getWarpToMap, getCharInfo, spawnPlayerOnMap etc.
- The login→channel migration: how the client carries the session from login
  server to channel port (the `Client` migration logic in Server.java +
  CharSelectedWithPicHandler.java).

## Scope

1. `server/channel/server.go` — TCP listener per channel (ports from `world`
   model: world 0 channels on 7575+), same framing/cipher as login (reuse the
   session-layer patterns from `server/login/`), graceful shutdown.
2. `server/channel/migrate.go` — the login→channel session migration: the
   server-side handoff the Java `Server` class coordinates (a client that
   picked a character on login connects to the channel and presents the
   migration packet — port its exact validation).
3. `server/channel/enterworld.go` — the enter-world flow (PlayerLoggedinHandler):
   load the Character (use `character/` + `database/`), load its map (use
   `gamemap/` registry — if gamemap isn't merged yet, define a minimal
   `MapHandle` interface and stub it), send the enter-world packet sequence
   in the Java order: char data (getCharInfo), map warp/spawn packets,
   skill/inventory/keymap sends — read the handler and port the sequence,
   as many sends as compile without gameplay systems, stubbing the rest
   behind small interfaces.
4. `cmd/voyaged` integration: `-channel` flag (env `VOYAGE_CHANNEL_PORT`,
   default 7585 in dev) starting one channel. Login + channel can both run
   from one binary.
5. Tests: fake-conn unit tests for framing reuse; the migration packet
   validation; a scripted enter-world session with stub map/character
   providers asserting the outbound packet opcode SEQUENCE matches the Java
   handler's order (find the order by reading it; encode it as a test table).

## Acceptance criteria

`go test ./...` green, `-race` clean, lint clean. Packet opcode sequences cited
from the Java handler line numbers.
