# Task 68 — Admin page API: the admin HTTP routes on the Go admin server

**You own ONLY:** `admin/page.go`, `admin/players.go`, `admin/page_test.go`, and
static assets under `admin/static/`. Do NOT touch `admin/admin.go`, `admin/tokens.go`,
`admin/bots.go`, or `admin/bots_test.go` (another agent owns those).

**Shared skeleton in `admin/` (already exists, do not redefine):**
- `Server` fields: `s.cfg` (`Config{Host, Port, Password, BotKey, ConfigPath, AssetsDir}`),
  `s.db *sql.DB`, `s.tokens *Tokens`, `s.rt Runtime` (**may be nil** — nil-safe everything),
  `s.log *slog.Logger`, `s.started time.Time`, `s.mu`, `s.sessions map[string]time.Time`,
  `s.adminFails map[string]failRec`, `s.logs []logLine`.
- Methods/helpers already written: `s.failAllowed(map, key, tries, lock)`,
  `s.failNote(map, key, lock)`, `s.failClear(map, key)`, `s.appendLog(level, text)`;
  funcs `writeJSON(w, code, v)`, `writeErr(w, code, msg)`, `readBody(r)` (1 MiB cap),
  `clientIP(r)`, `digestHex(s) [32]byte`, `equalDigest(a, b) bool`.
- `Runtime` interface (`admin/admin.go`): `OnlineCharacters() []LiveCharacter`,
  `StatusInfo() StatusInfo` (`Online`, `Since`, `Worlds []WorldStatus`, `Memory map[string]int64`),
  `Kick(name, reason string) bool`, `Notice(text string) int`, `Shutdown(restart bool)`.

**Java reference (read it):**
`~/voyage-monorepo/apps/Voyage-Server/src/main/java/net/server/admin/AdminServer.java`
(747 lines — THE port), `AdminSettings.java` (config.yaml editor — port the line-preserving
approach so comments/order survive), `AdminLog.java`, `AdminAccount.java`.
Static page files: `src/main/resources/admin/` (index.html, main.js, api.js, players.js,
admin.css — copy them into `admin/static/` and serve with `//go:embed static`, matching
Java's path filter: name must match `^[a-z]+\.(html|js|css)$`, `/` → `index.html`, correct
Content-Type, `Cache-Control: no-cache`, 404 `"Not here."` otherwise).

**Routes to implement in `handleAdminAPI(w, r, route)`** (`route` is after `/api`, e.g. `/login`):
- `GET /session` → `{"in": signedIn, "password": true}` (before header/sign-in checks).
- Non-GET requests must carry header `X-Voyage-Admin: 1`, else 403
  `{"error":"not from the admin page"}`.
- `POST /login` `{password}`: 5 tries / 60s lock by IP → 429 `"Too many tries. Wait a minute."`;
  constant-time SHA-256 digest compare against `s.cfg.Password` → 401 `"Wrong password."`;
  on success mint 32-byte random hex session id in `s.sessions` with 12h expiry, cookie
  `voyage_server_admin=<id>; HttpOnly; SameSite=Strict; Path=/; Max-Age=43200`, body `{"in":true}`.
- `POST /logout`: remove session from map, clear cookie (`Max-Age=0`), `{"in":false}`.
- All other routes: 401 `{"error":"Sign in."}` if session cookie not in `s.sessions` or expired.
- Then the switch on `method + " " + route` (unknown → 404 `{"error":"No such thing."}`; bad
  input from callers → 400 with `{"error": msg}`):
  - `GET /status` → `{online, since (epoch ms — Java STARTED = currentTimeMillis, so use
    s.started.UnixMilli()), players, bots, worlds: [{id, name, players, channels: [{id, players}]}],
    memory: {used, max}, assets, customs}`. If `s.rt != nil` use `s.rt.StatusInfo()` and
    `OnlineCharacters()`; otherwise derive from DB (`SELECT COUNT(*) FROM characters WHERE ...` or
    online count 0, one world id 0 name "Scania" with one channel). `bots` = count of online bot
    characters (query `SELECT COUNT(*) FROM characters c JOIN accounts a ON a.id=c.accountid
    WHERE a.bot=1 AND c.loggedin...` — Java `BotApi.online()` counts online bots; if rt!=nil count
    online bots via DB `loggedin>0`, else 0 is fine but prefer the DB count of `loggedin`).
  - `GET /players` → full port of `players(ex)` including query params (`q`, `status`,
    `world`, `job`, `gm`, `min`, `max`, `sort` (one of name/account/level/job/map/world/channel/
    status/seen), `dir` (asc/desc), `page`, `size` default 50 max 200), live overlay from
    `s.rt.OnlineCharacters()`, sorting and paging EXACTLY as Java (status order online→offline→banned),
    row keys: `name, account, level, job, map, mapName, world, channel, gm, online, banned,
    reason, seen, until, bot` and the top-level wrapper — READ the end of `players()` in Java
    for the exact top-level key names (`rows`/`total`/`page`/`pages`/`size` — read them, don't guess).
    Map names via `data` package or a lookup helper — keep simple (map id → name from assets
    String/Map or empty string if unavailable). Job names via `character.Job` or the Java `jobName`.
  - `POST /players/kick` `{name}` — online character via `s.rt.Kick(name, ...)` (Java sends
    sendPolice message `"You have been kicked from the server."` then drops connection); offline
    handling like Java (read `kick` — probably returns an error or ok false).
  - `POST /players/ban` `{name, reason, minutes}` (read Java `ban` for exact field names and
    validation bounds: permanent `banned=1` or timed `tempban` + `banned=0` with reason, TIMED_BAN_REASON=7),
    `POST /players/unban`, `POST /players/gm` `{name, level}` — port their SQL updates and
    live-player updates (when online, kick/disconnect as Java does).
  - `POST /accounts` `{name, password, ...}` — port `newAccount` (bcrypt via
    `golang.org/x/crypto/bcrypt` — already in go.mod; validate name/password rules from Java).
  - `GET /settings` / `PUT /settings` — `s.cfg.ConfigPath` YAML file (if empty, resolve
    `config.yaml` in cwd): port AdminSettings read/write (line-preserving key updates).
  - `GET /log?after=N` — `{"lines": [...]}` from `s.logs` with `N > after` (check AdminLog.after
    in Java for exact key `"lines"` vs other).
  - `POST /notice` `{text}` — `s.rt.Notice(text)` (nil-safe: 0 if nil).
  - `POST /control` `{action}` — `"restart"` or `"shutdown"`; answer `{"ok":true}` first, then
    `go s.rt.Shutdown(action == "restart")` after a tiny delay (Java's RESTART_CODE = 75); nil-safe.

**Tests** (`admin/page_test.go`):
- Use `httptest.NewServer(s.Handler())` with `s.cfg.Password = "testpass"`, `s.db` nil (and a
  second Server with a real DB only if `root@tcp(127.0.0.1:3307)/voyage` is reachable).
- Test: session flow (unauth 401, missing X-Voyage-Admin 403 on POST, wrong password 401,
  5 failures → 429, right password → cookie, authenticated GET /status, PUT/POST, logout),
  static page 200 + path filter rejects `../../etc/passwd` with 404, players filter/sort logic
  against DB rows only if DB present (throwaway rows, cleaned up). Never touch non-test rows.
Commit as `admin: admin page API and static assets`.
