# Deploying on Railway

The Go server is a good fit for Railway — one static binary, ~43 MiB idle — with three things to
get right: **the database**, **the game data**, and **two TCP ports**. This guide covers all three,
plus the constraints you cannot configure away.

> **Read this first.** A MapleStory server speaks a raw binary protocol over **two TCP ports**
> (login, then a channel). Railway gives each port a *separate TCP proxy on a **random public
> port***. That is workable — the login server tells the client where the channel is, and the Go
> server can be told what to advertise — but it means clients must reach two proxy endpoints, and
> you may not pick the numbers.

## 1. What Railway provides vs. what you need

| Need | Railway | Notes |
|---|---|---|
| MySQL | ✅ a MySQL service | use its **private** URL from the Go service |
| One always-on replica | ⚠️ must force `numReplicas: 1` | the login→channel handoff is **in-process**; never scale out |
| Login port | ✅ a TCP proxy on 8485 | random public port |
| Channel port | ✅ a second TCP proxy on 7585 | random public port |
| Game data (~188 MB JSON) | ⚠️ you supply it | see step 4 |
| HTTP | ✅ | only the admin page, if enabled |

Railway load-balances TCP connections **randomly across replicas with no stickiness**. A game
session is stateful, so `numReplicas` must stay **1** — `railway.json` pins it.

## 2. The repository is ready

`railway.json` builds the committed `Dockerfile` and runs `/voyaged -all`. Nothing to configure in
the image; everything is environment.

## 3. Services

Create these in one Railway project:

### a. MySQL

Add **MySQL** from the service list. Copy its connection details into a DSN:

```
mysql://…        →   user:password@tcp(mysql.railway.internal:3306)/railway
```

`database.ParseDSN` accepts the Go driver form (`user:pass@tcp(host:port)/dbname`). Point the Go
server at the **private** host (`…railway.internal`) so traffic stays on the private network.

### b. The Go server

Deploy this repo as a service. Then:

**Environment**

| Variable | Value | Why |
|---|---|---|
| `VOYAGE_DB` | `user:pass@tcp(mysql.railway.internal:3306)/railway` | the MySQL service |
| `VOYAGE_ADMIN_PASSWORD` | a long random string | creates the `admin` account + admin page |
| `ASSETS_PATH` | `/assets` | where the game data is (step 4) |
| `VOYAGE_HOST` | the **channel** TCP proxy host | what the login tells clients the channel is at |
| `VOYAGE_CHANNEL_ADVERTISE_PORT` | the **channel** TCP proxy port | the public channel port (not 7585) |

**Two TCP proxies** (Settings → Networking → TCP Proxy, the CLI, or the API):

```sh
railway tcp-proxy create --service voyage-go --port 8485   # login
railway tcp-proxy create --service voyage-go --port 7585   # channel
railway tcp-proxy list   --service voyage-go
```

Each returns a `domain:port`. Set `VOYAGE_HOST` and `VOYAGE_CHANNEL_ADVERTISE_PORT` from the
**channel** proxy, and note the **login** proxy for step 5. The server listens on 8485/7585; the
public numbers are different and are only what you advertise.

**One channel.** A TCP proxy forwards one port, so with `VOYAGE_CHANNEL_ADVERTISE_PORT`
set only channel 1 of world 0 is served and listed. More channels need a host where
their consecutive ports can all be reached.

**Restarts.** The admin page's Restart starts a new process in place; Railway's
`ON_FAILURE` policy only has to cover crashes.

**Scripts.** Attach a volume at `/assets` (step 4) so the game data survives deploys.

## 4. Game data — the one thing you must supply

The server reads the **JSON** the extractor writes (map, item, mob, skill, string, etc.). It never
opens the PNGs or MP3s — those are for the client:

| | Size |
|---|---:|
| Full extracted assets (JSON + PNG + sound) | ~3.8 GB on disk |
| **JSON only — all the server needs** | **~188 MB** |

So for a server-only deployment, ship just the `.json` files plus the `.img` directory tree:

```sh
# from your extracted assets folder
rsync -a --include='*/' --include='*.json' --exclude='*' \
      ~/voyage-monorepo/voyage-assets/ ./server-assets/
du -sh ./server-assets            # ~188 MB
```

Put that under the volume mounted at `/assets` (upload over SSH, or have the service pull it at
start). The layout must keep the top-level folders the provider expects:
`Map/`, `String/`, `Etc/`, `Mob/`, `Skill/`, `Item/`, `Npc/`, `Quest/`, `Reactor/`, `Character/`…

> The PNGs and sounds are still needed by the **web client**, which is a separate service that
> serves the full assets to browsers. Only the game server can run on the trimmed tree.

## 5. Reaching it

| From | Address |
|---|---|
| Login | `shuttle-….proxy.rlwy.net:<login proxy port>` |
| Channel | advertised automatically via `VOYAGE_HOST` + `VOYAGE_CHANNEL_ADVERTISE_PORT` |

The **Voyage web client** is a Node service; deploy it as its own Railway service and set, in its
`conf/client.conf`:

```toml
Relay.Servers = "goserver=<login-proxy-host>:<login-proxy-port>"
```

The relay dials the login proxy; the login replies with the channel proxy address; the relay dials
that next. No other client change is needed.

## 6. Verify

```sh
railway logs --service voyage-go
# INFO login server listening addr=[::]:8485
# INFO channel server listening world=0 channel=1 addr=[::]:7585
```

Then a raw handshake to the login proxy should return the 16-byte hello:

```sh
nc -vz <login-proxy-host> <login-proxy-port>
```

Log in through the web client and create a character; it persists in Railway's MySQL and survives
redeploys.

## 7. Constraints worth knowing before you commit

- **One replica only.** Random TCP load balancing plus an in-process login→channel handoff means a
  second replica breaks logins. Keep `numReplicas: 1`.
- **Public ports are random** and you cannot set them. That is fine because the login advertises
  the channel, but it does mean the endpoint numbers can change if you recreate a proxy — update
  `VOYAGE_HOST` and `VOYAGE_CHANNEL_ADVERTISE_PORT` when they do.
- **TCP proxies are per-plan** and may be count-limited in your workspace.
- **No custom domain / TLS on TCP proxies.** Game traffic is raw MapleStory framing, which is fine
  for this protocol (no TLS), but you cannot serve it on your own hostname.
- **Assets are large.** 188 MB of JSON is fine on a volume; do not try to bake the 3.8 GB tree into
  the image.
- If you would rather not fight random TCP ports, a small VPS with the
  [side-by-side compose](SIDE-BY-SIDE.md) or plain `docker run` keeps the standard 8484/7575 ports.
