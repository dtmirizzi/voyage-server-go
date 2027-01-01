package script

import (
	"strings"
	"testing"
	"time"
)

// fakeMap is a map that notes what scripts do to it.
type fakeMap struct {
	g       *game
	id      int32
	players []*Client
	objects map[ObjectKind][]MapObject
	portals []MapPortal
	areas   []Rect
}

func (g *game) Map() Map { return g.where(g.mapID) }

func (g *game) WarpMap(id int32) Map {
	if id == 404 {
		return nil
	}
	return g.where(id)
}

func (*game) MarketPortalID(int32) int32 { return 0 }

func (g *game) where(id int32) *fakeMap {
	if g.maps == nil {
		g.maps = map[int32]*fakeMap{}
	}
	if g.maps[id] == nil {
		g.maps[id] = &fakeMap{g: g, id: id, objects: map[ObjectKind][]MapObject{}}
	}
	return g.maps[id]
}

func (g *game) Position() Point { return Point{30, 40} }

func (f *fakeMap) ID() int32          { return f.id }
func (f *fakeMap) Name() string       { return "Somewhere" }
func (f *fakeMap) ReturnMapID() int32 { return 100000000 }
func (f *fakeMap) ReturnMap() Map     { return f.g.where(100000000) }
func (f *fakeMap) Players() []*Client { return f.players }
func (f *fakeMap) Broadcast(p []byte) { f.g.note("map %d %x", f.id, p) }
func (f *fakeMap) StartMapEffect(msg string, effectId int32, durationMs int64) {
	f.g.note("map %d effect %s %d %d", f.id, msg, effectId, durationMs)
}
func (f *fakeMap) WarpEveryone(to int32)            { f.g.note("map %d warp %d", f.id, to) }
func (f *fakeMap) Objects(k ObjectKind) []MapObject { return f.objects[k] }
func (f *fakeMap) Areas() []Rect                    { return f.areas }
func (f *fakeMap) KillAllMonsters()                 { f.g.note("map %d kill all", f.id) }
func (f *fakeMap) Reset(level int32, pq bool)       { f.g.note("map %d reset %d %v", f.id, level, pq) }
func (f *fakeMap) SpawnAll(level int32, pq bool)    { f.g.note("map %d spawn %d %v", f.id, level, pq) }
func (f *fakeMap) DestroyNPC(id int32)              { f.g.note("map %d destroy npc %d", f.id, id) }
func (f *fakeMap) SpawnMonster(id int32, at Point)  { f.g.note("map %d monster %d at %v", f.id, id, at) }
func (f *fakeMap) ToggleDrops()                     { f.g.note("map %d toggle drops", f.id) }
func (f *fakeMap) ForceReactor(oid int32, s int8)   { f.g.note("reactor %d state %d", oid, s) }
func (f *fakeMap) HitReactor(oid int32, by *Client, delay time.Duration) {
	f.g.note("reactor %d hit by %d after %v", oid, by.Player.ID(), delay)
}
func (f *fakeMap) ShuffleReactors()               { f.g.note("map %d shuffle", f.id) }
func (f *fakeMap) TakeItem(oid int32)             { f.g.note("item %d gone", oid) }
func (f *fakeMap) AllowSummonState(allowed bool)  { f.g.note("map %d summon %v", f.id, allowed) }
func (f *fakeMap) KillAllMonstersNotFriendly()    { f.g.note("map %d kill not friendly", f.id) }
func (f *fakeMap) ClearDrops()                    { f.g.note("map %d clear drops", f.id) }
func (f *fakeMap) Docked() bool                   { return false }
func (f *fakeMap) SetMobGen(mobID int32, on bool) { f.g.note("map %d mobgen %d %v", f.id, mobID, on) }
func (f *fakeMap) ResetReactors()                 { f.g.note("map %d reset reactors", f.id) }
func (f *fakeMap) GetReactorsByIDRange(first, last int32) []MapObject {
	f.g.note("map %d reactors %d-%d", f.id, first, last)
	return nil
}
func (f *fakeMap) KillMonsters(id int32, drops bool) { f.g.note("map %d kill %d %v", f.id, id, drops) }
func (f *fakeMap) BroadcastShip(docked bool)         { f.g.note("map %d ship %v", f.id, docked) }
func (f *fakeMap) BroadcastEnemyShip(docked bool)    { f.g.note("map %d enemy ship %v", f.id, docked) }
func (f *fakeMap) InstanceMapRespawn()               { f.g.note("map %d respawn", f.id) }
func (f *fakeMap) InstanceMapForceRespawn()          { f.g.note("map %d force respawn", f.id) }

