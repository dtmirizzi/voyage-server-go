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
- `internal/net/packet: port codec`
- `internal/net/opcodes: port tables`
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

Use this checklist when reviewing commits landed in `internal/crypto/`, `internal/net/`, and subsequent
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

### Pass 1 — Phase 1 (`internal/crypto/`, `internal/net/opcodes/`, `internal/net/packet/`)

- **Reviewed commits:**
  - `8128e6c` `crypto: port Shanda`
  - `d5ba110` `crypto: port MapleAESOFB`
  - `e596fb1` `internal/net/opcodes: port tables`
  - `fe20ed3` `internal/net/packet: port codec`
- **Toolchain verification:** `make build test test-race lint cover fmt clean` and
  `go vet ./...` all pass green (`golangci-lint`: 0 issues; `-race`: clean;
  statement coverage: `crypto` 99.5%, `internal/net/packet` 98.5%, `internal/net/opcodes` 83.3%,
  total 98.5%).
- **Dependencies & hygiene:** `go.mod` has zero external dependencies (stdlib only).
  No `TODO`/`FIXME`/`XXX` comments in `internal/crypto/` or `internal/net/`. Commit messages follow
  the `<area>: <imperative summary>` convention. All ported symbols cite their Java
  source files and methods.

#### `internal/crypto/` (`8128e6c`, `d5ba110`)

- **Java parity spot-checks (line-by-line):**
  1. `ShandaEncrypt` / `ShandaDecrypt` ([`internal/crypto/shanda.go`](../internal/crypto/shanda.go)) vs
     `internal/net/encryption/MapleCustomEncryption.java:encryptData` / `decryptData`:
     6 alternating rounds, `dataLength` byte wrap, forward/reverse pass order, bit
     rotations (`rollLeft`/`rollRight`), `0x48` / `0x13` constants, and in-place
     mutation all match Java byte-for-byte.
  2. `MapleAESOFB.cryptLocked` ([`internal/crypto/aes.go`](../internal/crypto/aes.go)) vs
     `internal/net/encryption/MapleAESOFB.java:crypt`:
     32-byte `aesKey`, first chunk `0x5B0` (1456), subsequent chunks `0x5B4` (1460),
     OFB state restart from `multiplyIV(c.iv)` at every chunk boundary, single-block
     AES-256 ECB chaining, and trailing `NextIV` advancement (even on empty slice)
     match Java exactly. Netty pipeline order (`ShandaEncrypt` before `Crypt` on
     send; `Crypt` before `ShandaDecrypt` on receive) matches
     `internal/net/encryption/PacketEncoder.java:encode` and `PacketDecoder.java:decode`.
  3. `MapleAESOFB.headerLocked` / `checkPacketLocked` / `morphIV`
     ([`internal/crypto/aes.go`](../internal/crypto/aes.go)) vs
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
  - *Minor (parity note):* `randomIVByte()` uses `internal/crypto/rand` (`0..255`) rather than
    Java's `(byte)(Math.random() * 255)` (`0..254`). Intentionally documented in
    `aes.go`; strictly better entropy and wire-compatible.
  - *Phase 2 follow-up:* Current vectors in `aes_test.go` and `shanda_test.go` are
    hand-traced; Phase 2 will add JVM-executed golden vectors from the Java classes.

#### `internal/net/opcodes/` (`e596fb1`)

- **Java parity spot-checks:**
  1. `RecvOpcode` table ([`internal/net/opcodes/recv.go`](../internal/net/opcodes/recv.go)) vs
     `internal/net/opcodes/RecvOpcode.java`: 180 constants in declaration order; spot-checked
     `Recv_CUSTOM_PACKET (0x3713)`, `Recv_LOGIN_PASSWORD (0x01)`, `Recv_WHISPER (0x78)`,
     `Recv_MAPLETV (0xFFFE)`, `Recv_USE_HAMMER (0x104)` — exact match.
  2. `SendOpcode` table ([`internal/net/opcodes/send.go`](../internal/net/opcodes/send.go)) vs
     `internal/net/opcodes/SendOpcode.java`: 308 constants in declaration order; spot-checked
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
    Adding an unknown `RecvOpcode` case brings `internal/net/opcodes` to 100%.

#### `internal/net/packet/` (`fe20ed3`)

- **Java parity spot-checks (line-by-line):**
  1. `Writer.WriteMapleString` / `WriteASCIIString` / `encodeASCII`
     ([`internal/net/packet/writer.go`](../internal/net/packet/writer.go)) vs
     `internal/net/packet/ByteBufOutPacket.java:writeString` / `writeFixedString` and
     `constants/string/CharsetConstants.java`: little-endian 2-byte length prefix
     (no null terminator), US-ASCII encoding mapping non-ASCII runes (including
     supplementary code points) to `'?'` (`0x3F`) — verified against live Java output
     in `TestGoldenPackets`.
  2. `Reader.ReadLengthPrefixedString` / `decodeASCII`
     ([`internal/net/packet/reader.go`](../internal/net/packet/reader.go)) vs
     `internal/net/packet/ByteBufInPacket.java:readString`: reads signed `int16` length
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
    `err.Error()` in `TestReaderBounds` would bring `internal/net/packet` to 100%.

