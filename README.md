<div align="center">

<img src="docs/assets/banner.svg" alt="voyage-go" width="100%">

<br>

[![CI](https://github.com/dtmirizzi/voyage-server-go/actions/workflows/ci.yml/badge.svg)](https://github.com/dtmirizzi/voyage-server-go/actions/workflows/ci.yml)
[![coverage](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Fdtmirizzi%2Fvoyage-server-go%2Fmain%2Fdocs%2Fassets%2Fcoverage.json)](docs/assets/coverage.json)
[![handlers](https://img.shields.io/badge/handlers-167%2F167-brightgreen)](parity/coverage_test.go)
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
| Product-code test coverage | **~87%** (floor enforced in CI) |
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

Correctness here is a set of gates, not a feeling. Each runs in CI and fails the build when it
regresses:

1. **Handler coverage gate** — [`parity/coverage_test.go`](parity/coverage_test.go) parses the
   Java `PacketProcessor` registry and asserts every opcode has a Go dispatch case. It failed by
   design until the port was complete (134 → 0 missing).
2. **Golden-packet differential** — [`parity/golden_diff_test.go`](parity/golden_diff_test.go)
   runs scripted sessions against the **live Java server** and Go, then byte-diffs the streams
   with volatile fields (IVs, ids, timestamps) masked. Divergences become findings.
3. **Script corpus** — [`parity/script_corpus_test.go`](parity/script_corpus_test.go) executes
   all 1,916 Java-era JS scripts through the goja bridge and classifies every failure.
4. **Invariants** — [`invariants/`](invariants) holds property-based tests (round-trips,
   conservation, monotonicity) and a Bombadil-style temporal monitor (`always` / `eventually`).
5. **Coverage floor** — `make cover-floor` fails when *product* coverage drops; the floor only
   ratchets up.

## Coverage

Measured with `go test -coverprofile`; product code excludes the test/wiring packages
(`cmd/`, `testclient/`, `loadgen/`, `parity/`, `script/corpus.go`).

| Package | Coverage | | Package | Coverage |
|---|---:|---|---|---:|
| `movement` | 100% | | `data` | 86% |
| `crypto` | 99% | | `script` | 86% |
| `character` | 99% | | `gamemap` | 82% |
| `net/packet` | 99% | | `world` | 79% |
| `server/login` | 91% | | `server/channel` | 79% |
| `chat` | 90% | | `wz` | 76% |

Regenerate the badge with `make badge`; view the full profile with `make cover`.

## Benchmarks

Go-level microbenchmarks live beside the code (`*_bench_test.go`) and run with `make bench`.
Server-level throughput benchmarks live in [`loadgen`](loadgen).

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

See [`docs/BENCHMARK.md`](docs/BENCHMARK.md) for methodology, the side-by-side numbers against
the Java server, and exact reproduction commands.
<!-- BENCH:END -->

## Layout

| Path | Contents |
|---|---|
| `crypto/` | MapleAES-OFB + Shanda ciphers and `crypto/golden/` Java parity vectors |
| `net/packet/` `net/opcodes/` | Little-endian codec and the full Recv/Send opcode tables |
| `world/` `config/` `database/` | World/channel topology, config loader, MySQL access |
| `character/` `data/` `data/wzsrc/` `wz/` | Player model; JSON asset provider; raw `.wz` provider; PKG1 reader/writer |
| `gamemap/` `movement/` `chat/` `script/` | Maps & footholds; movement; chat & commands; goja scripting bridge |
| `server/login/` `server/channel/` | The two TCP servers and all packet handling |
| `testclient/` `loadgen/` `invariants/` `parity/` | Synthetic client, load generator, invariants, and the validation gates |
| `docs/` | Plan, quality discipline, findings, benchmark, roadmap, task specs |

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
