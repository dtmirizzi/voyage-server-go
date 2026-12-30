package channel

import (
	"encoding/binary"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/movement"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	snailField = 40000 // a Maple Island map with 3 monsters
	unknownMob = 1234567
	firstMob   = firstObjectID // on a map without NPCs
)

// mobMap is a map with ground at y 100 and the given monsters.
type mobMap struct {
	fakeMap
	m *gamemap.Map
}

func (m mobMap) gameMap() *gamemap.Map { return m.m }

type mobMaps map[int32]mobMap

func (m mobMaps) Map(id int32) (MapHandle, error) {
	if h, ok := m[id]; ok {
		return h, nil
	}
	return nil, nil
}

func newMobMap(id int32, spawns ...gamemap.LifeSpawn) mobMap {
	tree := gamemap.NewFootholdTree(data.Point{X: -1000, Y: -1000}, data.Point{X: 1000, Y: 1000})
	tree.Insert(&gamemap.Foothold{ID: 7, X1: -1000, Y1: 100, X2: 1000, Y2: 100})
	return mobMap{
		fakeMap{id, map[int32]packet.Point{0: {}}},
		&gamemap.Map{ID: int(id), MobSpawns: spawns, Footholds: tree, MobCapacity: 500, MobInterval: 5000},
	}
}

// snail is a spawn point above the ground at x, whose monster comes back after some seconds.
func snail(x, seconds int) gamemap.LifeSpawn {
	return gamemap.LifeSpawn{ID: 100100, Pos: data.Point{X: x, Y: 50}, Foothold: 7, MobTime: seconds, Team: -1}
}

// fieldOf calls f with the monsters of a map on channel 1, while nothing else uses them.
func (ts *testServer) fieldOf(t *testing.T, mapID int32, f func(*field)) {
	t.Helper()
	ts.mu.Lock()
	defer ts.mu.Unlock()
	field := ts.fields[fieldKey{0, 1, mapID, 0}]
	if field == nil {
		t.Fatalf("map %d has no field", mapID)
	}
	f(field)
}

func mobPackets(packets [][]byte) (hexes []string) {
	for _, p := range packets {
		switch opcodeOf(p) {
		case opcodes.Send_SPAWN_MONSTER, opcodes.Send_SPAWN_MONSTER_CONTROL, opcodes.Send_KILL_MONSTER,
			opcodes.Send_MOVE_MONSTER, opcodes.Send_MOVE_MONSTER_RESPONSE:
			hexes = append(hexes, hex.EncodeToString(p))
		}
	}
	return hexes
}

func hexInt(v int32) string {
	return hex.EncodeToString(binary.LittleEndian.AppendUint32(nil, uint32(v)))
}

const snailID = "04870100" // 100100

// mobHex is a snail as SPAWN_MONSTER and SPAWN_MONSTER_CONTROL have it, from its id on.
func mobHex(oid int32, controlled bool, place, appear, team string) string {
	state := "05"
	if controlled {
		state = "01"
	}
	return hexInt(oid) + state + snailID + strings.Repeat("00", 16) + place + "0000" + appear + team + "00000000"
}

// moveMobRequest is MOVE_LIFE as the web client writes it (apps/Voyage-Client/src/net/
// channel/life.js moveMob).
func moveMobRequest(t *testing.T, oid int32, act string, path string) *packet.Writer {
	t.Helper()
	b, err := hex.DecodeString(hexInt(oid) + "0500" + act + "00" + "01000000" + "ccddff00" + "ccddff00" + "0a006300" + path +
		"00" + "0a0063000a006300")
	if err != nil {
		t.Fatal(err)
	}
	w := request(opcodes.Recv_MOVE_LIFE)
	w.WriteBytes(b)
	return w
}

const (
	noAct = "00ff0000" + "0000" // flags, act, skill, level, option
	// where the snail at x 10 starts: 10, 99, stance 5, foothold 7
	spawnHexBase = "0a006300" + "05" + "0700"
	// a walk to 40, 101 on foothold 9, facing right
	mobPath = "01" + "00" + "28006500" + "1e000000" + "0900" + "02" + "e803"
)

