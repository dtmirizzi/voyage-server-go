# Gap evaluation of the Go server against the Java server

Specification: `voyage-monorepo` commit `0c0e5f1f` (`apps/Voyage-Server`), built from a `git archive`
snapshot. It contains the upstream release merge `e2a6bbea`; "before the release" below means
`9ec11aca` (`e2a6bbea~1`). Go: branch `gap/eval`, forked at `e3442d2`.

## The short answer

- Of 1392 things driven (opcodes, commands, NPCs, quests, portals, maps, items, skills, flows),
  **54% behaved identically and 42% differed** (the rest differed only by noise or hit a harness
  error). Leaving out the two causes that reach nearly
  everything (a foothold field in every monster spawn, a storage row at login), **36% differ**.
- The scenarios ran **46% of Go's statements**. Most of both servers is still unmeasured, so
  "identical" covers only what was sent.
- Nothing here supports a single "percent of gaps closed". The figures are shares of the scenarios
  generated, not of all behaviour.

## Rerunning

    tools/eval/eval.sh all      # build, start throwaway containers, static, differential, report, remove

Needs Docker, Go, Python 3 and the extracted assets. It creates only `eval-*` containers and an
`eval-net` network, on ports 13306, 16300, 17575-17584, 18484, 23306, 27575-27584, 28484, 33306,
36300, 37575-37584, 38484, 43306, 46300, 47575-47584 and 48484. `STAGES`, `RESUME` and `RERUN` in
`run_diff.sh` resume or repeat parts of the differential run. Output is in `tools/eval/.work/out`
(`report.md`, `clusters.md`, `samples.md`, `results.jsonl`).

A laptop on battery sleeps between tasks and stretches a one-hour run over many. The Docker VM
here (7.6 GB, shared with other containers) holds two Java servers at most.

## Method

A server is state and inputs producing packets and database rows, so two things are measured.

**Static surface** (`tools/eval/static`). `JavaSurface.java` attributes every Java source with javac
and writes each method, its resolved calls, constants, SQL, packet opcodes, config fields and game
data names. `gosurface` does the same for Go with `go/types`. `surface.py` widens virtual calls to
every override, takes the entry points (recv handlers, commands, scheduled tasks, script-called
methods, network and admin lifecycle) and keeps what they reach. Finding a name in Go proves
nothing; finding it nowhere is evidence of absence, and only that is used.

**Differential execution** (`tools/eval/harness`). Each server runs in a container on its own MySQL
seeded from one dump of a freshly migrated Java database. For every scenario the same account and
character are written to both, the same packets are sent, and the packets received and the rows
belonging to the character are compared.

- Normalised: object ids (named by order of spawn), cash item serials, present-time stamps, damage
  seeds in SET_FIELD, meso drop amounts, channel populations, timers within 40 ms.
- A differing scenario is run again and only what repeats is kept.
- Differences are then run Java against Java (noise) and against the pre-release Java (which
  differences the release brought).
- Database differences that logging in alone produces are counted once, under `login`.
- The headless client answers each SET_FIELD with PLAYER_MAP_TRANSFER, as the game client does.

Scenarios are generated from the Java code and the game data: every recv opcode handled on a channel
(payloads following the handler's reads and mode bytes, hostile values, three starting states, a
second player watching), every command as GM and as player, NPC scripts followed depth first through
their answers, quests, portals, map scripts, reactors, items, skills, maps, shops and hand-written
feature flows. Per-group limits sample the large families: quest 150, quest script 100, portal 120,
reactor 60, maps 30 scenarios of 25 maps, NPC 150.

## Differential numbers

| kind | units run | equal | differ | noise only | harness error | differ apart from the two everywhere causes |
|---|---|---|---|---|---|---|
| command | 178 | 70 | 94 | 14 | 0 | 93 |
| flow | 148 | 96 | 48 | 4 | 0 | 47 |
| item | 94 | 19 | 75 | 0 | 0 | 63 |
| login | 55 | 4 | 47 | 0 | 4 | 0 |
| mapscript | 113 | 32 | 80 | 0 | 1 | 60 |
| npc | 150 | 112 | 38 | 0 | 0 | 37 |
| opcode | 152 | 81 | 58 | 13 | 0 | 58 |
| portal | 120 | 83 | 37 | 0 | 0 | 34 |
| quest | 150 | 104 | 42 | 4 | 0 | 42 |
| questscript | 100 | 70 | 24 | 6 | 0 | 24 |
| reactor | 60 | 53 | 5 | 2 | 0 | 5 |
| skill | 42 | 29 | 12 | 1 | 0 | 12 |
| warp | 30 | 0 | 30 | 0 | 0 | 30 |
| all | 1392 | 753 (54%) | 590 (42%) | 44 | 5 | 505 (36%) |

