package wz

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"os"
	"strconv"
	"strings"
	"unicode/utf16"
)

// keyGMS is the 64 KiB GMS WZ XOR keystream used to decrypt/encrypt WZ strings
// and listWz-style canvas blocks. Loaded identically to loadKey() in
// wz-extract.mjs lines 27-44.
//
//go:embed key_gms.bin
var keyGMS []byte

// VersionHash computes the 32-bit version hash and 1-byte encrypted version
// header value (stored as uint16 LE at offset Start) for a WZ version number.
// Ports versionHash in wz-extract.mjs lines 199-204.
func VersionHash(version int) (hash uint32, enc uint16) {
	s := strconv.Itoa(version)
	var h uint32
	for i := 0; i < len(s); i++ {
		h = h*32 + uint32(s[i]) + 1
	}
	e := uint16((0xff ^ (h >> 24) ^ ((h >> 16) & 0xff) ^ ((h >> 8) & 0xff) ^ (h & 0xff)) & 0xff)
	return h, e
}

// decodeOffset unobfuscates a directory entry's 32-bit file offset field.
// Ports WzFile._offset in wz-extract.mjs lines 214-221.
func decodeOffset(fieldPos, start, hash, stored uint32) uint32 {
	h := ^(fieldPos - start)
	h *= hash
	h -= 0x581c3f6d
	s := h & 0x1f
	h = bits.RotateLeft32(h, int(s))
	return (h ^ stored) + start*2
}

// binReader is a bounds-checked little-endian cursor over a WZ archive buffer.
// Ports class Reader in wz-extract.mjs lines 143-196.
type binReader struct {
	b     []byte
	pos   int
	start uint32
}

func (r *binReader) check(n int) error {
	if n < 0 || r.pos < 0 || r.pos+n > len(r.b) {
		return fmt.Errorf("wz: unexpected EOF at offset %d (need %d bytes, len %d)", r.pos, n, len(r.b))
	}
	return nil
}

func (r *binReader) skip(n int) error {
	if err := r.check(n); err != nil {
		return err
	}
	r.pos += n
	return nil
}

func (r *binReader) u8() (uint8, error) {
	if err := r.check(1); err != nil {
		return 0, err
	}
	v := r.b[r.pos]
	r.pos++
	return v, nil
}

func (r *binReader) i8() (int8, error) {
	v, err := r.u8()
	return int8(v), err
}

func (r *binReader) u16() (uint16, error) {
	if err := r.check(2); err != nil {
		return 0, err
	}
	v := binary.LittleEndian.Uint16(r.b[r.pos : r.pos+2])
	r.pos += 2
	return v, nil
}

func (r *binReader) i16() (int16, error) {
	v, err := r.u16()
	return int16(v), err
}

func (r *binReader) u32() (uint32, error) {
	if err := r.check(4); err != nil {
		return 0, err
	}
	v := binary.LittleEndian.Uint32(r.b[r.pos : r.pos+4])
	r.pos += 4
	return v, nil
}

func (r *binReader) i32() (int32, error) {
	v, err := r.u32()
	return int32(v), err
}

func (r *binReader) i64() (int64, error) {
	if err := r.check(8); err != nil {
		return 0, err
	}
	v := int64(binary.LittleEndian.Uint64(r.b[r.pos : r.pos+8]))
	r.pos += 8
	return v, nil
}

func (r *binReader) f32() (float32, error) {
	v, err := r.u32()
	if err != nil {
		return 0, err
	}
	return math.Float32frombits(v), nil
}

func (r *binReader) f64() (float64, error) {
	if err := r.check(8); err != nil {
		return 0, err
	}
	v := binary.LittleEndian.Uint64(r.b[r.pos : r.pos+8])
	r.pos += 8
	return math.Float64frombits(v), nil
}

func (r *binReader) copyBytes(n int) ([]byte, error) {
	if err := r.check(n); err != nil {
		return nil, err
	}
	out := make([]byte, n)
	copy(out, r.b[r.pos:r.pos+n])
	r.pos += n
	return out, nil
}

