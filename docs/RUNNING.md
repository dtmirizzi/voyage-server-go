# Running Voyage-Go with the Web Client

This guide explains how to run `voyaged` (login + channel) alongside the
dockerized Java server and the Voyage web client (`localhost:3000`), documents
every port and environment variable, and records live verification results
including current gaps in side-by-side relay routing.

---

## Ports Table

| Service | Host / Bind | Port(s) | Notes |
|---|---|---|---|
| Voyage web client + WS relay | `voyage-client` container | `3000` | Browser UI (`http://localhost:3000`), `/servers.json`, `/ws` relay |
| MySQL (`voyage` DB) | `voyage-server` container | `127.0.0.1:3307` | Mapped to container `3306`; `root`, empty password |
| Java login server | `voyage-server` container | `8484` | Standard MapleStory v83 login port |
| Java channel servers (World 0, Ch 1–3) | `voyage-server` container | `7575–7577` | `7575 + (ch - 1) + world*100` |
| Java admin page | `voyage-server` container | `8585` | Optional HTTP admin UI |
| **Go login server (`voyaged -all`)** | Host `[::]` | **`8485`** | Dev default (override: `VOYAGE_LOGIN_PORT`) |
| **Go channel server (`voyaged -all`)** | Host `[::]` | **`7585`** | Dev default, inside relay's `7575–7699` range (override: `VOYAGE_CHANNEL_PORT`) |

---

## Running the Stack

### 1. Side-by-side with Java (dev mode)

Keep the Java server container running (it also hosts MySQL on `127.0.0.1:3307`):

```sh
# From ~/voyage-monorepo/apps/Voyage-Server
docker compose up -d

# From ~/voyage-monorepo/apps/Voyage-Client
docker compose up -d
```

Build and run the Go server (login on `:8485`, channel 1 of world 0 on `:7585`):

```sh
go build -o bin/voyaged ./cmd/voyaged
./bin/voyaged -all
```

By default, `-all`:
- Connects to MySQL at `root@tcp(127.0.0.1:3307)/voyage` (`VOYAGE_DB` overrides).
- Resolves extracted assets in order: `VOYAGE_ASSETS` → `ASSETS_PATH` → `../voyage-assets` → `~/voyage-monorepo/voyage-assets`.
- Listens on login `:8485` and channel `:7585` so it does not conflict with the Java server on `8484`/`7575–7577`.

### 2. Go alone on standard ports (for unmodified web client)

Because the web client relay hardcodes login port `8484` (see **Relay & Port Gaps** below),
running the Go server on the standard ports requires a standalone MySQL (not the
combined `voyage-server` container, since stopping it stops MySQL) and:

```sh
VOYAGE_DB="root@tcp(127.0.0.1:3307)/voyage" \
VOYAGE_LOGIN_PORT=8484 \
VOYAGE_CHANNEL_PORT=7575 \
./bin/voyaged -all
```

With `conf/client.conf` pointing `Relay.Servers = "goserver=host.docker.internal"`,
the browser connects cleanly to `8484` and migrates to `7575`.

### What starting does to the database

As the Java server does before it lets anyone in, `voyaged -all` logs every account out,
marks every hired merchant closed, deletes coupon codes that expired more than 14 days
ago (`USE_CLEAR_OUTDATED_COUPONS`), and makes the name changes and world transfers that
wait. **Running it beside a Java server on one database, set `VOYAGE_SHARED_DB=1`.**

The admin page's Restart replaces the running process with a new one.

### Environment Variables

| Variable | Default | Purpose |
|---|---|---|
| `VOYAGE_DB` | `root@tcp(127.0.0.1:3307)/voyage` | MySQL DSN (`go-sql-driver/mysql` format) |
| `VOYAGE_ASSETS` | *(falls back to `ASSETS_PATH`, then `~/voyage-monorepo/voyage-assets`)* | Path to extracted `voyage-assets` folder |
| `ASSETS_PATH` | `../voyage-assets` | Java-compatible fallback for assets path |
| `VOYAGE_SCRIPTS` | `../apps/Voyage-Server/scripts`, seen from the assets folder | The Java server's scripts; without them NPCs do not talk |
| `VOYAGE_LOGIN_PORT` | `8485` with `-all` (`8484` with `-login`) | Login TCP listen port |
| `VOYAGE_CHANNEL_PORT` | `7585` with `-all`, else `7575` | Port of world 0's channel 1; channel C of world W listens on this + (C-1) + 100*W |
| `VOYAGE_CONFIG` | `./config.yaml` if there is one | The settings file, in the Java server's format; the environment overrides it |
| `VOYAGE_SHARED_DB` | *(empty)* | Set it when a Java server uses the same database: the startup changes to the database, below, are then left out |
| `VOYAGE_CLIENT_KEY` | *(empty = off)* | Enables `VOYAGEKEY` relay authentication on both login and channel |
| `VOYAGE_AUTOSAVE_INTERVAL` | `1h` (`0` disables) | Periodic character autosave interval |

