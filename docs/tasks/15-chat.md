# Task 15 — chat and misc channel handlers

**You own:** `chat/`. Do NOT touch other packages or go.mod.

**Java reference**:
- `net/server/channel/handlers/ChatHandler.java` (general chat: text, balloon,
   GM visibility rules)
- `net/server/channel/handlers/WhisperHandler.java`, `BuddyChatHandler` if separate
- `client/command/CommandsExecutor.java` + `client/command/commands/gm0/*`
  (the @-commands for regular players)
- `tools/PacketCreator.java` getChatText etc.

## Scope

1. `chat/chat.go` — chat text validation (length, allowed chars — port the
   Java filter), balloon type rules, GM/hidden visibility logic.
2. `chat/whisper.go` — find/whisper/buddy flows if the packet shape is simple.
3. `chat/commands.go` — a command dispatcher: parse `@command args` messages,
   dispatch table, port the gm0 player commands that are pure logic
   (@help/@commands/@exp/@str etc. — pick the 10 that don't need live game
   objects; commands needing game state get interface stubs).
4. Chat → packet: build the chat broadcast packet via `net/packet` (opcode
   SendOpcode.CHAT / the exact name in net/opcodes) matching PacketCreator.
5. Tests: filter table tests, dispatcher tests, packet golden bytes for the
   chat broadcast (derive expected bytes from the Java PacketCreator code).

Acceptance: tests + race clean, cites Java files.
