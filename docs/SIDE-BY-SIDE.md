# Running side by side with the Java server

This runs the Go server **beside** the Java server, both on the same MySQL and the same assets, so
one web client can log in to either. It is the setup the parity and benchmark work assumes.

```
                 ┌──────────────────────────────┐
  browser :3000  │  voyage-client (web + relay) │
                 └───────────┬──────────────────┘
            8484 │           │ 8485                    ← login ports
        ┌────────▼───────┐   │   ┌──────────────────┐
        │ voyage-server  │   └──▶│ voyage-go        │
        │ (Java)         │       │ (Go)             │
        │ + MySQL :3306  │◀──────│  shares the DB   │
        │ channels 7575- │  DB   │ channel 7585     │
        │        7577    │       └──────────────────┘
        └────────────────┘
```

| Service | Port(s) | Where |
|---|---|---|
| Java login | 8484 | `voyage-server` container |
| Java channels | 7575–7577 | `voyage-server` container |
| Java admin page | 8585 | `voyage-server` container |
| **MySQL** | **127.0.0.1:3307** | published by `voyage-server` (container 3306) |
| **Go login** | **8485** | `voyage-go` container |
| **Go channel** | **7585** | `voyage-go` container |
| Web client + relay | 3000 | `voyage-client` container |

## 1. Prerequisites

- The Java stack running, which also brings up MySQL:

  ```sh
  cd ~/voyage-monorepo/apps/Voyage-Server
  docker compose up -d          # needs .env with VOYAGE_ASSETS and VOYAGE_ADMIN_PASSWORD
  docker compose ps             # wait for "Up" and a healthy login
  ```

- The extracted assets folder (from your own `.wz` files — see the
  [Voyage WZ Extractor](https://github.com/comcad/Voyage-Wz-Extractor)). Both servers read it.

- The web client running:

  ```sh
  cd ~/voyage-monorepo/apps/Voyage-Client
  docker compose up -d
  ```

## 2. Start the Go server

```sh
cd ~/voyage-server-go
cp .env.side-by-side.example .env.side-by-side
$EDITOR .env.side-by-side          # set VOYAGE_ASSETS and VOYAGE_ADMIN_PASSWORD

docker compose -f docker-compose.side-by-side.yml \
               --env-file .env.side-by-side up -d --build
```

It reaches MySQL at `host.docker.internal:3307` (the Java container's published port) and the
assets at `/assets`. Wait for both listeners:

```sh
docker logs -f voyage-go
# INFO login server listening addr=[::]:8485
# INFO channel server listening world=0 channel=1 addr=[::]:7585
```

### Running it as a local binary instead

If you would rather not containerise the Go server:

```sh
go build -o bin/voyaged ./cmd/voyaged
VOYAGE_DB='root@tcp(127.0.0.1:3307)/voyage' \
VOYAGE_ASSETS="$HOME/voyage-monorepo/voyage-assets" \
VOYAGE_ADMIN_PASSWORD=changeme \
  ./bin/voyaged -all
```

## 3. Point the web client at both servers

Edit `~/voyage-monorepo/apps/Voyage-Client/conf/client.conf`:

```toml
# host:port is the LOGIN port; 8484 is the default, so Java needs no suffix.
Relay.Servers = "gameserver=host.docker.internal, goserver=host.docker.internal:8485"
```

Restart the client container so it picks up the change:

```sh
cd ~/voyage-monorepo/apps/Voyage-Client && docker compose restart
```

The relay must reach the Go login as `host.docker.internal:8485` (the compose file already adds the
`host-gateway` mapping). The client asks the login server for the channel address, so the Go
server's `VOYAGE_CHANNEL_PORT` (7585) is what the relay dials next — no extra client config.

## 4. Verify

- `curl -s http://localhost:3000/servers.json` → `["gameserver","goserver"]`
- The login screen shows both names; picking `goserver` logs in to Go, `gameserver` to Java.
- The account and character you make exist in **both** (one shared database). A character walked
  on one server appears where it logged off when you open it on the other.

## Troubleshooting

| Symptom | Cause / fix |
|---|---|
| `goserver` missing on the login screen | the client container was not restarted, or `Relay.Servers` still lacks the entry |
| Go container exits: `dial tcp … connect: connection refused` | the Java stack (and its MySQL on 3307) is not up yet, or `VOYAGE_DB` host is wrong |
| `ENOTFOUND host.docker.internal` | the client container lacks the `host-gateway` mapping; `docker compose up -d` in `apps/Voyage-Client` re-adds it |
| Login works, but entering a channel hangs | the Go channel port 7585 is not published, or `VOYAGE_CHANNEL_PORT` on the Go server does not match what the login advertises |
| Both servers fight over an account | that is the anti-multiclient check working — log out of one before logging into the other |
