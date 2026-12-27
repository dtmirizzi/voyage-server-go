package wz

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"os"
	"unicode/utf16"
)

// encodeOffset obfuscates a directory entry's target file offset using the
// exact inverse of decodeOffset (wz-extract.mjs lines 214-221).
// targetOffset must be >= start*2 so unsigned arithmetic matches JS (>>> 0).
func encodeOffset(fieldPos, targetOffset, start, hash uint32) uint32 {
	h := ^(fieldPos - start)
	h *= hash
	h -= 0x581c3f6d
	s := h & 0x1f
	h = bits.RotateLeft32(h, int(s))
	return (targetOffset - start*2) ^ h
}

// binWriter writes little-endian WZ binary primitives into a growable buffer.
// Inverse of binReader / class Reader in wz-extract.mjs lines 143-196.
type binWriter struct {
	buf []byte
}

func (w *binWriter) len() int {
	return len(w.buf)
}

func (w *binWriter) u8(v uint8) {
	w.buf = append(w.buf, v)
}

func (w *binWriter) i8(v int8) {
	w.buf = append(w.buf, byte(v))
}

func (w *binWriter) u16(v uint16) {
	w.buf = binary.LittleEndian.AppendUint16(w.buf, v)
}

func (w *binWriter) i16(v int16) {
	w.u16(uint16(v))
}

func (w *binWriter) u32(v uint32) {
	w.buf = binary.LittleEndian.AppendUint32(w.buf, v)
}

func (w *binWriter) i32(v int32) {
	w.u32(uint32(v))
}

func (w *binWriter) u64(v uint64) {
	w.buf = binary.LittleEndian.AppendUint64(w.buf, v)
}

func (w *binWriter) i64(v int64) {
	w.u64(uint64(v))
}

func (w *binWriter) f32(v float32) {
	w.u32(math.Float32bits(v))
}

func (w *binWriter) f64(v float64) {
	w.u64(math.Float64bits(v))
}

func (w *binWriter) bytes(b []byte) {
	w.buf = append(w.buf, b...)
}

func (w *binWriter) zeros(n int) {
	for i := 0; i < n; i++ {
		w.buf = append(w.buf, 0)
	}
}

// cint writes a WZ compressed 32-bit signed integer.
// Inverse of Reader.cint in wz-extract.mjs line 155.
func (w *binWriter) cint(v int32) {
	if v >= -127 && v <= 127 {
		w.i8(int8(v))
		return
	}
	w.i8(-128)
	w.i32(v)
}

// clong writes a WZ compressed 64-bit signed integer.
// Inverse of Reader.clong in wz-extract.mjs line 156.
func (w *binWriter) clong(v int64) {
	if v >= -127 && v <= 127 {
		w.i8(int8(v))
		return
	}
	w.i8(-128)
	w.i64(v)
}

// str writes an encrypted WZ string (ASCII single-byte if all bytes <= 0x7f,
// otherwise UTF-16LE). Inverse of Reader.str in wz-extract.mjs lines 158-186.
func (w *binWriter) str(s string) error {
	if s == "" {
		w.i8(0)
		return nil
	}

	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] > 0x7f {
			ascii = false
			break
		}
	}

	if ascii {
		n := len(s)
		if n > len(keyGMS) {
			return fmt.Errorf("wz: ASCII string length %d exceeds key length %d", n, len(keyGMS))
		}
		if n <= 127 {
			w.i8(int8(-n))
		} else {
			w.i8(-128)
			w.i32(int32(n))
		}
		var mask byte = 0xaa
		for i := 0; i < n; i++ {
			w.u8(s[i] ^ mask ^ keyGMS[i])
			mask++
		}
		return nil
	}

	// Non-ASCII: encode as UTF-16LE.
	units := utf16.Encode([]rune(s))
	n := len(units)
	if n*2 > len(keyGMS) {
		return fmt.Errorf("wz: UTF-16 string length %d exceeds key length %d", n, len(keyGMS)/2)
	}
	if n < 127 {
		w.i8(int8(n))
	} else {
		w.i8(127)
		w.i32(int32(n))
	}
	var mask uint16 = 0xaaaa
	for i := 0; i < n; i++ {
		k := uint16(keyGMS[i*2]) | (uint16(keyGMS[i*2+1]) << 8)
		w.u16(units[i] ^ mask ^ k)
		mask++
	}
	return nil
}