func TestMobs(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0)), 2: newMobMap(2)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	expect := func(who string, c *testClient, want ...string) {
		t.Helper()
		got, _ := c.receiveAll(quietPeriod)
		if hexes := mobPackets(got); !slices.Equal(hexes, want) {
			t.Fatalf("%s\n got %v\nwant %v", who, hexes, want)
		}
	}

	// The first one there sees the monster and controls it.
	evan, packets := ts.enter(t, 20, 200)
	want := []string{
		"ec00" + mobHex(firstMob, false, spawnHexBase, "ff", "ff"),
		"ee00" + "01" + mobHex(firstMob, true, spawnHexBase, "ff", "ff"),
	}
	if got := mobPackets(packets); !slices.Equal(got, want) {
		t.Fatalf("the first\n got %v\nwant %v", got, want)
	}
	// The next one only sees it.
	spouse, packets := ts.enter(t, 21, 210)
	if got, want := mobPackets(packets), []string{"ec00" + mobHex(firstMob, true, spawnHexBase, "ff", "ff")}; !slices.Equal(got, want) {
		t.Fatalf("the second\n got %v\nwant %v", got, want)
	}
	expect("the first, when the second comes", evan)

	// Moves are ignored until the client has loaded the map, which shows it the monster again.
	evan.send(moveMobRequest(t, firstMob, noAct, mobPath))
	expect("too early", evan)
	evan.send(mapLoaded())
	oid := hexInt(firstMob)
	stop := "ee00" + "00" + oid
	expect("loaded", evan, stop, "ed00"+oid+"00", "ed00"+oid+"01", stop,
		"ec00"+mobHex(firstMob, false, spawnHexBase, "ff", "ff"),
		"ee00"+"01"+mobHex(firstMob, true, spawnHexBase, "ff", "ff"))

	// The controller moves it: it is answered, and the other sees it 2 higher.
	evan.send(moveMobRequest(t, firstMob, noAct, mobPath))
	expect("the mover", evan, "f000"+oid+"0500"+"00"+"0a00"+"0000")
	expect("the other", spouse, "ef00"+oid+"00"+"01"+"ff"+"0000"+"0000"+"0a006100"+mobPath)
	ts.fieldOf(t, 1, func(f *field) {
		if want := (movement.Position{X: 40, Y: 99, Stance: 2, Foothold: 9}); f.mobs[0].at != want {
			t.Errorf("at %+v, want %+v", f.mobs[0].at, want)
		}
	})
	// Nobody else can, nor move what is not there.
	spouse.send(mapLoaded())
	moved := "28006300" + "02" + "0900"
	expect("the other loaded", spouse, "ed00"+oid+"00", "ed00"+oid+"01", "ec00"+mobHex(firstMob, true, moved, "ff", "ff"),
		"ee00"+"01"+mobHex(firstMob, true, moved, "ff", "ff"))
	expect("who lost it", evan, stop)
	evan.send(moveMobRequest(t, firstMob, noAct, mobPath))
	evan.send(moveMobRequest(t, firstMob+1, noAct, mobPath))
	expect("not the controller", evan)
	expect("not the controller, seen by the other", spouse)

	// An attack takes MP: 10, 6, 2, and then it is not shown. Its target is passed on.
	for _, mp := range []string{"0600", "0200"} {
		spouse.send(moveMobRequest(t, firstMob, "0018aabb"+"0300", mobPath))
		expect("the attacker", spouse, "f000"+oid+"0500"+"00"+mp+"0000")
		expect("who sees the attack", evan, "ef00"+oid+"00"+"01"+"18"+"aabb"+"0300"+"0a006100"+mobPath)
	}
	spouse.send(moveMobRequest(t, firstMob, "0018aabb"+"0300", mobPath))
	expect("the attacker without MP", spouse, "f000"+oid+"0500"+"00"+"0200"+"0000")
	expect("who sees no attack", evan, "ef00"+oid+"00"+"01"+"ff"+"aabb"+"0000"+"0a006100"+mobPath)
	// It has one attack only.
	spouse.send(moveMobRequest(t, firstMob, "001aaabb"+"0300", mobPath))
	expect("an unknown attack", spouse, "f000"+oid+"0500"+"00"+"0200"+"0000")
	expect("an unknown attack, seen", evan, "ef00"+oid+"00"+"01"+"ff"+"aabb"+"0000"+"0a006100"+mobPath)
	// A skill is shown, and none may follow it.
	spouse.send(moveMobRequest(t, firstMob, "002b6401"+"0300", mobPath))
	expect("a skill", spouse, "f000"+oid+"0500"+"00"+"0200"+"0000")
	expect("a skill, seen", evan, "ef00"+oid+"00"+"00"+"2b"+"6401"+"0300"+"0a006100"+mobPath)
	// An empty path is answered but not shown.
	spouse.send(moveMobRequest(t, firstMob, noAct, "00"))
	expect("an empty path", spouse, "f000"+oid+"0500"+"00"+"0200"+"0000")
	expect("an empty path, seen", evan)

	// The controller goes to another map, and the one who stays takes over.
	ts.change(t, 210, func(p *Player) {
		if err := p.session.changeMap(2, func(*gamemap.Map) *gamemap.Portal { return nil }); err != nil {
			t.Error(err)
		}
	})
	expect("who left", spouse, stop)
	expect("who stays", evan, "ee00"+"01"+mobHex(firstMob, true, moved, "ff", "ff"))

	// It comes back, and the other hangs up.
	ts.change(t, 210, func(p *Player) {
		if err := p.session.changeMap(1, func(*gamemap.Map) *gamemap.Portal { return nil }); err != nil {
			t.Error(err)
		}
	})
	expect("who came back", spouse, "ec00"+mobHex(firstMob, true, moved, "ff", "ff"))
	_ = evan.conn.Close()
	expect("who is left", spouse, "ee00"+"01"+mobHex(firstMob, true, moved, "ff", "ff"))
	_ = spouse.conn.Close()
	waitFor(t, func() bool { return ts.playerCount() == 0 })
	ts.fieldOf(t, 1, func(f *field) {
		if f.mobs[0].controller != nil {
			t.Error("someone who left controls the monster")
		}
	})
}

