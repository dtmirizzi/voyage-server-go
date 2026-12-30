package channel

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Party exp, party loot, rates, what thieves do with mesos, death items and level-up
// notices, on a live server. The numbers are what server/life/Monster.java,
// server/maps/MapleMap.java and client/Character.java make of them.

// expData has a monster of level 30 with 1000 HP and exp, and the thieves' skills.
type expData struct {
	fakeData
	boss bool
}

func (d expData) Mob(int32) (MobInfo, bool) {
	return MobInfo{Level: 30, HP: 1000, MP: 100, Exp: 1000, Boss: d.boss, DeathTime: time.Second}, true
}

func (d expData) SkillEffect(id, level int32) (SkillEffect, bool) {
	switch id {
	case skillPickpocket, skillSteal, skillMesoExplosion:
		return SkillEffect{Damage: 100, MobCount: 6, FixDamage: -1}, level > 0 && level <= 20
	}
	return d.fakeData.SkillEffect(id, level)
}

func (expData) Spell(id, level int32) (spell, bool) {
	return spell{prop: 1}, level > 0
}

const huntQuest = 7000

type expGame struct {
	*testServer
	store          *shopStore
	ahead          *atomic.Int64
	evan, spouse   *testClient
	evanID, mateID int32
}

// newExpGame has Evan (200) and Spouse (210), both of level 30, by a monster at 10.
func newExpGame(t *testing.T, drops []MobDrop, d expData, change func(*Player)) *expGame {
	t.Helper()
	game := bagGame(t, new(int32))
	game.GameData = d
	_, _ = game.book.quests.get(huntQuest, func() (*questDef, error) {
		def := &questDef{id: huntQuest, mobCounts: map[int32]int{100100: 10}}
		def.requirements[atEnd] = []questRequirement{{6, func(*npcTalk, int32) bool { return false }}} // not yet
		return def, nil
	})
	game.mobs = func() *data.Node { return nil }
	store := &shopStore{fakeStore: storeOn(1, func(p *Player) {
		p.Char.Level, p.Char.Exp, p.Char.Meso = 30, 0, 1000
		p.Char.HP, p.Char.MaxHP, p.Char.MP, p.Char.MaxMP = 500, 1000, 500, 1000
		q := &Quest{ID: huntQuest, Status: questStarted}
		q.SetProgress(100100, "000")
		p.Quests = []*Quest{q}
		if change != nil {
			change(p)
		}
	}), drops: drops}
	ahead := new(atomic.Int64)
	g := &expGame{store: store, ahead: ahead, evanID: 200, mateID: 210}
	first := dropMap(1, snail(10, 0), snail(20, 0))
	first.m.ReturnMap = 2
	g.testServer = startServer(t, store, mobMaps{1: first, 2: dropMap(2)}, game,
		func(srv *Server) {
			srv.now = func() time.Time { return testNow.Add(time.Duration(ahead.Load())) }
		})
	g.evan, _ = g.enter(t, 20, 200)
	g.spouse, _ = g.enter(t, 21, 210)
	g.quiet()
	return g
}

func (g *expGame) quiet() {
	g.evan.receiveAll(quietPeriod)
	g.spouse.receiveAll(quietPeriod)
}

func (g *expGame) party(t *testing.T) {
	t.Helper()
	partyOf(&socialServer{testServer: g.testServer}, 200, 210)
	g.srv().partyDoorsChanged(0, []int32{200, 210}, 0, false)
	g.quiet()
}

func (g *expGame) srv() *Server { return g.Server }

func (g *expGame) kill(oid int32) {
	g.evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{oid, []int32{1000}}))
}

func (g *expGame) exp(t *testing.T, id int32) (exp int32) {
	t.Helper()
	g.change(t, id, func(p *Player) { exp = p.Char.Exp })
	return exp
}

