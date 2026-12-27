# Voyage-Go Quality Discipline

This document defines the build, test, linting, commit, and code-review standards for
`github.com/dtmirizzi/voyage-go`.

## 1. Local Quality Commands

All checks are wired into the root [Makefile](../Makefile):

| Command | Purpose |
|---|---|
| `make build` | Compile `cmd/voyaged` into `bin/voyaged` |
| `make test` | Run unit tests (`go test ./...`) |
| `make test-race` | Run tests with the race detector (`go test -race -count=1 ./...`) |
| `make cover` | Generate `coverage.out` and print per-function coverage summary |
| `make lint` | Run `golangci-lint run ./...` against [`.golangci.yml`](../.golangci.yml) |
| `make fmt` | Run `go fmt ./...` and verify `go.mod`/`go.sum` tidiness (`go mod tidy -diff`) |
| `make clean` | Remove build artifacts and coverage files |

Install `golangci-lint` locally if absent (`brew install golangci-lint`).

## 2. Commit Message Convention

Use a short, lowercase area prefix followed by an imperative summary:

```text
<area>: <imperative summary>
```

Examples:
- `crypto: port MapleAESOFB`
- `crypto: port Shanda`
- `net/packet: port codec`
- `net/opcodes: port tables`
- `quality: add Makefile`
- `quality: add CI`

Rules:
- Imperative mood ("port", "add", "fix", not "ported", "added", "fixed").
- No trailing period.
- Keep the subject line under 72 characters.
- Keep commits scoped to a single package or concern.

## 3. Definition of Done

Every commit landing on `master` (or opened in a PR) must satisfy all of the following:

1. **Tests pass:** `make test` passes with zero failures.
2. **Race clean:** `make test-race` passes with zero data races (`-race -count=1`).
3. **Vet and lint clean:** `go vet ./...` and `make lint` report zero issues.
4. **Formatted and tidy:** `make fmt` produces no diffs and `go.mod` contains no
   unauthorized external dependencies (stdlib first per `README.md`).
5. **Java parity citations:** Every ported type, constant table, and non-trivial
   function carries a comment citing the reference Java file and method/class in
   `~/voyage-monorepo/apps/Voyage-Server` (e.g., `// Port of net/encryption/MapleAESOFB.java: crypt`).
6. **Parity over elegance:** Java quirks (unsigned shorts, byte order, IV advancement,
   off-by-one lengths, null terminators) are faithfully preserved and documented.
7. **Package ownership respected:** Changes stay inside the author's assigned package.

## 4. Code Review Checklist

Use this checklist when reviewing commits landed in `crypto/`, `net/`, and subsequent
packages (`git log -p -- <pkg>/`):

- [ ] **Java semantic parity:** Spot-check at least 3 functions per package line-by-line
      against the Java source in `~/voyage-monorepo/apps/Voyage-Server`. Verify bit
      widths, signedness, endianness, IV/cursor mutation, and boundary handling.
- [ ] **Edge-case test coverage:** Verify tests exercise round-trips, empty inputs,
      odd/unaligned lengths, boundary & negative values (signed vs unsigned), and
      stateful progression (e.g., multi-packet IV advancement, reader cursor/bounds).
- [ ] **Dependency & hygiene discipline:**
  - Zero external dependencies in `go.mod` (unless explicitly approved by the task spec).
  - No bare `TODO`/`FIXME` comments without an issue or phase reference.
  - Comments cite the exact Java source file and method/symbol.
- [ ] **Race-safety & API semantics:** Check exported types and functions for hidden
      shared mutable state, slice aliasing/mutation hazards (in-place vs copy semantics
      clearly documented and safe), and goroutine safety expectations.
- [ ] **Toolchain verification:** `make build test test-race lint cover` all pass green.

## Appendix: Review Log

Review passes are recorded below chronologically. The quality owner files findings here
(and optionally via `git notes`) without directly modifying other packages.

### Pass 1 — Phase 1 (`crypto/`, `net/opcodes/`, `net/packet/`)

- **Reviewed commits:**
  - `8128e6c` `crypto: port Shanda`
  - `d5ba110` `crypto: port MapleAESOFB`
  - `e596fb1` `net/opcodes: port tables`
  - `fe20ed3` `net/packet: port codec`
- **Toolchain verification:** `make build test test-race lint cover fmt clean` and
  `go vet ./...` all pass green (`golangci-lint`: 0 issues; `-race`: clean;
  statement coverage: `crypto` 99.5%, `net/packet` 98.5%, `net/opcodes` 83.3%,
  total 98.5%).