**Pass 1 verdict:** Approved — no blocking parity, safety, or lint defects found across
`internal/crypto/`, `internal/net/opcodes/`, or `internal/net/packet/`.

### Pass 2 — Wave 2 (`internal/character/`, `internal/data/`, `internal/database/`, `internal/server/login/`, `internal/config/`, `internal/world/`, `internal/testclient/`, `internal/wz/`, `internal/script/`)

**Reviewed at `dd0998d`:** `21632ac`, `3745cbf`, `d4c94cf`, `ef83408`, `c45894e`, `4a1a1e8`,
`6135642`, `f737bc9`, `14cc03d`, `c04d236`, `d222411`, the merge `b6e81aa`, and the code inside the
docs commits `fc16316` and `9a8f4ad`.

**Independence:** the reviewer wrote `internal/script/`, so that section is a self-review. Someone else
should still review it.

**Method:** Java was compared by reading, since there is no Java runtime on this machine. Tables,
config defaults and the WZ output were compared by program. Suspected bugs were reproduced with
throwaway tests, which are not committed.

**Toolchain:**

| Check | Result |
|---|---|
| `make build`, `make test`, `make cover`, `go vet ./...` | pass |
| `make test-race` | pass, no races |
| `make lint` | **fail**: `internal/config/config.go:113` is not formatted (gci) |
| `make fmt` | **changes `internal/config/config.go`**; `go mod tidy -diff` is clean |

Coverage is 84.9% in total: `character` 99.4, `script` 92.5, `internal/server/login` 90.0, `config` 86.8,
`data` 85.3, `world` 79.1, `database` 78.8, `testclient` 75.7, `wz` 75.0, `cmd/voyaged` 0.0.

**Not run:** `TestBinaryLogin` and `TestLiveJavaCapture` (they log in to the live admin account and
need its password), `TestJavaParityOnRealDatabase` and `TestRecordJava` (they need throwaway servers).
`TestNodeExtractorIntegration` is off by default; it was run for this review and passes.

**Dependencies:** `go.mod` requires exactly the four approved modules (mysql driver, `x/crypto`,
goja, `yaml.v3`). `character`, `data`, `world`, `testclient` and `wz` add none.

**Commit conventions:**
- `fc16316` and `9a8f4ad` are titled `docs:` but carry most of `internal/data/`, `internal/database/` and
  `internal/server/login/`. The data provider has no `data:` commit apart from 18 lines of tests.
- `c04d236` has no `<area>:` prefix.
- `3745cbf` (`config:`) includes goja's `go.sum` lines, a side effect of the `script` author
  working in the shared checkout. Agents should each use their own worktree.

#### `internal/character/` (`6135642`)

- **Java parity spot-checks:**
  1. `GainExp` and `LevelUp*` vs `client/Character.java:gainExpInternal` and `levelUp`: the same
     overflow handling (the party share counts twice past the int range), level caps and AP.
  2. `Inventory.Move`, `RemoveItem` and `FindByCashID` vs `client/inventory/Inventory.java`: the same
     stacking, swap and ring carry-over quirk.
  3. `UpdateCharacterSQL`, `InsertCharacterSQL` and `ScanItemRow` vs `saveCharToDB`, `insertNewChar` and
     `ItemFactory.java:loadItemsCommon`: the same columns, party -1 and messenger 0/4 defaults,
     and the byte cast of a slot.
  - By program: the exp, equip, pet and mount tables, all 82 job ids and the `Stat` values are equal.
    The schema copies in `testdata/` match the Java repo's.
- **Tests:** strong. They cover overflow, exp loss, class caps, full inventories, NULLs and bad rows.
- **Race-safety:** `Character` and `Inventory` are for one goroutine; the caller must lock.
- **Findings:**
  - *Minor (doc):* `GainExp` does not say that the `allowExpGain` check is left to the caller.
  - *Correction:* this entry first said that `TestJobProperties` has no case for `Evan` (2001). It has one.

#### `internal/data/` (`fc16316`, `9a8f4ad`, `21632ac`)

- **Java parity spot-checks:**
  1. `decodeObject`, `reorderChildren` and `assignNumber` vs `provider/json/JsonData.java:Reader`: the
     same key handling, `_order` and int/float split.
  2. `fillDirectory` and `GetData` vs `provider/json/JsonWZFile.java`: the same merge, and customs win.
  3. `lookups.go` vs `provider/DataTool.java`: **differs**, see below.
