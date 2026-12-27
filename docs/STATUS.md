# Voyage-Go Status Snapshot

- **Snapshot commit:** `1bc2485` (`2026-12-26`)
- **Go toolchain:** Go `1.26.0` (`github.com/dtmirizzi/voyage-go`)
- **Totals:** **19** Go packages — **22,443** production LOC, **13,734** test LOC (**36,177** total LOC)
- **Toolchain health:** `go test -count=1 -cover ./...`, `go test -race -count=1 ./...`, `go vet ./...`, and `golangci-lint run ./...` all pass green (**0** lint issues, **0** data races).

## Per-Package Status

LOC counts are measured from committed Go source files at `1bc2485`. Coverage is from `go test -count=1 -cover ./...` run locally against `~/voyage-monorepo/voyage-assets` and local MySQL (`127.0.0.1:3307`).

| Package | Ported Scope | Test Status | Coverage | Review State | Findings (Fixed / Open) | Prod LOC | Test LOC | Total LOC |
|---|---|---|---:|---|---|---:|---:|---:|
| `crypto/` | MapleAES-256-OFB + Shanda session ciphers & framing | PASS (`-race` clean) | 99.5% | Pass 1 approved | 0 / 0 | 512 | 417 | 929 |
| `crypto/golden/` | JVM-captured Java cipher/Shanda/header parity vectors | PASS (`-race` clean) | — (tests only) | Pass 1/2 verified | 0 / 0 | 0 | 293 | 293 |
| `net/packet/` | Little-endian packet `Writer` / `Reader` + golden packets | PASS (`-race` clean) | 98.5% | Pass 1 approved | 0 / 0 | 294 | 273 | 567 |
| `net/opcodes/` | Full `RecvOpcode` (180) & `SendOpcode` (308) tables | PASS (`-race` clean) | 83.3% | Pass 1 approved | 0 / 0 | 1,027 | 54 | 1,081 |
| `config/` | `config.yaml` loader, defaults, env overrides, MySQL DSN | PASS (`-race` clean) | 86.8% | Pass 2 fixed | 1 (`0e8fc4f`) / 0 | 440 | 258 | 698 |
| `world/` | World/channel topology, ports, rates, capacity status | PASS (`-race` clean) | 79.1% | Pass 2 approved | 0 / 0 | 586 | 202 | 788 |
| `database/` | MySQL pool, account/login state, ban & char-list queries | PASS (`-race` clean) | 78.8% | Pass 2 approved | 0 / 0 | 405 | 136 | 541 |
| `character/` | Character model, EXP/jobs, inventories, skills, SQL row codecs | PASS (`-race` clean) | 99.4% | Pass 2 approved | 0 / 0 | 2,200 | 1,189 | 3,389 |
| `data/` | Lazy `.img.json` asset provider, node tree, UOL, `DataTool` | PASS (`-race` clean) | 86.4% | Pass 2 fixed | 1 (`F-2` `1055444`) / 0 | 1,243 | 717 | 1,960 |
| `wz/` | PKG1 `.wz` binary reader, PNG/DXT codecs, round-trip writer | PASS (`-race` clean) | 75.8% | Pass 2 fixed | 1 (`964cb9e`) / 0 | 2,440 | 1,003 | 3,443 |
| `data/wzsrc/` | Direct-from-`.wz` provider adapter + JSON parity tests | PASS (`-race` clean) | 89.1% | Pass 3 approved | 0 / 0 | 519 | 562 | 1,081 |
| `gamemap/` | `Map`, `FootholdTree`, portals, life spawns, lazy `Registry` | PASS (`-race` clean) | 81.7% | Pass 3 approved | 0 / 0 (F-2 resolved) | 1,152 | 495 | 1,647 |
| `movement/` | Movement path parse, apply (char/mob/pet), and encode | PASS (`-race` clean) | 100.0% | Pass 3 approved | 0 / 0 | 451 | 357 | 808 |
| `chat/` | General/whisper/multi/spouse/admin chat & `@`/`!` commands | PASS (`-race` clean) | 89.6% | Pass 3 approved | 0 / 0 | 1,539 | 1,041 | 2,580 |
| `script/` | Goja JS runtime + NPC, quest, and portal `cm` scripting | PASS (`-race` clean) | 92.3% | Pass 2 self-review | 0 / 1 (needs independent review) | 1,700 | 896 | 2,596 |
| `server/login/` | Login TCP server, handshake, auth, server/char list, select | PASS (`-race` clean) | 90.0% | Pass 2 fixed | 1 (`F-1` `1f94e70`) / 0 | 1,937 | 1,370 | 3,307 |
| `server/channel/` | Channel server, login handoff, enter-world, move, chat, save | PASS (`-race` clean) | 78.6% | Pass 3 changes req. | 0 / 4 (`F-3`, `F-4`, `F-5`, `F-6`) | 3,819 | 2,735 | 6,554 |
| `testclient/` | Synthetic v83 client, login/channel flows, E2E + golden capture | PASS (`-race` clean) | 76.4% | Pass 2 fixed | 1 (`ea721f8`) / 0 | 1,886 | 1,667 | 3,553 |
| `cmd/voyaged/` | Server binary wiring `-login` and `-channel` with handoff | PASS (`-race` clean) | 24.2% | Pass 3 approved | 0 / 0 | 293 | 69 | 362 |
| **Total (19 pkgs)** | | **19/19 PASS** | | **3 review passes** | **5 fixed / 5 open** | **22,443** | **13,734** | **36,177** |

