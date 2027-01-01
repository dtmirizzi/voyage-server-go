package gamemap

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/data"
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

func TestMapPathAndMapStringPath(t *testing.T) {
	pathTests := []struct {
		id   int
		want string
	}{
		{0, "Map/Map0/000000000.img"},
		{10000, "Map/Map0/000010000.img"},
		{100000000, "Map/Map1/100000000.img"},
		{130030000, "Map/Map1/130030000.img"},
		{200000000, "Map/Map2/200000000.img"},
		{910000000, "Map/Map9/910000000.img"},
	}
	for _, tt := range pathTests {
		if got := MapPath(tt.id); got != tt.want {
			t.Errorf("MapPath(%d) = %q, want %q", tt.id, got, tt.want)
		}
	}

	strTests := []struct {
		id   int
		want string
	}{
		{0, "maple/0"},
		{100000000, "victoria/100000000"},
		{130030000, "victoria/130030000"},
		{200000000, "ossyria/200000000"},
		{300000000, "elin/300000000"},
		{540000000, "singapore/540000000"},
		{600000000, "MasteriaGL/600000000"},
		{677000000, "Episode1GL/677000000"},
		{680000000, "weddingGL/680000000"},
		{680100000, "etc/680100000"},
		{682000000, "HalloweenGL/682000000"},
		{683000000, "event/683000000"},
		{800000000, "jp/800000000"},
		{889100000, "etc/889100000"},
		{910000000, "etc/910000000"},
	}
	for _, tt := range strTests {
		if got := MapStringPath(tt.id); got != tt.want {
			t.Errorf("MapStringPath(%d) = %q, want %q", tt.id, got, tt.want)
		}
	}
}

func TestFootholdTreeSearchWallAndSlope(t *testing.T) {
	// Stacked flat platforms at y=0, y=100, y=250 plus a sloped platform and a wall.
	tree := NewFootholdTree(data.Point{X: -500, Y: -200}, data.Point{X: 500, Y: 400})
	fhs := []*Foothold{
		{ID: 1, Layer: 1, Group: 0, X1: -100, Y1: 0, X2: 100, Y2: 0},
		{ID: 2, Layer: 1, Group: 0, X1: -150, Y1: 100, X2: 150, Y2: 100},
		{ID: 3, Layer: 1, Group: 0, X1: -200, Y1: 250, X2: 200, Y2: 250},
		{ID: 4, Layer: 1, Group: 0, X1: 200, Y1: 200, X2: 300, Y2: 100},   // upward slope (-1)
		{ID: 5, Layer: 1, Group: 0, X1: -200, Y1: 250, X2: -200, Y2: 150}, // vertical wall
	}
	for _, fh := range fhs {
		tree.Insert(fh)
	}

	if tree.Count() != 5 || len(tree.All()) != 5 || tree.ByID(3) != fhs[2] {
		t.Fatalf("unexpected tree stats: count=%d byID(3)=%v", tree.Count(), tree.ByID(3))
	}
	if tree.MinDropX() != -200 || tree.MaxDropX() != 300 {
		t.Fatalf("drop X bounds = [%d, %d], want [-200, 300]", tree.MinDropX(), tree.MaxDropX())
	}
	if !fhs[4].IsWall() || fhs[0].IsWall() {
		t.Fatal("IsWall classification mismatch")
	}
	if got := fhs[3].CalculateFooting(250); got != 150 {
		t.Fatalf("CalculateFooting(250) on slope = %d, want 150", got)
	}

	// Point above all platforms -> top platform (ID 1, y=0).
	if pt, ok := tree.CalcPointBelow(data.Point{X: 0, Y: -50}); !ok || pt != (data.Point{X: 0, Y: 0}) {
		t.Fatalf("above all = (%v, %v), want (0, 0)", pt, ok)
	}
	// Point between y=0 and y=100 -> middle platform (ID 2, y=100).
	if fh := tree.FindBelow(data.Point{X: 0, Y: 10}); fh == nil || fh.ID != 2 {
		t.Fatalf("between 0 and 100 = %v, want fh 2", fh)
	}
	// Point below middle platform -> falls to lowest foothold (ID 3, y=250).
	if fh := tree.FindBelow(data.Point{X: 0, Y: 150}); fh == nil || fh.ID != 3 {
		t.Fatalf("below middle = %v, want fh 3 (lowest)", fh)
	}
	// Point below lowest foothold -> nil.
	if fh := tree.FindBelow(data.Point{X: 0, Y: 251}); fh != nil {
		t.Fatalf("below lowest = %v, want nil", fh)
	}
	// Point above sloped foothold at midpoint x=250:
	// Java's cos(atan(1))*(50/cos(atan(1))) evaluates to 49.99999999999999,
	// truncating to 49 -> 200 - 49 = 151 (exact IEEE-754 parity with FootholdTree.java).
	if pt, ok := tree.CalcPointBelow(data.Point{X: 250, Y: 100}); !ok || pt != (data.Point{X: 250, Y: 151}) {
		t.Fatalf("above slope = (%v, %v), want (250, 151)", pt, ok)
	}

	// FindWall across x=-200 at y=200 hits wall ID 5; mismatched Y returns error.
	wall, err := tree.FindWall(data.Point{X: -250, Y: 200}, data.Point{X: -150, Y: 200})
	if err != nil || wall == nil || wall.ID != 5 {
		t.Fatalf("FindWall = (%v, %v), want fh 5", wall, err)
	}
	if _, err := tree.FindWall(data.Point{X: 0, Y: 10}, data.Point{X: 10, Y: 20}); !errors.Is(err, ErrMismatchedWallY) {
		t.Fatalf("FindWall mismatched Y err = %v, want ErrMismatchedWallY", err)
	}
}

