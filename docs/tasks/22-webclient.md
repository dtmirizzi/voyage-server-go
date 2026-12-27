# Task 22 — the real web client on the Go server

**You own:** `docs/RUNNING.md` + a config change in
`~/voyage-monorepo/apps/Voyage-Client/conf/client.conf` (the ONE allowed edit
outside this repo: add the Go server to `Relay.Servers`) + `cmd/voyaged` wiring
if needed for ports.

**Goal:** the actual browser client (localhost:3000) logs into the GO server.

## Scope

1. Wire `cmd/voyaged` to run login + channel together against the real DB and
   real assets (env: VOYAGE_DB, VOYAGE_ASSETS or the JSON provider default path
   `~/voyage-monorepo/voyage-assets`): `-all` flag. Ports: login 8485, channel
   7585 in dev (do NOT fight the running Java server for 8484/7575).
2. The channel server must accept the relay's connection pattern: the client
   key packet (check `server/login/clientkey.go` — the channel needs the same
   first-packet handling; read the Java ChannelServerInitializer for whether
   the key is required on channel ports too, and match it).
3. Edit the web client conf (allowed): `Relay.Servers = "gameserver=host.docker.internal, goserver=host.docker.internal:8485"`
   — the login screen will offer both. (The channel relay uses ports 7575-7699
   by default — read `conf/client.conf.dist` Relay section + the client relay
   source to find how a non-default channel port range is configured for the
   goserver entry; if the relay only maps 7575-7699, run the Go channel on
   7585 anyway — inside that range — and document it.)
4. `docs/RUNNING.md`: how to run the full stack (Java + Go side by side, or Go
   alone), the ports table, the client conf change, and what works (login,
   enter world, movement, chat) vs what doesn't yet (NPCs, inventory, combat).
5. VERIFY yourself: start the Go stack, restart the client container
   (`docker compose restart` in apps/Voyage-Client), and confirm the browser
   login screen shows both servers; attempt a login to goserver with the admin
   account and record what happens (success/failure + logs) in RUNNING.md.
   If the browser login fails, debug: capture `docker compose logs` from the
   client relay + the Go server log, find the first mismatched packet, and fix
   it if it's in your scope; otherwise document the gap precisely.

Commit as `docs: running the Go server with the web client` (+ any voyaged wiring).
