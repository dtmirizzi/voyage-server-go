package data

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
)

func realAssetsDir(t *testing.T) string {
	t.Helper()
	if env := os.Getenv("ASSETS_PATH"); env != "" {
		if info, err := os.Stat(env); err == nil && info.IsDir() {
			return env
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("cannot resolve home directory: %v", err)
	}
	dir := filepath.Join(home, "voyage-monorepo", "voyage-assets")
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		t.Skipf("real assets not available at %s (set ASSETS_PATH to override): %v", dir, err)
	}
	return dir
}

func TestParseAllShapes(t *testing.T) {
	raw := []byte(`{
		"prop": {
			"b": "second",
			"a": "first",
			"c": "unlisted",
			"_order": ["a", "b"]
		},
		"canvas": {
			"origin": [-2, 82],
			"delay": 300,
			"_w": 11,
			"_h": 17,
			"_canvas": "EmotionEffect.img/oops/0.png"
		},
		"vec": [-39, 60],
		"convex": [[0, -25], [90, -25]],
		"uol": {"_uol": "../prop/a"},
		"sound": {"_sound": "Bgm00.img/SleepyWood.mp3", "_ms": 166635, "_fmt": 1},
		"intVal": -42,
		"bigInt": 9000000000000,
		"floatVal": 1.6,
		"sciFloat": 1.5e2,
		"boolTrue": true,
		"boolFalse": false,
		"nullVal": null,
		"withErr": {"_err": "extractor warning", "ok": 7}
	}`)

	root, err := Parse(raw, "Test.img")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if root.Name() != "Test.img" || root.Type() != TypeProperty || root.Parent() != nil {
		t.Fatalf("unexpected root: name=%q type=%v parent=%v", root.Name(), root.Type(), root.Parent())
	}

	// _order preserved, unlisted keys appended in original order.
	prop := root.Child("prop")
	if prop == nil || prop.Type() != TypeProperty {
		t.Fatalf("prop missing or wrong type: %v", prop)
	}
	var names []string
	for _, c := range prop.Children() {
		names = append(names, c.Name())
	}
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("prop child order = %v, want %v", names, want)
	}

	// Canvas node: path + dims + child nodes.
	cv := root.Child("canvas")
	if cv == nil || cv.Type() != TypeCanvas {
		t.Fatalf("canvas missing or wrong type: %v", cv)
	}
	if cv.CanvasPath() != "EmotionEffect.img/oops/0.png" || cv.Width() != 11 || cv.Height() != 17 {
		t.Fatalf("canvas meta = (%q, %d, %d)", cv.CanvasPath(), cv.Width(), cv.Height())
	}
	if got := GetPointPath("origin", cv); got != (Point{-2, 82}) {
		t.Fatalf("canvas/origin = %v, want {-2 82}", got)
	}
	if got := GetIntPath("delay", cv); got != 300 {
		t.Fatalf("canvas/delay = %d, want 300", got)
	}

	// Vector node.
	vec := root.Child("vec")
	if vec == nil || vec.Type() != TypeVector || GetPoint(vec) != (Point{-39, 60}) {
		t.Fatalf("vec = (%v, %v)", vec.Type(), vec.Data())
	}

	// Convex node: children carry the convex node's name.
	cx := root.Child("convex")
	if cx == nil || cx.Type() != TypeConvex || cx.ChildCount() != 2 {
		t.Fatalf("convex = (%v, count=%d)", cx.Type(), cx.ChildCount())
	}
	kids := cx.Children()
	if kids[0].Name() != "convex" || GetPoint(kids[0]) != (Point{0, -25}) {
		t.Fatalf("convex[0] = (%q, %v)", kids[0].Name(), kids[0].Data())
	}
	if kids[1].Name() != "convex" || GetPoint(kids[1]) != (Point{90, -25}) {
		t.Fatalf("convex[1] = (%q, %v)", kids[1].Name(), kids[1].Data())
	}

	// Sound node.
	snd := root.Child("sound")
	if snd == nil || snd.Type() != TypeSound || snd.SoundPath() != "Bgm00.img/SleepyWood.mp3" || snd.SoundDurationMS() != 166635 {
		t.Fatalf("sound = (%v, %q, %d)", snd.Type(), snd.SoundPath(), snd.SoundDurationMS())
	}

	// UOL node.
	uol := root.Child("uol")
	if uol == nil || uol.Type() != TypeUOL || GetString(uol) != "../prop/a" {
		t.Fatalf("uol = (%v, %v)", uol.Type(), uol.Data())
	}

	// Scalars: int, 64-bit int, float, sci float, bools, null, _err skipped.
	if got := root.Child("intVal"); got.Type() != TypeInt || got.Data() != int64(-42) {
		t.Fatalf("intVal = (%v, %#v)", got.Type(), got.Data())
	}
	if got := root.Child("bigInt"); got.Type() != TypeInt || got.Data() != int64(9000000000000) {
		t.Fatalf("bigInt = (%v, %#v)", got.Type(), got.Data())
	}
	if got := root.Child("floatVal"); got.Type() != TypeFloat || math.Abs(GetDouble(got)-1.6) > 1e-9 {
		t.Fatalf("floatVal = (%v, %#v)", got.Type(), got.Data())
	}
	if got := root.Child("sciFloat"); got.Type() != TypeFloat || GetDouble(got) != 150.0 {
		t.Fatalf("sciFloat = (%v, %#v)", got.Type(), got.Data())
	}
	if GetIntPath("boolTrue", root) != 1 || GetIntPath("boolFalse", root) != 0 {
		t.Fatalf("bools = (%d, %d)", GetIntPath("boolTrue", root), GetIntPath("boolFalse", root))
	}
	if got := root.Child("nullVal"); got.Type() != TypeImg0x00 || got.Data() != nil {
		t.Fatalf("nullVal = (%v, %#v)", got.Type(), got.Data())
	}
	if withErr := root.Child("withErr"); withErr.Child("_err") != nil || GetIntPath("ok", withErr) != 7 {
		t.Fatalf("withErr = %v", withErr)
	}
}

