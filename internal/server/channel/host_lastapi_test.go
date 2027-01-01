package channel

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// lastStore is a store that also has who drops what, and player NPCs.
type lastStore struct {
	*fakeStore
	mu    sync.Mutex
	npcs  []playerNPC
	areas []playerNPCArea
	moved int
}

func (s *lastStore) Droppers(_ context.Context, item int32) ([]int32, error) {
	if item == 2280000 {
		return []int32{100100, 100100, 5}, nil
	}
	return nil, nil
}

func (s *lastStore) ReactorSkillBooks(context.Context) ([]int32, error) {
	return []int32{2280001}, nil
}

func (s *lastStore) PlayerNPCs(context.Context) ([]playerNPC, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.npcs), nil
}

func (s *lastStore) PlayerNPCAreas(context.Context) ([]playerNPCArea, error) { return s.areas, nil }

func (s *lastStore) CreatePlayerNPC(_ context.Context, n playerNPC) (int32, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n.ID = int32(len(s.npcs) + 1)
	s.npcs = append(s.npcs, n)
	return n.ID, nil
}

func (s *lastStore) MovePlayerNPC(context.Context, playerNPC) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.moved++
	return nil
}

func (s *lastStore) SetPlayerNPCArea(_ context.Context, podium, _ bool, value, world, mapID int32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := playerNPCArea{World: world, Map: mapID, Step: value}
	if podium {
		a.Step, a.Podium = 0, value
	}
	s.areas = append(s.areas, a)
	return nil
}

// lastData has a buff skill.
type lastData struct{ fakeData }

func (lastData) SkillEffect(_, level int32) (SkillEffect, bool) {
	return SkillEffect{MPCon: 8}, level > 0
}

func (lastData) SkillBuff(_, _ int32) (time.Duration, []statup) {
	return time.Minute, []statup{{buffWDef, 20}}
}

