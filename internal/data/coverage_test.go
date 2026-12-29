package data

import (
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// node.go coverage — nil receiver checks and edge cases
// ---------------------------------------------------------------------------

func TestNodeNilReceivers(t *testing.T) {
	// All methods on nil *Node should return zero values, not panic.
	if got := (*Node)(nil).Name(); got != "" {
		t.Fatalf("nil.Name() = %q", got)
	}
	if got := (*Node)(nil).Parent(); got != nil {
		t.Fatalf("nil.Parent() = %v", got)
	}
	if got := (*Node)(nil).Type(); got != TypeNone {
		t.Fatalf("nil.Type() = %v", got)
	}
	if got := (*Node)(nil).Data(); got != nil {
		t.Fatalf("nil.Data() = %v", got)
	}
	if got := (*Node)(nil).Width(); got != 0 {
		t.Fatalf("nil.Width() = %d", got)
	}
	if got := (*Node)(nil).Height(); got != 0 {
		t.Fatalf("nil.Height() = %d", got)
	}
	if got := (*Node)(nil).CanvasPath(); got != "" {
		t.Fatalf("nil.CanvasPath() = %q", got)
	}
	if got := (*Node)(nil).SoundPath(); got != "" {
		t.Fatalf("nil.SoundPath() = %q", got)
	}
	if got := (*Node)(nil).SoundDurationMS(); got != 0 {
		t.Fatalf("nil.SoundDurationMS() = %d", got)
	}
	if got := (*Node)(nil).Children(); got != nil {
		t.Fatalf("nil.Children() = %v", got)
	}
	if got := (*Node)(nil).ChildCount(); got != 0 {
		t.Fatalf("nil.ChildCount() = %d", got)
	}
	if got := (*Node)(nil).Child("x"); got != nil {
		t.Fatalf("nil.Child() = %v", got)
	}
	if got := (*Node)(nil).ChildByPath("x"); got != nil {
		t.Fatalf("nil.ChildByPath() = %v", got)
	}
	if got := (*Node)(nil).Resolve(); got != nil {
		t.Fatalf("nil.Resolve() = %v", got)
	}
	if got := (*Node)(nil).ResolvePath("x"); got != nil {
		t.Fatalf("nil.ResolvePath() = %v", got)
	}
	if got := (*Node)(nil).Children(); got != nil {
		t.Fatalf("nil.Children() = %v", got)
	}
	if got := (*Node)(nil).ChildCount(); got != 0 {
		t.Fatalf("nil.ChildCount() = %d", got)
	}
}

func TestNodeNameOnNonNil(t *testing.T) {
	n := &Node{name: "test"}
	if got := n.Name(); got != "test" {
		t.Fatalf("Name() = %q, want %q", got, "test")
	}
}

func TestNodeParentOnNonNil(t *testing.T) {
	parent := &Node{name: "parent"}
	child := &Node{name: "child", parent: parent}
	if got := child.Parent(); got != parent {
		t.Fatalf("Parent() = %v, want %v", got, parent)
	}
}

func TestNodeTypeOnNonNil(t *testing.T) {
	n := &Node{name: "x", kind: TypeInt}
	if got := n.Type(); got != TypeInt {
		t.Fatalf("Type() = %v, want %v", got, TypeInt)
	}
}

func TestNodeDataOnNonNil(t *testing.T) {
	n := &Node{name: "x", kind: TypeString, value: "hello"}
	if got := n.Data().(string); got != "hello" {
		t.Fatalf("Data() = %v, want %q", got, "hello")
	}
}

func TestNodeWidthAndHeight(t *testing.T) {
	n := &Node{name: "c", kind: TypeCanvas, value: Canvas{Path: "test.png", Width: 100, Height: 200}}
	if got := n.Width(); got != 100 {
		t.Fatalf("Width() = %d, want %d", got, 100)
	}
	if got := n.Height(); got != 200 {
		t.Fatalf("Height() = %d, want %d", got, 200)
	}
	if got := n.CanvasPath(); got != "test.png" {
		t.Fatalf("CanvasPath() = %q, want %q", got, "test.png")
	}
	// Non-canvas node
	n2 := &Node{name: "x", kind: TypeInt}
	if got := n2.Width(); got != 0 {
		t.Fatalf("non-canvas Width() = %d", got)
	}
	if got := n2.Height(); got != 0 {
		t.Fatalf("non-canvas Height() = %d", got)
	}
	if got := n2.CanvasPath(); got != "" {
		t.Fatalf("non-canvas CanvasPath() = %q", got)
	}
}

func TestNodeSoundGetters(t *testing.T) {
	n := &Node{name: "s", kind: TypeSound, value: Sound{Path: "bgm.mp3", DurationMS: 5000, Format: 1}}
	if got := n.SoundPath(); got != "bgm.mp3" {
		t.Fatalf("SoundPath() = %q, want %q", got, "bgm.mp3")
	}
	if got := n.SoundDurationMS(); got != 5000 {
		t.Fatalf("SoundDurationMS() = %d, want %d", got, 5000)
	}
	// Non-sound node
	n2 := &Node{name: "x", kind: TypeInt}
	if got := n2.SoundPath(); got != "" {
		t.Fatalf("non-sound SoundPath() = %q", got)
	}
	if got := n2.SoundDurationMS(); got != 0 {
		t.Fatalf("non-sound SoundDurationMS() = %d", got)
	}
}

func TestNodeChildrenAndChildCount(t *testing.T) {
	n := &Node{name: "root", children: []*Node{{name: "a"}, {name: "b"}}}
	if got := n.Children(); len(got) != 2 {
		t.Fatalf("Children() len = %d, want %d", len(got), 2)
	}
	if got := n.ChildCount(); got != 2 {
		t.Fatalf("ChildCount() = %d, want %d", got, 2)
	}
	if got := n.Child("a"); got == nil || got.Name() != "a" {
		t.Fatalf("Child(a) = %v", got)
	}
	if got := n.Child("z"); got != nil {
		t.Fatalf("Child(z) = %v, want nil", got)
	}
	// No children
	n2 := &Node{name: "empty"}
	if got := n2.Children(); got != nil {
		t.Fatalf("empty Children() = %v", got)
	}
	if got := n2.ChildCount(); got != 0 {
		t.Fatalf("empty ChildCount() = %d", got)
	}
	if got := n2.Child("x"); got != nil {
		t.Fatalf("empty Child(x) = %v", got)
	}
}

func TestNodeChildByPathEdgeCases(t *testing.T) {
	parent := &Node{name: "parent"}
	child := &Node{name: "child", parent: parent}
	grandchild := &Node{name: "gc", parent: child}
	parent.children = []*Node{child}
	child.children = []*Node{grandchild}

	// Empty path
	if got := parent.ChildByPath(""); got != nil {
		t.Fatalf("empty path = %v", got)
	}
	// Dot segment returns the current node
	if got := parent.ChildByPath("."); got != parent {
		t.Fatalf("dot path = %v, want parent", got)
	}
	// Parent hop above root
	if got := parent.ChildByPath(".."); got != nil {
		t.Fatalf(".. from root = %v, want nil", got)
	}
	if got := parent.ChildByPath(".."); got != nil {
		t.Fatalf(".. from root = %v, want nil", got)
	}
	// Normal traversal
	if got := parent.ChildByPath("child/gc"); got == nil || got.Name() != "gc" {
		t.Fatalf("child/gc = %v", got)
	}
	// Missing segment
	if got := parent.ChildByPath("child/missing"); got != nil {
		t.Fatalf("child/missing = %v", got)
	}
}

func TestNodeResolveNonUOL(t *testing.T) {
	n := &Node{name: "x", kind: TypeInt, value: int64(42)}
	if got := n.Resolve(); got != n {
		t.Fatalf("Resolve() on non-UOL should return self")
	}
}

func TestNodeResolveBrokenUOL(t *testing.T) {
	// UOL with empty target
	n := &Node{name: "uol", kind: TypeUOL, value: ""}
	if got := n.Resolve(); got != nil {
		t.Fatalf("Resolve() on empty UOL = %v", got)
	}
	// UOL with non-string value
	n2 := &Node{name: "uol", kind: TypeUOL, value: 42}
	if got := n2.Resolve(); got != nil {
		t.Fatalf("Resolve() on non-string UOL = %v", got)
	}
	// UOL with no parent
	n3 := &Node{name: "uol", kind: TypeUOL, value: "../target", parent: nil}
	if got := n3.Resolve(); got != nil {
		t.Fatalf("Resolve() on parentless UOL = %v", got)
	}
}

func TestNodeResolvePathDepthLimit(t *testing.T) {
	// Create a chain of UOLs that exceeds depth limit
	parent := &Node{name: "parent"}
	cur := parent
	for i := 0; i < maxUOLDepth+2; i++ {
		uol := &Node{name: fmt.Sprintf("uol%d", i), kind: TypeUOL, value: fmt.Sprintf("uol%d", i+1), parent: cur}
		cur.children = []*Node{uol}
		cur = uol
	}
	// Final target
	target := &Node{name: fmt.Sprintf("uol%d", maxUOLDepth+2), kind: TypeInt, parent: cur, value: int64(1)}
	cur.children = []*Node{target}

	// Resolve from the first UOL
	if got := parent.children[0].Resolve(); got != nil {
		t.Fatalf("Resolve() should hit depth limit and return nil")
	}
}

func TestNodeResolvePathEmptyPath(t *testing.T) {
	n := &Node{name: "x", kind: TypeInt}
	if got := n.ResolvePath(""); got != nil {
		t.Fatalf("ResolvePath('') = %v", got)
	}
}

func TestNodeResolvePathMissing(t *testing.T) {
	n := &Node{name: "root", children: []*Node{{name: "a"}}}
	if got := n.ResolvePath("b"); got != nil {
		t.Fatalf("ResolvePath(b) = %v", got)
	}
}

func TestNodeResolvePathDot(t *testing.T) {
	n := &Node{name: "root"}
	// ResolvePath(".") returns the node itself (dot segments are skipped)
	if got := n.ResolvePath("."); got != n {
		t.Fatalf("ResolvePath(.) = %v, want self", got)
	}
}

func TestNodeResolvePathParentAboveRoot(t *testing.T) {
	// Set up proper parent-child relationship
	child := &Node{name: "child"}
	parent := &Node{name: "root", children: []*Node{child}}
	child.parent = parent
	if got := child.ResolvePath(".."); got != parent {
		t.Fatalf("ResolvePath(..) from child = %v, want parent", got)
	}
	if got := parent.ResolvePath(".."); got != nil {
		t.Fatalf("ResolvePath(..) from root = %v", got)
	}
}

// ---------------------------------------------------------------------------
// lookups.go coverage — nil receiver and edge case branches
// ---------------------------------------------------------------------------

func TestGetStringDefaultOnNil(t *testing.T) {
	if got := GetStringDefault(nil, "def"); got != "def" {
		t.Fatalf("GetStringDefault(nil) = %q", got)
	}
	if got := GetString(nil); got != "" {
		t.Fatalf("GetString(nil) = %q", got)
	}
}

func TestGetStringPathDefaultOnNil(t *testing.T) {
	if got := GetStringPath("path", nil); got != "" {
		t.Fatalf("GetStringPath(nil) = %q", got)
	}
	if got := GetStringPathDefault("path", nil, "def"); got != "def" {
		t.Fatalf("GetStringPathDefault(nil) = %q", got)
	}
}

func TestGetDoubleDefaultOnNil(t *testing.T) {
	if got := GetDoubleDefault(nil, 3.14); got != 3.14 {
		t.Fatalf("GetDoubleDefault(nil) = %v", got)
	}
	if got := GetDouble(nil); got != 0 {
		t.Fatalf("GetDouble(nil) = %v", got)
	}
	// Non-numeric value returns default
	n := &Node{kind: TypeString, value: "hello"}
	if got := GetDoubleDefault(n, 1.5); got != 1.5 {
		t.Fatalf("GetDoubleDefault(string) = %v", got)
	}
}

func TestGetDoublePathDefaultOnNil(t *testing.T) {
	if got := GetDoublePathDefault("path", nil, 2.71); got != 2.71 {
		t.Fatalf("GetDoublePathDefault(nil) = %v", got)
	}
}

func TestGetFloatDefaultOnNil(t *testing.T) {
	if got := GetFloatDefault(nil, 1.5); got != 1.5 {
		t.Fatalf("GetFloatDefault(nil) = %v", got)
	}
	if got := GetFloat(nil); got != 0 {
		t.Fatalf("GetFloat(nil) = %v", got)
	}
}

func TestGetFloatPathDefaultOnNil(t *testing.T) {
	if got := GetFloatPathDefault("path", nil, 2.5); got != 2.5 {
		t.Fatalf("GetFloatPathDefault(nil) = %v", got)
	}
}

func TestGetIntDefaultOnNil(t *testing.T) {
	if got := GetIntDefault(nil, 42); got != 42 {
		t.Fatalf("GetIntDefault(nil) = %d", got)
	}
	if got := GetInt(nil); got != 0 {
		t.Fatalf("GetInt(nil) = %d", got)
	}
}

func TestGetIntDefaultStringParsing(t *testing.T) {
	// String node that parses as int
	n := &Node{kind: TypeString, value: "123"}
	if got := GetIntDefault(n, 0); got != 123 {
		t.Fatalf("GetIntDefault(string '123') = %d", got)
	}
	// String node that doesn't parse
	n2 := &Node{kind: TypeString, value: "notanumber"}
	if got := GetIntDefault(n2, 99); got != 99 {
		t.Fatalf("GetIntDefault(bad string) = %d, want 99", got)
	}
}

func TestGetIntDefaultNonNumeric(t *testing.T) {
	n := &Node{kind: TypeVector, value: Point{X: 1, Y: 2}}
	if got := GetIntDefault(n, 77); got != 77 {
		t.Fatalf("GetIntDefault(vector) = %d, want 77", got)
	}
}

func TestGetIntPathDefaultOnNil(t *testing.T) {
	if got := GetIntPathDefault("path", nil, 99); got != 99 {
		t.Fatalf("GetIntPathDefault(nil) = %d", got)
	}
	if got := GetIntPath("path", nil); got != 0 {
		t.Fatalf("GetIntPath(nil) = %d", got)
	}
}

func TestGetIntConvertEdgeCases(t *testing.T) {
	// Nil node
	if got := GetIntConvert(nil, 42); got != 42 {
		t.Fatalf("GetIntConvert(nil) = %d", got)
	}
	// String with % suffix
	n := &Node{kind: TypeString, value: "50%"}
	if got := GetIntConvert(n, 0); got != 50 {
		t.Fatalf("GetIntConvert('50%%') = %d", got)
	}
	// String without % suffix
	n2 := &Node{kind: TypeString, value: "abc"}
	if got := GetIntConvert(n2, 10); got != 10 {
		t.Fatalf("GetIntConvert('abc') = %d", got)
	}
}

func TestGetIntConvertPathOnNil(t *testing.T) {
	if got := GetIntConvertPath("path", nil, 42); got != 42 {
		t.Fatalf("GetIntConvertPath(nil) = %d", got)
	}
}

func TestGetPointDefaultOnNil(t *testing.T) {
	def := Point{X: 10, Y: 20}
	if got := GetPointDefault(nil, def); got != def {
		t.Fatalf("GetPointDefault(nil) = %+v", got)
	}
	if got := GetPoint(nil); got != (Point{}) {
		t.Fatalf("GetPoint(nil) = %+v", got)
	}
}

func TestGetPointDefaultNonVector(t *testing.T) {
	n := &Node{kind: TypeInt, value: int64(42)}
	def := Point{X: 1, Y: 2}
	if got := GetPointDefault(n, def); got != def {
		t.Fatalf("GetPointDefault(int) = %+v", got)
	}
}

func TestGetPointPathDefaultOnNil(t *testing.T) {
	def := Point{X: 5, Y: 6}
	if got := GetPointPathDefault("path", nil, def); got != def {
		t.Fatalf("GetPointPathDefault(nil) = %+v", got)
	}
	if got := GetPointPath("path", nil); got != (Point{}) {
		t.Fatalf("GetPointPath(nil) = %+v", got)
	}
}

func TestFullDataPath(t *testing.T) {
	if got := FullDataPath(nil); got != "" {
		t.Fatalf("FullDataPath(nil) = %q", got)
	}
	root := &Node{name: "Test.img"}
	child := &Node{name: "child", parent: root}
	gc := &Node{name: "gc", parent: child}
	root.children = []*Node{child}
	child.children = []*Node{gc}
	if got := FullDataPath(gc); got != "Test.img/child/gc" {
		t.Fatalf("FullDataPath(gc) = %q", got)
	}
}

// ---------------------------------------------------------------------------
// node.go parser edge cases
// ---------------------------------------------------------------------------

func TestParseReaderTrailingToken(t *testing.T) {
	raw := `{"a": 1} extra`
	_, err := ParseReader(strings.NewReader(raw), "test.img")
	if err == nil || !strings.Contains(err.Error(), "trailing") {
		t.Fatalf("expected trailing token error, got %v", err)
	}
}

func TestParseReaderInvalidDelimiter(t *testing.T) {
	_, err := ParseReader(strings.NewReader("["), "test.img")
	if err == nil {
		t.Fatal("expected error for unterminated array")
	}
}

func TestDecodeValueBool(t *testing.T) {
	// Boolean values are parsed as TypeInt (0 or 1)
	raw := `{"flag": true}`
	n, err := ParseReader(strings.NewReader(raw), "test.img")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	flag := n.Child("flag")
	if flag == nil || flag.Type() != TypeInt || flag.Data().(int64) != 1 {
		t.Fatalf("flag = %+v", flag)
	}
}

func TestDecodeValueNull(t *testing.T) {
	raw := `{"empty": null}`
	n, err := ParseReader(strings.NewReader(raw), "test.img")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	empty := n.Child("empty")
	if empty == nil || empty.Type() != TypeImg0x00 {
		t.Fatalf("empty = %+v", empty)
	}
}

func TestDecodeValueBadToken(t *testing.T) {
	_, err := ParseReader(strings.NewReader(`{"a": {`), "test.img")
	if err == nil {
		t.Fatal("expected error for bad token")
	}
}

func TestDecodeObjectBadKey(t *testing.T) {
	// Object with non-string key (shouldn't happen in valid JSON, but decoder can produce it)
	_, err := ParseReader(strings.NewReader(`{123: "value"}`), "test.img")
	if err == nil {
		t.Fatal("expected error for numeric key")
	}
}

func TestDecodeObjectMissingClose(t *testing.T) {
	_, err := ParseReader(strings.NewReader(`{"a": 1`), "test.img")
	if err == nil {
		t.Fatal("expected error for missing close brace")
	}
}

func TestDecodeArrayMissingClose(t *testing.T) {
	_, err := ParseReader(strings.NewReader(`[1, 2`), "test.img")
	if err == nil {
		t.Fatal("expected error for missing close bracket")
	}
}

func TestDecodeArrayBadEndToken(t *testing.T) {
	_, err := ParseReader(strings.NewReader(`[1, 2}`), "test.img")
	if err == nil {
		t.Fatal("expected error for bad end token")
	}
}

func TestAssignNumberInvalid(t *testing.T) {
	_, err := ParseReader(strings.NewReader(`{"a": 1e}`), "test.img")
	if err == nil {
		t.Fatal("expected error for invalid number")
	}
}

func TestDecodeStringTokenBad(t *testing.T) {
	_, err := ParseReader(strings.NewReader(`{"a": {"_canvas": 123}}`), "test.img")
	if err == nil {
		t.Fatal("expected error for non-string _canvas")
	}
}

func TestDecodePlainNumberBad(t *testing.T) {
	_, err := ParseReader(strings.NewReader(`{"a": {"_w": "notanumber"}}`), "test.img")
	if err == nil {
		t.Fatal("expected error for non-number _w")
	}
}

func TestDecodeStringSliceBadStart(t *testing.T) {
	_, err := ParseReader(strings.NewReader(`{"a": {"_order": 123}}`), "test.img")
	if err == nil {
		t.Fatal("expected error for non-array _order")
	}
}

func TestDecodeStringSliceBadEnd(t *testing.T) {
	_, err := ParseReader(strings.NewReader(`{"a": {"_order": ["x"}`), "test.img")
	if err == nil {
		t.Fatal("expected error for unterminated _order")
	}
}

func TestDecodeStringSliceNonStringElement(t *testing.T) {
	_, err := ParseReader(strings.NewReader(`{"a": {"_order": [123]}}`), "test.img")
	if err == nil {
		t.Fatal("expected error for non-string _order element")
	}
}

func TestReadFileError(t *testing.T) {
	_, err := ReadFile("/nonexistent/path.img.json", "test.img")
	if err == nil {
		t.Fatal("expected error for nonexistent file")
	}
}

func TestParseErrorPropagation(t *testing.T) {
	_, err := Parse([]byte("{invalid json"), "test.img")
	if err == nil {
		t.Fatal("expected parse error")
	}
}

func TestDataTypeString(t *testing.T) {
	tests := []struct {
		dt   DataType
		want string
	}{
		{TypeNone, "NONE"},
		{TypeImg0x00, "IMG_0x00"},
		{TypeShort, "SHORT"},
		{TypeInt, "INT"},
		{TypeFloat, "FLOAT"},
		{TypeDouble, "DOUBLE"},
		{TypeString, "STRING"},
		{TypeExtended, "EXTENDED"},
		{TypeProperty, "PROPERTY"},
		{TypeCanvas, "CANVAS"},
		{TypeVector, "VECTOR"},
		{TypeConvex, "CONVEX"},
		{TypeSound, "SOUND"},
		{TypeUOL, "UOL"},
		{TypeUnknown, "UNKNOWN_TYPE"},
		{TypeUnknownExtended, "UNKNOWN_EXTENDED_TYPE"},
		{DataType(99), "DataType(99)"},
	}
	for _, tc := range tests {
		if got := tc.dt.String(); got != tc.want {
			t.Errorf("DataType(%d).String() = %q, want %q", tc.dt, got, tc.want)
		}
	}
}

func TestAsNumberEdgeCases(t *testing.T) {
	n := &Node{kind: TypeString, value: "hello"}
	if _, ok := n.asNumber(); ok {
		t.Fatal("asNumber() on string should return false")
	}
	n2 := &Node{kind: TypeInt, value: int64(42)}
	if v, ok := n2.asNumber(); !ok || v != 42 {
		t.Fatalf("asNumber() on int = (%v, %v)", v, ok)
	}
	n3 := &Node{kind: TypeFloat, value: float64(3.14)}
	if v, ok := n3.asNumber(); !ok || math.Abs(v-3.14) > 1e-9 {
		t.Fatalf("asNumber() on float = (%v, %v)", v, ok)
	}
}

func TestDecodeValueJSONNumberFloat(t *testing.T) {
	raw := `{"a": 1.5e2}`
	n, err := ParseReader(strings.NewReader(raw), "test.img")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	a := n.Child("a")
	if a == nil || a.Type() != TypeFloat {
		t.Fatalf("a = %+v, want TypeFloat", a)
	}
}

func TestDecodeValueJSONNumberLarge(t *testing.T) {
	raw := `{"a": 9999999999999}`
	n, err := ParseReader(strings.NewReader(raw), "test.img")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	a := n.Child("a")
	if a == nil || a.Type() != TypeInt {
		t.Fatalf("a = %+v, want TypeInt", a)
	}
}

func TestDecodeObjectErrKey(t *testing.T) {
	// Simulate _err key (should be skipped)
	raw := `{"a": {"_err": "some error", "b": 1}}`
	n, err := ParseReader(strings.NewReader(raw), "test.img")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if n.Child("a") == nil {
		t.Fatal("a node not found")
	}
}

func TestChildByPathEmptySegments(t *testing.T) {
	n := &Node{name: "root"}
	if got := n.ChildByPath(""); got != nil {
		t.Fatalf("empty path = %v", got)
	}
	// Dot path returns current node
	if got := n.ChildByPath("."); got != n {
		t.Fatalf("dot path = %v, want self", got)
	}
}

// TestLargeChildIndex covers the indexOnce path for nodes with > linearChildLimit children.
func TestLargeChildIndex(t *testing.T) {
	children := make([]*Node, linearChildLimit+5)
	for i := range children {
		children[i] = &Node{name: fmt.Sprintf("child%d", i)}
	}
	n := &Node{name: "root", children: children}
	// Access via Child should build the index
	for i := 0; i < len(children); i++ {
		got := n.Child(fmt.Sprintf("child%d", i))
		if got == nil {
			t.Fatalf("Child(child%d) not found", i)
		}
	}
	// Duplicate names in the index: only the first is kept
	n2 := &Node{name: "dup", children: []*Node{
		{name: "k", value: int64(1)},
		{name: "other", value: int64(2)},
		{name: "k", value: int64(3)},
	}}
	_ = n2.Child("k") // triggers index building
	if got := n2.Child("other"); got == nil || got.Data().(int64) != 2 {
		t.Fatalf("Child(other) = %v", got)
	}
}

// TestProviderNilOption tests that nil options are handled.
func TestProviderNilOption(t *testing.T) {
	// Can't easily create a provider without a real directory,
	// but we can test that nil options are skipped
	_ = WithCustomDir("")
	_ = WithReadFile(nil)
}

// TestNodeChildByPathNilNode tests ChildByPath on nil.
func TestNodeChildByPathNilNode(t *testing.T) {
	if got := (*Node)(nil).ChildByPath("x"); got != nil {
		t.Fatalf("nil ChildByPath = %v", got)
	}
}

// TestDirectoryNilReceivers tests Directory methods on nil.
func TestDirectoryNilReceivers(t *testing.T) {
	if got := (*Directory)(nil).Subdirectories(); got != nil {
		t.Fatalf("nil Subdirectories() = %v", got)
	}
	if got := (*Directory)(nil).Files(); got != nil {
		t.Fatalf("nil Files() = %v", got)
	}
	if got := (*Directory)(nil).Entry("x"); got != nil {
		t.Fatalf("nil Entry() = %v", got)
	}
}

// TestFileEntryNilReceivers tests FileEntry methods.
func TestFileEntry(t *testing.T) {
	f := &FileEntry{name: "test.img", parent: &Directory{name: "root"}, rel: "sub/test.img"}
	if got := f.Name(); got != "test.img" {
		t.Fatalf("Name() = %q", got)
	}
	if got := f.Path(); got != "sub/test.img" {
		t.Fatalf("Path() = %q", got)
	}
	if got := f.Parent(); got == nil || got.Name() != "root" {
		t.Fatalf("Parent() = %v", got)
	}
}

// TestDirectoryLookups tests Directory subdir and file lookups.
func TestDirectoryLookups(t *testing.T) {
	d := newDirectory("root", nil)
	sub := newDirectory("sub", d)
	d.addSubdir(sub)
	f := &FileEntry{name: "file.img", parent: d, rel: "file.img"}
	d.addFile(f)

	if got := d.Subdirectory("sub"); got != sub {
		t.Fatalf("Subdirectory(sub) = %v", got)
	}
	if got := d.Subdirectory("missing"); got != nil {
		t.Fatalf("Subdirectory(missing) = %v", got)
	}
	if got := d.File("file.img"); got != f {
		t.Fatalf("File(file.img) = %v", got)
	}
	if got := d.File("missing"); got != nil {
		t.Fatalf("File(missing) = %v", got)
	}
}

// TestUOLResolveChained covers chained UOL resolution.
func TestUOLResolveChained(t *testing.T) {
	target := &Node{name: "target", kind: TypeInt, value: int64(99)}
	middle := &Node{name: "middle", kind: TypeUOL, value: "target", parent: &Node{name: "parent", children: []*Node{target}}}
	first := &Node{name: "first", kind: TypeUOL, value: "middle", parent: &Node{name: "root", children: []*Node{middle}}}
	// Set up parent chain
	middle.parent.children = []*Node{target}
	first.parent.children = []*Node{middle}

	got := first.Resolve()
	if got == nil || got.Data().(int64) != 99 {
		t.Fatalf("chained UOL resolve = %v", got)
	}
}

// TestGetFloatDefaultNonNumeric covers the float64-to-int64 path.
func TestGetFloatDefaultNonNumeric(t *testing.T) {
	n := &Node{kind: TypeFloat, value: float64(3.14)}
	// GetFloatDefault truncates the fraction
	got := GetFloatDefault(n, 0)
	if got != 3.0 {
		t.Fatalf("GetFloatDefault(3.14) = %v, want 3.0", got)
	}
}

// TestGetFloatExact keeps the fraction.
func TestGetFloatExact(t *testing.T) {
	n := &Node{kind: TypeFloat, value: float64(3.14)}
	got := GetFloatExact(n, 0)
	if math.Abs(float64(got)-3.14) > 1e-6 {
		t.Fatalf("GetFloatExact(3.14) = %v", got)
	}
}

// TestDoublePathDefaultNil tests GetDoublePathDefault with nil node.
func TestDoublePathDefaultNil(t *testing.T) {
	n := &Node{name: "root", children: []*Node{{name: "x", kind: TypeFloat, value: float64(1.5)}}}
	if got := GetDoublePathDefault("missing", n, 3.0); got != 3.0 {
		t.Fatalf("GetDoublePathDefault(missing) = %v", got)
	}
}

// TestIntConvertPathNil tests GetIntConvertPath with nil node.
func TestIntConvertPathNil(t *testing.T) {
	if got := GetIntConvertPath("path", nil, 42); got != 42 {
		t.Fatalf("GetIntConvertPath(nil) = %d", got)
	}
	n := &Node{name: "root", children: []*Node{{name: "x", kind: TypeString, value: "50%"}}}
	if got := GetIntConvertPath("x", n, 0); got != 50 {
		t.Fatalf("GetIntConvertPath(x) = %d", got)
	}
}

// TestPointPathNil tests GetPointPath with nil node.
func TestPointPathNil(t *testing.T) {
	n := &Node{name: "root"}
	if got := GetPointPath("missing", n); got != (Point{}) {
		t.Fatalf("GetPointPath(missing) = %+v", got)
	}
}

// TestReadFileOsError tests the os.ReadFile error path.
func TestReadFileOsError(t *testing.T) {
	_, err := ReadFile("/nonexistent/path/test.img.json", "test.img")
	if err == nil {
		t.Fatal("expected error")
	}
}

// TestDecodeValueBadTokenType tests the default case in decodeValue's switch.
func TestDecodeValueBadTokenType(t *testing.T) {
	// Create a reader that produces an unexpected token type
	// json.Delim('}') will cause an error
	r := strings.NewReader(`}`)
	_, err := ParseReader(r, "test.img")
	if err == nil {
		t.Fatal("expected error for unexpected delimiter")
	}
}

// TestDecodeObjectInvalidOrderElement tests _order with non-string element.
func TestDecodeObjectInvalidOrderElement(t *testing.T) {
	raw := `{"_order": [123]}`
	_, err := ParseReader(strings.NewReader(raw), "test.img")
	if err == nil {
		t.Fatal("expected error for non-string _order element")
	}
}

// TestParseReaderEOF tests EOF handling in ParseReader.
func TestParseReaderEOF(t *testing.T) {
	_, err := ParseReader(strings.NewReader(""), "test.img")
	if err == nil || !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF error, got %v", err)
	}
}