func TestUOLResolution(t *testing.T) {
	raw := []byte(`{
		"05010000": {
			"stand1": {
				"0": {"_canvas": "stand1/0.png", "_w": 30, "_h": 40, "z": -1},
				"1": {"_uol": "0"}
			},
			"stand2": {
				"0": {"_uol": "../stand1/0"},
				"chained": {"_uol": "../stand1/1"}
			},
			"dirAlias": {"_uol": "stand1"},
			"cycleA": {"_uol": "cycleB"},
			"cycleB": {"_uol": "cycleA"},
			"broken": {"_uol": "../doesNotExist/0"},
			"aboveRoot": {"_uol": "../../../../escape"}
		}
	}`)

	root, err := Parse(raw, "0501.img")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	// Sibling UOL: stand1/1 -> stand1/0.
	u1 := root.ChildByPath("05010000/stand1/1")
	if u1 == nil || u1.Type() != TypeUOL {
		t.Fatalf("expected raw TypeUOL from ChildByPath, got %v", u1)
	}
	resolved1 := u1.Resolve()
	if resolved1 == nil || resolved1.CanvasPath() != "stand1/0.png" {
		t.Fatalf("sibling UOL resolved to %v", resolved1)
	}

	// Relative .. UOL: stand2/0 ("../stand1/0") -> stand1/0.
	u2 := root.ChildByPath("05010000/stand2/0")
	resolved2 := u2.Resolve()
	if resolved2 == nil || resolved2.CanvasPath() != "stand1/0.png" || resolved2.Width() != 30 {
		t.Fatalf("relative .. UOL resolved to %v", resolved2)
	}

	// Chained UOL: stand2/chained -> stand1/1 -> stand1/0.
	chained := root.ResolvePath("05010000/stand2/chained")
	if chained == nil || chained.CanvasPath() != "stand1/0.png" {
		t.Fatalf("chained UOL resolved to %v", chained)
	}

	// Intermediate directory UOL: dirAlias/0/z -> stand1/0/z (-1).
	viaDir := root.ResolvePath("05010000/dirAlias/0/z")
	if viaDir == nil || GetInt(viaDir) != -1 {
		t.Fatalf("intermediate UOL resolved to %v", viaDir)
	}

	// Cycles, broken links, and walking above root return nil without panicking.
	if got := root.ResolvePath("05010000/cycleA"); got != nil {
		t.Fatalf("cyclic UOL should return nil, got %v", got)
	}
	if got := root.ResolvePath("05010000/broken"); got != nil {
		t.Fatalf("broken UOL should return nil, got %v", got)
	}
	if got := root.ResolvePath("05010000/aboveRoot"); got != nil {
		t.Fatalf("above-root UOL should return nil, got %v", got)
	}

	// Non-UOL Resolve returns self.
	if resolved1.Resolve() != resolved1 {
		t.Fatal("non-UOL Resolve did not return self")
	}
}

