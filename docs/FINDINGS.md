# Findings

Parity bugs found in review that need a fix by the package's owner. Each entry has
steps to reproduce it. Smaller observations are in the review log of
[QUALITY.md](QUALITY.md). When fixing one, add a regression test and set its status.

## F-1: character list is misaligned for a job 2001 (Evan) character

- **Status:** fixed in `1f94e70`. Found in Pass 2 at `dd0998d`.
- **Where:** `hasSPTable` in [`internal/server/login/packets.go`](../internal/server/login/packets.go) (line 272).
- **Java:** `constants/game/GameConstants.java:hasSPTable` returns true for `EVAN` (2001),
  `EVAN1` (2200) and `EVAN2` to `EVAN10` (2210 to 2218). The Go function leaves out 2001.
- **Effect:** `addCharStats` writes the SP of a 2001 character as a 2-byte number where Java
  writes a table (1 byte when all SP is 0). Every later field of the `CHARLIST` packet is
  shifted. The web client also expects the table for 2001
  (`Voyage-Client/src/net/proto.js:hasSpTable`), so it misreads the rest of the list,
  including any characters after this one.
- **Reach:** no character creator makes a 2001, but the GM command `job 2001` does
  (`client/command/commands/gm2/JobCommand.java`). The login goldens only have a 2211.
- **Reproduce:** in a test in `internal/server/login`:

  ```go
  c := database.Character{ID: 1, Name: "evan", Level: 1, Job: 2001, SP: make([]int, 10)}
  p := charList([]database.Character{c}, 2, 3).Bytes()[2:]
  _, err := testclient.ParseCharList(p)
  // len(p) is 147, Java's is 146
  // err: packet: ReadInt(4) at position 146 is outside a packet of 147 bytes
  ```

  With job 2200 or 2210 the same code gives 146 bytes and parses.
- **Suggested fix:** use `character.Job.HasSPTable`, which has all eleven jobs, and drop the copy.

## F-2: `data.GetFloat` does not truncate as Java does, which changes map spawn rates

- **Status:** fixed in `1055444`: `GetFloat*` truncate, and `GetFloatExact` replaces
  `GetFloatTruncated`. `gamemap` needed no change. Found in Pass 2 at `dd0998d`.
- **Where:** `GetFloat`, `GetFloatDefault` and `GetFloatPathDefault` in
  [`internal/data/lookups.go`](../internal/data/lookups.go) (line 80 on).
- **Java:** `provider/DataTool.java:getFloat` returns `(float) (long) value` for JSON data when
  `USE_UNITPRICE_WITH_COMMA` is on, and the shipped `config.yaml` has it on. So Java reads a
  `mobRate` of 1.5 as 1, 0.8 as 0 and 1.9999979734420776 as 1.
- **Effect:** the Go functions of the same name return the fraction. The doc comment says so and
  points to `GetFloatTruncated`, but the default is the one that differs from Java, and there is no
  truncating variant that takes a path. All of Java's callers of `getFloat` are affected:
  `MapFactory` (`mobRate`, `recovery`), `LifeFactory` (`firstAttack`) and `MonsterStatFetcher`.
- **Reach:** nothing at `dd0998d` calls them, but `internal/gamemap/map.go` (`0883396`, committed to `master`
  during this review) does, for `mobRate` and `recovery`, and its test uses a `mobRate` of 1.5.
  In the extracted assets 2,334 of the 5,261 maps with a `mobRate` have a fractional one, 357 of
  them below 1. No map has a fractional `recovery`.
- **Reproduce:**

  ```go
  n, _ := data.Parse([]byte(`{"mobRate": 1.5000001192092896, "low": 0.7999999523162842}`), "x.img")
  data.GetFloat(n.Child("mobRate")) // 1.5000001, Java 1
  data.GetFloat(n.Child("low"))     // 0.79999995, Java 0
  ```

- **Suggested fix:** make `GetFloat*` truncate, and give the exact read the special name.

## F-3: players already on a map are shown with stance 0 and foothold 0

- **Status:** fixed in `8f21f5b`. Found in Pass 3 at `c9eef33`.
- **Where:** `spawnPlayer` in [`internal/server/channel/packets.go`](../internal/server/channel/packets.go).
- **Java:** `tools/PacketCreator.java:spawnPlayerMapObject` writes `getStance()` and
  `getStandingFh()` unless the player is entering the map, which is stance 6 and foothold 0.
- **Effect:** who arrived saw the others in the wrong pose until they next moved.
- **Regression test:** `TestSpawnShowsStanceAndFoothold`.

## F-4: entering the world reads game data while holding `Server.mu`