// cint reads a WZ compressed 32-bit signed integer.
// Ports Reader.cint in wz-extract.mjs line 155.
func (r *binReader) cint() (int32, error) {
	v, err := r.i8()
	if err != nil {
		return 0, err
	}
	if v == -128 {
		return r.i32()
	}
	return int32(v), nil
}

// clong reads a WZ compressed 64-bit signed integer.
// Ports Reader.clong in wz-extract.mjs line 156.
func (r *binReader) clong() (int64, error) {
	v, err := r.i8()
	if err != nil {
		return 0, err
	}
	if v == -128 {
		return r.i64()
	}
	return int64(v), nil
}

// str reads and decrypts a WZ encrypted string (UTF-16LE when s > 0, single-byte
// Latin-1 when s < 0, empty when s == 0).
// Ports Reader.str in wz-extract.mjs lines 158-186.
func (r *binReader) str() (string, error) {
	s, err := r.i8()
	if err != nil {
		return "", err
	}
	if s == 0 {
		return "", nil
	}
	if s > 0 { // UTF-16LE (wz-extract.mjs lines 161-171)
		length := int(s)
		if s == 127 {
			v, err := r.i32()
			if err != nil {
				return "", err
			}
			length = int(v)
		}
		if length < 0 {
			return "", fmt.Errorf("wz: negative UTF-16 string length %d", length)
		}
		if err := r.check(length * 2); err != nil {
			return "", err
		}
		if length*2 > len(keyGMS) {
			return "", fmt.Errorf("wz: UTF-16 string length %d exceeds key length", length)
		}
		units := make([]uint16, length)
		var mask uint16 = 0xaaaa
		for i := 0; i < length; i++ {
			raw := binary.LittleEndian.Uint16(r.b[r.pos : r.pos+2])
			r.pos += 2
			k := uint16(keyGMS[i*2]) | (uint16(keyGMS[i*2+1]) << 8)
			units[i] = raw ^ mask ^ k
			mask++
		}
		return string(utf16.Decode(units)), nil
	}

	// Single-byte ASCII / Latin-1 (wz-extract.mjs lines 172-179)
	length := -int(s)
	if s == -128 {
		v, err := r.i32()
		if err != nil {
			return "", err
		}
		length = int(v)
	}
	if length < 0 {
		return "", fmt.Errorf("wz: negative ASCII string length %d", length)
	}
	if err := r.check(length); err != nil {
		return "", err
	}
	if length > len(keyGMS) {
		return "", fmt.Errorf("wz: ASCII string length %d exceeds key length", length)
	}
	var sb strings.Builder
	sb.Grow(length)
	var mask byte = 0xaa
	for i := 0; i < length; i++ {
		ch := r.b[r.pos] ^ mask ^ keyGMS[i]
		r.pos++
		mask++
		// Rune conversion matches JS String.fromCharCode(ch) for 0x00..0xFF.
		sb.WriteRune(rune(ch))
	}
	return sb.String(), nil
}

// strAt reads a WZ encrypted string at an absolute byte offset, restoring r.pos.
// Ports Reader.strAt in wz-extract.mjs line 187.
func (r *binReader) strAt(off int) (string, error) {
	if off < 0 || off >= len(r.b) {
		return "", fmt.Errorf("wz: string offset %d out of range [0, %d)", off, len(r.b))
	}
	save := r.pos
	r.pos = off
	s, err := r.str()
	r.pos = save
	return s, err
}

// strBlock reads an .img string block: inline (0x00 / 0x73) or offset reference
// (0x01 / 0x1B) relative to imgOff.
// Ports Reader.strBlock in wz-extract.mjs lines 189-194.
func (r *binReader) strBlock(imgOff int) (string, error) {
	t, err := r.u8()
	if err != nil {
		return "", err
	}
	switch t {
	case 0x00, 0x73:
		return r.str()
	case 0x01, 0x1b:
		rel, err := r.i32()
		if err != nil {
			return "", err
		}
		return r.strAt(imgOff + int(rel))
	default:
		return "", fmt.Errorf("wz: bad string block 0x%02x @%d", t, r.pos-1)
	}
}

