// Package wz implements a pure-Go reader and writer for MapleStory v83 WZ (PKG1)
// archive files, maintaining binary and semantic parity with the reference Node.js
// extractor (Voyage-Wz-Extractor/wz-extract.mjs).
package wz

import (
	"encoding/binary"
	"fmt"
	"image"
	"strings"
)

// Default header values for v83 GMS WZ archives.
const (
	Magic            = "PKG1"
	DefaultCopyright = "Package file v1.0 Copyright 2002 Wizet, ZMS"
	DefaultVersion   = 83
)

// File represents a parsed or constructed WZ (PKG1) archive.
type File struct {
	Copyright string
	Version   int
	Start     uint32
	DataSize  uint64
	Root      *Dir
}

// Dir represents a directory node inside a WZ archive (directory entry type 3).
type Dir struct {
	Name   string
	Dirs   []*Dir
	Images []*Image
}

// SubDir finds a direct child subdirectory by name, or returns nil.
func (d *Dir) SubDir(name string) *Dir {
	if d == nil {
		return nil
	}
	for _, sub := range d.Dirs {
		if sub.Name == name {
			return sub
		}
	}
	return nil
}

// Image finds a direct child .img entry by name, or returns nil.
func (d *Dir) Image(name string) *Image {
	if d == nil {
		return nil
	}
	for _, img := range d.Images {
		if img.Name == name {
			return img
		}
	}
	return nil
}

// WalkImages visits every Image in the directory tree depth-first, passing its
// slash-separated relative path (e.g. "Map/Map1/100000000.img").
func (d *Dir) WalkImages(fn func(relPath string, img *Image) error) error {
	if d == nil {
		return nil
	}
	return d.walkImages("", fn)
}

func (d *Dir) walkImages(prefix string, fn func(string, *Image) error) error {
	for _, sub := range d.Dirs {
		next := sub.Name
		if prefix != "" {
			next = prefix + "/" + sub.Name
		}
		if err := sub.walkImages(next, fn); err != nil {
			return err
		}
	}
	for _, img := range d.Images {
		rel := img.Name
		if prefix != "" {
			rel = prefix + "/" + img.Name
		}
		if err := fn(rel, img); err != nil {
			return err
		}
	}
	return nil
}

// Image represents a single .img file inside a WZ archive (directory entry type 4).
// Its root is always a WZ Property containing ordered child nodes.
type Image struct {
	Name     string
	Children []*Node
}