// lastGame is a game with the bag's items, the given scripts and Act and Check files.
func lastGame(t *testing.T, scripts map[string]string) *NPCs {
	t.Helper()
	game := bagGame(t, new(int32))
	game.GameData = lastData{}
	game.scripts = script.NewManager(script.Loader{ScriptsDir: writeScripts(t, scripts)}, game.book, discard)
	parse := func(src string) *data.Node {
		n, err := data.Parse([]byte(src), "x")
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	acts := parse(`{"1": {"1": {"item": {"0": {"id": 2280002, "count": 1}}, "skill": {"0": {"id": 22121000}}}},
		"2": {"1": {"item": {"0": {"id": 2280003, "count": 1}}}}}`)
	checks := parse(`{"1": {"0": {}}, "2": {"0": {"quest": {"0": {"id": 3}}}}, "3": {"0": {"item": {"0": {"id": 4161015}}}}}`)
	quests := game.book.quest
	game.book.quest = func(name string) *data.Node {
		switch name {
		case "Act.img":
			return acts
		case "Check.img":
			return checks
		}
		return quests(name)
	}
	mobs := parse(`{"100100": {"name": "Snail"}}`)
	game.mobs = func() *data.Node { return mobs }
	return game
}

// scripted runs npc/7.js for a player whose scripts may change it.
func scripted(t *testing.T, ts *testServer, character int32) {
	t.Helper()
	m := ts.member(t, character)
	failed, err := ask(t.Context(), m.session, func(*Player) (failed any) {
		nt := m.session.npcTalk()
		nt.reacting = true
		defer func() { nt.reacting = false }()
		if !nt.game().scripts.StartNPC(nt.client, 7, -1, "") {
			return "the script failed"
		}
		return nil
	})
	if err != nil || failed != nil {
		t.Fatal(err, failed)
	}
}

const lastScript = `function start() {
	var p = cm.getPlayer();
	function see(what, v) { p.message(what + "=" + String(v)); }
	see("fits", cm.canHoldAllAfterRemoving([2000000], [1], [2000000], [1]));
	var record = cm.getQuestRecord(7662);
	see("before", record.getCustomData());
	record.setCustomData("12");
	see("after", cm.getQuestRecord(7662).getCustomData());
	p.saveLocation("FREE_MARKET");
	see("peek", p.peekSavedLocation("FREE_MARKET"));
	see("taken", p.getSavedLocation("FREE_MARKET"));
	see("gone", p.peekSavedLocation("FREE_MARKET"));
	p.saveLocation("WORLDTOUR");
	var books = cm.getAvailableSkillBooks(), all = [];
	for (var i = 0; i < books.length; i++) all.push(books[i]);
	see("books", all.join());
	var mobs = cm.getNamesWhoDropsItem(2280000);
	see("mobs", mobs.length + " " + mobs[0]);
	see("quest", cm.getSkillBookInfo(2280002));
	see("questbook", cm.getSkillBookInfo(2280003));
	see("reward", cm.getSkillBookInfo(-22121000));
	see("reactor", cm.getSkillBookInfo(2280001));
	see("none", cm.getSkillBookInfo(2280009) === "");
	see("noitem", cm.getItemEffect(1234567));
	see("applied", cm.getItemEffect(2000000).applyTo(p));
	cm.setHair(30020);
	cm.setFace(20001);
	see("looks", p.getHair() + " " + p.getFace());
	var em = cm.getEventManager("Test");
	see("started", em.startInstance(p));
	var eim = p.getEventInstance();
	eim.applyEventPlayersSkillBuff(1001003);
	see("iv", eim.getEm().getIv().invokeFunction("ping", eim));
	cm.dispose();
}`

const lastEvent = `function init() {}
function setup(difficulty, lobby) { return em.newInstance("Test" + lobby); }
function playerEntry(eim, player) {}
function ping(eim) { return "pong " + eim.getName().substring(0, 4); }`

func TestLiveLastScriptMethods(t *testing.T) {
	t.Parallel()
	game := lastGame(t, map[string]string{"npc/7.js": lastScript, "event/Test.js": lastEvent})
	store := &lastStore{fakeStore: newFakeStore()}
	logs := new(logged)
	game.scripts = script.NewManager(script.Loader{ScriptsDir: writeScripts(t, map[string]string{"npc/7.js": lastScript, "event/Test.js": lastEvent})}, game.book, logs.logger())
	ts := startServer(t, store, testMaps, game, func(srv *Server) { srv.log = logs.logger() })
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(logs.String())
		}
	})
	ts.started(t)
	c, _ := ts.enter(t, 20, 200)
	c.receiveAll(quietPeriod)
	scripted(t, ts, 200)
	got := received(c)
	for _, want := range []string{
		"fits=true", "before=null", "after=12", "peek=130020000", "taken=130020000", "gone=-1",
		"mobs=1 Snail", "quest=    Obtainable through #rquestline#k.",
		"questbook=    Obtainable through #rquestline#k (collecting book).",
		"reward=    Obtainable through #rquestline#k (quest reward).",
		"reactor=    Obtainable through #rexploring#k (loot boxes).",
		"none=true", "noitem=null", "applied=true", "looks=30020 20001", "started=true", "iv=pong Test",
	} {
		if !strings.Contains(got, pinkText(want)) {
			t.Errorf("no %q in%s", want, got)
		}
	}
	// the buff of the skill that was applied to the event's players
	has(t, "buff", got, "2000")
	ts.change(t, 200, func(p *Player) {
		if p.savedLocations["WORLDTOUR"].mapID != 130020000 || !p.unsaved {
			t.Errorf("saved %v", p.savedLocations)
		}
		if q := p.quest(7662); q == nil || q.Status != 0 {
			t.Errorf("record %+v", q)
		}
		if len(p.buffs) != 1 || p.buffs[0].source != 1001003 {
			t.Errorf("buffs %v", p.buffs)
		}
		if u := copyProgress(p); len(u.locations) != 1 {
			t.Errorf("to be saved: %v", u.locations)
		}
	})
}

