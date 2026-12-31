package channel

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// logged collects what is logged as an error or a warning.
type logged struct {
	mu   sync.Mutex
	text strings.Builder
}

func (l *logged) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(b)
}

func (l *logged) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

func (l *logged) logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(l, &slog.HandlerOptions{Level: slog.LevelWarn}))
}

// realEvents is a server with the Java server's scripts and game data.
func realEvents(t *testing.T, store Store) (*testServer, *logged) {
	t.Helper()
	assets, scripts := tutorquestData(t)
	logs := new(logged)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	loaded, err := OpenAssets(assets, quiet)
	if err != nil {
		t.Fatal(err)
	}
	game, err := WithNPCs(loaded, assets, scripts, logs.logger())
	if err != nil {
		t.Fatal(err)
	}
	return startServer(t, store, realMaps(t), game, func(srv *Server) { srv.log = logs.logger() }), logs
}

// started waits until the channel's events run.
func (ts *testServer) started(t *testing.T) *channelEvents {
	t.Helper()
	var ce *channelEvents
	for deadline := time.Now().Add(time.Minute); ce == nil; ce = ts.eventsOf(0, 1) {
		if time.Now().After(deadline) {
			t.Fatal("the events did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return ce
}

func TestEveryRealEventStarts(t *testing.T) {
	ts, logs := realEvents(t, newFakeStore())
	ce := ts.started(t)
	_, scripts := tutorquestData(t)
	files, err := filepath.Glob(filepath.Join(scripts, "event", "*.js"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 100 {
		t.Fatalf("only %d event scripts", len(files))
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".js")
		if name != "0_EXAMPLE" && ce.events.Manager(name).Name != name {
			t.Errorf("%s did not load", name)
		}
	}
	// What init schedules at once, such as the area bosses, has run by then.
	time.Sleep(time.Second)
	if text := logs.String(); text != "" {
		t.Errorf("errors and warnings:\n%s", text)
	}
}

func TestRealEventInstance(t *testing.T) {
	const entry, outside = 108010100, 105040305
	store := storeOn(outside, nil)
	ts, logs := realEvents(t, store)
	ce := ts.started(t)
	c, _ := ts.enter(t, 20, 200)
	c.send(request(opcodes.Recv_PLAYER_MAP_TRANSFER))
	player := ce.PlayerByID(200)
	if player == nil {
		t.Fatal("the player is not on the channel")
	}
	em := ce.events.Manager("3rdJob_bowman")
	if !em.Start(script.EventStart{Lobby: -1, Player: player}) {
		t.Fatalf("the event did not start:\n%s", logs.String())
	}
	in := player.Player.(script.EventHost).EventInstance()
	if in == nil || len(in.Players()) != 1 || !in.IsTimerStarted() {
		t.Fatalf("instance %v:\n%s", in, logs.String())
	}
	waitFor(t, func() bool { return player.Player.MapID() == entry })
	packets, _ := c.receiveAll(portalQuiet)
	for _, op := range []opcodes.SendOpcode{opcodes.Send_SET_FIELD, opcodes.Send_CLOCK} {
		if findPacket(packets, op) == nil {
			t.Errorf("no packet %v", op)
		}
	}
	// It is on the instance's own map.
	if where := player.Player.(script.MapHost).Map(); where.ID() != entry || len(where.Players()) != 1 {
		t.Errorf("map %d with %d players", where.ID(), len(where.Players()))
	}
	here := player.Player.(script.MapHost).Map()
	door := here.Portal("sp")
	if door == nil {
		t.Fatal("no portal")
	}
	door.SetState(false)
	door.SetScript("opened")
	got := onSession(t, ts, 200, func(s *session) string {
		d := mapData(s.player.Map)
		return s.srv.scripted(s.player.field(), d.PortalByName("sp")).Script + "," + d.PortalByName("sp").Script
	})
	if got != "opened," {
		t.Errorf("scripts %q: only this instance's portal has one", got)
	}
	if len(ce.ChannelMap(entry).Players()) != 0 {
		t.Error("the player is on the channel's map")
	}
	if p := em.Property("noEntry"); p == nil || *p != "true" {
		t.Errorf("noEntry %v", p)
	}
	// Leaving the game ends it.
	_ = c.conn.Close()
	waitFor(t, in.IsEventDisposed)
	waitFor(t, func() bool { p := em.Property("noEntry"); return p != nil && *p == "false" })
	if text := logs.String(); strings.Contains(text, "level=ERROR") {
		t.Error(text)
	}
}

// The events below are made up, to reach what the server does for them.

const testEvent = `
function note(key, value) {
	em.setProperty(key, "" + value);
}
function count(key) {
	var n = em.getProperty(key);
	note(key, n == null ? 1 : parseInt(n) + 1);
}
function init() {
	note("channel", em.getChannelServer().getId());
	note("travel", em.getTransportationTime(1000));
	var map = em.getChannelServer().getMapFactory().getMap(2);
	map.resetFully();
	map.allowSummonState(false);
	map.instanceMapForceRespawn();
	map.allowSummonState(true);
	map.instanceMapForceRespawn();
	map.instanceMapRespawn();
	note("monsters", map.countMonsters());
	map.killAllMonsters();
	note("killed", map.countMonsters());
	map.resetPQ(2);
	map.spawnAllMonstersFromMapSpawnList();
	map.killAllMonstersNotFriendly();
	map.toggleDrops();
	map.setMobGen(100100, false);
	map.shuffleReactors();
	map.resetReactors();
	map.setReactorState();
	map.clearDrops();
	map.broadcastShip(true);
	note("docked", map.getDocked());
	map.broadcastEnemyShip(false);
	map.setDocked(false);
	map.startMapEffect("go", 5120000);
	map.destroyNPC(1);
	note("back", map.getReturnMap().getId());
	note("portal", map.getPortal("sp"));
	em.schedule("later", 1);
}
function later() {
	note("later", "yes");
}
function setup(level, lobby) {
	return em.newInstance("one" + lobby);
}
function playerEntry(eim, player) {
	count("entry");
	var map = eim.getInstanceMap(2);
	map.resetPQ(1);
	eim.setExclusiveItems([4001007]); // taken from those who leave
	map.closeMapSpawnPoints();
	map.shuffleReactors(0, 1);
	player.changeMap(map);
	player.changeMap(map, map.getPortal("sp"));
	player.changeMap(map, map.getPortal(0));
	player.changeMap(map, 0);
	map.spawnMonsterOnGroundBelow(100100, 0, 50);
	map.spawnMonsterOnGroundBelow(100100, 0, 50);
	eim.startEventTimer(60000);
	note("there", map.getAllPlayers().size());
	note("name", player.getName() + " " + player.getLevel() + " " + player.isAlive() + " " + eim.getPlayerCount());
}
function afterSetup(eim) {
	count("after");
}
function changedMap(eim, player, mapid) {
	note("changed", mapid);
}
function afterChangedMap(eim, player, mapid) {
	note("arrived", mapid);
}
function monsterKilled(mob, eim, hasKiller) {
	note("died", mob.getId() + " " + mob.getObjectId() + " " + mob.getLevel() + " " + mob.getMap().getId() + " " + hasKiller);
}
function monsterValue(eim, id) {
	return 2;
}
function allMonstersDead(eim) {
	note("all", "dead");
}
function playerDead(eim, player) {
	note("dead", player.getName());
}
function playerRevive(eim, player) {
	count("revivals");
	if (em.getProperty("elsewhere") == "yes") {
		player.respawn(eim, 3);
		return false;
	}
	return true;
}
function playerDisconnected(eim, player) {
	note("gone", player.getName());
	eim.unregisterPlayer(player);
}
function playerUnregistered(eim, player) {}
function leftParty(eim, player) {
	note("left", player.getName());
}
function disbandParty(eim) {
	note("disbanded", "yes");
}
function changedLeader(eim, leader) {
	note("leader", leader.getName() + " " + leader.getId());
}
function friendlyKilled(mob, eim) {
	note("friend", "killed " + mob.getId());
}
function friendlyItemDrop(eim, mob) {
	note("friend", "dropped " + mob.getId());
}
function friendlyDamaged(eim, mob) {
	note("friend", "damaged " + mob.getId());
}
function monsterRevive(eim, mob) {
	note("revived", mob.getId());
}
function playerExit(eim, player) {}
function timedOut(eim) {
	note("timed", eim.getPlayers().size());
	eim.getPlayers().get(0).changeMap(3);
}
function scheduledTimeout(eim) {}
function cancelSchedule() {
	note("canceled", "yes");
}
function dispose() {}
`

// eventServer is a server with one made up event, and a map with a monster.
func eventServer(t *testing.T, change ...func(*Server)) (*testServer, *script.EventManager, *logged) {
	t.Helper()
	return eventServerOf(t, testEvent, change...)
}

func eventServerOf(t *testing.T, event string, change ...func(*Server)) (*testServer, *script.EventManager, *logged) {
	t.Helper()
	dir := writeScripts(t, map[string]string{"event/Test.js": event, "npc/none.js": ""})
	logs := new(logged)
	names, err := data.Parse([]byte(`{"100100": {"name": "Snail"}}`), "Mob.img")
	if err != nil {
		t.Fatal(err)
	}
	npcNames := func() *data.Node { return names }
	game := &NPCs{
		GameData: fakeData{},
		scripts:  script.NewManager(script.Loader{ScriptsDir: dir}, noQuestScripts{}, logs.logger()),
		names:    npcNames,
		mobs:     npcNames,
		book:     testBook(t),
	}
	maps := mobMaps{1: newMobMap(1), 2: newMobMap(2, snail(10, 0)), 3: newMobMap(3)}
	maps[2].m.ReturnMap = 1
	maps[2].m.Portals = []*gamemap.Portal{{ID: 0, Name: "sp"}}
	ts := startServer(t, storeOn(1, nil), maps, game, func(srv *Server) {
		srv.log = logs.logger()
		for _, c := range change {
			c(srv)
		}
	})
	ce := ts.started(t)
	return ts, ce.events.Manager("Test"), logs
}

func property(em *script.EventManager, key string) string {
	if p := em.Property(key); p != nil {
		return *p
	}
	return ""
}

func expectProperties(t *testing.T, em *script.EventManager, logs *logged, want map[string]string) {
	t.Helper()
	deadline := time.Now().Add(answerWait)
	for key, value := range want {
		for property(em, key) != value {
			if time.Now().After(deadline) {
				t.Errorf("%s is %q, want %q\n%s", key, property(em, key), value, logs.String())
				break
			}
			time.Sleep(time.Millisecond)
		}
	}
}

// onSession carries something out on a player's session, and waits for it.
func onSession[T any](t *testing.T, ts *testServer, id int32, do func(*session) T) T {
	t.Helper()
	ts.mu.Lock()
	m := ts.player(0, id)
	ts.mu.Unlock()
	if m == nil {
		t.Fatalf("character %d is not there", id)
	}
	ctx, cancel := context.WithTimeout(context.Background(), answerWait)
	defer cancel()
	got, err := ask(ctx, m.session, func(*Player) T { return do(m.session) })
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// startTestEvent starts the made up event with a player, from the player's own session
// as a conversation would, or from elsewhere.
func startTestEvent(t *testing.T, ts *testServer, em *script.EventManager, logs *logged, own bool) *script.EventInstance {
	t.Helper()
	ce := ts.eventsOf(0, 1)
	var ok bool
	if own {
		ok = onSession(t, ts, 200, func(s *session) bool {
			return em.Start(script.EventStart{Lobby: -1, Player: ce.Adopt(s.npcTalk().client)})
		})
	} else {
		ok = em.Start(script.EventStart{Lobby: -1, Player: ce.PlayerByName(ce.PlayerByID(200).Player.Name())})
	}
	if !ok {
		t.Fatalf("the event did not start:\n%s", logs.String())
	}
	in := onSession(t, ts, 200, (*session).eventInstance)
	if in == nil {
		t.Fatalf("no instance:\n%s", logs.String())
	}
	return in
}

func killOne(t *testing.T, ts *testServer) {
	t.Helper()
	rewards := onSession(t, ts, 200, func(s *session) []reward {
		s.srv.mu.Lock()
		defer s.srv.mu.Unlock()
		f := s.srv.fields[s.player.field()]
		return s.srv.killMobBy(f, f.mobs[0], s.player, 1, 0)
	})
	onSession(t, ts, 200, func(*session) bool {
		for _, r := range rewards {
			r.give()
		}
		return true
	})
}

func TestEventMaps(t *testing.T) {
	_, em, logs := eventServer(t)
	expectProperties(t, em, logs, map[string]string{
		"channel": "1", "travel": "1000", "monsters": "1", "killed": "0", "docked": "true",
		"back": "1", "later": "yes",
	})
	if text := logs.String(); text != "" {
		t.Error(text)
	}
}

func TestEventInstanceHooks(t *testing.T) {
	for _, own := range []bool{true, false} {
		ts, em, logs := eventServer(t)
		c, _ := ts.enter(t, 20, 200)
		in := startTestEvent(t, ts, em, logs, own)
		expectProperties(t, em, logs, map[string]string{
			"entry": "1", "after": "1", "changed": "2", "arrived": "2", "there": "1",
		})
		if !strings.Contains(property(em, "name"), " true 1") {
			t.Errorf("name %q", property(em, "name"))
		}
		onSession(t, ts, 200, func(s *session) bool { return s.player.instance != 0 })

		killOne(t, ts)
		expectProperties(t, em, logs, map[string]string{"all": ""})
		if !strings.Contains(property(em, "died"), "100100 ") || !strings.HasSuffix(property(em, "died"), " 2 2 true") {
			t.Errorf("died %q\n%s", property(em, "died"), logs.String())
		}
		killOne(t, ts)
		expectProperties(t, em, logs, map[string]string{"all": "dead"})
		if n := in.GetKillCount(ts.eventsOf(0, 1).PlayerByID(200)); n != 4 {
			t.Errorf("kill count %d, want 4", n)
		}

		// Death and revival: the event may let the player go to town, or not.
		die := func() {
			onSession(t, ts, 200, func(s *session) bool {
				s.applyDamageHPMP(-30000, 0)
				return true
			})
		}
		revive := func() int32 {
			return onSession(t, ts, 200, func(s *session) int32 {
				if err := s.respawn(); err != nil {
					t.Error(err)
				}
				return s.player.Map.ID()
			})
		}
		die()
		expectProperties(t, em, logs, map[string]string{"dead": nameOf(t, ts, 200)})
		if at := revive(); at != 1 {
			t.Errorf("revived on %d, want the town", at)
		}
		// A scheduled function changes a player from a timer.
		in.Schedule("timedOut", 1)
		expectProperties(t, em, logs, map[string]string{"timed": "1", "changed": "3"})
		waitFor(t, func() bool {
			return onSession(t, ts, 200, func(s *session) int32 { return s.player.Map.ID() }) == 3
		})

		// The second time the event sends the player elsewhere itself.
		onSession(t, ts, 200, func(s *session) bool { return s.changeMap(2, randomSpawnPoint) == nil })
		die()
		em.SetProperty("elsewhere", "yes")
		if at := revive(); at != 3 {
			t.Errorf("revived on %d, want 3", at)
		}

		_ = c.conn.Close()
		if len(in.Players()) != 0 {
			t.Error("still registered")
		}
		ts.stop()
		expectProperties(t, em, logs, map[string]string{"canceled": "yes"})
		if text := logs.String(); strings.Contains(text, "level=ERROR") {
			t.Error(text)
		}
	}
}

func nameOf(t *testing.T, ts *testServer, id int32) string {
	t.Helper()
	return onSession(t, ts, id, func(s *session) string { return s.player.Char.Name })
}

// A player of an event is whoever's goroutine asks about, and answers on its own.
func TestEventPlayer(t *testing.T) {
	ts, em, logs := eventServer(t)
	ts.enter(t, 20, 200)
	startTestEvent(t, ts, em, logs, false)
	ce := ts.eventsOf(0, 1)
	c := ce.PlayerByID(200)
	if ce.PlayerByID(999) != nil || ce.PlayerByName("nobody") != nil || ce.Adopt(nil) != nil || ce.Adopt(c) != c {
		t.Error("lookups")
	}
	p := c.Player
	e := p.(*eventPlayer)
	if p.ID() != 200 || p.Name() == "" || p.Level() == 0 || p.MapID() != 2 || p.PlayerCount(2) != 0 { // an instance's map is not the channel's
		t.Errorf("%d %q %d %d", p.ID(), p.Name(), p.Level(), p.MapID())
	}
	_, _, _, _ = p.Gender(), p.JobID(), p.IsPartyLeader(), p.QuestExpRate()
	p.GainMeso(5)
	if p.Meso() < 5 || p.QuestMesoRate() == 0 {
		t.Error("meso")
	}
	p.GainExp(1)
	p.GainFame(1)
	p.SetCS(false)
	p.SetNPCCooldown(testNow)
	p.FlushDelayedQuestUpdates()
	p.BlockPortal("x")
	p.UnblockPortal("x")
	p.UpdateAreaInfo(5, "a=1")
	if !p.ContainsAreaInfo(5, "a=1") || p.GetAreaInfo(5) != "a=1" {
		t.Error("area info")
	}
	_, _ = p.QuestStatus(1000), p.QuestProgress(1000, 1)
	p.BroadcastToMap(clockShown(1).Bytes())
	_ = p.MapContainsNPC(1)

	sheet := p.(script.Sheet)
	if sheet.HP() <= 0 || sheet.Str()+sheet.Dex()+sheet.Int() == 0 {
		t.Error("sheet")
	}
	_, _, _, _ = sheet.Face(), sheet.Hair(), sheet.GMLevel(), sheet.RemainingSP()
	host := p.(script.EventHost)
	if host.ExpRate() == 0 || host.MesoRate() == 0 || host.EventManager("Test") != em || host.EventManager("none").Start(script.EventStart{}) {
		t.Error("event host")
	}
	_ = host.HasEmptySlot(1)
	ch := p.(script.ChannelHost)
	ch.SetStoredVar(1, 7)
	if ch.World() != 0 || ch.Channel() != 1 || ch.StoredVar(1) != 7 {
		t.Error("channel host")
	}
	if p.(script.WorldRater).TransportationTime(10) != 10 {
		t.Error("travel")
	}
	_ = p.(script.Positioned).Position()
	where := p.(script.MapHost)
	if where.Map().ID() != 2 || where.WarpMap(3).ID() != 3 || where.WarpMap(12345) != nil {
		t.Error("maps")
	}
	c.Sink.SendPacket(clockShown(1).Bytes())
	p.ChangeMapToPortalName(3, "sp")
	if p.MapID() != 3 {
		t.Errorf("on %d", p.MapID())
	}
	ch.Disconnect()
	waitFor(t, func() bool { return ts.playerCount() == 0 })
	if p.Level() != 0 || p.ID() != 200 {
		t.Error("a player who left answers nothing but who it was")
	}
	e.do(func(*npcTalk) { t.Error("done for one who left") })
}

func TestLiveMapObjects(t *testing.T) {
	ts, _, _ := eventServer(t)
	ce := ts.eventsOf(0, 1)
	where := ce.ChannelMap(2).(*liveMap)
	if where.Name() != "" || where.Portal("none") != nil {
		t.Error("map")
	}
	where.SpawnNPC(100100, script.Point{X: 1, Y: 50})
	if n := len(where.Objects(script.NPCs)); n != 1 {
		t.Fatalf("%d NPCs", n)
	}
	where.DestroyNPC(100100)
	if n := len(where.Objects(script.NPCs)); n != 0 {
		t.Errorf("%d NPCs after destroying", n)
	}
	where.SpawnNPC(5, script.Point{}) // there is no such NPC
	where.SpawnMonster(100100, script.Point{X: 0, Y: 50})
	if m := where.Objects(script.Monsters); len(m) == 0 || m[0].Name != "Snail" {
		t.Errorf("monsters %v", m)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("spawned a monster that there is none of")
			}
		}()
		where.SpawnMonster(unknownMob, script.Point{})
	}()
	where.ForceReactor(1, 1)
	where.HitReactor(1, nil, 0)
	where.TakeItem(1)
	if len(where.GetReactorsByIDRange(0, 10)) != 0 || len(where.Areas()) != 0 || len(where.Objects(script.Items)) != 0 {
		t.Error("objects")
	}
	ts.enter(t, 20, 200)
	where.HitReactor(1, ce.PlayerByID(200), time.Millisecond)
	town, one := ce.ChannelMap(1), ce.ChannelMap(3)
	town.WarpEveryone(3)
	one.WarpEveryone(2)
	if n := len(where.Players()); n != 1 || len(one.Players()) != 0 || len(town.Players()) != 0 {
		t.Errorf("%d players", n)
	}
	if ce.ChannelMap(12345) != nil {
		t.Error("no such map")
	}
}

func TestEventLock(t *testing.T) {
	var l eventLock
	unlock := l.lock(nil)
	l.lock(nil)() // whoever has it can take it again
	got := make(chan struct{})
	go func() {
		defer close(got)
		l.lock(nil)()
	}()
	select {
	case <-got:
		t.Fatal("taken by two")
	case <-time.After(10 * time.Millisecond):
	}
	unlock()
	<-got
}

func TestEventServerWithoutEvents(t *testing.T) {
	ts := startServer(t, newFakeStore(), testMaps, fakeData{}, nil)
	ts.enter(t, 1, 1)
	if onSession(t, ts, 1, func(s *session) bool { return s.npcTalk().EventManager("x").Start(script.EventStart{}) }) {
		t.Error("an event started")
	}
	onSession(t, ts, 1, func(s *session) bool {
		s.npcTalk().SetStoredVar(1, 1)
		return s.npcTalk().StoredVar(1) != 0
	})
}

func TestEventDisconnect(t *testing.T) {
	ts, em, logs := eventServer(t)
	c, _ := ts.enter(t, 20, 200)
	in := startTestEvent(t, ts, em, logs, true)
	name := nameOf(t, ts, 200)
	_ = c.conn.Close()
	expectProperties(t, em, logs, map[string]string{"gone": name})
	waitFor(t, func() bool { return len(in.Players()) == 0 })
}

func TestEventParty(t *testing.T) {
	ts, em, logs := eventServer(t)
	ts.enter(t, 20, 200)
	in := startTestEvent(t, ts, em, logs, true)
	name := nameOf(t, ts, 200)
	leader := partyMember{id: 200, name: name, level: 10, channel: 1, online: true}
	onSession(t, ts, 200, func(s *session) bool {
		s.leaderPassedOn(leader) // the event has no leader yet
		in.SetLeader(200)
		s.leaderPassedOn(leader)
		s.eventPartyLeft(false)
		s.eventPartyLeft(true)
		return true
	})
	expectProperties(t, em, logs, map[string]string{"left": name, "disbanded": "yes", "leader": name + " 200"})
	// Going to another channel takes one out of the event, without a word.
	onSession(t, ts, 200, func(s *session) bool {
		s.eventLeft(true)
		s.eventPartyLeft(true) // no event any more
		s.eventLeft(true)
		return true
	})
	if len(in.Players()) != 0 || property(em, "gone") != "" {
		t.Errorf("%d players, gone %q", len(in.Players()), property(em, "gone"))
	}
}

// friendData has monsters that players protect.
type friendData struct{ fakeData }

func (d friendData) Mob(id int32) (MobInfo, bool) {
	m, ok := d.fakeData.Mob(id)
	switch id {
	case moonBunny:
		m.Friendly, m.DropPeriod = true, 200*time.Millisecond
	case watchHog:
		m.Friendly, m.DropPeriod = true, 20*time.Millisecond
		m.Revives = []int32{100100}
	}
	return m, ok
}

func TestEventFriends(t *testing.T) {
	ts, em, logs := eventServer(t, func(srv *Server) {
		srv.data.(*NPCs).GameData = friendData{}
		srv.now = time.Now // the Moon Bunny's drops are timed by the clock
	})
	ts.enter(t, 20, 200)
	in := startTestEvent(t, ts, em, logs, true)
	where := in.Map(2).(*liveMap)
	where.KillAllMonsters()
	for _, id := range []int32{moonBunny, watchHog} {
		where.SpawnMonster(id, script.Point{X: 0, Y: 50})
		expectProperties(t, em, logs, map[string]string{"friend": "dropped " + strconv.Itoa(int(id))})
		em.SetProperty("friend", "")
		if id == watchHog {
			killOne(t, ts)
		} else {
			where.KillAllMonsters()
		}
		expectProperties(t, em, logs, map[string]string{"friend": "killed " + strconv.Itoa(int(id))})
	}
	// The dead Watch Hog makes way for another monster.
	expectProperties(t, em, logs, map[string]string{"revived": "100100"})
}

// The reactors and drops of a real map of a party quest.
func TestLiveMapReactors(t *testing.T) {
	const moonMap = 910010000
	ts, logs := realEvents(t, storeOn(moonMap, nil))
	ce := ts.started(t)
	c, _ := ts.enter(t, 20, 200)
	c.send(request(opcodes.Recv_PLAYER_MAP_TRANSFER))
	where := ce.ChannelMap(moonMap).(*liveMap)
	reactors := where.Objects(script.Reactors)
	if len(reactors) == 0 {
		t.Fatal("no reactors")
	}
	oid := reactors[0].OID
	state := func() int8 {
		for _, r := range where.Objects(script.Reactors) {
			if r.OID == oid {
				return r.State
			}
		}
		return -100
	}
	where.ForceReactor(oid, 1)
	if state() != 1 {
		t.Errorf("state %d", state())
	}
	where.ResetReactors()
	if state() != 0 {
		t.Errorf("state %d after a reset", state())
	}
	where.ShuffleReactors()
	where.HitReactor(oid, ce.PlayerByID(200), time.Millisecond)
	waitFor(t, func() bool { return state() != 0 })
	where.ResetReactors()
	if len(where.GetReactorsByIDRange(reactors[0].ID, reactors[0].ID)) == 0 {
		t.Error("no reactor of its own id")
	}
	onSession(t, ts, 200, func(s *session) bool {
		s.throw(newDrop(nil, 10, 200, s.srv.now()), false)
		s.throw(newDrop(nil, 10, 200, s.srv.now()), false)
		return true
	})
	items := where.Objects(script.Items)
	if len(items) != 2 {
		t.Fatalf("%d drops", len(items))
	}
	where.TakeItem(items[0].OID)
	where.ClearDrops()
	if n := len(where.Objects(script.Items)); n != 0 {
		t.Errorf("%d drops left", n)
	}
	where.StartMapEffect("go", 5120000, 1)
	if text := logs.String(); strings.Contains(text, "level=ERROR") {
		t.Error(text)
	}
}

func TestMiniDungeon(t *testing.T) {
	const base, first = 100020000, 100020100
	maps := mobMaps{base: newMobMap(base), first: newMobMap(first), first + 1: newMobMap(first + 1)}
	maps[first].m.TimeLimit, maps[first+1].m.TimeLimit = 1800, 1
	ts := startServer(t, storeOn(base, nil), maps, fakeData{}, nil)
	c, _ := ts.enter(t, 20, 200)
	start := func(mapID int32) bool {
		return onSession(t, ts, 200, func(s *session) bool { return s.npcTalk().StartDungeonInstance(mapID) })
	}
	move := func(mapID int32) {
		onSession(t, ts, 200, func(s *session) bool { return s.changeMap(mapID, randomSpawnPoint) == nil })
	}
	on := func() int32 {
		return onSession(t, ts, 200, func(s *session) int32 { return s.player.Map.ID() })
	}
	if start(base) || start(first+31) || start(first+2) {
		t.Error("took a map that is no mini-dungeon, or is not there")
	}
	if !start(first) || start(first) {
		t.Fatal("a mini-dungeon is taken once")
	}
	c.receiveAll(quietPeriod)
	move(first)
	got, _ := c.receiveAll(quietPeriod)
	if findPacket(got, opcodes.Send_CLOCK) == nil {
		t.Error("no clock")
	}
	move(base) // the last one out gives it up
	got, _ = c.receiveAll(quietPeriod)
	if findPacket(got, opcodes.Send_STOP_CLOCK) == nil || !start(first) {
		t.Error("not given up")
	}
	// When its time is over, those in it are sent back.
	if !start(first + 1) {
		t.Fatal("not taken")
	}
	move(first + 1)
	waitFor(t, func() bool { return on() == base })
	// Passing the leadership to someone outside closes it, too.
	move(first)
	onSession(t, ts, 200, func(s *session) bool {
		s.leaderPassedOn(partyMember{id: 201, mapID: base})
		return true
	})
	waitFor(t, func() bool { return on() == base })
}
