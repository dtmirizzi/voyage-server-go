package wzsrc_test

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/data/wzsrc"
	"github.com/dtmirizzi/voyage-go/internal/wz"
)

func buildSyntheticWZFile() *wz.File {
	wfxPCM := make([]byte, 16)
	binary.LittleEndian.PutUint16(wfxPCM[0:2], 1) // PCM
	binary.LittleEndian.PutUint16(wfxPCM[2:4], 1)
	binary.LittleEndian.PutUint32(wfxPCM[4:8], 22050)
	binary.LittleEndian.PutUint32(wfxPCM[8:12], 44100)
	binary.LittleEndian.PutUint16(wfxPCM[12:14], 2)
	binary.LittleEndian.PutUint16(wfxPCM[14:16], 16)

	imgRGBA := image.NewNRGBA(image.Rect(0, 0, 4, 3))
	imgRGBA.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 255})

	mainImg := &wz.Image{
		Name: "Test.img",
		Children: []*wz.Node{
			wz.PropertyNode("ordered",
				wz.StringNode("b", "second"),
				wz.StringNode("a", "first"),
				wz.StringNode("10", "ten"),
				wz.StringNode("2", "two"),
			),
			wz.PropertyNode("dups",
				wz.Int32Node("k", 1),
				wz.StringNode("other", "keep"),
				wz.Int32Node("k", 2),
			),
			wz.PropertyNode("scalars",
				wz.NullNode("nullVal"),
				wz.Int16Node("i16", -123),
				wz.Int32Node("i32", 100000),
				wz.Int64Node("i64", 9000000000000),
				wz.Float32Node("f32Zero", 0),
				wz.Float32Node("f32Whole", 2.0),
				wz.Float32Node("f32Frac", 1.5),
				wz.Float64Node("f64Frac", 3.25),
				wz.StringNode("escaped", "quote\"slash\\nl\ntab\tctrl\x01한글"),
			),
			wz.VectorNode("vec", -39, 60),
			wz.ConvexNode("convex",
				wz.VectorNode("0", 0, -25),
				wz.VectorNode("1", 90, -25),
			),
			wz.PropertyNode("anim",
				wz.CanvasNode("0", &wz.Canvas{
					Width:  4,
					Height: 3,
					Format: wz.FormatBGRA8888,
					Image:  imgRGBA,
				},
					wz.VectorNode("origin", -2, 12),
					wz.Int32Node("delay", 300),
				),
				wz.UOLNode("1", "0"),
			),
			wz.SoundNode("bgm", &wz.Sound{
				DurationMs: 12345,
				Header:     make([]byte, 51),
				Data:       []byte{0xFF, 0xFB, 0x90, 0x00},
			}),
			wz.SoundNode("sfx", &wz.Sound{
				DurationMs: 500,
				Header:     make([]byte, 51),
				WaveFormat: wfxPCM,
				Data:       []byte{0x01, 0x02, 0x03, 0x04},
			}),
		},
	}

	nestedImg := &wz.Image{
		Name: "100000000.img",
		Children: []*wz.Node{
			wz.PropertyNode("info",
				wz.Int32Node("town", 1),
				wz.StringNode("bgm", "Bgm00/GoPicnic"),
			),
		},
	}

	return &wz.File{
		Copyright: wz.DefaultCopyright,
		Version:   wz.DefaultVersion,
		Root: &wz.Dir{
			Name: "",
			Images: []*wz.Image{
				mainImg,
			},
			Dirs: []*wz.Dir{
				{
					Name: "Sub",
					Images: []*wz.Image{
						nestedImg,
					},
				},
			},
		},
	}
}

