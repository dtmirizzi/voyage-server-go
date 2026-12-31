# Gap evaluation of the Go server against the Java server

Specification: `voyage-monorepo` commit `0c0e5f1f` (`apps/Voyage-Server`), built from a `git archive`
snapshot. It contains the upstream release merge `e2a6bbea`. Go: branch `gap/eval`, forked at
`e3442d2`.

**Status: first pass in progress. The differential numbers below are not final.**

## Rerunning

    tools/eval/eval.sh all      # build both, start throwaway containers, static, differential, report, remove

Needs Docker, Go, Python 3 and the extracted assets. It creates only `eval-*` containers and an
`eval-net` network, on ports 13306, 16300, 17575-17584, 18484, 23306, 27575-27584, 28484, 33306,
36300, 37575-37584, 38484, 43306, 46300, 47575-47584 and 48484.

## Method

A server is state and inputs producing packets and database rows, so two things are measured.

**Static surface** (`tools/eval/static`). `JavaSurface.java` attributes every Java source with javac
and writes each method, its resolved calls, constants, SQL, packet opcodes, config fields and game
data names. `gosurface` does the same for Go with `go/types`. `surface.py` widens virtual calls to
every override, takes the entry points (recv handlers, commands, scheduled tasks, script-called
methods, network and admin lifecycle) and keeps what they reach. Finding a name in Go proves
nothing; finding it nowhere proves absence. Only the second is used.

**Differential execution** (`tools/eval/harness`). Both servers run in containers, each on its own
MySQL seeded from the same dump of a freshly migrated Java database. For every scenario the same
account and character are written to both, the same packets are sent, and the packets received and
the rows belonging to the character are compared. Normalised: object ids (named by order of spawn),
present-time stamps, damage seeds in SET_FIELD, meso drop amounts, channel populations, running
timers within 40 ms. A differing scenario is run again and only what repeats is kept. Differences
are then run Java against Java (noise) and with the pre-release Java server in Java's place (which
differences the release brought). Database differences that logging in alone produces are counted
once, under `login`.

Scenarios are generated: every recv opcode handled on a channel (payloads following the handler's
own reads, its mode bytes, hostile values; three starting states, with a second player watching),
every command as GM and player, every NPC script followed depth first through every answer, quests,
portals, map scripts, reactors, items, skills, maps, shops, and hand-written feature flows.

## Static numbers

Java: 8870 methods and lambdas, 7420 reachable from an entry point.

| unit | in reachable Java | found nowhere in Go | what that means |
|---|---|---|---|
| recv opcode | 175 | 1 | `GUILD_BOSS_PULLEY_HIT` |
| command name | 179 | 0 | names only; behaviour is below |
| script method on `cm`/`qm`/`pi`/`rm`/`em`/`eim` | 436 | 25 | monster carnival, guild quest queue, pet evolution and others |
| script method on a returned object (by name) | 254 | 17 | |
| send opcode | 241 | 2 | `HIT_NUMBERS`, `MONSTER_CARNIVAL_RESULT` |
| config key | 221 | 116 | not read: the default is hard-coded or the other branch is absent. Changing the key does nothing |
| table written | 58 | 1 | `characterexplogs` |
| statement kind by table | 130 | 8 | |
| game data name | 404 | 113 | |
| admin route | 18 | 11 | the game data API (`GameDataApi.java`, new in the release) |

The last five rows are string matching and have not yet been hand-checked.

## Differential numbers

In progress (interim: 183 scenarios; noise and release attribution not yet run).

- Opcode units run so far: 67 of 175; 42 equal (63%), 25 differ (37%) on the payloads sent.
- Hand-written feature flows (148 scenarios, separate run): 43 differ. Confirmed by a repeat:
  monsters are spawned with a zero in place of a foothold; party create and join packets differ;
  opening a trade sends the room to the wrong side of the invite; picking up another player's drop
  does nothing for that player; some potions restore less MP; `AUTO_DISTRIBUTE_AP` with a malformed
  body disconnects in Go only; adding yourself as a buddy stores a row in Java only.
- Entering a town: Java advances the area-exploration and title quests (`medalmaps`,
  `queststatus` 29005 and 27010, `eventstats` rescueGaga); Go sends none of it.

## Not measured

To be completed with the final numbers.