The `mapscript` row comes from a second run of those scenarios, after the harness learned to ignore
cash item serial numbers (the first run had 106 differing, mostly that).

By origin, of 700 differing scenarios: 385 differ only in ways that also show against the
pre-release Java (old gaps), 174 only in ways the release brought, 128 both, 13 not attributed.
Attribution is by step and packet name, not by bytes, so a difference the release changed in detail
counts as old.

Confidence. These are reliable as "the two disagreed on this input", less so as "the Go server is
wrong here". Known sources of false differences: random rewards and drops that do not happen to
repeat identically, random spawn points, and monsters left on a map by an earlier scenario on the
same channel. In a random sample of 23 differing scenarios read by hand, 19 were genuine (several
of them invisible to a player, such as a not-started quest row), 1 came from state left by an
earlier scenario, and 3 are unresolved. "Equal" was not sampled.

## Confirmed differences, by player impact

"Read" means both sources were read. "Seen" means the harness shows it and the cause is not traced.
The name after each is a scenario that reproduces it (`harness -run '^name$'`).

1. **Potions can empty MP** (read). `changePools` in `internal/server/channel/attack.go` caps HP
   before the 16-bit cast but not MP, so current MP plus restore above 32767 wraps and becomes 0.
   Java fills MP. Hits high-level mages. `item/use/2000000`, `command/buffme/gm`.
2. **Missing script features** (read, static). Scripts call these and Go has no such method: the
   Monster Carnival lobby (`challengeCPQ`, `enterCPQLobby` and six more), the guild quest queue
   (`em.registerGuild`, `startGuildQuest`, ...), pet evolution (`qm.evolvingPet`), the pyramid
   (`cm.startPyramid`), `rm.dropItemFor`, `warpAhead` (12 scripts). Others exist only as stubs that
   panic: `getExpRate` (16 scripts), `getTeam` (7), `getDojoPoints`, `getAriantPoints`, `getExp`,
   `listById`, `showHint`.
3. **Map `onFirstUserEnter` runs at the wrong time** (read, seen). Java runs it when the map was
   empty; Go runs it the first time each session enters. A second player re-runs it and a return to
   an emptied map does not. `mapscript/onFirstUserEnter/dojang_Eff/occupied` spawns extra monsters.
4. **Monster spawns carry foothold 0** where Java now sends the monster's first foothold (release).
   Every spawn. The visible effect on the client is not established. `flow/kill/100100/0`.
5. **Party creation** (read, seen). Java sends a silent party update before "party created" and
   numbers parties from 1000000001 so they cannot collide with character ids; Go sends only
   "created" and numbers from 1. `flow/party`, `flow/guild`.
6. **Trade** (seen). The room packet goes out when the trade is opened instead of on invite, and
   the confirm reply is missing. `flow/trade`.
7. **Cash shop and MTS** (seen). Entry packets differ, purchases get an extra result, the wish list
   echo differs. `flow/cashshop`, `flow/mts`.
8. **Storage** (seen). Taking an item out does not do what Java does (release). Java also creates
   the storage row at login; Go does not. `flow/storage`, `login/enter`.
9. **Exploration and title quests** after `!goto` or `!warp` (seen): `queststatus`, `medalmaps`
   and `questprogress` rows that Java writes are missing. `command/goto/gm`.
10. **Several items** (seen). Buffs missing or with other values (`item/use/2001000`,
    `item/use/2020024`), an item refused as "can't be used yet" that Java uses
    (`item/use/2022116`).
11. **Buddying yourself** (seen): Java adds the row, Go does not. **Rooms** (omok, cards, shops):
    an extra packet about the visitor; the shop's overhead box differs. **Pets**: one byte of
    SPAWN_PET differs. `flow/buddy`, `flow/room/shop`, `flow/pet`.