func TestLiveAdminShop(t *testing.T) {
	t.Parallel()
	customs := t.TempDir()
	file := filepath.Join(customs, "server", "admin-shops.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(`{"7": {"wish": 1, "items": {
		"1": {"item": 4000000, "price": -5}, "0": {"item": 2000000, "price": 60, "max": 10},
		"2": {"item": 2000005, "price": 10, "off": 1}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	game := lastGame(t, nil)
	game.book.customs = customs
	game.book.text = func(string) *data.Node {
		n, err := data.Parse([]byte(`{"2000000": {"name": "Red Potion"}, "Etc": {"4000000": {"name": "Shell"}}}`), "x")
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	store := storeOn(130020000, func(p *Player) {
		p.Char.Inventory(character.InventoryEtc).AddItemFromDB(character.NewItem(4000000, 1, 3))
		p.Char.Meso = 1000
	})
	ts := startServer(t, store, npcMaps{[]mapNPC{{oid: oidOf(7), id: 7}}}, game, nil)
	c, _ := ts.enter(t, 20, 200)
	c.receiveAll(quietPeriod)
	var potions, shells int32
	ts.change(t, 200, func(p *Player) { potions, shells = p.quantity(2000000), p.quantity(4000000) })
	trade := func(sn int32, count, slot int) string {
		w := request(opcodes.Recv_ADMIN_SHOP)
		w.WriteByteInt(1)
		w.WriteInt(sn)
		w.WriteShort(count)
		w.WriteShort(slot)
		c.send(w)
		return received(c)
	}
	// nothing is answered while no window is open
	if got := trade(1, 1, 0); strings.Contains(got, "330104") {
		t.Errorf("answered%s", got)
	}
	c.send(click(oidOf(7)))
	window := "340107000000" + "0300" + le32(1) + le32(2000000) + le32(60) + "00" + "0a00"
	has(t, "window", received(c), window)
	result := func(code string) string { return "330104" + code }
	has(t, "buys two", trade(1, 2, 0), result("00"))
	has(t, "too many", trade(1, 11, 0), result("09"))
	has(t, "greyed", trade(3, 1, 0), result("06"))
	has(t, "sells", trade(2, 2, 1), result("00"))
	has(t, "nothing there", trade(2, 1, 9), result("01"))
	ts.change(t, 200, func(p *Player) {
		if p.Char.Meso != 1000-120+10 {
			t.Errorf("meso %d", p.Char.Meso)
		}
		if n := p.quantity(2000000) - potions; n != 2 {
			t.Errorf("%d potions", n)
		}
		if n := p.quantity(4000000) - shells; n != -2 {
			t.Errorf("%d shells", n)
		}
	})
	closed := request(opcodes.Recv_ADMIN_SHOP)
	closed.WriteByteInt(2)
	c.send(closed)
	if got := trade(1, 1, 0); strings.Contains(got, "330104") {
		t.Errorf("answered a closed window%s", got)
	}
}

func TestLivePlayerNPC(t *testing.T) {
	t.Parallel()
	const hall, chamber = hallOfWarriors, knightsChamber
	scripts := map[string]string{
		"npc/rank_user.js": `function start() { var n = cm.getPlayerNPCByScriptid(cm.getNpc());
			cm.sendOk(n.getName() + " " + n.getWorldRank() + " " + n.getOverallJobRank()); }`,
		"npc/7.js": `function start() { var PlayerNPC = Java.type('server.life.PlayerNPC');
			cm.getPlayer().message("made=" + PlayerNPC.spawnPlayerNPC(130000100, cm.getPlayer()));
			cm.getPlayer().message("again=" + PlayerNPC.spawnPlayerNPC(130000100, cm.getPlayer())); cm.dispose(); }`,
	}
	game := lastGame(t, nil)
	game.book.npcExists = func(int32) bool { return true }
	store := &lastStore{fakeStore: storeOn(chamber, func(p *Player) { p.Position.Y = 100 })}
	maps := mobMaps{chamber: dropMap(chamber), hall: dropMap(hall)}
	logs := new(logged)
	game.scripts = script.NewManager(script.Loader{ScriptsDir: writeScripts(t, scripts)}, game.book, logs.logger())
	ts := startServer(t, store, maps, game, func(srv *Server) { srv.log = logs.logger() })
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(logs.String())
		}
	})
	c, _ := ts.enter(t, 20, 200)
	c.receiveAll(quietPeriod)

	scripted(t, ts, 200)
	got := received(c)
	has(t, "made", got, pinkText("made=true"), pinkText("again=false"), "03010101000000", "510001"+le32(playerNPCBase+2100)+mapleString("Evan"))
	first := ts.playerNPCsOn(0, chamber)[0]
	// Evan's block, on the knights' chamber
	if first.ScriptID != playerNPCBase+2100 {
		t.Errorf("script id %d", first.ScriptID)
	}
	if first.WorldRank != 1 || first.OverallRank != 1 || first.FH != 7 || first.CY != 100 || first.RX0 != first.X+50 {
		t.Errorf("%+v", first)
	}

	// The grid crowds closer when it is full, and moves those that stand there.
	seed := playerNPCSeed{world: 0, job: character.Magician, equips: map[int16]int32{-5: 1040002}}
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		seed.name = name
		if !ts.spawnPlayerNPC(chamber, seed) {
			t.Fatalf("no room for %s", name)
		}
	}
	list := ts.playerNPCsOn(0, chamber)
	if len(list) != 6 || store.moved != 5 || ts.playerNPCs.step[playerNPCKey{0, chamber}] != 1 {
		t.Errorf("%d NPCs, %d moved, areas %v", len(list), store.moved, store.areas)
	}
	places := map[int32]bool{}
	for _, n := range list {
		places[n.X] = true
	}
	if len(places) != 6 {
		t.Errorf("places %v", places)
	}
	received(c)

	// The podium of a hall of fame has three places at first, and then more.
	for _, name := range []string{"f", "g", "h", "i"} {
		seed.name = name
		if !ts.spawnPlayerNPC(hall, seed) {
			t.Fatalf("no place for %s", name)
		}
	}
	if on := ts.playerNPCsOn(0, hall); len(on) != 4 || store.moved != 8 {
		t.Errorf("%d on the podium, %d moved", len(on), store.moved)
	}

	// Whoever comes to the map is shown them, and can talk to one.
	ts.change(t, 200, func(p *Player) { p.session.showNPCs() })
	has(t, "shown", received(c), "030101", "510001")
	ts.change(t, 200, func(p *Player) { p.session.npcTalk().cooldown = time.Time{} })
	time.Sleep(600 * time.Millisecond) // clicks may only come every so often
	c.send(click(1))
	has(t, "rank", received(c), mapleString("Evan 1 1"))

	// They are there again after a restart.
	other := startServer(t, store, maps, game, nil)
	if n := len(other.playerNPCsOn(0, chamber)); n != 6 {
		deadline := time.Now().Add(5 * time.Second)
		for ; n != 6 && time.Now().Before(deadline); n = len(other.playerNPCsOn(0, chamber)) {
			time.Sleep(10 * time.Millisecond)
		}
		if n != 6 {
			t.Errorf("%d NPCs after a restart", n)
		}
	}
}