// The controller is who has the fewest monsters, but the dead only if nobody lives.
func TestMobControllers(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(0, 0), snail(10, 0), snail(20, 0), snail(30, 0))}
	store := storeOn(1, func(p *Player) {
		if p.Char.ID == 1 {
			p.Char.HP = 0
		}
	})
	ts := startServer(t, store, maps, fakeData{}, nil)
	controllers := func() (ids []int32) {
		ts.fieldOf(t, 1, func(f *field) {
			for _, m := range f.mobs {
				ids = append(ids, m.controller.id)
			}
		})
		return ids
	}
	admin, _ := ts.enter(t, 1, 1)
	ts.enter(t, 20, 200)
	ts.enter(t, 21, 210)
	if got, want := controllers(), []int32{1, 1, 1, 1}; !slices.Equal(got, want) {
		t.Errorf("controllers %v, want %v", got, want)
	}
	_ = admin.conn.Close()
	waitFor(t, func() bool { return ts.playerCount() == 2 })
	if got, want := controllers(), []int32{200, 210, 200, 210}; !slices.Equal(got, want) {
		t.Errorf("controllers %v, want %v", got, want)
	}

	// The living come first, and a hidden game master gets none.
	ts.change(t, 200, func(p *Player) { p.Char.HP = 0 })
	ts.fieldOf(t, 1, func(f *field) {
		f.mobs[0].release()
		ts.giveMob(f, f.mobs[0])
	})
	ts.change(t, 210, func(p *Player) { p.chat.hidden = true })
	ts.fieldOf(t, 1, func(f *field) {
		f.mobs[1].release()
		ts.giveMob(f, f.mobs[1])
	})
	if got, want := controllers(), []int32{210, 200, 200, 210}; !slices.Equal(got, want) {
		t.Errorf("controllers %v, want %v", got, want)
	}
}

func TestMobRespawn(t *testing.T) {
	once := snail(100, mobTimeOnce)
	unknown := snail(0, 0)
	unknown.ID = unknownMob
	maps := mobMaps{1: newMobMap(1, once, snail(10, 0), snail(20, 30), unknown)}
	var clock sync.Mutex
	var now time.Time
	store := storeOn(1, nil)
	ts := startServer(t, store, maps, fakeData{}, func(srv *Server) {
		now = testNow
		srv.now = func() time.Time {
			clock.Lock()
			defer clock.Unlock()
			return now
		}
		srv.timing.respawn = time.Hour
	})
	c, packets := ts.enter(t, 20, 200)
	if got := mobPackets(packets); len(got) != 6 ||
		got[0] != "ec00"+mobHex(firstMob, false, "64003200"+"05"+"0700", "ff", "00") { // in the air
		t.Fatalf("got %v", got)
	}
	kill := func() {
		ts.fieldOf(t, 1, func(f *field) {
			for len(f.mobs) > 0 {
				ts.removeMob(f, f.mobs[0])
			}
		})
	}
	// after returns what a respawn after d more brings.
	after := func(d time.Duration) []string {
		clock.Lock()
		now = now.Add(d)
		clock.Unlock()
		ts.updateFields(ts.ch)
		got, _ := c.receiveAll(quietPeriod)
		return mobPackets(got)
	}
	kill()
	got, _ := c.receiveAll(quietPeriod)
	if got, want := mobPackets(got)[:2], []string{"ed00" + hexInt(firstMob) + "01", "ee00" + "00" + hexInt(firstMob)}; !slices.Equal(got, want) {
		t.Errorf("a kill: got %v, want %v", got, want)
	}

	if got := after(999 * time.Millisecond); got != nil {
		t.Errorf("before they have died: %v", got)
	}
	if got, want := after(time.Millisecond), []string{
		"ec00" + mobHex(firstMob+3, false, spawnHexBase, "fe", "ff"),
		"ee00" + "01" + mobHex(firstMob+3, true, spawnHexBase, "ff", "ff"),
	}; !slices.Equal(got, want) {
		t.Errorf("a new one\n got %v\nwant %v", got, want)
	}
	if got := after(28 * time.Second); got != nil {
		t.Errorf("before its time: %v", got)
	}
	if got := after(time.Second); len(got) != 2 || !strings.HasPrefix(got[0], "ec00"+hexInt(firstMob+4)) {
		t.Errorf("at its time: %v", got)
	}
	if got := after(time.Hour); got != nil {
		t.Errorf("all are there, or appear only once: %v", got)
	}

	// Nothing comes back while nobody is there.
	kill()
	_ = c.conn.Close()
	waitFor(t, func() bool { return store.state(20) == database.NotLoggedIn })
	clock.Lock()
	now = now.Add(time.Hour)
	clock.Unlock()
	ts.updateFields(ts.ch)
	ts.fieldOf(t, 1, func(f *field) {
		if len(f.mobs) != 0 {
			t.Errorf("%d monsters without players", len(f.mobs))
		}
	})
}

