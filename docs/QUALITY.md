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

### Pass 2 — Wave 2 (`character/`, `data/`, `database/`, `server/login/`, `config/`, `world/`, `testclient/`, `wz/`, `script/`)

**Reviewed at `dd0998d`:** `21632ac`, `3745cbf`, `d4c94cf`, `ef83408`, `c45894e`, `4a1a1e8`,
`6135642`, `f737bc9`, `14cc03d`, `c04d236`, `d222411`, the merge `b6e81aa`, and the code inside the
docs commits `fc16316` and `9a8f4ad`.

**Independence:** the reviewer wrote `script/`, so that section is a self-review. Someone else
should still review it.

**Method:** Java was compared by reading, since there is no Java runtime on this machine. Tables,
config defaults and the WZ output were compared by program. Suspected bugs were reproduced with
throwaway tests, which are not committed.

**Toolchain:**

| Check | Result |
|---|---|
| `make build`, `make test`, `make cover`, `go vet ./...` | pass |
| `make test-race` | pass, no races |
| `make lint` | **fail**: `config/config.go:113` is not formatted (gci) |
| `make fmt` | **changes `config/config.go`**; `go mod tidy -diff` is clean |

Coverage is 84.9% in total: `character` 99.4, `script` 92.5, `server/login` 90.0, `config` 86.8,
`data` 85.3, `world` 79.1, `database` 78.8, `testclient` 75.7, `wz` 75.0, `cmd/voyaged` 0.0.

**Not run:** `TestBinaryLogin` and `TestLiveJavaCapture` (they log in to the live admin account and
need its password), `TestJavaParityOnRealDatabase` and `TestRecordJava` (they need throwaway servers).
`TestNodeExtractorIntegration` is off by default; it was run for this review and passes.

**Dependencies:** `go.mod` requires exactly the four approved modules (mysql driver, `x/crypto`,
goja, `yaml.v3`). `character`, `data`, `world`, `testclient` and `wz` add none.

**Commit conventions:**
- `fc16316` and `9a8f4ad` are titled `docs:` but carry most of `data/`, `database/` and
  `server/login/`. The data provider has no `data:` commit apart from 18 lines of tests.
- `c04d236` has no `<area>:` prefix.
- `3745cbf` (`config:`) includes goja's `go.sum` lines, a side effect of the `script` author
  working in the shared checkout. Agents should each use their own worktree.

#### `character/` (`6135642`)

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

#### `data/` (`fc16316`, `9a8f4ad`, `21632ac`)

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

#### `database/` and `server/login/` (`ef83408`, `c45894e`, `4a1a1e8`)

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
    The item data it was waiting for can now be read with `data/`.
  - *Minor (operations, documented):* accounts are not logged out at startup. After a crash an account
    stays "already logged in" until its row is reset. This needs an option before Go runs alone.
  - *Minor (test gap):* the nine write queries in `database/accounts.go` are at 0%, as are
    `ListenAndServe` and `cmd/voyaged`. Only the skipped throwaway-database test reaches the queries.

#### `config/` (`3745cbf`)

- **Java parity spot-checks:**
  1. `Default` vs `config.yaml` and `ServerConfig.java`, by program: every setting that both have is
     equal, apart from the database host and port, which are those of the Docker container.
  2. `DefaultWorldConfig` and `UnmarshalYAML` vs `WorldConfig.java`: the same defaults.
  3. `DSN` and `parseJDBCURL` vs `tools/DatabaseConnection.java:getDbUrl`: the same.
  - The real `config.yaml` loads (21 worlds, 1 active, 3 channels).
- **Findings:**
  - **Blocking (lint):** `config/config.go` is not formatted, so `make lint` fails for the whole
    repo. `make fmt` fixes it.
  - *Minor (doc):* `DB_USER`, `DB_PASS`, `DB_NAME` and `DB_PORT` are not read from the environment in
    Java, though `applyEnv` says it mirrors Java.
  - *Minor (usage):* loading the real `config.yaml` outside the container gives `localhost:3306`, not
    3307. Set `DB_PORT` or `VOYAGE_DB`.
  - *Minor (integration):* nothing but `world/` uses the package, and `voyaged -login` ignores
    `config.yaml`. `server/login` has its own config, world names, base port and capacity rule.

#### `world/` (`d4c94cf`)

- **Java parity spot-checks:**
  1. `ChannelPort` and `Channel.Capacity` vs `net/server/channel/Channel.java`: the same.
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

#### `testclient/` (`c04d236`)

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

#### `wz/` (`d222411`)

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
    `WZ_NODE_INTEGRATION` is set. `ToJSONMap` leaves out `_order`, which `data/` needs.

#### `script/` (`f737bc9`, `14cc03d`) — self-review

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
| `character/`, `database/`, `world/` | approved, with minor findings |
| `server/login/` | fix F-1 |
| `data/` | fix F-2, which `gamemap/` (`0883396`) now depends on |
| `config/` | format the file; `make lint` fails until then |
| `testclient/` | approved; redact PICs and PINs before longer captures |
| `wz/` | approved for trusted files; fix the recursion before reading others |
| `script/` | needs an independent review |
