package wz

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionHashAndOffsets(t *testing.T) {
	hash, enc := VersionHash(83)
	if hash != 1876 {
		t.Fatalf("VersionHash(83) hash = %d, want 1876", hash)
	}
	if enc != 0xac {
		t.Fatalf("VersionHash(83) enc = 0x%02x, want 0xac", enc)
	}

	const start uint32 = 60
	for _, tc := range []struct {
		fieldPos uint32
		target   uint32
	}{
		{62, 120},
		{80, 121},
		{100, 5000},
		{512, 1_234_567},
	} {
		stored := encodeOffset(tc.fieldPos, tc.target, start, hash)
		got := decodeOffset(tc.fieldPos, start, hash, stored)
		if got != tc.target {
			t.Fatalf("offset round-trip(field=%d, target=%d): got %d", tc.fieldPos, tc.target, got)
		}
	}
}

func TestBinaryPrimitivesRoundTrip(t *testing.T) {
	cints := []int32{math.MinInt32, -100000, -129, -128, -127, -1, 0, 1, 127, 128, 100000, math.MaxInt32}
	clongs := []int64{math.MinInt64, -1 << 40, -128, -127, 0, 127, 128, 1 << 40, math.MaxInt64}
	strs := []string{
		"",
		"a",
		"Property",
		strings.Repeat("x", 127),
		strings.Repeat("y", 200),
		"MapleStory v83!",
		"메이플스토리 테스트",        // Korean UTF-16
		"café naïve résumé", // Latin-1 > 0x7f
		strings.Repeat("한", 140),
	}

	var w binWriter
	for _, v := range cints {
		w.cint(v)
	}
	for _, v := range clongs {
		w.clong(v)
	}
	for _, s := range strs {
		if err := w.str(s); err != nil {
			t.Fatalf("write str %q: %v", s, err)
		}
	}

	r := binReader{b: w.buf}
	for _, want := range cints {
		got, err := r.cint()
		if err != nil || got != want {
			t.Fatalf("cint got (%d, %v), want %d", got, err, want)
		}
	}
	for _, want := range clongs {
		got, err := r.clong()
		if err != nil || got != want {
			t.Fatalf("clong got (%d, %v), want %d", got, err, want)
		}
	}
	for _, want := range strs {
		got, err := r.str()
		if err != nil || got != want {
			t.Fatalf("str got (%q, %v), want %q", got, err, want)
		}
	}
	if r.pos != len(r.b) {
		t.Fatalf("reader ended at %d, want %d", r.pos, len(r.b))
	}
}

func makeTestImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x * 17) & 0xff),
				G: uint8((y * 31) & 0xff),
				B: uint8(((x + y) * 13) & 0xff),
				A: uint8(((x*7 + y*11) % 16) * 17), // exact 4-bit multiples for BGRA4444
			})
		}
	}
	return img
}