// expShown is SHOW_STATUS_INFO of exp, as tools/PacketCreator.java getShowExpGain has it.
func expShown(white bool, gain, party int32) string {
	w := "00"
	if white {
		w = "01"
	}
	return "270003" + w + le32(gain) + "00" + "00000000" + "00" + "00" + "00000000" + "00" + le32(party) + strings.Repeat("00", 12)
}

func heard(c *testClient) []string {
	got, _ := c.receiveAll(quietPeriod)
	return hexes(got)
}

func wantAmong(t *testing.T, who string, got []string, want string) {
	t.Helper()
	for _, g := range got {
		if g == want {
			return
		}
	}
	t.Errorf("%s: no %s among %v", who, want, got)
}

func noneWith(t *testing.T, who string, got []string, prefix string) {
	t.Helper()
	for _, g := range got {
		if strings.HasPrefix(g, prefix) {
			t.Errorf("%s: %s", who, g)
		}
	}
}

func (g *expGame) progress(t *testing.T, id int32) (progress string) {
	t.Helper()
	g.change(t, id, func(p *Player) { progress = p.quest(huntQuest).ProgressData() })
	return progress
}

func TestPartySharesExp(t *testing.T) {
	g := newExpGame(t, nil, expData{}, nil)
	g.party(t)
	g.kill(firstMob)
	// 0.8 * 30 / 60 of 1000, and 0.2 for the most damage; 5% more for each of the two.
	wantAmong(t, "who hit", heard(g.evan), expShown(true, 600, 60))
	wantAmong(t, "who did not", heard(g.spouse), expShown(false, 400, 40))
	if a, b := g.exp(t, 200), g.exp(t, 210); a != 660 || b != 440 {
		t.Errorf("exp %d and %d", a, b)
	}
	// Both have killed it for their quests.
	if a, b := g.progress(t, 200), g.progress(t, 210); a != "001" || b != "001" {
		t.Errorf("progress %s and %s", a, b)
	}
}

func TestPartyExpBuffsAndCurse(t *testing.T) {
	g := newExpGame(t, nil, expData{}, nil)
	g.party(t)
	g.change(t, 200, func(p *Player) {
		p.session.addBuff(2311003, time.Minute, []statup{{buffHolySymbol, 50}})
		p.session.addBuff(-2022450, time.Minute, []statup{{buffExpIncrease, 7}})
	})
	g.quiet()
	g.kill(firstMob)
	wantAmong(t, "with Holy Symbol and a party", heard(g.evan), expShown(true, 907, 90))

	g.change(t, 200, func(p *Player) {
		p.session.cancelBuffs(func(*buff) bool { return true })
		p.session.addBuff(2311003, time.Minute, []statup{{buffHolySymbol, 50}})
	})
	g.change(t, 210, func(p *Player) {
		if err := p.session.changeMap(2, func(*gamemap.Map) *gamemap.Portal { return nil }); err != nil {
			t.Error(err)
		}
	})
	g.quiet()
	g.kill(firstMob + 1)
	// Alone on the map there is no bonus, and Holy Symbol gives a fifth.
	wantAmong(t, "alone with Holy Symbol", heard(g.evan), expShown(true, 1100, 0))
}

func TestUnderleveledGetsNothing(t *testing.T) {
	g := newExpGame(t, nil, expData{}, func(p *Player) {
		if p.Char.ID == 210 {
			p.Char.Level = 20
		}
	})
	g.party(t)
	g.kill(firstMob)
	wantAmong(t, "who hit", heard(g.evan), expShown(true, 1000, 0))
	got := heard(g.spouse)
	noneWith(t, "too low", got, "270003")
	shows(t, "warned", got, pkt(opcodes.Send_PLAYER_HINT, mapleString("You have gained #rno experience#k from defeating #e#bMISSINGNO#k#n (lv. #b30#k)! Take note you must have around the same level as the mob to start earning EXP from it.")[:8]))
	if exp := g.exp(t, 210); exp != 0 {
		t.Errorf("exp %d", exp)
	}
	if p := g.progress(t, 210); p != "000" {
		t.Errorf("progress %s", p)
	}
	// Not again within the minute.
	g.kill(firstMob + 1)
	noneWith(t, "too soon", heard(g.spouse), pkt(opcodes.Send_PLAYER_HINT))
}

