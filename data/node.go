// Package data reads extracted Voyage WZ JSON assets (voyage-assets/*/*.img.json).
//
// Ported from provider/json/JsonData.java, provider/json/JsonWZFile.java,
// provider/DataTool.java, and provider/wz/DataType.java.
package data

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
)

// DataType identifies the WZ node kind of a Node.
// Ported from provider/wz/DataType.java.
type DataType int

const (
	TypeNone DataType = iota
	TypeImg0x00
	TypeShort
	TypeInt
	TypeFloat
	TypeDouble
	TypeString
	TypeExtended
	TypeProperty
	TypeCanvas
	TypeVector
	TypeConvex
	TypeSound
	TypeUOL
	TypeUnknown
	TypeUnknownExtended
)

var dataTypeNames = [...]string{
	TypeNone:            "NONE",
	TypeImg0x00:         "IMG_0x00",
	TypeShort:           "SHORT",
	TypeInt:             "INT",
	TypeFloat:           "FLOAT",
	TypeDouble:          "DOUBLE",
	TypeString:          "STRING",
	TypeExtended:        "EXTENDED",
	TypeProperty:        "PROPERTY",
	TypeCanvas:          "CANVAS",
	TypeVector:          "VECTOR",
	TypeConvex:          "CONVEX",
	TypeSound:           "SOUND",
	TypeUOL:             "UOL",
	TypeUnknown:         "UNKNOWN_TYPE",
	TypeUnknownExtended: "UNKNOWN_EXTENDED_TYPE",
}

// String returns the Java enum name of t.
func (t DataType) String() string {
	if int(t) >= 0 && int(t) < len(dataTypeNames) {
		return dataTypeNames[t]
	}
	return fmt.Sprintf("DataType(%d)", int(t))
}

// Point is a 2D vector coordinate, the counterpart of java.awt.Point.
type Point struct {
	X, Y int
}

// Canvas holds metadata extracted from a canvas JSON object ("_canvas", "_w", "_h").
// Ported from provider/json/JsonData.java (CANVAS handling).
type Canvas struct {
	Path   string
	Width  int
	Height int
}

// Sound holds metadata extracted from a sound JSON object ("_sound", "_ms", "_fmt").
// Ported from provider/json/JsonData.java (SOUND handling).
type Sound struct {
	Path       string
	DurationMS int
	Format     int
}

const (
	// linearChildLimit mirrors JsonData.java:109 (kids.size() <= 12).
	linearChildLimit = 12
	// maxUOLDepth guards against cyclic UOL references during resolution.
	maxUOLDepth = 16
)

// Node is one immutable node in a parsed .img.json tree.
//
// Once constructed, a Node tree never mutates (its internal child lookup map is
// initialized lazily via sync.Once), so any number of goroutines may read it
// concurrently.
//
// Ported from provider/json/JsonData.java and provider/Data.java.
type Node struct {
	name     string
	parent   *Node
	kind     DataType
	value    any
	children []*Node

	indexOnce sync.Once
	index     map[string]*Node
}

// ReadFile parses an .img.json file from disk. name is the .img's own name
// (for example "100000000.img"), carried by the root node.
// Ported from provider/json/JsonData.java:read.
func ReadFile(filePath, name string) (*Node, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	return Parse(raw, name)
}

// Parse decodes raw JSON bytes of an .img.json document into a Node tree whose
// root carries name.
// Ported from provider/json/JsonData.java:parse.
func Parse(raw []byte, name string) (*Node, error) {
	return ParseReader(bytes.NewReader(raw), name)
}

// ParseReader decodes an .img.json document from r into a Node tree whose root
// carries name.
// Ported from provider/json/JsonData.java:Reader.root.
func ParseReader(r io.Reader, name string) (*Node, error) {
	dec := json.NewDecoder(r)
	dec.UseNumber()

	root := &Node{name: name}
	if err := decodeValue(dec, root); err != nil {
		return nil, fmt.Errorf("data: parse %q: %w", name, err)
	}
	// Verify no trailing non-whitespace tokens remain.
	if tok, err := dec.Token(); err != io.EOF {
		if err != nil {
			return nil, fmt.Errorf("data: parse %q trailing data: %w", name, err)
		}
		return nil, fmt.Errorf("data: parse %q: unexpected trailing token %v", name, tok)
	}
	return root, nil
}