// imgWriter serializes a single .img section with an internal string pool.
// Inverse of ImgExtractor in wz-extract.mjs lines 260-369.
type imgWriter struct {
	w       binWriter
	strPool map[string]int32 // string -> offset relative to img start (pointing to str() length byte)
}

func serializeImage(img *Image) ([]byte, error) {
	if img == nil {
		return nil, fmt.Errorf("wz: nil image")
	}
	iw := &imgWriter{
		strPool: make(map[string]int32, 32),
	}
	// Root of an .img MUST begin with inline 0x73 + "Property" because
	// wz-extract.mjs _detectVersion checks buf[e.offset] === 0x73 (line 229).
	iw.w.u8(0x73)
	propOff := int32(iw.w.len())
	if err := iw.w.str("Property"); err != nil {
		return nil, err
	}
	iw.strPool["Property"] = propOff
	iw.w.u16(0)

	if err := iw.writeProps(img.Children); err != nil {
		return nil, fmt.Errorf("img %s: %w", img.Name, err)
	}
	return iw.w.buf, nil
}

// writeStrBlock writes an inline string (inlineTag) or back-reference (refTag)
// within the current .img. Inverse of Reader.strBlock in wz-extract.mjs lines 189-194.
func (iw *imgWriter) writeStrBlock(s string, inlineTag, refTag byte) error {
	// Only deduplicate strings long enough to save space (>= 4 ASCII bytes).
	if len(s) >= 4 {
		if off, ok := iw.strPool[s]; ok {
			iw.w.u8(refTag)
			iw.w.i32(off)
			return nil
		}
	}
	iw.w.u8(inlineTag)
	off := int32(iw.w.len())
	if err := iw.w.str(s); err != nil {
		return err
	}
	if len(s) >= 4 {
		iw.strPool[s] = off
	}
	return nil
}

func (iw *imgWriter) writeProps(children []*Node) error {
	iw.w.cint(int32(len(children)))
	for _, n := range children {
		if n == nil {
			return fmt.Errorf("wz: nil child node")
		}
		if err := iw.writeStrBlock(n.Name, 0x00, 0x01); err != nil {
			return err
		}
		switch n.Kind {
		case KindNull:
			iw.w.u8(0)
		case KindInt16:
			iw.w.u8(2)
			iw.w.i16(n.Int16)
		case KindInt32:
			iw.w.u8(3)
			iw.w.cint(n.Int32)
		case KindInt64:
			iw.w.u8(20)
			iw.w.clong(n.Int64)
		case KindFloat32:
			iw.w.u8(4)
			if math.Float32bits(n.Float32) == 0 {
				iw.w.u8(0)
			} else {
				iw.w.u8(0x80)
				iw.w.f32(n.Float32)
			}
		case KindFloat64:
			iw.w.u8(5)
			iw.w.f64(n.Float64)
		case KindString:
			iw.w.u8(8)
			if err := iw.writeStrBlock(n.Str, 0x00, 0x01); err != nil {
				return err
			}
		case KindProperty, KindVector, KindConvex, KindUOL, KindCanvas, KindSound:
			iw.w.u8(9)
			lenPos := iw.w.len()
			iw.w.u32(0) // placeholder for extended property byte length
			bodyStart := iw.w.len()
			if err := iw.writeExt(n); err != nil {
				return err
			}
			bodyLen := uint32(iw.w.len() - bodyStart)
			binary.LittleEndian.PutUint32(iw.w.buf[lenPos:lenPos+4], bodyLen)
		default:
			return fmt.Errorf("wz: unsupported node kind %v (%s)", n.Kind, n.Name)
		}
	}
	return nil
}

func (iw *imgWriter) writeExt(n *Node) error {
	switch n.Kind {
	case KindProperty:
		if err := iw.writeStrBlock("Property", 0x73, 0x1b); err != nil {
			return err
		}
		iw.w.u16(0)
		return iw.writeProps(n.Children)

	case KindVector:
		if err := iw.writeStrBlock("Shape2D#Vector2D", 0x73, 0x1b); err != nil {
			return err
		}
		iw.w.cint(n.Vec.X)
		iw.w.cint(n.Vec.Y)
		return nil

	case KindConvex:
		if err := iw.writeStrBlock("Shape2D#Convex2D", 0x73, 0x1b); err != nil {
			return err
		}
		iw.w.cint(int32(len(n.Children)))
		for _, child := range n.Children {
			if err := iw.writeExt(child); err != nil {
				return err
			}
		}
		return nil

	case KindUOL:
		if err := iw.writeStrBlock("UOL", 0x73, 0x1b); err != nil {
			return err
		}
		iw.w.u8(0)
		return iw.writeStrBlock(n.Str, 0x00, 0x01)

	case KindCanvas:
		return iw.writeCanvas(n)

	case KindSound:
		return iw.writeSound(n)

	default:
		return fmt.Errorf("wz: node kind %v cannot be serialized as extended property", n.Kind)
	}
}