func TestPixelCodecsAndPNG(t *testing.T) {
	src := makeTestImage(20, 18)

	// Format 2: BGRA8888 must be bit-for-bit lossless (including straight alpha).
	t.Run("BGRA8888", func(t *testing.T) {
		px, err := EncodePixels(src, FormatBGRA8888)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodePixels(20, 18, FormatBGRA8888, px)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got.Pix, src.Pix) {
			t.Fatalf("BGRA8888 pixel mismatch")
		}

		// Verify EncodePNG preserves straight-alpha pixels without premultiply distortion.
		pngBytes, err := EncodePNG(got)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := png.Decode(bytes.NewReader(pngBytes))
		if err != nil {
			t.Fatal(err)
		}
		decodedNRGBA := ToNRGBA(decoded)
		if !bytes.Equal(decodedNRGBA.Pix, src.Pix) {
			t.Fatalf("PNG round-trip pixel mismatch")
		}
	})

	// Format 1: BGRA4444 (4 bits per channel).
	t.Run("BGRA4444", func(t *testing.T) {
		img4 := image.NewNRGBA(image.Rect(0, 0, 8, 6))
		for y := 0; y < 6; y++ {
			for x := 0; x < 8; x++ {
				img4.SetNRGBA(x, y, color.NRGBA{
					R: uint8(((x + 1) % 16) * 17),
					G: uint8(((y + 3) % 16) * 17),
					B: uint8(((x + y) % 16) * 17),
					A: uint8(((x*2 + y) % 16) * 17),
				})
			}
		}
		px, err := EncodePixels(img4, FormatBGRA4444)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodePixels(8, 6, FormatBGRA4444, px)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got.Pix, img4.Pix) {
			t.Fatalf("BGRA4444 exact-nibble round-trip mismatch")
		}
	})

	// Format 513: RGB565 (opaque).
	t.Run("RGB565", func(t *testing.T) {
		px, err := EncodePixels(src, FormatRGB565)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodePixels(20, 18, FormatRGB565, px)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 20*18; i++ {
			if got.Pix[i*4+3] != 255 {
				t.Fatalf("RGB565 pixel %d alpha = %d, want 255", i, got.Pix[i*4+3])
			}
			// Tolerance of <= 8 for 5-bit/6-bit quantization.
			for ch := 0; ch < 3; ch++ {
				diff := int(got.Pix[i*4+ch]) - int(src.Pix[i*4+ch])
				if diff < -8 || diff > 8 {
					t.Fatalf("RGB565 pixel %d ch %d: got %d, src %d", i, ch, got.Pix[i*4+ch], src.Pix[i*4+ch])
				}
			}
		}
	})

	// Format 517: RGB565 16x16 blocks.
	t.Run("RGB565Block", func(t *testing.T) {
		blkImg := image.NewNRGBA(image.Rect(0, 0, 20, 18))
		c00 := color.NRGBA{R: 255, G: 0, B: 0, A: 255}
		c10 := color.NRGBA{R: 0, G: 255, B: 0, A: 255}
		c01 := color.NRGBA{R: 0, G: 0, B: 255, A: 255}
		c11 := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
		for y := 0; y < 18; y++ {
			for x := 0; x < 20; x++ {
				switch {
				case x < 16 && y < 16:
					blkImg.SetNRGBA(x, y, c00)
				case x >= 16 && y < 16:
					blkImg.SetNRGBA(x, y, c10)
				case x < 16 && y >= 16:
					blkImg.SetNRGBA(x, y, c01)
				default:
					blkImg.SetNRGBA(x, y, c11)
				}
			}
		}
		px, err := EncodePixels(blkImg, FormatRGB565Block)
		if err != nil {
			t.Fatal(err)
		}
		if len(px) != 2*2*2 {
			t.Fatalf("RGB565Block byte len = %d, want 8", len(px))
		}
		got, err := DecodePixels(20, 18, FormatRGB565Block, px)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got.Pix, blkImg.Pix) {
			t.Fatalf("RGB565Block solid-block round-trip mismatch")
		}
	})

	// Format 1026 (DXT3) & Format 3 (DXT3Gray): synthetic 4x4 block.
	t.Run("DXT3", func(t *testing.T) {
		blk := make([]byte, 16)
		// Alpha: low nibble 0xF (255), high nibble 0x8 (136) for every pair.
		for i := 0; i < 8; i++ {
			blk[i] = 0x8f
		}
		// Color endpoints: v0 = pure red (0xF800), v1 = pure blue (0x001F).
		binary.LittleEndian.PutUint16(blk[8:10], 0xf800)
		binary.LittleEndian.PutUint16(blk[10:12], 0x001f)
		// Indices: pixel 0 -> 0 (red), pixel 1 -> 1 (blue), pixel 2 -> 2 (2/3 red + 1/3 blue), pixel 3 -> 3.
		binary.LittleEndian.PutUint32(blk[12:16], 0x000000e4)

		got, err := DecodePixels(4, 4, FormatDXT3, blk)
		if err != nil {
			t.Fatal(err)
		}
		if p0 := got.NRGBAAt(0, 0); p0 != (color.NRGBA{255, 0, 0, 255}) {
			t.Fatalf("DXT3 p(0,0) = %+v, want {255 0 0 255}", p0)
		}
		if p1 := got.NRGBAAt(1, 0); p1 != (color.NRGBA{0, 0, 255, 136}) {
			t.Fatalf("DXT3 p(1,0) = %+v, want {0 0 255 136}", p1)
		}
		if p2 := got.NRGBAAt(2, 0); p2 != (color.NRGBA{170, 0, 85, 255}) {
			t.Fatalf("DXT3 p(2,0) = %+v, want {170 0 85 255}", p2)
		}
		if p3 := got.NRGBAAt(3, 0); p3 != (color.NRGBA{85, 0, 170, 136}) {
			t.Fatalf("DXT3 p(3,0) = %+v, want {85 0 170 136}", p3)
		}
	})

	// Format 2050 (DXT5): test both a0 > a1 and a0 <= a1 alpha tables.
	t.Run("DXT5", func(t *testing.T) {
		blk := make([]byte, 16)
		// a0 = 100, a1 = 200 (a0 <= a1 branch: tbl[6]=0, tbl[7]=255).
		blk[0] = 100
		blk[1] = 200
		// First 4 alpha indices: 0 (100), 1 (200), 6 (0), 7 (255).
		var abits uint64 = 0 | (1 << 3) | (6 << 6) | (7 << 9)
		for i := 0; i < 6; i++ {
			blk[2+i] = byte(abits >> uint(8*i))
		}
		binary.LittleEndian.PutUint16(blk[8:10], 0x07e0) // pure green
		binary.LittleEndian.PutUint16(blk[10:12], 0x07e0)
		binary.LittleEndian.PutUint32(blk[12:16], 0)

		got, err := DecodePixels(4, 4, FormatDXT5, blk)
		if err != nil {
			t.Fatal(err)
		}
		wantAlphas := []uint8{100, 200, 0, 255}
		for x, wa := range wantAlphas {
			if p := got.NRGBAAt(x, 0); p.A != wa || p.G != 255 {
				t.Fatalf("DXT5 p(%d,0) = %+v, want G=255 A=%d", x, p, wa)
			}
		}
	})

	// InflateCanvas with listWz-style key-encrypted blocks.
	t.Run("EncryptedCanvasInflate", func(t *testing.T) {
		rawPx, err := EncodePixels(src, FormatBGRA8888)
		if err != nil {
			t.Fatal(err)
		}
		z, err := DeflateCanvas(rawPx)
		if err != nil {
			t.Fatal(err)
		}
		// Wrap z in two encrypted blocks XORed with keyGMS.
		mid := len(z) / 2
		var enc bytes.Buffer
		for _, part := range [][]byte{z[:mid], z[mid:]} {
			var lenBuf [4]byte
			binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(part)))
			enc.Write(lenBuf[:])
			for i, b := range part {
				enc.WriteByte(b ^ keyGMS[i])
			}
		}
		inflated, err := InflateCanvas(enc.Bytes(), 20, 18, FormatBGRA8888)
		if err != nil {
			t.Fatalf("InflateCanvas encrypted: %v", err)
		}
		if !bytes.Equal(inflated, rawPx) {
			t.Fatalf("encrypted canvas inflate mismatch")
		}
	})
}

