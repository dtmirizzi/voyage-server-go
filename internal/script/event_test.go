package script

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

func (g *game) EventInstance() *EventInstance             { return g.event }
func (g *game) SetEventInstance(in *EventInstance)        { g.event = in }
func (g *game) ExpRate() int32                            { return 10 }
func (g *game) MesoRate() int32                           { return 3 }
func (g *game) HasEmptySlot(character.InventoryType) bool { return !g.full }
func (g *game) Party() *Party                             { return g.party }

func (g *game) EventManager(name string) *EventManager {
	if g.managers == nil {
		g.managers = map[string]*EventManager{}
	}
	if g.managers[name] == nil {
		g.managers[name] = &EventManager{
			Name: name,
			Start: func(s EventStart) bool {
				who := "nobody"
				if s.Player != nil {
					who = s.Player.Player.Name()
				}
				if s.Party != nil {
					who = fmt.Sprintf("party %d on %d", s.Party.ID, s.Map.ID())
				}
				g.note("start %s lobby %d for %s, difficulty %d", name, s.Lobby, who, s.Difficulty)
				return true
			},
			Eligible: func(online []PartyMember) []PartyMember {
				return slices.DeleteFunc(online, func(p PartyMember) bool { return p.Level < 20 })
			},
		}
	}
	return g.managers[name]
}

// other is another player of the same game, called Friend, on some map. Its events are
// noted with its name.
type other struct {
	Player
	g     *game
	id    int32
	mapID int32
	event *EventInstance
}

func (o *other) ID() int32           { return o.id }
func (o *other) Name() string        { return "Friend" }
func (o *other) MapID() int32        { return o.mapID }
func (o *other) SendPacket(p []byte) { o.g.note("friend %x", p) }
func (o *other) ChangeMap(id int32)  { o.mapID = id; o.g.note("friend warp %d", id) }
func (o *other) ChangeMapToPortal(id, portal int32) {
	o.mapID = id
	o.g.note("friend warp %d %d", id, portal)
}
func (o *other) GainExp(n int32)                           { o.g.note("friend exp %d", n) }
func (o *other) GainMeso(n int32)                          { o.g.note("friend meso %d", n) }
func (o *other) EventInstance() *EventInstance             { return o.event }
func (o *other) SetEventInstance(in *EventInstance)        { o.event = in }
func (o *other) EventManager(name string) *EventManager    { return o.g.EventManager(name) }
func (o *other) ExpRate() int32                            { return 1 }
func (o *other) IsPartyLeader() bool                       { return false }
func (o *other) MesoRate() int32                           { return 1 }
func (o *other) HasEmptySlot(character.InventoryType) bool { return true }

// eventGame has a player who leads an event and a party, both with a friend who is on
// another map, and a third party member who is offline.
func eventGame(t *testing.T) (*game, *other) {
	g := newGame(t, Loader{})
	friend := &other{Player: g, g: g, id: 8, mapID: 5}
	c := &Client{Player: friend, Sink: friend}
	in := g.EventManager("Quest").NewInstance("Quest1", EventHooks{
		Map: func(id int32) Map { return g.where(id) },
		Invoke: func(function string, in *EventInstance, player *Client, _ ...any) {
			who := ""
			if player != nil {
				who = " " + player.Player.Name()
			}
			g.note("%s %s%s", in.Name(), function, who)
		},
	})
	in.Register(g.c)
	in.Register(c)
	in.Register(c) // no change
	in.SetLeader(g.ID())
	in.SetStageRewards([]int32{100, 200}, []int32{7})
	in.SetProperty("stage", "2")
	g.party = &Party{ID: 4, LeaderID: 7, Members: []PartyMember{
		{ID: 7, Name: "Tester", Level: 30, JobID: 232, MapID: g.mapID, Channel: 1, Online: true, Client: g.c},
		{ID: 8, Name: "Friend", Level: 10, MapID: 5, Channel: 1, Online: true, Client: c},
		{ID: 9, Name: "Away", Level: 99},
	}}
	return g, friend
}

