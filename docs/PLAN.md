# Voyage-Go Porting Plan

Source of truth: the Java implementation at `~/voyage-monorepo/apps/Voyage-Server`
(hereafter "the Java server"). The Go port lives in this repo. The Java server keeps
running as the parity oracle.

## Principles

- **Parity first, elegance second.** Port 1:1 including ugly quirks; restructure only
  after a subsystem passes golden tests.
- **Golden tests are the only real tests.** The Java server has no test suite; its
  behavior IS the spec. Where possible, produce golden vectors by executing the Java
  code (a small JVM harness) or by capturing from the live server.
- **Static game data never goes in the DB.** Assets from `~/voyage-monorepo/voyage-assets`
  (JSON+PNG+MP3 extracted from WZ), player state in MySQL. Keep this split.
- **Concurrency:** phase 1 keeps a straightforward model; the actor restructure
  (goroutine-per-map/character, snapshot saves) is phase 7, gated on parity tests.

## Phases

### Phase 1 — Foundations (parallel, no overlap)
- `internal/crypto/`: MapleAESOFB + MapleCustomEncryption (Shanda). Java:
  `src/main/java/net/encryption/MapleAESOFB.java`, `MapleCustomEncryption.java`.
- `internal/net/packet/`: little-endian packet reader/writer. Java: `tools/data/output/*`,
  `tools/data/input/*` (GenericLittleEndianWriter, LittleEndianReader equivalents —
  locate exact classes via usage in `PacketCreator.java`).
- `internal/net/opcodes/`: Recv/Send opcode value tables. Java: `src/main/java/net/opcodes/`.
- Quality infra: Makefile, lint, CI, race-clean test scripts.

### Phase 2 — Golden vectors
- Small JVM harness (separate module, not committed to this repo) that runs the Java
  ciphers on fixed inputs and dumps vectors; Go tests assert equality.
- Packet golden tests: build packets with Java `PacketCreator` methods, hex-dump, assert
  Go output byte-identical.

### Phase 3 — Login server
- TCP listener 8484, version handshake, MapleAES session setup (IV exchange), the login
  packet flow (`internal/net/server/handlers/login/*.java` ~20 handlers), MySQL via database/sql
  (schema identical to the Java server's — Liquibase already made it).

### Phase 4 — Channel server skeleton
- Channel ports (7575+), world/channel lifecycle, first handlers: movement, chat,
  inventory. Golden-packet replay harness against the live Java server.

### Phase 5 — Data provider
- Read `voyage-assets` JSON (provider/json in Java). Port `JsonDataParityTest` logic as
  a Go test comparing two reads.

### Phase 6 — Scripting bridge
- goja runtime per script context; port `AbstractPlayerInteraction` (`cm`), then shims
  for the ~20 `Java.type` classes used by scripts/.

### Phase 7 — Concurrency restructure
- Goroutine per map and per character; handlers become messages; saves take serialized
  snapshots; delete the lock web. Measure with the load harness.

### Phase 8 — Load/parity harness
- Synthetic Go clients speaking the real protocol; p50/p99 latency, autosave-overlap
  test; side-by-side charts vs the Java server.

## Risks tracked here
- goja is an interpreter (scripts slower than GraalJS) — acceptable: scripts are
  dialog-paced.
- Movement parsing and foothold pathfinding are the hardest parity surfaces.
- The 235 scripts using `Java.type` host access need shims; content coupling is real.