func TestLiveGMEvent(t *testing.T) {
	t.Parallel()
	game := lastGame(t, map[string]string{"npc/7.js": `function start() { var e = cm.getEvent();
		cm.getPlayer().message(e === null ? "none" : e.getMapId() + " " + e.getLimit()); cm.dispose(); }`})
	store := storeOn(1, nil)
	load := store.players[200]
	store.players[200] = func() *Player { p := load(); p.Char.MapID = 2; return p }
	maps := mobMaps{1: dropMap(1), 2: dropMap(2)}
	maps[1].m.Name = "Field"
	ts := startServer(t, store, maps, game, nil)
	gm, _ := ts.enter(t, 1, 1)
	c, _ := ts.enter(t, 20, 200)
	gm.receiveAll(quietPeriod)
	c.receiveAll(quietPeriod)
	say := func(who *testClient, text string) string {
		who.send(generalChatRequest(text, 0))
		return received(who)
	}
	has(t, "none", say(c, "@joinevent"), pinkText("There is currently no event in progress."))
	has(t, "nothing to leave", say(c, "@leaveevent"), pinkText("You are not currently in an event."))
	say(gm, "!startevent 1 x")
	text := "[Event] An event has started on Field and will allow 1 players to join. Type @joinevent to participate."
	has(t, "told", received(c), "7a00"+mapleString(text), blueNotice(text))
	scripted(t, ts, 200)
	has(t, "script", received(c), pinkText("1 1"))
	say(c, "@joinevent")
	waitFor(t, func() bool { return ts.mapOf(t, 200) == 1 })
	c.send(mapLoaded())
	has(t, "in it", say(c, "@joinevent"), pinkText("You are already in the event."))
	if e := ts.srvEvent(); e == nil || e.Limit() != 0 {
		t.Fatalf("event %+v", e)
	}
	say(c, "@leaveevent")
	waitFor(t, func() bool { return ts.mapOf(t, 200) == 2 })
	if e := ts.srvEvent(); e == nil || e.Limit() != 1 {
		t.Fatalf("event %+v", e)
	}
	has(t, "ended", say(gm, "!endevent"), pinkText("You have ended the event. No more players may join."))
	if ts.srvEvent() != nil {
		t.Error("the event is still on")
	}
}