func TestEventQueries(t *testing.T) {
	g, _ := eventGame(t)
	if want := []string{"Quest1 playerEntry Tester", "Quest1 playerEntry Friend"}; !slices.Equal(g.events, want) {
		t.Errorf("%q", g.events)
	}
	const eim = `cm.getEventInstance()`
	g.checks(
		eim+`.getName() === "Quest1"`,
		`cm.getPlayer().getEventInstance().getEm().getName() === "Quest"`,
		`cm.isEventLeader() && `+eim+`.isEventLeader(cm.getPlayer())`,
		`!`+eim+`.isEventLeader(`+eim+`.getPlayerById(8))`,
		eim+`.getPlayerById(9) === null`,
		eim+`.getPlayers().size() === 2 && `+eim+`.getPlayerCount() === 2`,
		eim+`.getPlayers().get(1).getName() === "Friend"`,
		eim+`.getLeader().getId() === 7`,
		`!`+eim+`.isEventTeamTogether()`,

		eim+`.getIntProperty("stage") === 2 && `+eim+`.getProperty("stage") === "2"`,
		eim+`.getProperty("nothing") === null`,
		`(function (e) { e.setProperty("a", 3); e.setIntProperty("b", 4); e.setProperty("c", "x");
			return e.getProperty("a") + e.getProperty("b") + e.getProperty("c"); })(`+eim+`) === "34x"`,
		`(function (e, p) { e.gridInsert(p, 5); return e.gridCheck(p) === 5 && e.gridSize() === 1; })(`+eim+`, cm.getPlayer())`,
		eim+`.gridCheck(`+eim+`.getPlayerById(8)) === -1`,
		`(function (e) { e.gridClear(); return e.gridSize(); })(`+eim+`) === 0`,

		// A map of the event, and not of the channel, has 404 too.
		eim+`.getMapInstance(404).getId() === 404 && cm.getMap(404).getId() === 404 && cm.getPlayer().getWarpMap(404) !== null`,
		`cm.getClient().getChannelServer().getMapFactory().getMap(404) === null`,
		eim+`.getClearStageBonus(1).get(0) === 100 && `+eim+`.getClearStageBonus(2).get(1) === 0`,
		`!`+eim+`.isEventCleared()`,

		`cm.getEventManager("Quest").getInstance("Quest1").getName() === "Quest1"`,
		`cm.getEventManager("Quest").getInstance("Quest2") === null`,
		`cm.getEventManager("Quest").getInstances().iterator().next().getName() === "Quest1"`,
		`cm.getClient().getChannelServer().getEventSM().getEventManager("Quest").getProperty("state") === null`,
		`(function (em) { em.setProperty("state", 1); return em.getProperty("state"); })(cm.getEventManager("Quest")) === "1"`,
		`cm.getEventManager("Quest").getEligibleParty(null).size() === 0`,
		`cm.getEventManager("Quest").getEligibleParty(cm.getParty()).size() === 1`, // the others are too weak or offline

		`cm.getParty().getMembers().size() === 3 && cm.getParty().getPartyMembersOnline().size() === 2`,
		`cm.getPlayer().getParty().getLeader().getJob().getJobNiche() === 2`,
		`cm.getParty().getMembers().get(1).getPlayer().getMapId() === 5`,
		`cm.getParty().getMembers().get(2).getPlayer() === null && !cm.getParty().getMembers().get(2).isOnline()`,
		`cm.getJob().getId() === 0 && cm.getPlayer().getExpRate() === 10`,
	)

	g.event, g.party = nil, nil
	g.checks(eim+` === null`, `!cm.isEventLeader()`, `cm.getParty() === null`, `cm.getMap(404) === null`)
}