func (iw *imgWriter) writeCanvas(n *Node) error {
	if n.Canvas == nil {
		return fmt.Errorf("wz: canvas node %q has nil Canvas", n.Name)
	}
	if err := iw.writeStrBlock("Canvas", 0x73, 0x1b); err != nil {
		return err
	}
	iw.w.u8(0)
	if len(n.Children) > 0 {
		iw.w.u8(1)
		iw.w.u16(0)
		if err := iw.writeProps(n.Children); err != nil {
			return err
		}
	} else {
		iw.w.u8(0)
	}

	c := n.Canvas
	var (
		w, h    int32
		fmt1    int32
		fmt2    uint8
		rawData []byte
	)
	if len(c.RawData) > 0 {
		w, h = c.Width, c.Height
		fmt2 = c.Format2
		fmt1 = c.Format - int32(fmt2)
		rawData = c.RawData
	} else if c.Image != nil {
		b := c.Image.Bounds()
		w, h = int32(b.Dx()), int32(b.Dy())
		format := c.Format
		if format == 0 {
			format = FormatBGRA8888
		}
		fmt1 = format
		fmt2 = 0
		px, err := EncodePixels(c.Image, format)
		if err != nil {
			return fmt.Errorf("canvas %q: %w", n.Name, err)
		}
		rawData, err = DeflateCanvas(px)
		if err != nil {
			return fmt.Errorf("canvas %q: %w", n.Name, err)
		}
	} else {
		return fmt.Errorf("wz: canvas node %q has neither RawData nor Image", n.Name)
	}

	iw.w.cint(w)
	iw.w.cint(h)
	iw.w.cint(fmt1)
	iw.w.u8(fmt2)
	iw.w.u32(0)
	iw.w.i32(int32(len(rawData) + 1))
	iw.w.u8(0)
	iw.w.bytes(rawData)
	return nil
}

func (iw *imgWriter) writeSound(n *Node) error {
	if n.Sound == nil {
		return fmt.Errorf("wz: sound node %q has nil Sound", n.Name)
	}
	if err := iw.writeStrBlock("Sound_DX8", 0x73, 0x1b); err != nil {
		return err
	}
	s := n.Sound
	if len(s.WaveFormat) > 255 {
		return fmt.Errorf("wz: sound %q WaveFormat length %d exceeds 255", n.Name, len(s.WaveFormat))
	}
	iw.w.u8(0)
	iw.w.cint(int32(len(s.Data)))
	iw.w.cint(s.DurationMs)

	// 51-byte WZ sound GUID/header block (wz-extract.mjs line 342).
	var hdr [51]byte
	copy(hdr[:], s.Header)
	iw.w.bytes(hdr[:])

	iw.w.u8(uint8(len(s.WaveFormat)))
	iw.w.bytes(s.WaveFormat)
	iw.w.bytes(s.Data)
	return nil
}

func imgChecksum(b []byte) int32 {
	var sum int32
	for _, v := range b {
		sum += int32(v)
	}
	return sum
}