func TestRegistryLazyCacheLinkAndConcurrency(t *testing.T) {
	assets := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(assets, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}

	mustWrite("String/Map.img.json", `{
		"maple": {
			"1": {"streetName": "Test Road", "mapName": "Base Map"},
			"2": {"streetName": "Test Road", "mapName": "Linked Map"}
		}
	}`)
	mustWrite("Map/Map/Map0/000000001.img.json", `{
		"info": {
			"town": 1,
			"returnMap": 1,
			"forcedReturn": 999999999,
			"bgm": "Bgm00/Test",
			"mobRate": 1.5,
			"fieldLimit": 17,
			"VRTop": -200, "VRBottom": 200, "VRLeft": -300, "VRRight": 300,
			"onFirstUserEnter": "",
			"onUserEnter": "enterScript"
		},
		"portal": {
			"0": {"pn": "sp", "pt": 0, "x": 0, "y": 50, "tm": 999999999, "tn": ""},
			"1": {"pn": "out00", "pt": 2, "x": 100, "y": 95, "tm": 2, "tn": "in00"},
			"2": {"pn": "doorA", "pt": 6, "x": 50, "y": 95, "tm": 999999999, "tn": ""},
			"3": {"pn": "doorB", "pt": 6, "x": 60, "y": 95, "tm": 999999999, "tn": ""}
		},
		"foothold": {
			"1": {
				"0": {
					"1": {"x1": -250, "y1": 100, "x2": 250, "y2": 100, "prev": 0, "next": 0}
				}
			}
		},
		"life": {
			"0": {"type": "m", "id": "100100", "x": 10, "y": 90, "fh": 1, "cy": 100, "rx0": -50, "rx1": 50, "mobTime": 5},
			"1": {"type": "n", "id": "1012000", "x": -10, "y": 90, "fh": 1, "cy": 100, "rx0": -60, "rx1": 40, "hide": 1}
		},
		"reactor": {
			"0": {"id": "1002000", "name": "box", "x": 20, "y": 100, "f": 0, "reactorTime": 30}
		},
		"area": {
			"0": {"x1": -100, "y1": -50, "x2": 100, "y2": 50}
		},
		"seat": {"0": [0, 95], "1": [10, 95]},
		"back": {"0": {"type": 3}, "1": {}}
	}`)
	// Map 2 links its geometry/portals/life to Map 1.
	mustWrite("Map/Map/Map0/000000002.img.json", `{
		"info": {
			"link": "1",
			"returnMap": 1,
			"bgm": "Bgm00/Linked",
			"VRTop": -200, "VRBottom": 200, "VRLeft": -300, "VRRight": 300
		}
	}`)

	reg, err := NewRegistryFromAssets(assets)
	if err != nil {
		t.Fatalf("NewRegistryFromAssets: %v", err)
	}
	if reg.LoadedCount() != 0 || reg.IsLoaded(1) {
		t.Fatalf("registry loaded eagerly: count=%d", reg.LoadedCount())
	}

	// Concurrent Get(1) must return the exact same cached *Map pointer cleanly under -race.
	const workers = 8
	results := make([]*Map, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			m, err := reg.Get(1)
			if err != nil {
				t.Errorf("Get(1) err: %v", err)
				return
			}
			results[idx] = m
		}(i)
	}
	wg.Wait()

	m1 := results[0]
	for i := 1; i < workers; i++ {
		if results[i] != m1 {
			t.Fatalf("concurrent Get(1) returned distinct pointers")
		}
	}
	if !reg.IsLoaded(1) || reg.LoadedCount() != 1 {
		t.Fatalf("cache state wrong: loaded=%v count=%d", reg.IsLoaded(1), reg.LoadedCount())
	}

	// Check parsed fields on Map 1.
	// server/maps/MapFactory.java: the type of each "back" layer, 0 without one.
	if want := map[int]int{0: 3, 1: 0}; !maps.Equal(m1.BackTypes, want) {
		t.Errorf("back types %v, want %v", m1.BackTypes, want)
	}
	if m1.Name != "Base Map" || m1.StreetName != "Test Road" || m1.BGM != "Bgm00/Test" {
		t.Fatalf("metadata mismatch: %q / %q / %q", m1.Name, m1.StreetName, m1.BGM)
	}
	if m1.OnFirstUserEnter != "1" || m1.OnUserEnter != "enterScript" {
		t.Fatalf("enter scripts = (%q, %q)", m1.OnFirstUserEnter, m1.OnUserEnter)
	}
	if !m1.HasFieldLimit(FieldLimitJump) || !m1.HasFieldLimit(FieldLimitCannotMigrate) || m1.HasFieldLimit(FieldLimitDoor) {
		t.Fatalf("fieldLimit = %#x", m1.FieldLimit)
	}
	if len(m1.Portals) != 4 || len(m1.SpawnPoints()) != 1 {
		t.Fatalf("portals=%d spawns=%d", len(m1.Portals), len(m1.SpawnPoints()))
	}
	// Door portals get sequential IDs starting at 0x80.
	if p := m1.PortalByName("doorA"); p == nil || p.ID != 0x80 {
		t.Fatalf("doorA = %v, want ID 0x80", p)
	}
	if p := m1.PortalByName("doorB"); p == nil || p.ID != 0x81 {
		t.Fatalf("doorB = %v, want ID 0x81", p)
	}
	if len(m1.MobSpawns) != 1 || m1.MobSpawns[0].ID != 100100 || m1.MobSpawns[0].MobTime != 5 {
		t.Fatalf("MobSpawns = %+v", m1.MobSpawns)
	}
	if len(m1.NPCSpawns) != 1 || m1.NPCSpawns[0].ID != 1012000 || !m1.NPCSpawns[0].Hide {
		t.Fatalf("NPCSpawns = %+v", m1.NPCSpawns)
	}
	if len(m1.Reactors) != 1 || m1.Reactors[0].Name != "box" || m1.Seats != 2 || len(m1.Areas) != 1 {
		t.Fatalf("reactors=%d seats=%d areas=%d", len(m1.Reactors), m1.Seats, len(m1.Areas))
	}

	// CalcDropPos lands on y=100 inside bounds.
	drop := m1.CalcDropPos(data.Point{X: 10, Y: 50}, data.Point{X: 0, Y: 100})
	if drop != (data.Point{X: 10, Y: 100}) {
		t.Fatalf("CalcDropPos = %v, want (10, 100)", drop)
	}

	// Linked map 2 inherits Map 1's portals/footholds/life while keeping its own info/name.
	m2, err := reg.Get(2)
	if err != nil {
		t.Fatalf("Get(2) linked map failed: %v", err)
	}
	if m2.Name != "Linked Map" || m2.Link != 1 || m2.BGM != "Bgm00/Linked" {
		t.Fatalf("linked map info = (%q, link=%d, bgm=%q)", m2.Name, m2.Link, m2.BGM)
	}
	if m2.Footholds.Count() != 1 || len(m2.Portals) != 4 || len(m2.Life) != 2 {
		t.Fatalf("linked map body not inherited: fhs=%d portals=%d life=%d", m2.Footholds.Count(), len(m2.Portals), len(m2.Life))
	}

	// Reset reloads a fresh *Map instance.
	m1Reloaded, err := reg.Reset(1)
	if err != nil || m1Reloaded == m1 {
		t.Fatalf("Reset(1) = (%p, %v), want fresh instance", m1Reloaded, err)
	}

	// Missing map returns os.ErrNotExist.
	if _, err := reg.Get(999999); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Get(999999) err = %v, want os.ErrNotExist", err)
	}
}

