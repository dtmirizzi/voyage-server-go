package channel

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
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

// A state that starts with a time to go on does so without being hit, from the loading of
// the map. MapFactory.java loadReactor, Reactor.java refreshReactorTimeout.
func TestReactorWaitsFromLoading(t *testing.T) {
	t.Parallel()
	g := newReactorGame(t, `{"0": {"event": {"0": {"type": 0, "state": 1}, "timeOut": 7000}}, "1": {"event": {"0": {"type": 0, "state": 2}}}}`, 0, "")
	if n := g.later.ring(7 * time.Second); n != 1 {
		t.Fatalf("%d waits", n)
	}
	g.both(t, "on by itself", g.hit(1, 0))
}

// An item without a number is one of it, and a reactor that an item ended goes back after
// its time. ReactorFactory.java getReactor, Reactor.java hitReactor.
func TestReactorEndedByItem(t *testing.T) {
	t.Parallel()
	info := `{"0": {"event": {"0": {"type": 100, "state": 1, "0": 4000000, "lt": [-60, -20], "rb": [0, 40]}}},
		"1": {"event": {"0": {"type": 0, "state": 0}, "timeOut": 4000}}}`
	g := newReactorGame(t, info, 0, "")
	g.fieldOf(t, 1, func(f *field) {
		if n := f.reactors[0].info.states[0].events[0].quantity; n != 1 {
			t.Errorf("takes %d", n)
		}
	})
	g.evan.send(hitRequest(g.oid, 0, 0))
	g.both(t, "the last state", g.hit(1, 0))
	if n := g.later.ring(4 * time.Second); n != 1 {
		t.Fatalf("%d waits", n)
	}
	g.both(t, "back", g.hit(0, 0))
}

// A summon's magic counts the buffs and the Blessing of the Fairy, which is added after the
// cap of 2000. Character.java reapplyLocalStats.
func TestSummonMagic(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	p.change(t, 200, func(me *Player) {
		me.Char.Int = 2500
		me.Char.Skills.Change(me.Char.Job.Type()*10000000+12, character.Skill{Level: 3})
		me.buffs = append(me.buffs, &buff{source: 2001, stats: []statup{{buffMAtk, 40}}})
		magic, wit := me.session.magicStats()
		if magic != 2046 || wit != 2503 { // with 3 of what it wears
			t.Errorf("magic %d, INT %d", magic, wit)
		}
	})
}
