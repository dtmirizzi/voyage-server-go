package wz

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// types.go coverage
// ---------------------------------------------------------------------------

func TestSubDir(t *testing.T) {
	d := &Dir{
		Name: "root",
		Dirs: []*Dir{
			{Name: "a"},
			{Name: "b"},
		},
	}
	if got := d.SubDir("a"); got == nil || got.Name != "a" {
		t.Fatalf("SubDir(a) = %v, want a", got)
	}
	if got := d.SubDir("c"); got != nil {
		t.Fatalf("SubDir(c) = %v, want nil", got)
	}
	if got := (*Dir)(nil).SubDir("x"); got != nil {
		t.Fatalf("nil.SubDir = %v, want nil", got)
	}
}

func TestImageGetAndResolve(t *testing.T) {
	img := &Image{
		Name: "test.img",
		Children: []*Node{
			Int32Node("a", 1),
			PropertyNode("b",
				StringNode("c", "hello"),
			),
		},
	}
	// Get (Node.Get tested via Image.Get)
	if got := img.Get("a"); got == nil || got.Int32 != 1 {
		t.Fatalf("Image.Get(a) = %v", got)
	}
	if got := img.Get("z"); got != nil {
		t.Fatalf("Image.Get(z) = %v, want nil", got)
	}
	if got := (*Image)(nil).Get("x"); got != nil {
		t.Fatalf("nil Image.Get = %v", got)
	}
	// Resolve
	if got := img.Resolve("a"); got == nil || got.Int32 != 1 {
		t.Fatalf("Image.Resolve(a) = %v", got)
	}
	if got := img.Resolve("b/c"); got == nil || got.Str != "hello" {
		t.Fatalf("Image.Resolve(b/c) = %v", got)
	}
	if got := img.Resolve(""); got != nil {
		t.Fatalf("Image.Resolve('') = %v, want nil", got)
	}
	if got := img.Resolve("nonexistent"); got != nil {
		t.Fatalf("Image.Resolve(nonexistent) = %v, want nil", got)
	}
	if got := (*Image)(nil).Resolve("a"); got != nil {
		t.Fatalf("nil Image.Resolve = %v", got)
	}
}

func TestNodeGetAndResolve(t *testing.T) {
	n := PropertyNode("root",
		Int32Node("x", 42),
		PropertyNode("sub",
			StringNode("y", "val"),
		),
	)
	if got := n.Get("x"); got == nil || got.Int32 != 42 {
		t.Fatalf("Node.Get(x) = %v", got)
	}
	if got := n.Get("missing"); got != nil {
		t.Fatalf("Node.Get(missing) = %v, want nil", got)
	}
	if got := (*Node)(nil).Get("x"); got != nil {
		t.Fatalf("nil Node.Get = %v", got)
	}
	if got := n.Resolve("x"); got == nil || got.Int32 != 42 {
		t.Fatalf("Node.Resolve(x) = %v", got)
	}
	if got := n.Resolve("sub/y"); got == nil || got.Str != "val" {
		t.Fatalf("Node.Resolve(sub/y) = %v", got)
	}
	if got := n.Resolve(""); got != n {
		t.Fatalf("Node.Resolve('') = %v, want self", got)
	}
	if got := n.Resolve("sub/missing"); got != nil {
		t.Fatalf("Node.Resolve(sub/missing) = %v, want nil", got)
	}
	if got := (*Node)(nil).Resolve("x"); got != nil {
		t.Fatalf("nil Node.Resolve = %v", got)
	}
}

func TestNodeKindString(t *testing.T) {
	tests := []struct {
		k    NodeKind
		want string
	}{
		{KindNull, "Null"},
		{KindInt16, "Int16"},
		{KindInt32, "Int32"},
		{KindInt64, "Int64"},
		{KindFloat32, "Float32"},
		{KindFloat64, "Float64"},
		{KindString, "String"},
		{KindProperty, "Property"},
		{KindVector, "Vector"},
		{KindConvex, "Convex"},
		{KindUOL, "UOL"},
		{KindCanvas, "Canvas"},
		{KindSound, "Sound"},
		{NodeKind(99), "NodeKind(99)"},
	}
	for _, tc := range tests {
		if got := tc.k.String(); got != tc.want {
			t.Errorf("NodeKind(%d).String() = %q, want %q", tc.k, got, tc.want)
		}
	}
}

func TestCanvasEncodePNG(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
	c := &Canvas{Width: 2, Height: 2, Format: FormatBGRA8888, Image: img}
	pngBytes, err := c.EncodePNG()
	if err != nil {
		t.Fatalf("EncodePNG: %v", err)
	}
	if len(pngBytes) == 0 {
		t.Fatal("EncodePNG returned empty bytes")
	}
	// nil canvas
	_, err = (*Canvas)(nil).EncodePNG()
	if err == nil {
		t.Fatal("expected error for nil canvas EncodePNG")
	}
}

func TestWalkImages(t *testing.T) {
	d := &Dir{
		Dirs: []*Dir{
			{Name: "sub", Images: []*Image{{Name: "nested.img"}}},
		},
		Images: []*Image{{Name: "root.img"}},
	}
	var names []string
	_ = d.WalkImages(func(rel string, img *Image) error {
		names = append(names, rel)
		return nil
	})
	if len(names) != 2 || names[0] != "sub/nested.img" || names[1] != "root.img" {
		t.Fatalf("WalkImages order = %v", names)
	}
	// nil receiver
	if err := (*Dir)(nil).WalkImages(func(_ string, _ *Image) error { return nil }); err != nil {
		t.Fatalf("nil WalkImages: %v", err)
	}
}

// ---------------------------------------------------------------------------
// writer.go coverage — error branches and edge cases
// ---------------------------------------------------------------------------

func TestWriterStrExceedsKey(t *testing.T) {
	var w binWriter
	// ASCII string longer than keyGMS
	longASCII := strings.Repeat("x", len(keyGMS)+1)
	if err := w.str(longASCII); err == nil {
		t.Fatal("expected error for ASCII string exceeding key length")
	}
}

func TestSerializeImageNil(t *testing.T) {
	_, err := serializeImage(nil)
	if err == nil {
		t.Fatal("expected error for nil image")
	}
}

func TestWritePropsNilChild(t *testing.T) {
	iw := &imgWriter{strPool: make(map[string]int32)}
	err := iw.writeProps([]*Node{nil})
	if err == nil {
		t.Fatal("expected error for nil child node")
	}
}

func TestWriteExtErrorBranches(t *testing.T) {
	// Unknown kind in writeExt
	iw := &imgWriter{w: binWriter{}, strPool: make(map[string]int32)}
	err := iw.writeExt(&Node{Name: "bad", Kind: NodeKind(255)})
	if err == nil || !strings.Contains(err.Error(), "cannot be serialized") {
		t.Fatalf("expected error for unknown ext kind, got %v", err)
	}
}

func TestWriteCanvasErrorBranches(t *testing.T) {
	// Nil Canvas
	iw := &imgWriter{w: binWriter{}, strPool: make(map[string]int32)}
	err := iw.writeCanvas(&Node{Name: "c", Kind: KindCanvas, Canvas: nil})
	if err == nil {
		t.Fatal("expected error for nil Canvas")
	}

	// Canvas with neither RawData nor Image
	iw2 := &imgWriter{w: binWriter{}, strPool: make(map[string]int32)}
	err = iw2.writeCanvas(&Node{Name: "c", Kind: KindCanvas, Canvas: &Canvas{Width: 1, Height: 1}})
	if err == nil || !strings.Contains(err.Error(), "neither RawData nor Image") {
		t.Fatalf("expected 'neither RawData nor Image' error, got %v", err)
	}
}

