# Task 02 — net/packet + net/opcodes: the packet codec and opcode tables

**You own:** `net/packet/` and `net/opcodes/`. Nothing else.

**Java reference** (read-only):
- `~/voyage-monorepo/apps/Voyage-Server/src/main/java/net/packet/OutPacket.java`
- `.../net/packet/InPacket.java`
- `.../net/packet/ByteBufOutPacket.java` and `ByteBufInPacket.java` (the real codec)
- `.../net/opcodes/RecvOpcode.java` and `.../net/opcodes/SendOpcode.java`
- Usage examples: `tools/PacketCreator.java` (writes), `net/server/channel/handlers/*` (reads)

**Port to:**
- `net/packet/writer.go` — `Writer` with `WriteByte/Short/Int/Long/Float/Double/ASCIIString/MapleString/Bytes/Pos/ZeroBytes` etc. (match the Java method set you actually find)
- `net/packet/reader.go` — `Reader` with the read counterparts + `Available/Seek/ReadLengthPrefixedString`
- `net/packet/packet_test.go`
- `net/opcodes/recv.go`, `net/opcodes/send.go` — enum values as typed constants

## Notes

- Maple packets are LITTLE-endian; strings are length-prefixed with a 2-byte or 4-byte
  length (find both variants in `PacketCreator.java` — e.g. Maple ASCII strings and the
  null-terminated ones). Match each exactly.
- RecvOpcode/SendOpcode: port every value, keeping the Java names. Generate the Go file
  mechanically (write a small throwaway script that parses the Java enum if you like —
  but commit only the generated .go, formatted by `go fmt`).
- Fixed strings have a trailing 0 byte in some variants; verify against Java
  implementations, do not guess.
- `Reader` should record its position and have a `Remaining()`; the Java `InPacket`
  tracks available bytes similarly.

## Acceptance criteria

1. `go test ./net/...` passes with round-trip tests: every write method → read method
   identity, including edge cases (negative shorts/ints, empty strings, odd lengths).
2. A table test feeds at least 5 realistic packets assembled by reading
   `PacketCreator.java` methods (e.g. `getServerList`, `getCharInfo` fragments — pick
   simple ones) and asserts the byte layout.
3. Opcode count matches the Java enums (write a test asserting the count).
4. `go vet` clean; `-race` clean; stdlib only.
5. Comments citing the Java file + method for each ported function.

Commit as `net/packet: port codec`, `net/opcodes: port tables` etc.