- **Tests:** all node shapes, UOL cycles, laziness, and a full load of the real `Etc` (110,107 nodes).
- **Race-safety:** trees do not change after parsing and the index uses `sync.Once`. Sound.
- **Findings:**
  - **Major (parity): F-2**, `GetFloat*` keeps fractions that Java drops.
  - *Minor (parity):* `GetIntConvertPath` turns `"75%"` into 75. Java's path version does not strip
    the `%` and returns the default; only `getIntConvert(Data, int)` strips it. No asset has such
    a value today, but the test asserts the wrong result.
  - *Minor (parity):* `ChildByPath` accepts `a/../b` and `a//b`, for which Java returns null.
    `GetIntDefault` returns the default for a bad string, where Java throws.

#### `internal/database/` and `internal/server/login/` (`ef83408`, `c45894e`, `4a1a1e8`)

- **Java parity spot-checks:**
  1. `session.login` and `handleLoginPassword` vs `client/Client.java:login` and
     `LoginPasswordHandler.java`: the same order of checks, result codes, registration only when the
     account is truly missing, and bcrypt migration.
  2. `loginState`, `updateLoginState` and `disconnect` vs `getLoginState`, `updateLoginState` and
     `disconnectInternal`: the same. Java's extra logout in `disconnectInternal` never runs with
     `USE_IP_VALIDATION` off, which is the shipped value.
  3. `charList`, `addCharStats` and `addCharEquips` vs `tools/PacketCreator.java`: the same **except
     for job 2001**, see below.
  - The character select, PIC and PIN handlers, `ClientKeyHandler` and the ban queries match too.
- **Tests:** strong. Recorded Java sessions are replayed (`testdata/*.golden`), and there are tests for
  bans, a failing store, idle clients, kicks and shutdown. The live database tests use read-only sessions.
- **Race-safety:** one goroutine owns a session. A kick waits at most 5 seconds, so two sessions
  that kick each other cannot deadlock.
- **Findings:**
  - **Major (parity): F-1**, the character list is misaligned for job 2001.
  - *Minor (parity, documented):* `addCharEquips` shows items the character can no longer wear.
    The item data it was waiting for can now be read with `internal/data/`.
  - *Minor (operations, documented):* accounts are not logged out at startup. After a crash an account
    stays "already logged in" until its row is reset. This needs an option before Go runs alone.
  - *Minor (test gap):* the nine write queries in `internal/database/accounts.go` are at 0%, as are
    `ListenAndServe` and `cmd/voyaged`. Only the skipped throwaway-database test reaches the queries.

#### `internal/config/` (`3745cbf`)

- **Java parity spot-checks:**
  1. `Default` vs `config.yaml` and `ServerConfig.java`, by program: every setting that both have is
     equal, apart from the database host and port, which are those of the Docker container.
  2. `DefaultWorldConfig` and `UnmarshalYAML` vs `WorldConfig.java`: the same defaults.
  3. `DSN` and `parseJDBCURL` vs `tools/DatabaseConnection.java:getDbUrl`: the same.
  - The real `config.yaml` loads (21 worlds, 1 active, 3 channels).
- **Findings:**
  - **Blocking (lint):** `internal/config/config.go` is not formatted, so `make lint` fails for the whole
    repo. `make fmt` fixes it.
  - *Minor (doc):* `DB_USER`, `DB_PASS`, `DB_NAME` and `DB_PORT` are not read from the environment in
    Java, though `applyEnv` says it mirrors Java.
  - *Minor (usage):* loading the real `config.yaml` outside the container gives `localhost:3306`, not
    3307. Set `DB_PORT` or `VOYAGE_DB`.
  - *Minor (integration):* nothing but `internal/world/` uses the package, and `voyaged -login` ignores
    `config.yaml`. `internal/server/login` has its own config, world names, base port and capacity rule.

#### `internal/world/` (`d4c94cf`)

- **Java parity spot-checks:**
  1. `ChannelPort` and `Channel.Capacity` vs `internal/net/server/channel/Channel.java`: the same.
  2. `CapacityStatus` vs `World.java:getWorldCapacityStatus`: the same thresholds, but another count.
  3. `New` and `AddChannel` vs `Server.java:initWorld` and `addChannel`: one difference.
- **Race-safety:** every field that changes is behind a mutex, and the lock order is always world,
  then channel. The concurrent test covers players only, not `AddChannel`, `RemoveChannel` or `SetRates`.
- **Findings:**
  - *Minor (parity):* `CapacityStatus` adds up the channels' players. Java counts the world's, which
    include players in the Cash Shop or MTS. With 400 away players of 400, Go says normal, Java full.
  - *Minor (parity):* `AddChannel` gives the new channel the server message. Java gives it
    `why_am_i_recommended`.
  - *Minor (doc):* `New` limits channels to `CHANNEL_SIZE` and raises rates below 1 to 1. Java does
    neither, and the comments do not say so.

#### `internal/testclient/` (`c04d236`)