- **Dependencies & hygiene:** `go.mod` has zero external dependencies (stdlib only).
  No `TODO`/`FIXME`/`XXX` comments in `crypto/` or `net/`. Commit messages follow
  the `<area>: <imperative summary>` convention. All ported symbols cite their Java
  source files and methods.

#### `crypto/` (`8128e6c`, `d5ba110`)

- **Java parity spot-checks (line-by-line):**
  1. `ShandaEncrypt` / `ShandaDecrypt` ([`crypto/shanda.go`](../crypto/shanda.go)) vs
     `net/encryption/MapleCustomEncryption.java:encryptData` / `decryptData`:
     6 alternating rounds, `dataLength` byte wrap, forward/reverse pass order, bit
     rotations (`rollLeft`/`rollRight`), `0x48` / `0x13` constants, and in-place
     mutation all match Java byte-for-byte.
  2. `MapleAESOFB.cryptLocked` ([`crypto/aes.go`](../crypto/aes.go)) vs
     `net/encryption/MapleAESOFB.java:crypt`:
     32-byte `aesKey`, first chunk `0x5B0` (1456), subsequent chunks `0x5B4` (1460),
     OFB state restart from `multiplyIV(c.iv)` at every chunk boundary, single-block
     AES-256 ECB chaining, and trailing `NextIV` advancement (even on empty slice)
     match Java exactly. Netty pipeline order (`ShandaEncrypt` before `Crypt` on
     send; `Crypt` before `ShandaDecrypt` on receive) matches
     `net/encryption/PacketEncoder.java:encode` and `PacketDecoder.java:decode`.
  3. `MapleAESOFB.headerLocked` / `checkPacketLocked` / `morphIV`
     ([`crypto/aes.go`](../crypto/aes.go)) vs
     `MapleAESOFB.java:getPacketHeader`, `checkPacket`, `funnyShit`:
     version byte-swap (`0xFFFF - version` for server send, `version` for recv per
     `ClientCyphers.java:of`), header XOR masking, 256-byte `funnyBytes` S-box
     (verified permutation), and 32-bit unsigned rotate-left by 3 match Java exactly.
- **Test coverage & edge cases (99.5%):**
  - Covers empty inputs, lengths `1..257` (including odd lengths and `uint8` wrap at
    255/256/257), chunk boundaries (`1455..1457`, `2915..2917`, `4500`), hand-traced
    single-step vectors for Shanda, `Header`, and `morphIV`, direct OFB keystream
    restart verification, IV advancement across consecutive packets, error paths
    preserving IV, and concurrent goroutine access under `-race`.
- **Race-safety & API semantics:**
  - `MapleAESOFB` guards `iv` with a `sync.Mutex`; `IV()` returns `[4]byte` by value;
  - `EncodePacket` and `DecodePacket` allocate fresh slices (no input mutation or
    output aliasing) and execute header + cipher + IV advance atomically under lock.
  - `Crypt`, `Encrypt`, `Decrypt`, `ShandaEncrypt`, and `ShandaDecrypt` mutate the
    input slice in place and document this clearly.
- **Findings / non-blocking observations:**
  - *Minor (API note):* `DecodePacket(frame)` checks `len(frame) < 4+n` and silently
    ignores trailing bytes if `len(frame) > 4+n`. Fine for callers that slice frames
    beforehand, though TCP stream framing in Phase 3 should use `ParseHeader` + exact
    length read + `Decrypt` (or document trailing-byte behavior).
  - *Minor (parity note):* `randomIVByte()` uses `crypto/rand` (`0..255`) rather than
    Java's `(byte)(Math.random() * 255)` (`0..254`). Intentionally documented in
    `aes.go`; strictly better entropy and wire-compatible.
  - *Phase 2 follow-up:* Current vectors in `aes_test.go` and `shanda_test.go` are
    hand-traced; Phase 2 will add JVM-executed golden vectors from the Java classes.

#### `net/opcodes/` (`e596fb1`)