func buildSyntheticFile() *File {
	// Build PCM WAV WAVEFORMATEX (16 bytes: PCM tag=1, 1 ch, 22050 Hz, 44100 B/s, align=2, 16-bit).
	wfxPCM := make([]byte, 16)
	binary.LittleEndian.PutUint16(wfxPCM[0:2], 1)     // PCM
	binary.LittleEndian.PutUint16(wfxPCM[2:4], 1)     // mono
	binary.LittleEndian.PutUint32(wfxPCM[4:8], 22050) // sample rate
	binary.LittleEndian.PutUint32(wfxPCM[8:12], 44100)
	binary.LittleEndian.PutUint16(wfxPCM[12:14], 2)
	binary.LittleEndian.PutUint16(wfxPCM[14:16], 16)

	canvasBGRA8 := &Canvas{
		Width:  6,
		Height: 4,
		Format: FormatBGRA8888,
		Image:  makeTestImage(6, 4),
	}
	img4 := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img4.SetNRGBA(x, y, color.NRGBA{R: 0x33, G: 0x66, B: 0x99, A: 0xcc})
		}
	}
	canvasBGRA4 := &Canvas{
		Width:  4,
		Height: 4,
		Format: FormatBGRA4444,
		Image:  img4,
	}
	img565 := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img565.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 255, A: 255})
		}
	}
	canvas565 := &Canvas{
		Width:  4,
		Height: 4,
		Format: FormatRGB565,
		Image:  img565,
	}
	img517 := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img517.SetNRGBA(x, y, color.NRGBA{R: 0, G: 255, B: 255, A: 255})
		}
	}
	canvas517 := &Canvas{
		Width:  16,
		Height: 16,
		Format: FormatRGB565Block,
		Image:  img517,
	}

	return &File{
		Copyright: DefaultCopyright,
		Version:   DefaultVersion,
		Root: &Dir{
			Dirs: []*Dir{
				{
					Name: "SubDir",
					Images: []*Image{
						{
							Name: "Nested.img",
							Children: []*Node{
								PropertyNode("info",
									StringNode("title", "메이플스토리"),
									Int32Node("big", 123456789),
									Int64Node("huge", 9876543210123),
									Float32Node("zeroF", 0),
									Float32Node("piF", 3.1415925),
									Float64Node("eD", 2.718281828459045),
									NullNode("empty"),
								),
								ConvexNode("shape",
									VectorNode("0", -10, 20),
									VectorNode("1", 300, -400),
								),
							},
						},
					},
				},
			},
			Images: []*Image{
				{
					Name: "Synthetic.img",
					Children: []*Node{
						Int16Node("shortVal", -1234),
						Int32Node("smallInt", 42),
						Int32Node("largeInt", -99999),
						Int64Node("smallLong", 17),
						StringNode("repeated1", "shared_pool_string_value"),
						StringNode("repeated2", "shared_pool_string_value"),
						UOLNode("link", "../SubDir/Nested.img/info"),
						VectorNode("origin", -15, 48),
						CanvasNode("sprite8888", canvasBGRA8,
							VectorNode("origin", 3, 2),
							Int32Node("delay", 120),
						),
						CanvasNode("sprite4444", canvasBGRA4),
						CanvasNode("sprite565", canvas565,
							StringNode("z", "weapon"),
						),
						CanvasNode("sprite517", canvas517),
						SoundNode("bgm", &Sound{
							DurationMs: 4200,
							Data:       []byte{0xff, 0xfb, 0x90, 0x00, 0x11, 0x22, 0x33, 0x44},
						}),
						SoundNode("sfx", &Sound{
							DurationMs: 250,
							WaveFormat: wfxPCM,
							Data:       []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08},
						}),
					},
				},
			},
		},
	}
}