func TestEventChanges(t *testing.T) {
	const here, eim = "map 104000000 ", "cm.getEventInstance()"
	effect := func(mode, path string) string { return "8a00" + mode + str(path) }
	clear := []string{here + effect("03", "quest/party/clear"), here + effect("04", "Party1/Clear")}
	for src, want := range map[string][]string{
		eim + `.showClearEffect()`:                   clear,
		eim + `.showClearEffect(false)`:              clear,
		eim + `.showClearEffect(true)`:               seq(clear, here+effect("02", "gate")),
		eim + `.showClearEffect(104000000)`:          clear,
		eim + `.showClearEffect(true, 104000000)`:    seq(clear, here+effect("02", "gate")),
		eim + `.showClearEffect(104000000, "g1", 3)`: seq(clear, here+effect("03", "g1")),
		eim + `.showWrongEffect()`:                   {here + effect("03", "quest/party/wrong_kor"), here + effect("04", "Party1/Failed")},

		eim + `.giveEventPlayersExp(5)`:                   {"exp 50", "friend exp 5"},
		eim + `.giveEventPlayersExp(5, 5)`:                {"friend exp 5"},
		eim + `.giveEventPlayersMeso(5)`:                  {"meso 15", "friend meso 5"},
		eim + `.giveEventPlayersExp(0)`:                   {},
		eim + `.giveEventPlayersStageReward(1)`:           {"exp 1000", "friend exp 100", "meso 21", "friend meso 7"},
		eim + `.giveEventPlayersStageReward(2)`:           {"exp 2000", "friend exp 200"},
		eim + `.giveEventPlayersStageReward(3)`:           {},
		eim + `.linkToNextStage(1, "kpq", 5)`:             {"exp 1000", "friend exp 100", "meso 21", "friend meso 7", "portal next00 runs kpq0"},
		eim + `.linkPortalToScript(3, "next00", "go", 5)`: {"portal next00 runs go"},

		eim + `.dropMessage(5, "a")`:                         {notice("05", "a"), "friend " + notice("05", "a")},
		eim + `.warpEventTeam(1)`:                            {"warp 1", "friend warp 1"},
		eim + `.warpEventTeam(5, 1)`:                         {"friend warp 1"},
		eim + `.warpEventTeamToMapSpawnPoint(1, 2)`:          {"warp 1 2", "friend warp 1 2"},
		eim + `.warpEventTeamToMapSpawnPoint(104000000,1,2)`: {"warp 1 2"},

		eim + `.clearPQ()`:                                                        {"Quest1 clearPQ"},
		eim + `.removePlayer(cm.getPlayer())`:                                     {"Quest1 playerExit Tester"},
		eim + `.unregisterPlayer(cm.getPlayer())`:                                 {"Quest1 playerUnregistered Tester"},
		eim + `.registerPlayer(cm.getPlayer())`:                                   {}, // is in it
		`cm.getEventManager("E").startInstance(cm.getPlayer())`:                   {"start E lobby -1 for Tester, difficulty 1"},
		`cm.getEventManager("E").startInstance(2, cm.getPlayer())`:                {"start E lobby 2 for Tester, difficulty 1"},
		`cm.getEventManager("E").startInstance(cm.getParty(), cm.getMap(), 3)`:    {"start E lobby -1 for party 4 on 104000000, difficulty 3"},
		`cm.getEventManager("E").startInstance(1, cm.getParty(), cm.getMap(), 3)`: {"start E lobby 1 for party 4 on 104000000, difficulty 3"},

		`cm.warpParty(1)`:               {"warp 1 0"}, // the friend is on another map
		`cm.warpParty(1, 2)`:            {"warp 1 2"},
		`cm.warpParty(1, 5, 104000000)`: {"warp 1 0", "friend warp 1 0"},
		`cm.warpParty(1, 2, 5, 6)`:      {"friend warp 1 2"},
		`cm.warpParty(5, "next00")`:     {"warp 5 6"},
		`cm.warpParty(5, "none")`:       {"warp 5 0"},
	} {
		t.Run(src, func(t *testing.T) {
			g, _ := eventGame(t)
			g.t, g.events = t, nil
			g.where(5).portals = []MapPortal{{ID: 6, Name: "next00", SetScript: func(s string) { g.note("portal next00 runs %s", s) }}}
			g.m.loader = inline(t, map[string]string{"npc/1.js": "function start() { " + src + "; }"})
			if !g.m.StartNPC(g.c, 1, -1, "") {
				t.Fatal(g.log.String())
			}
			g.expect(want...)
		})
	}
}

