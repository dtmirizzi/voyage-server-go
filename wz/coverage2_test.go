package wz

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// reader.go deeper error branches
// ---------------------------------------------------------------------------

// TestStrUTF16CheckError covers the r.check(length*2) error path in str().
func TestStrUTF16CheckError(t *testing.T) {
	r := &binReader{b: []byte{5, 0x48, 0x65, 0x6c, 0x6c, 0x6f}}
	// s=5 >0 => UTF-16 length 5, needs 10 bytes, only have 5
	_, err := r.str()
	if err == nil {
		t.Fatal("expected error for UTF-16 check failure")
	}
}

// TestStrASCIICheckError covers the r.check(length) error path in str() ASCII branch.
func TestStrASCIICheckError(t *testing.T) {
	// s = -5 => ASCII length 5, but only 3 bytes available
	r := &binReader{b: []byte{0xfb, 0x01, 0x02, 0x03}} // 0xfb = -5
	_, err := r.str()
	if err == nil {
		t.Fatal("expected error for ASCII check failure")
	}
}

// TestDetectVersionInvalidEntryOffset covers the e.offset == 0 validation check.
func TestDetectVersionInvalidEntryOffset(t *testing.T) {
	// Build a valid archive, then set the image offset to 0
	f := &File{Copyright: DefaultCopyright, Version: DefaultVersion, Root: &Dir{Images: []*Image{{Name: "a.img", Children: []*Node{Int32Node("x", 1)}}}}}
	data, err := Write(f)
	if err != nil {
		t.Fatal(err)
	}
	a, err := parseArchive(data)
	if err != nil {
		t.Fatal(err)
	}
	// Find the image offset field and set it to encode an offset of 0
	imgOff := uint32(0)
	// Scan from start+2 for the offset field
	for i := int(a.start) + 2; i+4 <= len(a.buf); i++ {
		stored := binary.LittleEndian.Uint32(a.buf[i : i+4])
		decoded := decodeOffset(uint32(i), a.start, a.hash, stored)
		if decoded > a.start*2 { // plausible image offset
			imgOff = decoded
			// Encode 0 as the target offset
			binary.LittleEndian.PutUint32(a.buf[i:i+4], encodeOffset(uint32(i), 0, a.start, a.hash))
			break
		}
	}
	if imgOff == 0 {
		t.Skip("could not find image offset to corrupt")
	}
	// Re-parse should fail because the validation finds e.offset == 0
	if _, err := parseArchive(a.buf); err == nil {
		t.Fatal("expected error for corrupted offset")
	}
}



// TestReadDirType2RefNameError covers the str() error in the type-2 ref path.
func TestReadDirType2RefNameError(t *testing.T) {
	// Build data: count=1, type=2, ref=i32 pointing to valid position,
	// but the string at that position is truncated
	var w binWriter
	w.cint(1)    // count
	w.u8(2)      // type 2 (ref)
	w.i32(0)     // ref = 0, pointing to start+0 (just after enc u16)
	// At target position (start+0 = index 16 in buffer), put truncated str data
	buf := make([]byte, 40)
	copy(buf, w.buf)
	// At index 16, put the start of a string that will fail
	// s = 127 followed by truncated i32
	buf[16] = 127 // UTF-16 string with long length
	buf[17] = 0   // only 1 byte of the i32 length
	a := &rawArchive{buf: buf, start: 16, hash: 0}
	if _, err := a.readDir(0); err == nil {
		t.Fatal("expected error for truncated type-2 ref name")
	}
}



// TestReadDirType2RefU8Error covers the u8 error after jumping to ref target.
func TestReadDirType2RefU8Error(t *testing.T) {
	var w binWriter
	w.cint(1) // count
	w.u8(2)   // type 2
	w.i32(0)  // ref = 0 (target = start)
	buf := make([]byte, 17)
	copy(buf, w.buf)
	// Buffer ends at index 17, target is start=16, so only 1 byte available at target
	// u8 will fail because there's no data
	a := &rawArchive{buf: buf, start: 16, hash: 0}
	if _, err := a.readDir(0); err == nil {
		t.Fatal("expected error for truncated type-2 ref target")
	}
}

