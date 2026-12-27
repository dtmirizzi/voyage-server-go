# Task 16 — wz-backed data source: the black-box pipeline

**You own:** `data/wzsrc/`. Do NOT touch other packages or go.mod.

**Goal (the project's founding wish):** the server reads `.wz` files DIRECTLY —
no Node extractor, no JSON — through the same `data` interfaces.

**Reference**:
- Landed: `wz/` (reader producing a typed tree), `data/` (the provider
  interfaces + JSON loader, node shapes)
- Real WZ files: `~/Downloads/wz83-staging/` (small ones: Base, TamingMob,
  Etc, String, Quest, Morph)
- Extracted JSON for parity comparison: `~/voyage-monorepo/voyage-assets/`

## Scope

1. Read `data/`'s node types and provider interface first. If they're not
   trivially implementable from a `wz` tree, write an adapter (a thin
   conversion layer wz.Node → data.Node) rather than changing `data/`.
2. `data/wzsrc/provider.go` — a `WzProvider` implementing the same interface
   as the JSON provider: open a .wz file, list its IMG entries as the
   directory tree, expose per-IMG node trees.
3. Parity test — THE test: for Etc.wz, String.wz, Quest.wz, TamingMob.wz,
   Base.wz: the tree from `data/wzsrc` must EQUAL the tree from the JSON
   provider (same node names, same values, same shapes) — node-by-node deep
   comparison. Any mismatch is a bug in `wz/` or `data/` — report it, fix if
   it's in wzsrc; if the fix belongs in `wz/` (someone else's package),
   document it in the test output and skip that node with a clear message.
4. `data/wzsrc/README.md` — how the direct-from-WZ pipeline works, and the
   performance comparison: time to load Etc.wz via wzsrc vs JSON provider
   (report numbers in the README, measure in a benchmark test).

Acceptance: parity test green on the five small WZ files; benchmarks committed.