func TestWorldRatesAndMesoUp(t *testing.T) {
	g := newExpGame(t, []MobDrop{{0, 999999, 10, 10, 0}}, expData{}, nil)
	g.change(t, 200, func(p *Player) {
		w := p.session.ch.World()
		r := w.Rates()
		r.Exp, r.Meso = 2, 3
		w.SetRates(r)
		p.session.addBuff(4111001, time.Minute, []statup{{buffMesoup, 150}})
	})
	g.quiet()
	g.kill(firstMob)
	wantAmong(t, "twice the exp", heard(g.evan), expShown(true, 2000, 0))
	g.fieldOf(t, 1, func(f *field) {
		if len(f.drops) != 1 || f.drops[0].id != 45 { // 10 * 150% * 3
			t.Errorf("drops %v", f.drops)
		}
	})
}

func TestDropRates(t *testing.T) {
	// A chance that the game's luck of 999998 does not meet, but twice it does.
	for _, c := range []struct {
		boss           bool
		drop, bossRate int
		fallen         int
	}{{false, 1, 1, 0}, {false, 2, 1, 1}, {true, 2, 1, 0}, {true, 1, 2, 1}} {
		t.Run(fmt.Sprint(c), func(t *testing.T) {
			g := newExpGame(t, []MobDrop{{4000000, 600000, 1, 1, 0}}, expData{boss: c.boss}, nil)
			g.srv().data.(*NPCs).random = func(n int32) int32 { return n - 1 }
			g.change(t, 200, func(p *Player) {
				w := p.session.ch.World()
				r := w.Rates()
				r.Drop, r.BossDrop = c.drop, c.bossRate
				w.SetRates(r)
			})
			g.kill(firstMob)
			g.quiet()
			g.fieldOf(t, 1, func(f *field) {
				if len(f.drops) != c.fallen {
					t.Errorf("%d drops", len(f.drops))
				}
			})
		})
	}
}

func TestPartyLootAndMesoSplit(t *testing.T) {
	g := newExpGame(t, []MobDrop{{0, 999999, 101, 101, 0}, {4000000, 999999, 1, 1, 0}}, expData{}, nil)
	g.party(t)
	party := g.srv().partyOf(200)
	g.kill(firstMob)
	var mesos, item int32
	g.quiet()
	g.fieldOf(t, 1, func(f *field) {
		for _, d := range f.drops {
			if d.kind != dropParty || d.party != party || d.owner != 200 {
				t.Errorf("drop %+v", d)
			}
			if d.item == nil {
				mesos = d.oid
			} else {
				item = d.oid
			}
		}
	})
	g.ahead.Add(int64(time.Second))
	// The other of the party may take them at once, and half the mesos are Evan's.
	g.spouse.send(pickup(mesos))
	g.quiet()
	for _, id := range []int32{200, 210} {
		g.change(t, id, func(p *Player) {
			if p.Char.Meso != 1050 {
				t.Errorf("%d: %d mesos", p.Char.ID, p.Char.Meso)
			}
		})
	}
	g.spouse.send(pickup(item))
	wantAmong(t, "the item", heard(g.spouse), looted(4000000, 1))
}