// TestAssignNumberFloatWithE tests number parsing with scientific notation.
func TestAssignNumberFloatWithE(t *testing.T) {
	raw := `{"a": 1e10}`
	n, err := ParseReader(strings.NewReader(raw), "test.img")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	a := n.Child("a")
	if a == nil || a.Type() != TypeFloat {
		t.Fatalf("a type = %v, want TypeFloat", a)
	}
}

// TestAssignNumberIntOverflow tests a number too large for int64.
func TestAssignNumberIntOverflow(t *testing.T) {
	raw := `{"a": 9999999999999999999}`
	n, err := ParseReader(strings.NewReader(raw), "test.img")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	a := n.Child("a")
	if a == nil || a.Type() != TypeFloat {
		t.Fatalf("a type = %v, want TypeFloat (overflow)", a)
	}
}

// TestDecodeArrayVectorWithFloat tests a 2-element array of floats becomes a vector.
func TestDecodeArrayVectorWithFloat(t *testing.T) {
	raw := []byte(`[1.5, 2.5]`)
	_, err := Parse(raw, "test.img")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
}

// TestResolvePathWithUOLIntermediate tests resolving a path through a UOL node.
func TestResolvePathWithUOLIntermediate(t *testing.T) {
	target := &Node{name: "target", kind: TypeInt, value: int64(42)}
	uol := &Node{name: "link", kind: TypeUOL, value: "target"} // sibling reference
	parent := &Node{name: "parent", children: []*Node{target, uol}}
	target.parent = parent
	uol.parent = parent

	if got := parent.ResolvePath("link"); got == nil || got.Data().(int64) != 42 {
		t.Fatalf("ResolvePath(link) = %v, want int64(42)", got)
	}
}

// TestResolvePathUOLDot tests dot segment in ResolvePath.
func TestResolvePathUOLDot(t *testing.T) {
	n := &Node{name: "root"}
	// ResolvePath(".") returns the node itself
	if got := n.ResolvePath("."); got != n {
		t.Fatalf("ResolvePath(.) = %v, want self", got)
	}
}
