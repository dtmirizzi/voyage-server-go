# Findings

Parity bugs found in review that need a fix by the package's owner. Each entry has
steps to reproduce it. Smaller observations are in the review log of
[QUALITY.md](QUALITY.md). When fixing one, add a regression test and set its status.

## F-1: character list is misaligned for a job 2001 (Evan) character

- **Status:** open. Found in Pass 2 at `dd0998d`.
- **Where:** `hasSPTable` in [`server/login/packets.go`](../server/login/packets.go) (line 272).
- **Java:** `constants/game/GameConstants.java:hasSPTable` returns true for `EVAN` (2001),
  `EVAN1` (2200) and `EVAN2` to `EVAN10` (2210 to 2218). The Go function leaves out 2001.
- **Effect:** `addCharStats` writes the SP of a 2001 character as a 2-byte number where Java
  writes a table (1 byte when all SP is 0). Every later field of the `CHARLIST` packet is
  shifted. The web client also expects the table for 2001
  (`Voyage-Client/src/net/proto.js:hasSpTable`), so it misreads the rest of the list,
  including any characters after this one.
- **Reach:** no character creator makes a 2001, but the GM command `job 2001` does
  (`client/command/commands/gm2/JobCommand.java`). The login goldens only have a 2211.
- **Reproduce:** in a test in `server/login`:

  ```go
  c := database.Character{ID: 1, Name: "evan", Level: 1, Job: 2001, SP: make([]int, 10)}
  p := charList([]database.Character{c}, 2, 3).Bytes()[2:]
  _, err := testclient.ParseCharList(p)
  // len(p) is 147, Java's is 146
  // err: packet: ReadInt(4) at position 146 is outside a packet of 147 bytes
  ```

  With job 2200 or 2210 the same code gives 146 bytes and parses.
- **Suggested fix:** use `character.Job.HasSPTable`, which has all eleven jobs, and drop the copy.
  `character/job_test.go` has no case for `Evan` (2001) either; add one.

## F-2: `data.GetFloat` does not truncate as Java does, which changes map spawn rates

- **Status:** open. Found in Pass 2 at `dd0998d`.
- **Where:** `GetFloat`, `GetFloatDefault` and `GetFloatPathDefault` in
  [`data/lookups.go`](../data/lookups.go) (line 80 on).
- **Java:** `provider/DataTool.java:getFloat` returns `(float) (long) value` for JSON data when
  `USE_UNITPRICE_WITH_COMMA` is on, and the shipped `config.yaml` has it on. So Java reads a
  `mobRate` of 1.5 as 1, 0.8 as 0 and 1.9999979734420776 as 1.
- **Effect:** the Go functions of the same name return the fraction. The doc comment says so and
  points to `GetFloatTruncated`, but the default is the one that differs from Java, and there is no
  truncating variant that takes a path. All of Java's callers of `getFloat` are affected:
  `MapFactory` (`mobRate`, `recovery`), `LifeFactory` (`firstAttack`) and `MonsterStatFetcher`.
- **Reach:** nothing at `dd0998d` calls them, but `gamemap/map.go` (`0883396`, committed to `master`
  during this review) does, for `mobRate` and `recovery`, and its test uses a `mobRate` of 1.5.
  In the extracted assets 2,334 of the 5,261 maps with a `mobRate` have a fractional one, 357 of
  them below 1. No map has a fractional `recovery`.
- **Reproduce:**

  ```go
  n, _ := data.Parse([]byte(`{"mobRate": 1.5000001192092896, "low": 0.7999999523162842}`), "x.img")
  data.GetFloat(n.Child("mobRate")) // 1.5000001, Java 1
  data.GetFloat(n.Child("low"))     // 0.79999995, Java 0
  ```

- **Suggested fix:** make `GetFloat*` truncate, and give the exact read the special name. Until
  then `gamemap` should use `GetFloatTruncated(info.Child("mobRate"), def)`.

## F-3: `spawnPlayer` hardcodes stance `0` and foothold `0` for already-present players

- **Status:** open. Found in Pass 3 at `c9eef33` (originated in `8506df5`, still present after `2ed1003`).
- **Where:** `Server.spawnPlayer` in [`server/channel/packets.go`](../server/channel/packets.go) (lines 847–854).
- **Java:** `tools/PacketCreator.java:spawnPlayerMapObject` (lines 1975–1989) writes `(pos.x, pos.y-42)`,
  stance `6`, and foothold `0` when `enteringField` is true, and writes `chr.getPosition()`,
  `chr.getStance()`, and `chr.getStandingFh()` when `enteringField` is false (showing existing map
  occupants to a newcomer).
- **Effect:** `handleMovePlayer` (`2ed1003`) updates `Player.Stance` and `Player.Foothold`, but
  `spawnPlayer` ignores both fields and always writes `stance = 0` and `foothold = 0` when
  `entering == false`. A newcomer joining a map sees already-present players facing right and
  ungrounded (falling off slopes or ladders until they move again).