// Get returns the direct child node with the given name, or nil.
func (img *Image) Get(name string) *Node {
	if img == nil {
		return nil
	}
	for _, c := range img.Children {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Resolve walks a slash-separated path from the image root (e.g. "info/speed").
func (img *Image) Resolve(path string) *Node {
	if img == nil || path == "" {
		return nil
	}
	parts := strings.Split(path, "/")
	cur := img.Get(parts[0])
	for i := 1; i < len(parts) && cur != nil; i++ {
		cur = cur.Get(parts[i])
	}
	return cur
}

// NodeKind identifies the concrete type of a WZ property node.
type NodeKind uint8

const (
	KindNull     NodeKind = iota // WZ prop type 0
	KindInt16                    // WZ prop type 2 or 11
	KindInt32                    // WZ prop type 3 or 19
	KindInt64                    // WZ prop type 20
	KindFloat32                  // WZ prop type 4
	KindFloat64                  // WZ prop type 5
	KindString                   // WZ prop type 8
	KindProperty                 // WZ ext "Property"
	KindVector                   // WZ ext "Shape2D#Vector2D"
	KindConvex                   // WZ ext "Shape2D#Convex2D"
	KindUOL                      // WZ ext "UOL"
	KindCanvas                   // WZ ext "Canvas"
	KindSound                    // WZ ext "Sound_DX8"
)

// String returns a human-readable name for the NodeKind.
func (k NodeKind) String() string {
	switch k {
	case KindNull:
		return "Null"
	case KindInt16:
		return "Int16"
	case KindInt32:
		return "Int32"
	case KindInt64:
		return "Int64"
	case KindFloat32:
		return "Float32"
	case KindFloat64:
		return "Float64"
	case KindString:
		return "String"
	case KindProperty:
		return "Property"
	case KindVector:
		return "Vector"
	case KindConvex:
		return "Convex"
	case KindUOL:
		return "UOL"
	case KindCanvas:
		return "Canvas"
	case KindSound:
		return "Sound"
	default:
		return fmt.Sprintf("NodeKind(%d)", uint8(k))
	}
}

// Vector represents a 2D integer point (Shape2D#Vector2D).
type Vector struct {
	X int32
	Y int32
}

// Node represents a single typed property inside a WZ .img tree.
// Children are stored in their exact on-disk order for KindProperty, KindConvex,
// and KindCanvas.
type Node struct {
	Name     string
	Kind     NodeKind
	Int16    int16
	Int32    int32
	Int64    int64
	Float32  float32
	Float64  float64
	Str      string  // KindString value or KindUOL relative path
	Vec      Vector  // KindVector coordinates
	Children []*Node // KindProperty, KindConvex, or KindCanvas sub-properties
	Canvas   *Canvas // KindCanvas image payload
	Sound    *Sound  // KindSound audio payload
}

// Get returns the direct child node with the given name, or nil.
func (n *Node) Get(name string) *Node {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Resolve walks a slash-separated relative path from this node.
func (n *Node) Resolve(path string) *Node {
	if n == nil || path == "" {
		return n
	}
	cur := n
	for _, part := range strings.Split(path, "/") {
		if cur == nil {
			return nil
		}
		cur = cur.Get(part)
	}
	return cur
}

// Canvas holds the bitmap metadata and pixel payload of a WZ Canvas node.
// When read from a WZ file, RawData holds the compressed (or key-encrypted)
// bytes as stored in the archive; call Decode to obtain straight RGBA pixels lazily.
// When building a synthetic Canvas for writing, either set Image (and Format,
// defaulting to FormatBGRA8888) or supply pre-compressed RawData.
type Canvas struct {
	Width   int32
	Height  int32
	Format  int32        // combined fmt1 + fmt2 (e.g. FormatBGRA4444, FormatBGRA8888, FormatRGB565)
	Format2 uint8        // secondary format byte (usually 0; fmt1 = Format - int32(Format2))
	RawData []byte       // raw zlib or key-encrypted canvas payload
	Image   *image.NRGBA // optional decoded straight-alpha RGBA pixels
}

// Decode returns the decoded straight-alpha RGBA image for this canvas.
// If Image is already populated it is returned directly; otherwise RawData is
// inflated and pixel-decoded according to Format.
func (c *Canvas) Decode() (*image.NRGBA, error) {
	if c == nil {
		return nil, fmt.Errorf("wz: nil canvas")
	}
	if c.Image != nil {
		return c.Image, nil
	}
	px, err := InflateCanvas(c.RawData, c.Width, c.Height, c.Format)
	if err != nil {
		return nil, err
	}
	return DecodePixels(c.Width, c.Height, c.Format, px)
}

// EncodePNG decodes the canvas (if needed) and encodes it as a standard PNG.
func (c *Canvas) EncodePNG() ([]byte, error) {
	img, err := c.Decode()
	if err != nil {
		return nil, err
	}
	return EncodePNG(img)
}

// Sound holds the audio metadata and payload of a WZ Sound_DX8 node.
// Matches ImgExtractor.sound in wz-extract.mjs lines 336-369.
type Sound struct {
	DurationMs int32
	Header     []byte // 51-byte WZ sound header (zero-padded to 51 bytes on write if shorter)
	WaveFormat []byte // WAVEFORMATEX structure (empty or format tag 0x55 => MP3)
	Data       []byte // raw audio payload
}

// FormatTag returns the WAVEFORMATEX wFormatTag (little-endian uint16),
// defaulting to 0x55 (MP3) if WaveFormat is shorter than 2 bytes.
// Matches wz-extract.mjs line 349.
func (s *Sound) FormatTag() uint16 {
	if s == nil || len(s.WaveFormat) < 2 {
		return 0x55
	}
	return binary.LittleEndian.Uint16(s.WaveFormat[:2])
}

// IsMP3 reports whether the sound payload is raw MP3 data (as opposed to PCM WAV).
// Matches wz-extract.mjs line 351.
func (s *Sound) IsMP3() bool {
	return s == nil || s.FormatTag() == 0x55 || len(s.WaveFormat) == 0
}

// ExportBytes returns the file extension (".mp3" or ".wav") and playable audio bytes,
// wrapping PCM payloads in a 44-byte RIFF/WAVE header exactly like wz-extract.mjs
// lines 351-360.
func (s *Sound) ExportBytes() (string, []byte) {
	if s.IsMP3() {
		out := make([]byte, len(s.Data))
		copy(out, s.Data)
		return ".mp3", out
	}
	dataLen := uint32(len(s.Data))
	out := make([]byte, 44+len(s.Data))
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], 36+dataLen)
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	wfxCopy := len(s.WaveFormat)
	if wfxCopy > 16 {
		wfxCopy = 16
	}
	copy(out[20:20+wfxCopy], s.WaveFormat[:wfxCopy])
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], dataLen)
	copy(out[44:], s.Data)
	return ".wav", out
}

// Convenience constructors for building synthetic WZ trees.

func NullNode(name string) *Node {
	return &Node{Name: name, Kind: KindNull}
}

func Int16Node(name string, v int16) *Node {
	return &Node{Name: name, Kind: KindInt16, Int16: v}
}

func Int32Node(name string, v int32) *Node {
	return &Node{Name: name, Kind: KindInt32, Int32: v}
}

func Int64Node(name string, v int64) *Node {
	return &Node{Name: name, Kind: KindInt64, Int64: v}
}

func Float32Node(name string, v float32) *Node {
	return &Node{Name: name, Kind: KindFloat32, Float32: v}
}

func Float64Node(name string, v float64) *Node {
	return &Node{Name: name, Kind: KindFloat64, Float64: v}
}

func StringNode(name, v string) *Node {
	return &Node{Name: name, Kind: KindString, Str: v}
}

func PropertyNode(name string, children ...*Node) *Node {
	return &Node{Name: name, Kind: KindProperty, Children: children}
}

func VectorNode(name string, x, y int32) *Node {
	return &Node{Name: name, Kind: KindVector, Vec: Vector{X: x, Y: y}}
}

func ConvexNode(name string, points ...*Node) *Node {
	return &Node{Name: name, Kind: KindConvex, Children: points}
}

func UOLNode(name, target string) *Node {
	return &Node{Name: name, Kind: KindUOL, Str: target}
}

func CanvasNode(name string, c *Canvas, children ...*Node) *Node {
	return &Node{Name: name, Kind: KindCanvas, Canvas: c, Children: children}
}

func SoundNode(name string, s *Sound) *Node {
	return &Node{Name: name, Kind: KindSound, Sound: s}
}
