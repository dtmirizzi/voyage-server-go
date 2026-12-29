# Task 72 — fix the coverage gate so it checks real handler registration per server

**You own:** `parity/coverage_test.go` and `parity/gen.sh` plus new committed list
files in `parity/` (and `parity/java_login_handlers.txt`, `parity/java_channel_handlers.txt`).
Do NOT touch `server/` or `admin/` (other agents are editing those).

**Why the old gate lied:** `parity/gen.sh` generated `gocovers.txt` by running
`grep -rhoE 'opcodes.Recv_[A-Z0-9_]+' server/` over EVERYTHING under `server/` — tests
and both login and channel dispatch tables combined. So:
- `Recv_CREATE_CHAR` counted as covered because `server/login/session_test.go` mentions it in a test asserting it is IGNORED (it was never registered in `server/login/handlers.go`).
- `Recv_CHECK_CHAR_NAME` counted as covered because `server/channel/misc.go` handles it on the CHANNEL (cash-shop name check), while Java registers it on LOGIN (`CheckCharNameHandler`) too — Java registers it in BOTH `registerLoginHandlers` and `registerChannelHandlers`.
The gate reported 167/167 while `CREATE_CHAR` was completely unimplemented.

**What the gate must do now (real dispatch, per server):**
1. **Java side** — parse `net/PacketProcessor.java` per registration method:
   - `registerLoginHandlers()` + `registerCommonHandlers()` (only the calls in those methods, NOT in `registerChannelHandlers` — parse method bodies by brace matching, not whole-file regex).
   - `registerChannelHandlers()` + `registerCommonHandlers()`.
   Write the two sorted lists to committed files `parity/java_login_handlers.txt` and
   `parity/java_channel_handlers.txt` (via `gen.sh`, run from Java source when present at
   `$VOYAGE_JAVA_SRC` or `../voyage-monorepo/apps/Voyage-Server`), and commit them so CI runs without Java.
2. **Go side** — determine which opcodes each Go server ACTUALLY dispatches:
   - **Login**: the keys in the `handlers` map literal in `server/login/handlers.go`
     (the `opcodes.Recv_XXX:` entries inside `map[opcodes.RecvOpcode]handler{ ... }` in `init()`).
     Do NOT count `default:` fallthroughs or files elsewhere.
   - **Channel**: `case opcodes.Recv_X:` labels in the `dispatch` switch in
     `server/channel/session.go` (only `session.go`, not `_test.go`, not other files).
     Also handle the `default:` fallthrough to `handleMisc` IF `handleMisc` actually
     handles opcodes: parse the `case opcodes.Recv_X:` labels in
     `server/channel/misc*.go` functions called from `default` (or from the top-level
     switch) — extract all `case opcodes.Recv_...:` labels across non-test files in
     `server/channel/` EXCEPT files that are not part of session dispatch? No: every
     non-test `.go` file in `server/channel/` IS part of the channel server, so
     `case opcodes.Recv_...:` labels in `server/channel/*.go` (excluding `*_test.go`) are
     a sound approximation of channel-handled opcodes — but ONLY `case` labels (never
     `req(opcodes.Recv_...)` calls or comments). For login the `handlers` map is exact
     and complete (login has one dispatch table in `handlers.go` — verify by reading
     `server/login/handlers.go`; if login has another dispatch table, include its map keys).
3. Tests:
   - `TestHandlerCoverage` fails listing any Java-registered opcode missing from that
     server's Go dispatch table (separately listing missing LOGIN and missing CHANNEL opcodes).
     **Right now `CREATE_CHAR` and login `CHECK_CHAR_NAME` MUST appear in its failure output**
     (verify that, run it, include the failure output in your notes, and leave the test
     asserting strict parity — I will merge this after the createchar agent lands so CI passes).
   - `TestJavaHandlerListMatchesSource` checks committed lists against Java source when
     `VOYAGE_JAVA_SRC` (or the default relative path) is available; skips cleanly otherwise.
   - Add a regression test with a tiny fixture string proving `parseJavaHandlersInMethods`
     does not mix login vs channel bodies and ignores braces in strings/comments.
Commit as `parity: per-server dispatch-based coverage gate` — explicit git add of only your files.