// rawDirEntry holds one decoded entry from a WZ directory table.
type rawDirEntry struct {
	typ      uint8 // 3 = dir, 4 = img
	name     string
	size     int32
	checksum int32
	offset   uint32
}

// maxDepth is how deep directories may nest, and separately the properties of an image,
// so that a crafted file cannot overflow the stack. The v83 files stay under 10.
const maxDepth = 128

// rawArchive is the internal container reader corresponding to class WzFile
// in wz-extract.mjs lines 206-256.
type rawArchive struct {
	buf       []byte
	start     uint32
	dataSize  uint64
	copyright string
	enc       uint16
	version   int
	hash      uint32
}

// Open reads and parses a WZ (PKG1) file from disk.
func Open(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Read(data)
}

// Read parses a complete WZ (PKG1) archive from a byte slice into a typed tree.
// Header parsing, version detection, directory walking, and .img property parsing
// mirror WzFile and ImgExtractor in wz-extract.mjs lines 206-369.
func Read(data []byte) (*File, error) {
	a, err := parseArchive(data)
	if err != nil {
		return nil, err
	}
	root, err := a.walkDir("", int(a.start)+2, 0, make(map[int]bool))
	if err != nil {
		return nil, err
	}
	return &File{
		Copyright: a.copyright,
		Version:   a.version,
		Start:     a.start,
		DataSize:  a.dataSize,
		Root:      root,
	}, nil
}

// parseArchive parses the PKG1 header and auto-detects the WZ version hash.
// Ports WzFile constructor and _detectVersion in wz-extract.mjs lines 206-236.
func parseArchive(data []byte) (*rawArchive, error) {
	if len(data) < 18 {
		return nil, fmt.Errorf("wz: file too short (%d bytes)", len(data))
	}
	if string(data[:4]) != Magic {
		return nil, fmt.Errorf("wz: not PKG1 (got %q)", string(data[:4]))
	}
	dataSize := binary.LittleEndian.Uint64(data[4:12])
	start := binary.LittleEndian.Uint32(data[12:16])
	if start < 16 || int(start)+2 > len(data) {
		return nil, fmt.Errorf("wz: invalid header start offset %d (len %d)", start, len(data))
	}
	rawCopy := data[16:start]
	if nul := bytes.IndexByte(rawCopy, 0); nul >= 0 {
		rawCopy = rawCopy[:nul]
	}
	enc := binary.LittleEndian.Uint16(data[start : start+2])

	a := &rawArchive{
		buf:       data,
		start:     start,
		dataSize:  dataSize,
		copyright: string(rawCopy),
		enc:       enc,
	}
	if err := a.detectVersion(); err != nil {
		return nil, err
	}
	return a, nil
}

// detectVersion scans version numbers 1..999 for a hash matching the encrypted
// header byte and producing valid directory/img offsets.
// Ports WzFile._detectVersion in wz-extract.mjs lines 222-236.
func (a *rawArchive) detectVersion() error {
	for v := 1; v < 1000; v++ {
		h, enc := VersionHash(v)
		if enc != a.enc {
			continue
		}
		a.hash = h
		entries, err := a.readDir(int(a.start) + 2)
		if err != nil {
			continue
		}
		valid := true
		for _, e := range entries {
			if e.offset == 0 || int(e.offset) >= len(a.buf) {
				valid = false
				break
			}
			if e.typ == 4 && a.buf[e.offset] != 0x73 {
				valid = false
				break
			}
			if e.typ == 3 {
				subEntries, err := a.readDir(int(e.offset))
				if err != nil {
					valid = false
					break
				}
				for _, se := range subEntries {
					if se.offset == 0 || int(se.offset) >= len(a.buf) {
						valid = false
						break
					}
				}
				if !valid {
					break
				}
			}
		}
		if valid {
			a.version = v
			return nil
		}
	}
	return fmt.Errorf("wz: could not detect WZ version (enc=0x%04x)", a.enc)
}