// Name returns this node's name.
// Ported from provider/json/JsonData.java:getName.
func (n *Node) Name() string {
	if n == nil {
		return ""
	}
	return n.name
}

// Parent returns this node's parent, or nil for the root of an .img tree.
// Ported from provider/json/JsonData.java:getParent.
func (n *Node) Parent() *Node {
	if n == nil {
		return nil
	}
	return n.parent
}

// Type returns this node's DataType.
// Ported from provider/json/JsonData.java:getType.
func (n *Node) Type() DataType {
	if n == nil {
		return TypeNone
	}
	return n.kind
}

// Data returns the raw typed value stored on this node:
//   - TypeInt: int64
//   - TypeFloat, TypeDouble: float64
//   - TypeString, TypeUOL: string
//   - TypeVector: Point
//   - TypeCanvas: Canvas
//   - TypeSound: Sound
//   - TypeProperty, TypeConvex, TypeImg0x00: nil
//
// Ported from provider/json/JsonData.java:getData.
func (n *Node) Data() any {
	if n == nil {
		return nil
	}
	return n.value
}

// Width returns a canvas node's width, or 0 for non-canvas nodes.
// Ported from provider/json/JsonData.java:getWidth.
func (n *Node) Width() int {
	if n == nil {
		return 0
	}
	if c, ok := n.value.(Canvas); ok {
		return c.Width
	}
	return 0
}

// Height returns a canvas node's height, or 0 for non-canvas nodes.
// Ported from provider/json/JsonData.java:getHeight.
func (n *Node) Height() int {
	if n == nil {
		return 0
	}
	if c, ok := n.value.(Canvas); ok {
		return c.Height
	}
	return 0
}

// CanvasPath returns a canvas node's extracted image path, or "" for non-canvas nodes.
func (n *Node) CanvasPath() string {
	if n == nil {
		return ""
	}
	if c, ok := n.value.(Canvas); ok {
		return c.Path
	}
	return ""
}

// SoundPath returns a sound node's extracted audio path, or "" for non-sound nodes.
func (n *Node) SoundPath() string {
	if n == nil {
		return ""
	}
	if s, ok := n.value.(Sound); ok {
		return s.Path
	}
	return ""
}

// SoundDurationMS returns a sound node's duration in milliseconds, or 0 for non-sound nodes.
func (n *Node) SoundDurationMS() int {
	if n == nil {
		return 0
	}
	if s, ok := n.value.(Sound); ok {
		return s.DurationMS
	}
	return 0
}

// Children returns a shallow copy of this node's direct children in WZ order.
// Ported from provider/json/JsonData.java:getChildren.
func (n *Node) Children() []*Node {
	if n == nil || len(n.children) == 0 {
		return nil
	}
	out := make([]*Node, len(n.children))
	copy(out, n.children)
	return out
}

// ChildCount returns the number of direct children without allocating a slice.
func (n *Node) ChildCount() int {
	if n == nil {
		return 0
	}
	return len(n.children)
}

// Child returns the direct child named key, or nil if absent.
// Ported from provider/json/JsonData.java:child.
func (n *Node) Child(key string) *Node {
	if n == nil {
		return nil
	}
	if len(n.children) <= linearChildLimit {
		for _, kid := range n.children {
			if kid.name == key {
				return kid
			}
		}
		return nil
	}
	n.indexOnce.Do(func() {
		byName := make(map[string]*Node, len(n.children))
		for _, kid := range n.children {
			if _, exists := byName[kid.name]; !exists {
				byName[kid.name] = kid
			}
		}
		n.index = byName
	})
	return n.index[key]
}

// ChildByPath traverses slash-separated segments relative to n, supporting ".."
// parent hops. Returns nil if any segment is missing or walks above root.
//
// Unlike ResolvePath, ChildByPath returns the raw node at path (including a
// TypeUOL node without following it), matching provider/json/JsonData.java:getChildByPath.
func (n *Node) ChildByPath(path string) *Node {
	if n == nil || path == "" {
		return nil
	}
	cur := n
	for _, seg := range strings.Split(path, "/") {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if cur.parent == nil {
				return nil
			}
			cur = cur.parent
			continue
		}
		cur = cur.Child(seg)
		if cur == nil {
			return nil
		}
	}
	return cur
}