// One player has 3 of 4 places filled, six all of them; the capacity limits it.
func TestMobRespawnCount(t *testing.T) {
	for _, tt := range []struct{ players, places, capacity, want int }{
		{1, 4, 500, 3}, {1, 20, 500, 15}, {2, 20, 500, 16}, {6, 20, 500, 20}, {9, 20, 500, 20}, {6, 20, 7, 7}, {6, 20, -1, 20},
	} {
		srv := New(DefaultConfig(), nil, nil, fakeData{}, nil, discard)
		f := &field{key: fieldKey{0, 1, 1, 0}, capacity: tt.capacity}
		for range tt.places {
			f.points = append(f.points, &spawnPoint{life: snail(0, 0)})
		}
		for range tt.players {
			m := &member{channel: 1, session: &session{out: make(chan []byte, 100)}}
			m.now.Store(&view{mapID: 1})
			srv.players = append(srv.players, m)
		}
		srv.respawnMobs(f)
		if len(f.mobs) != tt.want {
			t.Errorf("%+v: %d monsters", tt, len(f.mobs))
		}
	}
}

func TestRespawnTimer(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1, snail(10, 0))}, fakeData{},
		func(srv *Server) { srv.timing.respawn = time.Millisecond; srv.now = time.Now })
	ts.enter(t, 20, 200)
	ts.fieldOf(t, 1, func(f *field) {
		f.mobs[0].info.DeathTime = 0
		ts.removeMob(f, f.mobs[0])
	})
	waitFor(t, func() (back bool) {
		ts.fieldOf(t, 1, func(f *field) { back = len(f.mobs) == 1 })
		return back
	})
}

// The monsters of a real map, with the real game data.
func TestMobsOfARealMap(t *testing.T) {
	maps := realMaps(t)
	assets, err := OpenAssets(assetsDir(t), discard)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := assets.Mob(100100); !ok || got.Level != 1 || got.HP != 8 || got.DeathTime <= 0 {
		t.Errorf("a snail is %+v, %v", got, ok)
	}
	if _, ok := assets.Mob(unknownMob); ok {
		t.Error("found a monster that does not exist")
	}
	data := &lockCheckedData{}
	ts := startServer(t, storeOn(snailField, nil), maps, data, func(srv *Server) { data.srv = srv })
	_, packets := ts.enter(t, 20, 200)
	spawned := packetsOf(packets, opcodes.Send_SPAWN_MONSTER)
	controlled := packetsOf(packets, opcodes.Send_SPAWN_MONSTER_CONTROL)
	if len(spawned) != 3 || len(controlled) != 3 {
		t.Fatalf("spawned %v, controlled %v", spawned, controlled)
	}
	npcs := packetsOf(packets, opcodes.Send_SPAWN_NPC)
	for _, n := range npcs {
		for _, m := range spawned {
			if n[4:12] == m[4:12] {
				t.Errorf("an NPC and a monster have the same id: %s, %s", n, m)
			}
		}
	}
	data.mu.Lock()
	defer data.mu.Unlock()
	if len(data.bad) > 0 {
		t.Errorf("game data used with the lock held: %v", data.bad)
	}
}