func TestRealAssetsMaps0_100000000_130030000(t *testing.T) {
	assets := realAssetsDir(t)
	reg, err := NewRegistryFromAssets(assets)
	if err != nil {
		t.Fatalf("NewRegistryFromAssets: %v", err)
	}
	if reg.LoadedCount() != 0 {
		t.Fatalf("expected 0 maps loaded initially, got %d", reg.LoadedCount())
	}

	// Map 0 — Entrance - Mushroom Town Training Camp (Maple Island).
	m0, err := reg.Get(0)
	if err != nil {
		t.Fatalf("Get(0): %v", err)
	}
	if m0.Name != "Entrance - Mushroom Town Training Camp" || m0.StreetName != "Maple Road" {
		t.Fatalf("map 0 names = (%q, %q)", m0.StreetName, m0.Name)
	}
	if m0.BGM != "Bgm00/GoPicnic" || m0.ReturnMap != 10000 || m0.ForcedReturnMap != 10000 || m0.OnUserEnter != "goAdventure" {
		t.Fatalf("map 0 info mismatch: bgm=%q ret=%d forced=%d enter=%q", m0.BGM, m0.ReturnMap, m0.ForcedReturnMap, m0.OnUserEnter)
	}
	if m0.Bounds != (Rect{X: -400, Y: -300, Width: 800, Height: 600}) {
		t.Fatalf("map 0 bounds = %+v", m0.Bounds)
	}
	if len(m0.Portals) != 1 || m0.Footholds.Count() != 13 || len(m0.Life) != 0 || len(m0.MobSpawns) != 0 || len(m0.NPCSpawns) != 0 {
		t.Fatalf("map 0 counts = portals:%d fhs:%d life:%d (mobs:%d npcs:%d)",
			len(m0.Portals), m0.Footholds.Count(), len(m0.Life), len(m0.MobSpawns), len(m0.NPCSpawns))
	}

	// Map 100000000 — Henesys.
	henesys, err := reg.Get(100000000)
	if err != nil {
		t.Fatalf("Get(100000000): %v", err)
	}
	if henesys.Name != "Henesys" || henesys.StreetName != "Victoria Road" {
		t.Fatalf("henesys names = (%q, %q)", henesys.StreetName, henesys.Name)
	}
	if henesys.BGM != "Bgm00/FloralLife" || !henesys.Town || henesys.ReturnMap != 100000000 || henesys.ForcedReturnMap != MapIDNone {
		t.Fatalf("henesys info mismatch: bgm=%q town=%v ret=%d forced=%d", henesys.BGM, henesys.Town, henesys.ReturnMap, henesys.ForcedReturnMap)
	}
	if henesys.MiniMap == nil || henesys.Bounds != (Rect{X: -1068, Y: -661, Width: 7444, Height: 1391}) {
		t.Fatalf("henesys bounds = %+v (miniMap=%+v)", henesys.Bounds, henesys.MiniMap)
	}
	if len(henesys.Portals) != 34 || henesys.Footholds.Count() != 338 || len(henesys.Life) != 30 || len(henesys.MobSpawns) != 0 || len(henesys.NPCSpawns) != 30 {
		t.Fatalf("henesys counts = portals:%d fhs:%d life:%d (mobs:%d npcs:%d)",
			len(henesys.Portals), henesys.Footholds.Count(), len(henesys.Life), len(henesys.MobSpawns), len(henesys.NPCSpawns))
	}
	// Spot-check NPC 1012000 (Regular Cab) in Henesys.
	foundCab := false
	for _, npc := range henesys.NPCSpawns {
		if npc.ID == 1012000 && npc.Pos == (data.Point{X: 149, Y: 267}) && npc.Foothold == 126 {
			foundCab = true
			break
		}
	}
	if !foundCab {
		t.Fatal("expected NPC 1012000 at (149, 267) fh=126 in Henesys")
	}

	// Map 130030000 — Empress's Road: Forest of Beginning 1.
	m130, err := reg.Get(130030000)
	if err != nil {
		t.Fatalf("Get(130030000): %v", err)
	}
	if m130.Name != "Forest of Beginning 1" || m130.StreetName != "Empress's Road" {
		t.Fatalf("map 130030000 names = (%q, %q)", m130.StreetName, m130.Name)
	}
	if m130.BGM != "Bgm18/RaindropFlower" || !m130.Town || m130.FieldLimit != 41196 {
		t.Fatalf("map 130030000 info mismatch: bgm=%q town=%v fieldLimit=%d", m130.BGM, m130.Town, m130.FieldLimit)
	}
	if m130.Bounds != (Rect{X: -2789, Y: -1700, Width: 2788, Height: 2120}) {
		t.Fatalf("map 130030000 bounds = %+v", m130.Bounds)
	}
	if len(m130.Portals) != 3 || m130.Footholds.Count() != 80 || len(m130.Life) != 0 || len(m130.MobSpawns) != 0 || len(m130.NPCSpawns) != 0 {
		t.Fatalf("map 130030000 counts = portals:%d fhs:%d life:%d (mobs:%d npcs:%d)",
			len(m130.Portals), m130.Footholds.Count(), len(m130.Life), len(m130.MobSpawns), len(m130.NPCSpawns))
	}
	west00 := m130.PortalByName("west00")
	if west00 == nil || west00.TargetMap != 130030001 || west00.TargetName != "east00" || west00.Type != PortalTypeMap {
		t.Fatalf("west00 portal = %+v", west00)
	}
	scr00 := m130.PortalByName("scr00")
	if scr00 == nil || scr00.Script != "tutorHelper" || scr00.Type != PortalTypeScriptTouch {
		t.Fatalf("scr00 portal = %+v", scr00)
	}

	if reg.LoadedCount() != 3 {
		t.Fatalf("LoadedCount = %d, want 3", reg.LoadedCount())
	}
}