func TestWriteSoundErrorBranches(t *testing.T) {
	// Nil Sound
	iw := &imgWriter{w: binWriter{}, strPool: make(map[string]int32)}
	err := iw.writeSound(&Node{Name: "s", Kind: KindSound, Sound: nil})
	if err == nil {
		t.Fatal("expected error for nil Sound")
	}

	// WaveFormat too long
	iw2 := &imgWriter{w: binWriter{}, strPool: make(map[string]int32)}
	err = iw2.writeSound(&Node{Name: "s", Kind: KindSound, Sound: &Sound{
		WaveFormat: make([]byte, 256),
		Data:       []byte{1, 2, 3},
	}})
	if err == nil || !strings.Contains(err.Error(), "exceeds 255") {
		t.Fatalf("expected 'exceeds 255' error, got %v", err)
	}
}

func TestWriteNilFile(t *testing.T) {
	_, err := Write(nil)
	if err == nil {
		t.Fatal("expected error for nil file")
	}
}

func TestWriteFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.wz")
	f := &File{
		Copyright: DefaultCopyright,
		Version:   DefaultVersion,
		Root: &Dir{
			Images: []*Image{
				{Name: "a.img", Children: []*Node{Int32Node("x", 1)}},
			},
		},
	}
	if err := WriteFile(path, f); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("stat written file: %v", err)
	}
	// Verify it can be read back
	got, err := Open(path)
	if err != nil {
		t.Fatalf("Open written file: %v", err)
	}
	if err := Equal(f, got); err != nil {
		t.Fatalf("WriteFile round-trip: %v", err)
	}
}

func TestEqualEdgeCases(t *testing.T) {
	// Both nil
	if err := Equal(nil, nil); err != nil {
		t.Fatalf("Equal(nil, nil): %v", err)
	}
	// One nil
	if err := Equal(nil, &File{}); err == nil {
		t.Fatal("expected error for one nil file")
	}
	if err := Equal(&File{}, nil); err == nil {
		t.Fatal("expected error for one nil file")
	}
	// Version mismatch
	if err := Equal(&File{Version: 1}, &File{Version: 2}); err == nil {
		t.Fatal("expected error for version mismatch")
	}
	// Copyright mismatch
	if err := Equal(&File{Version: 83, Copyright: "a"}, &File{Version: 83, Copyright: "b"}); err == nil {
		t.Fatal("expected error for copyright mismatch")
	}
}

func TestEqualDirEdgeCases(t *testing.T) {
	// Both nil
	if err := equalDir("", nil, nil); err != nil {
		t.Fatalf("equalDir(nil,nil): %v", err)
	}
	// One nil
	if err := equalDir("p", &Dir{}, nil); err == nil {
		t.Fatal("expected error for one nil dir")
	}
	if err := equalDir("p", nil, &Dir{}); err == nil {
		t.Fatal("expected error for one nil dir")
	}
	// Name mismatch
	if err := equalDir("", &Dir{Name: "a"}, &Dir{Name: "b"}); err == nil {
		t.Fatal("expected error for name mismatch")
	}
	// Dir count mismatch
	if err := equalDir("", &Dir{Dirs: []*Dir{{Name: "x"}}}, &Dir{}); err == nil {
		t.Fatal("expected error for dir count mismatch")
	}
	// Image count mismatch
	if err := equalDir("", &Dir{Images: []*Image{{Name: "i.img"}}}, &Dir{}); err == nil {
		t.Fatal("expected error for image count mismatch")
	}
}

func TestEqualImageEdgeCases(t *testing.T) {
	// Name mismatch
	if err := equalImage("", &Image{Name: "a.img"}, &Image{Name: "b.img"}); err == nil {
		t.Fatal("expected error for image name mismatch")
	}
}

func TestEqualNodesEdgeCases(t *testing.T) {
	// Child count mismatch
	if err := equalNodes("", []*Node{{Name: "a"}}, []*Node{}); err == nil {
		t.Fatal("expected error for child count mismatch")
	}
}

func TestEqualNodeEdgeCases(t *testing.T) {
	// Name mismatch
	if err := equalNode("", &Node{Name: "a"}, &Node{Name: "b"}); err == nil {
		t.Fatal("expected error for node name mismatch")
	}
	// Kind mismatch
	if err := equalNode("", &Node{Name: "x", Kind: KindNull}, &Node{Name: "x", Kind: KindInt16}); err == nil {
		t.Fatal("expected error for kind mismatch")
	}
	// Int16 mismatch
	if err := equalNode("", &Node{Name: "x", Kind: KindInt16, Int16: 1}, &Node{Name: "x", Kind: KindInt16, Int16: 2}); err == nil {
		t.Fatal("expected error for Int16 mismatch")
	}
	// Int32 mismatch
	if err := equalNode("", &Node{Name: "x", Kind: KindInt32, Int32: 1}, &Node{Name: "x", Kind: KindInt32, Int32: 2}); err == nil {
		t.Fatal("expected error for Int32 mismatch")
	}
	// Int64 mismatch
	if err := equalNode("", &Node{Name: "x", Kind: KindInt64, Int64: 1}, &Node{Name: "x", Kind: KindInt64, Int64: 2}); err == nil {
		t.Fatal("expected error for Int64 mismatch")
	}
	// Float32 mismatch
	if err := equalNode("", &Node{Name: "x", Kind: KindFloat32, Float32: 1.0}, &Node{Name: "x", Kind: KindFloat32, Float32: 2.0}); err == nil {
		t.Fatal("expected error for Float32 mismatch")
	}
	// Float64 mismatch
	if err := equalNode("", &Node{Name: "x", Kind: KindFloat64, Float64: 1.0}, &Node{Name: "x", Kind: KindFloat64, Float64: 2.0}); err == nil {
		t.Fatal("expected error for Float64 mismatch")
	}
	// String mismatch
	if err := equalNode("", &Node{Name: "x", Kind: KindString, Str: "a"}, &Node{Name: "x", Kind: KindString, Str: "b"}); err == nil {
		t.Fatal("expected error for String mismatch")
	}
	// Vector mismatch
	if err := equalNode("", &Node{Name: "x", Kind: KindVector, Vec: Vector{X: 1, Y: 2}}, &Node{Name: "x", Kind: KindVector, Vec: Vector{X: 3, Y: 4}}); err == nil {
		t.Fatal("expected error for Vector mismatch")
	}
	// Canvas nil mismatch
	if err := equalNode("", &Node{Name: "x", Kind: KindCanvas, Canvas: &Canvas{}}, &Node{Name: "x", Kind: KindCanvas, Canvas: nil}); err == nil {
		t.Fatal("expected error for Canvas nil mismatch")
	}
	// Sound nil mismatch
	if err := equalNode("", &Node{Name: "x", Kind: KindSound, Sound: &Sound{}}, &Node{Name: "x", Kind: KindSound, Sound: nil}); err == nil {
		t.Fatal("expected error for Sound nil mismatch")
	}
	// Sound DurationMs mismatch
	if err := equalNode("", &Node{Name: "x", Kind: KindSound, Sound: &Sound{DurationMs: 100}}, &Node{Name: "x", Kind: KindSound, Sound: &Sound{DurationMs: 200}}); err == nil {
		t.Fatal("expected error for Sound duration mismatch")
	}
	// Sound WaveFormat mismatch
	if err := equalNode("", &Node{Name: "x", Kind: KindSound, Sound: &Sound{DurationMs: 100, WaveFormat: []byte{1}}}, &Node{Name: "x", Kind: KindSound, Sound: &Sound{DurationMs: 100, WaveFormat: []byte{2}}}); err == nil {
		t.Fatal("expected error for Sound WaveFormat mismatch")
	}
	// Sound Data mismatch
	if err := equalNode("", &Node{Name: "x", Kind: KindSound, Sound: &Sound{DurationMs: 100, Data: []byte{1}}}, &Node{Name: "x", Kind: KindSound, Sound: &Sound{DurationMs: 100, Data: []byte{2}}}); err == nil {
		t.Fatal("expected error for Sound Data mismatch")
	}
}

