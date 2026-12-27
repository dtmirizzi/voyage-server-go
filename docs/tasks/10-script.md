# Task 10 — script: the goja scripting bridge

**You own:** `script/`. Do NOT touch other packages. You MAY add exactly one
external dependency to go.mod: `github.com/dop251/goja` (add it in your FIRST
commit to avoid go.mod conflicts with other agents).

**Java reference** (read-only, `~/voyage-monorepo/apps/Voyage-Server/src/main/java/`):
- `scripting/AbstractScriptManager.java` (engine caching per client, resetContext,
  the customs/ overlay lookup order)
- `scripting/AbstractPlayerInteraction.java` (the `cm` API — port the METHOD SET)
- `scripting/npc/NPCConversationManager.java` (what `cm` actually is for NPC
  dialogs: sendNext/sendYesNo/sendSimple/warp/dispose/gainItem/...)
- `scripting/npc/NPCScriptManager.java`, `scripting/portal/PortalPlayerInteraction.java`
- Real scripts to support: `scripts/npc/1002000.js`, `scripts/quest/20400.js`,
  `scripts/portal/*` (pick 3 simple ones as fixtures)

## Scope

1. `script/runtime.go` — a `Runtime` wrapper around a goja VM per script context:
   - Load a script file, expose globals: `cm` (conversation manager), `qm`, `pi`,
     `status` variable semantics (the scripts declare `var status`; the ENGINE
     calls `start()`/`action(mode, type, selection)` — replicate the invocation
     contract exactly, including the per-client context caching and reset).
   - Concurrency contract: a runtime is owned by ONE goroutine (the future
     map-actor). Document it; add a mutex guard anyway.
2. `script/interaction.go` — the conversation manager API ported from
   AbstractPlayerInteraction + NPCConversationManager: dialog methods (sendNext,
   sendPrev, sendYesNo, sendNextPrev, sendSimple, sendOk, say...), state actions
   (dispose, warp, gainMeso, gainItem, haveItem, getMeso, getLevel...), enough for
   the three fixture scripts to RUN. Methods that need live game objects take
   interface parameters (define small interfaces — e.g. `type Warper interface{...}`) —
   do not depend on the character package (it's being written in parallel).
   Dialog methods return/queue SendOpcode packet payloads via `net/packet`
   (that package is done) — a `PacketSink` interface receives them.
3. `script/manager.go` — script loading with the same lookup order as the Java
   AbstractScriptManager.scriptFile: customs/scripts overlay first, then scripts/.
4. Tests:
   - Run the three fixture NPC/quest/portal scripts through the runtime with a
     recording PacketSink: assert the exact packet sequence for scripted dialog
     flows (drive `action(1,0,0)` etc. like a player clicking Next).
   - Context caching + reset semantics tests.
   - goja is an interpreter: keep fixtures fast; no perf tests.

## Acceptance criteria

1. `go test ./script/...` green, `-race` clean. 2. Fixture scripts produce the
   byte-exact packet sequence a player session would. 3. Comments cite Java files.
