# Task 67 — Bot API: the /api/bots endpoints on the Go admin server

**You own ONLY:** `admin/bots.go` and `admin/bots_test.go`. Do not touch other files
(except report bugs in docs/FINDINGS.md). Two other agents are concurrently writing
`admin/page.go` and `cmd/voyaged/main.go` + `server/login/`.

**Shared skeleton already in `admin/` (do not redefine these):**
- `type Server struct` (in `admin/admin.go`): fields you use:
  - `s.cfg Config` (`s.cfg.BotKey` = BOT_API_KEY; `s.cfg.Password`, `s.cfg.AssetsDir`)
  - `s.db *sql.DB` (use `s.db` for all SQL)
  - `s.tokens *Tokens` — `s.tokens.Mint(accountID int32) (token string, untilMs int64)`
  - `s.rt Runtime` — MAY BE NIL. If non-nil, `s.rt.OnlineCharacters() []LiveCharacter` gives
    online characters (`LiveCharacter{ID, Name, ...}`) for `online`/`channel` fields and for
    the "is the bot in the game?" checks. If nil, treat online state from the DB `loggedin`
    column (`online` = `loggedin > 0`, `channel` = 0).
  - `s.log *slog.Logger`
  - helpers on Server: `s.failAllowed(m, ip, tries, lock)`, `s.failNote(m, ip, lock)`,
    `s.failClear(m, ip)` — pass `s.botFails` as `m`.
  - package funcs: `writeJSON(w, code, v)`, `writeErr(w, code, msg)`, `readBody(r)`,
    `clientIP(r)`, `digestHex(s)`, `equalDigest(a, b)`.

**Java reference (the spec — read it all first):**
`~/voyage-monorepo/apps/Voyage-Server/src/main/java/net/server/admin/BotApi.java` (674 lines).
SQL schema: `src/main/resources/db/tables/003-inventory.sql` (inventoryitems +
inventoryequipment exact column names), `004-skill.sql`, `002-character.sql`,
`026-bot-accounts.sql` (accounts.bot column already exists on the live DB).
`DefaultDates` (used in newAccount for birthday/tempban defaults) — find its class
via grep and port its values.

**Routes** (`route` passed in is `/bots`, `/bots/accounts`, `/bots/token`, `/bots/setup`,
with `r.Method`):
1. If `s.cfg.BotKey == ""` → 404 `{"error":"Bots are off: the server has no bot key."}`.
2. Auth: 5 tries per 60s lock on `s.botFails` by `clientIP` → 429
   `"Too many wrong keys. Wait a minute."`. Header `X-Voyage-Bot-Key` (trimmed),
   SHA-256 constant-time compare via `digestHex`/`equalDigest` → 401 `"Wrong bot key."`.
   On success clear the IP's failures.
3. Dispatch (`method + " " + route`) with EXACT Java JSON shapes and error strings
   (Java throws IllegalArgumentException with a message that AdminServer turns into
   HTTP **400** with `{"error": msg}` — so return 400 with the exact same message text!):
   - `GET /bots` → `list()`: `{ "accounts": [ {id, name, gender, loggedIn,
     characters: [{id, name, level, job, map, world, gender, online, channel}]} ], "online": N }`
     Order accounts by id, characters by id, accounts with no characters included.
   - `POST /bots/accounts` → `newAccount`: `{name, gender}` name 4–12 alnum,
     gender 0 or 1; password = `"!"` + hex(32 random bytes), birthday/tempban from
     DefaultDates, tos=1, bot=1; on duplicate name 400
     `"There is already an account called <name>."`; returns `{id, name}`.
   - `POST /bots/token` → `token`: `{account}` (id or name) → must be a bot account
     (else 400 `"There is no bot account <x>."`); `tok, until := s.tokens.Mint(aid)` →
     `{account: aid, token: tok, until: until}`.
   - `DELETE /bots/accounts` → `deleteAccount`: `{account}`; refuse if logged in or
     in game with Java's exact messages; remove the character rows the way Java does
     (read deleteAccount: it calls Character.deleteCharacter SQL cleanup — port its
     cleanup queries by reading `client/Character.java` deleteCharacter or the
     equivalent, at minimum deleting from inventoryitems, inventoryequipment via
     inventoryitemids, skills, queststatus/questprogress or characters — check Java),
     then `DELETE FROM accounts WHERE id = ? AND bot = 1`; returns `{ok: true, characters: N}`.
   - `POST /bots/setup` → `setup`: `{character, ...}` — port ALL of BotApi.setup:
     - character by id (number) or name (string); must be bot=1 else 400
       `"There is no bot character <which>."`; refuse if logged in / in game
       (Java: `"That bot is logged in: log it out first."`).
     - fields: `level` (1..200, also `exp = 0`), `job` (0..2218, must exist in job table —
       port valid job ids using `character` package `Job` enum or the job id set),
       `str`/`dex`/`int`/`luk` (4..32767, SQL column `` `int` ``), `maxHp` (50..30000, hp=maxhp),
       `maxMp`, `ap`, `sp` (sp may be a string or number in Java — read it), `meso`,
       `map` (map must exist; also sets spawnpoint 0 — read Java for exact spawnpoint rule),
       `face`, `hair`, `skin` (validate against Character.wz or Item.wz the way Java does).
     - `skills`: map `{skillid: level}` (validate level 0..maxLevel) or replace/clear per Java;
       writes `skills` table with masterlevel = skilllevel (read Java lines ~655-665 for exact values).
     - `equipped`: list of item ids worn in the right slots (negative positions from
       slotOf(itemId, true), overall-vs-bottom conflict rule, ≤ 24 items per tab).
     - `items`: list of `{id, count}` (stackable count 1..30000, equips count 1, ≤24 per tab).
       Equips get an `inventoryequipment` row and link `inventoryequipmentid`? Read
       `003-inventory.sql` AND `client/inventory/manipulator/` + `Character.saveToDB` for how
       `inventoryitems` and `inventoryequipment` relate (the FK column on inventoryitems or the
       position!). Also default stats for equips come from Item.wz (`characterData` / the
       EquipFactory) — read BotApi.java lines ~470-674 carefully for the exact item insert SQL!
     - Execute updates in a transaction; return `{ok: true, character: cid}`.
4. Item id ranges determine InventoryType (equip vs use vs setup vs etc vs cash):
   find `InventoryType.getByType` / `ItemId.isEquip` in Java and port it so items land in
   the right tab with the right slot range.

**Tests** (`admin/bots_test.go`):
- Fake `*sql.DB` via `sqlmock`? NO new deps — instead run against the REAL MySQL if
  reachable (`root@tcp(127.0.0.1:3307)/voyage`), creating THROWAWAY bot accounts with
  distinctive names (`tgbot…`) and characters, cleaning them all up in t.Cleanup; skip if DB
  unreachable. NEVER touch non-bot accounts.
- Also unit-test pure logic (auth lockout 5-tries→429, bad key 401, disabled 404, name regex,
  gender validation, slotOf mapping) without a DB.
Commit as `admin: Bot API (/api/bots routes)`.
