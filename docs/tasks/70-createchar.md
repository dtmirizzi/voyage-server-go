# Task 70 — LOGIN character creation and name check (the missing handlers)

**You own:** `server/login/*` and `database/*` (additive — do not change existing
exported signatures). Another agent works in `server/channel/changemap.go` and
`parity/` — stay in `server/login/` and `database/`.

**Bug (user-visible, severe):** on the Go login server you cannot create a new
character. `server/login/handlers.go` does not register `Recv_CREATE_CHAR` or
`Recv_CHECK_CHAR_NAME` — its own comment says "Still to come are creating characters
and checking a name; their packets are ignored." And `session_test.go` (~line 324)
has a test asserting `Recv_CREATE_CHAR` is ignored — update that test to expect real
handling instead.

**What the real client sends (GROUND TRUTH — the Voyage web client):**
Read `~/voyage-monorepo/apps/Voyage-Client/src/net/login.js` methods `checkName`
and `createChar`, and `src/net/opcodes.js` and `src/net/proto.js` `readCharEntry`.
- `checkName(name)` sends `C.CHECK_CHAR_NAME` with `.string(name)` and expects
  `S.CHECK_CHAR_NAME` → read exact fields the client reads in `login.js`.
- `createChar` sends `C.CREATE_CHAR`:
  `.string(name).int(job).int(face).int(hair).int(hairColor).int(skin)
   .int(top).int(bottom).int(shoes).int(weapon).byte(gender)`
  and expects `S.ADD_NEW_CHAR_ENTRY` or `S.DELETE_CHAR_RESPONSE`; on success first
  byte after opcode must be `0`, followed by `readCharEntry` (the exact char-entry
  layout `readCharEntry` in `proto.js` parses — Go's `charList` already writes
  entries via `charEntry`; REUSE the same entry writer function so createChar
  produces the identical bytes as an entry in `charList`!).
  On failure it sends `addNewCharEntryFailed(status)` (Java's opcode — find which
  opcode Java uses: check `PacketCreator.addNewCharEntryFailed` vs the client's
  `S.ADD_NEW_CHAR_ENTRY` / `S.DELETE_CHAR_RESPONSE` — `login.js` expects
  `ADD_NEW_CHAR_ENTRY` with first byte != 0 OR `DELETE_CHAR_RESPONSE`! Read both
  Java's `PacketCreator.addNewCharEntryFailed` and `login.js` and make the response
  satisfy the REAL CLIENT: send whatever Java sends if the client handles it, or
  match what the client parses so failure is not a timeout).

**Java behavior to port:**
- `net/server/handlers/login/CheckCharNameHandler.java`: `name` → `charNameResponse(name, !Character.canCreateChar(name))` — port `canCreateChar` (name length 4–13 or what `Character.canCreateChar` checks — read it! plus banned-word/name-in-use check via DB `characters` table).
- `net/server/handlers/login/CreateCharHandler.java`:
  `name` string, then 9 ints (`job, face, hair, haircolor, skincolor, top, bottom, shoes, weapon`), then `byte gender`.
  - job 0 → `NoblesseCreator.createCharacter` (Knights of Cygnus, job 1000)
  - job 1 → `BeginnerCreator.createCharacter` (Explorer, job 0)
  - job 2 → `LegendCreator.createCharacter` (Aran, job 2000)
  - other → failed(9)
- Port the creators:
  `client/creator/CharacterFactory.java`, `CharacterFactoryRecipe.java`,
  `novice/BeginnerCreator.java`, `novice/NoblesseCreator.java`, `novice/LegendCreator.java`.
  Read them all: starting level 1, str/dex/int/luk defaults, AP, HP/MP max, meso,
  starting map & spawnpoint (Noblesse starts on Maple Island / Ereve — the exact map id
  from `NoblesseCreator`), starting items (like `ItemId.BEGINNERS_GUIDE`), and
  equipped items from top/bottom/shoes/weapon placed at the right equipment slots
  (read `CharacterFactory.java` — how it equips items and what stats equips get
  from Item.wz data via the `data` provider or DB).
- Slots check: account has `characterslots` (e.g. 3); count existing characters on
  this account + world → if full, status < 0 → failed(9). Name taken/not allowed →
  status -1 → failed(0x1E) (Java's code: `addNewCharEntryFailed(0x1E)`).
- DB insert: write `characters` row (and `inventoryitems` + `inventoryequipment` for
  starting gear/guide items) transactionally via Go's database/sql so it is visible
  to `charList` immediately. Reuse `character.InsertCharacterSQL` if it fits.
  All new tests use THROWAWAY account rows (insert a test account in setup, delete
  it + its characters/items in t.Cleanup) against the real MySQL at
  `root@tcp(127.0.0.1:3307)/voyage` (skip cleanly if unreachable) plus pure unit tests.

**Also verify `ACCEPT_TOS` and automatic registration** for brand-new accounts:
a brand-new username via `LOGIN_PASSWORD` with `AutomaticRegister: true` — test the
full flow new user → (TOS if 23) → serverlist → charlist (empty, slots 3) →
checkName → createChar (job 0, and job 1) → charlist (1 character with the right
map/job/level/name) → works end to end with no leftover packets.

Commit as `login: port CHECK_CHAR_NAME and CREATE_CHAR` — explicit git add of your
files only.