func TestEventRewards(t *testing.T) {
	g, _ := eventGame(t)
	give := func(level string) string {
		return `cm.getEventInstance().giveEventReward(cm.getPlayer()` + level + `)`
	}
	g.checks(give("")) // none are set
	g.event.SetRewards(1, []ItemStack{{2000000, 5}}, 40)
	g.event.SetRewards(2, nil, 60)
	g.full = true
	g.checks(`!`+give(""), give(", 2"))
	g.full = false
	g.events = nil
	if !g.event.giveReward(g.m, g.c, 1) {
		t.Error("no reward")
	}
	g.expect("add 2000000 x5 false -1", itemGain(2000000, 5), "exp 40")
	g.event.giveReward(g.m, g.c, 2)
	g.expect("exp 60")
}

func TestEventProperties(t *testing.T) {
	g, _ := eventGame(t)
	for _, value := range []string{"", "x", "1.5", "2147483648"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%q is a number", value)
				}
			}()
			if g.event.SetProperty("n", value); value == "" {
				g.event.IntProperty("not set")
			} else {
				g.event.IntProperty("n")
			}
		}()
	}
}

func TestEventTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, friend := eventGame(t)
		in := g.event
		g.events = nil
		clockOf := func(seconds int) string { return "9300" + "02" + le32(seconds) }
		in.StartTimer(60_500)
		g.expect(clockOf(60), "friend "+clockOf(60))
		time.Sleep(20 * time.Second)
		if left := in.TimeLeft(); left != 40_500 {
			t.Errorf("%d ms left", left)
		}
		in.StopTimer()
		g.expect("9a0000", "friend 9a0000")
		in.Schedule("later", 1000)
		time.Sleep(time.Hour)
		synctest.Wait()
		g.expect("Quest1 later")

		in.StartTimer(1000)
		time.Sleep(time.Hour)
		synctest.Wait()
		g.expect(clockOf(1), "friend "+clockOf(1), "9a0000", "friend 9a0000", "Quest1 scheduledTimeout")

		in.StartTimer(1000)
		in.Schedule("later", 1000)
		g.events = nil
		in.Dispose()
		in.Dispose()
		time.Sleep(time.Hour)
		synctest.Wait()
		g.expect("Quest1 dispose")
		if g.event != nil || friend.event != nil || len(in.Players()) != 0 || g.EventManager("Quest").Instance("Quest1") != nil {
			t.Error("the event is not over for everyone")
		}
		in.Register(g.c)
		if g.event != nil {
			t.Error("the event took a player after its end")
		}
	})
}

// A cleared event makes way for another of its name, and does not end that one.
func TestEventCleared(t *testing.T) {
	g, _ := eventGame(t)
	first := g.event
	first.SetCleared()
	em := g.EventManager("Quest")
	if !first.Cleared() || em.Instance("Quest1") != nil {
		t.Error("the event is still there")
	}
	second := em.NewInstance("Quest1", first.hooks)
	first.Dispose()
	if em.Instance("Quest1") != second {
		t.Error("the second event is gone")
	}
}

func TestNoEventHost(t *testing.T) {
	for _, src := range []string{`cm.getEventInstance()`, `cm.getEventManager("a")`, `cm.isEventLeader()`, `cm.getParty()`,
		`cm.warpParty(1)`, `cm.getPlayer().getEventInstance()`, `cm.getPlayer().getParty()`} {
		g := newGame(t, inline(t, map[string]string{"npc/1.js": "function start() { " + src + "; }"}))
		g.c.Player = struct{ Player }{g}
		if g.m.StartNPC(g.c, 1, -1, ""); !strings.Contains(g.log.String(), "not ported yet") {
			t.Errorf("%s: %s", src, g.log.String())
		}
	}
}