func TestChildByPathAndConcurrentIndex(t *testing.T) {
	// Create >12 children so the lazy map index path is exercised concurrently.
	obj := "{"
	for i := 0; i < 32; i++ {
		if i > 0 {
			obj += ","
		}
		obj += fmt.Sprintf(`"k%02d": %d`, i, i*10)
	}
	obj += "}"

	root, err := Parse([]byte(obj), "Many.img")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 32; i++ {
				key := fmt.Sprintf("k%02d", i)
				n := root.ChildByPath(key)
				if n == nil || GetInt(n) != i*10 {
					t.Errorf("ChildByPath(%q) = %v, want %d", key, n, i*10)
				}
			}
			if root.ChildByPath("missing") != nil {
				t.Error("missing child returned non-nil")
			}
		}()
	}
	wg.Wait()

	// Relative .. navigation from a child back to a sibling.
	k05 := root.Child("k05")
	if got := k05.ChildByPath("../k19"); got == nil || GetInt(got) != 190 {
		t.Fatalf("k05/../k19 = %v, want 190", got)
	}
	if root.ChildByPath("../above") != nil {
		t.Fatal("walking above root should return nil")
	}
	if FullDataPath(k05) != "Many.img/k05" {
		t.Fatalf("FullDataPath = %q, want %q", FullDataPath(k05), "Many.img/k05")
	}
}