- **Java parity spot-checks:**
  1. `RecvOpcode` table ([`net/opcodes/recv.go`](../net/opcodes/recv.go)) vs
     `net/opcodes/RecvOpcode.java`: 180 constants in declaration order; spot-checked
     `Recv_CUSTOM_PACKET (0x3713)`, `Recv_LOGIN_PASSWORD (0x01)`, `Recv_WHISPER (0x78)`,
     `Recv_MAPLETV (0xFFFE)`, `Recv_USE_HAMMER (0x104)` — exact match.
  2. `SendOpcode` table ([`net/opcodes/send.go`](../net/opcodes/send.go)) vs
     `net/opcodes/SendOpcode.java`: 308 constants in declaration order; spot-checked
     `Send_LOGIN_STATUS (0x00)`, `Send_PING (0x11)`, `Send_SET_FIELD (0x7D)`,
     `Send_SPAWN_NPC (0x101)`, `Send_VEGA_SCROLL (0x166)` — exact match.
  3. `RecvOpcode.String` / `SendOpcode.String` vs `constants/net/OpcodeConstants.java`:
     returns exact Java enum name or `"0x..."` hex fallback for unknown values.
- **Test coverage & edge cases (83.3%):**
  - Asserts exact counts (`180` recv, `308` send) using map literal uniqueness (so
    duplicate values fail to compile), sample values, and `String()`.
- **Race-safety & API semantics:**
  - `recvNames` and `sendNames` are read-only package maps after initialization;
    concurrent `String()` calls are race-free.
- **Findings / non-blocking observations:**
  - *Minor (test gap):* `TestOpcodeString` exercises the unknown-opcode fallback for
    `SendOpcode(0xABC).String()` but not for `RecvOpcode` (`recv.go:String` at 66.7%).
    Adding an unknown `RecvOpcode` case brings `net/opcodes` to 100%.

#### `net/packet/` (`fe20ed3`)

- **Java parity spot-checks (line-by-line):**
  1. `Writer.WriteMapleString` / `WriteASCIIString` / `encodeASCII`
     ([`net/packet/writer.go`](../net/packet/writer.go)) vs
     `net/packet/ByteBufOutPacket.java:writeString` / `writeFixedString` and
     `constants/string/CharsetConstants.java`: little-endian 2-byte length prefix
     (no null terminator), US-ASCII encoding mapping non-ASCII runes (including
     supplementary code points) to `'?'` (`0x3F`) — verified against live Java output
     in `TestGoldenPackets`.
  2. `Reader.ReadLengthPrefixedString` / `decodeASCII`
     ([`net/packet/reader.go`](../net/packet/reader.go)) vs
     `net/packet/ByteBufInPacket.java:readString`: reads signed `int16` length
     (advancing `pos` by 2 even when length is negative or exceeds remaining bytes),
     then panics with `*BoundsError` on invalid length and maps bytes `> 0x7F` to
     `U+FFFD` matching `new String(bytes, US_ASCII)`.
  3. `Reader.Bytes` / `String` / `ReadPos` / `Writer.WritePos` vs
     `ByteBufInPacket.java:getBytes`, `toString`, `readPos` and
     `ByteBufOutPacket.java:writePos`: `Reader.Bytes()` copies only unread bytes
     (`buf[pos:]`), `String()` inserts `_` at reader position (`ByteBufInPacket[...]`),
     and `WritePos`/`ReadPos` truncate/sign-extend `int16` coordinates identically.
- **Test coverage & edge cases (98.5%):**
  - Round-trips all primitive types (including negative values, `MinInt*`/`MaxInt*`,
    `Inf`, empty and 32767-byte strings, embedded NUL, odd lengths), 12 golden packets
    captured from Java `PacketCreator`/`ByteBufOutPacket`, bounds/panic recovery
    including non-`BoundsError` re-panic, navigation (`Skip`/`Seek`/`Position`),
    non-ASCII decode, and defensive copy checks.
- **Race-safety & API semantics:**
  - `Writer` explicitly documents non-thread-safety (matching `@NotThreadSafe` in
    Java). `Writer.Bytes()`, `Reader.Bytes()`, and `Reader.ReadBytes()` all return
    defensive copies.
  - `NewReader(data)` documents zero-copy wrapping over `data`.
- **Findings / non-blocking observations:**
  - *Minor (doc note):* `Reader` is also not safe for concurrent use (mutates `r.pos`)
    and shares backing memory with the slice passed to `NewReader(data)`; consider
    adding a brief concurrency/aliasing note on `Reader` matching `Writer`'s doc
    comment.
  - *Minor (test gap):* `BoundsError.Error()` is at 0.0% coverage; asserting
    `err.Error()` in `TestReaderBounds` would bring `net/packet` to 100%.

**Pass 1 verdict:** Approved — no blocking parity, safety, or lint defects found across
`crypto/`, `net/opcodes/`, or `net/packet/`.