- **Reproduce:** in a test in `server/channel`:

  ```go
  evan, _ := ts.enter(t, 20, 200)
  evan.send(moveRequest(t, 365, -32, walkPath)) // sets Stance=3, Foothold=42
  spouse, _ := ts.enter(t, 21, 210)             // receives SPAWN_PLAYER(entering=false) for Evan
  // In the SPAWN_PLAYER packet for Evan, the 3 bytes after WritePos(at) are 00 00 00
  // instead of 03 2a 00 (stance=3, foothold=42).
  ```

- **Suggested fix:** when `!entering`, set `stance = int(p.Stance)` and write `p.Foothold` instead of `0`.
  Add a regression test asserting that a player entering after another has moved receives the mover's
  updated stance and foothold in `Send_SPAWN_PLAYER`.

## F-4: `enterWorld` performs blocking disk I/O and JSON parsing while holding global `Server.mu`

- **Status:** open. Found in Pass 3 at `c9eef33` (originated in `8506df5`).
- **Where:** `session.enterWorld` ([`server/channel/enterworld.go`](../server/channel/enterworld.go),
  lines 85–156), `Server.enterMap` (lines 160–170), `Server.sendQuestTimers` (lines 202–209),
  `Server.wornEquips` ([`server/channel/packets.go`](../server/channel/packets.go), lines 944–966),
  and `Assets.Equip` / `Assets.Quest` ([`server/channel/assets.go`](../server/channel/assets.go),
  lines 63–107).
- **Invariant violated:** [`server/channel/server.go`](../server/channel/server.go) line 58 states
  `mu sync.Mutex // guards what follows, and the players; nothing waits while holding it`.
- **Effect:** While holding `srv.mu`, `enterWorld` calls:
  1. `srv.enterMap(p)` → `srv.spawnPlayer` → `srv.addCharEquips` → `srv.wornEquips` → `srv.data.Equip(id)`.
     On any cold equip ID, `Assets.Equip` acquires `Assets.equips.mu` and reads + parses
     `Character/<dir>/0<id>.img.json` synchronously from disk.
  2. `srv.sendQuestTimers(p, now)` → `srv.data.Quest(q.ID)`. On first call, `Assets.quests()`
     (`sync.OnceValues`) synchronously reads and parses both `Quest/Check.img.json` and
     `Quest/QuestInfo.img.json` (~6 MB of JSON) from disk.
  Every movement broadcast, chat message, whisper, autosave snapshot, and login across all channels
  in the world stalls on `srv.mu` until disk I/O and JSON decoding complete.
- **Reproduce:** supply a `GameData` implementation whose `Equip` or `Quest` method blocks on a channel
  while a player enters a map with another occupant (or with a timed started quest); concurrently send
  `Recv_MOVE_PLAYER` from an unrelated player on another map — the move handler blocks on `srv.mu.Lock()`
  until `GameData` returns.
- **Suggested fix:** pre-warm `p`'s equipped `EquipInfo` (or compute `wornEquips` during `prepare`/before
  locking `srv.mu`, as `enterWorld` already does for `charInfo`, `Notes`, and `TakeParcelNotice`) and
  pre-resolve `QuestInfo` for started timed quests before acquiring `srv.mu`. Additionally, consider
  pre-loading `Quest/Check.img` and `Quest/QuestInfo.img` in `OpenAssets` (or decoupling `onceMap` I/O
  from `Server.mu`).

## F-5: Concurrency audit — cross-goroutine `Player` mutations, unguarded `GMLevel` read, and split chat state

