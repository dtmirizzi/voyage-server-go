# Package `data/wzsrc` — Direct-from-WZ Data Provider

`data/wzsrc` lets the server read MapleStory v83 `.wz` (`PKG1`) archive files
directly through the same `*data.Node` tree and `GetData(imgPath)` API used by
the JSON provider (`data.Provider`), without running the Node.js extractor or
storing extracted `.img.json` trees on disk.

## Pipeline Overview

```
  Etc.wz (PKG1 binary)
     │
     ▼  wz.Open(path)           — parses PKG1 header, version hash, directory tree, and all .img nodes
  *wz.File
     │
     ▼  wzsrc.Open(path)        — indexes directories and .img paths (sorted, mirrors data.Directory)
  *wzsrc.WzProvider
     │
     ▼  GetData("Commodity.img") — converts *wz.Image → *data.Node via wzsrc.ConvertImage
  *data.Node                    — identical tree shape/types/order to data.Provider.GetData
```

### Design Notes

- **Drop-in `DataSource` interface**: both `*data.Provider` and `*wzsrc.WzProvider`
  implement `wzsrc.DataSource` (`GetData(imgPath string) (*data.Node, error)` and
  `LoadCount() int64`), and `WzProvider.Root()` mirrors `data.Directory` / `data.FileEntry`.
- **Thin adapter without touching `data/`**: because `data.Node` has unexported
  fields, `ConvertImage` streams a `*wz.Image` into compact JSON bytes (preserving
  WZ child order, duplicate-key last-value-wins semantics, ECMAScript float formatting,
  canvas `_w`/`_h`/`_canvas` metadata, and sound `_sound`/`_ms` metadata) and feeds
  it to `data.Parse`.
- **Raw WZ access preserved**: `WzProvider.Image(imgPath)` exposes the underlying
  `*wz.Image` for callers that need lazy PNG decoding (`Canvas.Decode`) or raw
  audio (`Sound.ExportBytes`).
- **Empty mount-point directories**: `Base.wz` contains 15 empty placeholder
  subdirectories (`Character`, `Map`, `Mob`, etc.) that `wz-extract.mjs` never
  creates on disk. `WzProvider` preserves the archive's true directory entries;
  parity tests verify that any skipped stub subdirectories contain zero `.img` files.

## Parity Verification

Verified node-by-node (name, `DataType`, typed value, child order, and parent
pointers) against `~/voyage-monorepo/voyage-assets/` using
`TestRealWZParityWithJSON`:

| Archive | `.img` files | Nodes compared | Mismatches |
|---|---:|---:|---:|
| `Base.wz` | 3 | 416 | 0 |
| `TamingMob.wz` | 7 | 49 | 0 |
| `Etc.wz` | 22 | 110,107 | 0 |
| `String.wz` | 20 | 97,771 | 0 |
| `Quest.wz` | 6 | 156,338 | 0 |
| **Total** | **58** | **364,681** | **0** |

## Performance: `Etc.wz` (`wzsrc` vs JSON Provider)

Measured on Apple M4 Pro (`darwin/arm64`) loading all 22 `.img` files
(110,107 nodes) from `Etc.wz` (1.1 MiB binary) vs `voyage-assets/Etc/`
(22 `.img.json` files on disk):

```sh
go test -bench=BenchmarkEtc -benchmem -benchtime=2s ./data/wzsrc/...
```

| Benchmark | Time / op | Memory / op | Allocs / op |
|---|---:|---:|---:|
| `BenchmarkEtcWz_RawOpen` (`wz.Open` binary parse only) | **9.78 ms** | 17.2 MB | 351,684 |
| `BenchmarkEtcJSON_OpenAndLoadAll` (`data.NewProvider` + all `GetData`) | **40.86 ms** | 40.4 MB | 1,602,454 |
| `BenchmarkEtcWzSrc_OpenAndLoadAll` (`wzsrc.Open` + all `GetData`) | **53.55 ms** | 61.4 MB | 2,032,333 |
| `BenchmarkEtcJSON_GetDataAll` (provider open, read+parse all 22 JSONs) | **40.81 ms** | 40.4 MB | 1,602,347 |
| `BenchmarkEtcWzSrc_GetDataAll` (provider open, convert all 22 `.img`s) | **43.76 ms** | 44.2 MB | 1,680,596 |

### Takeaway

Parsing `Etc.wz` directly from binary (`wz.Open`) takes **9.78 ms** — **4.2x
faster** than parsing the extracted JSON files (**40.86 ms**). Nearly all of the
remaining **43.76 ms** in `wzsrc.GetData` is spent inside `data.Parse`
(`encoding/json.Decoder`) because `data.Node` has unexported fields and cannot
yet be constructed directly outside package `data`. Once package `data` exposes
a direct node builder, `wzsrc` can construct `*data.Node` trees straight from
`*wz.Node` without JSON marshaling/unmarshaling, cutting end-to-end `Etc.wz`
load time from ~54 ms down to ~11 ms (~3.7x faster than JSON) while removing
the extraction step entirely.