func TestSyntheticWriteAndReadRoundTrip(t *testing.T) {
	orig := buildSyntheticFile()
	raw, err := Write(orig)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}

	got, err := Read(raw)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	if err := Equal(orig, got); err != nil {
		t.Fatalf("round-trip mismatch: %v", err)
	}

	// Verify Sound ExportBytes for both MP3 and WAV.
	syn := got.Root.Image("Synthetic.img")
	ext, mp3Data := syn.Get("bgm").Sound.ExportBytes()
	if ext != ".mp3" || !bytes.Equal(mp3Data, []byte{0xff, 0xfb, 0x90, 0x00, 0x11, 0x22, 0x33, 0x44}) {
		t.Fatalf("bgm ExportBytes: ext=%q len=%d", ext, len(mp3Data))
	}
	ext, wavData := syn.Get("sfx").Sound.ExportBytes()
	if ext != ".wav" || len(wavData) != 44+8 || string(wavData[:4]) != "RIFF" || string(wavData[8:12]) != "WAVE" {
		t.Fatalf("sfx ExportBytes: ext=%q len=%d hdr=%q", ext, len(wavData), string(wavData[:12]))
	}
}

func TestTinySingleEntryRoundTrip(t *testing.T) {
	// Ensures padding to start*2 prevents offset wraparound for tiny archives.
	f := &File{
		Copyright: DefaultCopyright,
		Version:   83,
		Root: &Dir{
			Images: []*Image{
				{
					Name: "a.img",
					Children: []*Node{
						Int32Node("x", 7),
					},
				},
			},
		},
	}
	raw, err := Write(f)
	if err != nil {
		t.Fatalf("Write tiny: %v", err)
	}
	got, err := Read(raw)
	if err != nil {
		t.Fatalf("Read tiny: %v", err)
	}
	if err := Equal(f, got); err != nil {
		t.Fatalf("tiny round-trip mismatch: %v", err)
	}
}

func TestReaderErrors(t *testing.T) {
	if _, err := Read([]byte("NOPE")); err == nil {
		t.Fatal("expected error for short/bad header")
	}
	if _, err := Read([]byte("NOPE0123456789abcdef")); err == nil {
		t.Fatal("expected error for non-PKG1 magic")
	}
	badStart := make([]byte, 32)
	copy(badStart, "PKG1")
	binary.LittleEndian.PutUint32(badStart[12:16], 9999)
	if _, err := Read(badStart); err == nil {
		t.Fatal("expected error for out-of-range start")
	}
}

// ---------------------------------------------------------------------------
// Real WZ parity tests & Node.js extractor integration tests
// ---------------------------------------------------------------------------

// nestedDirs returns an archive with a chain of depth directories below the root.
func nestedDirs(depth int) *File {
	root := &Dir{}
	for d := root; depth > 0; depth-- {
		sub := &Dir{Name: "d"}
		d.Dirs = []*Dir{sub}
		d = sub
	}
	return &File{Copyright: DefaultCopyright, Version: DefaultVersion, Root: root}
}

