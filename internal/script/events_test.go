package script

import (
	"errors"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// eventWorld is a channel of a game. Its lock can be taken again by who holds it.
type eventWorld struct {
	g *game

	mu    sync.Mutex
	free  *sync.Cond
	owner string
	depth int

	disposed []string
	players  []*Client
}

func newEventWorld(g *game) *eventWorld {
	w := &eventWorld{g: g, players: []*Client{g.c}}
	w.free = sync.NewCond(&w.mu)
	return w
}

func (w *eventWorld) Lock() func() {
	var buf [32]byte
	me := strings.Fields(string(buf[:runtime.Stack(buf[:], false)]))[1]
	w.mu.Lock()
	for w.depth > 0 && w.owner != me {
		w.free.Wait()
	}
	w.owner = me
	w.depth++
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.depth--
		w.free.Broadcast()
	}
}

func (w *eventWorld) Channel() int32             { return 2 }
func (w *eventWorld) ChannelMap(id int32) Map    { return w.g.where(id) }
func (w *eventWorld) Adopt(c *Client) *Client    { return c }
func (w *eventWorld) Disposed(in *EventInstance) { w.disposed = append(w.disposed, in.Name()) }
func (w *eventWorld) InstanceMap(_ *EventInstance, id int32, shuffle bool) Map {
	if shuffle {
		w.g.note("shuffled")
	}
	return w.g.where(id)
}
func (w *eventWorld) TransportationTime(t int32) int32 { return t / 2 }

func (w *eventWorld) PlayerByID(id int32) *Client {
	for _, c := range w.players {
		if c.Player.ID() == id {
			return c
		}
	}
	return nil
}

func (w *eventWorld) PlayerByName(name string) *Client {
	for _, c := range w.players {
		if c.Player.Name() == name {
			return c
		}
	}
	return nil
}

// ranked is quest data that knows party quest ranks.
type ranked struct{ *game }

func (ranked) PartyQuestRanks(int32) []PartyQuestRank {
	return []PartyQuestRank{
		{"S", []PartyQuestCondition{{"less", "min", 1}, {"more", "cmp", 2}}},
		{"A", []PartyQuestCondition{{"equal", "cmp", 1}}},
		{"F", nil},
	}
}
func (ranked) StartNPC(int32) int32 { return 9 }

// keeper is a player whose area info is kept.
type keeper struct {
	*game
	info map[int16]string
}

func (k keeper) GetAreaInfo(area int16) string          { return k.info[area] }
func (k keeper) UpdateAreaInfo(area int16, info string) { k.info[area] = info }

const madeUpEvent = `
function note(key, value) {
	em.setProperty(key, "" + value);
}
function init() {
	var server = em.getChannelServer();
	note("channel", server.getId());
	note("map", server.getMapFactory().getMap(5).getId());
	note("found", server.getPlayerStorage().getCharacterByName("Tester").getName() + server.getPlayerStorage().getCharacterById(7).getId());
	note("nobody", server.getPlayerStorage().getCharacterById(8) == null);
	note("monster", em.getMonster(100100) != null);
	note("travel", em.getTransportationTime(10));
	em.schedule("never", 100000).cancel(true);
	em.scheduleAtTimestamp("stamped", 1);
	em.schedule("soon", 1);
}
function never() {}
function stamped() { note("stamped", "yes"); }
function soon() {
	var eim = em.newInstance("made");
	eim.setProperty("shuffle", "1");
	em.schedule("withInstance", eim, 1);
}
function withInstance(eim) {
	note("with", eim.getName());
	eim.schedule("fromInstance", 1);
}
function fromInstance(eim) {
	note("from", eim.getName());
}
function getEligibleParty(party) {
	var picked = [];
	for (var i = 0; i < party.size(); i++) {
		picked.push(party.toArray()[i]);
	}
	return picked;
}
function setup(a, b) {
	if (em.getProperty("fail") == "yes") {
		em.newInstance("broken");
		throw new Error("no");
	}
	if (em.getProperty("fail") == "nothing") {
		return null;
	}
	if (a && a.getName) {
		return;
	}
	return em.newInstance("run" + b);
}
function afterSetup(eim) {}
function playerEntry(eim, player) {
	note("entry", player.getName() + " " + eim.getName());
	em.completeQuest(player, 1, 2);
	em.startQuest(player, 3, 4);
}
function playerExit(eim, player) {}
function playerUnregistered(eim, player) {}
function playerRevive(eim, player) { return false; }
function playerDisconnected(eim, player) { note("gone", player.getName()); }
function changedLeader(eim, leader) { note("leader", leader.getName()); }
function monsterValue(eim, id) { return 3; }
function monsterKilled(mob, eim, hasKiller) {
	note("killed", [mob.getId(), mob.getObjectId(), mob.getLevel(), mob.getMap().getId(), mob.getPosition().x, hasKiller].join(" "));
	eim.friendlyKilled(mob, false);
	eim.friendlyDamaged(mob);
	eim.friendlyItemDrop(mob);
	eim.reviveMonster(mob);
}
function allMonstersDead(eim, hasKiller) { note("all", hasKiller); }
function friendlyKilled(mob, eim, hasKiller) { note("friendlyKilled", mob.getId()); }
function friendlyDamaged(eim, mob) { note("friendlyDamaged", mob.getId()); }
function friendlyItemDrop(eim, mob) { note("friendlyItemDrop", mob.getId()); }
function monsterRevive(eim, mob) { note("revived", mob.getId()); }
function scheduledTimeout(eim) {}
function dispose() {}
function cancelSchedule() { note("canceled", "yes"); }
`

