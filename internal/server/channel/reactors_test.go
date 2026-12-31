package channel

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// alarms are what a server does later. The test says when.
type alarms struct {
	mu   sync.Mutex
	list []alarm
}

type alarm struct {
	wait time.Duration
	do   func()
}

func (a *alarms) after(wait time.Duration, do func()) *time.Timer {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.list = append(a.list, alarm{wait, do})
	return time.NewTimer(time.Hour) // stopping it changes nothing here, which is the worst case
}

// ring does what was to come after exactly this long, and reports how much that was.
func (a *alarms) ring(wait time.Duration) (n int) {
	a.mu.Lock()
	due := a.list
	a.list = nil
	for _, al := range due {
		if al.wait != wait {
			a.list = append(a.list, al)
		}
	}
	a.mu.Unlock()
	for _, al := range due {
		if al.wait == wait {
			al.do()
			n++
		}
	}
	return n
}

type reactorStore struct {
	*shopStore
	drops []ReactorDrop
}

func (s *reactorStore) ReactorDrops(context.Context, int32) ([]ReactorDrop, error) {
	return s.drops, nil
}

func hitRequest(oid int32, stance int16, skill int32) *packet.Writer {
	return req(opcodes.Recv_DAMAGE_REACTOR, oid, int32(1), stance, int32(0x03200000), skill)
}

func touchRequest(oid int32, on int8) *packet.Writer {
	return req(opcodes.Recv_TOUCHING_REACTOR, oid, on)
}

// The packets, spelled out from tools/PacketCreator.java.

func reactorSpawned(oid, id int32, state, x, y int, facing int, name string) string {
	return "1701" + le32(oid) + le32(id) + le8(state) + le16(x) + le16(y) + le8(facing) + mapleString(name)
}

func reactorWasHit(oid int32, state, x, y, stance int) string {
	return "1501" + le32(oid) + le8(state) + le16(x) + le16(y) + le8(stance) + "0000" + "05"
}

func reactorBroke(oid int32, state, x, y int) string {
	return "1801" + le32(oid) + le8(state) + le16(x) + le16(y)
}

