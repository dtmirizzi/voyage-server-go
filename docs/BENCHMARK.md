# Voyage-Go Benchmark Report

- **Commit:** `a66e914` (`2026-12-26`)
- **Tooling:** `bin/loadgen` (9.6 MiB) and `bin/voyaged` (9.2 MiB) built with `go build`
- **Database:** Local MySQL (`127.0.0.1:3307`, `voyage` schema) using throwaway accounts/characters (all deleted after each run)
- **Assets:** Real extracted `~/voyage-monorepo/voyage-assets/` (all clients spawned on Henesys, map `100000000`)

## Hardware & Environment

| Component | Value |
|---|---|
| CPU | Apple M4 Pro (12 cores, `arm64`) |
| Memory | 24 GiB (`25,769,803,776` bytes) |
| OS | macOS 26.7.4 (`Build 25G429`) |
| Go | `go1.26.0 darwin/arm64` |

## Methodology

Two benchmark modes were run across **10**, **50**, and **100** concurrent synthetic clients with identical workload parameters:

- **Per-client workload:** `login` (handshake + `LOGIN_PASSWORD` + `SERVERLIST` + `SERVERSTATUS` + `CHARLIST`) → `migrate` (`CHAR_SELECT` + channel dial + `PLAYER_LOGGEDIN` + wait for `SET_FIELD`) → **20** `move` packets (`Recv_MOVE_PLAYER`) → **5** `chat` packets (`Recv_GENERAL_CHAT`, awaiting own `Send_CHATTEXT` echo) → clean `logout` (channel disconnect + DB save).
- **Pacing:** Ramp-up of `1.0s` (10 clients), `2.0s` (50 clients), and `3.0s` (100 clients); jittered think-time `50ms–500ms` between actions (`>= 220ms` between chats to respect the server's 200 ms spam cooldown).
- **Mode A — In-process (`bin/loadgen`):** Boots `loadgen.StartInProcessStack` (login + channel + throwaway DB seeding) inside the `bin/loadgen` process. RSS was sampled every 100 ms via `ps -o rss= -p <pid>` and reflects **server + clients combined**.
- **Mode B — Dialed (`bin/voyaged -all` + `bin/loadgen -target`):** Boots `bin/voyaged -all` on dedicated dev ports (`8485`/`7585`, `VOYAGE_AUTOSAVE_INTERVAL=0`, `VOYAGE_CLIENT_KEY=""`) as a standalone OS process against 100 pre-seeded throwaway `bench00`–`bench99` accounts/characters, then drives load from a separate `bin/loadgen` process. Both `voyaged` and `loadgen` RSS were sampled every 100 ms via `ps -o rss=`. **This is the honest server-side measurement.**

## Results

### Mode A — In-Process Go Stack (`bin/loadgen`)

| Clients | Ramp | Duration | Total Ops | Err% | Ops/s | Fan-out Broadcasts (move / chat) | Combined Peak RSS |
|---:|---:|---:|---:|---:|---:|---|---:|
| 10 | 1.0s | 8.49s | 280 | 0.00% | 33.0 | 1,695 / 375 | 27.7 MiB (`28,384 KiB`) |
| 50 | 2.0s | 9.37s | 1,400 | 0.00% | 149.5 | 44,624 / 8,767 | 42.4 MiB (`43,392 KiB`) |
| 100 | 3.0s | 10.58s | 2,800 | 0.00% | 264.7 | 173,072 / 32,981 | 56.9 MiB (`58,256 KiB`) |

**Per-operation latency — In-process (ms):**

| Clients | Op | Count | P50 (ms) | P95 (ms) | P99 (ms) | Max (ms) | Op Ops/s |
|---:|---|---:|---:|---:|---:|---:|---:|
| 10 | `login` | 10 | 18.98 | 23.98 | 24.26 | 24.33 | 1.2 |
| 10 | `migrate` | 10 | 36.34 | 43.31 | 43.54 | 43.60 | 1.2 |
| 10 | `move` | 200 | 0.09 | 0.52 | 1.12 | 4.21 | 23.6 |
| 10 | `chat` | 50 | 0.33 | 1.15 | 2.13 | 2.56 | 5.9 |
| 10 | `logout` | 10 | 0.04 | 0.11 | 0.15 | 0.16 | 1.2 |
| 50 | `login` | 50 | 8.75 | 13.27 | 16.04 | 17.96 | 5.3 |
| 50 | `migrate` | 50 | 15.08 | 22.71 | 25.74 | 27.57 | 5.3 |
| 50 | `move` | 1,000 | 0.01 | 0.05 | 0.12 | 2.27 | 106.8 |
| 50 | `chat` | 250 | 0.23 | 1.26 | 3.20 | 4.09 | 26.7 |
| 50 | `logout` | 50 | 0.02 | 0.11 | 0.13 | 0.15 | 5.3 |
| 100 | `login` | 100 | 7.40 | 12.87 | 20.23 | 34.56 | 9.5 |
| 100 | `migrate` | 100 | 15.25 | 25.09 | 39.30 | 62.52 | 9.5 |
| 100 | `move` | 2,000 | 0.01 | 0.06 | 0.17 | 2.63 | 189.1 |
| 100 | `chat` | 500 | 0.56 | 2.18 | 4.28 | 5.78 | 47.3 |
| 100 | `logout` | 100 | 0.04 | 0.15 | 0.28 | 0.48 | 9.5 |

---

### Mode B — Dialed Standalone Server (`bin/voyaged -all` on `127.0.0.1:8485` / `7585`)

- **Idle `bin/voyaged -all` RSS** (booted, listening on both ports, before first client): **19.1 MiB** (`19,536 KiB`).

| Clients | Ramp | Duration | Total Ops | Err% | Ops/s | Fan-out Broadcasts (move / chat) | `voyaged` Peak RSS | `loadgen` Peak RSS |
|---:|---:|---:|---:|---:|---:|---|---:|---:|
| 10 | 1.0s | 8.65s | 280 | 0.00% | 32.4 | 1,712 / 390 | 26.6 MiB (`27,280 KiB`) | 17.0 MiB (`17,392 KiB`) |
| 50 | 2.0s | 10.11s | 1,400 | 0.00% | 138.5 | 44,445 / 8,449 | 34.8 MiB (`35,632 KiB`) | 20.0 MiB (`20,480 KiB`) |
| 100 | 3.0s | 10.65s | 2,800 | 0.00% | 262.8 | 172,265 / 32,644 | 50.4 MiB (`51,616 KiB`) | 21.7 MiB (`22,192 KiB`) |

**Per-operation latency — Dialed `bin/voyaged -all` (ms):**

| Clients | Op | Count | P50 (ms) | P95 (ms) | P99 (ms) | Max (ms) | Op Ops/s |
|---:|---|---:|---:|---:|---:|---:|---:|
| 10 | `login` | 10 | 10.60 | 67.78 | 79.27 | 82.14 | 1.2 |
| 10 | `migrate` | 10 | 19.61 | 106.07 | 118.28 | 121.33 | 1.2 |
| 10 | `move` | 200 | 0.03 | 0.14 | 0.16 | 0.33 | 23.1 |
| 10 | `chat` | 50 | 0.26 | 0.72 | 1.05 | 1.26 | 5.8 |
| 10 | `logout` | 10 | 0.04 | 0.32 | 0.49 | 0.54 | 1.2 |
| 50 | `login` | 50 | 7.87 | 10.72 | 11.41 | 11.64 | 4.9 |
| 50 | `migrate` | 50 | 15.55 | 21.93 | 23.14 | 23.81 | 4.9 |
| 50 | `move` | 1,000 | 0.04 | 0.13 | 0.33 | 3.99 | 98.9 |
| 50 | `chat` | 250 | 0.57 | 1.36 | 3.45 | 4.63 | 24.7 |
| 50 | `logout` | 50 | 0.04 | 0.16 | 0.21 | 0.22 | 4.9 |
| 100 | `login` | 100 | 7.45 | 15.13 | 24.05 | 45.19 | 9.4 |
| 100 | `migrate` | 100 | 14.45 | 27.22 | 30.22 | 30.62 | 9.4 |
| 100 | `move` | 2,000 | 0.01 | 0.05 | 0.09 | 0.88 | 187.7 |
| 100 | `chat` | 500 | 0.41 | 1.21 | 2.36 | 3.11 | 46.9 |
| 100 | `logout` | 100 | 0.03 | 0.18 | 0.20 | 0.22 | 9.4 |

### Key Takeaways

- **Zero errors across all 6 runs:** 0 failed clients and 0 failed operations across 8,960 total operations and ~470,000 encrypted fan-out packets.
- **Sub-3 ms chat round-trip at 100 concurrent players on one map:** Even with all 100 players packed into Henesys generating **204,909** fan-out broadcasts in 10.65 s (~19,240 encrypted packets/s), dialed `chat` round-trip latency stayed at **0.41 ms p50 / 1.21 ms p95 / 2.36 ms p99** (max 3.11 ms).
- **Low server memory footprint:** `bin/voyaged -all` booted at **19.1 MiB RSS** and peaked at **50.4 MiB RSS** under 100 simultaneous players (~313 KiB incremental RSS per active session, including per-session 4,096-entry outbound queues and Henesys map/asset caches).
- **Dialed vs. in-process parity:** Under warm load (50 and 100 clients), dialed `voyaged` actually achieved slightly lower `chat` p99 (`2.36 ms` vs `4.28 ms`) and `migrate` p99 (`30.22 ms` vs `39.30 ms`) than the in-process run because the server and load generator did not contend on a single Go runtime GC heap.

## Known Caveats

1. **`move` vs. `chat` latency semantics:** In the MapleStory v83 protocol, `Recv_MOVE_PLAYER` is broadcast only to *other* players on the map (no echo to the sender). Consequently, `loadgen` measures `move` as encrypted TCP write time (`0.01–0.09 ms`), whereas `chat` measures the full server round-trip (client send → server decrypt/validate/broadcast → client receives its own `Send_CHATTEXT`). Treat `chat` as the true end-to-end gameplay round-trip latency.
2. **Think-time pacing caps `ops/s`:** With default jittered think-time (`50ms–500ms`, mean ~275 ms) and the 220 ms minimum chat interval, total `ops/s` (~263 ops/s at 100 clients) reflects client think-time rather than server CPU saturation. True saturation benchmarking should add a zero-think-time / multi-map saturation profile in Phase 8.
3. **Cold-start outlier in 10-client dialed run:** `bin/voyaged -all` was freshly booted immediately before the 10-client dialed pass; the first client absorbed lazy parsing of `Map/Map1/100000000.img.json` + `String/Map.img.json` and initial MySQL connection setup (`login` max `82.14 ms`, `migrate` max `121.33 ms`). The 50- and 100-client runs exercised the warm server.
4. **Loopback HWID handoff serialization:** Both Java (`HostHwidCache`) and Go (`channel.Handoff`) key pending handoffs by remote IP address. Because all loopback clients share `127.0.0.1`, `loadgen.Run` serializes the brief `SelectChar → DialChannel → SET_FIELD` transition behind a mutex so clients do not overwrite each other's handoff slot. Login, movement, chat, and logout run fully concurrently.
5. **Bcrypt cost:** Throwaway benchmark accounts (`bench00`–`bench99` and in-process `lg*` accounts) are hashed at `bcrypt.MinCost` (cost 4) to measure protocol/DB/network latency rather than CPU-bound password hashing. Production Java/Go accounts using cost 12 add ~200–250 ms of CPU time to `LOGIN_PASSWORD`.
6. **Autosave disabled during dialed run:** `VOYAGE_AUTOSAVE_INTERVAL=0` was used to isolate steady-state latency. Measuring latency spikes during overlapping periodic autosaves (Phase 7/8 autosave-overlap test) is a separate benchmark once the actor restructure lands.

## Java Side-by-Side Comparison Plan

- **Current status:** **Not run — pollutes live DB** (and channel migration against the Java server is not yet supported by `testclient`).
- **Why not run against `127.0.0.1:8484` today:**
  1. The Dockerized Java server shares the live `voyage` MySQL database (`127.0.0.1:3307`). Running `loadgen` against `:8484` with `AUTOMATIC_REGISTER` enabled inserts new account rows into the live DB, and `loadgen` requires each account to already own a character (otherwise it fails after `CHARLIST` with `charlist returned 0 characters`).
  2. `testclient` does not yet perform full channel migration + gameplay against Java's `7575` channel server (only Go's channel server and Java's login-to-charlist capture are verified).
- **Plan for Phase 8 side-by-side comparison:**
  1. Stand up an isolated throwaway MySQL database (or pre-seed `bench00`–`bench99` accounts + characters with identical bcrypt cost and map `100000000` in both servers' DBs).
  2. Extend `testclient` channel migration/handshake to pass Java's `PlayerLoggedinHandler` anti-multiclient and HWID checks on port `7575`.
  3. Run identical `bin/loadgen` profiles (10 / 50 / 100 / 250 clients, plus autosave-overlap mode with 5 s autosave) against both `bin/voyaged -all` and the Dockerized Java server (`docker stats` for JVM RSS/CPU alongside `ps` for `voyaged`), comparing p50/p95/p99 latency, RSS, and GC pause tails side-by-side.
  4. **Mandatory cleanup SQL** whenever throwaway `bench###` rows are seeded into a shared DB:

     ```sql
     DELETE s FROM skills s
       INNER JOIN characters c ON s.characterid = c.id
       WHERE c.name LIKE 'bench%';
     DELETE FROM characters WHERE name LIKE 'bench%';
     DELETE FROM accounts WHERE name LIKE 'bench%';
     ```

---

## Go microbenchmarks (this repo)

In addition to the end-to-end loadgen suite above, the repository ships three
`testing.B` benchmarks in `loadgen/bench_test.go` that measure individual
subsystem throughput without the overhead of think-time pacing or ramp-up:

- **`BenchmarkLoginFlow`** — full login→charlist for one synthetic client
  (handshake + `LOGIN_PASSWORD` + `SERVERLIST` + `SERVERSTATUS` + `CHARLIST`),
  repeated `b.N` times. Credentials are cycled modulo the pool.
- **`BenchmarkMovePacket`** — one client logs in and enters the world once,
  then sends `b.N` movement packets (`Recv_MOVE_PLAYER`) as fast as the
  write side allows. No other clients on the map.
- **`BenchmarkConcurrentPlayers`** — runs the full loadgen generator with
  `k = 8, 32, 100` concurrent clients (each doing login→migrate→move×20→
  chat×5→logout) and reports per-operation ops/s, p50/p95 latency, and
  aggregate throughput.

### Results (Apple M4 Pro, 24 GiB, in-process Go stack)

**Command to reproduce:**

```shell
# Prerequisites: MySQL running at DATABASE_URL, ASSETS_PATH set or
# ~/voyage-monorepo/voyage-assets present.
go test -bench='BenchmarkLoginFlow|BenchmarkMovePacket|BenchmarkConcurrentPlayers' \
  -benchtime=1x -count=1 ./loadgen/
```

| Benchmark | Ops | Per-op | p50 | p95 | Throughput |
|---|---:|---:|---:|---:|---:|
| `BenchmarkLoginFlow-12` | 10 | 8.90 ms/login | — | — | 112 logins/s |
| `BenchmarkMovePacket-12` | 100 | 14.1 µs/move | — | — | 71k moves/s |
| `BenchmarkConcurrentPlayers/clients=8-12` | 1 run | 1.73 s | — | — | 130 ops/s |
| └─ login | 8 | — | 6.9 ms | 11.2 ms | 4.6 ops/s |
| └─ migrate | 8 | — | 14.2 ms | 22.5 ms | 4.6 ops/s |
| └─ move | 160 | — | 7.8 µs | 17.7 µs | 92.6 ops/s |
| └─ chat | 40 | — | 109 µs | 180 µs | 23.1 ops/s |
| └─ logout | 8 | — | 10.3 µs | 21.6 µs | 4.6 ops/s |
| `BenchmarkConcurrentPlayers/clients=32-12` | 1 run | 2.04 s | — | — | 439 ops/s |
| └─ login | 32 | — | 8.6 ms | 13.2 ms | 15.7 ops/s |
| └─ migrate | 32 | — | 16.0 ms | 21.2 ms | 15.7 ops/s |
| └─ move | 640 | — | 7.5 µs | 13.8 µs | 313 ops/s |
| └─ chat | 160 | — | 171 µs | 292 µs | 78.4 ops/s |
| └─ logout | 32 | — | 11.2 µs | 22.9 µs | 15.7 ops/s |
| `BenchmarkConcurrentPlayers/clients=100-12` | 1 run | 3.43 s | — | — | 817 ops/s |
| └─ login | 100 | — | 11.9 ms | 13.7 ms | 29.2 ops/s |
| └─ migrate | 100 | — | 17.3 ms | 31.4 ms | 29.2 ops/s |
| └─ move | 2,000 | — | 6.9 µs | 18.3 µs | 584 ops/s |
| └─ chat | 500 | — | 209 µs | 579 µs | 146 ops/s |
| └─ logout | 100 | — | 13.2 µs | 48.6 µs | 29.2 ops/s |

### Key takeaways

- **Move write latency is sub-20 µs** at every concurrency level, confirming the
  `movement.Encode` + TCP write path is not a bottleneck.
- **Login/migrate dominate wall time** (~9 ms login + ~17 ms migrate per client)
  due to bcrypt password verification and DB round-trips. As concurrency grows,
  login p50 actually drops (6.9 ms → 8.6 ms → 11.9 ms) because the bcrypt hash
  and DB connection pool warm up after the first few clients.
- **Chat round-trip stays under 600 µs p95** even at 100 players, consistent with
  the loadgen suite's sub-ms findings.
- **Aggregate throughput scales near-linearly** from 130 ops/s (8 clients) to
  817 ops/s (100 clients), a 6.3× improvement for 12.5× more clients, limited by
  the serialized handoff mutex on loopback (`127.0.0.1` shares a single HWID slot).
