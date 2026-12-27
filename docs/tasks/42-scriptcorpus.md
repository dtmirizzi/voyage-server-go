# Task 42 — script corpus harness: all 1,916 scripts through goja

**You own:** `parity/script_corpus_test.go` (+ a small runner in script/ if
needed — additive only).

1. For every script in ~/voyage-monorepo/apps/Voyage-Server/scripts
   (npc/709, portal/458, reactor/292, quest/253, event/108, map/90,
   item/2): load and EVAL it in a goja runtime with the landed script/
   bridge's fixture environment (a fake cm/qm/pi). Assert: no load
   exception. For npc+quest scripts: drive the conversation 5 steps
   (action(1,0,0) x5 or until dispose) — no runtime exception.
2. Classify failures: (a) script-bridge API gaps (a method not ported —
   the useful list), (b) Java.type host access (the 235 scripts — the
   shims), (c) script bugs in the original corpus (report, don't fix).
   Write the classification to parity/script_corpus_report.json (counts
   per category + the missing-API list) — that list becomes the next
   scripting task's spec.
3. The test fails on category (a) count > 0? No — it fails only if the
   corpus RUNS worse than the recorded baseline (regression gate); the
   report drives the port forward.
Commit as `parity: script corpus harness`.