// readDir reads a single directory table at absolute byte offset off.
// Ports WzFile.readDir in wz-extract.mjs lines 237-256.
func (a *rawArchive) readDir(off int) ([]rawDirEntry, error) {
	r := &binReader{b: a.buf, pos: off, start: a.start}
	count, err := r.cint()
	if err != nil {
		return nil, err
	}
	if count < 0 || count > 100000 {
		return nil, fmt.Errorf("wz: bad dir count %d @%d", count, off)
	}
	out := make([]rawDirEntry, 0, count)
	for i := int32(0); i < count; i++ {
		typ, err := r.u8()
		if err != nil {
			return nil, err
		}
		var name string
		switch typ {
		case 1:
			// Unused/placeholder entry (10 bytes), skipped in wz-extract.mjs line 243.
			if err := r.skip(10); err != nil {
				return nil, err
			}
			continue
		case 2:
			// Offset-referenced directory entry relative to header Start (wz-extract.mjs lines 244-248).
			ref, err := r.i32()
			if err != nil {
				return nil, err
			}
			target := int(a.start) + int(ref)
			if target < 0 || target >= len(a.buf) {
				return nil, fmt.Errorf("wz: dir type-2 ref %d out of range", target)
			}
			save := r.pos
			r.pos = target
			typ, err = r.u8()
			if err != nil {
				return nil, err
			}
			if typ != 3 && typ != 4 {
				return nil, fmt.Errorf("wz: bad referenced dir entry type %d", typ)
			}
			name, err = r.str()
			if err != nil {
				return nil, err
			}
			r.pos = save
		case 3, 4:
			name, err = r.str()
			if err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("wz: bad dir entry type %d @%d", typ, r.pos-1)
		}

		size, err := r.cint()
		if err != nil {
			return nil, err
		}
		checksum, err := r.cint()
		if err != nil {
			return nil, err
		}
		fieldPos := uint32(r.pos)
		stored, err := r.u32()
		if err != nil {
			return nil, err
		}
		offset := decodeOffset(fieldPos, a.start, a.hash, stored)
		out = append(out, rawDirEntry{
			typ:      typ,
			name:     name,
			size:     size,
			checksum: checksum,
			offset:   offset,
		})
	}
	return out, nil
}

// walkDir reads the directory at off and all below it. seen has the offsets of the
// directories read so far: one that comes up again is a loop, or a copy that could make
// a small file expand without end, so it is an error. wz-extract.mjs has no such checks.
func (a *rawArchive) walkDir(name string, off, depth int, seen map[int]bool) (*Dir, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("wz: directories nested deeper than %d", maxDepth)
	}
	if seen[off] {
		return nil, fmt.Errorf("wz: directory @%d is listed twice", off)
	}
	seen[off] = true
	entries, err := a.readDir(off)
	if err != nil {
		return nil, err
	}
	dir := &Dir{Name: name}
	for _, e := range entries {
		switch e.typ {
		case 3:
			sub, err := a.walkDir(e.name, int(e.offset), depth+1, seen)
			if err != nil {
				return nil, fmt.Errorf("dir %s: %w", e.name, err)
			}
			dir.Dirs = append(dir.Dirs, sub)
		case 4:
			img, err := a.parseImage(e.name, int(e.offset))
			if err != nil {
				return nil, fmt.Errorf("img %s: %w", e.name, err)
			}
			dir.Images = append(dir.Images, img)
		}
	}
	return dir, nil
}

// imgParser parses one .img section into a typed property tree.
// Ports class ImgExtractor in wz-extract.mjs lines 260-369.
type imgParser struct {
	r      binReader
	imgOff int
	depth  int // of nested ext calls
}