func TestNodeToJSONValueAllKinds(t *testing.T) {
	tests := []struct {
		node *Node
		want any
	}{
		{NullNode("x"), nil},
		{Int16Node("x", 42), float64(42)},
		{Int32Node("x", -99), float64(-99)},
		{Int64Node("x", 1<<40), float64(1 << 40)},
		{Float32Node("x", 3.14), float64(float32(3.14))},
		{Float64Node("x", 2.718), 2.718},
		{StringNode("x", "hi"), "hi"},
		{VectorNode("x", 5, -3), []any{float64(5), float64(-3)}},
		{UOLNode("x", "../target"), map[string]any{"_uol": "../target"}},
	}
	for _, tc := range tests {
		got := nodeToJSONValue(tc.node, "base", "x")
		switch w := tc.want.(type) {
		case nil:
			if got != nil {
				t.Errorf("nodeToJSONValue(%s) = %#v, want nil", tc.node.Kind, got)
			}
		case float64:
			g, ok := got.(float64)
			if !ok || math.Abs(g-w) > 1e-6 {
				t.Errorf("nodeToJSONValue(%s) = %#v, want %v", tc.node.Kind, got, w)
			}
		case string:
			g, ok := got.(string)
			if !ok || g != w {
				t.Errorf("nodeToJSONValue(%s) = %#v, want %v", tc.node.Kind, got, w)
			}
		default:
			_ = w
		}
	}
}

func TestNodeToJSONValueSoundDefaultFormatTag(t *testing.T) {
	// Sound with nil WaveFormat (defaults to MP3)
	s := &Sound{DurationMs: 1000, Data: []byte{0xff, 0xfb}}
	n := SoundNode("bgm", s)
	v := nodeToJSONValue(n, "base", "bgm")
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("expected map, got %T", v)
	}
	if m["_sound"] != "base/bgm.mp3" {
		t.Fatalf("_sound = %v", m["_sound"])
	}
	if m["_ms"] != float64(1000) {
		t.Fatalf("_ms = %v", m["_ms"])
	}
}

func TestNodeToJSONValueCanvas(t *testing.T) {
	c := &Canvas{Width: 10, Height: 10, Format: FormatBGRA8888}
	n := CanvasNode("sprite", c, Int32Node("delay", 100))
	v := nodeToJSONValue(n, "base", "img/sprite")
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("expected map, got %T", v)
	}
	if m["_w"] != float64(10) || m["_h"] != float64(10) {
		t.Fatalf("_w/_h = %v/%v", m["_w"], m["_h"])
	}
	if m["_canvas"] != "base/img/sprite.png" {
		t.Fatalf("_canvas = %v", m["_canvas"])
	}
	if m["delay"] != float64(100) {
		t.Fatalf("delay = %v", m["delay"])
	}
}

func TestNodeToJSONValueUnknownKind(t *testing.T) {
	n := &Node{Name: "x", Kind: NodeKind(99)}
	v := nodeToJSONValue(n, "", "")
	if v != nil {
		t.Fatalf("expected nil for unknown kind, got %#v", v)
	}
}

func TestToJSONMapNil(t *testing.T) {
	if got := (*Image)(nil).ToJSONMap("base"); got != nil {
		t.Fatalf("expected nil, got %#v", got)
	}
}

// ---------------------------------------------------------------------------
// reader.go coverage — malformed/truncated input and error branches
// ---------------------------------------------------------------------------

func TestBinReaderCheckErrors(t *testing.T) {
	r := &binReader{b: []byte{1, 2, 3}, pos: 0}
	// check with n < 0
	if err := r.check(-1); err == nil {
		t.Fatal("expected error for negative check")
	}
	// check with pos < 0
	r.pos = -1
	if err := r.check(1); err == nil {
		t.Fatal("expected error for negative pos check")
	}
	r.pos = 0
	// check past end
	if err := r.check(10); err == nil {
		t.Fatal("expected error for check past end")
	}
}

func TestBinReaderSkipError(t *testing.T) {
	r := &binReader{b: []byte{1, 2, 3}}
	if err := r.skip(10); err == nil {
		t.Fatal("expected error for skip past end")
	}
}

func TestBinReaderU8Error(t *testing.T) {
	r := &binReader{b: []byte{}}
	if _, err := r.u8(); err == nil {
		t.Fatal("expected error for u8 on empty buffer")
	}
}

func TestBinReaderU16Error(t *testing.T) {
	r := &binReader{b: []byte{1}}
	if _, err := r.u16(); err == nil {
		t.Fatal("expected error for u16 on short buffer")
	}
}

func TestBinReaderU32Error(t *testing.T) {
	r := &binReader{b: []byte{1, 2, 3}}
	if _, err := r.u32(); err == nil {
		t.Fatal("expected error for u32 on short buffer")
	}
}

func TestBinReaderI64Error(t *testing.T) {
	r := &binReader{b: []byte{1, 2, 3, 4, 5, 6, 7}}
	if _, err := r.i64(); err == nil {
		t.Fatal("expected error for i64 on short buffer")
	}
}

func TestBinReaderF32Error(t *testing.T) {
	r := &binReader{b: []byte{1, 2, 3}}
	if _, err := r.f32(); err == nil {
		t.Fatal("expected error for f32 on short buffer")
	}
}

func TestBinReaderF64Error(t *testing.T) {
	r := &binReader{b: []byte{1, 2, 3, 4, 5, 6, 7}}
	if _, err := r.f64(); err == nil {
		t.Fatal("expected error for f64 on short buffer")
	}
}

func TestBinReaderCopyBytesError(t *testing.T) {
	r := &binReader{b: []byte{1, 2, 3}}
	if _, err := r.copyBytes(10); err == nil {
		t.Fatal("expected error for copyBytes past end")
	}
}

func TestBinReaderCintError(t *testing.T) {
	r := &binReader{b: []byte{}}
	if _, err := r.cint(); err == nil {
		t.Fatal("expected error for cint on empty buffer")
	}
}

func TestBinReaderClongError(t *testing.T) {
	r := &binReader{b: []byte{}}
	if _, err := r.clong(); err == nil {
		t.Fatal("expected error for clong on empty buffer")
	}
}