// nestedNodes returns an archive whose image has a chain of depth nodes of a kind.
func nestedNodes(kind NodeKind, depth int) *File {
	n := &Node{Name: "0", Kind: kind}
	for ; depth > 1; depth-- {
		n = &Node{Name: "0", Kind: kind, Children: []*Node{n}}
	}
	img := &Image{Name: "a.img", Children: []*Node{n}}
	return &File{Copyright: DefaultCopyright, Version: DefaultVersion, Root: &Dir{Images: []*Image{img}}}
}

func TestReaderDepthLimit(t *testing.T) {
	for name, build := range map[string]func(depth int) *File{
		"directories": nestedDirs,
		"properties":  func(depth int) *File { return nestedNodes(KindProperty, depth) },
		"convexes":    func(depth int) *File { return nestedNodes(KindConvex, depth) },
	} {
		t.Run(name, func(t *testing.T) {
			f := build(maxDepth)
			data, err := Write(f)
			if err != nil {
				t.Fatal(err)
			}
			got, err := Read(data)
			if err != nil {
				t.Fatalf("depth %d: %v", maxDepth, err)
			}
			if err := Equal(f, got); err != nil {
				t.Fatal(err)
			}

			if data, err = Write(build(maxDepth + 1)); err != nil {
				t.Fatal(err)
			}
			if _, err = Read(data); err == nil || !strings.Contains(err.Error(), "nested deeper") {
				t.Fatalf("depth %d: error %v", maxDepth+1, err)
			}
		})
	}
}

// Regression test for a Pass 2 finding: a directory that led back to itself overflowed
// the stack, which ends the process.
func TestReaderRepeatedDirectory(t *testing.T) {
	inner := &Dir{Name: "inner"}
	outer := &Dir{Name: "outer", Dirs: []*Dir{inner}}
	data, err := Write(&File{Version: DefaultVersion, Root: &Dir{Dirs: []*Dir{outer, {Name: "other"}}}})
	if err != nil {
		t.Fatal(err)
	}
	a, err := parseArchive(data)
	if err != nil {
		t.Fatal(err)
	}
	root, err := a.readDir(int(a.start) + 2)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := a.readDir(int(root[0].offset))
	if err != nil {
		t.Fatal(err)
	}

	for name, target := range map[string]uint32{"loop": root[0].offset, "copy": root[1].offset} {
		t.Run(name, func(t *testing.T) {
			bad := bytes.Clone(data)
			// inner's offset is the last field of outer's table, which has one entry.
			patched := false
			for p := root[0].offset; int(p)+4 <= len(bad) && !patched; p++ {
				if decodeOffset(p, a.start, a.hash, binary.LittleEndian.Uint32(bad[p:])) == sub[0].offset {
					binary.LittleEndian.PutUint32(bad[p:], encodeOffset(p, target, a.start, a.hash))
					patched = true
				}
			}
			if !patched {
				t.Fatal("offset field not found")
			}
			if _, err := Read(bad); err == nil || !strings.Contains(err.Error(), "listed twice") {
				t.Fatalf("error %v", err)
			}
		})
	}
}

func stagingDir() string {
	if d := os.Getenv("WZ_STAGING_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads", "wz83-staging")
}