func TestDropsFollowTheParty(t *testing.T) {
	g := newExpGame(t, []MobDrop{{4000000, 999999, 1, 1, 0}}, expData{}, nil)
	g.kill(firstMob)
	g.quiet()
	var oid int32
	var x, y int
	g.fieldOf(t, 1, func(f *field) {
		d := f.drops[0]
		oid, x, y = d.oid, int(d.at.X), int(d.at.Y)
	})
	// update is tools/PacketCreator.java updateMapItemObject, owner 0 for one's own.
	update := func(owner int32, kind string) string {
		return "0c01" + "02" + le32(oid) + "00" + le32(4000000) + le32(owner) + kind + le16(x) + le16(y) + le32(owner) +
			"008005bb46e61702" + "01"
	}
	silent := "0d01" + "01" + le32(oid)

	partyOf(&socialServer{testServer: g.testServer}, 200, 210)
	g.srv().partyDoorsChanged(0, []int32{200, 210}, 0, false)
	for who, c := range map[string]*testClient{"owner": g.evan, "member": g.spouse} {
		got := heard(c)
		wantAmong(t, who+" gone", got, silent)
		wantAmong(t, who+" back", got, update(0, "00"))
	}

	// The party is disbanded: its drops are no longer the party's.
	leave := request(opcodes.Recv_PARTY_OPERATION)
	leave.WriteByteInt(2)
	g.evan.send(leave) // its leader: the party is gone
	g.quiet()
	g.fieldOf(t, 1, func(f *field) {
		if f.drops[0].party != 0 {
			t.Errorf("party %d", f.drops[0].party)
		}
	})
}

func TestPickpocketStealAndMesoExplosion(t *testing.T) {
	g := newExpGame(t, []MobDrop{{4000000, 5, 1, 1, 0}}, expData{}, func(p *Player) {
		for _, id := range []int32{skillPickpocket, skillSteal, skillMesoExplosion} {
			p.Char.Skills.Change(id, character.Skill{Level: 20, Expiration: -1})
		}
	})
	g.change(t, 200, func(p *Player) {
		p.session.addBuff(skillPickpocket, time.Minute, []statup{{buffPickpocket, 100}})
	})
	g.quiet()
	// (100 + MaxInt) + MaxInt is 98 in Java's ints: 98 / 20000 * 100, at least 1. A miss
	// gives the most.
	g.evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob, []int32{100, 0}}))
	g.quiet()
	var mesos []int32
	var first int32
	g.fieldOf(t, 1, func(f *field) {
		for _, d := range f.drops {
			mesos = append(mesos, d.id)
			first = f.drops[0].oid
		}
	})
	if fmt.Sprint(mesos) != "[1 100]" {
		t.Fatalf("mesos %v", mesos)
	}

	// Steal takes the item once, however small its chance of dropping.
	g.change(t, 200, func(p *Player) { p.session.cancelBuffs(func(*buff) bool { return true }) })
	for range 2 {
		g.evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, skillSteal, blows{firstMob, []int32{1}}))
		g.quiet()
	}
	items := 0
	g.fieldOf(t, 1, func(f *field) {
		for _, d := range f.drops {
			if d.item != nil {
				items++
			}
		}
	})
	if items != 1 {
		t.Fatalf("%d items stolen", items)
	}

	// Meso Explosion blows up the first pile.
	boom := attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, skillMesoExplosion)
	b := boom.Bytes()
	w := request(opcodes.Recv_CLOSE_RANGE_ATTACK)
	w.WriteBytes(b[2 : len(b)-7]) // without what the helper ends such an attack with
	w.WriteInt(0)
	w.WriteByteInt(1)
	w.WriteInt(first)
	w.WriteByteInt(0)
	w.WriteShort(250)
	g.evan.send(w)
	wantAmong(t, "blown up", heard(g.spouse), "0d01"+"04"+le32(first)+le16(250))
}

