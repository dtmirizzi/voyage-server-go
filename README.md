# voyage-go

A Go port of [Voyage-Server](https://github.com/comcad/Voyage-Server) (itself a fork of
Cosmic / HeavenMS / OdinMS): a version 83 game server. Derivative work; licensing follows
the upstream PolyForm Noncommercial license until decided otherwise.

**Reference Java source:** `~/voyage-monorepo/apps/Voyage-Server` (read-only reference;
never modified by this project).

**Parity oracle:** the Java server runs locally under Docker
(`~/voyage-monorepo/apps/Voyage-Server`, `docker compose up -d`). Login 8484, channels
7575-7577, admin 8585, MySQL on 127.0.0.1:3307 (db `voyage`, root, no password).

## Layout

| Path | Contents |
|---|---|
| `crypto/` | MapleAES-OFB + Shanda ciphers (port of `net/encryption/*.java`) |
| `net/packet/` | Little-endian packet reader/writer |
| `net/opcodes/` | Recv/Send opcode enums (port of `net/opcodes/*.java`) |
| `cmd/voyaged/` | Server binary |
| `docs/` | Plan and agent task specs |

## Working rules (all agents)

1. Read the Java source before porting it. Match semantics exactly, including quirks
   (unsigned shorts, byte-order, IV advancement, off-by-one header sizes).
2. `go test ./...`, `go vet ./...`, and `go test -race ./...` must pass before every commit.
3. No external dependencies unless the task says so. Stdlib first.
4. Commit style: `crypto: port MapleAESOFB` — area prefix, lowercase, imperative.
5. Never edit outside your assigned package. Never edit `docs/`.
6. When a Java detail is ambiguous, encode what the Java code does — not what looks
   "better." Parity beats elegance; refactors come after parity.

## Plan phases (summary)

1. **Crypto + codec** (parallel): ciphers, packet reader/writer, opcode tables.
2. **Golden vectors**: capture Java-side outputs for known inputs, assert Go matches.
3. **Login server**: TCP accept, handshake, login flow against the live MySQL schema.
4. **Channel server skeleton**: movement, chat, inventory.
5. **Data provider**: read the JSON assets (`~/voyage-monorepo/voyage-assets`).
6. **Scripting**: goja bridge with the `cm` API.
7. **Concurrency restructure**: goroutine-per-map/character actors, snapshot saves.
8. **Load/parity harness**: synthetic clients, golden-packet diffing against Java.

See `docs/PLAN.md` for the full plan and `docs/tasks/` for per-agent assignments.
