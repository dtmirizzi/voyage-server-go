package channel

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// madeMaps loads maps that a test wrote itself, by the path below the assets.
func madeMaps(t *testing.T, files map[string]string) GameMaps {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "String"), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, content := range files {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r, err := gamemap.NewRegistryFromAssets(dir)
	if err != nil {
		t.Fatal(err)
	}
	return GameMaps{r}
}

// A portal of type 5 without a script is closed, but for join00.
// GenericPortal.java isGateClosed.
func TestClosedGate(t *testing.T) {
	t.Parallel()
	portal := func(name string, kind, to string) string {
		return `{"pn": "` + name + `", "pt": ` + kind + `, "tm": ` + to + `, "tn": "sp", "x": 0, "y": 0}`
	}
	maps := madeMaps(t, map[string]string{
		"Map/Map/Map0/000000001.img.json": `{"info": {}, "portal": {"0": ` + portal("sp", "0", "999999999") +
			`, "1": ` + portal("next00", "5", "2") + `, "2": ` + portal("join00", "5", "2") + `}}`,
		"Map/Map/Map0/000000002.img.json": `{"info": {}, "portal": {"0": ` + portal("sp", "0", "999999999") + `}}`,
	})
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.send(mapLoaded())
	evan.receiveAll(quietPeriod)

	evan.send(req(opcodes.Recv_CHANGE_MAP_SPECIAL, int8(1), "next00", int16(0)))
	expectHexes(t, "a closed gate", evan, pkt(opcodes.Send_BLOCKED_MAP)+"01", enabled)
	if at := ts.mapOf(t, 200); at != 1 {
		t.Fatalf("through a closed gate to %d", at)
	}
	evan.send(req(opcodes.Recv_CHANGE_MAP_SPECIAL, int8(1), "join00", int16(0)))
	evan.receiveAll(quietPeriod)
	if at := ts.mapOf(t, 200); at != 2 {
		t.Errorf("join00 led to %d", at)
	}
}