func assetsDir() string {
	if d := os.Getenv("WZ_ASSETS_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "voyage-monorepo", "voyage-assets")
}

func extractorPath() string {
	if p := os.Getenv("WZ_EXTRACTOR_JS"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "voyage-monorepo", "apps", "Voyage-Wz-Extractor", "wz-extract.mjs")
}

// compareJSON compares two decoded JSON values with parity against wz-extract.mjs
// (ignoring the JS-only "_order" metadata key that rescues JS numeric-key ordering).
func compareJSON(path string, got, want any) (int, error) {
	switch w := want.(type) {
	case nil:
		if got != nil {
			return 0, fmt.Errorf("%s: got %#v, want nil", path, got)
		}
		return 1, nil
	case float64:
		g, ok := got.(float64)
		if !ok {
			return 0, fmt.Errorf("%s: got %T (%#v), want float64 (%v)", path, got, got, w)
		}
		if math.Abs(g-w) > 1e-6 && g != w {
			return 0, fmt.Errorf("%s: got %v, want %v", path, g, w)
		}
		return 1, nil
	case string:
		g, ok := got.(string)
		if !ok || g != w {
			return 0, fmt.Errorf("%s: got %#v, want %q", path, got, w)
		}
		return 1, nil
	case []any:
		g, ok := got.([]any)
		if !ok {
			return 0, fmt.Errorf("%s: got %T, want slice", path, got)
		}
		if len(g) != len(w) {
			return 0, fmt.Errorf("%s: slice len %d, want %d", path, len(g), len(w))
		}
		count := 1
		for i := range w {
			n, err := compareJSON(fmt.Sprintf("%s[%d]", path, i), g[i], w[i])
			if err != nil {
				return count, err
			}
			count += n
		}
		return count, nil
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return 0, fmt.Errorf("%s: got %T, want map", path, got)
		}
		wantKeys := 0
		for k := range w {
			if k == "_order" {
				continue
			}
			wantKeys++
		}
		if len(g) != wantKeys {
			return 0, fmt.Errorf("%s: map key count %d, want %d", path, len(g), wantKeys)
		}
		count := 1
		for k, wv := range w {
			if k == "_order" {
				continue
			}
			gv, exists := g[k]
			if !exists {
				return count, fmt.Errorf("%s/%s: missing key in Go output", path, k)
			}
			n, err := compareJSON(path+"/"+k, gv, wv)
			if err != nil {
				return count, err
			}
			count += n
		}
		return count, nil
	default:
		return 0, fmt.Errorf("%s: unexpected JSON type %T", path, want)
	}
}

func TestRealWZParityAgainstExtractedJSON(t *testing.T) {
	stg := stagingDir()
	assets := assetsDir()
	if _, err := os.Stat(filepath.Join(stg, "Base.wz")); err != nil {
		t.Skipf("real WZ staging dir unavailable (%v)", err)
	}
	if _, err := os.Stat(filepath.Join(assets, "Base")); err != nil {
		t.Skipf("voyage-assets dir unavailable (%v)", err)
	}

	archives := []string{"Base", "TamingMob", "Etc", "String", "Quest"}
	for _, name := range archives {
		t.Run(name, func(t *testing.T) {
			wzPath := filepath.Join(stg, name+".wz")
			f, err := Open(wzPath)
			if err != nil {
				t.Fatalf("Open(%s): %v", wzPath, err)
			}
			if f.Version != 83 {
				t.Fatalf("%s.wz version = %d, want 83", name, f.Version)
			}

			imgCount := 0
			totalNodes := 0
			err = f.Root.WalkImages(func(rel string, img *Image) error {
				imgCount++
				jsonPath := filepath.Join(assets, name, rel+".json")
				rawJSON, err := os.ReadFile(jsonPath)
				if err != nil {
					return fmt.Errorf("read reference JSON %s: %w", jsonPath, err)
				}
				var want any
				if err := json.Unmarshal(rawJSON, &want); err != nil {
					return fmt.Errorf("unmarshal %s: %w", jsonPath, err)
				}
				got := img.ToJSONMap(rel)
				n, err := compareJSON(name+"/"+rel, got, want)
				if err != nil {
					return err
				}
				totalNodes += n
				return nil
			})
			if err != nil {
				t.Fatalf("parity failure in %s.wz: %v", name, err)
			}
			if imgCount == 0 {
				t.Fatalf("%s.wz yielded 0 images", name)
			}
			t.Logf("%s.wz: verified %d images, %d total nodes with 100%% parity", name, imgCount, totalNodes)
		})
	}
}