// Resolve follows a TypeUOL reference relative to the UOL node's parent
// (matching MapleStory WZ UOL semantics, where e.g. sibling "icon" resolves
// via parent.ChildByPath("icon") and "../stand1/0" walks up from the parent).
//
// Non-UOL nodes return themselves unchanged. Chained UOLs are followed up to
// maxUOLDepth hops; broken or cyclic UOLs return nil.
func (n *Node) Resolve() *Node {
	return n.resolveDepth(0)
}

func (n *Node) resolveDepth(depth int) *Node {
	cur := n
	for cur != nil && cur.kind == TypeUOL {
		if depth >= maxUOLDepth {
			return nil
		}
		target, ok := cur.value.(string)
		if !ok || target == "" || cur.parent == nil {
			return nil
		}
		cur = cur.parent.resolvePathDepth(target, depth+1)
		depth++
	}
	return cur
}

// ResolvePath traverses path from n, automatically resolving any TypeUOL nodes
// encountered along intermediate segments as well as the final node.
func (n *Node) ResolvePath(path string) *Node {
	return n.resolvePathDepth(path, 0)
}

func (n *Node) resolvePathDepth(path string, depth int) *Node {
	if n == nil || path == "" || depth > maxUOLDepth {
		return nil
	}
	cur := n.resolveDepth(depth)
	if cur == nil {
		return nil
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if cur.parent == nil {
				return nil
			}
			cur = cur.parent
			continue
		}
		cur = cur.Child(seg)
		if cur == nil {
			return nil
		}
		cur = cur.resolveDepth(depth)
		if cur == nil {
			return nil
		}
	}
	return cur
}

// decodeValue parses one JSON value into node.
// Ported from provider/json/JsonData.java:Reader.value.
func decodeValue(dec *json.Decoder, node *Node) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch v := tok.(type) {
	case json.Delim:
		switch v {
		case '{':
			return decodeObject(dec, node)
		case '[':
			return decodeArray(dec, node)
		default:
			return fmt.Errorf("unexpected delimiter %q", v)
		}
	case string:
		node.kind = TypeString
		node.value = v
		return nil
	case json.Number:
		return assignNumber(node, v)
	case bool:
		node.kind = TypeInt
		if v {
			node.value = int64(1)
		} else {
			node.value = int64(0)
		}
		return nil
	case nil:
		node.kind = TypeImg0x00
		return nil
	default:
		return fmt.Errorf("unexpected JSON token %T (%v)", tok, tok)
	}
}

// decodeObject parses a JSON object after its opening '{' has been consumed.
// Ported from provider/json/JsonData.java:Reader.object.
func decodeObject(dec *json.Decoder, node *Node) error {
	var (
		kids      []*Node
		order     []string
		canvas    string
		hasCanvas bool
		uol       string
		hasUOL    bool
		sound     string
		hasSound  bool
		width     int
		height    int
		soundMS   int
		soundFmt  int
	)

	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := keyTok.(string)
		if !ok {
			return fmt.Errorf("expected object key string, got %T", keyTok)
		}

		switch key {
		case "_order":
			order, err = decodeStringSlice(dec)
			if err != nil {
				return err
			}
		case "_canvas":
			canvas, err = decodeStringToken(dec)
			if err != nil {
				return err
			}
			hasCanvas = true
		case "_uol":
			uol, err = decodeStringToken(dec)
			if err != nil {
				return err
			}
			hasUOL = true
		case "_sound":
			sound, err = decodeStringToken(dec)
			if err != nil {
				return err
			}
			hasSound = true
		case "_w":
			f, err := decodePlainNumber(dec)
			if err != nil {
				return err
			}
			width = int(f)
		case "_h":
			f, err := decodePlainNumber(dec)
			if err != nil {
				return err
			}
			height = int(f)
		case "_ms":
			f, err := decodePlainNumber(dec)
			if err != nil {
				return err
			}
			soundMS = int(f)
		case "_fmt":
			f, err := decodePlainNumber(dec)
			if err != nil {
				return err
			}
			soundFmt = int(f)
		case "_err":
			if _, err := decodeStringToken(dec); err != nil {
				return err
			}
		default:
			kid := &Node{name: key, parent: node}
			if err := decodeValue(dec, kid); err != nil {
				return err
			}
			kids = append(kids, kid)
		}
	}

	// Consume closing '}'.
	endTok, err := dec.Token()
	if err != nil {
		return err
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return fmt.Errorf("expected '}', got %v", endTok)
	}

	if hasUOL {
		node.kind = TypeUOL
		node.value = uol
		return nil
	}
	if hasSound {
		node.kind = TypeSound
		node.value = Sound{Path: sound, DurationMS: soundMS, Format: soundFmt}
		return nil
	}
	if hasCanvas {
		node.kind = TypeCanvas
		node.value = Canvas{Path: canvas, Width: width, Height: height}
	} else {
		node.kind = TypeProperty
	}
	if len(order) > 0 {
		node.children = reorderChildren(kids, order)
	} else {
		node.children = kids
	}
	return nil
}

