# Task 30 — F-6 fix + NPC dialogs in the channel

**You own:** `server/channel/store.go` (F-6) and new files
`server/channel/npchandler.go`, plus dispatch-case additions in session.go.
Task 29 owns the rest of server/channel/ concurrently — ADD-ONLY edits to
session.go (new cases calling your handler); if a conflict arises, rebase
quietly and keep your file set.

1. **F-6**: clean the `Store` interface leak (see FINDINGS.md) + regression test.
2. **NPC dialogs**: port `net/server/channel/handlers/NPCMoreTalkHandler.java`
   + `NPCActionHandler`/`TalkToNpc` equivalents (find the exact recv opcodes)
   using the landed `script/` package: clicking an NPC near the player starts
   the goja conversation, `action(mode,type,selection)` packets continue it,
   `cm.dispose()` ends it. Wire the script runtime's PacketSink to the session.
   NPC positions come from `gamemap` life data (verify the click-distance check
   the Java handler does). Port 3 NPC scripts' behavior as tests with the
   fake-conn harness (dialog sequence byte-goldens from the script fixtures).
Commit as `channel: fix F-6`, `channel: NPC conversations`.