// srvEvent is the game masters' event of channel 1.
func (ts *testServer) srvEvent() *gmEvent {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.gmEvents[channelKey{0, 1}]
}

func TestLiveAutoDeploy(t *testing.T) {
	t.Parallel()
	game := lastGame(t, nil)
	game.book.npcExists = func(int32) bool { return true }
	store := &lastStore{fakeStore: storeOn(1, func(p *Player) { p.Char.Level, p.Char.Job = 199, character.Magician })}
	ts := startServer(t, store, mobMaps{1: dropMap(1), hallOfMagicians: dropMap(hallOfMagicians)}, game, nil)
	ts.enter(t, 20, 200)
	ts.change(t, 200, func(p *Player) { p.session.npcTalk().levelUp() })
	if on := ts.playerNPCsOn(0, hallOfMagicians); len(on) != 1 || on[0].Name != "Evan" || on[0].Job != 200 {
		t.Errorf("in the hall: %+v", on)
	}
}

func TestLastStatementsInDatabase(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, id := addThrowaway(t, db)
	t.Cleanup(func() {
		if _, err := db.sql.ExecContext(context.Background(), "DELETE FROM savedlocations WHERE characterid = ?", id); err != nil {
			t.Error(err)
		}
	})
	c := &progress{locations: map[string]savedLocation{"EVENT": {100, 2}}}
	if err := c.saveLocations(ctx, db.sql, id); err != nil {
		t.Fatal(err)
	}
	p := NewPlayer(character.New())
	p.Char.ID = id
	if err := db.loadLocations(ctx, p); err != nil || p.savedLocations["EVENT"] != (savedLocation{100, 2}) {
		t.Fatal(p.savedLocations, err)
	}

	// a throwaway player NPC on a map that there is not
	n := playerNPC{Name: "zznpc", Map: -77, World: 99, ScriptID: 1, Equips: map[int16]int32{-5: 1040002}}
	npc, err := db.CreatePlayerNPC(ctx, n)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, q := range []string{"DELETE FROM playernpcs_equip WHERE npcid = ?", "DELETE FROM playernpcs WHERE id = ?"} {
			if _, err := db.sql.ExecContext(context.Background(), q, npc); err != nil {
				t.Error(err)
			}
		}
		if _, err := db.sql.ExecContext(context.Background(), "DELETE FROM playernpcs_field WHERE map = -77 AND world = 99"); err != nil {
			t.Error(err)
		}
	})
	n.ID, n.X = npc, 5
	if err := db.MovePlayerNPC(ctx, n); err != nil {
		t.Fatal(err)
	}
	all, err := db.PlayerNPCs(ctx)
	if err != nil || !slices.ContainsFunc(all, func(o playerNPC) bool { return o.ID == npc && o.X == 5 && o.Equips[-5] == 1040002 }) {
		t.Fatal("not read back", err)
	}
	for _, exists := range []bool{false, true} {
		if err := db.SetPlayerNPCArea(ctx, false, exists, 2, 99, -77); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.PlayerNPCAreas(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Droppers(ctx, 2280000); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ReactorSkillBooks(ctx); err != nil {
		t.Fatal(err)
	}
}

// What a script asks of another player goes to that player's goroutine.
func TestLiveLastMethodsOfAnother(t *testing.T) {
	t.Parallel()
	game := lastGame(t, nil)
	game.book.npcExists = func(int32) bool { return true }
	store := &lastStore{fakeStore: storeOn(1, nil)}
	ts := startServer(t, store, mobMaps{1: dropMap(1), knightsChamber: dropMap(knightsChamber)}, game, nil)
	ts.enter(t, 20, 200)
	changes := 0
	other := remoteTalk{func(changing bool, f func(*npcTalk)) {
		if changing {
			changes++
		}
		ts.change(t, 200, func(p *Player) {
			nt := p.session.npcTalk()
			nt.reacting = true
			defer func() { nt.reacting = false }()
			f(nt)
		})
	}}
	if !other.CanHoldAllAfterRemoving(nil, nil) || !other.HasItemEffect(2000000) || !other.ApplyItemEffect(2000000) {
		t.Error("items")
	}
	other.RecordQuest(7662)
	text := "x"
	other.SetQuestCustomData(7662, &text)
	if got := other.QuestCustomData(7662); got == nil || *got != "x" || other.QuestCustomData(7663) != nil {
		t.Error("custom data", got)
	}
	other.ApplySkillEffect(1001003, 1)
	other.ApplySkillEffect(1001003, 0) // no such level
	if other.PeekSavedLocation("EVENT") != -1 || other.GMEvent() != nil || other.HasLevel30Character() != true {
		t.Error("state")
	}
	other.RunMapScript("onUserEnter/none")
	if other.HasPlayerNPC(knightsChamber) || !other.SpawnPlayerNPC(knightsChamber) || !other.HasPlayerNPC(knightsChamber) {
		t.Error("no player NPC was made")
	}
	if n := other.PlayerNPC(playerNPCBase + 2100); n != nil {
		t.Error("found on another map", n)
	}
	if changes == 0 {
		t.Error("nothing counted as a change")
	}
}

func TestAdminShopPet(t *testing.T) {
	q := newQuester(t, nil)
	q.s.givePet(5000000, "Brown Kitty")
	if pet := q.p.PetData[77]; pet == nil || pet.Name != "Brown Kitty" || !q.p.unsaved {
		t.Errorf("pet %+v", q.p.PetData)
	}
}

func TestHallOfFame(t *testing.T) {
	for job, want := range map[character.Job]int32{
		character.Warrior: hallOfWarriors, character.Magician: hallOfMagicians, character.Bowman: hallOfBowmen,
		character.Thief: hallOfThieves, character.Pirate: nautilusTrainingRoom, character.DawnWarrior1: knightsChamber,
		character.Aran1: palaceOfTheMaster, character.Beginner: knightsChamber2,
	} {
		if got := hallOfFameMap(job); got != want {
			t.Errorf("job %d: map %d, want %d", job, got, want)
		}
	}
	// Java's blocks of script ids: by job on a hall's map, by continent elsewhere.
	for _, tt := range []struct {
		job   character.Job
		mapID int32
		want  int32
	}{
		{character.Warrior, hallOfWarriors, 10}, {character.Legend, knightsChamber, 24},
		{character.GM, knightsChamber, 25}, {character.Warrior, 104000000, 30},
	} {
		if got := hallOfFameBranch(tt.job, tt.mapID); got != tt.want {
			t.Errorf("job %d on %d: %d, want %d", tt.job, tt.mapID, got, tt.want)
		}
	}
	if overallJobRank(playerNPCBase+1003) != 4 || overallJobRank(playerNPCBase+3001) != 2 {
		t.Error("overall job ranks")
	}
}