- **Status:** fixed in `fafba1a`. Found in Pass 3 at `c9eef33`.
- **Where:** `enterWorld` in [`internal/server/channel/enterworld.go`](../internal/server/channel/enterworld.go),
  through `wornEquips` and the quest timers.
- **Effect:** `Assets` may read and parse a file, and `onceMap.get` keeps its lock meanwhile, so even
  a cached lookup could wait for another session's read, and every session on the server with it.
- **Fix:** the quest timers and the equipment of everyone to be shown are looked up before the lock.
  `onceMap.get` itself is unchanged: sessions that enter at the same time still wait for each
  other's reads, but no longer under `Server.mu`.
- **Regression test:** `TestGameDataIsReadWithoutTheLock`.

## Other Pass 2 findings that are fixed

These are described in the Pass 2 entry of [QUALITY.md](QUALITY.md).

| Finding | Fixed in | Notes |
|---|---|---|
| `internal/config/config.go` is not formatted, so `make lint` fails | `0e8fc4f` | |
| `wz.Read` overflows the stack on a directory loop | `964cb9e` | Also limits nested properties. Other kinds of malformed file were not reviewed. |
| Captures keep PICs and PINs | `ea721f8` | Also covers `DELETE_CHAR`, `VIEW_ALL_WITH_PIC` and `VIEW_ALL_PIC_REGISTER`, which the finding missed. Birthdays in cash shop and trade packets are still kept. |

## F-5: Concurrency audit — cross-goroutine Player mutations (restored entry)

- **Status:** resolved by the actor restructure `d3ef895` (see the Pass 3 table in QUALITY.md: cross-goroutine mutations converted to owner-goroutine application). Originally found in Pass 3 concurrency audit at `c9eef33`; full table in
  docs/QUALITY.md Pass 3. Cross-goroutine mutations in `tellBuddies` (Buddy.Channel)
  and `wornEquips` (equipsChecked, Equip.Wearing); unguarded `p.Char.GMLevel` read
  (chathandler.go); torn MapID()/Position() reads in /find; chat state split across
  4 mutexes. Race-free today via Server.mu, but violates single-goroutine player
  ownership — the target of the Phase 7 restructure.

## F-6: Exported channel.Store interface leaks unexported characterUpdate (restored entry)

- **Status:** fixed: `SaveCharacter` takes the exported `CharacterUpdate`, read with its
  `CharacterID` and `Statement` methods. Found in Pass 3: the `Store`
  interface referenced the unexported `characterUpdate` type, so no other package could
  implement it.

## F-7: `enterWorld` spawns NPCs after `SET_NPC_SCRIPTABLE` and omits `SPAWN_NPC_REQUEST_CONTROLLER`

- **Status:** fixed in `72a9f40`: `enterMap` shows the NPCs before `FORCED_STAT_RESET` in Java's two passes, with a controller for each, and both golden diff scenarios now match live Java. `Recv_NPC_ACTION` was already served (task 44). Found by [`internal/parity/golden_diff_test.go`](../internal/parity/golden_diff_test.go) (`TestGoldenDiffLiveJava`) against the live Java server.
- **Where:** `enterWorld` in [`internal/server/channel/enterworld.go`](../internal/server/channel/enterworld.go) and `showNPCs` in [`internal/server/channel/npchandler.go`](../internal/server/channel/npchandler.go).
- **Java:** `internal/server/maps/MapleMap.java:sendObjectPlacement` (lines 2913–2960) and `internal/server/life/NPC.java:sendSpawnData` (lines 63–73).
- **Effect:** On map entry, Java sends `SPAWN_NPC` (`0x0101`) paired with `SPAWN_NPC_REQUEST_CONTROLLER` (`0x0103`) inside `enterMap` **before** `FORCED_STAT_RESET` (`0x0023`) (and re-sends `SPAWN_NPC` in its ranged pass). Go sends `SPAWN_NPC` only once at the very end of `enterWorld` (after `SET_NPC_SCRIPTABLE`, `0x0107`) and never sends `SPAWN_NPC_REQUEST_CONTROLLER`. Clients therefore never become NPC controllers (`Recv_NPC_ACTION` is unserviced) and see NPCs appear out of Java's enter-world order. Individual `SPAWN_NPC` payload bytes match Java byte-for-byte once `oid` is masked.
- **Reproduce:** run `go test -v -run TestGoldenDiffLiveJava/ereve_shinsoo ./internal/parity/...` (or `cygnus_kiridu_npc`) against the live Java server on `127.0.0.1:8484/7575`.
- **Suggested fix:** move `showNPCs` into `enterMap` before `resetForcedStats` and emit `Send_SPAWN_NPC_REQUEST_CONTROLLER` when assigning an NPC's controller (paired with `Recv_NPC_ACTION` support).