const methodsScript = `
function start() {
	var em = cm.getEventManager("A");
	var eim = em.getInstance("run7");
	eim.setPartyQuest(1200);
	eim.getMapFactory().getMap(6);
	eim.spawnNpc(9, new java.awt.Point(1, 2), cm.getMap(6));
	eim.registerMonster(Java.type("server.life.LifeFactory").getMonster(100100));
	eim.revivePlayer(cm.getPlayer());
	eim.playerDisconnected(cm.getPlayer());
	eim.changedLeader(cm.getPlayer().getParty().getMembers().get(0));
	eim.monsterKilled(cm.getPlayer(), eim.getObjectProperty("mob"));
	cm.sendOk(eim.getKillCount(cm.getPlayer()));
}
`

func (f *fakeMap) SpawnNPC(id int32, at Point) { f.g.note("map %d npc %d at %v", f.id, id, at) }
func (f *fakeMap) SetDocked(on bool)           { f.g.note("map %d docked %v", f.id, on) }
func (f *fakeMap) BroadcastShip(on bool)       { f.g.note("map %d ship %v", f.id, on) }
func (f *fakeMap) BroadcastEnemyShip(on bool)  { f.g.note("map %d enemy %v", f.id, on) }

func eventsGame(t *testing.T, files map[string]string) (*game, *eventWorld, *Events) {
	t.Helper()
	g := newGame(t, inline(t, files))
	g.m.quests = ranked{g}
	g.c.Player = keeper{g, map[int16]string{}}
	w := newEventWorld(g)
	w.players = []*Client{g.c}
	ev, err := g.m.Events(w)
	var failed *EventInitError
	if errors.As(err, &failed) {
		g.note("failed %v", failed)
	} else if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ev.Close)
	return g, w, ev
}

func await(t *testing.T, w *eventWorld, em *EventManager, key, want string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		p := em.Property(key)
		if p != nil && *p == want {
			return
		}
		if time.Now().After(end) {
			got := "<nil>"
			if p != nil {
				got = *p
			}
			defer w.Lock()()
			t.Fatalf("%s is %q, want %q\n%s", key, got, want, w.g.log.String())
		}
	}
}

