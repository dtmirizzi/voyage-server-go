# Railway — the full definition

Everything needed to run the stack on Railway: **one bucket, one MySQL, three services**.
This file is the source of truth; the per-service build files it names live beside it.

```text
                 ┌──────────────────────────────────────────┐
   browser ──HTTP──►  voyage-client  (Node, :3000, /ws)      │
                 │        │  /ws relay dials the login proxy │
                 │        ▼                                  │
   browser ──TCP──►  login proxy ──► voyage-server-go   (:8485)     │
                 │        │              └► :7585 (channel)   │
                 │        └────────────► voyage-java (:8484)  │
                 │                       └► :7575-7577        │
                 │   voyage-server-go / voyage-java ──► MySQL        │
                 │   all three ──► Storage Bucket (S3)        │
                 └──────────────────────────────────────────┘
```

## Files that make it work

| Path | Role |
|---|---|
| `tools/upload-assets.sh` | packages the assets into two tarballs and uploads them to the bucket |
| `Dockerfile.railway` (Go) | static binary on alpine + `s5cmd`, fetches the pack on first boot |
| `docker/railway-entrypoint.sh` (Go) | `s3://…/packs/… tgz` → `/assets`, then `exec /voyaged "$@"` |
| `.railway/railway.ts` (Go repo) | partial `goserver`: the service, its volume, the MySQL and the bucket |
| `.railway/railway.ts` (monorepo) | partial `monorepo`: the Java and client services and their volumes |
| `apps/Voyage-Server/Dockerfile.railway` | jar on a JRE, **no bundled MySQL**, same fetch entrypoint |
| `apps/Voyage-Server/docker/railway-entrypoint.sh` | fetches the pack, then `java -jar` |
| `apps/Voyage-Client/Dockerfile.railway` | node + `s5cmd` + `gosu`; fetch then drop to uid 1000 |
| `apps/Voyage-Client/docker/railway-entrypoint.sh` | fetches assets **and writes `conf/client.conf` from env** |

> `Server.AssetsDir`, `Relay.Servers` and `Server.Port` are **TOML-only** in the client — there is
> no env var for them. That's why the client entrypoint rewrites `conf/client.conf`. `ASSETS_DIR`,
> `RELAY_SERVERS` and `PORT` are read by that script, not by the app.

## 0. Declaring the project

There is **no YAML** and no docker-compose equivalent. Railway's two options:

| | File | Scope | Status |
|---|---|---|---|
| Config as Code | `railway.json` / `railway.toml` | one service's deployment | **deprecated** — new services cannot opt in; ignored from 2027-01-01 |
| Infrastructure as Code | `.railway/railway.ts` | a whole environment | **GA** (`.py` / `.go` are beta mirrors) |

So the project is declared in `.railway/railway.ts`, one file per repository, each with a
named partial (the services live in two repos):

```sh
npm install railway                    # the CLI evaluates the file
railway login && railway link
railway config plan                    # preview, safe
railway config apply                   # confirm
```

**What IaC covers:** services (source, Dockerfile, env, replicas, healthcheck), MySQL and
other database helpers, volumes + mounts, buckets (region, CORS, expiry rules), custom
domains, canvas groups, and the variables policy.

**What it does not cover** — these stay manual/CLI, and are `preserve()`d in the files so
`apply` never clobbers them:

- **TCP proxies.** The four game ports cannot be expressed. Create them once:
  `railway tcp-proxy create --service voyage-server-go --port 8485`.
- **Generated Railway domains.** Deliberately excluded from IaC; create the client's with
  `railway domain --service voyage-client`.
- **Bucket credentials.** Set them via the bucket's Credentials → Add to Service.

> Config as Code and IaC cannot manage the same service. If you already created a service
> with a `railway.json`, `railway config plan` refuses until it is migrated
> (`railway config migrate`) or that file is deleted.

## 1. Bucket

Create **Bucket** on the canvas (region is permanent). Then give each service credentials:
bucket → **Credentials → Add to Service**, access **Read-only** for all three (none of them
writes to the bucket).

Or reference manually:

```env
AWS_ACCESS_KEY_ID=${{assets.READ_ONLY_ACCESS_KEY_ID}}
AWS_SECRET_ACCESS_KEY=${{assets.READ_ONLY_SECRET_ACCESS_KEY}}
AWS_ENDPOINT_URL=${{assets.ENDPOINT}}          # https://t3.storageapi.dev
AWS_REGION=${{assets.REGION}}                  # auto
AWS_S3_BUCKET_NAME=${{assets.BUCKET}}          # BUCKET, never RAILWAY_BUCKET_NAME
```

## 2. Upload the packs

```sh
brew install awscli                       # once
export AWS_ACCESS_KEY_ID=…  AWS_SECRET_ACCESS_KEY=… \
       AWS_ENDPOINT_URL=https://t3.storageapi.dev \
       AWS_S3_BUCKET_NAME=<the BUCKET value>
tools/upload-assets.sh                    # ~45 MB + ~2.0 GB
```

Produces and uploads:

| key | contents | size |
|---|---|---|
| `packs/voyage-server-assets.tgz` | JSON only (`.img.json`) | ~45 MB |
| `packs/voyage-client-assets.tgz` | JSON + PNG, no audio | ~2.0 GB |

Both are verified by file list, not `tar --exclude` (bsdtar and GNU tar disagree on whether
`*` crosses `/`, which silently leaves PNGs in the server pack).

## 3. Services

