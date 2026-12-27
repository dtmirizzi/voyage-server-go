# Task 04 — golden vectors: prove crypto parity against the real Java code

**You own:** `crypto/golden/` (test data + tests). Do not modify `crypto/*.go` except
to fix a proven parity bug — if you find one, fix it and note it in the commit message.

**Goal:** byte-for-byte proof that the Go crypto matches the actual Java implementation
(not just round-trip self-consistency).

## Getting the Java classes

The compiled Java server jar is inside the running Docker container:

```sh
mkdir -p /tmp/voyage-java
docker cp voyage-server:/opt/server/voyage-server.jar /tmp/voyage-java/
```

Java 21 is available either locally or inside the `voyage-server` image
(`docker run --rm -v /tmp/voyage-java:/work -w /work voyage-server java ...`).

Write a single-file Java harness (Java 21 supports `java -cp jar Harness.java`):

- Fixed IVs: at least `[0x01,0x02,0x03,0x04]` and three random-looking 4-byte IVs.
- Fixed plaintexts: empty, 1 byte, 4, 5, 16, 17, 255, 256, 1455, 1456, 1457, 4096 bytes
  (deterministic pseudo-random fill, e.g. seeded from the length).
- For each: run `MapleAESOFB.encrypt(...)` — and the full netty pipeline order
  (Shanda before AES on send) exactly as `PacketEncoder.java` does — plus
  `getPacketHeader` outputs, and `MapleCustomEncryption.encryptData/decryptData`.
- IMPORTANT: Java's MapleAESOFB mutates IV state per call; capture the IV *before
  and after* each operation in the vectors.
- Dump everything as JSON: `{iv_in, iv_out, input_hex, output_hex, ops: [...]}` into
  `crypto/golden/testdata/*.json`. Commit the vectors AND the harness source in
  `crypto/golden/java/Harness.java` (for reproducibility).

## Go side

`crypto/golden/golden_test.go`: load every vector file, replay the operations with
the Go `crypto` package, assert byte equality of every output AND every final IV.

## Acceptance criteria

1. `go test ./crypto/...` green; vectors cover the listed lengths and chunk-boundary
   sizes (1455/1456/1457, 2909/2910/2911).
2. If any vector mismatches: that is a real parity bug in `crypto/` — fix it,
   re-verify, and describe the fix in the commit (`crypto: fix AES parity in ...`).
3. Harness file committed; `docs/QUALITY.md` untouched.