12. **Malformed input** (seen). Go closes the connection where Java carries on, for bad
    `AUTO_DISTRIBUTE_AP`, `CHANGE_KEYMAP`, `CHANGE_MAP`, `DISTRIBUTE_SP`, `DUEY_ACTION`,
    `GENERAL_CHAT`, `ITEM_SORT` and `USE_REMOTE` packets. Also many extra or missing
    enable-actions replies. A real client does not send these.

13. **Maps with forced stats** (read): Java sends `FORCED_STAT_SET` on the "godly stat" maps
    (`MapleMap.java`, after `resetForcedStats`); Go sends only the reset.
    `mapscript/onUserEnter/metro_firstSetting`.

**Unexplained.** In the full run Go also closed the connection in 17 shop and command scenarios
(`flow/shop/9110006`, `command/cake/player`, `command/jail/gm`, ...). The two traced alone did not
close. A stability problem under load has not been ruled out.

## Java code exercised

JaCoCo, over methods reachable from an entry point. This is a **lower bound**: Java coverage was
collected by replaying 688 of the agreeing scenarios only (the full replay did not finish).

| | reachable | ran in agreeing scenarios |
|---|---|---|
| lines | 52823 | 14052 (26.6%) |
| branches | 27641 | 5086 (18.4%) |

| class of method | methods | share |
|---|---|---|
| verified (all lines and branches ran in agreeing scenarios) | 1855 | 26.1% |
| partly verified | 947 | 13.3% |
| names something Go nowhere names | 85 | 1.2% |
| unverified (did not run in what was replayed) | 4217 | 59.4% |
| total | 7104 | |

Read these with care:

- "Verified" means the scenarios around the method agreed, not that its effect was observed. Of 12
  sampled, 9 were accessors and constructors, so it overstates how much behaviour is covered.
- "Names something Go nowhere names" is mostly unreliable as a sign of a gap: of 4 checked, 1 was
  real (the Monster Carnival result packet), 2 false (Go computes the ids from a range) and 1
  unsettled.
- No method is classed "ported" from its name.

## Static numbers

Java: 8870 methods and lambdas, 7420 reachable from an entry point.

| unit | in reachable Java | found nowhere in Go |
|---|---|---|
| recv opcode | 175 | 1 (`GUILD_BOSS_PULLEY_HIT`) |
| command name | 179 | 0 |
| script method on `cm`/`qm`/`pi`/`rm`/`em`/`eim` | 436 | 25 |
| script method on a returned object (by name) | 254 | 17 |
| send opcode | 241 | 2 (`HIT_NUMBERS`, `MONSTER_CARNIVAL_RESULT`; two more rows are parser noise) |
| config key | 221 | 116 |
| table written | 58 | 1 (`characterexplogs`, off by default) |
| statement kind by table | 130 | 8 |
| game data name | 404 | 113 |
| admin route | 18 | 11 |

Hand-check of "found nowhere":

- Script methods: 16 searched by hand, 14 truly absent, 2 present in another shape. The list also
  misses panicking stubs, which carry the name; `static/stubs.py` finds 7 that scripts call.
- Statement kind by table, all 8 looked at: `INSERT characters`, `INSERT skillmacros` and `REPLACE
  skills` are false (Go builds the statement or writes differently); `INSERT ipbans` is dead code in
  Java (`!ban` tests for a leading `/` the address never has); the other four were not settled.
- Config keys (12 sampled) and game data names (12 sampled): "not named" mostly means the value is
  hard-coded to what the shipped `config.yaml` or data says. **Changing such a key does nothing in
  Go.** Which of the 116 also differ at the default was not established.

## Against earlier material

Looked at only after the above. `docs/API-PARITY.md` counts 122 script methods missing; that is now
out of date (25 absent and 7 panicking stubs that scripts call, by this method, both lower bounds).
A search of `API-PARITY.md`, `FINDINGS.md` and `ROADMAP.md` found no mention of the MP wrap, the
`onFirstUserEnter` timing or the forced-stat maps.

## Not measured

- Behaviour driven by time: scheduled tasks, expiry, respawn over minutes, events, restarts.
- The admin HTTP API (including the release's game data routes), bots, multiple worlds.
- Random outcomes (drops, scrolls, rewards) beyond whether the packets have the same shape.
- Concurrency and load.
- Anything needing more than two players: parties of three, expeditions, party quests, guild quests.
- The 54% of Go statements no scenario ran.
- The slow world-wide commands in the Java coverage replay, and `!shutdown`.
- The closed connections above, and whether "equal" scenarios are truly equal (none sampled by hand).