| Service | Repo | Root dir | Build | Ports |
|---|---|---|---|---|
| **mysql** | — | — | Railway MySQL plugin | 3306 (private) |
| **voyage-server-go** | `voyage-server-go` | `/` | `Dockerfile.railway` | 8485, 7585, 8586 |
| **voyage-java** | `voyage-monorepo` | `apps/Voyage-Server` | `Dockerfile.railway` | 8484, 7575–7577, 8585 |
| **voyage-client** | `voyage-monorepo` | `apps/Voyage-Client` | `Dockerfile.railway` | 3000 (HTTP) |

All three volumes are mounted where the entrypoint looks (`/assets`, `/voyage-assets`) and are
populated once — later deploys skip the download because `Map/` exists.

### voyage-server-go

```env
VOYAGE_DB=user:pass@tcp(mysql.railway.internal:3306)/railway   # NOTE: not mysql:// — go-sql-driver form
VOYAGE_ADMIN_PASSWORD=<long random>       # also fixes "the admin server is off"
ASSETS_PATH=/assets
PACK_KEY=packs/voyage-server-assets.tgz
PORT=8586                                 # Railway's HTTP domain routes to this
ADMIN_PORT=8586
VOYAGE_HOST=<channel TCP proxy host>
VOYAGE_CHANNEL_ADVERTISE_PORT=<channel TCP proxy port>
```

### voyage-java

```env
DB_HOST=mysql.railway.internal
DB_URL_FORMAT=jdbc:mysql://%s:3306/railway
ASSETS_PATH=/assets
PACK_KEY=packs/voyage-server-assets.tgz
ADMIN_PORT=8585
ADMIN_PASSWORD=<long random>
HOST=<channel TCP proxy host>             # YAML setting, still required
CHANNEL_ADVERTISE_HOST=<channel TCP proxy host>
CHANNEL_ADVERTISE_PORT=<channel TCP proxy port>
```

`CHANNEL_ADVERTISE_*` comes from the patch in `Channel.java`: without it the server tells
clients `HOST:7575`, which is not the public port, and they hang on "connecting to channel".
The Go server has the same thing as `VOYAGE_HOST`/`VOYAGE_CHANNEL_ADVERTISE_PORT`.

**One port (Go).** A TCP proxy forwards one port, so with `VOYAGE_CHANNEL_ADVERTISE_PORT` set
every world and channel is served by the one channel port (7585 here), and each client is taken
to the channel it chose.

**Restarts (Go).** The admin page's Restart starts a new process in place; a restart policy only
has to cover crashes.

**Do not deploy the repository's `./Dockerfile`** — it is `mysql:8.4.0` + Java and starts its own
database. On Railway that is a second MySQL that loses its data on every redeploy.

### voyage-client

```env
PORT=3000
ASSETS_DIR=/voyage-assets
RELAY_SERVERS=<go-or-java login proxy host>:<login proxy port>
PACK_KEY=packs/voyage-client-assets.tgz
```

`RELAY_SERVERS` becomes `Relay.Servers` in `client.conf`. Use `host:port` — non-8484 login ports
are already allowed (`portAllowed` in `server.js`).

## 4. Networking

**HTTP**: the client needs a public domain (Railway generates one). The admins do too, if you
want them reachable — set `PORT` to the admin's port (`8586` / `8585`) so Railway routes there.

**TCP proxies**, one per game port you want reachable:

```sh
railway tcp-proxy create --service voyage-server-go   --port 8485   # login
railway tcp-proxy create --service voyage-server-go   --port 7585   # channel
railway tcp-proxy create --service voyage-java --port 8484   # login
railway tcp-proxy create --service voyage-java --port 7575   # channel 1
```

Each returns `host:port` on a **random public port**. Feed the *channel* proxy into
`VOYAGE_HOST`+`VOYAGE_CHANNEL_ADVERTISE_PORT` (Go) or `CHANNEL_ADVERTISE_*` (Java), and the
*login* proxy into the client's `RELAY_SERVERS`. If you recreate a proxy the numbers change —
update those variables.

## 5. Verify

```sh
railway logs --service voyage-server-go
# railway: fetching game data s3://…/packs/voyage-server-assets.tgz
# railway: game data ready (197M)
# INFO login server listening addr=[::]:8485
# INFO channel server listening world=0 channel=1 addr=[::]:7585
```

Then: open the client, log in, create a character. It persists in Railway's MySQL across
redeploys, and the second deploy shows no download because the volume is warm.

## 6. Constraints

- **One replica per game service.** Railway TCP load-balances without stickiness and the
  login→channel handoff is in-process. `railway.json` pins `numReplicas: 1`.
- **Public TCP ports are random and unpickable.** The advertise variables are how you cope.
- **A volume belongs to one service.** Two game servers ⇒ two volumes ⇒ two downloads of the
  same 45 MB pack. That is the price of not sharing a filesystem.
- **Buckets are private** — no public URL. Serve via presigned URLs (302) or proxy. Bucket egress
  is free; *service* egress is not, so never proxy sprite traffic through the client.
- **2.19 GB client assets** need a volume large enough on your plan; the client also *writes*
  the sheet cache (307 MB) to `cache/`.
- The first boot is slow: ~2 GB download, then the client builds spritesheets
  (the log line `Sheets ready: N files … in Ns`).
- If two random TCP ports and a per-service copy of the assets is too much friction, a small VPS
  with `docker-compose.side-by-side.yml` keeps 8484/7575 and one asset tree.
