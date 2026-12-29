<div align="center">

<img src="docs/assets/banner.svg" alt="voyage-go" width="100%">

<br>

[![CI](https://github.com/dtmirizzi/voyage-server-go/actions/workflows/ci.yml/badge.svg)](https://github.com/dtmirizzi/voyage-server-go/actions/workflows/ci.yml)
[![coverage](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Fdtmirizzi%2Fvoyage-server-go%2Fmain%2Fdocs%2Fassets%2Fcoverage.json)](docs/assets/coverage.json)
[![handlers](https://img.shields.io/badge/handlers-167%2F167-brightgreen)](internal/parity/coverage_test.go)
[![race](https://img.shields.io/badge/race-clean-informational)](Makefile)
[![Go](https://img.shields.io/badge/go-1.26-00ADD8?logo=go)](go.mod)
[![license](https://img.shields.io/badge/license-AGPL--3.0-blue)](LICENSE)

**A full Go port of [Voyage-Server](https://github.com/comcad/Voyage-Server)** — a MapleStory
version 83 game server — validated packet-for-packet against the original Java it replaces.

</div>

---

## Status

Every packet handler the Java server registers is ported and dispatched in Go, proven by a
machine-checked coverage gate rather than by claim:

| Gate | Result |
|---|---|
| **Handler parity** (Java `PacketProcessor` vs Go dispatch) | **167 / 167** |
| Product-code test coverage | **~87%** with assets locally · ~81% in CI (asset-gated tests skip) |
| Test suite | 500+ tests across 22 packages, **race-clean** |
| Script corpus (all 1,916 JS scripts through the goja bridge) | 1,897 run — 0 API gaps |
| Golden-packet differential vs the **live Java server** | passing |
| Open findings | 0 |

> The port is *behaviorally* complete for everything the client can reach: login, character
> select, enter-world, movement, chat, NPC/quest scripting, combat, drops, inventory, social,
> economy (cash shop / MTS / player shops), party quests and the long tail of handlers. "Parity"
> means the two servers emit the same bytes for the same client actions — and that is tested.

## What this is

`voyage-go` is a from-scratch Go implementation that speaks the exact v83 wire protocol of
[Voyage-Server](https://github.com/comcad/Voyage-Server) (itself a fork of Cosmic → HeavenMS →
OdinMS). It exists to replace a ~139K-line Java + GraalVM server with a single static binary —
same MySQL schema, same assets, same protocol, same client — while fixing the concurrency model
and keeping a permanent record of correctness.

The Java server is kept running as the **oracle**: the test suite drives identical scripted
sessions against both and diffs every packet.

## Quick start

Requires **Go 1.26+** and (for integration tests) the game assets + MySQL.

```sh
# build and test
make build test test-race cover

# run the login server + one channel against a local MySQL + assets
VOYAGE_ASSETS=~/voyage-monorepo/voyage-assets \
VOYAGE_ADMIN_PASSWORD=changeme \
  ./bin/voyaged -all        # login :8485, channel :7585 (dev ports)

# benchmarks
make bench
```

The **Voyage web client** (`localhost:3000`) can point at the Go server alongside the Java one;
see [`docs/RUNNING.md`](docs/RUNNING.md).

## Running it

Three ways, from simplest to most involved:

| Setup | Guide |
|---|---|
| **Side by side with the Java server** (one MySQL, one client, both servers on the login screen) | [`docs/SIDE-BY-SIDE.md`](docs/SIDE-BY-SIDE.md) |
| **On Railway** (MySQL service, TCP proxies, trimmed 188 MB assets) | [`docs/RAILWAY.md`](docs/RAILWAY.md) |
| **Plain Docker** | `docker build -t voyage-go .` then `docker run` with `VOYAGE_DB`, `ASSETS_PATH`, `-v <assets>:/assets:ro` |

Side by side, in short:

```sh
# 1. the Java stack (it also hosts MySQL on 127.0.0.1:3307)
cd ~/voyage-monorepo/apps/Voyage-Server && docker compose up -d
# 2. the Go server beside it, on the same database and assets
cd ~/voyage-server-go && cp .env.side-by-side.example .env.side-by-side  # set the two values
docker compose -f docker-compose.side-by-side.yml --env-file .env.side-by-side up -d --build
# 3. point the web client at both, then restart it
#    Relay.Servers = "gameserver=host.docker.internal, goserver=host.docker.internal:8485"
cd ~/voyage-monorepo/apps/Voyage-Client && docker compose restart
```

The Go server then answers on login **8485** / channel **7585**, the Java one on 8484 / 7575–7577.

Environment the server reads:

| Variable | Meaning |
|---|---|
| `VOYAGE_DB` | MySQL DSN, e.g. `root@tcp(127.0.0.1:3307)/voyage` |
| `VOYAGE_ASSETS` / `ASSETS_PATH` | the extracted assets folder |
| `VOYAGE_ADMIN_PASSWORD` | creates the `admin` account and the admin page |
| `VOYAGE_LOGIN_PORT` / `VOYAGE_CHANNEL_PORT` | what to listen on |
| `VOYAGE_CHANNEL_ADVERTISE_PORT` | the channel port the login tells clients (behind a proxy) |
| `VOYAGE_HOST` / `VOYAGE_LANHOST` / `VOYAGE_LOCALHOST` | hosts the login hands out for the channels |
| `VOYAGE_CLIENT_KEY` | require the Voyage client's key preamble |

## Architecture

```
                       ┌──────────────────────────────────────────────┐
   client (web/TCP)    │  crypto: MapleAES-OFB + Shanda framing        │
        │              │  net/packet · net/opcodes                     │
        ▼              ├──────────────────────────────────────────────┤
   ┌─────────┐  8485   │  server/login    auth, PIC/PIN, list, handoff │
   │ voyaged │◀────────│  server/channel  world, maps, actors, combat  │
   │  -all   │  7585   │    ├── movement · chat · drops · inventory    │
   └────┬────┘          │    ├── script (goja: NPC / quest / portal)    │
        │               │    └── social · economy · party quests       │
        │               ├──────────────────────────────────────────────┤
        │               │  data (JSON assets)  ·  data/wzsrc (raw .wz) │
        │               │  wz (PKG1 reader/writer)  ·  gamemap         │
        │               └──────────────────────────────────────────────┘
        ▼
   MySQL (same schema as the Java server)   assets: extracted WZ JSON + PNG
```

**Static game data lives in the assets, never the DB.** Player state goes to MySQL through the
same schema the Java server uses, so a Go server can run against an existing Java database.

**Concurrency:** handler state is owned by one goroutine per session; other players' data is
read through the owner via a message inbox/envelope, not by shared mutation. See
[`docs/QUALITY.md`](docs/QUALITY.md) Pass 3 and finding F-5.

## The validation loop

Correctness here is a set of gates, not a feeling. Some run on every CI push; the ones that
need the Java reference or the extracted assets run locally and skip cleanly elsewhere.

| Gate | What it proves | Runs in CI? |
|---|---|---|
| **Handler coverage** — [`internal/parity/coverage_test.go`](internal/parity/coverage_test.go) | every Java-registered opcode has a Go dispatch case (167/167) | **yes** — compares against the committed [`internal/parity/java_handlers.txt`](internal/parity/java_handlers.txt) |
| **Coverage floor** — `make cover-floor` | product coverage never drops below the floor | **yes** |
| **Invariants** — [`internal/invariants/`](internal/invariants) | property round-trips, conservation, temporal `always`/`eventually` | **yes** |
| **Golden-packet differential** — [`internal/parity/golden_diff_test.go`](internal/parity/golden_diff_test.go) | byte-identical output vs the **live Java server** | no — needs the Java server on `127.0.0.1:8484`; skips without it |
| **Script corpus** — [`internal/parity/script_corpus_test.go`](internal/parity/script_corpus_test.go) | all 1,916 Java-era JS scripts run through the goja bridge | no — needs the Java `scripts/` folder; skips without it |
| **Java-drift check** — `TestJavaHandlerListMatchesSource` | the committed handler list still matches the Java source | local-only — needs `VOYAGE_JAVA_SRC` |

Details:

1. **Handler coverage** parses the committed list of opcodes the Java `PacketProcessor`
   registers and asserts each has a Go dispatch case. It failed by design until the port was
   complete (134 → 0 missing). When the Java checkout is present (`VOYAGE_JAVA_SRC`), a second
   test checks the committed list has not gone stale.
2. **Golden differential** runs scripted sessions against the live Java server and Go, then
   byte-diffs the streams with volatile fields (IVs, ids, timestamps) masked. Divergences become
   findings. Needs the Java server, assets and MySQL; skips otherwise.
3. **Script corpus** executes all 1,916 Java-era scripts through the goja bridge and classifies
   every failure. Needs the Java `scripts/` folder; skips otherwise.
4. **Invariants** holds property-based tests (round-trips, conservation, monotonicity) and a
   temporal monitor (`always` / `eventually`).
5. **Coverage floor** fails when *product* coverage drops; the floor only ratchets up.

Run the local-only gates with the Java reference present:

```sh
VOYAGE_JAVA_SRC=~/voyage-monorepo/apps/Voyage-Server \
  go test ./internal/parity/ ./internal/invariants/
```

## Coverage

Measured with `go test -coverprofile`; product code excludes the test/wiring packages
(`cmd/`, `internal/testclient/`, `internal/loadgen/`, `internal/parity/`, `internal/script/corpus.go`).

| Package | Coverage | | Package | Coverage |
|---|---:|---|---|---:|
| `movement` | 100% | | `data` | 86% |
| `crypto` | 99% | | `script` | 86% |
| `character` | 99% | | `gamemap` | 82% |
| `internal/net/packet` | 99% | | `world` | 79% |
| `internal/server/login` | 91% | | `internal/server/channel` | 79% |
| `chat` | 90% | | `wz` | 76% |

Regenerate the badge with `make badge`; view the full profile with `make cover`.

## Benchmarks

Go-level microbenchmarks live beside the code (`*_bench_test.go`) and run with `make bench`.
Server-level throughput benchmarks live in [`loadgen`](internal/loadgen).

<!-- BENCH:START -->
Hot paths on an Apple M4 Pro (Go 1.26, `-benchtime=200ms -benchmem`):

| Benchmark | Result |
|---|---:|
| Packet write (typical) | **81 ns/op** · 248 B · 5 allocs |
| Packet read (typical) | **52 ns/op** · 88 B · 3 allocs |
| Cipher — encode 64 B / 1 KB | 384 ns / 4.9 µs |
| Cipher — encode+decode 64 B / 1 KB | 769 ns / 9.9 µs |
| Movement parse (8-step path) | **174 ns/op** |
| Movement encode | 163 ns/op |
| WZ read `Base.wz` | 35 µs |
| Login flow, one client (synthetic, end to end) | **~10.5 ms** |

Server-level throughput (in-process stack, `loadgen`):

| Clients | Throughput | Move p95 | Login p95 | Errors |
|---:|---:|---:|---:|---:|
| 8 | 129 ops/s | 0.13 ms | 17.1 ms | 0% |
| 32 | 430 ops/s | 0.061 ms | 16.1 ms | 0% |
| 100 | **826 ops/s** | **0.024 ms** | 17.0 ms | **0%** |

See [`docs/BENCHMARK.md`](docs/BENCHMARK.md) for methodology and exact reproduction commands.

### Java vs Go (same load, same machine, same MySQL)

Measured with `loadgen` against the **live Java server** and the Go server, identical throwaway
accounts seeded into the shared database. Workload per client: `login → migrate → 40 moves → logout`.

**Baseline cost:**

| | Java server (JVM) | Go server | Ratio |
|---|---:|---:|---:|
| Idle memory | 787 MiB | **43 MiB** | **18× less** |
| Memory @ 200 clients | 789 MiB | **88 MiB** | **9× less** |
| Startup to serving | 1615 ms | **136 ms** | **12× faster** |
| Shipped artifact | 1.38 GB image | **25 MB binary** | ~55× smaller |

The MySQL both share (410 MiB) is excluded from the Java figure.

**Scaling** — 0% errors on both:

| Clients | Java ops/s | Go ops/s | Java move p99 | Go move p99 |
|---:|---:|---:|---:|---:|
| 50 | 156 | 157 | 0.16 ms | 0.18 ms |
| 100 | 307 | 307 | 0.14 ms | 0.17 ms |
| 200 | 550 | 521 | 0.11 ms | 0.18 ms |

**Reading it honestly:** throughput is a **tie** — this workload is paced and DB-bound, not
CPU-bound, so both scale linearly to at least 200 concurrent clients. Go's win is memory (9–18×),
boot time (12×), and shipping one static binary instead of a JVM container. That is the case for
self-hosting; it is not a raw-speed win.

<!-- BENCH:END -->

## Layout

| Path | Contents |
|---|---|
| `internal/crypto/` | MapleAES-OFB + Shanda ciphers and `internal/crypto/golden/` Java parity vectors |
| `internal/net/packet/` `internal/net/opcodes/` | Little-endian codec and the full Recv/Send opcode tables |
| `internal/world/` `internal/config/` `internal/database/` | World/channel topology, config loader, MySQL access |
| `internal/character/` `internal/data/` `internal/data/wzsrc/` `internal/wz/` | Player model; JSON asset provider; raw `.wz` provider; PKG1 reader/writer |
| `internal/gamemap/` `internal/movement/` `internal/chat/` `internal/script/` | Maps & footholds; movement; chat & commands; goja scripting bridge |
| `internal/server/login/` `internal/server/channel/` | The two TCP servers and all packet handling |
| `internal/testclient/` `internal/loadgen/` `internal/invariants/` `internal/parity/` | Synthetic client, load generator, invariants, and the validation gates |
| `docs/` | Plan, quality discipline, findings, benchmark, roadmap, **side-by-side** and **Railway** deployment guides |

## Conventions

- **Parity beats elegance.** Match the Java semantics exactly — byte order, unsigned widths,
  IV advancement, off-by-one lengths — then refactor once a gate covers it.
- Every ported symbol cites its Java source (file + method).
- `go test ./...`, `go test -race ./...`, `go vet ./...`, and `make lint` must be green.
- Commit style: `area: imperative summary` (`channel: wire movement`).

## License & attribution

Derivative of **Cosmic / HeavenMS / OdinMS** by way of
[comcad/Voyage-Server](https://github.com/comcad/Voyage-Server). The upstream server and this
port are licensed under the **GNU Affero General Public License v3.0** — see [LICENSE](LICENSE).
The OdinMS lineage that precedes it is likewise AGPL/GPL. If you run a modified version as a
network service, the AGPL requires you to offer the source to its users.

No game assets are included or distributed. Supply your own legally obtained v83 files; the
[Voyage WZ Extractor](https://github.com/comcad/Voyage-Wz-Extractor) turns them into the assets
folder this server reads.