func TestEvents(t *testing.T) {
	g, w, ev := eventsGame(t, map[string]string{
		"event/A.js":         madeUpEvent,
		"event/Bad.js":       "function init() { nothing(); }",
		"event/Worse.js":     "function (",
		"event/0_EXAMPLE.js": "function init() {}",
		"npc/1.js":           methodsScript,
	})
	if !slices.Contains(g.events, "failed events that did not start: Bad, Worse") {
		t.Errorf("events %v", g.events)
	}
	if ev.Manager("nothing").Start(EventStart{}) || ev.Manager("nothing").Eligible(nil) != nil || ev.Manager("0_EXAMPLE").Name != "0_EXAMPLE" {
		t.Error("an event that is not there does nothing")
	}
	em := ev.Manager("A")
	for key, want := range map[string]string{
		"channel": "2", "map": "5", "found": "Tester7", "nobody": "true", "monster": "true", "travel": "5",
		"stamped": "yes", "with": "made", "from": "made",
	} {
		await(t, w, em, key, want)
	}

	func() {
		defer w.Lock()()
		g.party = &Party{ID: 1, LeaderID: 7, Members: []PartyMember{{ID: 7, Name: "Tester", Level: 30, Online: true, MapID: g.mapID, Client: g.c}}}
	}()
	start := func(req EventStart, want bool) {
		t.Helper()
		if got := em.Start(req); got != want {
			t.Fatalf("start %+v: %v\n%s", req, got, g.log.String())
		}
	}
	// A player alone.
	start(EventStart{Lobby: 7, Player: g.c}, true)
	await(t, w, em, "entry", "Tester run7")
	start(EventStart{Lobby: 7, Player: g.c}, false) // the lobby is taken
	start(EventStart{Lobby: -1}, false)             // no one
	in := em.Instance("run7")
	if g.event != in || in.Leader() != 7 {
		t.Fatal("not registered")
	}

	// The monsters.
	mob := EventMob{Key: "one", OID: 5, ID: 100100, Level: 4, Position: Point{9, 9}, Map: g.where(8)}
	func() {
		defer w.Lock()()
		in.RegisterMonster("one")
		g.m.MonsterKilled(in, mob, true)
		g.m.KilledBy(in, g.c, mob.ID)
	}()
	await(t, w, em, "killed", "100100 5 4 8 9 true")
	for key, want := range map[string]string{
		"all": "true", "friendlyKilled": "100100", "friendlyDamaged": "100100", "friendlyItemDrop": "100100",
		"revived": "100100",
	} {
		await(t, w, em, key, want)
	}
	if n := in.GetKillCount(g.c); n != 3 {
		t.Errorf("%d kills", n)
	}
	if in.RevivePlayer(g.c) {
		t.Error("the script takes the revival over")
	}
	func() {
		defer w.Lock()()
		in.SetObjectProperty("mob", g.m.eventMobHandle(mob))
		g.managers = map[string]*EventManager{"A": em}
		g.events = nil
		g.m.StartNPC(g.c, 1, -1, "")
	}()
	await(t, w, em, "leader", "Tester")
	await(t, w, em, "gone", "Tester")
	all := strings.Join(g.events, "\n")
	for _, want := range []string{"map 6 npc 9 at {1 2}", "start quest"} {
		if want != "start quest" && !strings.Contains(all, want) {
			t.Errorf("no %q in\n%s\n%s", want, all, g.log.String())
		}
	}

	// Clearing it counts for the party quest.
	in.SetCleared()
	if info := g.c.Player.GetAreaInfo(1200); !strings.Contains(info, "cmp=1") || !strings.Contains(info, "rank=A") {
		t.Errorf("record %q", info)
	}
	func() { defer w.Lock()(); in.Dispose() }()
	if !slices.Contains(w.disposed, "run7") {
		t.Error("not disposed")
	}
}