// TestMapleIslandBox breaks a box in Amherst with the real map, reactor and script.
func TestMapleIslandBox(t *testing.T) {
	assets, scripts := voyageData(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	real, err := OpenAssets(assets, log)
	if err != nil {
		t.Fatal(err)
	}
	game, err := WithNPCs(real, assets, scripts, log)
	if err != nil {
		t.Fatal(err)
	}
	game.random = func(int32) int32 { return 0 }
	const amherst, box = 1000000, 2001
	store := &reactorStore{&shopStore{fakeStore: storeOn(amherst, nil)}, []ReactorDrop{{2000000, 3, 0}}}
	later := &alarms{}
	ts := startServer(t, store, realMaps(t), game, func(srv *Server) { srv.after = later.after })
	evan, _ := ts.enter(t, 20, 200)
	waitFor(t, func() bool { return ts.playerCount() == 1 })
	evan.receiveAll(quietPeriod)
	spouse, seen := ts.enter(t, 21, 210)

	var oid int32
	ts.fieldOf(t, amherst, func(f *field) {
		if len(f.reactors) != 5 {
			t.Fatalf("%d reactors", len(f.reactors))
		}
		oid = f.reactors[0].oid
	})
	shown := reactorSpawned(oid, box, 0, 610, 254, 0, "")
	if all := hexes(seen); !slices.Contains(all, shown) {
		t.Fatalf("who enters does not see the box %s\n%s", shown, strings.Join(all, "\n"))
	}
	evan.receiveAll(quietPeriod)

	both := func(what string, want ...string) {
		t.Helper()
		// Under -race the first run of a script outlasts quietPeriod, so wait for each packet.
		for _, c := range []*testClient{evan, spouse} {
			for _, w := range want {
				c.expect(w)
			}
		}
		expectHexes(t, what, evan)
		expectHexes(t, what+", for someone else", spouse)
	}
	evan.send(touchRequest(oid, 1)) // its script does not care
	both("a touch")
	for state := 1; state <= 3; state++ {
		evan.send(hitRequest(oid, 3, 0))
		both("a hit", reactorWasHit(oid, state, 610, 254, 3))
	}
	evan.send(hitRequest(oid, 3, 0))
	var last int32
	ts.fieldOf(t, amherst, func(f *field) { last = f.lastID })
	from := le16(610) + le16(254)
	broken := []string{
		reactorBroke(oid, 4, 610, 254),
		dropped("01", last+1, false, 2000000, 200, "02", 574, 274, oid, from+"0000", false),
		dropped("01", last+2, true, 8, 200, "02", 599, 274, oid, from+"c800", false),
	}
	expectHexes(t, "the last hit", evan, broken...)
	broken[1] = strings.Replace(broken[1], le32(200)+"02", le32(200)+"00", 1)
	expectHexes(t, "the last hit, for someone else", spouse, broken...)
	evan.send(hitRequest(oid, 3, 0))
	both("a hit on nothing")

	if n := later.ring(90 * time.Second); n != 1 {
		t.Fatalf("%d boxes come back", n)
	}
	both("later", shown)
	evan.send(hitRequest(oid, 0, 0))
	both("a hit on the new one", reactorWasHit(oid, 1, 610, 254, 0))
}

// TestRealReactors reads all reactors that the real maps have on Maple Island and in
// Victoria, and some with a peculiarity each.
func TestRealReactors(t *testing.T) {
	a, err := OpenAssets(assetsDir(t), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	maps := realMaps(t)
	for _, id := range []int32{0, 10000, 1000000, 100000000, 101000000, 102000000, 103000000, 104000000} {
		m, err := maps.Map(id)
		if err != nil {
			t.Fatal(err)
		}
		if m == nil {
			continue
		}
		for _, r := range mapData(m).Reactors {
			if a.reactor(int32(r.ID)) == nil {
				t.Errorf("map %d: no reactor %d", id, r.ID)
			}
		}
	}
	box := a.reactor(2001)
	for state, want := range []int{0, 0, 0, 0, reactorNoKind} {
		if got := box.kind(int8(state)); got != want {
			t.Errorf("a box in state %d has kind %d, want %d", state, got, want)
		}
	}
	if box.states[0].timeout >= 0 {
		t.Error("a box does not wait")
	}
	if a.reactor(1234567) != nil {
		t.Error("there is no such reactor")
	}
	altar := a.reactor(2001016)
	if e := altar.states[0].events; len(e) == 0 || e[0].kind != reactorTakesItem || e[0].item == 0 || e[0].quantity == 0 || altar.lt.X >= altar.rb.X {
		t.Errorf("an altar: %+v", altar)
	}
}

func TestParseReactor(t *testing.T) {
	parse := func(src string, last bool) *reactorInfo {
		n, err := data.Parse([]byte(src), "0000001.img")
		if err != nil {
			t.Fatal(err)
		}
		return parseReactor(n, last)
	}
	i := parse(`{"0": {"event": {"timeOut": 700, "0": {"type": 5, "state": 1, "activeSkillID": {"0": 1001004}}, "1": {"type": 0, "state": 2}}},
		"1": {"hit": {}}, "2": {"event": {"0": {"type": 100, "state": 3, "0": 4000000, "1": 5, "lt": [-10, -20], "rb": [30, 40]}}},
		"3": {"event": {"0": {"type": 100, "state": 3, "0": 4000001, "1": 1, "lt": [-1, -2], "rb": [3, 4]}}}, "5": {"event": {"0": {"type": 0, "state": 0}}}}`, false)
	if s := i.states[0]; s.timeout != 700*time.Millisecond || len(s.events) != 2 || !slices.Equal(s.events[0].skills, []int32{1001004}) || s.events[1].skills != nil {
		t.Errorf("state 0: %+v", s)
	}
	if i.kind(0) != 5 || i.kind(1) != reactorNoKind || i.next(0, 1) != 2 || i.next(1, 0) != -1 || len(i.states) != 3 {
		t.Errorf("states: %+v", i.states)
	}
	if e := i.states[2].events[0]; e.item != 4000000 || e.quantity != 5 || i.lt != (data.Point{X: -10, Y: -20}) || i.rb != (data.Point{X: 30, Y: 40}) {
		t.Errorf("item: %+v", i)
	}
	if i := parse(`{"info": {}}`, false); i.kind(0) != reactorNoEvent {
		t.Errorf("a door: %+v", i)
	}
}

// reactorGame is a server with one reactor, at 50 above the ground of map 1.
type reactorGame struct {
	*duo
	later *alarms
	ahead atomic.Int64 // of testNow
	oid   int32
}

type reactorFake struct {
	fakeData
	info *reactorInfo
}

func (f reactorFake) reactor(int32) *reactorInfo { return f.info }

const testReactor = 7001

// newReactorGame makes the reactor from the states in the data files' format, back after
// delay seconds, with the body of its script.
func newReactorGame(t *testing.T, states string, delay int, src string) *reactorGame {
	t.Helper()
	n, err := data.Parse([]byte(states), "0007001.img")
	if err != nil {
		t.Fatal(err)
	}
	game := bagGame(t, new(int32))
	game.GameData = reactorFake{info: parseReactor(n, false)}
	game.scripts = script.NewManager(script.Loader{ScriptsDir: writeScripts(t, map[string]string{"reactor/7001.js": src})}, game.book, discard)
	m := dropMap(1)
	m.m.Reactors = []gamemap.ReactorSpawn{{ID: testReactor, Name: "lever", Pos: data.Point{X: 50, Y: 90}, F: 1, ReactorTime: delay}}
	g := &reactorGame{later: &alarms{}, oid: firstObjectID}
	store := &reactorStore{&shopStore{fakeStore: storeOn(1, nil)}, nil}
	ts := startServer(t, store, mobMaps{1: m, 2: newMobMap(2)}, game, func(srv *Server) {
		srv.after = g.later.after
		srv.now = func() time.Time { return testNow.Add(time.Duration(g.ahead.Load())) }
	})
	g.duo = &duo{testServer: ts, store: store.fakeStore}
	g.evan, _ = ts.enter(t, 20, 200)
	g.spouse, _ = ts.enter(t, 21, 210)
	g.evan.receiveAll(quietPeriod)
	return g
}

func (g *reactorGame) hit(state, stance int) string {
	return reactorWasHit(g.oid, state, 50, 90, stance)
}

func (g *reactorGame) both(t *testing.T, what string, want ...string) {
	t.Helper()
	expectHexes(t, what, g.evan, want...)
	expectHexes(t, what+", for someone else", g.spouse, want...)
}

func blueNotice(text string) string { return "4400" + "06" + mapleString(text) + le32(0) }

func TestReactorStates(t *testing.T) {
	t.Parallel()
	g := newReactorGame(t, `{"0": {"event": {"0": {"type": 2, "state": 1}}},
		"1": {"event": {"0": {"type": 5, "state": 2, "activeSkillID": {"0": 1001004}}, "timeOut": 3000}},
		"2": {"event": {"0": {"type": 0, "state": 2}}}}`, 0, `
		function say(what) { rm.playerMessage(5, what + rm.getReactor().getState() + rm.getReactor().isRecentHitFromAttack()); }
		function hit() { say("hit"); }
		function act() { say("act"); }`)
	hit := func(what string, stance int16, skill int32, evan ...string) {
		t.Helper()
		g.evan.send(hitRequest(g.oid, stance, skill))
		expectHexes(t, what, g.evan, evan...)
		seen := slices.DeleteFunc(slices.Clone(evan), func(s string) bool { return !strings.HasPrefix(s, "1501") })
		expectHexes(t, what+", for someone else", g.spouse, seen...)
	}
	hit("from the wrong side", 2, 0, pinkText("hit0true"))
	hit("from the right one", 3, 0, pinkText("hit0true"), g.hit(1, 3))
	hit("without the skill", 3, 0, pinkText("hit1true")) // which also ends the wait
	g.later.ring(3 * time.Second)
	g.both(t, "a wait that has ended")
	hit("with the skill", 3, 1001004, pinkText("hit1true"), g.hit(2, 3), pinkText("act2true"))
	hit("over and over", 0, 0, pinkText("hit2true"), g.hit(2, 0), pinkText("act2true"))
	g.evan.send(hitRequest(12345, 0, 0))
	g.evan.send(touchRequest(12345, 1))
	g.both(t, "no reactor")
}

func TestReactorTimeout(t *testing.T) {
	t.Parallel()
	g := newReactorGame(t, `{"0": {"event": {"0": {"type": 0, "state": 1}}},
		"1": {"event": {"0": {"type": 0, "state": 2}, "1": {"type": 101, "state": 0}, "timeOut": 3000}},
		"2": {"event": {"0": {"type": 0, "state": 3}}}}`, 0, "")
	g.evan.send(hitRequest(g.oid, 0, 0))
	g.both(t, "a hit", g.hit(1, 0))
	if n := g.later.ring(3 * time.Second); n != 1 {
		t.Fatalf("%d waits", n)
	}
	g.both(t, "back by itself", g.hit(0, 0))

	// One without a time to come back stays broken, and newcomers see that.
	for state := 1; state <= 3; state++ {
		g.evan.send(hitRequest(g.oid, 0, 0))
		g.both(t, "broken for good", g.hit(state, 0))
	}
	g.evan.send(hitRequest(g.oid, 0, 0))
	g.both(t, "nothing left to break")
	_, seen := g.enter(t, 1, 1)
	if all := hexes(seen); !slices.Contains(all, reactorSpawned(g.oid, testReactor, 3, 50, 90, 1, "lever")) {
		t.Errorf("a newcomer sees %v", all)
	}
}

const altarStates = `{"0": {"event": {"0": {"type": 100, "state": 1, "0": 4000000, "1": 5, "lt": [-60, -20], "rb": [0, 40]}}},
	"1": {"event": {"0": {"type": 0, "state": 2}}}, "2": {}}`

// TestItemReactor drops an item at a reactor that waits for it. Evan has 100 of them.
func TestItemReactor(t *testing.T) {
	t.Parallel()
	g := newReactorGame(t, altarStates, 60, `
		function hit() { rm.mapMessage(6, rm.getPlayer().getName() + rm.getReactor().isRecentHitFromAttack()); }
		function act() { rm.mapMessage(6, "never"); }`)
	throw := func(n int) (oid int32) {
		t.Helper()
		g.ahead.Add(int64(time.Second)) // so that it may
		g.evan.send(moveItem(4, 24, 0, n))
		g.evan.receiveAll(quietPeriod)
		g.spouse.receiveAll(quietPeriod)
		g.fieldOf(t, 1, func(f *field) { oid = f.lastID })
		return oid
	}
	throw(4)
	if n := g.later.ring(itemReactorWait); n != 0 {
		t.Fatal("it takes only the very number")
	}
	oid := throw(5)
	throw(5) // a second one is not needed
	if n := g.later.ring(itemReactorWait); n != 2 {
		t.Fatalf("%d drops for the reactor", n)
	}
	g.both(t, "the item is taken", expired(oid), blueNotice("Evanfalse"), g.hit(1, 0))
	if n := g.later.ring(time.Minute); n != 1 {
		t.Fatalf("%d resets", n)
	}
	g.both(t, "it starts over", g.hit(0, 0))

	// It finds what already lies there, but not when someone has picked it up.
	g.change(t, 200, func(p *Player) {
		p.session.srv.mu.Lock()
		defer p.session.srv.mu.Unlock()
		f := p.session.srv.fields[p.field()]
		p.session.srv.removeDrop(f, f.drop(oid+1), dropRemoved(oid+1, 0, 0))
	})
	g.both(t, "the second one is gone", expired(oid+1))
	if n := g.later.ring(itemReactorWait); n != 1 {
		t.Fatalf("%d drops found", n)
	}
	g.both(t, "nothing to take")

	// The owner may have left. Then there is no script.
	oid = throw(5)
	_ = g.evan.conn.Close()
	waitFor(t, func() bool { return g.playerCount() == 1 })
	g.spouse.receiveAll(quietPeriod)
	g.later.ring(itemReactorWait)
	expectHexes(t, "without its owner", g.spouse, expired(oid), g.hit(1, 0))
}

func TestReactorScripts(t *testing.T) {
	t.Parallel()
	g := newReactorGame(t, `{"0": {"event": {"0": {"type": 0, "state": 1}}}, "1": {"event": {"0": {"type": 0, "state": 2}}},
		"2": {"event": {"0": {"type": 0, "state": 3}}}, "3": {"event": {"0": {"type": 0, "state": 4}}}, "4": {"event": {"0": {"type": 0, "state": 0}}}}`, 0, `
		function touch() { rm.hitReactor(); }
		function untouch() { rm.warp(2, 0); }
		function hit() {
			switch (rm.getReactor().getState()) {
			case 0:
				rm.spawnMonster(100100, 2);
				rm.spawnMonster(100100, 5, 7);
				if (rm.getMap().getMonsterById(100100) == null || rm.getMap().getMonsterById(5) != null) throw "monsters";
				break;
			case 1: rm.killMonster(100100); break;
			case 2: rm.spawnNpc(2081008); break;
			case 3:
				rm.getMap().toggleEnvironment("trap1");
				rm.getMap().moveEnvironment("trap2", 1);
				rm.getReactor().getMap().toggleEnvironment("trap1");
				if (rm.isAllReactorState(7001, 0) || !rm.isAllReactorState(7001, 3)) throw "states";
				break;
			case 4: rm.summonBossDelayed(100100, 3200, 20, 30, "Bgm09/TimeAttack", "Beware!");
			}
		}
		function act() {}`)
	mobs := func() (all []packet.Point) {
		g.fieldOf(t, 1, func(f *field) {
			for _, m := range f.mobs {
				all = append(all, packet.Point{X: m.at.X, Y: m.at.Y})
			}
		})
		return all
	}
	hit := func(state int) []string {
		t.Helper()
		g.evan.send(hitRequest(g.oid, 0, 0))
		g.evan.receiveAll(quietPeriod)
		seen, _ := g.spouse.receiveAll(quietPeriod)
		all := hexes(seen)
		if len(all) == 0 || all[len(all)-1] != g.hit(state, 0) {
			t.Fatalf("state %d: %v", state, all)
		}
		return all[:len(all)-1]
	}
	g.evan.send(touchRequest(g.oid, 1)) // the script hits it
	g.evan.receiveAll(quietPeriod)
	g.spouse.receiveAll(quietPeriod)
	if got, want := mobs(), []packet.Point{{X: 50, Y: 99}, {X: 50, Y: 99}, {X: 5, Y: 7}}; !slices.Equal(got, want) {
		t.Fatalf("monsters at %v, want %v", got, want)
	}
	hit(2)
	if got := mobs(); len(got) != 0 {
		t.Fatalf("monsters left at %v", got)
	}

	var npc int32
	seen := hit(3)
	g.fieldOf(t, 1, func(f *field) { npc = f.lastID })
	guest := "0101" + le32(npc) + le32(2081008) + le16(50) + le16(80) + "01" + le16(7) + le16(100) + le16(0) + "01"
	if !slices.Equal(seen, []string{guest}) {
		t.Fatalf("an NPC\n got %v\nwant %s", seen, guest)
	}
	moves := func(name string, kind int32) string {
		return pkt(opcodes.Send_FIELD_OBSTACLE_ONOFF, mapleString(name), le32(kind))
	}
	if seen, want := hit(4), []string{moves("trap1", 1), moves("trap2", 1), moves("trap1", 2)}; !slices.Equal(seen, want) {
		t.Fatalf("moving parts\n got %v\nwant %v", seen, want)
	}
	hit(0)
	if n := g.later.ring(3200 * time.Millisecond); n != 1 {
		t.Fatalf("%d bosses", n)
	}
	waitFor(t, func() bool { return len(mobs()) == 1 })
	if got := mobs(); got[0] != (packet.Point{X: 20, Y: 30}) {
		t.Errorf("the boss is at %v", got[0])
	}

	// Who comes back finds all that.
	g.evan.send(touchRequest(g.oid, 0))
	waitFor(t, func() bool { return g.mapOf(t, 200) == 2 })
	g.evan.receiveAll(quietPeriod)
	g.change(t, 200, func(p *Player) {
		if err := p.session.changeMap(1, func(*gamemap.Map) *gamemap.Portal { return nil }); err != nil {
			t.Error(err)
		}
	})
	back, _ := g.evan.receiveAll(quietPeriod)
	for _, want := range []string{
		guest, reactorSpawned(g.oid, testReactor, 0, 50, 90, 1, "lever"),
		pkt(opcodes.Send_FIELD_OBSTACLE_ONOFF_LIST, le32(2), mapleString("trap2"), le32(1), mapleString("trap1"), le32(2)),
	} {
		if all := hexes(back); !slices.Contains(all, want) {
			t.Errorf("who comes back does not get %s\n%v", want, all)
		}
	}
}

// TestReactorDrops checks where things fall, and that quest items go to the ends.
func TestReactorDrops(t *testing.T) {
	t.Parallel()
	g := newReactorGame(t, `{"0": {"event": {"0": {"type": 0, "state": 0}}}}`, 0, "")
	store := g.testServer.store.(*reactorStore)
	store.drops = []ReactorDrop{{2000000, 1, 0}, {1002001, 1, 0}, {4000000, 0, 0}}
	where := func(d script.ReactorDrop) (at []packet.Point, ids []int32) {
		g.change(t, 200, func(p *Player) {
			var f *field
			var r *reactor
			f, r = p.session.reactorHere(g.oid)
			(&reactorScript{p.session, f, r}).Drop(d)
		})
		g.fieldOf(t, 1, func(f *field) {
			for _, d := range f.drops {
				at, ids = append(at, d.at), append(ids, d.id)
				if equip := d.id == 1002001; equip != (d.item != nil && d.item.Equip != nil) || d.dropper != g.oid || d.owner != 200 {
					t.Errorf("a drop: %+v", d)
				}
			}
			f.drops = nil
		})
		return at, ids
	}
	at, ids := where(script.ReactorDrop{X: 50, Y: 90, Delayed: true})
	if want := []packet.Point{{X: 14, Y: 100}, {X: 39, Y: 100}, {X: 64, Y: 100}}; !slices.Equal(at, want) || len(ids) != 3 {
		t.Errorf("one after another: %v at %v", ids, at)
	}
	at, ids = where(script.ReactorDrop{X: 50, Y: 90, MinItems: 4, MinMeso: 7, MaxMeso: 9})
	if want := []packet.Point{{X: 38, Y: 100}, {X: 63, Y: 100}, {X: 13, Y: 100}, {X: 88, Y: 100}}; !slices.Equal(at, want) || !slices.Contains(ids, 7) {
		t.Errorf("all at once: %v at %v", ids, at)
	}
}

func TestReactorDropsInDatabase(t *testing.T) {
	db := openTestDB(t)
	drops, err := db.ReactorDrops(t.Context(), 2001)
	if err != nil || len(drops) == 0 {
		t.Fatalf("a box drops %v (%v)", drops, err)
	}
	for _, d := range drops {
		if character.ItemInventoryType(d.ItemID) == character.InventoryUndefined || d.Chance < 0 {
			t.Errorf("a box drops %+v", d)
		}
	}
}

// Reactor.java setTouching and ReactorActionManager.java step, dropOwn and dropItemFor.
func TestReactorStepAndOwnDrops(t *testing.T) {
	t.Parallel()
	g := newReactorGame(t, `{"0": {"event": {"0": {"type": 6, "state": 1}}},
		"1": {"event": {"0": {"type": 7, "state": 0}}}}`, 0, `
		function touch() { rm.step(true); }
		function untouch() { rm.step(false); }
		function act() { if (rm.getReactor().getState() == 1) { rm.dropOwn(); rm.dropItemFor(2000000, 120); } }`)
	book := g.book()
	book.customs = t.TempDir()
	if err := os.MkdirAll(filepath.Join(book.customs, "server"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(book.customs, "server", "reactor-drops.json"), []byte(`{"7001": [
		{"item": 2000001, "chance": 1000000, "min": 2, "max": 2},
		{"item": 0, "chance": 1000000, "min": 5, "max": 5},
		{"item": 2000002, "chance": 0}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	dropped := func() (n int) {
		g.mu.Lock()
		defer g.mu.Unlock()
		for _, f := range g.fields {
			n += len(f.drops)
		}
		return n
	}

	g.evan.send(touchRequest(g.oid, 1))
	// The mesos, the item of the folder and the one that lasts.
	waitFor(t, func() bool { return dropped() == 3 })
	all, _ := g.evan.receiveAll(quietPeriod)
	if got := hexes(all); len(got) != 4 || got[0] != g.hit(1, 0) {
		t.Errorf("stepping in: %v", got)
	}
	g.spouse.send(touchRequest(g.oid, 1))
	g.evan.receiveAll(quietPeriod)
	g.spouse.receiveAll(quietPeriod)

	g.evan.send(touchRequest(g.oid, 1)) // known already
	g.evan.send(touchRequest(g.oid, 0))
	g.both(t, "one is still in it")
	g.spouse.send(touchRequest(g.oid, 0))
	g.both(t, "the last one out", g.hit(0, 0))
}
