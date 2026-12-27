# Task 05 — login server: TCP, handshake, and the login flow

**You own:** `server/login/`, `database/`, and (if needed) `net/session/`. Do not
modify `crypto/`, `net/packet/`, `net/opcodes/` except read-only use.

**Approved external dependencies (the ONLY ones):** `github.com/go-sql-driver/mysql`
and `golang.org/x/crypto` (bcrypt). Add to go.mod; the README's stdlib rule is
relaxed for exactly these two.

**Java reference** (read-only):
- `net/netty/LoginServer.java`, `LoginServerInitializer.java`, `ServerChannelInitializer.java`
- `net/netty/ClientKeyHandler.java`, `ServerHandler.java` (pipeline: decoder → key → handlers)
- `net/encryption/PacketEncoder.java`, `PacketDecoder.java` (frame + cipher order)
- `net/server/handlers/login/*.java` (20 handlers; port the flow, see scope)
- `tools/PacketCreator.java` (login-related packet builders: getServerList, getCharList,
  getAuthSuccess / login responses)
- `config.yaml` (login port 8484; DB config)

## Scope: the login flow, end to end

1. **Connection layer** (`server/login/`):
   - TCP listener (port from config, default 8484), graceful shutdown via context.
   - Per-connection session: read 4-byte length headers, verify via the ported
     header check, decrypt with the session's MapleAES state, dispatch by RecvOpcode.
   - Handshake: send the server hello (find the exact bytes in the Java
     `ServerChannelInitializer` / `LoginServer` — the version + IV exchange packet),
     set up both directions' ciphers from the sent/received IVs.
   - Voyage-specific: `ClientKeyHandler` expects the client key packet FIRST on
     each connection (the web client relay sends it) — port that check.
2. **Database layer** (`database/`):
   - `database/sql` + go-sql-driver; DSN from env `VOYAGE_DB` defaulting to
     `root@tcp(127.0.0.1:3307)/voyage` (matches the running dockerized server).
   - Account lookups: name, password (bcrypt), banned, loggedin, character slots.
     Match the Java queries in `net/server/handlers/login/LoginPasswordHandler.java`.
3. **Login handlers** — the full sequence a real client performs:
   - `LoginPassword` (auth + state transitions incl. the automatic-registration path)
   - `ServerlistRequest` (world/channel list — one world, 3 channels, matching the
     running Java server's output), `ServerStatus`, `CharlistRequest`,
     `ServerStatusRequest`, `RelogRequest`, `AcceptToS`, `SetGender`, `RegisterPin/Pic`
     and `AfterLogin` transitions as the Java flow requires (PIC/PIN checks).
   - Character creation/listing can be limited to the DB read side (charlist) —
     full `CreateChar` is a later phase.

## Testing

- Unit tests: fake `net.Conn` pairs (in-memory pipe) driving the session layer;
  bcrypt with precomputed hashes; assert exact outbound packet bytes for the
  handshake and at least 3 login responses (golden hex built by reading the Java
  `PacketCreator` code).
- Integration test (skipped unless `VOYAGE_DB` set... it IS set by default — keep it
  running against the local dockerized MySQL): log in with the real `admin` account
  from the live DB (password in `~/voyage-monorepo/apps/Voyage-Server/.env` — do not
  hardcode it; read from env `VOYAGE_ADMIN_PASSWORD` and skip if unset).
  WARNING: integration tests must NOT corrupt live state — read-only queries only,
  no UPDATE of `loggedin` in tests (the Java server is running on this DB).
- `cmd/voyaged/main.go`: add a `-login` flag that starts ONLY the login listener
  (default off) so it can run beside the Java server without port conflicts.
  Use port 8485 in dev mode via env `VOYAGE_LOGIN_PORT`.

## Acceptance criteria

1. `go test ./...` + `-race` green; `make lint` clean.
2. `bin/voyaged -login` (on 8485) completes a scripted full login handshake with a
   real client-shaped byte sequence in an integration test.
3. Every ported handler cites its Java file. No writes to live tables in tests.