> Minor non-blocking doc/test/scalability notes are tracked in [QUALITY.md](QUALITY.md). Blocking/parity findings (`F-1`–`F-6`) are tracked in [FINDINGS.md](FINDINGS.md) and Pass 3 of [QUALITY.md](QUALITY.md).

## Milestones

| Date (PST) | Commit | Milestone |
|---|---|---|
| 2026-12-26 20:37 | `b3b83c4` | Repo scaffolded (`github.com/dtmirizzi/voyage-go`, Go 1.26) |
| 2026-12-26 20:44–20:47 | `e596fb1`, `fe20ed3`, `d5ba110` | Phase 1 foundations landed: `crypto/`, `net/packet/`, `net/opcodes/`, quality infra (`Makefile`, `.golangci.yml`, CI) |
| 2026-12-26 20:54 | `fba53f8` | First Java crypto parity golden vectors (`crypto/golden/`) passing byte-for-byte |
| 2026-12-26 20:56 | `21632ac` | Extracted JSON WZ data provider (`data/`) verified against real `voyage-assets` (`Etc`: 110,107 nodes) |
| 2026-12-26 21:05 | `c45894e` | Login server end-to-end (`server/login/` + `database/` + `cmd/voyaged -login`) with Java parity tests |
| 2026-12-26 21:07–21:08 | `6135642`, `14cc03d`, `c04d236`, `d222411` | Wave 2 landed: `character/`, `script/` (goja), `testclient/` (+ live Java capture), `wz/` PKG1 codec |
| 2026-12-26 21:21–21:36 | `ba7be91`, `0883396`, `deeaea5`, `4b0893d` | Wave 3 libraries landed: `movement/`, `gamemap/`, `chat/`, `data/wzsrc/` |
| 2026-12-26 21:40 | `8506df5` | Channel server skeleton landed (`server/channel/`): migration handoff, enter-world sequence, `voyaged -login -channel` |
| 2026-12-26 21:51–21:53 | `2ed1003`, `a78699c` | Channel gameplay wiring landed: `Recv_MOVE_PLAYER`, chat + `@`/`!` commands, character save-on-disconnect & autosave |
| 2026-12-26 21:56 | `c9eef33` | First end-to-end Go session (`testclient.TestEndToEndGoSession`): login → channel → migrate → enter-world → move → chat → DB save → 0 goroutine leaks; `go_e2e.json` captured |
| 2026-12-26 21:59–22:01 | `ae1911d`, `4832d3a` | Pass 3 review + concurrency audit (10-client stress test `-race` clean); Pass 2 findings (`F-1`, `F-2`, lint, WZ loop, secret redaction) fixed and merged |

## Remaining Gaps

### Open Review Findings
- **`F-3` (`server/channel/enterworld.go`):** `spawnPlayer` hardcodes stance 0 / foothold 0 for already-present players (in progress, Task 25).
- **`F-4` (`server/channel/enterworld.go`):** `enterWorld` performs blocking disk I/O while holding `Server.mu` (in progress, Task 25).
- **`F-6` (`server/channel/store.go`):** exported `Store` interface exposes unexported `characterUpdate` type (in progress, Task 26).
- **`F-5` (`server/channel/`):** cross-goroutine `Player` mutations (`tellBuddies`, `wornEquips`) and split `playerChatStates` mutexes — to be eliminated by the Phase 7 actor restructure.
- **`script/` independent review:** Pass 2 was a self-review; needs an independent audit plus `Java.type` shims for the remaining ~235 host-coupled scripts.

### Gameplay & Protocol Gaps
- **NPC dialogs & scripting in-channel:** wire `script/` (`NPC_TALK`, `NPC_TALK_MORE`, portal scripts, quest actions) into `server/channel/` and spawn map NPCs on `enterMap`.
- **Map transitions (`CHANGE_MAP` / `CHANGE_CHANNEL`):** currently logged only (`moveplayer.go:logChangeMap`); need full portal warp, map-change packet sequence, and cross-channel transfer.
- **Inventory & item operations:** `ITEM_MOVE`, `USE_ITEM`, item drops/pickups, equip stat recalculation, and persistence of inventory/skills/quests/keymap on save.
- **Monsters, combat & damage:** spawn/respawn map mobs (`gamemap.MobSpawns`), mob AI/movement (`MOVE_LIFE`), attacks (`CLOSE_RANGE_ATTACK`, `RANGED_ATTACK`, `MAGIC_ATTACK`), damage calculation, HP/MP/EXP gain, level-up, and drops.
- **Social systems & login completeness:** character creation/deletion (`CHECK_CHAR_NAME`, `CREATE_CHAR`, `DELETE_CHAR`), full buddy/party/guild/trade/cash-shop handlers, and optional crash-recovery login-state reset on startup.

### Architecture & Performance (Phases 7–8)
- **Full actor restructure (Phase 7):** replace `server/channel`'s shared `Server.mu` + mutex web with goroutine-per-map and goroutine-per-character actors communicating via messages, with serialized snapshot saves.
- **Java-vs-Go load & parity harness (Phase 8):** multi-client synthetic load generator (`loadgen`, Task 27), side-by-side p50/p99 latency and autosave-overlap benchmarks against the Dockerized Java server, and golden-packet diffing between `go_e2e.json` and Java captures.