func (a *rawArchive) parseImage(name string, imgOff int) (*Image, error) {
	p := &imgParser{
		r:      binReader{b: a.buf, pos: imgOff, start: a.start},
		imgOff: imgOff,
	}
	typ, err := p.r.strBlock(p.imgOff)
	if err != nil {
		return nil, err
	}
	if typ != "Property" {
		return nil, fmt.Errorf("wz: img root is %q, want Property", typ)
	}
	if err := p.r.skip(2); err != nil {
		return nil, err
	}
	children, err := p.props("")
	if err != nil {
		return nil, err
	}
	return &Image{Name: name, Children: children}, nil
}

// props parses a WZ property list.
// Ports ImgExtractor.props in wz-extract.mjs lines 272-298.
func (p *imgParser) props(pathPrefix string) ([]*Node, error) {
	count, err := p.r.cint()
	if err != nil {
		return nil, err
	}
	if count < 0 {
		return nil, fmt.Errorf("wz: negative property count %d at %s", count, pathPrefix)
	}
	children := make([]*Node, 0, count)
	for i := int32(0); i < count; i++ {
		name, err := p.r.strBlock(p.imgOff)
		if err != nil {
			return nil, err
		}
		t, err := p.r.u8()
		if err != nil {
			return nil, err
		}
		sub := name
		if pathPrefix != "" {
			sub = pathPrefix + "/" + name
		}

		var node *Node
		switch t {
		case 0: // Null
			node = &Node{Name: name, Kind: KindNull}
		case 2, 11: // Int16
			v, err := p.r.i16()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", sub, err)
			}
			node = &Node{Name: name, Kind: KindInt16, Int16: v}
		case 3, 19: // Compressed Int32
			v, err := p.r.cint()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", sub, err)
			}
			node = &Node{Name: name, Kind: KindInt32, Int32: v}
		case 20: // Compressed Int64
			v, err := p.r.clong()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", sub, err)
			}
			node = &Node{Name: name, Kind: KindInt64, Int64: v}
		case 4: // Compressed Float32 (0x80 followed by f32, else 0)
			tag, err := p.r.u8()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", sub, err)
			}
			var v float32
			if tag == 0x80 {
				v, err = p.r.f32()
				if err != nil {
					return nil, fmt.Errorf("%s: %w", sub, err)
				}
			}
			node = &Node{Name: name, Kind: KindFloat32, Float32: v}
		case 5: // Float64
			v, err := p.r.f64()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", sub, err)
			}
			node = &Node{Name: name, Kind: KindFloat64, Float64: v}
		case 8: // String
			v, err := p.r.strBlock(p.imgOff)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", sub, err)
			}
			node = &Node{Name: name, Kind: KindString, Str: v}
		case 9: // Extended property
			extLen, err := p.r.u32()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", sub, err)
			}
			end := p.r.pos + int(extLen)
			if end < p.r.pos || end > len(p.r.b) {
				return nil, fmt.Errorf("wz: extended property length %d exceeds buffer at %s", extLen, sub)
			}
			node, err = p.ext(name, sub)
			if err != nil {
				return nil, err
			}
			p.r.pos = end
		default:
			return nil, fmt.Errorf("wz: unknown prop type %d at %s", t, sub)
		}
		children = append(children, node)
	}
	return children, nil
}