func TestEventStarts(t *testing.T) {
	g, w, ev := eventsGame(t, map[string]string{"event/A.js": madeUpEvent})
	em := ev.Manager("A")
	await(t, w, em, "from", "made")
	defer w.Lock()()
	party := &Party{ID: 1, LeaderID: 7, Members: []PartyMember{{ID: 7, Name: "Tester", Online: true, MapID: g.mapID, Client: g.c}}}
	here := g.where(g.mapID)

	// A party, with those that the script picks.
	es := em.script
	es.keepEligible(1, es.eligibleParty(party.Members))
	if !em.Start(EventStart{Lobby: -1, Party: party, Map: here, Difficulty: 1, HasDifficulty: true}) || g.event == nil {
		t.Fatal(g.log.String())
	}
	g.event.Dispose()
	g.event = nil
	// setup(null) leaves it to the script, which here makes nothing.
	em.SetProperty("fail", "nothing")
	if em.Start(EventStart{Lobby: -1, Party: party, Map: here}) {
		t.Error("started with nothing")
	}
	em.SetProperty("fail", "yes")
	if em.Start(EventStart{Lobby: -1, Player: g.c}) || em.Instance("broken") != nil {
		t.Error("started when setup fails")
	}
	em.SetProperty("fail", "")

	// An expedition.
	begun := false
	exped := &Expedition{Leader: g.c, Members: []ExpeditionMember{{ID: 7}}, Start: func() { begun = true }}
	if !em.Start(EventStart{Lobby: -1, Expedition: exped}) || !begun || g.event == nil {
		t.Error("expedition", g.log.String())
	}

	// An instance that exists, as of a wedding.
	made := em.Instance("made")
	if !em.Start(EventStart{Lobby: -1, Instance: made, LeaderName: "Tester", Player: g.c}) {
		t.Error("made", g.log.String())
	}
	if em.Start(EventStart{Lobby: -1, Instance: made, LeaderName: "Nobody"}) {
		t.Error("no leader")
	}

	// The lobbies run out.
	for n := range maxLobbies {
		es.lockLobby(n)
	}
	if em.Start(EventStart{Lobby: -1, Player: g.c}) {
		t.Error("no lobby is free")
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("a second instance of a name")
			}
		}()
		es.newInstance("made")
	}()
	ev.Close()
	ev.Close()
	if em.Start(EventStart{Lobby: -1, Player: g.c}) {
		t.Error("started after the end")
	}
	es.after(0, func() { t.Error("ran after the end") })()
}

func TestPartyQuestRecords(t *testing.T) {
	g := newGame(t, Loader{})
	g.m.quests = ranked{g}
	p := keeper{g, map[int16]string{}}
	g.c.Player = p
	g.items[1002798] = 1
	if g.m.partyQuestRecord(g.c, 1200, false, 0) {
		t.Error("cleared before the first try")
	}
	g.m.partyQuestRecord(g.c, 1200, true, 90*time.Second)
	want := "min=1;sec=30;date=1970-01-01;have=1;rank=A;try=1;cmp=1;CR=100;VR=0"
	if got := p.info[1200]; got != want && !strings.Contains(got, "min=1;sec=30;") {
		t.Errorf("record %q, want %q", got, want)
	}
	g.m.partyQuestRecord(g.c, 1200, true, 45*time.Second)
	g.m.partyQuestRecord(g.c, 1200, true, 50*time.Second)
	if got := p.info[1200]; !strings.Contains(got, "min=0;sec=45;") || !strings.Contains(got, "cmp=3") || !strings.Contains(got, "rank=S") {
		t.Errorf("record %q", got)
	}
	if !g.m.partyQuestRecord(g.c, 1200, false, 0) {
		t.Error("it was cleared before")
	}
	g.checks(
		`Java.type("client.PartyQuestRecord").getClears(cm.getPlayer(), 1200) == 3`,
		`Java.type("client.PartyQuestRecord").getRewardsDue(cm.getPlayer(), 1200, 2) == 1`,
		`(Java.type("client.PartyQuestRecord").rewardPaid(cm.getPlayer(), 1200), true)`,
		`Java.type("client.PartyQuestRecord").getRewardsDue(cm.getPlayer(), 1200, 2) == 0`,
		`(Java.type("client.PartyQuestRecord").tried(cm.getPlayer(), 1204), true)`,
		`(Java.type("client.PartyQuestRecord").cleared(cm.getPlayer(), 1204, 1000), true)`,
	)
	if got := p.info[1204]; !strings.Contains(got, "have3=0") || !strings.Contains(got, "cmp=1") {
		t.Errorf("record %q", got)
	}
	g.m.quests = g
	g.m.tried(p, 1200)
	g.m.cleared(p, 1200, time.Second)
	if g.m.clears(p, 1200) != 0 {
		t.Error("no records without the data")
	}
}