func TestLookupsDefaultsAndConversions(t *testing.T) {
	root, err := Parse([]byte(`{
		"s": "hello",
		"numStr": "42",
		"pctStr": "75%",
		"badStr": "abc",
		"i": -7,
		"f": 1.6,
		"pt": [10, -20],
		"n": null
	}`), "Lookups.img")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	if GetStringPath("s", root) != "hello" {
		t.Fatal("GetStringPath mismatch")
	}
	if GetStringPathDefault("missing", root, "def") != "def" {
		t.Fatal("GetStringPathDefault missing mismatch")
	}
	if GetStringDefault(root.Child("i"), "def") != "def" {
		t.Fatal("GetStringDefault non-string mismatch")
	}

	if GetIntPath("i", root) != -7 || GetIntPath("missing", root) != 0 {
		t.Fatal("GetIntPath mismatch")
	}
	if GetIntPathDefault("missing", root, 99) != 99 {
		t.Fatal("GetIntPathDefault missing mismatch")
	}
	if GetIntPathDefault("numStr", root, -1) != 42 {
		t.Fatal("GetIntPathDefault string int mismatch")
	}
	if GetIntPathDefault("badStr", root, -1) != -1 {
		t.Fatal("GetIntPathDefault bad string mismatch")
	}
	if GetIntConvertPath("pctStr", root, -1) != 75 {
		t.Fatal("GetIntConvertPath percent mismatch")
	}
	if GetIntConvertPath("badStr", root, -1) != -1 {
		t.Fatal("GetIntConvertPath bad string mismatch")
	}
	if GetIntConvertPath("i", root, -1) != -7 {
		t.Fatal("GetIntConvertPath int mismatch")
	}

	if got := GetFloatPathDefault("f", root, 0); got != 1 {
		t.Fatalf("GetFloatPathDefault(1.6) = %v, want 1", got)
	}
	if got := GetFloatPathDefault("missing", root, 3.5); got != 3.5 {
		t.Fatalf("GetFloatPathDefault missing = %v, want 3.5", got)
	}
	if got := GetDoublePathDefault("f", root, 0); math.Abs(got-1.6) > 1e-9 {
		t.Fatalf("GetDoublePathDefault = %v, want 1.6", got)
	}
	if got := GetDoublePathDefault("i", root, 0); got != -7.0 {
		t.Fatalf("GetDoublePathDefault(int) = %v, want -7.0", got)
	}

	if got := GetPointPath("pt", root); got != (Point{10, -20}) {
		t.Fatalf("GetPointPath = %v", got)
	}
	if got := GetPointPathDefault("missing", root, Point{1, 2}); got != (Point{1, 2}) {
		t.Fatalf("GetPointPathDefault missing = %v", got)
	}
	if got := GetPointPathDefault("i", root, Point{1, 2}); got != (Point{1, 2}) {
		t.Fatalf("GetPointPathDefault non-vector = %v", got)
	}

	// Nil-safety across helpers.
	if GetInt(nil) != 0 || GetString(nil) != "" || GetFloat(nil) != 0 || GetDouble(nil) != 0 || GetPoint(nil) != (Point{}) {
		t.Fatal("nil node helper did not return zero value")
	}
	if GetIntDefault(root.Child("n"), 5) != 5 {
		t.Fatal("null node should fall back to default")
	}
	if TypeCanvas.String() != "CANVAS" || DataType(999).String() != "DataType(999)" {
		t.Fatal("DataType.String mismatch")
	}
}

