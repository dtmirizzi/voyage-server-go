# Task 69 — Bot token login + wiring the Go admin server into voyaged

**You own ONLY:** `server/login/*`, `cmd/voyaged/main.go` (and a new
`cmd/voyaged/adminrt.go` if you choose to implement `admin.Runtime`). Do NOT touch
`admin/` (two other agents are writing `admin/bots.go` and `admin/page.go` in parallel).

**Goal:** a bot service pointed at the Go server can log bots in with a one-use token.

**1. Token verification in login (`server/login/password.go` and config):**
In `login.Config` add:
    // BotTokens verifies a one-use bot token. Port of BotApi.useToken in Java.
    BotTokens interface{ Use(accountID int32, token string) bool }
In `password.go` the current code has:
    match := passwordWrong
    if !account.Bot {
        if match, err = checkPassword(account.Password, password); err != nil { return 0, err }
    }
Change the `account.Bot` branch to Java's behavior (`client/Client.java` lines ~680-688):
    - if `s.srv.cfg.BotTokens != nil && s.srv.cfg.BotTokens.Use(account.ID, password)`:
      mirror Java's `loginok = 0`: set `s.hwid = hwid`, `s.loginAttempts = 0` and
      `return loginOK, nil` (Java's bot branch sets loginok=0 directly, bypassing the TOS=23 branch).
    - else: `s.loggedIn = false; s.hwid = hwid; return loginWrongPassword, nil` (Java loginok = 4).
Non-bot accounts keep the existing password flow unchanged.
Add a unit test with a fake `BotTokens` verifying: valid token → loginOK (and token consumed
via Use), wrong token → loginWrongPassword, nil BotTokens → bot cannot log in, non-bot accounts
unaffected. Look at how `password.go` is tested in `server/login/` (fake session/store) and match.

**2. Wiring in `cmd/voyaged/main.go` (+ optional `cmd/voyaged/adminrt.go`):**
- Build `adminTokens := admin.NewTokens()` in `run()` (or `main`) so ONE store is shared by the
  login server and the admin HTTP server.
- In `loginConfigFromEnv` (or right where login.Config is built in `serveLogin`), set
  `cfg.BotTokens = adminTokens` (pass `adminTokens` into `serveLogin` from `run()` — small,
  local signature change in main.go; update `cmd/voyaged` tests if they call `serveLogin`).
- Start the `admin` HTTP server alongside login (in `-login` and `-all` modes) using
  `admin.ConfigFromEnv(admin.DefaultConfig())`, with dev defaults in `-all` so nothing
  collides with the Java admin running on 8585:
    - Port default: if `ADMIN_PORT` is unset, use **8586** in `-all` mode (Java admin uses 8585).
      Also honor `VOYAGE_ADMIN_PORT` if set (our existing scripts use it).
    - Password: if `ADMIN_PASSWORD` unset, use `VOYAGE_ADMIN_PASSWORD` (then existing
      `VOYAGE_ADMIN_PASSWORD=... ./bin/voyaged -all` enables the admin server automatically).
    - BotKey: `BOT_API_KEY` env (via `admin.ConfigFromEnv`).
    - Open an admin DB pool: `sql.Open("mysql", database.DSNFromEnv())` (import
      `github.com/go-sql-driver/mysql` blank identifier if needed — it's already a dependency),
      ping with a short timeout (warn and disable DB-backed routes if unreachable, or pass
      db anyway — `admin.New` handles nil `*sql.DB` but not a non-pinging `*sql.DB` cleanly? Just pass the `db` from `sql.Open` and let it pool; close it on ctx done).
    - Call `admin.New(acfg, db, adminTokens, rt, slog.Default()).Start(ctx)` in the `servers`
      goroutine list of `run()` (so it starts and stops with the others).
    - `rt`: pass nil OR implement a minimal `admin.Runtime` in `cmd/voyaged/adminrt.go` (do
      not edit `server/channel/` — another wave isn't there, but keep edits minimal).
      Passing nil is fine and keeps this change small; `admin` routes are nil-safe for `rt`.
- Tests in `cmd/voyaged/` covering the env resolution helper for admin config (port default
  8586 in `-all`, VOYAGE_ADMIN_PORT override, ADMIN_PASSWORD / VOYAGE_ADMIN_PASSWORD fallback,
  BOT_API_KEY).

Run `go build ./...` and `go test ./server/login/ ./cmd/voyaged/` (note: `admin/` package has
concurrent agents adding files — `go build ./...` may transiently fail on their incomplete
edits; don't touch their files, retry or build just your packages if blocked).
Commit as `login+admin: bot token auth and admin server wiring`.
