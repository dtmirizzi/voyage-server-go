# Task 01 — crypto: port MapleAES-OFB + Shanda

**You own:** the `crypto/` package. Nothing else.

**Java reference** (read-only, never edit):
- `~/voyage-monorepo/apps/Voyage-Server/src/main/java/net/encryption/MapleAESOFB.java`
- `~/voyage-monorepo/apps/Voyage-Server/src/main/java/net/encryption/MapleCustomEncryption.java` (Shanda)
- Usage context: `net/netty/ClientKeyHandler.java` (how IVs are set up per session)

**Port to:**
- `crypto/aes.go` — AES-256-OFB Maple session cipher
- `crypto/shanda.go` — the Shanda byte-rotation cipher
- `crypto/aes_test.go`, `crypto/shanda_test.go`

## What to port, exactly

From `MapleAESOFB.java`:
- The fixed AES key (the 32-byte `MapleStory`-key constant in the Java source).
- `encrypt` / `decrypt` per 4-byte block with the IV chained via `multiplyIV`
  (LFSR-ish IV advancement after every 4 bytes / 0xF block step — match the Java
  semantics byte for byte, including the unaligned tail handling).
- `getHeader` / `getHeaderLen`-style packet framing helpers: the 4-byte
  length-header written before each packet, and `checkLength`-style masking.
- The per-connection IV pair (client→server and server→client directions).

From `MapleCustomEncryption.java` (Shanda):
- `encryptBytes` / `decryptBytes` — the rolling XOR/rotate scramble applied to
  the payload BEFORE AES on send and AFTER AES on receive (verify the order by
  reading `ClientKeyHandler.java` / the netty pipeline, not by assuming).

Use Go stdlib `crypto/aes` + `crypto/cipher` OFB as the block primitive, but note
the Maple variant advances/uses the IV in its own way per block — replicate the
Java data flow, do not assume stdlib semantics match.

## Acceptance criteria

1. `go test ./crypto/...` passes, including:
   - Round-trip: for random data of lengths 1..257, `Decrypt(Encrypt(data)) == data`
     through the full netty-order pipeline (Shanda + AES + Shanda-inverse on both sides).
   - IV advancement: encrypting with the same state twice produces different
     ciphertext, and decrypting the second output with the advanced state succeeds.
   - Header: `Header(n)` encodes length with the Maple masking; `ParseHeader`
     (if you port it) round-trips.
2. `go vet` clean, `go test -race ./crypto/...` clean.
3. No external dependencies. Stdlib only.
4. Comments citing the Java file + method for each ported function.

Commit as `crypto: port MapleAESOFB`, `crypto: port Shanda` etc.
