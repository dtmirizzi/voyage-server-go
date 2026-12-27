# Package `wz` — MapleStory v83 WZ (PKG1) Format & Library

Pure-Go reader and writer for MapleStory v83 WZ (`PKG1`) archive files, with no external dependencies.
The implementation mirrors `Voyage-Wz-Extractor/wz-extract.mjs` (the reference Node.js extractor) for both parsing and round-trip generation.

## API Overview

- **Read**: `wz.Open(path)` / `wz.Read(data)` → `*wz.File` containing a typed directory (`*wz.Dir`), image (`*wz.Image`), and ordered property node (`*wz.Node`) tree.
- **Write**: `wz.Write(f)` / `wz.WriteFile(path, f)` → valid `PKG1` archive readable by both `wz.Read` and `wz-extract.mjs`.
- **Canvas / PNG**: `(*wz.Canvas).Decode()` → `*image.NRGBA` (straight-alpha RGBA); `(*wz.Canvas).EncodePNG()` / `wz.EncodePNG(img)` → standard PNG bytes; `wz.DecodePixels` / `wz.EncodePixels` / `wz.InflateCanvas` / `wz.DeflateCanvas`.
- **Sound**: `(*wz.Sound).ExportBytes()` → `(".mp3", raw)` or `(".wav", riffHeader+pcm)`.
- **Comparison / Tooling**: `wz.Equal(a, b)` for deep tree equality; `(*wz.Image).ToJSONMap(relBase)` for JSON-parity comparison with `wz-extract.mjs`.

---

## Binary Format Specification (v83 GMS `PKG1`)

All multi-byte integers are **little-endian** unless explicitly noted.

### 1. Archive Header

| Offset | Size | Type | Description |
|--------|------|------|-------------|
| `0x00` | 4 | ASCII | Magic `"PKG1"` |
| `0x04` | 8 | `uint64` | `DataSize` (`len(file) - Start`) |
| `0x0C` | 4 | `uint32` | `Start` — byte offset of the encrypted version header (typically `60` / `0x3C`) |
| `0x10` | `Start - 16` | ASCII+NUL | NUL-terminated copyright string (`"Package file v1.0 Copyright 2002 Wizet, ZMS\0"`) |
| `Start` | 2 | `uint16` | `EncVersion` — 1-byte version checksum stored as `uint16` |
| `Start + 2` | ... | Dir table | Root directory table |

### 2. Version Hash & Offset Obfuscation

For a decimal version string `S` (e.g. `"83"`):

```
h = 0
for each ASCII byte c in S:
    h = (h * 32 + c + 1) mod 2^32
enc = 0xFF ^ (h >> 24) ^ ((h >> 16) & 0xFF) ^ ((h >> 8) & 0xFF) ^ (h & 0xFF)
```

For GMS v83: `h = 1876` (`0x0754`), `enc = 0x00AC`.

Each directory entry stores a 32-bit obfuscated offset `stored` at absolute byte position `fieldPos`:

```
// Decode (wz-extract.mjs lines 214-221)
k = uint32(^(fieldPos - Start))
k = uint32(k * h - 0x581C3F6D)
k = rotl32(k, k & 0x1F)
offset = (k ^ stored) + Start * 2

// Encode (inverse; requires offset >= Start * 2)
stored = (offset - Start * 2) ^ k
```

> **Writer invariant**: Any referenced directory or `.img` offset must be `>= Start * 2` (`120` for standard headers) so unsigned 32-bit subtraction never wraps under JavaScript's `>>> 0` arithmetic.

### 3. Compressed Primitives & String Encryption

- **Compressed `int32` (`cint`)**: read `int8 b`; if `b == -128` (`0x80`), read `int32`, else value is `int32(b)`.
- **Compressed `int64` (`clong`)**: read `int8 b`; if `b == -128` (`0x80`), read `int64`, else value is `int64(b)`.
- **Encrypted String (`str`)**: uses the embedded 64 KiB GMS keystream (`wz/key_gms.bin`). Read `int8 s`:
  - `s == 0`: empty string `""`.
  - `s > 0` (**UTF-16LE**): `len = (s == 127) ? i32() : s`. Starting with `mask = uint16(0xAAAA)`, each code unit `i` is `u16() ^ mask ^ (key[2i] | key[2i+1]<<8)`, incrementing `mask` each step.
  - `s < 0` (**Single-byte Latin-1 / ASCII**): `len = (s == -128) ? i32() : -s`. Starting with `mask = uint8(0xAA)`, each byte `i` is `u8() ^ mask ^ key[i]`, incrementing `mask` each step.
