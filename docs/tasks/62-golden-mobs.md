# Task 62 — make the golden diff robust to live mob-respawn state (F-9)

**You own:** `parity/golden_diff_test.go` (+ a helper file `parity/normalize.go`
if useful) and `docs/FINDINGS.md` (mark F-9 fixed). No other package edits.

Reproduce: `go test -count=1 -run TestGoldenDiffLiveJava/cygnus_training_mob_attack -v ./parity/`
The `enter` phase currently fails: Java sends 23 SPAWN_MONSTER/SPAWN_MONSTER_CONTROL pairs,
Go sends 24 (the map has 24 mob spawns in the assets; the live Java server has one dead on a
respawn timer). Positional comparison misaligns and reports false divergences.

Fix (per F-9):
1. Normalize the SPAWN_MONSTER / SPAWN_MONSTER_CONTROL packets before comparison: sort them
   (e.g. by their masked payload / mob id) so a live count difference does not misalign the
   rest of the sequence. Keep the strict payload comparison for everything else.
2. Add a positive assertion that Go's spawn count EQUALS the map's spawn count read from the
   assets (`~/voyage-monorepo/voyage-assets/Map/Map/**/<mapID>.img.json`, count life entries
   with type "m"). That turns "Go matches the data" into a hard check independent of the Java
   server's live state. Skip the assertion if the assets folder is absent.
3. Keep a way to run the strict ordered comparison when the Java server is freshly restarted
   (e.g. an env var `GOLDEN_STRICT=1` that disables the normalization).

Then `go test ./parity/` must pass with the running Java server. Verify by running the full
parity package. Commit as `parity: tolerate live mob respawn in golden diff (F-9)`.