func TestStrEdgeCases(t *testing.T) {
	// str() with i8 error
	r := &binReader{b: []byte{}}
	if _, err := r.str(); err == nil {
		t.Fatal("expected error for str on empty buffer")
	}

	// s == 0 returns ""
	r2 := &binReader{b: []byte{0}}
	s, err := r2.str()
	if err != nil || s != "" {
		t.Fatalf("str(0) = (%q, %v), want empty", s, err)
	}

	// s == -128 but i32 read fails (truncated)
	r3 := &binReader{b: []byte{0x80}} // -128
	if _, err := r3.str(); err == nil {
		t.Fatal("expected error for truncated ASCII str with -128")
	}

	// s == 127 but i32 read fails (truncated)
	r4 := &binReader{b: []byte{127}}
	if _, err := r4.str(); err == nil {
		t.Fatal("expected error for truncated UTF-16 str with 127")
	}

	// Negative UTF-16 length after i32
	r5 := &binReader{b: []byte{127}}
	r5.b = append(r5.b, 0xff, 0xff, 0xff, 0xff) // i32 = -1
	if _, err := r5.str(); err == nil || !strings.Contains(err.Error(), "negative UTF-16") {
		t.Fatalf("expected negative UTF-16 length error, got %v", err)
	}

	// UTF-16 exceeds key length: the check() happens first, so any error is fine
	bigLen := int32(len(keyGMS)/2 + 1)
	r6 := &binReader{b: []byte{127}}
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(bigLen))
	r6.b = append(r6.b, lenBuf[:]...)
	r6.b = append(r6.b, make([]byte, bigLen*2)...)
	if _, err := r6.str(); err == nil {
		t.Fatal("expected error for UTF-16 exceeding key length")
	}

	// Negative ASCII length after -128 i32
	r7 := &binReader{b: []byte{0x80, 0xff, 0xff, 0xff, 0xff}} // -128 then -1
	if _, err := r7.str(); err == nil || !strings.Contains(err.Error(), "negative ASCII") {
		t.Fatalf("expected negative ASCII length error, got %v", err)
	}

	// ASCII exceeds key length: check() happens before key length check, accept any error
	r8 := &binReader{b: []byte{0x80}}
	bigASCII := int32(len(keyGMS) + 1)
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(bigASCII))
	r8.b = append(r8.b, lenBuf[:]...)
	if _, err := r8.str(); err == nil {
		t.Fatal("expected error for ASCII exceeding key length")
	}
}

func TestStrAtOutOfRange(t *testing.T) {
	r := &binReader{b: []byte{1, 2, 3}}
	if _, err := r.strAt(-1); err == nil {
		t.Fatal("expected error for negative strAt offset")
	}
	if _, err := r.strAt(100); err == nil {
		t.Fatal("expected error for out-of-range strAt offset")
	}
}

func TestStrBlockDefaultCase(t *testing.T) {
	r := &binReader{b: []byte{0xff}} // unknown type
	if _, err := r.strBlock(0); err == nil || !strings.Contains(err.Error(), "bad string block") {
		t.Fatalf("expected 'bad string block' error, got %v", err)
	}
}

func TestStrBlockU8Error(t *testing.T) {
	r := &binReader{b: []byte{}}
	if _, err := r.strBlock(0); err == nil {
		t.Fatal("expected error for strBlock on empty")
	}
}

func TestStrBlockI32Error(t *testing.T) {
	r := &binReader{b: []byte{0x01}} // ref tag, then truncated i32
	if _, err := r.strBlock(0); err == nil {
		t.Fatal("expected error for strBlock with truncated i32")
	}
}

func TestOpenFileNotFound(t *testing.T) {
	_, err := Open("/nonexistent/path.wz")
	if err == nil {
		t.Fatal("expected error for nonexistent file")
	}
}

func TestParseArchiveInvalidStart(t *testing.T) {
	data := make([]byte, 20)
	copy(data, "PKG1")
	binary.LittleEndian.PutUint32(data[12:16], 9999)
	if _, err := parseArchive(data); err == nil || !strings.Contains(err.Error(), "invalid header start") {
		t.Fatalf("expected 'invalid header start' error, got %v", err)
	}
}

func TestParseArchiveTooShort(t *testing.T) {
	if _, err := parseArchive([]byte("short")); err == nil {
		t.Fatal("expected error for too-short data")
	}
}

func TestParseArchiveBadMagic(t *testing.T) {
	if _, err := parseArchive([]byte("NOTPKG1xxxxxxxxxxxx")); err == nil || !strings.Contains(err.Error(), "not PKG1") {
		t.Fatalf("expected 'not PKG1' error, got %v", err)
	}
}

func TestDetectVersionNotFound(t *testing.T) {
	// Build a valid archive, then corrupt enc so no version matches
	f := &File{Copyright: DefaultCopyright, Version: DefaultVersion, Root: &Dir{Images: []*Image{{Name: "a.img", Children: []*Node{Int32Node("x", 1)}}}}}
	data, err := Write(f)
	if err != nil {
		t.Fatal(err)
	}
	a, err := parseArchive(data)
	if err != nil {
		t.Fatal(err)
	}
	// Set enc to a value no version can produce (0xffff is impossible since enc is always < 0x0100)
	a.enc = 0xffff
	if err := a.detectVersion(); err == nil || !strings.Contains(err.Error(), "could not detect WZ version") {
		t.Fatalf("expected 'could not detect WZ version' error, got %v", err)
	}
}

func TestDetectVersionReadDirFails(t *testing.T) {
	// Build a valid archive, then corrupt the directory table so readDir fails
	f := &File{Copyright: DefaultCopyright, Version: DefaultVersion, Root: &Dir{Images: []*Image{{Name: "a.img", Children: []*Node{Int32Node("x", 1)}}}}}
	data, err := Write(f)
	if err != nil {
		t.Fatal(err)
	}
	a, err := parseArchive(data)
	if err != nil {
		t.Fatal(err)
	}
	// Corrupt the directory table at start+2 so readDir fails
	a.buf[a.start+2] = 0xff // make cint read something that causes failure
	if err := a.detectVersion(); err == nil {
		t.Fatal("expected error for detectVersion when readDir fails")
	}
}

func TestReadDirErrors(t *testing.T) {
	// cint error (empty)
	a := &rawArchive{buf: []byte{}, start: 16, hash: 0}
	if _, err := a.readDir(0); err == nil {
		t.Fatal("expected error for readDir on empty buffer")
	}

	// Bad count (negative)
	data := []byte{0x80, 0xff, 0xff, 0xff, 0xff} // cint = -1
	a2 := &rawArchive{buf: data, start: 16, hash: 0}
	if _, err := a2.readDir(0); err == nil || !strings.Contains(err.Error(), "bad dir count") {
		t.Fatalf("expected 'bad dir count' error, got %v", err)
	}

	// Bad count (> 100000)
	var w binWriter
	w.cint(100001)
	a3 := &rawArchive{buf: w.buf, start: 16, hash: 0}
	if _, err := a3.readDir(0); err == nil || !strings.Contains(err.Error(), "bad dir count") {
		t.Fatalf("expected 'bad dir count' error, got %v", err)
	}

	// u8 error after count (truncated)
	var w2 binWriter
	w2.cint(1)
	a4 := &rawArchive{buf: w2.buf, start: 16, hash: 0}
	if _, err := a4.readDir(0); err == nil {
		t.Fatal("expected error for truncated dir entry type")
	}

	// Bad entry type
	var w3 binWriter
	w3.cint(1)
	w3.u8(99) // unknown type
	a5 := &rawArchive{buf: w3.buf, start: 16, hash: 0}
	if _, err := a5.readDir(0); err == nil || !strings.Contains(err.Error(), "bad dir entry type") {
		t.Fatalf("expected 'bad dir entry type' error, got %v", err)
	}

	// Type 1 with skip error (truncated after type)
	var w4 binWriter
	w4.cint(1)
	w4.u8(1)
	w4.u8(0) // only 1 byte of the 10-byte skip
	a6 := &rawArchive{buf: w4.buf, start: 16, hash: 0}
	if _, err := a6.readDir(0); err == nil {
		t.Fatal("expected error for truncated type-1 entry")
	}

	// Type 2 with truncated i32 ref
	var w5 binWriter
	w5.cint(1)
	w5.u8(2)
	w5.u8(0) // only 1 byte of 4-byte i32
	a7 := &rawArchive{buf: w5.buf, start: 16, hash: 0}
	if _, err := a7.readDir(0); err == nil {
		t.Fatal("expected error for truncated type-2 ref")
	}

	// Type 2 with out-of-range ref
	var w6 binWriter
	w6.cint(1)
	w6.u8(2)
	w6.i32(99999) // ref pointing far outside buffer
	a8 := &rawArchive{buf: w6.buf, start: 16, hash: 0}
	if _, err := a8.readDir(0); err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Fatalf("expected 'out of range' error for type-2, got %v", err)
	}

	// Type 3 with truncated str
	var w7 binWriter
	w7.cint(1)
	w7.u8(3)
	// str starts with a byte but no more data
	a9 := &rawArchive{buf: w7.buf, start: 16, hash: 0}
	if _, err := a9.readDir(0); err == nil {
		t.Fatal("expected error for type-3 with truncated str")
	}
}