- **Parity spot-checks:**
  1. `handshake` and `EncodeClientKey` vs `ClientKeyHandler.java` and `ServerChannelInitializer.java`: the same.
  2. `BuildLoginPasswordPayload` and `BuildCharListPayload` vs what the Java handlers read: the same.
  3. `ParseLoginStatus` and `ParseCharList` vs `PacketCreator.java`: the same, including job 2001,
     which is how F-1 was confirmed.
- **Tests:** a fake server covers framing, cancellation and the scripted flow. The committed capture
  is from the real Java server, and its password is redacted.
- **Race-safety:** sending and receiving have their own locks. The observer is called outside them, so
  events of concurrent sends can arrive out of order.
- **Findings:**
  - *Medium (secrets):* `Recorder` redacts only `LOGIN_PASSWORD`. PICs and PINs in
    `CHAR_SELECT_WITH_PIC`, `REGISTER_PIC`, `AFTER_LOGIN` and `REGISTER_PIN` are stored as they are.
    The committed capture has none of these; fix it before capturing past the character list.

#### `internal/wz/` (`d222411`)

- **Parity spot-checks** (the reference is `Voyage-Wz-Extractor/wz-extract.mjs`):
  1. `VersionHash`, `decodeOffset` and `readDir` vs `versionHash`, `_offset` and `readDir`: the same.
  2. `binReader.str`, `props` and `ext` vs `Reader.str`, `props` and `ext`: the same.
  3. `decodeDXT` and `DecodePixels` vs `decodeDXT` and `decodePixels`: the same.
  - By program, beyond the committed tests: `Item`, `Morph`, `UI`, `Npc`, `Quest`, `String` and
    `Skill` were compared with the extracted assets. All 1,938 images and 60,697 canvases match.
    Those use formats 1, 2 and 513 only; 517, DXT3 and DXT5 have synthetic tests.
  - `key_gms.bin` is identical to the extractor's, and the task asked for it to be copied.
- **Race-safety:** no shared state apart from the key, which is only read.
- **Findings:**
  - *Medium (robustness):* a directory entry that points back to its parent makes `Read` recurse until
    the process dies of a stack overflow, which `recover` cannot catch. Reproduced with a crafted
    file. Limit the depth or track visited offsets before reading files from users.
  - *Minor (acceptance):* the task wants `Write(Read(file))` to equal the original for a small file.
    `TamingMob.wz` is byte-identical, but `Base.wz` (6,540 to 6,523 bytes) and `Etc.wz` are only
    equal as trees. No test checks bytes.
  - *Minor (test gap):* the check that the extractor reads Go's output is skipped unless
    `WZ_NODE_INTEGRATION` is set. `ToJSONMap` leaves out `_order`, which `internal/data/` needs.

#### `internal/script/` (`f737bc9`, `14cc03d`) — self-review

- **Java parity spot-checks:**
  1. `startNPC`, `NPCAction` and `disposeNPC` vs `scripting/npc/NPCScriptManager.java`: the same order
     of dispose, click check, script lookup and fallback, and the same cooldown on dispose.
  2. `npcTalk`, `npcTalkStyle`, `npcTalkNumber`, `npcTalkText` and `dimensionalMirror` vs
     `PacketCreator.java:getNPCTalk` and its variants: the same fields in the same order.
  3. `showItemGain`, `serverNotice` and `hint` were compared when they were written, not again here.
- **Tests:** real scripts are run and packets checked by bytes. 1,409 of the 1,422 Java scripts load;
  12 need `Java.type` and `npc/9900000.js` uses `for each`.
- **Race-safety:** the session maps have a mutex. A `Runtime` is not safe for concurrent use.
- **Findings:**
  - *Minor (test gap):* `EndQuestAction` and `ReloadQuests` are at 0%.
  - *Minor (scope):* scripts that use `Java.type` do not run yet.

**Pass 2 verdict:** changes requested.

| Package | Verdict |
|---|---|
| `internal/character/`, `internal/database/`, `internal/world/` | approved, with minor findings |
| `internal/server/login/` | fix F-1 |
| `internal/data/` | fix F-2, which `internal/gamemap/` (`0883396`) now depends on |
| `internal/config/` | format the file; `make lint` fails until then |
| `internal/testclient/` | approved; redact PICs and PINs before longer captures |
| `internal/wz/` | approved for trusted files; fix the recursion before reading others |
| `internal/script/` | needs an independent review |

### Pass 3 — Wave 3 (`internal/movement/`, `internal/gamemap/`, `internal/chat/`, `internal/data/wzsrc/`, `internal/server/channel/`, `cmd/voyaged/`) & Concurrency Audit

**Reviewed at `c9eef33`:**
- Wave 3 commits: `ba7be91` (`movement`), `0883396` (`gamemap`), `deeaea5` (`chat`),
  `4b0893d` (`internal/data/wzsrc`), `8506df5` (`internal/server/channel` + `cmd/voyaged`).