func TestRealAssetsFootholdBelowHandChecked(t *testing.T) {
	assets := realAssetsDir(t)
	reg, err := NewRegistryFromAssets(assets)
	if err != nil {
		t.Fatalf("NewRegistryFromAssets: %v", err)
	}

	m0, err := reg.Get(0)
	if err != nil {
		t.Fatalf("Get(0): %v", err)
	}
	henesys, err := reg.Get(100000000)
	if err != nil {
		t.Fatalf("Get(100000000): %v", err)
	}
	m130, err := reg.Get(130030000)
	if err != nil {
		t.Fatalf("Get(130030000): %v", err)
	}

	tests := []struct {
		name      string
		m         *Map
		pt        data.Point
		wantFound bool
		wantFHID  int
		wantY     int
	}{
		{
			name:      "map 130030000 above top platform at x=-150",
			m:         m130,
			pt:        data.Point{X: -150, Y: 0},
			wantFound: true,
			wantFHID:  40, // (-222, 50) -> (-123, 50)
			wantY:     50,
		},
		{
			name:      "map 130030000 between fh 40 (y=50) and fh 41 (y=75)",
			m:         m130,
			pt:        data.Point{X: -150, Y: 60},
			wantFound: true,
			wantFHID:  41, // (-282, 75) -> (-65, 75)
			wantY:     75,
		},
		{
			name:      "map 130030000 between fh 41 (y=75) and fh 4 (y=88)",
			m:         m130,
			pt:        data.Point{X: -150, Y: 80},
			wantFound: true,
			wantFHID:  4, // (-180, 88) -> (-90, 88)
			wantY:     88,
		},
		{
			name:      "map 130030000 falls to lowest foothold fh 67 (y=328)",
			m:         m130,
			pt:        data.Point{X: -150, Y: 100},
			wantFound: true,
			wantFHID:  67, // (-180, 328) -> (-90, 328)
			wantY:     328,
		},
		{
			name:      "map 130030000 below lowest foothold returns nil",
			m:         m130,
			pt:        data.Point{X: -150, Y: 400},
			wantFound: false,
		},
		{
			name:      "henesys midpoint above sloped fh 63 (5445,-116)->(5535,-176)",
			m:         henesys,
			pt:        data.Point{X: 5490, Y: -200},
			wantFound: true,
			wantFHID:  63,
			wantY:     -146,
		},
		{
			name:      "map 0 above flat floor fh 6 (0,95)->(90,95)",
			m:         m0,
			pt:        data.Point{X: 50, Y: 0},
			wantFound: true,
			wantFHID:  6,
			wantY:     95,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fh := tt.m.FindFootholdBelow(tt.pt)
			pt, ok := tt.m.CalcPointBelow(tt.pt)
			if ok != tt.wantFound {
				t.Fatalf("CalcPointBelow(%v) found=%v (fh=%v, pt=%v), want found=%v", tt.pt, ok, fh, pt, tt.wantFound)
			}
			if !tt.wantFound {
				if fh != nil {
					t.Fatalf("expected nil fh, got %+v", fh)
				}
				return
			}
			if fh == nil || fh.ID != tt.wantFHID {
				t.Fatalf("FindFootholdBelow(%v) = %+v, want fh ID %d", tt.pt, fh, tt.wantFHID)
			}
			if pt.X != tt.pt.X || pt.Y != tt.wantY {
				t.Fatalf("CalcPointBelow(%v) = %v, want (%d, %d)", tt.pt, pt, tt.pt.X, tt.wantY)
			}
		})
	}
}

func TestCarnival(t *testing.T) {
	maps, err := NewRegistryFromAssets(realAssetsDir(t))
	if err != nil {
		t.Fatal(err)
	}
	m, err := maps.Get(980000101)
	if err != nil {
		t.Fatal(err)
	}
	if c := m.Carnival; c == nil || c.MaxMobs != 10 || c.Shared || len(c.Mobs) != 10 || c.Mobs[9] != (CarnivalMob{ID: 9300136, Cost: 30}) {
		t.Errorf("carnival %+v", c)
	}
	if m, err = maps.Get(100000000); err != nil || m.Carnival != nil {
		t.Errorf("Henesys: %+v, %v", m.Carnival, err)
	}
}
