# Task 08 — testclient: synthetic protocol client + golden capture

**You own:** `testclient/`. Do NOT touch other packages or `go.mod` (stdlib +
existing repo packages only: `crypto`, `net/packet`, `net/opcodes` are all DONE).

**This is the parity oracle builder.** The Java server is RUNNING on this machine
(login 8484, channels 7575-7577, MySQL 127.0.0.1:3307, admin password in env file
`~/voyage-monorepo/apps/Voyage-Server/.env` VOYAGE_ADMIN_PASSWORD). Your client
speaks the REAL protocol to it.

**Java reference**: `net/netty/ClientKeyHandler.java` (the first packet a Voyage
client sends: the client key), `net/server/handlers/login/*.java` (what the client
must send and in what order), `tools/PacketCreator.java` + `net/opcodes/SendOpcode.java`
(client→server opcodes are RecvOpcode from the server's view), and the web client's
own connection code: `~/voyage-monorepo/apps/Voyage-Client/src/` (search for the
login packet construction — it is the definitive client-side reference!).

## Scope

1. `testclient/client.go` — a `Client` struct: dial, perform the Voyage handshake
   (client key packet first, then receive the server hello with IVs, set up MapleAES
   both directions using the ported crypto), then a `Send(opcode, payload)` and
   `Recv() (opcode, payload)` API with full framing (length header + cipher).
2. `testclient/login.go` — scripted login: LoginPassword → serverlist → charlist,
   building exactly the packets the real web client builds (byte-compare against
   the Java handler's expectations; the relay logs in `docker compose logs` on the
   server will show parse errors if you get it wrong — use them as feedback).
3. `testclient/capture.go` — golden capture: run a scripted session against the
   live Java server and record every exchange to `testclient/captures/*.json`
   (direction, opcode name, hex payload, timing). Use the `admin` account
   (read the password from env `VOYAGE_ADMIN_PASSWORD`, skip if unset).
   NEVER corrupt live state: sessions may log in (the `loggedin` column flips) —
   always disconnect cleanly at the end; do not delete characters or edit data.
4. Unit tests with a fake in-memory server speaking the same framing.

## Acceptance criteria

1. `go test ./testclient/...` green; the capture integration test (env-gated)
   completes a full login→charlist against the live Java server.
2. At least one committed capture session in `testclient/captures/`.
3. Clean disconnect (server `loggedin` back to 0 — verify via mysql if needed).
4. This package becomes the base of the later load generator — design the API
   accordingly (timeouts, context, one struct per connection).
