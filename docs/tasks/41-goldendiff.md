# Task 41 — golden-packet differential: Go vs LIVE Java, byte-diff

**You own:** `parity/golden_diff_test.go` + testclient extensions needed
to drive the JAVA server's channel flow (migration against real Java).

The validation loop's core: identical scripted sessions against Java
(8484/7575, running) and Go (boot in-process), diffing every packet:
1. Extend testclient to complete login→charlist→CHAR_SELECT→channel
   migration against the LIVE Java server (it already does this against
   Go — the Java side speaks the same protocol; differences will surface:
   fix the client, not the servers).
2. parity/golden_diff_test.go: run a scripted session (login, enter,
   5 moves, chat, NPC talk on the Cygnus intro NPC, attack attempt)
   against BOTH servers with a throwaway account on each, then diff:
   - opcode sequence per direction
   - payload bytes, masking volatile fields (IVs, timestamps, account
     ids, object ids, positions of life — mask by OFFSET TABLE you build
     from the packet builders)
3. Report every divergence as a FINDINGS.md entry (F-7...) — those are
   parity bugs for the system owners. The test FAILS on new divergences
   in covered flows (a growing golden set; unknown flows are warnings).
4. Java side caution: throwaway accounts only; clean up rows.
Commit as `parity: golden differential harness`.