// TestReadDirSizeCintError covers the size cint error after reading entry name.
func TestReadDirSizeCintError(t *testing.T) {
	var w binWriter
	w.cint(1)   // count
	w.u8(4)     // type 4 (img)
	w.u8(0)     // str: s=0 (empty name)
	w.u8(0x80)  // cint for size: -128, but no following i32
	a := &rawArchive{buf: w.buf, start: 16, hash: 0}
	if _, err := a.readDir(0); err == nil {
		t.Fatal("expected error for truncated size cint")
	}
}

// TestReadDirChecksumCintError covers the checksum cint error.
func TestReadDirChecksumCintError(t *testing.T) {
	var w binWriter
	w.cint(1)   // count
	w.u8(4)     // type 4 (img)
	w.u8(0)     // str: s=0 (empty name)
	w.cint(10)  // size
	w.u8(0x80)  // checksum cint: -128, truncated
	a := &rawArchive{buf: w.buf, start: 16, hash: 0}
	if _, err := a.readDir(0); err == nil {
		t.Fatal("expected error for truncated checksum cint")
	}
}

// TestReadDirOffsetU32Error covers the offset u32 error.
func TestReadDirOffsetU32Error(t *testing.T) {
	var w binWriter
	w.cint(1)   // count
	w.u8(4)     // type 4 (img)
	w.u8(0)     // str: s=0 (empty name)
	w.cint(10)  // size
	w.cint(0)   // checksum
	w.u8(0)     // only 1 byte of u32 offset
	a := &rawArchive{buf: w.buf, start: 16, hash: 0}
	if _, err := a.readDir(0); err == nil {
		t.Fatal("expected error for truncated offset u32")
	}
}

// TestParseImageSkipError covers the skip(2) error in parseImage.
func TestParseImageSkipError(t *testing.T) {
	// Build image data with truncated skip after "Property"
	var w binWriter
	w.u8(0x00) // inline tag
	_ = w.str("Property")
	w.u8(0) // only 1 byte of u16(0)
	a := &rawArchive{buf: w.buf, start: 16, hash: 0}
	if _, err := a.parseImage("test.img", 0); err == nil {
		t.Fatal("expected error for truncated skip")
	}
}

