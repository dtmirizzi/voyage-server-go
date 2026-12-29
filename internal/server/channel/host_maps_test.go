package channel

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

const (
	keeperNPC = 9000000 // talks, on the test's map
	walkerNPC = 9000001 // stands there too
	sealMob   = 100100
)

// mapGameData is what the test's server knows of reactors and monster skills.
type mapGameData struct{ reactorFake }

func (mapGameData) mobSkill(skill, _ int32) (mobSkillInfo, bool) {
	return mobSkillInfo{x: 7, duration: time.Duration(skill) * time.Second, happens: true}, true
}

// scriptedMaps is a server whose two maps are loaded from data as the game's are. Evan and
// his spouse are on the first one, which has a monster, two NPCs, a box and a boat.
type scriptedMaps struct {
	*testServer
	later        *alarms
	evan, spouse *testClient
}

func newScriptedMaps(t *testing.T, box string, scripts map[string]string) *scriptedMaps {
	t.Helper()
	assets := t.TempDir()
	write := func(path, content string) {
		path = filepath.Join(assets, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("String/Map.img.json", `{"maple": {
		"1": {"streetName": "Road", "mapName": "First"}, "2": {"streetName": "Road", "mapName": "Second"}}}`)
	ground := `"foothold": {"1": {"0": {"1": {"x1": -900, "y1": 100, "x2": 900, "y2": 100, "prev": 0, "next": 0}}}},
		"portal": {"0": {"pn": "sp", "pt": 0, "x": 0, "y": 90, "tm": 999999999, "tn": ""},
			"1": {"pn": "out00", "pt": 2, "x": 100, "y": 95, "tm": 2, "tn": "sp"}}`
	write("Map/Map/Map0/000000001.img.json", `{"info": {"returnMap": 2, "VRTop": -500, "VRBottom": 500, "VRLeft": -900, "VRRight": 900},
		"life": {"0": {"type": "m", "id": "100100", "x": 10, "y": 90, "fh": 1, "cy": 100, "rx0": -50, "rx1": 50, "mobTime": 5},
			"1": {"type": "n", "id": "9000000", "x": -10, "y": 90, "fh": 1, "cy": 100, "rx0": -60, "rx1": 40},
			"2": {"type": "n", "id": "9000001", "x": 30, "y": 90, "fh": 1, "cy": 100, "rx0": -60, "rx1": 40}},
		"reactor": {"0": {"id": "7001", "name": "box", "x": 20, "y": 100, "f": 0, "reactorTime": 30}},
		"area": {"0": {"x1": -500, "y1": -500, "x2": 500, "y2": 500}},
		"shipObj": {"x": 0},
		`+ground+`}`)
	write("Map/Map/Map0/000000002.img.json", `{"info": {"returnMap": 2, "VRTop": -500, "VRBottom": 500, "VRLeft": -900, "VRRight": 900}, `+ground+`}`)
	registry, err := gamemap.NewRegistryFromAssets(assets)
	if err != nil {
		t.Fatal(err)
	}

	states, err := data.Parse([]byte(box), "0007001.img")
	if err != nil {
		t.Fatal(err)
	}
	names, err := data.Parse([]byte(`{"9000000": {"name": "Keeper"}, "9000001": {"name": "Walker"}}`), "Npc.img")
	if err != nil {
		t.Fatal(err)
	}
	game := bagGame(t, new(int32))
	game.GameData = mapGameData{reactorFake{info: parseReactor(states, false)}}
	game.names = func() *data.Node { return names }
	game.mobs = func() *data.Node { return names }
	game.scripts = script.NewManager(script.Loader{ScriptsDir: writeScripts(t, scripts)}, game.book, discard)

	m := &scriptedMaps{later: &alarms{}}
	m.testServer = startServer(t, &shopStore{fakeStore: storeOn(1, nil)}, GameMaps{registry}, game, func(srv *Server) {
		srv.after = m.later.after
	})
	m.evan, _ = m.enter(t, 20, 200)
	m.spouse, _ = m.enter(t, 21, 210)
	m.evan.send(mapLoaded())
	m.spouse.send(mapLoaded())
	m.evan.receiveAll(quietPeriod)
	m.spouse.receiveAll(quietPeriod)
	return m
}

// received returns what a client has got, as one string of packets in hex.
func received(c *testClient) string {
	packets, _ := c.receiveAll(quietPeriod)
	return " " + strings.Join(hexes(packets), " ") + " "
}

// steps is an NPC script of which each step says what it found.
func steps(all ...string) string {
	src := `var status = -1; const Point = Java.type('java.awt.Point');
		function start() { action(1, 0, 0); }
		function action(mode, type, selection) { status++; var map = cm.getMap(), found = [];
		function see(v) { found.push(String(v)); }
		switch (status) {`
	for i, step := range all {
		src += "\ncase " + string(rune('0'+i)) + ":\n" + step + "\nbreak;"
	}
	return src + `} cm.sendNext(found.join(' ')); }`
}

func TestScriptMapsLive(t *testing.T) {
	t.Parallel()
	g := newScriptedMaps(t, `{"0": {"event": {"0": {"type": 0, "state": 1}}},
		"1": {"event": {"0": {"type": 0, "state": 2}}}, "2": {"event": {"0": {"type": 0, "state": 2}}}}`, map[string]string{"npc/9000000.js": steps(
		// 0: reading
		`see(map.getId()); see(map.getMapName()); see(map.getReturnMapId()); see(map.getReturnMap().getMapName());
		see(map.countPlayers()); see(map.getCharacterById(210).getName()); see(map.getCharacterById(210).getMapId());
		see(map.getCharacterById(210).getLevel() > 0); see(map.getNumPlayersInArea(0)); see(map.getArea(0).contains(new Point(0, 0)));
		see(map.getPortal("out00").getName()); see(map.getPortal(1).getName()); see(map.countMonsters());
		see(map.containsNPC(9000001)); see(map.getReactorByName("box").getState()); see(map.getDocked());
		see(cm.getPlayer().getPosition().getY()); see(cm.getWarpMap(2).getMapName()); see(cm.getWarpMap(999));
		see(cm.getPlayer().getAreaInfo(7000));`,
		// 1: monsters
		`map.killAllMonsters(); see(map.countMonsters());
		map.spawnMonsterOnGroundBelow(100100, 40, 50); map.spawnMonsterOnGroundBelow(cm.getMonsterLifeFactory(100100), new Point(60, 50));
		see(map.countMonster(100100)); map.instanceMapRespawn(); see(map.countMonsters());
		map.instanceMapForceRespawn(); see(map.countMonsters());
		map.killMonster(100100); see(map.countMonsters());`,
		// 2: a reset, and NPCs
		`map.resetPQ(1); see(map.countMonsters()); map.spawnAllMonstersFromMapSpawnList(); see(map.countMonsters());
		map.allowSummonState(false); map.killAllMonstersNotFriendly(); map.instanceMapForceRespawn(); see(map.countMonsters());
		map.allowSummonState(true); map.setMobGen(100100, false); map.instanceMapRespawn(); see(map.countMonsters());
		map.destroyNPC(9000001); see(map.containsNPC(9000001)); cm.spawnNpc(9000001, new Point(5, 50), map); see(map.containsNPC(9000001));
		map.destroyNPC(9000001); see(map.containsNPC(9000001));`,
		// 3: reactors
		`var box = map.getReactorByName("box"); box.forceHitReactor(1); see(map.getReactorByName("box").getState());
		map.resetReactors(); see(map.getReactorByName("box").getState());
		map.setReactorState(); see(map.getReactorByName("box").getState()); map.resetReactors(); map.shuffleReactors();
		see(map.getReactorsByIdRange(7000, 7002).size()); see(map.getReactorsByIdRange(1, 2).size());
		map.getReactorByName("box").delayedHitReactor(cm.getClient(), 100);`,
		// 4: what everyone sees
		`see(map.getReactorByName("box").getState()); map.startMapEffect("Hi", 5120000); map.startMapEffect("No", 5120000);
		map.broadcastShip(true); see(map.getDocked()); map.broadcastEnemyShip(false); see(map.getDocked()); map.toggleDrops();`,
		// 5: a monster weakens
		`map.spawnMonsterOnGroundBelow(100100, 40, 50); cm.weakenAreaBoss(100100, "Weak");`,
		// 6: another player is not an NPC script's to change
		`map.getCharacterById(210).gainMeso(5); see("changed");`,
	)})

	step := func(what, want string) string {
		t.Helper()
		got := received(g.evan)
		if want != "" && !strings.Contains(got, " "+sayNext(keeperNPC, want)+" ") {
			t.Fatalf("%s: want %q in%s", what, want, got)
		}
		return got
	}
	next := func(what, want string) string {
		t.Helper()
		g.evan.send(answerNPC(0, 1))
		return step(what, want)
	}

	g.evan.send(click(firstObjectID))
	step("reading", "1 First 2 Second 2 Spouse 1 true 2 true out00 out00 1 true 0 false 90 Second null null")
	next("monsters", "0 2 2 2 0")
	next("reset", "0 1 0 0 false true false")
	next("reactors", "1 0 1 1 0")
	g.fieldOf(t, 1, func(f *field) {
		if !f.noDrops && f.reactors[0].state != 0 {
			t.Errorf("reactor state %d", f.reactors[0].state)
		}
	})
	if n := g.later.ring(100 * time.Millisecond); n != 1 {
		t.Fatalf("%d delayed hits", n)
	}
	waitFor(t, func() (hit bool) {
		g.fieldOf(t, 1, func(f *field) { hit = f.reactors[0].state == 1 })
		return hit
	})
	g.spouse.receiveAll(quietPeriod)
	g.evan.receiveAll(quietPeriod)

	got := next("effects", "1 true false")
	weather := "8e0000" + le32(5120000) + mapleString("Hi")
	if !strings.Contains(got, weather) || strings.Contains(got, mapleString("No")) {
		t.Errorf("weather %s not once in%s", weather, got)
	}
	if other := received(g.spouse); !strings.Contains(other, "95000100 ") || !strings.Contains(other, weather) {
		t.Errorf("the boat and the weather for someone else:%s", other)
	}
	// Who comes now sees the effect and the boat.
	g.evan.send(goTo(0)) // nowhere
	g.evan.receiveAll(quietPeriod)

	got = next("weakened", "")
	g.fieldOf(t, 1, func(f *field) {
		if !f.noDrops {
			t.Error("drops are on")
		}
		m := f.mobs[len(f.mobs)-1]
		if len(m.statuses) != 2 || m.statuses[0].bit != 0x20 || m.statuses[1].bit != 0x4000000 {
			t.Errorf("statuses %+v", m.statuses)
		}
		w := spawnMob(m, false)
		if !strings.Contains(strings.Join(hexes([][]byte{w.Bytes()}), ""), "20000004"+"0700"+"9b000200ffff"+"0700"+"9d000100ffff") {
			t.Errorf("spawn packet %x", w.Bytes())
		}
	})
	if !strings.Contains(got, "f200") {
		t.Errorf("no status in%s", got)
	}
	if n := g.later.ring(155*time.Second) + g.later.ring(157*time.Second); n != 2 {
		t.Fatalf("%d statuses end", n)
	}
	if got := received(g.evan); strings.Count(got, " f300") != 2 {
		t.Errorf("statuses not canceled:%s", got)
	}

	g.spouse.receiveAll(quietPeriod)
	g.evan.send(answerNPC(0, 1))
	g.evan.receiveAll(quietPeriod)
	if got := received(g.spouse); got != "  " {
		t.Errorf("an NPC script changed someone else:%s", got)
	}
}

func TestScriptReactorMapsLive(t *testing.T) {
	t.Parallel()
	g := newScriptedMaps(t, `{"0": {"event": {"0": {"type": 0, "state": 1}}},
		"1": {"event": {"0": {"type": 0, "state": 1}}}}`, map[string]string{"reactor/7001.js": `
		var n;
		function hit() {}
		function act() {
			if (rm.getMap().countMonsters() < 2) {
				rm.destroyNpc(9000001);
				rm.spawnFakeMonster(8800000);
				rm.spawnMonster(8800003);
				rm.createMapMonitor(1, "out00");
				rm.playerMessage(5, "summoned " + rm.getMap().countMonsters());
			} else {
				rm.killMonster(8800003);
				var others = rm.getMap().getCharacters();
				for (var i = 0; i < others.size(); i++) {
					if (others.get(i).getId() == 210) { others.get(i).gainMeso(5); }
				}
				rm.getMap().warpEveryone(2);
			}
		}`})
	var oid int32
	g.fieldOf(t, 1, func(f *field) { oid = f.reactors[0].oid })

	g.evan.send(hitRequest(oid, 0, 0))
	got := received(g.evan)
	if !strings.Contains(got, pinkText("summoned 3")) || !strings.Contains(got, "0201"+le32(firstObjectID+1)) {
		t.Errorf("summoned:%s", got)
	}
	var body int32
	g.fieldOf(t, 1, func(f *field) {
		i := slices.IndexFunc(f.mobs, func(m *mob) bool { return m.id == zakumBody })
		if m := f.mobs[i]; !m.fake || m.controller != nil || !f.shielded(m) {
			t.Errorf("Zakum: fake %v, controlled %v", m.fake, m.controller != nil)
		}
		body = f.mobs[i].oid
	})
	// The monitor waits while someone is there.
	if n := g.later.ring(mapMonitorPeriod); n != 1 {
		t.Fatalf("%d monitors", n)
	}
	g.spouse.receiveAll(quietPeriod)

	g.evan.send(hitRequest(oid, 0, 0))
	got = received(g.evan)
	real := "ec00" + le32(body) + "05"
	if !strings.Contains(got, real) {
		t.Errorf("the body is not made real, %s:%s", real, got)
	}
	waitFor(t, func() bool { return g.mapOf(t, 200) == 2 && g.mapOf(t, 210) == 2 })
	if got := received(g.spouse); !strings.Contains(got, le32(5)) {
		t.Errorf("no mesos for the other:%s", got)
	}

	// Nobody is left, so the monitor starts the map over.
	g.later.ring(mapMonitorPeriod)
	g.fieldOf(t, 1, func(f *field) {
		if len(f.mobs) != 0 || f.reactors[0].state != 0 {
			t.Errorf("%d monsters, reactor state %d", len(f.mobs), f.reactors[0].state)
		}
	})
}

func TestMobSkillData(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	err := os.WriteFile(filepath.Join(dir, "MobSkill.img.json"), []byte(`{"157": {"level": {
		"1": {"time": 30, "x": 1}, "2": {"prop": 50}}}}`), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	p, err := data.NewProvider(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &Assets{log: discard, skill: p}
	if got, ok := a.mobSkill(157, 1); !ok || got != (mobSkillInfo{1, 30 * time.Second, true}) {
		t.Errorf("level 1: %+v %v", got, ok)
	}
	if got, ok := a.mobSkill(157, 2); !ok || got.happens {
		t.Errorf("level 2: %+v %v", got, ok)
	}
	if _, ok := a.mobSkill(155, 9); ok {
		t.Error("a skill that is not there")
	}
}

// inSession has the session of a character do something, and waits for it.
func (m *scriptedMaps) inSession(t *testing.T, id int32, do func(*session)) {
	t.Helper()
	done := make(chan struct{})
	if !m.member(t, id).session.post(func(p *Player) { defer close(done); do(p.session) }) {
		t.Fatal("the inbox is full")
	}
	select {
	case <-done:
	case <-time.After(answerWait):
		t.Fatal("waited too long")
	}
}

func TestOtherPlayersOfScripts(t *testing.T) {
	t.Parallel()
	g := newScriptedMaps(t, `{"0": {"event": {"0": {"type": 0, "state": 1}}}}`, nil)
	spouse := g.member(t, 210)
	g.inSession(t, 200, func(s *session) {
		c := s.clientOf(spouse)
		p, ok := c.Player.(*otherPlayer)
		if !ok || sessionOf(c) != spouse.session || sessionOf(s.clientOf(s.player.member)) != s || sessionOf(nil) != nil {
			t.Error("the wrong player")
			return
		}
		if p.ID() != 210 || p.Name() == "" || p.MapID() != 1 || p.Position() == (script.Point{}) {
			t.Errorf("player %d %q on %d at %v", p.ID(), p.Name(), p.MapID(), p.Position())
		}
		// A script that may not change players only looks.
		refused := func() (refused bool) {
			defer func() { refused = recover() != nil }()
			p.GainMeso(1)
			return
		}
		if !refused() {
			t.Error("changed by a script that may not")
		}
		s.npcTalk().reacting = true
		defer func() { s.npcTalk().reacting = false }()

		meso := p.Meso()
		p.GainMeso(7)
		p.GainExp(1)
		p.GainFame(1)
		if got := p.Meso(); got != meso+7 {
			t.Errorf("mesos %d, had %d", got, meso)
		}
		if p.Level() < 1 || p.Gender() > 1 || p.JobID() < 0 || p.IsPartyLeader() || p.QuestExpRate() != 1 || p.QuestMesoRate() != 1 {
			t.Error("wrong about the player")
		}
		const potion = 2000000
		stack := script.ItemStack{ID: potion, Quantity: 2}
		if !p.CanHoldAll([]script.ItemStack{stack}) || !p.CanHoldAfterRemoving(stack, potion, 0) || !p.AddItem(stack, false, -1) {
			t.Error("no room")
		}
		if n := p.ItemQuantity(potion, false); n < 2 || !p.HaveItemWithID(potion, false) {
			t.Errorf("%d potions", n)
		}
		p.RemoveItem(potion, 1)
		p.RemoveEquipped(potion, 0)
		const quest = 20011
		p.ForceStartQuest(quest, keeperNPC)
		p.SetQuestProgress(quest, 1, "001")
		if p.QuestStatus(quest) != script.QuestStarted || p.QuestNoRecord(quest) != script.QuestStarted || p.QuestProgress(quest, 1) != "001" {
			t.Errorf("quest %v %q", p.QuestStatus(quest), p.QuestProgress(quest, 1))
		}
		p.ResetQuestProgress(quest, 1)
		p.ResetAllQuestProgress(quest)
		p.RaiseQuestMobCount(sealMob)
		p.ForceCompleteQuest(quest, keeperNPC)
		if p.QuestStatus(quest) != script.QuestCompleted {
			t.Error("the quest is not done")
		}
		p.UpdateAreaInfo(7, "abc")
		if !p.ContainsAreaInfo(7, "b") || p.GetAreaInfo(7) != "abc" {
			t.Errorf("area info %q", p.GetAreaInfo(7))
		}
		if !p.MapContainsNPC(keeperNPC) || p.PlayerCount(1) != 2 {
			t.Error("wrong about the map")
		}
		p.BlockPortal("x")
		p.UnblockPortal("x")
		p.SetCS(false)
		p.SetNPCCooldown(testNow)
		p.FlushDelayedQuestUpdates()
		p.BroadcastToMap(serverNoticeBytes())
		c.Sink.SendPacket(serverNoticeBytes())
		// What the other cannot do fails the script.
		for _, fails := range []func(){func() { p.SavedLocation("FREE_MARKET") }} {
			func() {
				defer func() {
					if recover() == nil {
						t.Error("did what is not there")
					}
				}()
				fails()
			}()
		}
		p.SaveLocation("FREE_MARKET") // fails in the other's session, which goes on
		p.ChangeMapToPortal(2, 0)
		p.ChangeMapToPortalName(1, "sp")
		p.ChangeMap(2)
		p.WarpEveryone(1)
	})
	waitFor(t, func() bool { return g.mapOf(t, 210) == 1 })
}

func serverNoticeBytes() []byte { return []byte{0x44, 0, 0, 0, 0} }

func TestScriptMapObjectsAndPortals(t *testing.T) {
	t.Parallel()
	g := newScriptedMaps(t, `{"0": {"event": {"0": {"type": 0, "state": 1}}}, "1": {"event": {"0": {"type": 0, "state": 2}}}}`, nil)
	var drop int32
	g.fieldOf(t, 1, func(f *field) {
		d := newDrop(nil, 10, 200, testNow)
		g.addDrop(f, d, d.at, 0)
		drop = d.oid
	})
	g.inSession(t, 200, func(s *session) {
		me := s.npcTalk()
		where, ok := me.Map().(*liveMap)
		if !ok {
			t.Error("no map")
			return
		}
		if items := where.Objects(script.Items); len(items) != 1 || items[0].OID != drop {
			t.Errorf("items %v", items)
		}
		where.TakeItem(drop)
		where.TakeItem(drop)
		where.ClearDrops()
		if len(where.Objects(script.Items)) != 0 {
			t.Error("the item is still there")
		}
		if where.Portal("none") != nil || where.PortalByID(99) != nil {
			t.Error("portals that are not there")
		}
		where.Portal("out00").SetState(false)
		where.PortalByID(1).SetScript("gate")
		if got := s.srv.scripted(where.key, where.land().PortalByName("out00")).Script; got != "gate" {
			t.Errorf("script %q", got)
		}
		if me.WarpMap(999) != nil {
			t.Error("a map that is not there")
		}
		other := me.WarpMap(2)
		if other.ReturnMapID() != 2 || other.(*liveMap).ReturnMap().ID() != 2 {
			t.Error("return maps")
		}
		where.HitReactor(where.Objects(script.Reactors)[0].OID, s.clientOf(g.member(t, 210)), 0)
		where.HitReactor(-1, nil, 0)
		where.SpawnNPC(1, script.Point{}) // there is no such NPC
		where.StartMapEffect("Hi", 5120000, 1000)
		if me.Position() == (script.Point{}) {
			t.Error("nowhere")
		}
		me.reacting = true
		me.WarpEveryone(2)
		me.reacting = false
	})
	waitFor(t, func() bool { return g.mapOf(t, 200) == 2 && g.mapOf(t, 210) == 2 })
	// Who comes back while the effect is on sees it, and the boat.
	g.evan.receiveAll(quietPeriod)
	g.inSession(t, 200, func(s *session) {
		if err := s.changeMap(1, randomSpawnPoint); err != nil {
			t.Error(err)
		}
	})
	if got := received(g.evan); !strings.Contains(got, "8e0000"+le32(5120000)+mapleString("Hi")) || !strings.Contains(got, " 95000200 ") {
		t.Errorf("effect and boat:%s", got)
	}
	if n := g.later.ring(time.Second); n != 1 {
		t.Fatalf("%d effects end", n)
	}
	if got := received(g.evan); !strings.Contains(got, " 8e000000000000 ") && !strings.Contains(got, " 8e00"+"00"+le32(0)+" ") {
		t.Errorf("the effect goes on:%s", got)
	}
}