### Client Key (`VOYAGEKEY`) Parity

Java's `ChannelServerInitializer` inherits from `ServerChannelInitializer`, which
installs `ClientKeyHandler` on **both** login and channel pipelines:
- When `AUTHENTICATED_CLIENT` is `true`, the connection must send `"VOYAGEKEY"` +
  2-byte LE length + UTF-8 key within 5 seconds before the hello packet is written.
- When `AUTHENTICATED_CLIENT` is `false`, hello is sent immediately and any
  unsolicited `VOYAGEKEY` preamble is stripped before the first encrypted packet.

Both `internal/server/login/clientkey.go` and `internal/server/channel/clientkey.go` + `session.go`
implement this exact behavior.

---

## Web Client Configuration (`conf/client.conf`)

In `~/voyage-monorepo/apps/Voyage-Client/conf/client.conf`:

```toml
Relay.Servers = "gameserver=host.docker.internal, goserver=host.docker.internal:8485"
```

Apply by restarting the client container:

```sh
docker compose -f ~/voyage-monorepo/apps/Voyage-Client/docker-compose.yml restart
```

---

## Live Verification Results (2026-12-26)

### 1. Client container startup & server selector

After updating `conf/client.conf` and restarting `voyage-client`:

```text
$ curl -fsS http://localhost:3000/servers.json
["gameserver","goserver"]
```

`voyage-client` startup log:

```text
Loaded config file /conf/client.conf
Building client bundle (Build.Obfuscate = false)...
Bundle built (2909.72 KB).
Voyage client on http://0.0.0.0:3000 (assets: /voyage-assets, customs: /voyage-assets/customs)
Game servers: {
  gameserver: 'host.docker.internal',
  goserver: 'host.docker.internal:8485'
}
Sheets ready: 10391 files.
```

Both `gameserver` and `goserver` appear on the browser login screen (`login-scene.js` / `login-ui.js` fetch `/servers.json`).

### 2. Go server startup (`./bin/voyaged -all`)

```text
2026/12/26 22:04:47 INFO login server listening addr=[::]:8485
2026/12/26 22:04:47 WARN the login server sends clients to another port than the channel's "sent to"=7575 channel=7585
2026/12/26 22:04:47 INFO channel server listening world=0 channel=1 addr=[::]:7585
```

### 3. Relay & port gaps discovered when attempting browser login to `goserver`

Probing the live `voyage-client` WebSocket relay (`/ws`) produced:

```text
CLOSE ws://127.0.0.1:3000/ws?server=goserver&port=8484 code=1011 reason=getaddrinfo ENOTFOUND host.docker.internal:8485
CLOSE ws://127.0.0.1:3000/ws?server=goserver&port=8485 code=1008 reason=port not allowed
MSG   ws://127.0.0.1:3000/ws?server=gameserver&port=7585 bytes=16 hex=0e00530001003146727ad95230789708
```

`voyage-client` container log:

```text
bridge host.docker.internal:8485:8484 getaddrinfo ENOTFOUND host.docker.internal:8485
```

**Root causes (two gaps, since FIXED in the Voyage-Client mono repo — see "Relay fix" below):**