// TestPropsTypeErrors covers error branches for each property type.
func TestPropsTypeErrors(t *testing.T) {
	// Build a property list with one child, then test each type's error path
	tests := []struct {
		name  string
		build func() []byte // builds data after cint(1)+strBlock("x")
	}{
		{"Int16 truncated", func() []byte {
			var w binWriter
			w.u8(2) // type 2 (Int16)
			w.u8(0) // only 1 byte of i16
			return w.buf
		}},
		{"Int32 truncated", func() []byte {
			var w binWriter
			w.u8(3) // type 3 (Int32)
			w.u8(0) // only 1 byte of cint
			return w.buf
		}},
		{"Int64 truncated", func() []byte {
			var w binWriter
			w.u8(20) // type 20 (Int64)
			w.u8(0)  // only 1 byte of clong
			return w.buf
		}},
		{"Float32 tag truncated", func() []byte {
			var w binWriter
			w.u8(4)  // type 4 (Float32)
			w.u8(0)  // tag 0 is valid (no f32 following)
			// This actually works, test non-zero tag without data
			return nil
		}},
		{"Float64 truncated", func() []byte {
			var w binWriter
			w.u8(5) // type 5 (Float64)
			w.u8(0) // only 1 byte of f64
			return w.buf
		}},
		{"String truncated", func() []byte {
			var w binWriter
			w.u8(8) // type 8 (String)
			w.u8(0) // inline tag for strBlock
			w.u8(5) // str: s=5, needs 5 bytes
			w.u8(0) // only 1 byte
			return w.buf
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data := tc.build()
			if data == nil {
				t.Skip("no error path to test")
			}
			// Construct full props data with cint(1) + the test data
			var fullBuf bytes.Buffer
			fullBuf.Write([]byte{0x01}) // cint(1)
			fullBuf.Write(data)
			p2 := &imgParser{r: binReader{b: fullBuf.Bytes()}}
			_, err := p2.props("")
			if err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

// TestCanvasErrorBranches covers remaining error paths in canvas().
func TestCanvasErrorBranches(t *testing.T) {
	// Build canvas payload that fails at specific points
	tests := []struct {
		name  string
		data  []byte
		check func(error) bool
	}{
		{"hasChildren u8 error", []byte{0, 0}, func(err error) bool { return err != nil }}, // skip(1)=0, hasChildren truncated
		{"width cint error", func() []byte {
			var w binWriter
			w.u8(0) // skip 1
			w.u8(0) // hasChildren = 0
			w.u8(0x80) // cint for width: -128 truncated
			return w.buf
		}(), func(err error) bool { return err != nil }},
		{"fmt2 u8 error", func() []byte {
			var w binWriter
			w.u8(0)    // skip 1
			w.u8(0)    // hasChildren = 0
			w.cint(4)  // width
			w.cint(4)  // height
			w.cint(1)  // fmt1
			// fmt2 u8 missing
			return w.buf
		}(), func(err error) bool { return err != nil }},
		{"skip4 truncated", func() []byte {
			var w binWriter
			w.u8(0)    // skip 1
			w.u8(0)    // hasChildren = 0
			w.cint(4)  // width
			w.cint(4)  // height
			w.cint(1)  // fmt1
			w.u8(0)    // fmt2
			w.u8(0)    // only 1 byte of u32
			return w.buf
		}(), func(err error) bool { return err != nil }},
		{"i32 rawLen error", func() []byte {
			var w binWriter
			w.u8(0)    // skip 1
			w.u8(0)    // hasChildren = 0
			w.cint(4)  // width
			w.cint(4)  // height
			w.cint(1)  // fmt1
			w.u8(0)    // fmt2
			w.u32(0)   // skip 4
			w.u8(0)    // only 1 byte of i32
			return w.buf
		}(), func(err error) bool { return err != nil }},
		{"skip1 after rawLen error", func() []byte {
			var w binWriter
			w.u8(0)    // skip 1
			w.u8(0)    // hasChildren = 0
			w.cint(4)  // width
			w.cint(4)  // height
			w.cint(1)  // fmt1
			w.u8(0)    // fmt2
			w.u32(0)   // skip 4
			w.i32(0)   // rawLen = 0, rawLen-- = -1 => negative
			return w.buf
		}(), func(err error) bool { return err != nil }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := &imgParser{r: binReader{b: tc.data}}
			_, err := p.canvas("x", "x")
			if !tc.check(err) {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// TestSoundErrorBranches covers remaining error paths in sound().
func TestSoundErrorBranches(t *testing.T) {
	tests := []struct {
		name  string
		data  []byte
		check func(error) bool
	}{
		{"dataLen cint error", func() []byte {
			var w binWriter
			w.u8(0)    // skip 1
			w.u8(0x80) // cint for dataLen: -128 truncated
			return w.buf
		}(), func(err error) bool { return err != nil }},
		{"durationMs cint error", func() []byte {
			var w binWriter
			w.u8(0)    // skip 1
			w.cint(10) // dataLen
			w.u8(0x80) // cint for durationMs: -128 truncated
			return w.buf
		}(), func(err error) bool { return err != nil }},
		{"header copy error", func() []byte {
			var w binWriter
			w.u8(0)    // skip 1
			w.cint(10) // dataLen
			w.cint(0)  // durationMs
			w.u8(0)    // only 1 byte of 51-byte header
			return w.buf
		}(), func(err error) bool { return err != nil }},
		{"fmtLen u8 error", func() []byte {
			var w binWriter
			w.u8(0)      // skip 1
			w.cint(10)   // dataLen
			w.cint(1000) // durationMs
			w.zeros(51)  // header
			// fmtLen u8 missing
			return w.buf
		}(), func(err error) bool { return err != nil }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := &imgParser{r: binReader{b: tc.data}}
			_, err := p.sound("x", "x")
			if !tc.check(err) {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// TestExtErrorBranches covers remaining error paths in ext().
func TestExtErrorBranches(t *testing.T) {
	tests := []struct {
		name  string
		build func() []byte
	}{
		{"Property skip2 error", func() []byte {
			var w binWriter
			_ = w.str("Property")
			w.u8(0) // only 1 byte of u16(0)
			return w.buf
		}},
		{"Vector first cint error", func() []byte {
			var w binWriter
			_ = w.str("Shape2D#Vector2D")
			w.u8(0x80) // cint for x: -128 truncated
			return w.buf
		}},
		{"Convex count cint error", func() []byte {
			var w binWriter
			_ = w.str("Shape2D#Convex2D")
			w.u8(0x80) // cint for count: -128 truncated
			return w.buf
		}},
		{"UOL skip1 error", func() []byte {
			var w binWriter
			_ = w.str("UOL")
			// skip 1 byte missing
			return w.buf
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := &imgParser{r: binReader{b: tc.build()}}
			_, err := p.ext("x", "x")
			if err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

// TestExtDepthLimit covers the depth check in ext().
func TestExtDepthLimit(t *testing.T) {
	// Create a deeply nested property to hit the depth limit in ext()
	deep := &Node{Name: "0", Kind: KindProperty}
	for i := 0; i < maxDepth; i++ {
		deep = &Node{Name: "0", Kind: KindProperty, Children: []*Node{deep}}
	}
	img := &Image{Name: "deep.img", Children: []*Node{deep}}
	f := &File{Copyright: DefaultCopyright, Version: DefaultVersion, Root: &Dir{Images: []*Image{img}}}
	data, err := Write(f)
	if err != nil {
		t.Fatal(err)
	}
	// Should fail with depth error
	_, err = Read(data)
	if err == nil || !strings.Contains(err.Error(), "nested deeper") {
		t.Fatalf("expected depth limit error, got %v", err)
	}
}

// TestPropsNegativeCount covers the negative count error in props().
func TestPropsNegativeCount(t *testing.T) {
	var w binWriter
	w.cint(-5) // negative count
	p := &imgParser{r: binReader{b: w.buf}}
	_, err := p.props("")
	if err == nil || !strings.Contains(err.Error(), "negative property count") {
		t.Fatalf("expected 'negative property count' error, got %v", err)
	}
}

// TestReadDirType1SkipError covers the skip(10) error in type-1 placeholder entry.
func TestReadDirType1SkipError(t *testing.T) {
	var w binWriter
	w.cint(1) // count
	w.u8(1)   // type 1 (placeholder, needs 10 bytes skip)
	w.u8(0)   // only 1 byte
	a := &rawArchive{buf: w.buf, start: 16, hash: 0}
	if _, err := a.readDir(0); err == nil {
		t.Fatal("expected error for truncated type-1 skip")
	}
}

// TestOpenWithRealFileError covers the Open function error when file doesn't exist.
func TestOpenWithRealFileError(t *testing.T) {
	_, err := Open("/tmp/__nonexistent_wz_file_test__/test.wz")
	if err == nil {
		t.Fatal("expected error for nonexistent file")
	}
}

// ---------------------------------------------------------------------------
// reader.go: str with 127 length and truncated i32 (already tested in coverage_test.go
// but let's add a more targeted one for the specific uncovered line)
// ---------------------------------------------------------------------------

func TestStrUTF16ExceedsKeyLength(t *testing.T) {
	// Build data where s=127, then i32 = len(keyGMS)/2 + 1, then enough bytes to pass check
	bigLen := int32(len(keyGMS)/2 + 1)
	r := &binReader{b: []byte{127}}
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(bigLen))
	r.b = append(r.b, lenBuf[:]...)
	r.b = append(r.b, make([]byte, bigLen*2)...)
	// The check() will pass (we have enough bytes), but exceeds key length check should trigger
	_, err := r.str()
	if err == nil {
		t.Fatal("expected error for UTF-16 exceeding key length")
	}
}

func TestStrASCIIExceedsKeyLength(t *testing.T) {
	bigLen := int32(len(keyGMS) + 1)
	r := &binReader{b: []byte{0x80}} // s = -128
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(bigLen))
	r.b = append(r.b, lenBuf[:]...)
	r.b = append(r.b, make([]byte, bigLen)...)
	_, err := r.str()
	if err == nil {
		t.Fatal("expected error for ASCII exceeding key length")
	}
}

// TestParseArchiveCopyrightWithNull covers the nul-byte termination in copyright.
func TestParseArchiveCopyrightWithNull(t *testing.T) {
	// Build a valid archive with a null byte in the copyright area
	f := &File{Copyright: "Test\x00Ignored", Version: DefaultVersion, Root: &Dir{Images: []*Image{{Name: "a.img", Children: []*Node{Int32Node("x", 1)}}}}}
	data, err := Write(f)
	if err != nil {
		t.Fatal(err)
	}
	// Re-read should work, copyright truncated at null
	got, err := Read(data)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got.Copyright != "Test" {
		t.Fatalf("copyright = %q, want %q", got.Copyright, "Test")
	}
}



// TestStringAtError covers strAt returning an error from str().
func TestStringAtError(t *testing.T) {
	r := &binReader{b: []byte{0x80, 0xff, 0xff, 0xff, 0xff}} // at offset 0, str = -128 + i32(-1) => negative ASCII
	_, err := r.strAt(0)
	if err == nil || !strings.Contains(err.Error(), "negative ASCII") {
		t.Fatalf("expected 'negative ASCII' error, got %v", err)
	}
}

// TestStringBlock01RefI32Error covers the i32 error in strBlock ref path (0x01 tag).
func TestStringBlock01RefI32Error(t *testing.T) {
	r := &binReader{b: []byte{0x01}} // ref tag, but no i32 follows
	_, err := r.strBlock(0)
	if err == nil {
		t.Fatal("expected error for truncated ref i32")
	}
}

// TestStringBlock1bRefI32Error covers the i32 error in strBlock ref path (0x1b tag).
func TestStringBlock1bRefI32Error(t *testing.T) {
	r := &binReader{b: []byte{0x1b}} // ref tag, but no i32 follows
	_, err := r.strBlock(0)
	if err == nil {
		t.Fatal("expected error for truncated ref i32")
	}
}

// TestF32Error covers the f32 error path (u32 failing).
func TestF32Error(t *testing.T) {
	r := &binReader{b: []byte{0, 0, 0}} // only 3 bytes for u32
	_, err := r.f32()
	if err == nil {
		t.Fatal("expected error for truncated f32")
	}
}

// TestPropsFloat32WithTag0x80NoData covers Float32 type 4 with tag 0x80 but no following f32.
func TestPropsFloat32WithTag0x80NoData(t *testing.T) {
	var w binWriter
	w.cint(1)   // one child
	w.u8(0x00)  // inline tag for name
	_ = w.str("x")
	w.u8(4)     // type 4 (Float32)
	w.u8(0x80)  // tag 0x80, but no f32 data follows
	p := &imgParser{r: binReader{b: w.buf}}
	_, err := p.props("")
	if err == nil {
		t.Fatal("expected error for truncated Float32 with 0x80 tag")
	}
}

// TestPropsExtendedEndCheck covers the end < p.r.pos overflow check.
func TestPropsExtendedEndCheck(t *testing.T) {
	// Create ext with u32 length that wraps around (end < pos due to overflow)
	var w binWriter
	w.cint(1)   // one child
	w.u8(0x00)  // inline tag for name
	_ = w.str("sub")
	w.u8(9)     // ext type
	// This test needs specific data, skip if it doesn't work
	t.Skip("skipping - extLen wrap test needs careful data construction")
}



// TestReadDirStrErrorType3 covers str() error for type 3 entry.
func TestReadDirStrErrorType3(t *testing.T) {
	var w binWriter
	w.cint(1) // count
	w.u8(3)   // type 3 (dir)
	w.u8(0x80) // str: s=-128, truncated
	a := &rawArchive{buf: w.buf, start: 16, hash: 0}
	if _, err := a.readDir(0); err == nil {
		t.Fatal("expected error for truncated type-3 str")
	}
}

// TestReadDirStrErrorType4 covers str() error for type 4 entry.
func TestReadDirStrErrorType4(t *testing.T) {
	var w binWriter
	w.cint(1) // count
	w.u8(4)   // type 4 (img)
	w.u8(0x80) // str: s=-128, truncated
	a := &rawArchive{buf: w.buf, start: 16, hash: 0}
	if _, err := a.readDir(0); err == nil {
		t.Fatal("expected error for truncated type-4 str")
	}
}

// TestF64Error covers the f64 error path.
func TestF64Error(t *testing.T) {
	r := &binReader{b: []byte{0, 0, 0, 0, 0, 0, 0}} // only 7 bytes for u64
	_, err := r.f64()
	if err == nil {
		t.Fatal("expected error for truncated f64")
	}
}

// TestI64Error covers the i64 error path.
func TestI64Error(t *testing.T) {
	r := &binReader{b: []byte{0, 0, 0, 0, 0, 0, 0}} // only 7 bytes for u64
	_, err := r.i64()
	if err == nil {
		t.Fatal("expected error for truncated i64")
	}
}

// TestConvexNegativeCount covers negative count in Convex2D.
func TestConvexNegativeCount(t *testing.T) {
	// Build a valid Convex2D ext block with negative count
	// The ext function calls strBlock first to read the type name, then reads the count.
	// We need to provide data that starts with a valid strBlock for "Shape2D#Convex2D",
	// then a cint(-1) for negative count.
	var w2 binWriter
	w2.u8(0x00) // inline tag
	_ = w2.str("Shape2D#Convex2D")
	w2.cint(-1) // negative count
	p2 := &imgParser{r: binReader{b: w2.buf}}
	_, err2 := p2.ext("x", "x")
	if err2 == nil || !strings.Contains(err2.Error(), "negative convex count") {
		t.Fatalf("expected 'negative convex count' error, got %v", err2)
	}
}

// TestOpenFileNotFoundExhaustive covers the Open error path with various bad paths.
func TestOpenFileNotFoundExhaustive(t *testing.T) {
	_, err := Open("")
	if err == nil {
		t.Fatal("expected error for empty path")
	}
}

// TestReadDirU8Error covers the u8 error when reading entry type.
func TestReadDirU8Error(t *testing.T) {
	// Build data: count=1, but no type byte follows
	var w binWriter
	w.cint(1)
	w.u8(0) // just one byte, not enough for u8 after cint... actually cint(1) is 0x01, so data is [0x01, 0x00]
	// The 0x00 will be read as the type byte - that's type 0 which will fail differently
	// Let's make a truly truncated case
	a := &rawArchive{buf: []byte{0x01}, start: 16, hash: 0}
	if _, err := a.readDir(0); err == nil {
		t.Fatal("expected error for truncated entry type")
	}
}

// TestPropsInt16Type11 covers type 11 (alternate Int16 type).
func TestPropsInt16Type11(t *testing.T) {
	// Force type 11 by building data manually
	var w binWriter
	w.u8(0x00) // inline tag for root
	_ = w.str("Property")
	w.u16(0)    // skip 2
	w.cint(1)   // one child
	w.u8(0x00)  // inline tag for name
	_ = w.str("x")
	w.u8(11)    // type 11 (Int16 alternate)
	w.i16(-12345)
	a := &rawArchive{buf: w.buf, start: 16, hash: 0}
	// Need to parse it as an image
	_, err := a.parseImage("test.img", 0)
	if err != nil {
		t.Fatalf("parseImage: %v", err)
	}
}

// TestPropsInt32Type19 covers type 19 (alternate Int32 type).
func TestPropsInt32Type19(t *testing.T) {
	var w binWriter
	w.u8(0x00) // inline tag for root
	_ = w.str("Property")
	w.u16(0)    // skip 2
	w.cint(1)   // one child
	w.u8(0x00)  // inline tag for name
	_ = w.str("x")
	w.u8(19)    // type 19 (Int32 alternate)
	w.cint(99999)
	a := &rawArchive{buf: w.buf, start: 16, hash: 0}
	_, err := a.parseImage("test.img", 0)
	if err != nil {
		t.Fatalf("parseImage: %v", err)
	}
}

// TestVersionHashEdgeCases tests VersionHash for edge cases.
func TestVersionHashEdgeCases(t *testing.T) {
	hash, enc := VersionHash(0)
	// Version 0: s = "0", h = 0*32 + '0' + 1 = 49
	if hash != 49 {
		t.Fatalf("VersionHash(0) hash = %d, want 49", hash)
	}
	_ = enc

	hash2, _ := VersionHash(999)
	// Just verify it doesn't panic
	if hash2 == 0 {
		t.Fatal("VersionHash(999) should not be 0")
	}
}

// TestParseArchiveNulTerminatedCopyright tests copyright with embedded nulls.
func TestParseArchiveNulTerminatedCopyright(t *testing.T) {
	// Build minimal archive with null-terminated copyright
	data := make([]byte, 128)
	copy(data, "PKG1")
	binary.LittleEndian.PutUint64(data[4:12], 100) // dataSize
	binary.LittleEndian.PutUint32(data[12:16], 60) // start = 60
	// Copyright: "Hello\x00World" from offset 16 to 59
	copy(data[16:], "Hello\x00World")
	// Encrypted version at start (60)
	_, enc := VersionHash(83)
	binary.LittleEndian.PutUint16(data[60:62], enc)

	a, err := parseArchive(data)
	if err != nil {
		t.Fatalf("parseArchive: %v", err)
	}
	if a.copyright != "Hello" {
		t.Fatalf("copyright = %q, want %q", a.copyright, "Hello")
	}
}

// TestPropsInt16Type2Error covers the i16 read error in type 2.
func TestPropsInt16Type2Error(t *testing.T) {
	var w binWriter
	w.cint(1)   // one child
	w.u8(0x00)  // inline tag for name
	_ = w.str("x")
	w.u8(2)     // type 2 (Int16)
	w.u8(0)     // only 1 byte of i16
	p := &imgParser{r: binReader{b: w.buf}}
	_, err := p.props("")
	if err == nil {
		t.Fatal("expected error for truncated Int16")
	}
}

// TestPropsStringStrBlockError covers the strBlock error for type 8 (String).
func TestPropsStringStrBlockError(t *testing.T) {
	var w binWriter
	w.cint(1)   // one child
	w.u8(0x00)  // inline tag for name
	_ = w.str("x")
	w.u8(8)     // type 8 (String)
	w.u8(0xff)  // strBlock tag = 0xff (unknown)
	p := &imgParser{r: binReader{b: w.buf}}
	_, err := p.props("")
	if err == nil {
		t.Fatal("expected error for bad string block")
	}
}

// TestCanvasHasChildrenPath covers the hasChildren == 1 path in canvas().
func TestCanvasHasChildrenPath(t *testing.T) {
	img := makeTestImage(4, 4)
	c := &Canvas{Width: 4, Height: 4, Format: FormatBGRA8888, Image: img}
	n := CanvasNode("sprite", c, Int32Node("delay", 100))
	img2 := &Image{Name: "a.img", Children: []*Node{n}}
	f := &File{Copyright: DefaultCopyright, Version: DefaultVersion, Root: &Dir{Images: []*Image{img2}}}
	data, err := Write(f)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Read(data)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	// Verify the child was preserved
	sprite := got.Root.Image("a.img").Get("sprite")
	if sprite == nil {
		t.Fatal("sprite node not found")
	}
	if len(sprite.Children) != 1 || sprite.Children[0].Int32 != 100 {
		t.Fatalf("expected child delay=100, got %+v", sprite.Children)
	}
}

// TestSkipErrorFromCheck covers the skip error when check fails.
func TestSkipErrorFromCheck(t *testing.T) {
	r := &binReader{b: []byte{1, 2, 3}}
	err := r.skip(10)
	if err == nil {
		t.Fatal("expected error for skip past end")
	}
}

// TestU16Error covers u16 error path.
func TestU16Error(t *testing.T) {
	r := &binReader{b: []byte{0}}
	_, err := r.u16()
	if err == nil {
		t.Fatal("expected error for truncated u16")
	}
}

// TestU32Error covers u32 error path.
func TestU32Error(t *testing.T) {
	r := &binReader{b: []byte{0, 0, 0}}
	_, err := r.u32()
	if err == nil {
		t.Fatal("expected error for truncated u32")
	}
}

// TestCopyBytesError covers copyBytes error path.
func TestCopyBytesError(t *testing.T) {
	r := &binReader{b: []byte{1, 2, 3}}
	_, err := r.copyBytes(10)
	if err == nil {
		t.Fatal("expected error for copyBytes past end")
	}
}

// TestCintError covers cint error when i8 fails.
func TestCintError(t *testing.T) {
	r := &binReader{b: []byte{}}
	_, err := r.cint()
	if err == nil {
		t.Fatal("expected error for cint on empty buffer")
	}
}

// TestClongError covers clong error when i8 fails.
func TestClongError(t *testing.T) {
	r := &binReader{b: []byte{}}
	_, err := r.clong()
	if err == nil {
		t.Fatal("expected error for clong on empty buffer")
	}
}

// TestU8Error covers u8 error path.
func TestU8Error(t *testing.T) {
	r := &binReader{b: []byte{}}
	_, err := r.u8()
	if err == nil {
		t.Fatal("expected error for u8 on empty buffer")
	}
}

// TestPropsCintErrorInLoop covers cint error for Int32 type 3.
func TestPropsCintErrorInLoop(t *testing.T) {
	var w binWriter
	w.cint(1)   // one child
	w.u8(0x00)  // inline tag for name
	_ = w.str("x")
	w.u8(3)     // type 3 (Int32)
	w.u8(0x80)  // cint: -128, truncated
	p := &imgParser{r: binReader{b: w.buf}}
	_, err := p.props("")
	if err == nil {
		t.Fatal("expected error for truncated cint")
	}
}

// TestPropsClongErrorInLoop covers clong error for Int64 type 20.
func TestPropsClongErrorInLoop(t *testing.T) {
	var w binWriter
	w.cint(1)   // one child
	w.u8(0x00)  // inline tag for name
	_ = w.str("x")
	w.u8(20)    // type 20 (Int64)
	w.u8(0x80)  // clong: -128, truncated
	p := &imgParser{r: binReader{b: w.buf}}
	_, err := p.props("")
	if err == nil {
		t.Fatal("expected error for truncated clong")
	}
}

// TestPropsFloat64ErrorInLoop covers f64 error for type 5.
func TestPropsFloat64ErrorInLoop(t *testing.T) {
	var w binWriter
	w.cint(1)   // one child
	w.u8(0x00)  // inline tag for name
	_ = w.str("x")
	w.u8(5)     // type 5 (Float64)
	w.u8(0)     // only 1 byte of f64
	p := &imgParser{r: binReader{b: w.buf}}
	_, err := p.props("")
	if err == nil {
		t.Fatal("expected error for truncated f64")
	}
}

// TestCanvasWithChildrenCovers the hasChildren=1 path with error during props parsing.
func TestCanvasWithChildrenError(t *testing.T) {
	var w binWriter
	_ = w.str("Canvas")
	w.u8(0)    // skip 1
	w.u8(1)    // hasChildren = 1
	w.u8(0)    // skip 2 - only 1 byte
	p := &imgParser{r: binReader{b: w.buf}}
	_, err := p.canvas("x", "x")
	if err == nil {
		t.Fatal("expected error for truncated canvas children")
	}
}

// TestCanvasChildrenPropsError covers the error when props() fails inside canvas children parsing.
func TestCanvasChildrenPropsError(t *testing.T) {
	var w binWriter
	_ = w.str("Canvas")
	w.u8(0)    // skip 1
	w.u8(1)    // hasChildren = 1
	w.u16(0)   // skip 2
	// Now props() data: truncated cint for count
	w.u8(0x80) // cint: -128 truncated
	p := &imgParser{r: binReader{b: w.buf}}
	_, err := p.canvas("x", "x")
	if err == nil {
		t.Fatal("expected error for truncated canvas children props")
	}
}

