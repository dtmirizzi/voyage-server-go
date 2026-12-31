package script

import (
	"testing"
)

// newest is a player with what the scripts of upstream's later release call.
type newest struct{ *rich }

func (n newest) AddHP(d int32)             { n.note("hp %d", d) }
func (n newest) CancelBuffStats(int64)     { n.note("cancelled") }
func (n newest) InMonsterCarnival() bool   { return n.full }
func (n newest) FestivalPoints() int32     { return 3 }
func (n newest) SetFestivalPoints(p int32) { n.note("points %d", p) }
func (n newest) FestivalSeconds() int32    { return 4 }
func (n newest) SetFestivalSeconds(s int32) {
	n.note("seconds %d", s)
}
func (n newest) SpawnMonsterAt(id, x, y int32)        { n.note("spawn %d %d %d", id, x, y) }
func (n newest) AttemptBossByName(int32, string) bool { return true }
func (n newest) BossAttempts(int32, string) int32     { return 2 }
func (n newest) BeautyVisit() BeautyVisit {
	if n.full {
		return visit{n}
	}
	return nil
}

func (n newest) CPQFields(cpq1 bool) string {
	if n.full {
		return ""
	}
	return "#L0#one#l"
}
func (n newest) CPQWaitingParty(_ bool, field int32) ([]PartyMember, bool) {
	return []PartyMember{{Name: "A", Level: 30, JobID: 100}}, field == 0
}
func (n newest) WhyNotCPQ(bool) string                { return "" }
func (n newest) WhyNotCPQField(bool, int32) string    { return "no" }
func (n newest) EnterCPQLobby(_ bool, f int32) string { n.note("enter %d", f); return "" }
func (n newest) ChallengeCPQ(_ bool, f int32) string  { n.note("challenge %d", f); return "" }
func (n newest) StartCPQ(*Client, bool)               { n.note("start") }
func (n newest) CancelCPQLobby()                      { n.note("cancel") }

type visit struct{ n newest }

func (v visit) HasUsual() bool       { return true }
func (v visit) TheUsual()            { v.n.note("usual") }
func (v visit) Says() string         { return "hi" }
func (v visit) Coupon() int32        { return 5 }
func (v visit) Coupons() []int32     { return []int32{5, 6} }
func (v visit) IsWearing(int32) bool { return true }
func (v visit) Offers(int32) []BeautyOffer {
	return []BeautyOffer{{IDs: []int32{35000, 35001}, Meso: 7, Coupon: 8}}
}
func (v visit) Give(from int32, o BeautyOffer, id int32) int32 {
	v.n.note("give %d %v %d", from, o.IDs, id)
	return 0
}

func TestUpstreamMethods(t *testing.T) {
	r := richGame(t)
	r.c.Player, r.m.BossLog = newest{r}, newest{r}
	const p = `cm.getPlayer()`
	r.checks(
		p+`.getBeautyVisit() === null && `+p+`.getMonsterCarnival() === null`,
		p+`.getFestivalPoints() === 3 && `+p+`.getFestivalSeconds() === 4`,
		`(`+p+`.addHP(5), `+p+`.setFestivalPoints(1), `+p+`.setFestivalSeconds(2), cm.spawnMonster(1, 2, 3), true)`,
		`(`+p+`.cancelBuffStats(Java.type('client.BuffStat').MORPH), true)`,
		`cm.isCPQFieldWaiting(true, 0) && !cm.isCPQFieldWaiting(true, 1)`,
		`cm.getCPQWaitingParty(true, 0).indexOf("A / Level 30") >= 0 && cm.getCPQWaitingParty(true, 1) === ""`,
		`cm.whyNotCPQ(true) === null && cm.whyNotCPQField(true, 0) === "no"`,
		`(cm.enterCPQLobby(true, 1), cm.challengeCPQ(true, 2), cm.cancelCPQLobby(), true)`,
		`Java.type('server.partyquest.Pyramid').PASSED_INFO === 9708 && Java.type('server.partyquest.Pyramid').KILLS_INFO === 7760`,
		`Java.type('server.expeditions.ExpeditionBossLog').attemptBoss(1, "ZAKUM") && Java.type('server.expeditions.ExpeditionBossLog').countAttempts(1, "ZAKUM") === 2`,
		`Java.type('java.time.LocalDate').now().length === 10`,
	)
	r.full = true
	r.checks(
		p+`.getMonsterCarnival() !== null`,
		`(function (v) { var o = v.offers(0).get(0); v.theUsual();
			return v.hasUsual() && v.says() === "hi" && v.coupon() === 5 && v.coupons().size() === 2 && v.isWearing(1)
				&& o.ids().get(1) === 35001 && o.meso() === 7 && o.coupon() === 8 && v.give(0, o, 35000) === 0; })(`+p+`.getBeautyVisit())`,
	)
}