// Write serializes a File tree into a valid PKG1 WZ archive byte slice.
// The output is readable by both wz.Read and the Node.js extractor (wz-extract.mjs).
func Write(f *File) ([]byte, error) {
	if f == nil {
		return nil, fmt.Errorf("wz: nil file")
	}
	version := f.Version
	if version <= 0 {
		version = DefaultVersion
	}
	copyright := f.Copyright
	if copyright == "" {
		copyright = DefaultCopyright
	}
	hash, enc := VersionHash(version)

	minStart := uint32(16 + len(copyright) + 1)
	start := f.Start
	if start < minStart {
		start = minStart
	}

	root := f.Root
	if root == nil {
		root = &Dir{}
	}

	// Step 1: Pre-serialize all .img payloads so we know each image's exact size
	// and checksum before laying out directory tables.
	imgBlobs := make(map[*Image][]byte)
	var collectImgs func(d *Dir) error
	collectImgs = func(d *Dir) error {
		for _, sub := range d.Dirs {
			if err := collectImgs(sub); err != nil {
				return err
			}
		}
		for _, img := range d.Images {
			blob, err := serializeImage(img)
			if err != nil {
				return err
			}
			imgBlobs[img] = blob
		}
		return nil
	}
	if err := collectImgs(root); err != nil {
		return nil, err
	}

	// Step 2: Write PKG1 header + encrypted version u16.
	var out binWriter
	out.bytes([]byte(Magic))
	out.u64(0) // DataSize placeholder, patched after serialization
	out.u32(start)
	out.bytes([]byte(copyright))
	if pad := int(start) - out.len(); pad > 0 {
		out.zeros(pad)
	}
	out.u16(enc)

	// Step 3: Write directory tables (root at start+2, then subdirs) and record
	// offset field patches.
	type dirPatch struct {
		fieldPos uint32
		target   *Dir
	}
	type imgPatch struct {
		fieldPos uint32
		target   *Image
	}

	var dirPatches []dirPatch
	var imgPatches []imgPatch
	dirOffsets := make(map[*Dir]uint32)
	imgOffsets := make(map[*Image]uint32)

	writeDirTable := func(d *Dir) error {
		total := len(d.Dirs) + len(d.Images)
		out.cint(int32(total))
		for _, sub := range d.Dirs {
			out.u8(3)
			if err := out.str(sub.Name); err != nil {
				return err
			}
			out.cint(0) // size
			out.cint(0) // checksum
			dirPatches = append(dirPatches, dirPatch{
				fieldPos: uint32(out.len()),
				target:   sub,
			})
			out.u32(0) // obfuscated offset placeholder
		}
		for _, img := range d.Images {
			blob := imgBlobs[img]
			out.u8(4)
			if err := out.str(img.Name); err != nil {
				return err
			}
			out.cint(int32(len(blob)))
			out.cint(imgChecksum(blob))
			imgPatches = append(imgPatches, imgPatch{
				fieldPos: uint32(out.len()),
				target:   img,
			})
			out.u32(0) // obfuscated offset placeholder
		}
		return nil
	}

	// Root directory sits immediately at start + 2.
	if err := writeDirTable(root); err != nil {
		return nil, err
	}

	// Any referenced target (subdir or .img) MUST have offset >= start*2 so that
	// unsigned offset decoding ((h ^ stored) + start*2) never wraps around.
	if out.len() < int(start*2) {
		out.zeros(int(start*2) - out.len())
	}

	// Write all subdirectory tables recursively.
	var writeSubDirs func(d *Dir) error
	writeSubDirs = func(d *Dir) error {
		for _, sub := range d.Dirs {
			dirOffsets[sub] = uint32(out.len())
			if err := writeDirTable(sub); err != nil {
				return err
			}
			if err := writeSubDirs(sub); err != nil {
				return err
			}
		}
		return nil
	}
	if err := writeSubDirs(root); err != nil {
		return nil, err
	}

	// Step 4: Write all .img payloads in deterministic tree order.
	var writeImgBlobs func(d *Dir)
	writeImgBlobs = func(d *Dir) {
		for _, sub := range d.Dirs {
			writeImgBlobs(sub)
		}
		for _, img := range d.Images {
			imgOffsets[img] = uint32(out.len())
			out.bytes(imgBlobs[img])
		}
	}
	writeImgBlobs(root)

	// Step 5: Patch obfuscated offsets for all directories and images.
	for _, p := range dirPatches {
		stored := encodeOffset(p.fieldPos, dirOffsets[p.target], start, hash)
		binary.LittleEndian.PutUint32(out.buf[p.fieldPos:p.fieldPos+4], stored)
	}
	for _, p := range imgPatches {
		stored := encodeOffset(p.fieldPos, imgOffsets[p.target], start, hash)
		binary.LittleEndian.PutUint32(out.buf[p.fieldPos:p.fieldPos+4], stored)
	}

	// Step 6: Patch header DataSize = len(file) - start.
	dataSize := uint64(out.len() - int(start))
	binary.LittleEndian.PutUint64(out.buf[4:12], dataSize)

	return out.buf, nil
}