- Wave 4 wiring included in the concurrency audit and race tests: `2ed1003` (`channel: wire movement`),
  `a78699c` (`channel: wire chat` + `save.go`), `c9eef33` (`testclient: end-to-end Go session`).

**Independence:** the reviewer wrote `internal/wz/` in Wave 2 (already independently reviewed in Pass 2) and
did not author any of the five Wave 3 packages reviewed below.

**Toolchain:**

| Check | Result |
|---|---|
| `go build ./...` | pass |
| `go test -race -count=1 ./...` | pass — **0 data races** across all 19 packages (including `testclient.TestEndToEndGoSession` and `channel.TestStressTenConcurrentSessionsMoveAndChat` run `-count=3`) |
| `go vet ./...` | pass (0 issues) |
| `golangci-lint run ./...` | **fail (pre-existing from Pass 2)**: `internal/config/config.go:113` (gci); **0 issues** across all Wave 3 packages and `internal/server/channel/stress_test.go` |
| `go mod tidy -diff` | clean (no unauthorized dependencies added in Wave 3) |

**Statement coverage (Wave 3 packages):**
`movement` **100.0%**, `chat` **89.6%**, `internal/data/wzsrc` **89.1%**, `gamemap` **81.7%**,
`internal/server/channel` **71.6%**, `cmd/voyaged` **14.7%**.

**Commit conventions & hygiene:**
- All five Wave 3 commits follow `<area>: <imperative summary>` (`movement:`, `gamemap:`, `chat:`,
  `internal/data/wzsrc:`, `channel:`).
- Zero `TODO`/`FIXME`/`XXX` comments in Wave 3 code.
- Note: Wave 4 commit `a78699c` (`channel: wire chat`) also bundled `save.go`/`save_test.go` (Task 20
  persistence) from the shared checkout — reinforces Pass 2's recommendation for separate worktrees.

#### `internal/movement/` (`ba7be91`)

- **Java parity spot-checks (line-by-line):**
  1. `Parse` / `parseCommand` ([`internal/movement/parse.go`](../internal/movement/parse.go)) vs
     `internal/net/server/channel/handlers/AbstractMovementPacketHandler.java:46-156` (`parseMovement`):
     all 23 command IDs (`0..22`), signed-byte command count (`< 1` → `ErrEmpty`), all 7 wire layouts,
     and partial-command return on malformed paths match Java byte-for-byte.
  2. `Apply` / `ApplyOffset` / `ApplyPet` ([`internal/movement/apply.go`](../internal/movement/apply.go)) vs
     `AbstractMovementPacketHandler.java:160-260` (`updatePosition`), `MoveLifeHandler.java:160`
     (`MonsterYOffset = -2`), and `client/inventory/Pet.java:318`: `AbsoluteMove` sets position,
     foothold, and stance; `RelativeMove`/`TeleportMove`/`JumpDownMove` update stance only; `ApplyPet`
     updates position on `TeleportMove` too, ignores foothold, and rejects skip-only (`14`/`21`) paths.
  3. `Encode` ([`internal/movement/encode.go`](../internal/movement/encode.go)) vs
     `tools/PacketCreator.java:2270` (`serializeMovementList`) and `internal/server/movement/*.java`:
     exact inverse of `Parse`; validates non-empty, `<= 127` count, and `(type, id)` layout before
     writing.
- **Coverage & race-safety:** 100.0% statement coverage; pure value types and stateless functions.
- **Findings:** none.

#### `internal/gamemap/` (`0883396`)

- **Java parity spot-checks (line-by-line):**
  1. `Foothold.CalculateFooting`, `FootholdTree.Insert`, `FindBelow`, `FindWall`
     ([`internal/gamemap/foothold.go`](../internal/gamemap/foothold.go)) vs `internal/server/maps/Foothold.java` and
     `FootholdTree.java`: exact quadtree `center = (p2 - p1)/2` quirk, `atan`/`cos` slope calculation,
     `compareFoothold` + stable sort, and `ErrMismatchedWallY` check.
  2. `buildMap`, `computeDropBounds`, `bsearchDropPos`, `CalcDropPos`
     ([`internal/gamemap/map.go`](../internal/gamemap/map.go)) vs `internal/server/maps/MapFactory.java:128-338` and
     `MapleMap.java:516-581, 3034-3040`: `VRTop == VRBottom` minimap fallback (`Bounds` matches
     `setMapPointBoundings`'s swapped `(h, w)` → `(w, h)` parameters), drop-range binary search, and
     portal/foothold/area/seat/life/reactor loading all match Java.
  3. `MapPath`, `MapStringPath`, `Registry.Get`, `Registry.Reset`
     ([`internal/gamemap/registry.go`](../internal/gamemap/registry.go)) vs `MapFactory.java:368-420` and
     `MapManager.java`: every region range in `MapStringPath` matches Java exactly.
- **Race-safety:** `Map` and `FootholdTree` are immutable after build; `Registry` uses double-checked
  locking with strict lock order `loadMu` → `mu`.
- **Findings:**
  - *Carried over (F-2):* `internal/gamemap/map.go:244,255` calls `data.GetFloatPathDefault` for `mobRate` and
    `recovery`, which still awaits the F-2 truncation fix in `internal/data/`.
  - *Minor (parity):* `parseLifeNode` omits `MapFactory.java:62-68`'s CPQ2 team assignment (CPQ not yet
    ported), and `ReactorSpawn.ReactorTime` stores raw seconds where Java converts to milliseconds via
    `SECONDS.toMillis`.
  - *Minor (robustness):* `Registry.mapStringNode` uses `sync.Once`, so a transient failure reading
    `String/Map.img` permanently caches `nil`.