func (f *fakeMap) Portal(name string) *MapPortal {
	for n := range f.portals {
		if f.portals[n].Name == name {
			return &f.portals[n]
		}
	}
	return nil
}

// checks runs JavaScript conditions in the action of an NPC script, and fails the test for
// each that is not true.
func (g *game) checks(conditions ...string) {
	g.t.Helper()
	for _, condition := range conditions {
		m := g.m
		g.m = NewManager(inline(g.t, map[string]string{
			"npc/1.js": "function start() { if ((" + condition + ") !== true) throw new Error('is false'); cm.sendOk('ok'); }",
		}), m.quests, m.log)
		g.m.Settings, g.m.BossLog = m.Settings, m.BossLog
		g.m.now = m.now
		g.events = nil
		g.log.Reset()
		g.c.lastNPCClick = 0
		g.m.StartNPC(g.c, 1, -1, "")
		if !strings.Contains(strings.Join(g.events, " "), say(1, "ok")) {
			g.t.Errorf("%s: %s", condition, g.log.String())
		}
		g.m.DisposeNPC(g.c)
		g.m = m
	}
	g.events = nil
}

func mapGame(t *testing.T) *game {
	g := newGame(t, Loader{})
	here := g.where(g.mapID)
	here.players = []*Client{g.c}
	here.portals = []MapPortal{{ID: 3, Name: "out00", Position: Point{0, 0}}}
	here.objects[Monsters] = []MapObject{{OID: 11, ID: 100100}, {OID: 12, ID: 100101}, {OID: 13, ID: 100101}}
	here.objects[NPCs] = []MapObject{{OID: 21, ID: 1, Position: Point{5, -6}}}
	here.objects[Reactors] = []MapObject{{OID: 31, ID: 2001, Name: "gate", State: 1}, {OID: 32, ID: 2002, Name: "door"}}
	here.objects[Items] = []MapObject{{OID: 41, ID: 4000000}}
	here.areas = []Rect{{30, 40, 10, 10}, {20, 40, 10, 10}}
	return g
}

func TestMapQueries(t *testing.T) {
	g := mapGame(t)
	g.checks(
		`cm.getMap().getId() === 104000000`,
		`cm.getPlayer().getMap().getMapName() === "Somewhere"`,
		`cm.getMap(5).getId() === 5`,
		`cm.getWarpMap(5).countMonsters() === 0`,
		`cm.getMap(404) === null`,
		`cm.getMap().equals(cm.getPlayer().getMap())`,
		`!cm.getMap().equals(cm.getMap(5))`,
		`!cm.getMap().equals(null)`,
		`cm.getMap().getReturnMapId() === 100000000`,
		`cm.getMap().getReturnMap().getId() === 100000000`,

		`cm.getMap().countPlayers() === 1`,
		`cm.getMap().getPlayers().get(0).getName() === "Tester"`,
		`cm.getMap().getAllPlayers().iterator().next().getId() === 7`,
		`cm.getMap().getCharacterById(7).getLevel() === 30`,
		`cm.getMap().getCharacterById(8) === null`,

		`cm.countMonster() === 3`,
		`cm.countAllMonstersOnMap(5) === 0`,
		`cm.getMap().countMonster(100101) === 2`,
		`cm.getMap().countMonster(100100, 100101) === 3`,
		`cm.getMap().getMonsters().size() === 3`,
		`cm.getMap(5).getMonsters().isEmpty()`,
		`cm.getMap().getMonsterById(100100).getObjectId() === 11`,
		`cm.getMap().getMonsterById(1) === null`,
		`cm.getMap().getNPCById(1).getPosition().y === -6`,
		`cm.getMap().getMapObject(21).getPosition().getX() === 5`,
		`cm.getMap().getMapObject(99) === null`,
		`cm.getMap().countItems() === 1`,
		`cm.getMap().getItems().get(0).getItemId() === 4000000`,

		`cm.getMap().getReactorByName("gate").getState() === 1`,
		`cm.getMap().getReactorByName("wall") === null`,
		`cm.getMap().getReactorById(2002).getName() === "door"`,
		`cm.isAllReactorState(2001, 1)`,
		`!cm.isAllReactorState(2002, 1)`,
		`cm.isAllReactorState(9999, 1)`, // none of them is in another state

		`cm.getMap(980000603).isCPQWinnerMap() && !cm.getMap(980000603).isCPQLoserMap()`,
		`cm.getMap(980033400).isCPQLoserMap() && !cm.getMap(980000703).isCPQWinnerMap()`,
		`!cm.getMap(980030300).isCPQWinnerMap() && !cm.getMap().isCPQWinnerMap()`,

		`cm.getMap().getPortal("out00").getId() === 3`,
		`cm.getMap().getPortal("in") === null`,
		`cm.getMap().getPortal("out00").getPosition().distance(cm.getPlayer().getPosition()) === 50`,
		// The left and top edges belong to a Rectangle, and the others do not.
		`cm.getMap().getArea(0).contains(cm.getPlayer().getPosition())`,
		`!cm.getMap().getArea(1).contains(cm.getPlayer().getPosition())`,
		`cm.getMap().getAreas().size() === 2`,
		`cm.getMap().getNumPlayersInArea(0) === 1`,
		`cm.getMap().getNumPlayersInArea(1) === 0`,
	)
}