## F-8: Cygnus NPC `1101001` (Shinsoo) script fails in Go due to missing `GameConstants` and `isCygnus` script bindings

- **Status:** fixed in `936fcd8`: `Java.type('constants.game.GameConstants')` and `getPlayer().isCygnus()` are in the script bridge, and phase `npc_talk` of the golden diff now matches live Java. The 3rd-job branch, which calls `cm.useItem(2022458)`, is fixed too: the channel's player implements `script.ItemUser` (`internal/server/channel/scriptitems.go`), and `TestGoldenDiffLiveJava/ereve_shinsoo_knight` matches live Java. Found by [`internal/parity/golden_diff_test.go`](../internal/parity/golden_diff_test.go) (`TestGoldenDiffLiveJava/ereve_shinsoo`) against the live Java server.
- **Where:** [`internal/script/runtime.go`](../internal/script/runtime.go), [`internal/script/bind.go`](../internal/script/bind.go), and `handleNPCTalk` in [`internal/server/channel/npchandler.go`](../internal/server/channel/npchandler.go).
- **Java:** `scripts/npc/1101001.js`, `constants/game/GameConstants.java:getJobBranch`, and `client/Character.java:isCygnus`.
- **Effect:** `scripts/npc/1101001.js` calls `Java.type('constants.game.GameConstants')`, `cm.getPlayer().isCygnus()`, and `GameConstants.getJobBranch(cm.getJob())`. When a player clicks Shinsoo (`1101001`) on Ereve (`130000000`), live Java opens the `Send_NPC_TALK` (`0x0130`) dialog (`"Don't stop training. Every ounce of your energy is required to protect the world of Maple...."`), whereas Go's script bridge errors out and `handleNPCTalk` falls back to sending only `Send_STAT_CHANGED` (`EnableActions`) with no dialog. By contrast, `scripts/npc/1102002.js` (Kiridu, pure `cm.sendOk`) matches live Java 100% byte-for-byte.
- **Reproduce:** run `go test -v -run TestGoldenDiffLiveJava/ereve_shinsoo ./internal/parity/...` against the live Java server: `phase npc_talk` shows Java `S->C: [NPC_TALK STAT_CHANGED]` vs Go `S->C: [STAT_CHANGED]`.
- **Suggested fix:** register `constants.game.GameConstants` (including `getJobBranch`) in `Java.type` shims and expose `isCygnus()` on the `cm.getPlayer()` script player binding.

## N-1: MapleString is ASCII — non-ASCII runes are lossy (by design, documented)

- **Status:** noted, not a bug. Found by `internal/invariants/TestStringCodec` (rapid).
- **Where:** `internal/net/packet` WriteMapleString / ReadLengthPrefixedString.
- **Behaviour:** a non-ASCII rune (e.g. "À", "ǅ") round-trips to "?" — the codec
  is ASCII/latin1, matching the Java `writeString`. v83 GMS data is ASCII, so this
  is in-domain. The property generators were narrowed to ASCII (the valid domain)
  rather than treating this as a defect.
- **Action:** none. Recorded so a future non-English locale has a known starting point.

## F-9: golden diff is sensitive to live mob-respawn state (test-harness, not a product bug)

- **Status:** fixed in `d6e7baa` (PQ commit) + current. Found running `TestGoldenDiffLiveJava/cygnus_training_mob_attack`.
- **Symptom:** the `enter` phase diverges: Java sends 23 `SPAWN_MONSTER`/`SPAWN_MONSTER_CONTROL`
  pairs, Go sends 24; and the 24th spawn's payload differs by one byte.
- **Cause:** map `130010100` has **24** mob spawns in the assets. Go spawns all 24. The live Java
  server spawns 23 because one mob was killed in earlier play and is on its `mobtime` respawn
  timer. The harness compares spawn packets positionally, so a live-count difference misaligns
  every later spawn and produces false divergences.
- **Verdict:** **Go is correct** (24 == asset count); the Java server reflects live state.
- **Fix:** added `internal/parity/normalize_test.go` with spawn-normalization helpers:
  - `normalizeMobSpawns` sorts consecutive SPAWN_MONSTER/SPAWN_MONSTER_CONTROL packets by
    mob ID so a count difference does not misalign the rest of the sequence.
  - `compareSpawnPayloadsByMobID` compares spawn payloads by matching mob IDs (not position).
  - `filterNonSpawn` strips spawn packets from the opcode-sequence comparison.
  - `assertGoSpawnCountMatchesAssets` hard-checks Go's count against the map asset data.
  - `GOLDEN_STRICT=1` env var re-enables strict ordered comparison for a freshly-restarted
    Java server.
  Modified `diffPhase` in `golden_diff_test.go` to use the normalization pipeline.