func TestReadDirType2BadRefType(t *testing.T) {
	// Type 2 ref pointing to a byte that's neither 3 nor 4
	var w binWriter
	w.cint(1)
	w.u8(2)
	// ref will be offset from start (16), so we need a buffer at least that big
	// Write ref = (target - start). We'll point to start+0 which is right after the 2-byte enc field
	buf := make([]byte, 100)
	copy(buf, w.buf)
	// ref at offset: first cint(1) is 1 byte (0x01), u8(2) is 1 byte (0x02),
	// then i32 follows. Let's rebuild more carefully.
	buf2 := make([]byte, 100)
	pos := 0
	buf2[pos] = 1 // cint(1)
	pos++
	buf2[pos] = 2 // type 2
	pos++
	// ref = 0 (point to start+0, which has byte 0 after enc u16)
	binary.LittleEndian.PutUint32(buf2[pos:], 0)
	pos += 4
	_ = pos
	a := &rawArchive{buf: buf2, start: 16, hash: 0}
	// start+0 = 16, which in our buffer is at index 16
	// That byte is 0 (neither 3 nor 4)
	if _, err := a.readDir(0); err == nil || !strings.Contains(err.Error(), "bad referenced dir entry type") {
		t.Fatalf("expected 'bad referenced dir entry type' error, got %v", err)
	}
}

func TestParseImageErrors(t *testing.T) {
	// strBlock error (truncated)
	a := &rawArchive{buf: []byte{0xff}, start: 16, hash: 0}
	if _, err := a.parseImage("test.img", 0); err == nil {
		t.Fatal("expected error for truncated image header")
	}

	// Wrong root type: use the writer to produce a valid image with a non-"Property" root
	var w binWriter
	w.u8(0x00)               // inline tag
	_ = w.str("NotProperty") // root type that is not "Property"
	w.u16(0)                 // skip 2
	w.cint(0)                // empty property list
	a2 := &rawArchive{buf: w.buf, start: 16, hash: 0}
	if _, err := a2.parseImage("test.img", 0); err == nil || !strings.Contains(err.Error(), "want Property") {
		t.Fatalf("expected 'want Property' error, got %v", err)
	}
}

func TestPropsErrors(t *testing.T) {
	// cint error
	p := &imgParser{r: binReader{b: []byte{}}}
	if _, err := p.props(""); err == nil {
		t.Fatal("expected error for props on empty buffer")
	}

	// Negative count
	var w binWriter
	w.cint(-1)
	p2 := &imgParser{r: binReader{b: w.buf}}
	if _, err := p2.props(""); err == nil || !strings.Contains(err.Error(), "negative property count") {
		t.Fatalf("expected 'negative property count' error, got %v", err)
	}

	// strBlock error for property name
	var w2 binWriter
	w2.cint(1)
	w2.u8(0x01) // ref tag, but no i32 follows
	p3 := &imgParser{r: binReader{b: w2.buf}}
	if _, err := p3.props(""); err == nil {
		t.Fatal("expected error for truncated property name")
	}

	// Unknown property type: build data with cint(1), strBlock("x"), type 0xff
	var w3 binWriter
	w3.cint(1)  // one child
	w3.u8(0x00) // inline tag for child name
	_ = w3.str("x")
	w3.u8(0xff) // corrupted property type
	p4 := &imgParser{r: binReader{b: w3.buf}}
	if _, err := p4.props(""); err == nil || !strings.Contains(err.Error(), "unknown prop type") {
		t.Fatalf("expected 'unknown prop type' error, got %v", err)
	}
}

func TestPropsExtendedLengthExceedsBuffer(t *testing.T) {
	// Extended property (type 9) with u32 length that exceeds buffer
	// Serialize a valid image with an ext child, then find and corrupt the extLen
	im2 := &Image{Name: "a.img", Children: []*Node{PropertyNode("sub", Int32Node("x", 1))}}
	blob2, err := serializeImage(im2)
	if err != nil {
		t.Fatal(err)
	}
	// The serialized blob starts with 0x73 + str("Property") + u16(0) + cint(count).
	// Skip past the root header to the property list.
	// Root header: 1 (0x73) + 1 (str len byte=8) + 8 (encrypted "Property") + 2 (u16) = 12 bytes.
	// Then cint(1) = 1 byte, then first child starts.
	propListOff := 12 // start of property list
	// Find the ext type byte (9) after the child's strBlock("sub") and change extLen to huge value
	for i := propListOff; i < len(blob2)-8; i++ {
		if blob2[i] == 9 {
			// Check that the next 4 bytes look like a plausible small length (< 256)
			lenVal := binary.LittleEndian.Uint32(blob2[i+1 : i+5])
			if lenVal > 0 && lenVal < 256 {
				binary.LittleEndian.PutUint32(blob2[i+1:i+5], 99999)
				break
			}
		}
	}
	// Start the parser at the property list (after root header)
	p := &imgParser{r: binReader{b: blob2, pos: propListOff}}
	if _, err := p.props(""); err == nil || !strings.Contains(err.Error(), "exceeds buffer") {
		t.Fatalf("expected 'exceeds buffer' error, got %v", err)
	}
}

func TestExtErrors(t *testing.T) {
	// strBlock error (empty buffer)
	p := &imgParser{r: binReader{b: []byte{}}}
	if _, err := p.ext("x", "x"); err == nil {
		t.Fatal("expected error for ext on empty buffer")
	}

	// Unknown ext type: use writer to create a valid ext with an unknown type string
	// We can construct a property-like structure but with wrong ext type name
	var w binWriter
	w.u8(0x00) // inline tag for ext type string
	_ = w.str("UnknownExtType123")
	p2 := &imgParser{r: binReader{b: w.buf, start: 16}}
	if _, err := p2.ext("x", "x"); err == nil || !strings.Contains(err.Error(), "unknown ext type") {
		t.Fatalf("expected 'unknown ext type' error, got %v", err)
	}
}

