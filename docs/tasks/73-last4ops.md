# Task 73 — the last opcodes in the per-server coverage gate

**You own:** `server/login/` additions for `CUSTOM_PACKET`, or `server/channel/`
new files for `NOTE_ACTION`, `RING_ACTION`, `STRANGE_DATA` — claim ONE of the two
batches based on which task prompt you got (read the prompt). Never touch `parity/`.

The corrected per-server gate (`go test -count=1 -run TestHandlerCoverage ./parity/`)
found:
- LOGIN missing: `CUSTOM_PACKET` (Java `net/server/handlers/CustomPacketHandler.java`
  — read it; usually small) → add to `server/login/handlers.go` `handlers` map and a
  new file `server/login/custompacket.go` (+ tests).
- CHANNEL missing: `NOTE_ACTION`, `RING_ACTION`, `STRANGE_DATA` → port Java's
  `NoteActionHandler.java`, `RingActionHandler.java` (~531 lines: ring equip/unequip
  effects + couple/crush ring mechanics), and `StrangeDataHandler` (find via
  `PacketProcessor.java` `registerHandler(RecvOpcode.STRANGE_DATA, new ...())`) in
  new files `server/channel/notes_rings.go` and `server/channel/notes_rings_test.go`,
  with explicit `case opcodes.Recv_NOTE_ACTION, ...:` labels in `session.go` dispatch.

Rules: `git add <exact files>` only, never `git add -A` (other agents are editing other
files concurrently). Tests must pass (`go test` on your package). Report which batch
you are doing in the commit message.