// ext parses an extended property payload (tag 9).
// Ports ImgExtractor.ext in wz-extract.mjs lines 299-311.
func (p *imgParser) ext(name, pathPrefix string) (*Node, error) {
	if p.depth >= maxDepth {
		return nil, fmt.Errorf("wz: properties nested deeper than %d", maxDepth)
	}
	p.depth++
	defer func() { p.depth-- }()

	typ, err := p.r.strBlock(p.imgOff)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	switch typ {
	case "Property":
		if err := p.r.skip(2); err != nil {
			return nil, fmt.Errorf("%s: %w", pathPrefix, err)
		}
		children, err := p.props(pathPrefix)
		if err != nil {
			return nil, err
		}
		return &Node{Name: name, Kind: KindProperty, Children: children}, nil

	case "Shape2D#Vector2D":
		x, err := p.r.cint()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pathPrefix, err)
		}
		y, err := p.r.cint()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pathPrefix, err)
		}
		return &Node{Name: name, Kind: KindVector, Vec: Vector{X: x, Y: y}}, nil

	case "Shape2D#Convex2D":
		n, err := p.r.cint()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pathPrefix, err)
		}
		if n < 0 {
			return nil, fmt.Errorf("wz: negative convex count %d at %s", n, pathPrefix)
		}
		items := make([]*Node, 0, n)
		for i := int32(0); i < n; i++ {
			itemPath := fmt.Sprintf("%s/%d", pathPrefix, i)
			child, err := p.ext(strconv.Itoa(int(i)), itemPath)
			if err != nil {
				return nil, err
			}
			items = append(items, child)
		}
		return &Node{Name: name, Kind: KindConvex, Children: items}, nil

	case "UOL":
		if err := p.r.skip(1); err != nil {
			return nil, fmt.Errorf("%s: %w", pathPrefix, err)
		}
		target, err := p.r.strBlock(p.imgOff)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pathPrefix, err)
		}
		return &Node{Name: name, Kind: KindUOL, Str: target}, nil

	case "Canvas":
		return p.canvas(name, pathPrefix)

	case "Sound_DX8":
		return p.sound(name, pathPrefix)

	default:
		return nil, fmt.Errorf("wz: unknown ext type %q at %s", typ, pathPrefix)
	}
}

// canvas parses a WZ Canvas extended property.
// Ports ImgExtractor.canvas in wz-extract.mjs lines 312-335.
func (p *imgParser) canvas(name, pathPrefix string) (*Node, error) {
	if err := p.r.skip(1); err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	hasChildren, err := p.r.u8()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	var children []*Node
	if hasChildren == 1 {
		if err := p.r.skip(2); err != nil {
			return nil, fmt.Errorf("%s: %w", pathPrefix, err)
		}
		children, err = p.props(pathPrefix)
		if err != nil {
			return nil, err
		}
	}
	w, err := p.r.cint()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	h, err := p.r.cint()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	fmt1, err := p.r.cint()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	fmt2, err := p.r.u8()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	if err := p.r.skip(4); err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	rawLen, err := p.r.i32()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	rawLen--
	if rawLen < 0 {
		return nil, fmt.Errorf("wz: negative canvas data length %d at %s", rawLen, pathPrefix)
	}
	if err := p.r.skip(1); err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	rawData, err := p.r.copyBytes(int(rawLen))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	return &Node{
		Name:     name,
		Kind:     KindCanvas,
		Children: children,
		Canvas: &Canvas{
			Width:   w,
			Height:  h,
			Format:  fmt1 + int32(fmt2),
			Format2: fmt2,
			RawData: rawData,
		},
	}, nil
}

// sound parses a WZ Sound_DX8 extended property.
// Ports ImgExtractor.sound in wz-extract.mjs lines 336-369.
func (p *imgParser) sound(name, pathPrefix string) (*Node, error) {
	if err := p.r.skip(1); err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	dataLen, err := p.r.cint()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	if dataLen < 0 {
		return nil, fmt.Errorf("wz: negative sound data length %d at %s", dataLen, pathPrefix)
	}
	ms, err := p.r.cint()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	header, err := p.r.copyBytes(51)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	fmtLen, err := p.r.u8()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	wfx, err := p.r.copyBytes(int(fmtLen))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	data, err := p.r.copyBytes(int(dataLen))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pathPrefix, err)
	}
	return &Node{
		Name: name,
		Kind: KindSound,
		Sound: &Sound{
			DurationMs: ms,
			Header:     header,
			WaveFormat: wfx,
			Data:       data,
		},
	}, nil
}