func TestSyntheticWzProviderAllShapes(t *testing.T) {
	wzPath := filepath.Join(t.TempDir(), "Synthetic.wz")
	if err := wz.WriteFile(wzPath, buildSyntheticWZFile()); err != nil {
		t.Fatalf("wz.WriteFile: %v", err)
	}

	prov, err := wzsrc.Open(wzPath)
	if err != nil {
		t.Fatalf("wzsrc.Open: %v", err)
	}

	if prov.Root().Name() != "Synthetic" || prov.Root().Parent() != nil {
		t.Fatalf("root = (%q, parent=%v)", prov.Root().Name(), prov.Root().Parent())
	}
	if prov.LoadCount() != 0 {
		t.Fatalf("initial LoadCount = %d, want 0", prov.LoadCount())
	}

	// Verify directory navigation & FileEntry metadata.
	fMain := prov.Root().File("Test.img")
	if fMain == nil || fMain.Path() != "Test.img" || fMain.Parent() != prov.Root() {
		t.Fatalf("Test.img FileEntry = %+v", fMain)
	}
	sub := prov.Root().Subdirectory("Sub")
	if sub == nil || sub.Parent() != prov.Root() {
		t.Fatalf("Sub dir = %+v", sub)
	}
	fNested := sub.File("100000000.img")
	if fNested == nil || fNested.Path() != "Sub/100000000.img" || fNested.Parent() != sub {
		t.Fatalf("nested FileEntry = %+v", fNested)
	}

	// Missing asset returns os.ErrNotExist.
	if _, err := prov.GetData("Missing.img"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing GetData err = %v, want os.ErrNotExist", err)
	}

	root, err := prov.GetData("Test.img")
	if err != nil {
		t.Fatalf("GetData(Test.img): %v", err)
	}
	if prov.LoadCount() != 1 {
		t.Fatalf("LoadCount = %d, want 1", prov.LoadCount())
	}
	if root.Name() != "Test.img" || root.Type() != data.TypeProperty {
		t.Fatalf("root = (%q, %v)", root.Name(), root.Type())
	}

	// Child order preserved exactly (NOT alphabetically/numerically re-sorted).
	var gotOrder []string
	for _, c := range root.Child("ordered").Children() {
		gotOrder = append(gotOrder, c.Name())
	}
	if want := []string{"b", "a", "10", "2"}; !reflect.DeepEqual(gotOrder, want) {
		t.Fatalf("ordered children = %v, want %v", gotOrder, want)
	}

	// Duplicate keys: last value wins at first-seen position.
	dups := root.Child("dups").Children()
	if len(dups) != 2 || dups[0].Name() != "k" || data.GetInt(dups[0]) != 2 || dups[1].Name() != "other" {
		t.Fatalf("dups = %v", dups)
	}

	// Scalars.
	sc := root.Child("scalars")
	if sc.Child("nullVal").Type() != data.TypeImg0x00 {
		t.Fatalf("nullVal type = %v, want IMG_0x00", sc.Child("nullVal").Type())
	}
	if data.GetIntPath("i16", sc) != -123 || data.GetIntPath("i32", sc) != 100000 {
		t.Fatalf("ints mismatch")
	}
	if sc.Child("i64").Data() != int64(9000000000000) {
		t.Fatalf("i64 = %#v", sc.Child("i64").Data())
	}
	if sc.Child("f32Zero").Type() != data.TypeInt || sc.Child("f32Zero").Data() != int64(0) {
		t.Fatalf("f32Zero = (%v, %#v)", sc.Child("f32Zero").Type(), sc.Child("f32Zero").Data())
	}
	if sc.Child("f32Whole").Type() != data.TypeInt || sc.Child("f32Whole").Data() != int64(2) {
		t.Fatalf("f32Whole = (%v, %#v)", sc.Child("f32Whole").Type(), sc.Child("f32Whole").Data())
	}
	if sc.Child("f32Frac").Type() != data.TypeFloat || data.GetDouble(sc.Child("f32Frac")) != 1.5 {
		t.Fatalf("f32Frac = (%v, %#v)", sc.Child("f32Frac").Type(), sc.Child("f32Frac").Data())
	}
	if sc.Child("f64Frac").Type() != data.TypeFloat || data.GetDouble(sc.Child("f64Frac")) != 3.25 {
		t.Fatalf("f64Frac = (%v, %#v)", sc.Child("f64Frac").Type(), sc.Child("f64Frac").Data())
	}
	if want := "quote\"slash\\nl\ntab\tctrl\x01한글"; data.GetStringPath("escaped", sc) != want {
		t.Fatalf("escaped = %q, want %q", data.GetStringPath("escaped", sc), want)
	}

	// Vector and Convex.
	if got := data.GetPointPath("vec", root); got != (data.Point{X: -39, Y: 60}) {
		t.Fatalf("vec = %+v", got)
	}
	cx := root.Child("convex")
	if cx.Type() != data.TypeConvex || cx.ChildCount() != 2 {
		t.Fatalf("convex = (%v, %d)", cx.Type(), cx.ChildCount())
	}
	if data.GetPoint(cx.Children()[0]) != (data.Point{X: 0, Y: -25}) ||
		data.GetPoint(cx.Children()[1]) != (data.Point{X: 90, Y: -25}) {
		t.Fatalf("convex points mismatch")
	}

	// Canvas and UOL resolution.
	cv := root.ChildByPath("anim/0")
	if cv == nil || cv.Type() != data.TypeCanvas || cv.Width() != 4 || cv.Height() != 3 || cv.CanvasPath() != "Test.img/anim/0.png" {
		t.Fatalf("canvas = (%v, %dx%d, %q)", cv.Type(), cv.Width(), cv.Height(), cv.CanvasPath())
	}
	if got := data.GetPointPath("origin", cv); got != (data.Point{X: -2, Y: 12}) {
		t.Fatalf("canvas/origin = %+v", got)
	}
	uol := root.ChildByPath("anim/1")
	if uol == nil || uol.Type() != data.TypeUOL || data.GetString(uol) != "0" {
		t.Fatalf("uol = (%v, %q)", uol.Type(), data.GetString(uol))
	}
	if resolved := root.ResolvePath("anim/1/delay"); data.GetInt(resolved) != 300 {
		t.Fatalf("ResolvePath(anim/1/delay) = %d, want 300", data.GetInt(resolved))
	}

	// Sounds (MP3 & WAV).
	bgm := root.Child("bgm")
	if bgm.Type() != data.TypeSound || bgm.SoundPath() != "Test.img/bgm.mp3" || bgm.SoundDurationMS() != 12345 {
		t.Fatalf("bgm = (%v, %q, %d)", bgm.Type(), bgm.SoundPath(), bgm.SoundDurationMS())
	}
	sfx := root.Child("sfx")
	if sfx.Type() != data.TypeSound || sfx.SoundPath() != "Test.img/sfx.wav" || sfx.SoundDurationMS() != 500 {
		t.Fatalf("sfx = (%v, %q, %d)", sfx.Type(), sfx.SoundPath(), sfx.SoundDurationMS())
	}

	// Nested image accepts both ".img" and ".img.json".
	nested, err := prov.GetData("Sub/100000000.img.json")
	if err != nil {
		t.Fatalf("GetData(Sub/100000000.img.json): %v", err)
	}
	if data.GetIntPath("info/town", nested) != 1 || data.GetStringPath("info/bgm", nested) != "Bgm00/GoPicnic" {
		t.Fatalf("nested data mismatch")
	}

	// Concurrent reads must be race-free.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				n, err := prov.GetData("Test.img")
				if err != nil || data.GetIntPath("anim/0/delay", n) != 300 {
					t.Errorf("concurrent GetData failed: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func resolveRealDirs(t testing.TB) (wzDir, assetsDir string) {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("cannot resolve home dir: %v", err)
	}

	wzDir = os.Getenv("WZ_DIR")
	if wzDir == "" {
		wzDir = filepath.Join(home, "Downloads", "wz83-staging")
	}
	if info, err := os.Stat(wzDir); err != nil || !info.IsDir() {
		t.Skipf("real WZ files not available at %s (set WZ_DIR to override): %v", wzDir, err)
	}

	assetsDir = os.Getenv("ASSETS_PATH")
	if assetsDir == "" {
		assetsDir = filepath.Join(home, "voyage-monorepo", "voyage-assets")
	}
	if info, err := os.Stat(assetsDir); err != nil || !info.IsDir() {
		t.Skipf("extracted JSON assets not available at %s (set ASSETS_PATH to override): %v", assetsDir, err)
	}
	return wzDir, assetsDir
}

// TestRealWZParityWithJSON performs a full directory and node-by-node deep
// comparison between WzProvider (direct from .wz) and data.Provider (extracted
// JSON) across Base.wz, TamingMob.wz, Etc.wz, String.wz, and Quest.wz.
func TestRealWZParityWithJSON(t *testing.T) {
	wzDir, assetsDir := resolveRealDirs(t)

	archives := []string{"Base", "TamingMob", "Etc", "String", "Quest"}
	for _, name := range archives {
		t.Run(name, func(t *testing.T) {
			wzPath := filepath.Join(wzDir, name+".wz")
			jsonDir := filepath.Join(assetsDir, name)

			wzProv, err := wzsrc.Open(wzPath)
			if err != nil {
				t.Fatalf("wzsrc.Open(%s): %v", wzPath, err)
			}
			jsonProv, err := data.NewProvider(jsonDir)
			if err != nil {
				t.Fatalf("data.NewProvider(%s): %v", jsonDir, err)
			}

			var imgPaths []string
			compareDirs(t, name, wzProv.Root(), jsonProv.Root(), &imgPaths)

			totalNodes := 0
			for _, rel := range imgPaths {
				wzTree, err := wzProv.GetData(rel)
				if err != nil {
					t.Fatalf("%s/%s: wzsrc.GetData: %v", name, rel, err)
				}
				jsonTree, err := jsonProv.GetData(rel)
				if err != nil {
					t.Fatalf("%s/%s: data.GetData: %v", name, rel, err)
				}
				nodes, err := compareNodes(name+"/"+rel, wzTree, jsonTree)
				if err != nil {
					t.Fatalf("parity mismatch: %v", err)
				}
				totalNodes += nodes
			}

			t.Logf("%s.wz parity OK: %d .img files, %d nodes matched byte-for-byte", name, len(imgPaths), totalNodes)
		})
	}
}

func isEmptyWzDir(d *wzsrc.Directory) bool {
	if len(d.Files()) > 0 {
		return false
	}
	for _, sub := range d.Subdirectories() {
		if !isEmptyWzDir(sub) {
			return false
		}
	}
	return true
}

func compareDirs(t *testing.T, path string, wzDir *wzsrc.Directory, jsonDir *data.Directory, imgPaths *[]string) {
	t.Helper()
	if wzDir.Name() != jsonDir.Name() {
		t.Fatalf("%s: dir name mismatch: wz=%q json=%q", path, wzDir.Name(), jsonDir.Name())
	}

	// wz-extract.mjs only creates directories on disk when writing an .img.json
	// inside them, so empty WZ mount-point stubs (e.g. Base.wz's 15 empty child
	// dirs for Character/Map/etc.) do not exist in voyage-assets.
	var wzSubs []*wzsrc.Directory
	emptySkipped := 0
	for _, sub := range wzDir.Subdirectories() {
		if isEmptyWzDir(sub) {
			emptySkipped++
			continue
		}
		wzSubs = append(wzSubs, sub)
	}
	if emptySkipped > 0 {
		t.Logf("%s: skipped %d empty WZ stub subdirs not materialized by JSON extractor", path, emptySkipped)
	}

	jsonSubs := jsonDir.Subdirectories()
	if len(wzSubs) != len(jsonSubs) {
		t.Fatalf("%s: non-empty subdir count mismatch: wz=%d json=%d", path, len(wzSubs), len(jsonSubs))
	}
	for i := range wzSubs {
		if wzSubs[i].Name() != jsonSubs[i].Name() {
			t.Fatalf("%s: subdir[%d] name mismatch: wz=%q json=%q", path, i, wzSubs[i].Name(), jsonSubs[i].Name())
		}
		compareDirs(t, path+"/"+wzSubs[i].Name(), wzSubs[i], jsonSubs[i], imgPaths)
	}

	wzFiles := wzDir.Files()
	jsonFiles := jsonDir.Files()
	if len(wzFiles) != len(jsonFiles) {
		t.Fatalf("%s: file count mismatch: wz=%d json=%d", path, len(wzFiles), len(jsonFiles))
	}
	for i := range wzFiles {
		if wzFiles[i].Name() != jsonFiles[i].Name() || wzFiles[i].Path() != jsonFiles[i].Path() {
			t.Fatalf("%s: file[%d] mismatch: wz=(%q,%q) json=(%q,%q)",
				path, i, wzFiles[i].Name(), wzFiles[i].Path(), jsonFiles[i].Name(), jsonFiles[i].Path())
		}
		*imgPaths = append(*imgPaths, wzFiles[i].Path())
	}
}

func compareNodes(path string, a, b *data.Node) (int, error) {
	if a == nil && b == nil {
		return 0, nil
	}
	if a == nil || b == nil {
		return 0, fmt.Errorf("%s: nil mismatch (wz=%v json=%v)", path, a != nil, b != nil)
	}
	if a.Name() != b.Name() {
		return 0, fmt.Errorf("%s: name mismatch: wz=%q json=%q", path, a.Name(), b.Name())
	}
	if a.Type() != b.Type() {
		return 0, fmt.Errorf("%s: type mismatch: wz=%v (%#v) json=%v (%#v)", path, a.Type(), a.Data(), b.Type(), b.Data())
	}
	if !equalNodeData(a.Type(), a.Data(), b.Data()) {
		return 0, fmt.Errorf("%s (%v): value mismatch: wz=%#v json=%#v", path, a.Type(), a.Data(), b.Data())
	}
	if a.ChildCount() != b.ChildCount() {
		return 0, fmt.Errorf("%s: child count mismatch: wz=%d json=%d", path, a.ChildCount(), b.ChildCount())
	}

	aKids := a.Children()
	bKids := b.Children()
	count := 1
	for i := range aKids {
		if aKids[i].Parent() != a {
			return 0, fmt.Errorf("%s/%s: wz parent pointer broken", path, aKids[i].Name())
		}
		n, err := compareNodes(path+"/"+aKids[i].Name(), aKids[i], bKids[i])
		if err != nil {
			return 0, err
		}
		count += n
	}
	return count, nil
}

func equalNodeData(kind data.DataType, a, b any) bool {
	if kind == data.TypeFloat || kind == data.TypeDouble {
		fa, okA := a.(float64)
		fb, okB := b.(float64)
		if !okA || !okB {
			return false
		}
		if math.IsNaN(fa) && math.IsNaN(fb) {
			return true
		}
		return fa == fb
	}
	return reflect.DeepEqual(a, b)
}

func collectWzPaths(dir *wzsrc.Directory, out *[]string) {
	for _, sub := range dir.Subdirectories() {
		collectWzPaths(sub, out)
	}
	for _, f := range dir.Files() {
		*out = append(*out, f.Path())
	}
}

func collectJSONPaths(dir *data.Directory, out *[]string) {
	for _, sub := range dir.Subdirectories() {
		collectJSONPaths(sub, out)
	}
	for _, f := range dir.Files() {
		*out = append(*out, f.Path())
	}
}

func BenchmarkEtcWz_RawOpen(b *testing.B) {
	wzDir, _ := resolveRealDirs(b)
	wzPath := filepath.Join(wzDir, "Etc.wz")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := wz.Open(wzPath); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEtcWzSrc_OpenAndLoadAll(b *testing.B) {
	wzDir, _ := resolveRealDirs(b)
	wzPath := filepath.Join(wzDir, "Etc.wz")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		prov, err := wzsrc.Open(wzPath)
		if err != nil {
			b.Fatal(err)
		}
		var paths []string
		collectWzPaths(prov.Root(), &paths)
		for _, p := range paths {
			if _, err := prov.GetData(p); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkEtcJSON_OpenAndLoadAll(b *testing.B) {
	_, assetsDir := resolveRealDirs(b)
	jsonDir := filepath.Join(assetsDir, "Etc")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		prov, err := data.NewProvider(jsonDir)
		if err != nil {
			b.Fatal(err)
		}
		var paths []string
		collectJSONPaths(prov.Root(), &paths)
		for _, p := range paths {
			if _, err := prov.GetData(p); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkEtcWzSrc_GetDataAll(b *testing.B) {
	wzDir, _ := resolveRealDirs(b)
	prov, err := wzsrc.Open(filepath.Join(wzDir, "Etc.wz"))
	if err != nil {
		b.Fatal(err)
	}
	var paths []string
	collectWzPaths(prov.Root(), &paths)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, p := range paths {
			if _, err := prov.GetData(p); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkEtcJSON_GetDataAll(b *testing.B) {
	_, assetsDir := resolveRealDirs(b)
	prov, err := data.NewProvider(filepath.Join(assetsDir, "Etc"))
	if err != nil {
		b.Fatal(err)
	}
	var paths []string
	collectJSONPaths(prov.Root(), &paths)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, p := range paths {
			if _, err := prov.GetData(p); err != nil {
				b.Fatal(err)
			}
		}
	}
}