func TestSafetyCharmAndWheel(t *testing.T) {
	g := newExpGame(t, nil, expData{}, func(p *Player) {
		p.Char.Job, p.Char.Exp = character.Warrior, 1000
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(itemSafetyCharm, 1, 1))
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(itemWheelOfFortune, 2, 2))
		}
	})
	die := func() {
		g.change(t, 200, func(p *Player) { p.session.applyDamageHPMP(-30000, 0) })
	}
	die()
	wantAmong(t, "stands up", heard(g.evan), "cd0000")
	g.change(t, 200, func(p *Player) {
		if p.Char.Exp != 1000 || p.Char.Inventory(character.InventoryCash).CountByID(itemSafetyCharm) != 0 {
			t.Errorf("exp %d with a charm", p.Char.Exp)
		}
	})

	// The wheel revives where one died.
	g.evan.send(mapLoaded())
	g.quiet()
	g.evan.send(goTo(0, 1, 0))
	wantAmong(t, "wheels left", heard(g.evan), "ce00"+"15"+"01")
	g.change(t, 200, func(p *Player) {
		if p.Char.HP != revivedHP || p.Map.ID() != 1 {
			t.Errorf("%d HP on map %d", p.Char.HP, p.Map.ID())
		}
	})

	// Back in town, one that has used a charm gets 30% of its HP and MP.
	g.change(t, 200, func(p *Player) {
		p.Char.Inventory(character.InventoryCash).RemoveSlot(2)
		p.Char.MP = 0
		p.session.applyDamageHPMP(-30000, 0)
		if err := p.session.respawn(); err != nil {
			t.Error(err)
		}
		// of what it has with what it wears: 1100 and 1060
		if p.Char.HP != 330 || p.Char.MP != 318 || p.Map.ID() != 2 {
			t.Errorf("%d HP and %d MP on map %d", p.Char.HP, p.Char.MP, p.Map.ID())
		}
	})
}

func TestLevelUpNotices(t *testing.T) {
	g := newExpGame(t, nil, expData{}, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 9
		}
	})
	hub := g.srv().social()
	hub.mu.Lock()
	hub.guilds[3] = &socialGuild{id: 3, members: []*guildMember{{id: 200}, {id: 210}}}
	hub.guildByChar[200], hub.guildByChar[210] = 3, 3
	junior := &socialFamilyEntry{familyID: 1, charID: 200, name: "Evan", level: 9, seniorID: 210}
	senior := &socialFamilyEntry{familyID: 1, charID: 210, name: "Spouse", level: 30, juniors: [familyMaxJuniors]int32{200}}
	hub.families[1] = &socialFamily{id: 1, leaderID: 210, entries: map[int32]*socialFamilyEntry{200: junior, 210: senior}}
	hub.familyByChar[200], hub.familyByChar[210] = junior, senior
	hub.mu.Unlock()
	g.party(t)

	g.change(t, 200, func(p *Player) { p.session.npcTalk().levelUp() })
	got := heard(g.spouse)
	name := mapleString(g.name(t, 200))
	wantAmong(t, "the guild", got, pkt(opcodes.Send_NOTIFY_LEVELUP, "02", le32(10), name))
	wantAmong(t, "the senior", got, pkt(opcodes.Send_NOTIFY_LEVELUP, "01", le32(10), name))
	wantAmong(t, "reputation", got, pkt(opcodes.Send_FAMILY_REP_GAIN, le32(200), mapleString("Evan")))
	// At level 10 one leaves one's party, which passes to the other.
	if g.srv().partyOf(200) != 0 || g.srv().partyOf(210) == 0 {
		t.Errorf("parties %d and %d", g.srv().partyOf(200), g.srv().partyOf(210))
	}
	shows(t, "told", heard(g.evan), pkt(opcodes.Send_PLAYER_HINT))

	// The last level is told to the world.
	g.change(t, 200, func(p *Player) { p.Char.Level = 199; p.session.npcTalk().levelUp() })
	shows(t, "the world", heard(g.spouse), pkt(opcodes.Send_SERVERMESSAGE, "06"))
}

func (g *expGame) name(t *testing.T, id int32) (name string) {
	t.Helper()
	g.change(t, id, func(p *Player) { name = p.Char.Name })
	return name
}