#### `internal/chat/` (`deeaea5`)

- **Java parity spot-checks (line-by-line):**
  1. `HandleGeneralChat` ([`internal/chat/chat.go`](../internal/chat/chat.go)) vs
     `internal/net/server/channel/handlers/GeneralChatHandler.java`: exact check ordering (200 ms spam cooldown
     → `EnableActions`, `> 127` non-GM packet-edit disconnect, `@`/`!` command dispatch, `/` ignore,
     `show` byte, map mute notice, hidden GM visibility split, `RecordChatSpam`).
  2. `HandleWhisper` / `handleFind` / `handleWhisperSend` and `HandleMultiChat` / `HandleSpouseChat`
     ([`internal/chat/whisper.go`](../internal/chat/whisper.go)) vs `WhisperHandler.java`, `MultiChatHandler.java`,
     `SpouseChatHandler.java`: exact flag bitmasks, GM-level find hiding, spam-before-length ordering
     in `handleWhisperSend`, and hidden-GM whisper masking.
  3. `Dispatcher.Execute` / `ParseCommand` / packet encoders ([`internal/chat/commands.go`](../internal/chat/commands.go),
     [`internal/chat/packets.go`](../internal/chat/packets.go)) vs `client/command/CommandsExecutor.java`,
     `TimeCommand.java`, `StatStrCommand.java`, `AdminChatHandler.java`, and `PacketCreator.java`
     (`getChatText`, `getFindResult`, `getWhisperResult`, `multiChat`, `OnCoupleMessage`,
     `serverMessage`, `sendYellowTip`, `sendHint`, `useChalkboard`): wire layouts and command rules match.
- **Race-safety:** pure handlers and stateless packet builders; `Dispatcher` is read-only safe after
  initialization (`Register` is unsynchronized and should be documented as setup-only).
- **Findings:**
  - *Minor (doc):* document that `Dispatcher.Register` is not safe for concurrent use with `Execute`.
  - *Minor (parity):* `HandleMultiChat` reads `numRecipients` as unsigned byte (`0..255`) rather than
    Java's signed byte (safer in practice; max buddy list is 100).

#### `internal/data/wzsrc/` (`4b0893d`)

- **Parity spot-checks (line-by-line against `internal/data/` and `wz-extract.mjs`):**
  1. `ConvertImage` / `encodePropertyChildren` / `encodeNode` ([`internal/data/wzsrc/adapter.go`](../internal/data/wzsrc/adapter.go)):
     preserves native WZ child order directly in emitted JSON, matches JS duplicate-key semantics
     (last value wins at first-seen position), formats floats per ECMAScript `JSON.stringify`, and
     matches `_w`/`_h`/`_canvas`/`_uol`/`_sound`/`_ms` shapes.
  2. `WzProvider.Open` / `New` / `indexDir` ([`internal/data/wzsrc/provider.go`](../internal/data/wzsrc/provider.go)):
     builds sorted `Directory` / `FileEntry` trees mirroring `data.Provider` with defensive copies.
  3. `WzProvider.GetData` / `normalizeImgPath` ([`internal/data/wzsrc/provider.go`](../internal/data/wzsrc/provider.go)):
     strips leading `/`, cleans `..`, accepts optional `.json` suffix, increments `atomic.Int64`
     `loads`, and wraps `os.ErrNotExist` identically to `data.Provider`.
- **Race-safety:** immutable index after construction, atomic `loads`, fresh buffer per `ConvertImage`.
- **Findings:**
  - *Minor (scalability note):* `WzProvider.Open` parses the entire `.wz` archive eagerly via
    `wz.Open`, which is fine for small archives (`Base`, `Etc`, `String`, `Quest`) but will load
    hundreds of MB eagerly for `Map.wz` (635 MB) or `Mob.wz` (480 MB) until `wz` supports lazy
    offset-indexed `.img` reads.
  - *Minor (hygiene):* dead branch `else if i < 0` at `internal/data/wzsrc/adapter.go:62`.

#### `internal/server/channel/` & `cmd/voyaged/` (`8506df5`, audited through `c9eef33`)