- **Status:** open. Found in Pass 3 concurrency audit at `c9eef33` (spanning `8506df5` and `a78699c`).
- **Where & Violations:**
  1. **Cross-goroutine mutation of `Buddy.Channel`** — `Server.tellBuddies`
     ([`server/channel/enterworld.go`](../server/channel/enterworld.go), lines 180–191): Session B's
     goroutine (in `enterWorld` and `leaveWorld`) iterates `srv.players` and directly mutates
     `me.Channel = channel` on Player A's `o.Buddies` entry. Guarded by `srv.mu` today (no Go data race),
     but violates single-goroutine player ownership.
  2. **Cross-goroutine mutation of `Player.equipsChecked` and `Equip.Wearing`** — `Server.wornEquips`
     ([`server/channel/packets.go`](../server/channel/packets.go), lines 944–966): When Session B enters a
     map, `enterMap` calls `srv.spawnPlayer(p, o, false)` on Session B's goroutine, which mutates
     `o.equipsChecked = true` and `it.Equip.Wearing = true` on Player A. Again guarded by `srv.mu` today,
     but violates player ownership.
  3. **Unguarded read of `p.Char.GMLevel`** — `session.handleChat`
     ([`server/channel/chathandler.go`](../server/channel/chathandler.go), line 128) reads
     `p.Char.GMLevel` without `srv.mu`, whereas `chatPlayerAdapter.GMLevel()` (line 244) acquires
     `srv.mu`. Race-free today only because nothing mutates `GMLevel` post-login; will become a live
     data race as soon as `!setgm` or any GM command modifies `GMLevel` from another session.
  4. **Torn `/find` snapshot across two lock acquisitions** — `chat.handleFind`
     ([`chat/whisper.go`](../chat/whisper.go), lines 91–92) calls `target.MapID()` then `target.Position()`
     through [`server/channel/chathandler.go`](../server/channel/chathandler.go) (lines 270–283), each
     acquiring and releasing `srv.mu` separately. Once map changes are wired, `/find` can pair a player's
     new map ID with their old map's coordinates.
  5. **Split state and growing lock web in `chathandler.go`** — [`server/channel/chathandler.go`](../server/channel/chathandler.go)
     (lines 22–50) stores per-player `hidden`, `whiteChat`, `inCashShop`, `expDisabled`, `chalkboard`,
     and `lastSpam` in a global weak-pointer map (`playerChatStates`) guarded by `playerChatMu` +
     `playerChatState.mu`, separate from `Player` and `Server.mu`. As a result, `moveplayer.go` and
     `packets.go:spawnPlayer` cannot see `hidden` or `chalkboard`, and the channel server now has 6
     distinct mutexes (`Server.mu`, `Player.save.mu`, `Handoff.mu`, `playerChatMu`, `playerChatState.mu`,
     `serverChatMu`/`serverChatState.mu`) plus `Assets` locks — recreating the lock-web pattern Phase 7
     is designed to eliminate.
- **Reproduce:**
  - *Violation 1 & 2:* log in Player A (with Player B as mutual buddy and worn equips) on map `130020000`,
    then log in Player B on the same map; observe Session B's goroutine mutating `playerA.Buddies[0].Channel`
    and `playerA.equipsChecked` inside `enterWorld`.
  - *Violation 3:* add a concurrent writer mutating `p.Char.GMLevel` under `srv.mu` while Session A sends
    `Recv_GENERAL_CHAT`; `go test -race` reports a data race at `chathandler.go:128`.
  - *Violation 4:* concurrently update `p.Map` and `p.Position` together under `srv.mu` while another
    session sends `/find`; `WhisperFindResult` can observe `(newMapID, oldPosition)`.
- **Proposed fix pattern:**
  - *Short term (mutex discipline, before Phase 7):*
    - Move `wornEquips` evaluation into `session.prepare` (on Player A's own goroutine before joining
      `srv.players`) so `spawnPlayer` only performs read-only rendering.
    - Read `GMLevel()` through the `srv.mu`-guarded helper in `handleChat` (line 128).
    - Add a single `Location() (mapID int32, pos packet.Point)` snapshot method under `srv.mu` for `/find`.
    - Move `playerChatState` fields directly onto `Player` (guarded by `Server.mu` alongside `Position`,
      `Stance`, `Foothold`) and `mutedMaps` onto `Server`/`Map`, deleting the global `weak.Pointer` tables.
  - *Phase 7 (actor model per `docs/PLAN.md`):*
    - Make each session/player goroutine the sole writer of its own `Player` state (mailbox channel for
      cross-player events such as buddy online/offline updates, whispers, and GM commands), and give each
      active map its own actor goroutine owning the map's occupant list and broadcast loop. Autosaves
      request a deep-copied snapshot over the player's mailbox channel rather than locking `Server.mu`.

## F-6: Exported `channel.Store` interface leaks unexported `characterUpdate` parameter

- **Status:** open. Found in Pass 3 at `c9eef33` (introduced in `a78699c`).
- **Where:** `Store.SaveCharacter` in [`server/channel/store.go`](../server/channel/store.go) (line 30)
  and `characterUpdate` in [`server/channel/save.go`](../server/channel/save.go) (line 48).
- **Effect:** `channel.Store` is an exported interface accepted by `channel.New`, but its
  `SaveCharacter(ctx context.Context, u characterUpdate) error` method references an unexported struct
  type. No external package (such as `package quality` or out-of-package integration tests) can
  implement `channel.Store` without embedding `*channel.DB` (which nil-panics on save without a live
  MySQL pool).
- **Reproduce:** create a type in any external package (e.g. `package quality`) attempting to satisfy
  `channel.Store` and pass it to `channel.New`; the Go compiler rejects it because `characterUpdate`
  cannot be named outside `package channel`.
- **Suggested fix:** export `CharacterUpdate` (with accessor fields or opaque value) or have
  `SaveCharacter` take `*character.Character` (a snapshot copy) so external packages can implement
  `channel.Store`.