func TestCanvasErrors(t *testing.T) {
	// skip(1) error: just the "Canvas" ext type string, truncated after
	var w binWriter
	_ = w.str("Canvas") // write encrypted "Canvas" string
	p := &imgParser{r: binReader{b: w.buf}}
	if _, err := p.canvas("x", "x"); err == nil {
		t.Fatal("expected error for truncated canvas (skip 1)")
	}

	// Negative rawLen: build a minimal canvas payload (after ext type string is consumed).
	// Canvas payload: skip(1)=0, hasChildren=0, w/h/fmt1/fmt2/skip4, i32(rawLen), u8(0), rawData
	var w5 binWriter
	w5.u8(0)   // skip 1 byte (ext type trailer)
	w5.u8(0)   // hasChildren = 0
	w5.cint(4) // width
	w5.cint(4) // height
	w5.cint(1) // fmt1
	w5.u8(0)   // fmt2
	w5.u32(0)  // skip 4
	w5.i32(-1) // rawLen = -1, then rawLen-- => -2 => negative
	w5.u8(0)   // skip 1 after rawLen
	p2 := &imgParser{r: binReader{b: w5.buf}}
	if _, err := p2.canvas("x", "x"); err == nil || !strings.Contains(err.Error(), "negative canvas data length") {
		t.Fatalf("expected 'negative canvas data length' error, got %v", err)
	}
}