- **Java parity spot-checks (line-by-line):**
  1. `handleLoggedIn` / `loginState` ([`internal/server/channel/migrate.go`](../internal/server/channel/migrate.go)) vs
     `PlayerLoggedinHandler.java:109-227` and `Client.java:getLoginState`: exact check order, HWID
     handoff, `attempting` deduplication (reason 10), 30 s transition window cleared on read (reason 7),
     and `sendExclusions` quirk (`Character.java:7050`).
  2. `enterWorld` / `enterMap` / `charInfo` ([`internal/server/channel/enterworld.go`](../internal/server/channel/enterworld.go),
     [`internal/server/channel/packets.go`](../internal/server/channel/packets.go)) vs `PlayerLoggedinHandler.java:228-460`
     and `PacketCreator.java`: packet order and byte-for-byte golden replay (`testdata/enterworld.golden`)
     match Java, **except** `spawnPlayer` for `entering == false` (see **F-3**).
  3. `handleMovePlayer` / `saveCharacter` / `SavePoint` ([`internal/server/channel/moveplayer.go`](../internal/server/channel/moveplayer.go),
     [`internal/server/channel/save.go`](../internal/server/channel/save.go)) vs `MovePlayerHandler.java`,
     `Character.java:saveCharToDB`, and `MapleMap.java:findClosestPlayerSpawnpoint`: movement parsing,
     raw-byte rebroadcast, forced-return/dead-return map selection, and closest spawnpoint tie-breaking
     match Java.
- **Findings:** **F-3** (major parity), **F-4** (major concurrency/latency), **F-5** (concurrency &
  actor-model violations), **F-6** (API usability).
  - *Minor (wiring gap):* `chatPlayerAdapter.AssignStat` (`chathandler.go:404`) updates `Str`/`Dex`/
    `Int`/`Luk` and `RemainingAP` in memory without sending `Send_STAT_CHANGED` to the client.

---

### Concurrency Audit (`internal/server/channel/` & `cmd/voyaged/`)

#### 1. Goroutine Inventory

| Goroutine | Count | Lifetime / Role |
|---|---|---|
| `Server.Serve` accept loop | 1 / channel | Accepts TCP connections; spawns `autosave` and `session.run` via `sync.WaitGroup` |
| `Server.autosave` | 1 / channel | Periodically snapshots channel players under `Server.mu` and calls `saveCharacter` |
| `session.run` / `loop` | 1 / connection | Handshake, sequential packet `dispatch`, idle/pong timers, `leaveWorld` teardown |
| `session` reader | 1 / connection | Reads & decrypts frames (`s.in`, `s.ciphers.Recv`), sends payloads to `packets` chan |
| `session` writer | 1 / connection | Reads `s.out`, encrypts (`s.ciphers.Send`), writes to `s.conn` |
| `context.AfterFunc` callback | transient | Calls `ln.Close()` or `s.close()` (`s.conn.Close()`) on cancellation |
| GC cleanups (`chathandler.go`) | transient | Evicts reclaimed `weak.Pointer[Player]` / `weak.Pointer[Server]` entries |

#### 2. Shared-State Surface Map