// WriteFile serializes a File tree and writes the resulting .wz file to disk.
func WriteFile(path string, f *File) error {
	data, err := Write(f)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// ToJSONMap converts an Image to the exact JSON map structure produced by
// wz-extract.mjs (for parity testing and tooling). relBase is the image's
// relative path prefix (e.g. "EmotionEffect.img").
func (img *Image) ToJSONMap(relBase string) map[string]any {
	if img == nil {
		return nil
	}
	return nodesToJSONMap(img.Children, relBase, "")
}

func nodesToJSONMap(children []*Node, relBase, prefix string) map[string]any {
	m := make(map[string]any, len(children))
	for _, c := range children {
		sub := c.Name
		if prefix != "" {
			sub = prefix + "/" + c.Name
		}
		m[c.Name] = nodeToJSONValue(c, relBase, sub)
	}
	return m
}

func nodeToJSONValue(n *Node, relBase, subPath string) any {
	switch n.Kind {
	case KindNull:
		return nil
	case KindInt16:
		return float64(n.Int16)
	case KindInt32:
		return float64(n.Int32)
	case KindInt64:
		return float64(n.Int64)
	case KindFloat32:
		return float64(n.Float32)
	case KindFloat64:
		return n.Float64
	case KindString:
		return n.Str
	case KindProperty:
		return nodesToJSONMap(n.Children, relBase, subPath)
	case KindVector:
		return []any{float64(n.Vec.X), float64(n.Vec.Y)}
	case KindConvex:
		arr := make([]any, len(n.Children))
		for i, ch := range n.Children {
			arr[i] = nodeToJSONValue(ch, relBase, fmt.Sprintf("%s/%d", subPath, i))
		}
		return arr
	case KindUOL:
		return map[string]any{"_uol": n.Str}
	case KindCanvas:
		m := nodesToJSONMap(n.Children, relBase, subPath)
		if n.Canvas != nil {
			m["_w"] = float64(n.Canvas.Width)
			m["_h"] = float64(n.Canvas.Height)
			m["_canvas"] = relBase + "/" + subPath + ".png"
		}
		return m
	case KindSound:
		ext := ".mp3"
		if n.Sound != nil && !n.Sound.IsMP3() {
			ext = ".wav"
		}
		var ms float64
		if n.Sound != nil {
			ms = float64(n.Sound.DurationMs)
		}
		return map[string]any{
			"_sound": relBase + "/" + subPath + ext,
			"_ms":    ms,
		}
	default:
		return nil
	}
}

// Equal reports whether two File trees have identical metadata, directory
// structure, and node values (ignoring header DataSize/Start differences and
// RawData vs Image representation differences when pixels match).
func Equal(a, b *File) error {
	if a == nil && b == nil {
		return nil
	}
	if a == nil || b == nil {
		return fmt.Errorf("one file is nil")
	}
	if a.Version != b.Version {
		return fmt.Errorf("version mismatch: %d vs %d", a.Version, b.Version)
	}
	if a.Copyright != b.Copyright {
		return fmt.Errorf("copyright mismatch: %q vs %q", a.Copyright, b.Copyright)
	}
	return equalDir("", a.Root, b.Root)
}

func equalDir(path string, a, b *Dir) error {
	if a == nil && b == nil {
		return nil
	}
	if a == nil || b == nil {
		return fmt.Errorf("%s: one dir is nil", path)
	}
	if a.Name != b.Name {
		return fmt.Errorf("%s: dir name mismatch: %q vs %q", path, a.Name, b.Name)
	}
	if len(a.Dirs) != len(b.Dirs) {
		return fmt.Errorf("%s: subdir count mismatch: %d vs %d", path, len(a.Dirs), len(b.Dirs))
	}
	for i := range a.Dirs {
		if err := equalDir(path+"/"+a.Dirs[i].Name, a.Dirs[i], b.Dirs[i]); err != nil {
			return err
		}
	}
	if len(a.Images) != len(b.Images) {
		return fmt.Errorf("%s: image count mismatch: %d vs %d", path, len(a.Images), len(b.Images))
	}
	for i := range a.Images {
		if err := equalImage(path+"/"+a.Images[i].Name, a.Images[i], b.Images[i]); err != nil {
			return err
		}
	}
	return nil
}

func equalImage(path string, a, b *Image) error {
	if a.Name != b.Name {
		return fmt.Errorf("%s: image name mismatch: %q vs %q", path, a.Name, b.Name)
	}
	return equalNodes(path, a.Children, b.Children)
}

func equalNodes(path string, a, b []*Node) error {
	if len(a) != len(b) {
		return fmt.Errorf("%s: child count mismatch: %d vs %d", path, len(a), len(b))
	}
	for i := range a {
		if err := equalNode(path+"/"+a[i].Name, a[i], b[i]); err != nil {
			return err
		}
	}
	return nil
}

func equalNode(path string, a, b *Node) error {
	if a.Name != b.Name {
		return fmt.Errorf("%s: name mismatch: %q vs %q", path, a.Name, b.Name)
	}
	if a.Kind != b.Kind {
		return fmt.Errorf("%s: kind mismatch: %v vs %v", path, a.Kind, b.Kind)
	}
	switch a.Kind {
	case KindNull:
		return nil
	case KindInt16:
		if a.Int16 != b.Int16 {
			return fmt.Errorf("%s: int16 mismatch: %d vs %d", path, a.Int16, b.Int16)
		}
	case KindInt32:
		if a.Int32 != b.Int32 {
			return fmt.Errorf("%s: int32 mismatch: %d vs %d", path, a.Int32, b.Int32)
		}
	case KindInt64:
		if a.Int64 != b.Int64 {
			return fmt.Errorf("%s: int64 mismatch: %d vs %d", path, a.Int64, b.Int64)
		}
	case KindFloat32:
		if math.Float32bits(a.Float32) != math.Float32bits(b.Float32) {
			return fmt.Errorf("%s: float32 mismatch: %v vs %v", path, a.Float32, b.Float32)
		}
	case KindFloat64:
		if math.Float64bits(a.Float64) != math.Float64bits(b.Float64) {
			return fmt.Errorf("%s: float64 mismatch: %v vs %v", path, a.Float64, b.Float64)
		}
	case KindString, KindUOL:
		if a.Str != b.Str {
			return fmt.Errorf("%s: string mismatch: %q vs %q", path, a.Str, b.Str)
		}
	case KindVector:
		if a.Vec != b.Vec {
			return fmt.Errorf("%s: vector mismatch: %+v vs %+v", path, a.Vec, b.Vec)
		}
	case KindProperty, KindConvex:
		return equalNodes(path, a.Children, b.Children)
	case KindCanvas:
		if err := equalNodes(path, a.Children, b.Children); err != nil {
			return err
		}
		if (a.Canvas == nil) != (b.Canvas == nil) {
			return fmt.Errorf("%s: canvas nil mismatch", path)
		}
		if a.Canvas != nil {
			if a.Canvas.Width != b.Canvas.Width || a.Canvas.Height != b.Canvas.Height || a.Canvas.Format != b.Canvas.Format {
				return fmt.Errorf("%s: canvas meta mismatch: (%dx%d fmt=%d) vs (%dx%d fmt=%d)",
					path, a.Canvas.Width, a.Canvas.Height, a.Canvas.Format,
					b.Canvas.Width, b.Canvas.Height, b.Canvas.Format)
			}
			if len(a.Canvas.RawData) > 0 && len(b.Canvas.RawData) > 0 && bytes.Equal(a.Canvas.RawData, b.Canvas.RawData) {
				return nil
			}
			imgA, errA := a.Canvas.Decode()
			imgB, errB := b.Canvas.Decode()
			if errA != nil || errB != nil {
				return fmt.Errorf("%s: canvas decode err: %v / %v", path, errA, errB)
			}
			if !bytes.Equal(imgA.Pix, imgB.Pix) {
				return fmt.Errorf("%s: canvas pixel mismatch", path)
			}
		}
	case KindSound:
		if (a.Sound == nil) != (b.Sound == nil) {
			return fmt.Errorf("%s: sound nil mismatch", path)
		}
		if a.Sound != nil {
			if a.Sound.DurationMs != b.Sound.DurationMs {
				return fmt.Errorf("%s: sound duration mismatch: %d vs %d", path, a.Sound.DurationMs, b.Sound.DurationMs)
			}
			if !bytes.Equal(a.Sound.WaveFormat, b.Sound.WaveFormat) {
				return fmt.Errorf("%s: sound WaveFormat mismatch", path)
			}
			if !bytes.Equal(a.Sound.Data, b.Sound.Data) {
				return fmt.Errorf("%s: sound Data mismatch", path)
			}
		}
	}
	return nil
}
