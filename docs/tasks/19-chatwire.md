# Task 19 — wire chat into the channel server

**You own:** `server/channel/chathandler.go` (new file) + ADD dispatch cases in
`session.go` (coordinate with task 18: you add `Recv_CHAT`-family cases only).

**Reference** (landed): `chat/` package (validation, dispatch, packet build).
Java: `net/server/channel/handlers/ChatHandler.java` (visibility rules incl.
Admin/GM detection), `tools/PacketCreator.java` getChatText.

## Scope

1. `handleChat`: validate via `chat/`, build the broadcast packet, send to the
   map (self + others; hidden/GM visibility rules from the Java handler).
2. Command path: if the text is a `@command`, route to the `chat/` dispatcher;
   command output goes to the sender only (Java @-commands whisper back).
3. Whisper/buddy chat opcodes: port the simplest one (WhisperHandler) if its
   packet shape is small; otherwise leave a documented gap.
4. Tests: two fake sessions; chat broadcast received by both with golden bytes;
   @help command reply to sender only; blocked text cases from chat/ tests.

Commit as `channel: wire chat`.
