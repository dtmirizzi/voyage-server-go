# Proving the Go port has no gaps

You cannot prove a port complete by reading it. You can by turning "done" into a set of
**mechanical checks over the whole surface**, each of which fails until the gap is shut.
Sample-based confidence ("I tested some scripts") is not proof; exhaustive checks over
every method, opcode and script are.

This is the set we run, and what each one proves.

## 1. Inbound packet handlers — `internal/parity/coverage_test.go`

Parses the Java `PacketProcessor` per registration method (login vs channel) and requires
every `RecvOpcode` Java registers to have a Go dispatch case.

- List: generated from Java; committed as `internal/parity/java_login_handlers.txt`,
  `internal/parity/java_channel_handlers.txt`.
- Proves: no client packet is silently dropped.
- **Now: 167/167 — passing.**

## 2. Outbound packets — `internal/parity/send_surface_test.go`

Every `SendOpcode` the Java server emits is a packet a client can be shown. The test
requires each to be referenced by the Go source (`opcodes.Send_X`) or allowlisted.

- List: `internal/parity/java_send_opcodes.txt` (252). Allowlist: `internal/parity/send_allowlist.txt`.
- Proves: the Go server can produce every packet the client expects, so no feature is
  invisible (e.g. `NOTIFY_LEVELUP` — Go never sent it, so a level-up showed nothing).
- **Now: 75 of 252 never sent.**

## 3. Script API surface — `internal/parity/api_surface_test.go`

The wrapper classes in the Java server *are* the scripting API: a script calls their
public methods through `cm` / `qm` / `pi` / `ms` / `rm` / `eim` / `em`, and every public
method is reachable. The test requires each to be provided by the Go bridge or listed in
`internal/parity/api_allowlist.txt` with a reason.

- List: `internal/parity/java_script_api.txt` (338 methods). Allowlist: `internal/parity/api_allowlist.txt`.
- Proves: no script call reaches an `undefined`/not-ported method.
- **Now: 103 of 338 missing.**

## 4. Whole script corpus — `internal/parity/script_corpus_test.go`

Executes **all 1,921** Java-era scripts through the goja bridge and classifies each
failure: `api_gap` (the bridge is missing something), `java_type` (host access) or
`script_bug` (the original script). The gate is a recorded baseline it must not regress
against, and `api_gap` must be 0.

- Proves: every script that ships loads and runs; the missing-API list is empty, not
  sampled.
- Note: this catches gaps that only appear at a *particular branch/dialog step*, which
  the static lists cannot.

## 5. Byte parity against the live Java server — `internal/parity/golden_diff_test.go`

Drives identical scripted sessions against the **real Java server** and Go and byte-diffs
every packet, with volatile fields masked. Divergences become findings.

- Proves: for the flows it covers, Go and Java are indistinguishable on the wire.
- Its coverage is a *growing set* of flows; the other gates bound what it can miss.

## 6. The real client can play — `tools/clientcheck`

Opens the actual web client in a headless browser and registers → creates a character →
enters the world → **presses jump and attack**. 

- Proves: the player-visible loop works end to end, exactly as a person experiences it.

## 7. Data layer (planned)

The same treatment for the database: parse Java's `INSERT`/`UPDATE`/`SELECT` column lists
for the tables the Go server uses and require every column to be read/written by Go, or
allowlisted. Not yet built.

---

## What the numbers mean together

| layer | check | now |
|---|---|---|
| inbound packets | handler coverage | **167/167 ✓** |
| outbound packets | send opcodes | 75 of 252 missing |
| script API | wrapper surface | 103 of 338 missing |
| scripts | corpus execution | regression from the upstream pull |
| wire | golden differential | passing (growing set) |
| player | clientcheck | passing |

**"No gaps" is: every one of these reads zero missing, with the allowlists empty.** The
allowlists exist so an omission is a written, reviewable decision rather than an accident —
which is the difference between "we think it's done" and "it is provably done".

Regenerate the Java-derived lists with `go generate ./parity` (see `internal/parity/gen.sh`).
