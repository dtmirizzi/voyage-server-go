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

// A portal of type 5 without a script is closed, join00 as well.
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
	expectHexes(t, "join00 too", evan, pkt(opcodes.Send_BLOCKED_MAP)+"01", enabled)
	if at := ts.mapOf(t, 200); at != 1 {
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

// The coconut event ends by itself: the winning team sees so and goes to the winners' map,
// the other leaves. Coconut.java.
func TestCoconutEnds(t *testing.T) {
	t.Parallel()
	later := &alarms{}
	d := &duo{store: storeOn(1, nil)}
	d.testServer = startServer(t, d.store,
		mobMaps{1: newMobMap(1), eventWinnerMap: newMobMap(eventWinnerMap), eventExitMap: newMobMap(eventExitMap)},
		fakeData{}, func(s *Server) { s.after = later.after })
	d.evan, _ = d.enter(t, 20, 200)
	d.spouse, _ = d.enter(t, 21, 210)
	d.change(t, 210, func(p *Player) { p.misc2.team = 1 })
	key := read(t, d.testServer, 200, (*Player).field)
	d.startCoconut(key)
	said(d.evan)
	said(d.spouse)

	if n := later.ring(coconutTime); n != 1 {
		t.Fatalf("%d clocks", n)
	}
	expectHexes(t, "a draw", d.evan, wire(clockShown(120)))
	hub := misc2Of(d.Server)
	hub.mu.Lock()
	hub.coconuts[key].story = 1
	hub.mu.Unlock()
	said(d.spouse)
	if n := later.ring(coconutBonusTime); n != 1 {
		t.Fatalf("%d bonus clocks", n)
	}
	effects := func(effect, sound string) []string {
		return []string{
			wire(carnivalEffect(carnivalEffectScreen, effect)), wire(carnivalEffect(carnivalEffectSound, sound)),
		}
	}
	expectHexes(t, "lost", d.evan, effects("event/coconut/lose", "Coconut/Failed")...)
	expectHexes(t, "won", d.spouse, effects("event/coconut/victory", "Coconut/Victory")...)
	if n := later.ring(coconutWarpAfter); n != 1 {
		t.Fatalf("%d warps", n)
	}
	said(d.evan)
	said(d.spouse)
	if a, b := d.mapOf(t, 200), d.mapOf(t, 210); a != eventExitMap || b != eventWinnerMap {
		t.Errorf("on %d and %d", a, b)
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if hub.coconuts[key] != nil {
		t.Error("the event stays")
	}
}

// A team starts its snowball, which alone has the clock. At its end that team is told the
// result and leaves; to the winners' map unless it is a draw. Snowball.java.
func TestSnowballEnds(t *testing.T) {
	t.Parallel()
	later := &alarms{}
	d := &duo{store: storeOn(1, nil)}
	d.testServer = startServer(t, d.store,
		mobMaps{1: newMobMap(1), eventWinnerMap: newMobMap(eventWinnerMap), eventExitMap: newMobMap(eventExitMap)},
		fakeData{}, func(s *Server) { s.after = later.after })
	d.evan, _ = d.enter(t, 20, 200)
	d.spouse, _ = d.enter(t, 21, 210)
	d.change(t, 210, func(p *Player) { p.misc2.team = 1 })
	key := read(t, d.testServer, 200, (*Player).field)
	hub := misc2Of(d.Server)
	said(d.evan)
	said(d.spouse)
	d.startSnowball(key, 1)
	hub.mu.Lock()
	e := hub.snowballs[key]
	start := e.roll(1)
	hub.mu.Unlock()
	expectHexes(t, "its team", d.spouse, wire(start), wire(clockShown(600)))
	expectHexes(t, "the other", d.evan)
	d.startSnowball(key, 1)
	expectHexes(t, "already on", d.spouse)

	hub.mu.Lock()
	e.balls[0].position = 5
	want := (&snowballEvent{balls: [2]snowball{e.balls[0], e.balls[0]}}).roll(4)
	hub.mu.Unlock()
	if n := later.ring(snowballTime); n != 1 {
		t.Fatalf("%d clocks", n)
	}
	expectHexes(t, "behind", d.spouse, wire(want))
	if n := later.ring(snowballWarpTime); n != 1 {
		t.Fatalf("%d warps", n)
	}
	said(d.spouse)
	if a, b := d.mapOf(t, 200), d.mapOf(t, 210); a != 1 || b != eventWinnerMap {
		t.Errorf("on %d and %d", a, b)
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if e.balls[1].there || !e.balls[0].there {
		t.Error("the wrong snowball went", e.balls)
	}
}
