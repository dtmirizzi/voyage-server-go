# Task 14 — movement: parse and apply movement packets

**You own:** `movement/`. Do NOT touch other packages or go.mod (stdlib only).

**Java reference**:
- `server/movement/*.java` (the movement command classes)
- `net/server/channel/handlers/AbstractMovementPacketHandler.java` (261 lines —
  the parser: command list, per-command layouts)
- `client/Character.java` movePlayer usage (applying position/stance/fh)
- `tools/PacketCreator.java` movePlayer (how movement is re-broadcast)

## Scope

1. `movement/commands.go` — the movement command types as a sealed set:
   each v83 command id (read the Java for the exact ids/labels), each with
   its parsed fields: position, pixel offset, stance, fh (foothold),
   stat-specific extras (jump/walk/flying/mob-special fields for chair/
   mob movement commands).
2. `movement/parse.go` — `Parse(r *packet.Reader) ([]Command, error)`:
   exact byte layout per command (READ the Java parse loop: count byte,
   command byte, then per-command reads). Errors on truncated input.
3. `movement/apply.go` — `Apply(char Position, cmds []Command) Position`:
   port the Java position-update semantics: which commands update position
   (x/y), stance, foothold; the resync-on-mismatch rules. Character position
   as a small struct — do NOT import the character package.
4. Golden tests: capture REAL movement packets. The Java server is running —
   drive the web client yourself? NO — instead: build fixtures by porting
   the Java parse of synthetic byte sequences and verifying against
   hand-decoded values; AND use `testclient/captures/` + add movement
   captures if a session capture with movement exists (it may not — movement
   happens on the channel server; the testclient doesn't drive it yet).
   Minimum: 8 table-driven parse cases covering every command type with
   hand-computed byte layouts derived from the Java reader code, plus
   property tests: random valid command streams → Parse → re-encode
   (write the encoder in `movement/encode.go`) → byte-identical.

## Acceptance criteria

All command types covered by tests; parse errors on malformed input;
encode/decode round-trip byte-identical; `-race` clean; cites Java lines.
