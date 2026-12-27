# Task 24 — fix the Pass 2 findings

**You own:** edits to `server/login/packets.go` (+ its test), `data/lookups.go`
(+ test), `config/config.go` (format only), `wz/` recursion guard,
`testclient/capture.go` redaction. All fixes come with regression tests.
Other agents are working in `server/channel/` and `testclient/` new files —
do not touch those files; capture.go edits are fine (different file).

Fix each item in `docs/FINDINGS.md`, following its reproduction steps, then set
the finding's Status to fixed with the commit hash:

1. **F-1** — `server/login`: hasSPTable misses Evan 2001 → CHARLIST misalignment.
   Use `character.Job.HasSPTable`; add the 2001 case + the reproduction as a
   regression test (assert 146 bytes and a clean parse).
2. **F-2** — `data`: GetFloat must truncate like Java (config USE_UNIT_PRICE
   semantics); rename exact reads; add `GetFloatPathTruncated` if the finding
   suggests it; regression tests with 1.5 → 1, 0.8 → 0.
3. **config** — run `make lint`; fix all reported issues (formatting).
4. **wz recursion** — add a depth limit to the WZ reader's recursive descent
   (find the finding in QUALITY.md Pass 2 notes; guard + test with a crafted
   deep file).
5. **testclient redaction** — extend `redactLoginPasswordPayload` to also
   redact PIC/PIN fields in captures (find the packet shapes in
   login flow code; at minimum document + redact the known offsets).

Run the FULL toolchain after: `make build test test-race lint cover fmt`.
Commit as `fix: F-1 charlist job 2001`, `fix: F-2 float truncation`, etc.
