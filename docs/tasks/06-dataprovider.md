# Task 06 — data provider: read the extracted WZ JSON assets

**You own:** `data/`. Do not modify other packages.

**Reference** (read-only):
- Java: `~/voyage-monorepo/apps/Voyage-Server/src/main/java/provider/json/`
  (JSONDataProvider and friends), `provider/Data.java`, `DataTool.java`,
  `provider/wz/DataType.java`.
- Real data: `~/voyage-monorepo/voyage-assets/` (3.8 GB, read-only!) — e.g.
  `Etc.wz.img.json`-style files: `voyage-assets/Etc/*.img.json`,
  `voyage-assets/String/*.img.json`, `voyage-assets/Item/*.img.json`.

## Scope

1. `data/node.go` — the typed node tree matching the extractor's JSON shapes:
   - plain object → map of children
   - `"_canvas"`, `"_w"`, `"_h"` → canvas node (path + dims)
   - `[x, y]` → vector node
   - `"_uol"` → UOL (reference) node
   - `"_sound"` → sound node
   - `[[x,y],...]` → convex node
   - scalars: int/string/float (with the extractor's exact JSON types)
2. `data/provider.go` — `Provider` loading a `.img.json` into the tree, with lazy
   child access; a `Directory` walking a top-level folder (Character, Item, ...).
   Mirror the Java `DataProvider`/`Data`/`DataEntity` semantics closely enough that
   a later `DataTool.GetInt/GetString` port is direct.
3. `data/lookups.go` — port `DataTool` value-extraction helpers (GetInt, GetString,
   getFloat, with the Java defaults-on-missing behavior).
4. Tests against the REAL assets folder:
   - Load `Etc` fully; assert node counts and 5 spot values you read from the JSON.
   - Lazy-loading: loading a directory must not parse every file eagerly (test with
     a temp dir + counter or file access checks).
   - UOL resolution (resolve `..`-relative paths) — port the Java UOL semantics.
   - Skip gracefully if the assets folder is absent (CI: `t.Skip`).

## Acceptance criteria

1. `go test ./data/...` green locally against the real assets; `-race` clean.
2. No external deps (encoding/json only).
3. Cite Java files in comments. Handle the extractor's exact JSON shapes —
   read real files first, do not guess.