// guilds is a world with guilds, and a player who is in one.
type guilds struct {
	*eventWorld
	queued map[int32]bool
	places []int32
}

func (g *guilds) QueueGuild(id int32) bool {
	waiting := g.queued[id]
	g.queued[id] = true
	return !waiting
}
func (g *guilds) UnqueueGuild(id int32) { delete(g.queued, id) }
func (g *guilds) GuildQuestChannel(id int32) int32 {
	if g.queued[id] {
		return 1
	}
	return 0
}
func (g *guilds) GuildQuestNotice(_, place int32) { g.places = append(g.places, place) }

type guildsman struct {
	*rich
	guild *int32
}

func (g guildsman) Guild() *Guild { return &Guild{ID: *g.guild} }

// EventManager.java's register of the guild quest.
func TestGuildQuestRegister(t *testing.T) {
	g, w, ev := eventsGame(t, map[string]string{"event/Q.js": `function init() {}
		function setup(level, lobby) { var eim = em.newInstance("Q" + lobby); eim.setIntProperty("canJoin", 1); return eim; }
		function afterSetup(eim) {}
		function playerEntry(eim, player) {}`})
	world := &guilds{eventWorld: w, queued: map[int32]bool{}}
	es := ev.Manager("Q").script
	es.ev.world = world
	guild := int32(7)
	g.c.Player = guildsman{&rich{game: g}, &guild}
	m := es.queueMethods()
	me := charRef{g.c}
	register := m["registerGuild"][0].(func(charRef) bool)
	count := m["getGuildQuestCount"][0].(func(int32) int32)
	place := m["getGuildQuestPlace"][0].(func(int32) int32)
	enter := m["canEnterGuildQuest"][0].(func(charRef) int32)
	start := m["startGuildQuest"][0].(func(charRef) bool)
	cancel := m["cancelGuild"][0].(func(int32) bool)

	if enter(me) != 0 || start(me) {
		t.Error("nobody's turn yet")
	}
	if !register(me) || register(me) {
		t.Fatal("registered once")
	}
	if count(7) != -1 || count(8) != 1 || place(7) != 0 || place(8) != -1 || enter(me) != 1 {
		t.Errorf("first: %d %d %d %d %d", count(7), count(8), place(7), place(8), enter(me))
	}
	guild = 8
	if !register(me) || place(8) != 1 || enter(me) != 0 {
		t.Error("the second waits")
	}
	if cancel(7) || !cancel(8) || cancel(8) {
		t.Error("only one in line can leave")
	}
	guild = 7
	if !start(me) {
		t.Fatal(g.log.String())
	}
	if enter(me) != 2 {
		t.Errorf("inside: %d", enter(me))
	}
	m["getGuildQuest"][0].(func() handle)()
	guild = 9
	register(me)
	m["endGuildTurn"][0].(func())()
	if place(7) != -1 {
		t.Error("its turn is over")
	}
	m["callNextGuild"][0].(func())()
	if place(9) != 0 {
		t.Error("the next one is called")
	}
	if len(world.places) == 0 {
		t.Error("nobody was told")
	}
}