func TestMapChanges(t *testing.T) {
	for src, want := range map[string][]string{
		`cm.getMap().killAllMonsters()`:                                           {"map 104000000 kill all"},
		`cm.getMap(5).killAllMonsters()`:                                          {"map 5 kill all"},
		`cm.getMap().destroyNPC(9)`:                                               {"map 104000000 destroy npc 9"},
		`cm.getMap().spawnMonsterOnGroundBelow(9500317, 1700, 80)`:                {"map 104000000 monster 9500317 at {1700 80}"},
		`cm.getMap().toggleDrops()`:                                               {"map 104000000 toggle drops"},
		`cm.resetMapObjects(5)`:                                                   {"map 5 reset 1 false"},
		`cm.getMap().resetMapObjects()`:                                           {"map 104000000 reset 1 false"},
		`cm.getWarpMap(5).resetPQ()`:                                              {"map 5 reset 1 true"},
		`cm.getWarpMap(5).resetPQ(3)`:                                             {"map 5 reset 3 true"},
		`cm.getMap().spawnAllMonstersFromMapSpawnList()`:                          {"map 104000000 spawn 1 false"},
		`cm.getMap().spawnAllMonstersFromMapSpawnList(2, true)`:                   {"map 104000000 spawn 2 true"},
		`cm.getMap().setReactorState()`:                                           {"reactor 32 state 1"}, // the other is there
		`cm.getMap().getReactorByName("gate").forceHitReactor(1)`:                 {"reactor 31 state 1"},
		`cm.getMap().getReactorByOid(31).hitReactor(cm.getClient())`:              {"reactor 31 hit by 7 after 0s"},
		`cm.getMap().getReactorByOid(31).delayedHitReactor(cm.getClient(), 3500)`: {"reactor 31 hit by 7 after 3.5s"},
		`cm.getMap().makeDisappearItemFromMap(null)`:                              {},
		`cm.getMap().makeDisappearItemFromMap(cm.getMap().getItems().get(0))`:     {"item 41 gone"},
		`cm.getMap().warpEveryone(2)`:                                             {"map 104000000 warp 2"},
		`cm.getMap().dropMessage(6, "a")`:                                         {"map 104000000 440006" + "010061" + "00000000"},
	} {
		g := mapGame(t)
		g.m.loader = inline(t, map[string]string{"npc/1.js": "function start() { " + src + "; }"})
		if !g.m.StartNPC(g.c, 1, -1, "") {
			t.Fatalf("%s: %s", src, g.log.String())
		}
		t.Run(src, func(*testing.T) { g.expect(want...) })
	}
}

// A Player without maps, as the interface allows, answers getMap as before.
func TestNoMapHost(t *testing.T) {
	for _, src := range []string{`cm.getMap()`, `cm.getPlayer().getMap()`, `cm.countMonster()`} {
		g := newGame(t, inline(t, map[string]string{"npc/1.js": "function start() { " + src + "; }"}))
		g.c.Player = struct{ Player }{g}
		if g.m.StartNPC(g.c, 1, -1, ""); !strings.Contains(g.log.String(), "not ported yet") {
			t.Errorf("%s: %s", src, g.log.String())
		}
	}
}