// reorderChildren places kids in the sequence given by "_order", appending any
// remaining kids in their original JSON order.
// Ported from provider/json/JsonData.java:Reader.inOrder.
func reorderChildren(kids []*Node, order []string) []*Node {
	byName := make(map[string]*Node, len(kids))
	for _, kid := range kids {
		if _, exists := byName[kid.name]; !exists {
			byName[kid.name] = kid
		}
	}
	out := make([]*Node, 0, len(kids))
	for _, key := range order {
		if kid, ok := byName[key]; ok {
			out = append(out, kid)
			delete(byName, key)
		}
	}
	for _, kid := range kids {
		if _, ok := byName[kid.name]; ok {
			out = append(out, kid)
			delete(byName, kid.name)
		}
	}
	return out
}

// decodeArray parses a JSON array after its opening '[' has been consumed.
// A 2-element numeric array [x, y] becomes a TypeVector; any other array (such
// as [[x, y], ...]) becomes a TypeConvex whose elements carry the parent's name.
//
// Ported from provider/json/JsonData.java:Reader.list (where XMLDomMapleData
// uses DataType.CONVEX for <convex> shapes).
func decodeArray(dec *json.Decoder, node *Node) error {
	var kids []*Node
	for dec.More() {
		kid := &Node{name: node.name, parent: node}
		if err := decodeValue(dec, kid); err != nil {
			return err
		}
		kids = append(kids, kid)
	}

	// Consume closing ']'.
	endTok, err := dec.Token()
	if err != nil {
		return err
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != ']' {
		return fmt.Errorf("expected ']', got %v", endTok)
	}

	if len(kids) == 2 {
		if x, okX := kids[0].asNumber(); okX {
			if y, okY := kids[1].asNumber(); okY {
				node.kind = TypeVector
				node.value = Point{X: int(x), Y: int(y)}
				return nil
			}
		}
	}
	node.kind = TypeConvex
	node.children = kids
	return nil
}

// assignNumber classifies a JSON number as TypeInt (int64) when whole and in
// int64 range, or TypeFloat (float64) otherwise.
// Ported from provider/json/JsonData.java:Reader.number.
func assignNumber(node *Node, num json.Number) error {
	text := num.String()
	if !strings.ContainsAny(text, ".eE") {
		if v, err := strconv.ParseInt(text, 10, 64); err == nil {
			node.kind = TypeInt
			node.value = v
			return nil
		}
	}
	v, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return fmt.Errorf("invalid number %q: %w", text, err)
	}
	node.kind = TypeFloat
	node.value = v
	return nil
}

func (n *Node) asNumber() (float64, bool) {
	switch v := n.value.(type) {
	case int64:
		return float64(v), true
	case float64:
		return v, true
	default:
		return 0, false
	}
}

func decodeStringToken(dec *json.Decoder) (string, error) {
	tok, err := dec.Token()
	if err != nil {
		return "", err
	}
	s, ok := tok.(string)
	if !ok {
		return "", fmt.Errorf("expected string, got %T (%v)", tok, tok)
	}
	return s, nil
}

func decodePlainNumber(dec *json.Decoder) (float64, error) {
	tok, err := dec.Token()
	if err != nil {
		return 0, err
	}
	num, ok := tok.(json.Number)
	if !ok {
		return 0, fmt.Errorf("expected number, got %T (%v)", tok, tok)
	}
	return strconv.ParseFloat(num.String(), 64)
}

func decodeStringSlice(dec *json.Decoder) ([]string, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '[' {
		return nil, fmt.Errorf("expected '[' for _order, got %v", tok)
	}
	var out []string
	for dec.More() {
		s, err := decodeStringToken(dec)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	endTok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != ']' {
		return nil, fmt.Errorf("expected ']' for _order, got %v", endTok)
	}
	return out, nil
}