- **String Block (`strBlock(imgOff)`)** inside `.img` sections:
  - Tag `0x00` or `0x73`: inline `str()`.
  - Tag `0x01` or `0x1B`: `int32 relOff` → `str()` located at `imgOff + relOff` (pointing to the `int8` length prefix of the previously written string).

### 4. Directory Tables

A directory begins with `count = cint()`, followed by `count` entries:

| Type byte | Layout | Meaning |
|-----------|--------|---------|
| `1` | Skip 10 bytes | Unused/placeholder entry (skipped) |
| `2` | `int32 ref` → jump to `Start + ref`, read `u8 type` (`3` or `4`) + `str()`, restore cursor; then `cint size`, `cint checksum`, `u32 storedOffset` | Deduplicated entry name |
| `3` | `str() name`, `cint size`, `cint checksum`, `u32 storedOffset` | Subdirectory |
| `4` | `str() name`, `cint size`, `cint checksum`, `u32 storedOffset` | `.img` property tree |

Every `.img` entry's first byte at `offset` must be `0x73` (inline `"Property"`) for version auto-detection.

> **Reader limits**: `wz.Read` rejects directories or properties nested deeper than 128 levels, and a directory that is listed twice (a loop). The extractor has neither check; the v83 files stay under 10 levels.

### 5. `.img` Property Encoding Table

An `.img` begins with `strBlock` `"Property"` (inline `0x73`), 2 zero bytes, and a property list (`cint count`, then `count` entries of `strBlock name`, `uint8 tag`, payload):

| Tag | Kind | Payload |
|-----|------|---------|
| `0` | `KindNull` | *(none)* |
| `2`, `11` | `KindInt16` | `int16` |
| `3`, `19` | `KindInt32` | `cint` |
| `4` | `KindFloat32` | `uint8 flag`: if `0x80` then `float32`, else `0.0` |
| `5` | `KindFloat64` | `float64` |
| `8` | `KindString` | `strBlock` |
| `9` | Extended | `uint32 byteLen`, followed by `byteLen` bytes starting with `strBlock extType` (see below) |
| `20` | `KindInt64` | `clong` |

#### Extended Property Types (Tag `9`)

| `extType` | Kind | Payload (after `extType`) |
|-----------|------|---------------------------|
| `"Property"` | `KindProperty` | 2 zero bytes + property list |
| `"Shape2D#Vector2D"` | `KindVector` | `cint x`, `cint y` |
| `"Shape2D#Convex2D"` | `KindConvex` | `cint n`, followed by `n` nested extended objects (without tag `9` or length prefix) |
| `"UOL"` | `KindUOL` | 1 zero byte + `strBlock target` |
| `"Canvas"` | `KindCanvas` | `1` zero byte, `u8 hasChildren` (if `1`: 2 zero bytes + property list), `cint width`, `cint height`, `cint fmt1`, `u8 fmt2`, `4` zero bytes, `int32 (len+1)`, `1` zero byte, `len` bytes of pixel stream |
| `"Sound_DX8"` | `KindSound` | `1` zero byte, `cint dataLen`, `cint durationMs`, `51` bytes header, `u8 fmtLen`, `fmtLen` bytes `WAVEFORMATEX`, `dataLen` bytes audio data |

### 6. Canvas Compression & Pixel Formats

Canvas `RawData` is either:
- A standard zlib stream (big-endian 2-byte header in `{0x789C, 0x78DA, 0x7801, 0x785E}`), or
- A sequence of `listWz`-encrypted blocks `[int32 len][len bytes XOR key_gms[0:len]]...` whose concatenation is a zlib stream.

Combined format `fmt = fmt1 + fmt2`:

| `fmt` | Constant | Layout | Decoder | Encoder |
|-------|----------|--------|---------|---------|
| `1` | `FormatBGRA4444` | 2 B/px: `lo=(G4<<4)\|B4`, `hi=(A4<<4)\|R4` | Yes | Yes |
| `2` | `FormatBGRA8888` | 4 B/px: `B, G, R, A` (straight alpha) | Yes | Yes |
| `3` | `FormatDXT3Gray` | DXT3 4×4 blocks (16 B/block) | Yes | — |
| `513` | `FormatRGB565` | 2 B/px: `R5:G6:B5` LE, `A=255` | Yes | Yes |
| `517` | `FormatRGB565Block` | 2 B per 16×16 block: `R5:G6:B5` LE, `A=255` | Yes | Yes |
| `1026` | `FormatDXT3` | DXT3 4×4 blocks (16 B/block) | Yes | — |
| `2050` | `FormatDXT5` | DXT5 4×4 blocks (16 B/block) | Yes | — |