// A kill gives the seniors of who took part reputation, twice to a party's members.
func TestFamilyRepForKills(t *testing.T) {
	g := newExpGame(t, nil, expData{boss: true}, nil)
	hub := g.srv().social()
	hub.mu.Lock()
	junior := &socialFamilyEntry{familyID: 1, charID: 200, name: "Evan", level: 30, seniorID: 210}
	senior := &socialFamilyEntry{familyID: 1, charID: 210, name: "Spouse", level: 20, juniors: [familyMaxJuniors]int32{200}}
	hub.families[1] = &socialFamily{id: 1, leaderID: 210, entries: map[int32]*socialFamilyEntry{200: junior, 210: senior}}
	hub.familyByChar[200], hub.familyByChar[210] = junior, senior
	hub.mu.Unlock()
	g.kill(firstMob)
	// A boss is worth 20, halved for a senior of a lower level.
	wantAmong(t, "the senior", heard(g.spouse), pkt(opcodes.Send_FAMILY_REP_GAIN, le32(10), mapleString("Evan")))
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if senior.reputation != 10 || senior.totalRep != 10 || junior.repsToSenior != 10 {
		t.Errorf("senior %+v, junior %+v", senior, junior)
	}
}

// server/maps/MapItem.java canBePickedBy.
func TestDropClaim(t *testing.T) {
	for _, c := range []struct {
		name          string
		owner, party  int32 // of the drop
		player, mine  int32 // who asks, and its party
		members       []int32
		free, may     bool
		partyAfterAll int32
	}{
		{"nobody's", 0, 0, 2, 0, nil, false, true, 0},
		{"after its time", 1, 5, 2, 0, nil, true, true, 5},
		{"one's own", 1, 0, 1, 0, nil, false, true, 0},
		{"of one of the party", 1, 0, 2, 7, []int32{2, 1}, false, true, 7},
		{"a stranger's", 1, 0, 2, 7, []int32{2, 3}, false, false, 0},
		{"the party's", 1, 7, 2, 7, nil, false, true, 7},
		{"the owner in another party", 1, 7, 1, 8, nil, false, true, 8},
		{"another party's", 1, 7, 2, 8, []int32{2, 1}, false, false, 7},
	} {
		d := &drop{owner: c.owner, party: c.party}
		if may := d.claim(c.player, c.mine, c.members, c.free); may != c.may || d.party != c.partyAfterAll {
			t.Errorf("%s: %v, party %d", c.name, may, d.party)
		}
	}
}

// A game master picks pockets with the skill's highest level, without having learned it, and
// the world is not told of its last level; of others it is, with the medal first.
func TestGameMasterPickpocketsAndMedals(t *testing.T) {
	g := newExpGame(t, nil, expData{}, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.GMLevel = 6
		} else {
			p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(character.NewItem(1142000, slotMedal, 1))
		}
	})
	g.change(t, 200, func(p *Player) {
		p.session.addBuff(skillPickpocket, time.Minute, []statup{{buffPickpocket, 100}})
	})
	g.quiet()
	g.evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob, []int32{100}}))
	g.quiet()
	g.fieldOf(t, 1, func(f *field) {
		if len(f.drops) != 1 {
			t.Errorf("%d drops", len(f.drops))
		}
	})
	g.change(t, 210, func(p *Player) { p.Char.Level = 199; p.session.npcTalk().levelUp() })
	shows(t, "the world", heard(g.evan), pkt(opcodes.Send_SERVERMESSAGE, "06"))
}

// A quest item on the ground comes back after a change of party only to those who need it.
func TestQuestDropsFollowTheParty(t *testing.T) {
	g := newExpGame(t, nil, expData{}, nil)
	var oid int32
	g.fieldOf(t, 1, func(f *field) {
		d := newDrop(character.NewItem(4000000, 0, 1), 0, 200, testNow)
		d.quest = huntQuest
		g.srv().addDrop(f, d, packet.Point{}, 0)
		oid = d.oid
	})
	g.quiet()
	g.party(t)
	g.srv().partyChanged(0, []int32{200, 210}) // nothing changed: nothing is shown
	noneWith(t, "again", heard(g.evan), "0d01")
	g.fieldOf(t, 1, func(f *field) {
		if d := f.drop(oid); d.party <= 0 {
			t.Errorf("party %d", d.party)
		}
	})
}