func TestSoundErrors(t *testing.T) {
	// skip(1) error: just the "Sound_DX8" ext type string, truncated after
	var w binWriter
	_ = w.str("Sound_DX8") // write encrypted "Sound_DX8" string
	p := &imgParser{r: binReader{b: w.buf}}
	if _, err := p.sound("x", "x"); err == nil {
		t.Fatal("expected error for truncated sound (skip 1)")
	}

	// Negative dataLen: build a minimal sound payload (after ext type string is consumed).
	// Sound payload: skip(1)=0, cint(dataLen), cint(durationMs), 51-byte header, u8(fmtLen), wfx, data
	var w6 binWriter
	w6.u8(0)      // skip 1
	w6.cint(-5)   // negative dataLen
	w6.cint(1000) // durationMs
	w6.zeros(51)  // header
	w6.u8(0)      // fmtLen = 0
	p2 := &imgParser{r: binReader{b: w6.buf}}
	if _, err := p2.sound("x", "x"); err == nil || !strings.Contains(err.Error(), "negative sound data length") {
		t.Fatalf("expected 'negative sound data length' error, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// png.go coverage — edge cases and error branches
// ---------------------------------------------------------------------------

func TestExpectedPixelBytes(t *testing.T) {
	tests := []struct {
		w, h, f int32
		want    int
	}{
		{0, 10, FormatBGRA8888, 0},
		{10, 0, FormatBGRA8888, 0},
		{-1, 10, FormatBGRA8888, 0},
		{4, 4, FormatBGRA4444, 32},     // 16px * 2
		{4, 4, FormatBGRA8888, 64},     // 16px * 4
		{4, 4, FormatRGB565, 32},       // 16px * 2
		{4, 4, FormatDXT3Gray, 16},     // 16px * 1
		{4, 4, FormatDXT3, 16},         // 16px * 1
		{4, 4, FormatDXT5, 16},         // 16px * 1
		{16, 16, FormatRGB565Block, 2}, // ceil(256*2/256) = 2
		{4, 4, 999, 64},                // default: n*4
	}
	for _, tc := range tests {
		got := expectedPixelBytes(tc.w, tc.h, tc.f)
		if got != tc.want {
			t.Errorf("expectedPixelBytes(%d,%d,%d) = %d, want %d", tc.w, tc.h, tc.f, got, tc.want)
		}
	}
}

func TestInflateCanvasErrors(t *testing.T) {
	// Too short
	if _, err := InflateCanvas([]byte{0}, 1, 1, FormatBGRA8888); err == nil {
		t.Fatal("expected error for canvas data too short")
	}

	// Zlib header error (truncated zlib stream)
	if _, err := InflateCanvas([]byte{0x78, 0x9c, 0x01}, 1, 1, FormatBGRA8888); err == nil {
		t.Fatal("expected error for truncated zlib stream")
	}

	// Encrypted block: block length > keyGMS. Need enough data so p+n doesn't exceed len(data).
	blockLen := uint32(len(keyGMS) + 1)
	enc := make([]byte, 4+blockLen)
	binary.LittleEndian.PutUint32(enc[0:4], blockLen)
	// Fill rest with zeros (won't be processed since exceeds key length check triggers first)
	if _, err := InflateCanvas(enc, 1, 1, FormatBGRA8888); err == nil || !strings.Contains(err.Error(), "exceeds key length") {
		t.Fatalf("expected 'exceeds key length' error, got %v", err)
	}

	// Inflated too short for expected pixels
	// Write a valid zlib stream that's too small
	px := []byte{0, 0, 0, 0} // 1 pixel but we ask for 100x100
	compressed, err := DeflateCanvas(px)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InflateCanvas(compressed, 100, 100, FormatBGRA8888); err == nil || !strings.Contains(err.Error(), "too short") {
		t.Fatalf("expected 'too short' error for inflated canvas, got %v", err)
	}
}

func TestDeflateCanvasErrors(t *testing.T) {
	// EncodePixels with nil image
	if _, err := EncodePixels(nil, FormatBGRA8888); err == nil {
		t.Fatal("expected error for nil image")
	}
	// EncodePixels with invalid dimensions
	emptyImg := image.NewNRGBA(image.Rect(0, 0, 0, 0))
	if _, err := EncodePixels(emptyImg, FormatBGRA8888); err == nil {
		t.Fatal("expected error for zero-dimension image")
	}
}

func TestDecodePixelsErrors(t *testing.T) {
	// Invalid dimensions
	if _, err := DecodePixels(0, 10, FormatBGRA8888, []byte{1}); err == nil {
		t.Fatal("expected error for zero width")
	}
	if _, err := DecodePixels(10, -1, FormatBGRA8888, []byte{1}); err == nil {
		t.Fatal("expected error for negative height")
	}

	// Unsupported format
	if _, err := DecodePixels(4, 4, 9999, []byte{1}); err == nil || !strings.Contains(err.Error(), "unsupported canvas pixel format") {
		t.Fatalf("expected 'unsupported' error, got %v", err)
	}

	// BGRA8888 buffer too short
	if _, err := DecodePixels(10, 10, FormatBGRA8888, []byte{1, 2, 3}); err == nil || !strings.Contains(err.Error(), "buffer too short") {
		t.Fatalf("expected 'buffer too short' error, got %v", err)
	}

	// RGB565 buffer too short
	if _, err := DecodePixels(10, 10, FormatRGB565, []byte{1, 2, 3}); err == nil || !strings.Contains(err.Error(), "buffer too short") {
		t.Fatalf("expected 'buffer too short' error, got %v", err)
	}

	// RGB565Block buffer too short
	if _, err := DecodePixels(32, 32, FormatRGB565Block, []byte{1, 2, 3}); err == nil || !strings.Contains(err.Error(), "buffer too short") {
		t.Fatalf("expected 'buffer too short' error, got %v", err)
	}

	// DXT truncated block
	if _, err := DecodePixels(4, 4, FormatDXT3, []byte{1, 2, 3}); err == nil || !strings.Contains(err.Error(), "truncated DXT") {
		t.Fatalf("expected 'truncated DXT' error, got %v", err)
	}
}

func TestDecodeDXTTruncated(t *testing.T) {
	_, err := decodeDXT(4, 4, []byte{1, 2, 3}, false)
	if err == nil || !strings.Contains(err.Error(), "truncated DXT") {
		t.Fatalf("expected 'truncated DXT' error, got %v", err)
	}
}

func TestToNRGBA(t *testing.T) {
	// Non-NRGBA image
	src := image.NewRGBA(image.Rect(0, 0, 2, 2))
	src.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	got := ToNRGBA(src)
	if got.Bounds().Dx() != 2 || got.Bounds().Dy() != 2 {
		t.Fatalf("ToNRGBA bounds = %v", got.Bounds())
	}
	// NRGBA with non-zero Min
	offset := image.NewNRGBA(image.Rect(5, 5, 10, 10))
	got2 := ToNRGBA(offset)
	if got2.Bounds().Min.X != 0 || got2.Bounds().Min.Y != 0 {
		t.Fatalf("ToNRGBA with offset bounds = %v", got2.Bounds())
	}
	// Already tight NRGBA should return itself
	tight := image.NewNRGBA(image.Rect(0, 0, 3, 3))
	got3 := ToNRGBA(tight)
	if got3 != tight {
		t.Fatal("ToNRGBA should return the same pointer for tight NRGBA")
	}
}

func TestEncodePNGError(t *testing.T) {
	if _, err := EncodePNG(nil); err == nil {
		t.Fatal("expected error for nil image")
	}
}

func TestEncodePixelsUnsupportedFormat(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	if _, err := EncodePixels(img, 999); err == nil || !strings.Contains(err.Error(), "unsupported canvas encode format") {
		t.Fatalf("expected 'unsupported canvas encode format' error, got %v", err)
	}
}

func TestDecodePixelsBGRA4444TooShort(t *testing.T) {
	if _, err := DecodePixels(10, 10, FormatBGRA4444, []byte{1, 2, 3}); err == nil || !strings.Contains(err.Error(), "buffer too short") {
		t.Fatalf("expected 'buffer too short' error, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// Real WZ coverage: use small .wz files for header parsing and detectVersion
// ---------------------------------------------------------------------------

func TestRealSmallWZFiles(t *testing.T) {
	stg := os.Getenv("HOME") + "/Downloads/wz83-staging"
	if _, err := os.Stat(stg + "/Base.wz"); err != nil {
		t.Skipf("real WZ staging dir unavailable (%v)", err)
	}

	// Base.wz is only 6.5 KB — a minimal archive.
	t.Run("Base.wz", func(t *testing.T) {
		f, err := Open(stg + "/Base.wz")
		if err != nil {
			t.Fatalf("Open(Base.wz): %v", err)
		}
		if f.Version != 83 {
			t.Fatalf("version = %d, want 83", f.Version)
		}
		if f.Copyright == "" {
			t.Fatal("empty copyright")
		}
		_ = f.Root.Image("Base").ToJSONMap("Base")
	})

	// TamingMob.wz is only 797 bytes — even smaller.
	t.Run("TamingMob.wz", func(t *testing.T) {
		f, err := Open(stg + "/TamingMob.wz")
		if err != nil {
			t.Fatalf("Open(TamingMob.wz): %v", err)
		}
		if f.Version != 83 {
			t.Fatalf("version = %d, want 83", f.Version)
		}
	})

	// List.wz is 13 KB but may have a different format; skip if not PKG1.
	t.Run("List.wz", func(t *testing.T) {
		data, err := os.ReadFile(stg + "/List.wz")
		if err != nil {
			t.Skipf("cannot read List.wz: %v", err)
		}
		if string(data[:4]) != "PKG1" {
			t.Skipf("List.wz is not PKG1 (magic=%q)", string(data[:4]))
		}
		f, err := Open(stg + "/List.wz")
		if err != nil {
			t.Fatalf("Open(List.wz): %v", err)
		}
		if f.Version != 83 {
			t.Fatalf("version = %d, want 83", f.Version)
		}
	})
}

// ---------------------------------------------------------------------------
// Synthetic round-trips for all property types and writer paths
// ---------------------------------------------------------------------------

func TestRoundTripAllPropertyTypes(t *testing.T) {
	img := &Image{
		Name: "alltypes.img",
		Children: []*Node{
			NullNode("null"),
			Int16Node("i16", -32000),
			Int32Node("i32", 2_000_000_000),
			Int64Node("i64", 9_000_000_000_000_000_000),
			Float32Node("f32", 1.5),
			Float64Node("f64", 3.141592653589793),
			StringNode("str", "hello world"),
			VectorNode("vec", -100, 200),
			PropertyNode("prop",
				StringNode("inner", "deep"),
			),
			UOLNode("uol", "../target"),
		},
	}
	f := &File{
		Copyright: DefaultCopyright,
		Version:   DefaultVersion,
		Root: &Dir{
			Images: []*Image{img},
		},
	}
	data, err := Write(f)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, err := Read(data)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if err := Equal(f, got); err != nil {
		t.Fatalf("round-trip: %v", err)
	}
}

func TestRoundTripConvex(t *testing.T) {
	img := &Image{
		Name: "convex.img",
		Children: []*Node{
			ConvexNode("points",
				VectorNode("0", 10, 20),
				VectorNode("1", 30, 40),
				VectorNode("2", 50, 60),
			),
		},
	}
	f := &File{
		Copyright: DefaultCopyright,
		Version:   DefaultVersion,
		Root: &Dir{
			Images: []*Image{img},
		},
	}
	data, err := Write(f)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, err := Read(data)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if err := Equal(f, got); err != nil {
		t.Fatalf("round-trip: %v", err)
	}
}

func TestRoundTripSoundNode(t *testing.T) {
	img := &Image{
		Name: "sound.img",
		Children: []*Node{
			SoundNode("mp3", &Sound{
				DurationMs: 3000,
				Data:       []byte{0xff, 0xfb, 0x90, 0x00},
			}),
		},
	}
	f := &File{
		Copyright: DefaultCopyright,
		Version:   DefaultVersion,
		Root: &Dir{
			Images: []*Image{img},
		},
	}
	data, err := Write(f)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, err := Read(data)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if err := Equal(f, got); err != nil {
		t.Fatalf("round-trip: %v", err)
	}
}

func TestRoundTripCanvasNodeRawData(t *testing.T) {
	// Canvas with pre-compressed RawData
	rawPx := []byte{0x00, 0x00, 0x00, 0xff, 0xff, 0x00, 0x00, 0xff, 0x00, 0xff, 0x00, 0xff, 0x00, 0x00, 0xff, 0xff}
	compressed, err := DeflateCanvas(rawPx)
	if err != nil {
		t.Fatal(err)
	}
	c := &Canvas{
		Width:   2,
		Height:  2,
		Format:  FormatBGRA8888,
		RawData: compressed,
	}
	img := &Image{
		Name: "canvas.img",
		Children: []*Node{
			CanvasNode("sprite", c),
		},
	}
	f := &File{
		Copyright: DefaultCopyright,
		Version:   DefaultVersion,
		Root: &Dir{
			Images: []*Image{img},
		},
	}
	data, err := Write(f)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, err := Read(data)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	// Decode both to compare pixels
	origPixels, err := c.Decode()
	if err != nil {
		t.Fatalf("orig decode: %v", err)
	}
	gotCanvas := got.Root.Image("canvas.img").Get("sprite").Canvas
	gotPixels, err := gotCanvas.Decode()
	if err != nil {
		t.Fatalf("got decode: %v", err)
	}
	if !bytes.Equal(origPixels.Pix, gotPixels.Pix) {
		t.Fatal("canvas pixel mismatch after round-trip")
	}
}

// ---------------------------------------------------------------------------
// Reader depth limit for walkDir
// ---------------------------------------------------------------------------

func TestWalkDirError(t *testing.T) {
	a := &rawArchive{buf: []byte{}, start: 16, hash: 0}
	// readDir will fail on empty buffer
	if _, err := a.walkDir("root", 0, 0, make(map[int]bool)); err == nil {
		t.Fatal("expected error for walkDir on empty buffer")
	}
}

// ---------------------------------------------------------------------------
// Exhaustive detectVersion branch coverage with crafted archives
// ---------------------------------------------------------------------------

func TestDetectVersionBranches(t *testing.T) {
	// Build a minimal valid archive for v83
	img := &Image{
		Name: "a.img",
		Children: []*Node{
			Int32Node("x", 7),
		},
	}
	f := &File{
		Copyright: DefaultCopyright,
		Version:   DefaultVersion,
		Root: &Dir{
			Images: []*Image{img},
		},
	}
	goodData, err := Write(f)
	if err != nil {
		t.Fatal(err)
	}

	// Test 1: Successful detectVersion
	a, err := parseArchive(goodData)
	if err != nil {
		t.Fatalf("parseArchive: %v", err)
	}
	if a.version != 83 {
		t.Fatalf("version = %d, want 83", a.version)
	}

	// Test 2: Modify enc so no version matches
	badEnc := make([]byte, len(goodData))
	copy(badEnc, goodData)
	// Flip the enc byte at start
	start := binary.LittleEndian.Uint32(goodData[12:16])
	badEnc[start+1] ^= 0xff // corrupt enc
	if _, err := parseArchive(badEnc); err == nil || !strings.Contains(err.Error(), "could not detect WZ version") {
		t.Fatalf("expected version detection failure, got %v", err)
	}

	// Test 3: Corrupt the root dir table so readDir returns an error.
	// Change the count byte (cint) to -128 followed by an invalid i32 (past buffer).
	badDir := make([]byte, len(goodData))
	copy(badDir, goodData)
	badDir[start+2] = 0x80 // cint(-128) meaning read next 4 bytes as i32
	// Those 4 bytes are part of the entry type/name, which won't be a valid i32 offset
	// readDir will try to read i32 and get a value, then count will be that value
	// which is likely > 100000 or negative, triggering "bad dir count" error.
	if _, err := parseArchive(badDir); err == nil {
		t.Fatal("expected error for corrupt dir table")
	}
}

// ---------------------------------------------------------------------------
// ReadDir type-1 placeholder skip and type-2 ref to existing entry
// ---------------------------------------------------------------------------

func TestReadDirType1AndType2Refs(t *testing.T) {
	// Build a file with a subdir to create type-2 refs
	innerImg := &Image{
		Name:     "inner.img",
		Children: []*Node{Int32Node("v", 1)},
	}
	inner := &Dir{
		Name:   "sub",
		Images: []*Image{innerImg},
	}
	f := &File{
		Copyright: DefaultCopyright,
		Version:   DefaultVersion,
		Root: &Dir{
			Dirs:   []*Dir{inner},
			Images: []*Image{{Name: "root.img", Children: []*Node{Int32Node("x", 2)}}},
		},
	}
	data, err := Write(f)
	if err != nil {
		t.Fatal(err)
	}
	// Read it back to exercise type-3 and type-4 paths
	got, err := Read(data)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if err := Equal(f, got); err != nil {
		t.Fatalf("round-trip: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Edge cases: zero-length copyright, custom start, etc.
// ---------------------------------------------------------------------------

func TestCustomStartAndCopyright(t *testing.T) {
	f := &File{
		Copyright: "Custom Copyright",
		Version:   83,
		Start:     128,
		Root: &Dir{
			Images: []*Image{
				{Name: "a.img", Children: []*Node{NullNode("empty")}},
			},
		},
	}
	data, err := Write(f)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, err := Read(data)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got.Copyright != "Custom Copyright" {
		t.Fatalf("copyright = %q, want %q", got.Copyright, "Custom Copyright")
	}
}

// ---------------------------------------------------------------------------
// Additional Equal edge cases
// ---------------------------------------------------------------------------

func TestEqualCanvasMetaMismatch(t *testing.T) {
	a := &Node{Name: "c", Kind: KindCanvas, Canvas: &Canvas{Width: 10, Height: 10, Format: FormatBGRA8888}}
	b := &Node{Name: "c", Kind: KindCanvas, Canvas: &Canvas{Width: 20, Height: 10, Format: FormatBGRA8888}}
	if err := equalNode("", a, b); err == nil || !strings.Contains(err.Error(), "meta mismatch") {
		t.Fatalf("expected 'meta mismatch' error, got %v", err)
	}
}

func TestEqualCanvasDecodeError(t *testing.T) {
	// Canvas with bad RawData that will fail Decode (different raw data so bytes.Equal is false)
	a := &Node{Name: "c", Kind: KindCanvas, Canvas: &Canvas{Width: 2, Height: 2, Format: FormatBGRA8888, RawData: []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}}}
	b := &Node{Name: "c", Kind: KindCanvas, Canvas: &Canvas{Width: 2, Height: 2, Format: FormatBGRA8888, RawData: []byte{9, 8, 7, 6, 5, 4, 3, 2, 1, 0}}}
	if err := equalNode("", a, b); err == nil || !strings.Contains(err.Error(), "decode err") {
		t.Fatalf("expected 'decode err' error, got %v", err)
	}
}

func TestEqualCanvasPixelMismatch(t *testing.T) {
	imgA := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	imgA.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
	imgB := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	imgB.SetNRGBA(0, 0, color.NRGBA{R: 0, G: 255, B: 0, A: 255})

	a := &Node{Name: "c", Kind: KindCanvas, Canvas: &Canvas{Width: 2, Height: 2, Format: FormatBGRA8888, Image: imgA}}
	b := &Node{Name: "c", Kind: KindCanvas, Canvas: &Canvas{Width: 2, Height: 2, Format: FormatBGRA8888, Image: imgB}}
	if err := equalNode("", a, b); err == nil || !strings.Contains(err.Error(), "pixel mismatch") {
		t.Fatalf("expected 'pixel mismatch' error, got %v", err)
	}
}

func TestEqualCanvasBothHaveRawDataMatching(t *testing.T) {
	// Same RawData — should return nil (no pixel comparison needed)
	rd := []byte{0x78, 0x9c, 0x63, 0x60, 0x00, 0x00, 0x00, 0x02, 0x00, 0x01}
	a := &Node{Name: "c", Kind: KindCanvas, Canvas: &Canvas{Width: 2, Height: 2, Format: FormatBGRA8888, RawData: rd}}
	b := &Node{Name: "c", Kind: KindCanvas, Canvas: &Canvas{Width: 2, Height: 2, Format: FormatBGRA8888, RawData: rd}}
	if err := equalNode("", a, b); err != nil {
		t.Fatalf("unexpected error for matching raw data: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Open error (os.ReadFile failure)
// ---------------------------------------------------------------------------

func TestOpenError(t *testing.T) {
	_, err := Open("/nonexistent_path_xyzzy_42.wz")
	if err == nil {
		t.Fatal("expected error for nonexistent path")
	}
}