| Surface | Goroutines Touching It | Guard | Invariant & Audit Result |
|---|---|---|---|
| `Server.players` (`[]*Player`) | All `session.run` goroutines (login, move, chat, whisper, leave); `Server.autosave` | `Server.mu` | **Guarded; invariant violated by F-4** — `enterWorld` calls `Assets.Equip`/`Assets.Quest` disk I/O while holding `Server.mu`. |
| `Player` & `Player.Char` (`Position`, `Stance`, `Foothold`, `Buddies`, `equipsChecked`, `Char.*`) | Owning `session.run`; other `session.run`s (spawn, buddies, whisper, `@online`); `Server.autosave` | `Server.mu` (intended) | **Resolved in `d3ef895` (F-5):** only the owning `session.run` touches a `Player`; the others use an immutable view, the packet queue and the session's inbox (`internal/server/channel/actor.go`), and an autosave asks the owner for its statement. *Was:* cross-goroutine mutations in `tellBuddies` (`Buddy.Channel`) and `wornEquips` (`equipsChecked`, `Equip.Wearing`); unguarded `p.Char.GMLevel` read at `chathandler.go:128`; torn `MapID()`/`Position()` reads in `/find`. `save.go` shallow-copies `*p.Char` under `Server.mu` (safe today because `UpdateCharacterSQL` runs inside `Server.mu`, fragile if moved out). |
| `Player.save` (`saveState`) | Owning `session.run` (`leaveWorld`); `Server.autosave` | `p.save.mu` | **Sound.** Strict lock order `p.save.mu` → `Server.mu`; `left` flag prevents a delayed autosave from overwriting post-logout state. |
| Broadcast path (`session.send` / `s.out`) | Any `session.run` (under `Server.mu` or via `worldPlayerLookup`); owning `session` writer | Buffered chan `s.out` (cap 4096), never closed | **Sound & non-blocking.** `select` with `default: s.close()` drops slow consumers without blocking `Server.mu`; never panics on disconnect because `s.out` is never closed. Minor: `w.Bytes()` copies the packet buffer once per recipient inside broadcast loops. |
| Session teardown (`leaveWorld`, `quit`, `s.conn`) | Owning `session.run`, `reader`, `writer`, `context.AfterFunc`, any slow-client `s.send` | `net.Conn.Close` thread-safety + `quit`/`readerDone`/`writerDone` channels | **Sound.** `leaveWorld` removes `p` from `srv.players` under `Server.mu`, runs final `saveCharacter` before setting `NotLoggedIn`, then closes `quit`/`conn` and joins `readerDone` & `writerDone`. |
| `Handoff.hosts` (`migrate.go`) | Login `handoffStore` goroutines (`Put`); channel `session.run` (`Take`) | `Handoff.mu` | **Sound.** Keyed by remote IP (matches Java `HostHwidCache`, so concurrent NAT/loopback logins overwrite each other). |
| `Server.attempting` (`server.go`) | Channel `session.run` (`handleLoggedIn`) | `sync.Map` | **Sound.** `LoadOrStore` + `defer Delete` serializes per-account transition checks (tested by `TestSimultaneousMigration`). |
| `Assets` caches (`equips`, `skills`, `quests`) | Any `session.run` (`prepare`, `charInfo`, `enterWorld`) | `onceMap.mu`, `sync.OnceValues` | **Race-free, latency hazard (F-4):** `onceMap.get` holds `o.mu` across disk I/O, and is invoked under `Server.mu`. |
| `playerChatStates` / `serverChatStates` (`chathandler.go`) | All `session.run` goroutines; GC cleanup goroutines | `playerChatMu`, `playerChatState.mu`, `serverChatMu`, `serverChatState.mu` | **Resolved in `d3ef895` (F-5):** both are gone; the player's part is in `Player`, and the muted maps are in `Server` under `Server.mu`. *Was* race-free, but an architectural smell: added 4 mutexes and split `hidden`/`chalkboard` away from `Player`. |
| `world.Channel` (`AddPlayer`, `RemovePlayer`, `ServerMessage`) | All `session.run` goroutines | `world.Channel` internal `sync.RWMutex` | **Sound.** Never calls back into `channel.Server`. |

#### 3. Lock-Order Verification

Observed lock nesting across all call graphs:

```text
p.save.mu  ──▶  Server.mu  ──▶  playerChatMu
                          ├──▶  world.Channel.mu
                          └──▶  Assets.equips.mu / Assets.quests (OnceValues)   [blocking I/O — F-4]
```

No cycle exists today (deadlock-free), and `cmd/voyaged/handoff.go`'s concurrent `login.Server.Serve`
calls are race-free because `login.Server` keeps per-call state local. However, the proliferation of
6+ mutexes and cross-goroutine `Player` mutations (F-5) confirms why Phase 7's actor restructure
(per-map actor + per-player mailbox) should replace `Server.mu` before combat, drops, and mobs land.

#### 4. Race & Stress Testing

- Added [`internal/server/channel/stress_test.go`](../internal/server/channel/stress_test.go):
  - `TestStressTenConcurrentSessionsMoveAndChat`: 10 real TCP sessions on map `130020000`
    concurrently sending `Recv_MOVE_PLAYER`, `Recv_GENERAL_CHAT`, `@online`, `@str 1`,
    `Recv_WHISPER` (direct + `/find`), `Recv_MULTI_CHAT` (buddy), and `Recv_SPOUSE_CHAT` with 15 ms
    `Autosave` and mid-storm disconnects of 2 sessions. Verified 3 consecutive runs under `-race`:
    **0 races, 0 errors**, all surviving sessions received 119+ move and 134+ chat broadcasts,
    36 character saves completed, and all 10 accounts ended `NotLoggedIn`.
  - `TestStressConcurrentDisconnectAndShutdown`: 10 concurrent sessions + 10 ms autosave torn down
    simultaneously via server `ctx` cancel: **0 races**, clean logout & zero leaked players.
- Ran `go test -race -count=1 ./...` including Task 21's `testclient.TestEndToEndGoSession`: **all
  19 packages pass with 0 data races**.

**Pass 3 verdict:** changes requested on `internal/server/channel/` (`F-3`–`F-6`); Wave 3 libraries approved.

| Package | Verdict |
|---|---|
| `internal/movement/` | approved (100% coverage, exact Java parity) |
| `internal/gamemap/` | approved (pending F-2 fix in `internal/data/`) |
| `internal/chat/` | approved, with minor doc/parity notes |
| `internal/data/wzsrc/` | approved, with scalability note for large WZ files |
| `internal/server/channel/` | fix F-3, F-4, F-5, and F-6 (race-clean today, blocking I/O & actor-model violations documented) |
| `cmd/voyaged/` | approved (`handoff.go` verified race-free) |

