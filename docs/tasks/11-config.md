# Task 11 — config + world model

**You own:** `config/` and `world/`. Do NOT touch other packages. You may add
ONE external dependency in your FIRST commit: `gopkg.in/yaml.v3`.

**Java reference** (read-only, `~/voyage-monorepo/apps/Voyage-Server/src/main/java/`):
- `config/YamlConfig.java` (the full config surface — port the server-relevant
  subset: server ports, DB, world settings, rates, autosave flags; skip the
  dozens of gameplay flags for now, but keep the structure extensible)
- `config.yaml` in the Java repo root (the actual values)
- `net/server/Server.java` (world/channel creation: how many worlds/channels,
  channel port formula 7575+ = WWCC: 75 + world*100? read the code — comment in
  docker-compose says WW=75+world, CC=75+channel → port = (world+1)*100 + (channel+75)?)
- `net/server/channel/Channel.java`, `net/server/world/World.java`,
  `net/server/world/WorldVariant.java` (names, flags)

## Scope

1. `config/config.go` — `Config` struct + `Load(path)`: YAML subset + env-var
   overrides (`ASSETS_PATH`, `DB_HOST`, `VOYAGE_LOGIN_PORT` etc. mirroring the
   Java env behavior in Server.java), with defaults matching the running docker
   Java server (login 8484, 3 channels, one world, rates 1x).
   Include DB DSN building (matching task 05's `database/` conventions:
   root@tcp(127.0.0.1:3307)/voyage).
2. `world/world.go` — `World` (id, name, flag, channels, rates), `Channel`
   (id, port, world ref, capacity/state) with the port formula from the Java
   code (verify against the running server: 8484 login, 7575/7576/7577 for
   world 0 channels 1-3).
3. Tests: default config (no file) matches the running Java values; YAML load
   of a fixture file; env override precedence; channel port formula for
   worlds 0-2, channels 0-9.

Commit as `config: port YamlConfig subset`, `world: port world/channel model`.