// Regression test for F-2 in docs/FINDINGS.md: Java reads floats without their fraction.
func TestGetFloatDropsFraction(t *testing.T) {
	for _, tt := range []struct {
		json        string
		want, exact float32
	}{
		{"1.5", 1, 1.5},
		{"1.5000001192092896", 1, 1.5000001},
		{"0.7999999523162842", 0, 0.79999995},
		{"1.9999979734420776", 1, 1.999998},
		{"-1.5", -1, -1.5},
		{"3", 3, 3},
		{"null", 9.5, 9.5},
		{`"2.5"`, 9.5, 9.5},
	} {
		root, err := Parse([]byte(`{"info": {"mobRate": `+tt.json+`}}`), "x.img")
		if err != nil {
			t.Fatal(err)
		}
		n := root.ChildByPath("info/mobRate")
		if got := GetFloatDefault(n, 9.5); got != tt.want {
			t.Errorf("GetFloatDefault(%s) = %v, want %v", tt.json, got, tt.want)
		}
		if got := GetFloatPathDefault("info/mobRate", root, 9.5); got != tt.want {
			t.Errorf("GetFloatPathDefault(%s) = %v, want %v", tt.json, got, tt.want)
		}
		if got := GetFloatExact(n, 9.5); got != tt.exact {
			t.Errorf("GetFloatExact(%s) = %v, want %v", tt.json, got, tt.exact)
		}
		if tt.want != 9.5 && GetFloat(n) != tt.want {
			t.Errorf("GetFloat(%s) = %v, want %v", tt.json, GetFloat(n), tt.want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	badInputs := []string{
		`{`,
		`{"a": 1} extra`,
		`{"_order": 123}`,
		`{"_canvas": 123}`,
		`{"_w": "notanumber"}`,
		`{"_uol": 5}`,
		`{"_sound": 5}`,
	}
	for _, in := range badInputs {
		if _, err := Parse([]byte(in), "Bad.img"); err == nil {
			t.Errorf("Parse(%q) expected error, got nil", in)
		}
	}
}

func TestProviderLazyLoadingAndCustomOverlay(t *testing.T) {
	rootDir := t.TempDir()
	customDir := t.TempDir()

	// Create valid, unread, and intentionally corrupt JSON files, plus a PNG
	// image directory ("Valid.img/") that must be ignored as a subdirectory.
	mustWrite := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}
	mustWrite(filepath.Join(rootDir, "Valid.img.json"), `{"v": 1}`)
	mustWrite(filepath.Join(rootDir, "Unread.img.json"), `{"v": 2}`)
	mustWrite(filepath.Join(rootDir, "Corrupt.img.json"), `{not valid json`)
	mustWrite(filepath.Join(rootDir, "Valid.img", "0.png"), "png-bytes")
	mustWrite(filepath.Join(rootDir, "Sub", "Nested.img.json"), `{"nested": "ok"}`)

	// Custom overlay overrides Valid.img and adds CustomOnly.img.
	mustWrite(filepath.Join(customDir, "Valid.img.json"), `{"v": 99}`)
	mustWrite(filepath.Join(customDir, "CustomOnly.img.json"), `{"only": true}`)

	var readCount atomic.Int64
	p, err := NewProvider(
		rootDir,
		WithCustomDir(customDir),
		WithReadFile(func(path string) ([]byte, error) {
			readCount.Add(1)
			return os.ReadFile(path)
		}),
	)
	if err != nil {
		t.Fatalf("NewProvider failed: %v", err)
	}

	// Opening the directory must NOT read or parse any JSON files.
	if readCount.Load() != 0 || p.LoadCount() != 0 {
		t.Fatalf("expected 0 eager reads, got readCount=%d loadCount=%d", readCount.Load(), p.LoadCount())
	}

	// Directory lists files (merged with custom, deduplicated, sorted) and skips Valid.img/.
	var fileNames []string
	for _, f := range p.Root().Files() {
		fileNames = append(fileNames, f.Name())
	}
	wantFiles := []string{"Corrupt.img", "CustomOnly.img", "Unread.img", "Valid.img"}
	if !reflect.DeepEqual(fileNames, wantFiles) {
		t.Fatalf("Root().Files() = %v, want %v", fileNames, wantFiles)
	}
	if subs := p.Root().Subdirectories(); len(subs) != 1 || subs[0].Name() != "Sub" {
		t.Fatalf("Root().Subdirectories() = %v, want [Sub]", subs)
	}
	if f := p.Root().Subdirectory("Sub").File("Nested.img"); f == nil || f.Path() != "Sub/Nested.img" {
		t.Fatalf("Nested.img entry = %v", f)
	}

	// Reading Valid.img parses ONLY that file (and picks up custom overlay value 99).
	valid, err := p.GetData("Valid.img")
	if err != nil {
		t.Fatalf("GetData(Valid.img) failed: %v", err)
	}
	if GetIntPath("v", valid) != 99 {
		t.Fatalf("Valid.img/v = %d, want 99 (from custom overlay)", GetIntPath("v", valid))
	}
	if readCount.Load() != 1 || p.LoadCount() != 1 {
		t.Fatalf("expected 1 read after Valid.img, got readCount=%d loadCount=%d", readCount.Load(), p.LoadCount())
	}

	// Reading CustomOnly.img and Sub/Nested.img succeeds without touching Corrupt.img.
	customOnly, err := p.GetData("CustomOnly.img")
	if err != nil || GetIntPath("only", customOnly) != 1 {
		t.Fatalf("CustomOnly.img = (%v, %v)", customOnly, err)
	}
	nested, err := p.GetData("Sub/Nested.img")
	if err != nil || nested.Name() != "Nested.img" || GetStringPath("nested", nested) != "ok" {
		t.Fatalf("Sub/Nested.img = (%v, %v)", nested, err)
	}
	if readCount.Load() != 3 || p.LoadCount() != 3 {
		t.Fatalf("expected 3 reads total, got readCount=%d loadCount=%d", readCount.Load(), p.LoadCount())
	}

	// Missing file returns wrapped os.ErrNotExist.
	if _, err := p.GetData("DoesNotExist.img"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing asset err = %v, want os.ErrNotExist", err)
	}
	// Corrupt file fails only when explicitly requested.
	if _, err := p.GetData("Corrupt.img"); err == nil {
		t.Fatal("expected parse error for Corrupt.img")
	}

	// Verify Parent() links on Directory and FileEntry.
	sub := p.Root().Subdirectory("Sub")
	if p.Root().Parent() != nil || sub.Parent() != p.Root() {
		t.Fatal("unexpected Directory.Parent() link")
	}
	if sub.File("Nested.img").Parent() != sub {
		t.Fatal("unexpected FileEntry.Parent() link")
	}

	// Verify ReadFile helper directly.
	direct, err := ReadFile(filepath.Join(rootDir, "Valid.img.json"), "Valid.img")
	if err != nil || GetIntPath("v", direct) != 1 {
		t.Fatalf("ReadFile(Valid.img.json) = (%v, %v)", direct, err)
	}
	if _, err := ReadFile(filepath.Join(rootDir, "Missing.img.json"), "Missing.img"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ReadFile(Missing) err = %v, want os.ErrNotExist", err)
	}
}

func countNodes(n *Node) int {
	if n == nil {
		return 0
	}
	total := 1
	for _, c := range n.Children() {
		total += countNodes(c)
	}
	return total
}

func TestRealAssetsEtcFullLoad(t *testing.T) {
	assets := realAssetsDir(t)
	etcDir := filepath.Join(assets, "Etc")

	p, err := NewProvider(etcDir)
	if err != nil {
		t.Fatalf("NewProvider(Etc): %v", err)
	}
	if p.LoadCount() != 0 {
		t.Fatalf("expected lazy init with 0 loads, got %d", p.LoadCount())
	}

	// Etc has 22 .img.json files and 0 subdirectories (EmotionEffect.img/ is a PNG dir).
	files := p.Root().Files()
	if len(files) != 22 {
		t.Fatalf("Etc file count = %d, want 22", len(files))
	}
	if subs := p.Root().Subdirectories(); len(subs) != 0 {
		t.Fatalf("Etc subdirectories = %d, want 0 (PNG .img dirs must be skipped)", len(subs))
	}

	// Load every .img.json in Etc and accumulate node counts.
	loaded := make(map[string]*Node, len(files))
	totalNodes := 0
	for _, f := range files {
		node, err := p.GetData(f.Path())
		if err != nil {
			t.Fatalf("GetData(%q) failed: %v", f.Path(), err)
		}
		if node.Name() != f.Name() {
			t.Fatalf("root node name = %q, want %q", node.Name(), f.Name())
		}
		loaded[f.Name()] = node
		totalNodes += countNodes(node)
	}
	if p.LoadCount() != int64(len(files)) {
		t.Fatalf("LoadCount = %d, want %d", p.LoadCount(), len(files))
	}
	if totalNodes != 110107 {
		t.Fatalf("Etc total node count = %d, want 110107 across all 22 files", totalNodes)
	}

	// Spot check 1: BlockReason.img
	blockReason := loaded["BlockReason.img"]
	if blockReason.ChildCount() != 13 {
		t.Fatalf("BlockReason.img children = %d, want 13", blockReason.ChildCount())
	}
	if got := GetStringPath("1/type", blockReason); got != "HACK" {
		t.Fatalf("BlockReason/1/type = %q, want HACK", got)
	}
	if got := GetStringPath("13/type", blockReason); got != "MEGAPHONE" {
		t.Fatalf("BlockReason/13/type = %q, want MEGAPHONE", got)
	}

	// Spot check 2: EmotionEffect.img (canvas + vector + int)
	emotion := loaded["EmotionEffect.img"]
	oops0 := emotion.ChildByPath("oops/0")
	if oops0 == nil || oops0.Type() != TypeCanvas {
		t.Fatalf("EmotionEffect/oops/0 = %v, want TypeCanvas", oops0)
	}
	if oops0.CanvasPath() != "EmotionEffect.img/oops/0.png" || oops0.Width() != 11 || oops0.Height() != 17 {
		t.Fatalf("EmotionEffect/oops/0 canvas = (%q, %dx%d)", oops0.CanvasPath(), oops0.Width(), oops0.Height())
	}
	if got := GetPointPath("origin", oops0); got != (Point{-2, 82}) {
		t.Fatalf("EmotionEffect/oops/0/origin = %v, want {-2 82}", got)
	}
	if got := GetIntPath("delay", oops0); got != 300 {
		t.Fatalf("EmotionEffect/oops/0/delay = %d, want 300", got)
	}

	// Spot check 3: MakeCharInfo.img (integers + _order reordering)
	makeChar := loaded["MakeCharInfo.img"]
	if got := GetIntPath("Info/CharMale/0/0", makeChar); got != 20000 {
		t.Fatalf("MakeCharInfo/Info/CharMale/0/0 = %d, want 20000", got)
	}
	hairNames := makeChar.ChildByPath("Name/CharMale/1")
	var hairOrder []string
	for _, c := range hairNames.Children() {
		hairOrder = append(hairOrder, c.Name())
	}
	if want := []string{"30030", "30020", "30000"}; !reflect.DeepEqual(hairOrder, want) {
		t.Fatalf("MakeCharInfo/Name/CharMale/1 order = %v, want %v", hairOrder, want)
	}
	if got := GetStringPath("30030", hairNames); got != "Buzz Hair" {
		t.Fatalf("MakeCharInfo/Name/CharMale/1/30030 = %q, want Buzz Hair", got)
	}

	// Spot check 4: Commodity.img (large file)
	commodity := loaded["Commodity.img"]
	if got := GetIntPath("0/SN", commodity); got != 10000000 {
		t.Fatalf("Commodity/0/SN = %d, want 10000000", got)
	}
	if got := GetIntPath("0/ItemId", commodity); got != 1002000 {
		t.Fatalf("Commodity/0/ItemId = %d, want 1002000", got)
	}
	if got := GetIntPath("0/Price", commodity); got != 300 {
		t.Fatalf("Commodity/0/Price = %d, want 300", got)
	}

	// Spot check 5: QuestCategory.img & MedalQuestCategory.img (UTF-8) & ScanBlock.img (empty)
	if got := GetStringPath("30", loaded["QuestCategory.img"]); got != "Victoria Island" {
		t.Fatalf("QuestCategory/30 = %q, want Victoria Island", got)
	}
	if got := GetStringPath("0", loaded["MedalQuestCategory.img"]); got != "직업" {
		t.Fatalf("MedalQuestCategory/0 = %q, want 직업", got)
	}
	if loaded["ScanBlock.img"].Type() != TypeProperty || loaded["ScanBlock.img"].ChildCount() != 0 {
		t.Fatalf("ScanBlock.img unexpected: type=%v children=%d", loaded["ScanBlock.img"].Type(), loaded["ScanBlock.img"].ChildCount())
	}

	t.Logf("Etc loaded cleanly: %d files, %d total nodes", len(files), totalNodes)
}

func TestRealAssetsUOLSoundAndConvex(t *testing.T) {
	assets := realAssetsDir(t)

	// UOL with ".." relative path in Item/Cash/0501.img.json.
	itemProvider, err := NewProvider(filepath.Join(assets, "Item"))
	if err != nil {
		t.Fatalf("NewProvider(Item): %v", err)
	}
	if itemProvider.LoadCount() != 0 {
		t.Fatalf("Item provider loaded eagerly: %d", itemProvider.LoadCount())
	}

	cash0501, err := itemProvider.GetData("Cash/0501.img")
	if err != nil {
		t.Fatalf("GetData(Cash/0501.img): %v", err)
	}
	rawUOL := cash0501.ChildByPath("05010007/effect/stand2/0")
	if rawUOL == nil || rawUOL.Type() != TypeUOL || GetString(rawUOL) != "../stand1/0" {
		t.Fatalf("05010007/effect/stand2/0 = (%v, %v), want TypeUOL ../stand1/0", rawUOL.Type(), rawUOL.Data())
	}
	target := rawUOL.Resolve()
	if target == nil || target.Type() != TypeCanvas || target.Width() == 0 {
		t.Fatalf("resolved ../stand1/0 = %v (type=%v w=%d)", target, target.Type(), target.Width())
	}
	if want := cash0501.ChildByPath("05010007/effect/stand1/0"); target != want {
		t.Fatalf("resolved UOL pointer mismatch: got %q, want %q", FullDataPath(target), FullDataPath(want))
	}

	// Sibling UOL in Item/Install/0399.img.json.
	inst0399, err := itemProvider.GetData("Install/0399.img")
	if err != nil {
		t.Fatalf("GetData(Install/0399.img): %v", err)
	}
	iconRaw := inst0399.ChildByPath("03994142/info/iconRaw")
	if iconRaw == nil || iconRaw.Type() != TypeUOL || GetString(iconRaw) != "icon" {
		t.Fatalf("03994142/info/iconRaw = %v", iconRaw)
	}
	if resolved := iconRaw.Resolve(); resolved != inst0399.ChildByPath("03994142/info/icon") {
		t.Fatalf("sibling UOL mismatch: got %v", resolved)
	}

	// Sound node in Sound/Bgm00.img.json.
	soundProvider, err := NewProvider(filepath.Join(assets, "Sound"))
	if err != nil {
		t.Fatalf("NewProvider(Sound): %v", err)
	}
	bgm00, err := soundProvider.GetData("Bgm00.img")
	if err != nil {
		t.Fatalf("GetData(Bgm00.img): %v", err)
	}
	sleepy := bgm00.Child("SleepyWood")
	if sleepy == nil || sleepy.Type() != TypeSound || sleepy.SoundPath() != "Bgm00.img/SleepyWood.mp3" || sleepy.SoundDurationMS() != 166635 {
		t.Fatalf("SleepyWood = (%v, %q, %d)", sleepy.Type(), sleepy.SoundPath(), sleepy.SoundDurationMS())
	}

	// Convex node in Map/Tile/allblackTile.img.json.
	mapProvider, err := NewProvider(filepath.Join(assets, "Map"))
	if err != nil {
		t.Fatalf("NewProvider(Map): %v", err)
	}
	if mapProvider.LoadCount() != 0 {
		t.Fatalf("Map provider loaded eagerly: %d", mapProvider.LoadCount())
	}
	tile, err := mapProvider.GetData("Tile/allblackTile.img")
	if err != nil {
		t.Fatalf("GetData(Tile/allblackTile.img): %v", err)
	}
	fh := tile.ChildByPath("enH0/0/foothold")
	if fh == nil || fh.Type() != TypeConvex || fh.ChildCount() != 2 {
		t.Fatalf("enH0/0/foothold = (%v, count=%d)", fh.Type(), fh.ChildCount())
	}
	fhKids := fh.Children()
	if GetPoint(fhKids[0]) != (Point{0, -25}) || GetPoint(fhKids[1]) != (Point{90, -25}) {
		t.Fatalf("foothold points = (%v, %v)", fhKids[0].Data(), fhKids[1].Data())
	}
}