func TestRealWZCanvasPixelParity(t *testing.T) {
	stg := stagingDir()
	assets := assetsDir()
	if _, err := os.Stat(filepath.Join(stg, "Etc.wz")); err != nil {
		t.Skipf("real WZ staging dir unavailable (%v)", err)
	}
	if _, err := os.Stat(filepath.Join(assets, "Etc", "EmotionEffect.img")); err != nil {
		t.Skipf("voyage-assets Etc/EmotionEffect.img unavailable (%v)", err)
	}

	// Verify every canvas in Etc.wz/EmotionEffect.img pixel-for-pixel against Node PNGs.
	f, err := Open(filepath.Join(stg, "Etc.wz"))
	if err != nil {
		t.Fatalf("Open(Etc.wz): %v", err)
	}
	img := f.Root.Image("EmotionEffect.img")
	if img == nil {
		t.Fatal("EmotionEffect.img not found")
	}
	oops := img.Get("oops")
	if oops == nil || len(oops.Children) == 0 {
		t.Fatal("EmotionEffect.img/oops missing")
	}

	checked := 0
	for _, frame := range oops.Children {
		if frame.Kind != KindCanvas {
			continue
		}
		gotRGBA, err := frame.Canvas.Decode()
		if err != nil {
			t.Fatalf("Decode EmotionEffect.img/oops/%s: %v", frame.Name, err)
		}
		pngPath := filepath.Join(assets, "Etc", "EmotionEffect.img", "oops", frame.Name+".png")
		pngFile, err := os.Open(pngPath)
		if err != nil {
			t.Fatalf("open ref PNG %s: %v", pngPath, err)
		}
		wantImg, err := png.Decode(pngFile)
		_ = pngFile.Close()
		if err != nil {
			t.Fatalf("decode ref PNG %s: %v", pngPath, err)
		}
		wantRGBA := ToNRGBA(wantImg)
		if !bytes.Equal(gotRGBA.Pix, wantRGBA.Pix) {
			t.Fatalf("EmotionEffect.img/oops/%s pixel mismatch", frame.Name)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no canvases checked")
	}
	t.Logf("Etc.wz/EmotionEffect.img: %d canvases matched reference PNGs pixel-for-pixel", checked)

	// Also parse Morph.wz and verify a sample of canvases across multiple pixel formats decode cleanly.
	morphPath := filepath.Join(stg, "Morph.wz")
	if _, err := os.Stat(morphPath); err == nil {
		mf, err := Open(morphPath)
		if err != nil {
			t.Fatalf("Open(Morph.wz): %v", err)
		}
		morphChecked := 0
		var walkCanvas func(imgRel, prefix string, nodes []*Node)
		walkCanvas = func(imgRel, prefix string, nodes []*Node) {
			for _, n := range nodes {
				if morphChecked >= 50 {
					return
				}
				sub := n.Name
				if prefix != "" {
					sub = prefix + "/" + n.Name
				}
				if n.Kind == KindCanvas {
					gotRGBA, err := n.Canvas.Decode()
					if err != nil {
						t.Fatalf("Decode Morph/%s/%s (fmt=%d): %v", imgRel, sub, n.Canvas.Format, err)
					}
					refPath := filepath.Join(assets, "Morph", imgRel, sub+".png")
					if f, err := os.Open(refPath); err == nil {
						wantImg, err := png.Decode(f)
						_ = f.Close()
						if err != nil {
							t.Fatalf("decode ref PNG %s: %v", refPath, err)
						}
						if !bytes.Equal(gotRGBA.Pix, ToNRGBA(wantImg).Pix) {
							t.Fatalf("Morph/%s/%s (fmt=%d) pixel mismatch", imgRel, sub, n.Canvas.Format)
						}
						morphChecked++
					}
				}
				if len(n.Children) > 0 {
					walkCanvas(imgRel, sub, n.Children)
				}
			}
		}
		_ = mf.Root.WalkImages(func(rel string, img *Image) error {
			if morphChecked < 50 {
				walkCanvas(rel, "", img.Children)
			}
			return nil
		})
		t.Logf("Morph.wz: %d canvases matched reference PNGs pixel-for-pixel", morphChecked)
	}
}

func TestRealWZRoundTripWriteRead(t *testing.T) {
	stg := stagingDir()
	if _, err := os.Stat(filepath.Join(stg, "Base.wz")); err != nil {
		t.Skipf("real WZ staging dir unavailable (%v)", err)
	}

	for _, fname := range []string{"Base.wz", "TamingMob.wz", "Etc.wz"} {
		t.Run(fname, func(t *testing.T) {
			orig, err := Open(filepath.Join(stg, fname))
			if err != nil {
				t.Fatalf("Open(%s): %v", fname, err)
			}
			written, err := Write(orig)
			if err != nil {
				t.Fatalf("Write(%s): %v", fname, err)
			}
			roundTripped, err := Read(written)
			if err != nil {
				t.Fatalf("Read(Write(%s)): %v", fname, err)
			}
			if err := Equal(orig, roundTripped); err != nil {
				t.Fatalf("%s round-trip mismatch: %v", fname, err)
			}
			t.Logf("%s: round-tripped %d bytes cleanly", fname, len(written))
		})
	}
}

func TestNodeExtractorIntegration(t *testing.T) {
	if os.Getenv("WZ_NODE_INTEGRATION") == "" {
		t.Skip("set WZ_NODE_INTEGRATION=1 to run Node.js wz-extract.mjs round-trip test")
	}
	extJS := extractorPath()
	if _, err := os.Stat(extJS); err != nil {
		t.Skipf("wz-extract.mjs not found at %s: %v", extJS, err)
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node binary not found: %v", err)
	}

	tmp := t.TempDir()
	inDir := filepath.Join(tmp, "wz")
	outDir := filepath.Join(tmp, "assets")
	if err := os.MkdirAll(inDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Write our rich synthetic WZ archive.
	syn := buildSyntheticFile()
	if err := WriteFile(filepath.Join(inDir, "Synthetic.wz"), syn); err != nil {
		t.Fatalf("WriteFile(Synthetic.wz): %v", err)
	}

	// 2. Also round-trip real TamingMob.wz, Base.wz, and Etc.wz if staging is present.
	stg := stagingDir()
	for _, realName := range []string{"TamingMob.wz", "Base.wz", "Etc.wz"} {
		if _, err := os.Stat(filepath.Join(stg, realName)); err == nil {
			f, err := Open(filepath.Join(stg, realName))
			if err != nil {
				t.Fatalf("Open(%s): %v", realName, err)
			}
			if err := WriteFile(filepath.Join(inDir, realName), f); err != nil {
				t.Fatalf("WriteFile(%s): %v", realName, err)
			}
		}
	}

	// 3. Execute Node.js wz-extract.mjs against Go-written .wz files.
	cmd := exec.Command(nodeBin, extJS, inDir, outDir)
	output, err := cmd.CombinedOutput()
	t.Logf("wz-extract.mjs output:\n%s", string(output))
	if err != nil {
		t.Fatalf("wz-extract.mjs failed: %v", err)
	}
	if strings.Contains(string(output), "ERR ") {
		t.Fatalf("wz-extract.mjs reported errors:\n%s", string(output))
	}
	if !strings.Contains(string(output), `"err":0`) || strings.Contains(string(output), `"skip":1`) {
		t.Fatalf("unexpected wz-extract.mjs summary:\n%s", string(output))
	}

	// 4. Verify Node-extracted JSON matches Go ToJSONMap for Synthetic.wz.
	err = syn.Root.WalkImages(func(rel string, img *Image) error {
		jsonPath := filepath.Join(outDir, "Synthetic", rel+".json")
		raw, err := os.ReadFile(jsonPath)
		if err != nil {
			return fmt.Errorf("missing Node output %s: %w", jsonPath, err)
		}
		var nodeVal any
		if err := json.Unmarshal(raw, &nodeVal); err != nil {
			return err
		}
		_, err = compareJSON("Synthetic/"+rel, img.ToJSONMap(rel), nodeVal)
		return err
	})
	if err != nil {
		t.Fatalf("Node JSON parity failed: %v", err)
	}

	// 5. Verify Node-extracted PNG pixels match our source image for sprite8888.
	pngFile, err := os.Open(filepath.Join(outDir, "Synthetic", "Synthetic.img", "sprite8888.png"))
	if err != nil {
		t.Fatalf("open Node PNG: %v", err)
	}
	defer func() { _ = pngFile.Close() }()
	nodePNG, err := png.Decode(pngFile)
	if err != nil {
		t.Fatalf("decode Node PNG: %v", err)
	}
	wantRGBA := syn.Root.Image("Synthetic.img").Get("sprite8888").Canvas.Image
	if !bytes.Equal(ToNRGBA(nodePNG).Pix, wantRGBA.Pix) {
		t.Fatalf("Node-extracted sprite8888.png pixel mismatch")
	}

	// 6. Verify Node-extracted MP3 and WAV files exist and match.
	mp3Bytes, err := os.ReadFile(filepath.Join(outDir, "Synthetic", "Synthetic.img", "bgm.mp3"))
	if err != nil {
		t.Fatalf("read Node bgm.mp3: %v", err)
	}
	_, wantMP3 := syn.Root.Image("Synthetic.img").Get("bgm").Sound.ExportBytes()
	if !bytes.Equal(mp3Bytes, wantMP3) {
		t.Fatalf("Node bgm.mp3 mismatch")
	}

	wavBytes, err := os.ReadFile(filepath.Join(outDir, "Synthetic", "Synthetic.img", "sfx.wav"))
	if err != nil {
		t.Fatalf("read Node sfx.wav: %v", err)
	}
	_, wantWAV := syn.Root.Image("Synthetic.img").Get("sfx").Sound.ExportBytes()
	if !bytes.Equal(wavBytes, wantWAV) {
		t.Fatalf("Node sfx.wav mismatch")
	}
}