1. **Voyage-Client relay does not support `host:port` or login port `8485`**:
   - `apps/Voyage-Client/server/serverconfigs.mjs:33` splits each `Relay.Servers` entry only on `=` (`name=host`) and passes `"host.docker.internal:8485"` verbatim as the TCP hostname to `net.connect(port, host)`, failing DNS lookup with `ENOTFOUND`.
   - `apps/Voyage-Client/src/ui/login/login-scene.js:833` and `login-ui.js:75` hardcode port `8484` when opening the login WebSocket.
   - `apps/Voyage-Client/server.js:40` enforces `const portAllowed = (p) => p === 8484 || (p >= 7575 && p <= 7699)`, closing `port=8485` with `1008 ("port not allowed")`.
   - *Fix needed in Voyage-Client*: parse optional `:loginPort` in `serverconfigs.mjs` (mapping `port === 8484` to the server's configured login port inside `server.js` when connecting) so the browser keeps requesting `port=8484` while the relay dials `host.docker.internal:8485`.
2. **Go login server's `SERVER_IP` packet hardcodes channel base port `7575`**:
   - `internal/server/login/config.go:137` (`channelAddr`) computes `basePort + channel - 1 + world*100` with unexported `const basePort = 7575`.
   - Even though the relay **does** allow port `7585` (`7575–7699`) — verified above by `ws://127.0.0.1:3000/ws?server=gameserver&port=7585` receiving Go's exact 16-byte v83 hello packet (`0e00 5300 0100 31 46727ad9 52307897 08`) — the login server sends `7575` in `Send_SERVER_IP` unless `internal/server/login.Config` gains a configurable channel port / base port.
   - *Fix needed in `internal/server/login`*: add a `ChannelBasePort` (or per-channel port override) field on `login.Config` so `cmd/voyaged -all` can advertise `7585` when running on dev ports.

### 4. Direct Go stack verification (bypassing the relay's 8484 lock)

- **Live `voyaged -all` login port (`127.0.0.1:8485`)**: dialing via `testclient.Dial` received the v83 hello (`version=83 patch="1" locale=8`) and verified live MySQL bcrypt auth against `accounts.name='admin'` (`reason=4` on intentionally wrong password).
- **Relay → live `voyaged -all` channel port (`host.docker.internal:7585`)**: `ws://127.0.0.1:3000/ws?server=gameserver&port=7585` connected from the `voyage-client` Docker container to the host Go channel server and received the exact 16-byte Maple v83 hello packet.
- **Full end-to-end session against live MySQL + real assets**:
  ```sh
  go test -v -count=1 -run TestEndToEndGoSession ./internal/testclient/...
  # PASS (0.60s): login -> serverlist -> charlist -> char_select -> server_ip ->
  #   channel migrate -> SET_FIELD -> movement broadcast -> map chat -> disconnect save
  ```

---

## Feature Status

### What Works Today

- **Crypto & framing**: MapleAES-256-OFB + Shanda + 4-byte headers (golden-verified byte-for-byte against `voyage-server.jar`).
- **Relay authentication**: `VOYAGEKEY` required & strip modes on both login and channel servers.
- **Login flow**: version handshake, password/bcrypt auth + auto-register, ToS, gender selection, PIN/PIC handling, server list, server status, character list, character selection (`SERVER_IP` handoff).
- **Channel enter-world**: HWID handoff verification, `PLAYER_LOGGEDIN`, `SET_FIELD` warp packet, map spawn/despawn broadcasts to other players on the same map.
- **Movement**: client movement path parsing, position/foothold/stance updates, `MOVE_PLAYER` broadcast to map neighbors.
- **Chat**: general map chat, whispers, group chat (buddy/party/guild/alliance), GM0 commands, chat logging.
- **Persistence**: dirty-tracked character state saves on disconnect and periodic autosave (`VOYAGE_AUTOSAVE_INTERVAL`) against the Java MySQL schema.
- **Data**: JSON asset provider (`internal/data/`) and direct-from-`.wz` provider (`internal/data/wzsrc/`, parity-verified across 364,681 nodes).

### Not Yet Implemented

- **Login**: character creation, character deletion, name availability check, view-all-characters screen.
- **Gameplay**: NPC conversations/scripting wiring on live channel, shops, inventory & equipment manipulation, portals/map warping, combat/skills/mob AI/drops, quests, parties/guilds/trade/Cash Shop/MTS.


---

## Relay fix (2026-12-26, later session)

The two gaps above are fixed in the mono repo's Voyage-Client
(`apps/Voyage-Client`): `serverconfigs.mjs` parses `host:port` entries,
`server.js` allows the configured login ports through `portAllowed` and serves
`/loginports.json`, and the login screens use the per-server port. Verified:
`ws://127.0.0.1:3000/ws?server=goserver&port=8485` relays to the Go login
server and returns its 16-byte hello packet. The browser login screen shows
both `gameserver` (Java, 8484) and `goserver` (Go, 8485).
