package channel

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// withItems gives a game items of its own besides those it has.
func withItems(t *testing.T, g *NPCs, items string) *NPCs {
	t.Helper()
	n, err := data.Parse([]byte(items), "items")
	if err != nil {
		t.Fatal(err)
	}
	old := g.book.item
	g.book.item = func(id int32) *data.Node {
		if it := n.ChildByPath(strconv.Itoa(int(id))); it != nil {
			return it
		}
		return old(id)
	}
	return g
}

// setGame changes the server's copy of config.yaml.
func setGame(srv *Server, change func(*config.ServerConfig)) {
	g := *srv.cfg.game()
	change(&g)
	srv.cfg.Game = &g
}

// drain does what was left for later.
func (b bagger) drain() {
	for {
		select {
		case do := <-b.s.inbox:
			do(b.p)
		default:
			return
		}
	}
}

func (b bagger) outbox() string {
	var all []string
	for {
		select {
		case p := <-b.s.out:
			all = append(all, hexes([][]byte{p})...)
		default:
			return strings.Join(all, " ")
		}
	}
}

// mountGame has Monster Rider and the battleship.
type mountGame struct{ buffGame }

func (g mountGame) SkillEffect(id, level int32) (SkillEffect, bool) {
	switch id {
	case 1004:
		return SkillEffect{}, level > 0
	case skillBattleship:
		return SkillEffect{Cooldown: 90}, level > 0
	}
	return g.buffGame.SkillEffect(id, level)
}

func (g mountGame) Spell(id, level int32) (spell, bool) {
	if id == 1004 || id == skillBattleship {
		return spell{buff: true}, level > 0
	}
	return g.buffGame.Spell(id, level)
}

func (g mountGame) SkillBuff(id, level int32) (time.Duration, []statup) {
	if id == 1004 || id == skillBattleship {
		return 2100000 * time.Second, []statup{{buffMonsterRiding, id}}
	}
	return g.buffGame.SkillBuff(id, level)
}

func TestMountsLive(t *testing.T) {
	store := storeOn(1, func(p *Player) {
		p.Cooldowns = nil
		p.Char.Level, p.Char.Job = 130, 100
		p.Char.HP, p.Char.MaxHP, p.Char.MP, p.Char.MaxMP = 500, 1000, 500, 1000
		p.Char.Skills.Change(1004, character.Skill{Level: 1, Expiration: -1})
		p.Char.Skills.Change(skillBattleship, character.Skill{Level: 10, Expiration: -1})
		p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(character.NewEquip(1902000, mountSlot, 0))
	})
	p := &duo{store: store, testServer: startServer(t, store, mobMaps{1: newMobMap(1)}, mountGame{}, nil)}
	p.evan, _ = p.enter(t, 20, 200)
	p.spouse, _ = p.enter(t, 21, 210)
	p.evan.receiveAll(quietPeriod)
	p.spouse.receiveAll(quietPeriod)

	p.evan.send(specialMove(1004, 1))
	own := p.evan.got(t)
	shows(t, "riding", own, le16(int(opcodes.Send_GIVE_BUFF)))
	// showMonsterRiding: the mask of the riding, then the mount and the skill.
	shows(t, "seen riding", p.spouse.got(t), pkt(opcodes.Send_GIVE_FOREIGN_BUFF, evanID,
		"00000000000020000000000000000000", "0000", le32(1902000), le32(1004), le32(0), "0000", "00"))
	p.change(t, 200, func(p *Player) {
		if p.riding() != 1004 || p.gear.mountItem != 1902000 || p.gear.mountSkill != 1004 {
			t.Errorf("riding %d on %d", p.riding(), p.gear.mountItem)
		}
		p.Char.Mount.Tiredness = 0
	})

	// The first count of a new one is one short, so it tires at the second.
	p.tireMounts()
	p.tireMounts()
	p.change(t, 200, func(p *Player) {
		if p.Char.Mount.Tiredness != 1 {
			t.Errorf("tiredness %d", p.Char.Mount.Tiredness)
		}
		p.Char.Mount.Tiredness = 99
	})
	p.evan.receiveAll(quietPeriod)
	p.tireMounts()
	p.change(t, 200, func(p *Player) {
		if p.Char.Mount.Tiredness != 99 || p.riding() != 0 {
			t.Errorf("tiredness %d, riding %d", p.Char.Mount.Tiredness, p.riding())
		}
	})
	shows(t, "tired", p.evan.got(t), le16(int(opcodes.Send_SERVERMESSAGE))+"06")

	// resetBattleshipHp: 400 for each level of the skill, 200 for each level past 120.
	p.evan.send(specialMove(skillBattleship, 10))
	shows(t, "the ship's HP", p.evan.got(t), skillCooldownHex(battleshipHPEntry, 6000))
	p.change(t, 200, func(p *Player) {
		if p.gear.battleshipHP != 6000 || p.gear.mountItem != itemBattleship {
			t.Errorf("%d HP on %d", p.gear.battleshipHP, p.gear.mountItem)
		}
		p.session.hurtBattleship(100)
		if p.gear.battleshipHP != 5900 || p.riding() != skillBattleship {
			t.Errorf("%d HP, riding %d", p.gear.battleshipHP, p.riding())
		}
		p.session.hurtBattleship(6000)
		if p.riding() != 0 {
			t.Errorf("it did not sink")
		}
		for _, c := range p.Cooldowns {
			if c.SkillID == battleshipHPEntry || c.SkillID == skillBattleship && c.Length != 90000 {
				t.Errorf("cooldown %+v", c)
			}
		}
		if len(p.Cooldowns) != 1 {
			t.Errorf("cooldowns %+v", p.Cooldowns)
		}
	})
}

func skillCooldownHex(skill, left int32) string {
	return hexes([][]byte{skillCooldown(skill, left).Bytes()})[0]
}

func TestVehicleOf(t *testing.T) {
	for skill, want := range map[int32]int32{
		1004: 1902000, skillBattleship: 1932000, 1013: 1932002, 1017: 1932003, 10001022: 1932004,
		20001023: 1932005, 1031: 1932010,
	} {
		if got := vehicleOf(skill, 2, 1902000); got != want {
			t.Errorf("%d rides %d, want %d", skill, got, want)
		}
	}
	for job, want := range map[int32]int32{112: 1004, 1111: 10001004, 2112: 20001004} {
		if got := monsterRider(job); got != want {
			t.Errorf("job %d: %d", job, got)
		}
	}
}

func TestPetHunger(t *testing.T) {
	b := newBagger(t, nil)
	pet := &Pet{ID: 7, ItemID: 5000000, Name: "Kitty", Level: 1, Fullness: 100, Summoned: true}
	b.p.keepPet(pet)
	b.p.Pets[0] = pet
	b.s.srv.players = []*member{b.p.member}
	b.s.startHunger(0)
	starve := func(times int) {
		for range times {
			b.s.srv.starvePets()
			b.drain()
		}
	}
	// PET_EXHAUST_COUNT 3, and one that registers late starts at 1.
	starve(1)
	if pet.Fullness != 100 {
		t.Fatalf("fullness %d", pet.Fullness)
	}
	starve(1)
	if pet.Fullness != 99 {
		t.Fatalf("fullness %d", pet.Fullness)
	}
	starve(3)
	if pet.Fullness != 98 {
		t.Fatalf("fullness %d", pet.Fullness)
	}
	pet.Fullness = 6
	b.outbox()
	starve(3)
	if pet.Fullness != 15 || b.p.Pets[0] != nil || pet.Summoned {
		t.Errorf("fullness %d, pet %v", pet.Fullness, b.p.Pets[0])
	}
	if !strings.Contains(b.outbox(), le16(int(opcodes.Send_SERVERMESSAGE))+"06") {
		t.Error("it was not told")
	}
	if n := len(b.s.srv.upkeep.pets.all); n != 0 {
		t.Errorf("%d still counted", n)
	}

	// A game master's pets never get hungry, and one that left is dropped.
	b.p.Char.GMLevel = 3
	b.s.startHunger(0)
	if len(b.s.srv.upkeep.pets.all) != 0 {
		t.Error("counted")
	}
	b.p.Char.GMLevel = 0
	b.s.startHunger(0)
	b.s.srv.players = nil
	b.s.srv.starvePets()
	b.s.srv.starvePets()
}

func TestHatchEgg(t *testing.T) {
	b := newBagger(t, nil)
	withItems(t, b.s.srv.data.(*NPCs), `{"5000028": {"info": {"cash": 1, "evol": 1, "evolNo": 1, "evol1": 5000029, "evolProb1": 100}}, "5000029": {"info": {"cash": 1}}}`)
	cash := b.p.Char.Inventory(character.InventoryCash)
	egg := character.NewItem(dragonEgg, 1, 1)
	egg.PetID, egg.Expiration = 5, 123456789
	cash.AddItemFromDB(egg)
	b.s.hatch(egg, b.s.srv.book().evolution(egg.ItemID))
	var born *character.Item
	for _, it := range cash.Items() {
		born = it
	}
	if len(cash.Items()) != 1 || born.ItemID != 5000029 || born.PetID != 77 || born.Expiration != 123456789 {
		t.Fatalf("got %+v", born)
	}
	egg = character.NewItem(dragonEgg, 2, 1)
	cash.AddItemFromDB(egg)
	b.outbox()
	b.s.hatch(egg, b.s.srv.book().evolution(egg.ItemID))
	if len(cash.Items()) != 2 {
		t.Error("it hatched a second")
	}
	if !strings.Contains(b.outbox(), le16(int(opcodes.Send_SERVERMESSAGE))+"05") {
		t.Error("it was not told")
	}
}

type couponFake struct {
	*fakeStore
	weekday, hour int
}

func (*couponFake) CouponRates(context.Context) (map[int32]int32, error) {
	return map[int32]int32{5211000: 2, 5360000: 3, 5211048: 4}, nil
}

func (c *couponFake) ActiveCoupons(_ context.Context, weekday, hour int) ([]int32, error) {
	c.weekday, c.hour = weekday, hour
	return []int32{5211000, 5360000}, nil
}

func TestCouponRates(t *testing.T) {
	b := newBagger(t, nil)
	store := &couponFake{fakeStore: newFakeStore()}
	b.s.srv.store = store
	b.s.srv.loadCoupons(context.Background())
	if at := testNow.UTC(); store.weekday != int(at.Weekday())+1 || store.hour != at.Hour() {
		t.Errorf("asked for day %d hour %d", store.weekday, store.hour)
	}
	rates := func(exp, drop int32) {
		t.Helper()
		if e, d := b.s.couponRates(); e != exp || d != drop {
			t.Errorf("rates %d and %d, want %d and %d", e, d, exp, drop)
		}
	}
	rates(1, 1)
	cash := b.p.Char.Inventory(character.InventoryCash)
	for slot, id := range []int32{5211000, 5211000, 5360000, 5211048} { // the last is not active
		cash.AddItemFromDB(character.NewItem(id, int16(slot+1), 1))
	}
	rates(2, 3)
	world := b.s.ch.World().Rates()
	if b.s.expRate() != int32(world.Exp)*2 || b.s.mesoRate() != int32(world.Meso)*3 || b.s.dropRate() != int32(world.Drop)*3 {
		t.Errorf("%d %d %d", b.s.expRate(), b.s.mesoRate(), b.s.dropRate())
	}
	setGame(b.s.srv, func(g *config.ServerConfig) { g.UseStackCouponRates = true })
	rates(4, 3)
}

func TestCouponsInDatabase(t *testing.T) {
	db := openTestDB(t)
	const id = 2099999999
	t.Cleanup(func() {
		if _, err := db.sql.Exec("DELETE FROM nxcoupons WHERE couponid = ?", id); err != nil {
			t.Error(err)
		}
	})
	// Mondays and Sundays, from 10 to 12.
	if _, err := db.sql.ExecContext(t.Context(),
		"INSERT INTO nxcoupons (couponid, rate, activeday, starthour, endhour) VALUES (?, 3, 3, 10, 12)", id); err != nil {
		t.Fatal(err)
	}
	rates, err := db.CouponRates(t.Context())
	if err != nil || rates[id] != 3 {
		t.Fatalf("rate %d, %v", rates[id], err)
	}
	for _, c := range []struct {
		weekday, hour int
		on            bool
	}{{0, 10, true}, {1, 11, true}, {1, 12, false}, {1, 9, false}, {2, 11, false}} {
		active, err := db.ActiveCoupons(t.Context(), c.weekday, c.hour)
		if err != nil {
			t.Fatal(err)
		}
		on := false
		for _, a := range active {
			on = on || a == id
		}
		if on != c.on {
			t.Errorf("day %d hour %d: %v", c.weekday, c.hour, on)
		}
	}
}

const cardItems = `{
	"2382000": {"info": {"slotMax": 1}, "spec": {"consumeOnPickup": 1, "itemupbyitem": 2, "itemCode": 4000000, "prob": 30,
		"time": 60000, "con": {"0": {"type": 0, "sMap": 0, "eMap": 5}}}},
	"2383000": {"info": {"slotMax": 1}, "spec": {"consumeOnPickup": 1, "mesoupbyitem": 1, "prob": 50, "time": 60000,
		"con": {"0": {"type": 2}}}},
	"2384000": {"info": {"slotMax": 1}, "spec": {"itemupbyitem": 3, "itemRange": 400, "respectPimmune": 1, "respectMimmune": 1,
		"defenseAtt": "F", "defenseState": "C", "prob": 10}}
}`

func TestMonsterCardBuffs(t *testing.T) {
	b := newBagger(t, nil)
	withItems(t, b.s.srv.data.(*NPCs), cardItems)

	b.s.consumeDrop(2382000)
	b.drain()
	rate := func(item int32, want float32) {
		t.Helper()
		if got := b.p.cardRate(item); math.Abs(float64(got-want)) > 0.001 {
			t.Errorf("rate of %d is %v, want %v", item, got, want)
		}
	}
	rate(4000000, 1.3)
	rate(4000001, 1)
	rate(0, 1)
	b.p.Map = mapWithNPCs{MapHandle: fakeMap{id: 100}}
	b.s.updateCards()
	rate(4000000, 1)
	b.p.Map = mapWithNPCs{MapHandle: fakeMap{id: 1}}
	b.s.updateCards()
	rate(4000000, 1.3)

	// One of a party holds only with another of it on the map.
	b.s.consumeDrop(2383000)
	rate(0, 1)

	card, stats := cardBuff(b.s.srv.itemSpec(2384000))
	want := []statup{{buffItemUpByItem, 4}, {buffRespectPimmune, 10}, {buffRespectMimmune, 10}, {buffDefenseAtt, 4}, {buffDefenseState, 4}}
	if len(stats) != len(want) || card.itemCode != 400 {
		t.Fatalf("%+v %v", card, stats)
	}
	for i := range want {
		if stats[i] != want[i] {
			t.Errorf("stat %d: %v", i, stats[i])
		}
	}
}

func TestPartyPickupItems(t *testing.T) {
	game := miscGame(t, t.TempDir(), `{
		"2022430": {"info": {"slotMax": 1}, "spec": {"consumeOnPickup": 1, "hp": 50}},
		"2022433": {"info": {"slotMax": 1}, "spec": {"consumeOnPickup": 1}}
	}`)
	p := newDuo(t, game, newMobMap(1), func(p *Player) { p.Char.HP, p.Char.MaxHP = 100, 1000 })
	partyOf(&socialServer{testServer: p.testServer}, 200, 210)
	p.change(t, 200, func(p *Player) { p.session.consumeDrop(2022430) })
	for _, id := range []int32{200, 210} {
		waitFor(t, func() (healed bool) {
			p.change(t, id, func(p *Player) { healed = p.Char.HP == 150 })
			return healed
		})
	}
	p.change(t, 210, func(p *Player) { p.session.giveDebuff(diseasePoison, box(125)) })
	p.change(t, 200, func(p *Player) { p.session.consumeDrop(dojoPartyAllCure) })
	waitFor(t, func() (cured bool) {
		p.change(t, 210, func(p *Player) { cured = len(p.diseases) == 0 })
		return cured
	})
}

func TestScriptedPickup(t *testing.T) {
	b := newBagger(t, nil)
	dir := t.TempDir()
	game := withItems(t, questGame(t, dir), `{
		"2430000": {"info": {"slotMax": 1}, "spec": {"npc": 9010000, "script": "picked", "runOnPickup": 1}},
		"2430001": {"info": {"slotMax": 1}, "spec": {"npc": 9010000, "script": "kept"}}
	}`)
	b.s.srv.data = game
	if err := os.MkdirAll(filepath.Join(dir, "item"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := `function start() { im.gainMeso(5); im.dispose(); }`
	if err := os.WriteFile(filepath.Join(dir, "item", "picked.js"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, runs := b.s.srv.runsOnPickup(2430001); runs {
		t.Error("2430001 runs")
	}
	npc, name, runs := b.s.srv.runsOnPickup(2430000)
	if npc != 9010000 || name != "picked" || !runs {
		t.Fatalf("%d %q %v", npc, name, runs)
	}
	if !b.s.pickUp(newDrop(character.NewItem(2430000, 0, 1), 0, b.p.Char.ID, b.s.srv.now())) {
		t.Fatal("not taken")
	}
	b.drain()
	if b.p.Char.Meso != 1005 || len(b.p.Char.Inventory(character.InventoryUse).Items()) != 0 {
		t.Errorf("%d mesos", b.p.Char.Meso)
	}
}

func TestEquipmentLevels(t *testing.T) {
	// client/inventory/Equip.java normalizedMasteryExp
	for level, want := range map[int32]float64{
		1: 42, 10: 1334.564*math.Log(10) - 1731.976, 20: 248.219 * math.Exp(20*0.11093),
		50: 4985.818 * math.Exp(50*0.02007), 100: 10413.648 * math.Exp(100*0.03275),
	} {
		if got := normalizedMasteryExp(level); math.Abs(got-want) > 0.001 {
			t.Errorf("level %d: %v, want %v", level, got, want)
		}
	}

	b := newBagger(t, nil)
	sword := b.put(character.InventoryEquipped, -11, 1302000, 1)
	sword.Equip.Str, sword.Equip.WAtk, sword.Equip.ItemLevel, sword.Equip.ItemExp = 16, 32, 1, 0
	setGame(b.s.srv, func(g *config.ServerConfig) { g.UseEquipmentLvlup = 3 })
	b.s.increaseEquipExp(10)
	// 60% of the gain, times the exp of level 1 over the sword's mastery exp.
	mastery := float32(character.ExpNeededForLevel(1)) / 42
	if want := float32(10*0.6) * mastery; math.Abs(float64(sword.Equip.ItemExp-want)) > 0.001 {
		t.Fatalf("exp %v, want %v", sword.Equip.ItemExp, want)
	}
	// The most that the luck gives: one more than a stat's top of 1 + stat / modifier.
	*b.luck = math.MaxInt32
	b.outbox()
	sword.Equip.ItemExp = float32(character.EquipExpNeededForLevel(1))
	b.s.increaseEquipExp(1)
	e := sword.Equip
	if e.ItemLevel != 2 || e.Str != 22 || e.WAtk != 36 || e.MAtk != 2 {
		t.Errorf("level %d, %d STR, %d WATK, %d MATK", e.ItemLevel, e.Str, e.WAtk, e.MAtk)
	}
	if out := b.outbox(); !strings.Contains(out, le16(int(opcodes.Send_SHOW_ITEM_GAIN_INCHAT))+"0f") {
		t.Errorf("no effect in %s", out)
	}
	// At the last level the exp is gone, and no more comes.
	b.s.increaseEquipExp(math.MaxInt32 / 2)
	if e.ItemLevel != 3 || e.ItemExp != 0 {
		t.Errorf("level %d with %v", e.ItemLevel, e.ItemExp)
	}
	b.s.increaseEquipExp(100)
	if e.ItemExp != 0 {
		t.Errorf("exp %v", e.ItemExp)
	}
}

func TestPendantOfTheSpirit(t *testing.T) {
	b := newBagger(t, nil)
	clock := &alarms{}
	b.s.srv.after = clock.after
	worn := b.p.Char.Inventory(character.InventoryEquipped)
	pendantItem := character.NewEquip(pendantOfTheSpirit, -17, 0)
	worn.AddItemFromDB(pendantItem)
	b.s.pendantChanged()
	b.s.pendantChanged() // counting already
	for hour, want := range []int32{10, 20, 30} {
		if n := clock.ring(time.Hour); n != 1 {
			t.Fatalf("hour %d: %d alarms", hour, n)
		}
		b.drain()
		if got := b.p.pendantBonus(105); got != want {
			t.Errorf("hour %d: %d", hour, got)
		}
	}
	clock.ring(time.Hour)
	b.drain()
	if got := b.p.pendantBonus(105); got != 30 {
		t.Errorf("the fourth hour: %d", got)
	}
	worn.RemoveSlot(-17)
	b.s.pendantChanged()
	if got := b.p.pendantBonus(105); got != 0 {
		t.Errorf("taken off: %d", got)
	}
}

// carnivalItems is a game with a carnival's skill and items of its own.
type carnivalItems struct {
	*NPCs
	debuff carnivalSkill
}

func (d carnivalItems) carnivalSkill(int32) (carnivalSkill, bool) { return d.debuff, true }

func TestCarnivalPickupItems(t *testing.T) {
	game := miscGame(t, t.TempDir(), `{
		"2022157": {"info": {"slotMax": 1}, "spec": {"consumeOnPickup": 1, "cp": 5}},
		"2022158": {"info": {"slotMax": 1}, "spec": {"consumeOnPickup": 1, "nuffSkill": 1}}
	}`)
	const cpq = 980000101
	store := storeOn(cpq, nil)
	ts := startServer(t, store, mobMaps{cpq: newMobMap(cpq)}, game, nil)
	p := &duo{store: store, testServer: ts}
	p.evan, _ = p.enter(t, 20, 200)
	p.spouse, _ = p.enter(t, 21, 210)
	partyOf(&socialServer{testServer: ts}, 200)
	match := &carnival{teams: [2]carnivalTeam{{players: []int32{200}}, {players: []int32{210}}}, mapID: cpq, where: channelKey{0, 1}}
	p.change(t, 200, func(p *Player) {
		p.misc.carnival = &carnivalPlayer{match: match, team: 0, cp: 1, total: 1}
		p.session.consumeDrop(2022157)
		if p.misc.carnival.cp != 6 {
			t.Errorf("%d CP", p.misc.carnival.cp)
		}
	})
	// Its nuff skill dispels the buffs of the other team.
	p.change(t, 210, func(p *Player) {
		p.session.addBuff(1001, time.Minute, []statup{{buffSpeed, 10}})
	})
	p.change(t, 200, func(p *Player) {
		p.session.srv.data = carnivalItems{game, carnivalSkill{all: true}}
		p.session.useNuffSkill(1)
	})
	waitFor(t, func() (gone bool) {
		p.change(t, 210, func(p *Player) { gone = len(p.buffs) == 0 })
		return gone
	})
}

func TestElementalEquipLevels(t *testing.T) {
	b := newBagger(t, nil)
	withItems(t, b.s.srv.data.(*NPCs), `{"1302099": {"info": {"islot": "Wp", "tuc": 7, "level": {"info": {
		"1": {"incSTRMin": 2, "incSTRMax": 3, "incDEXMin": 1, "incDEXMax": 1},
		"2": {"incSTRMin": 1, "incSTRMax": 1, "incMHPMin": 5, "incMHPMax": 5}}}}}}`)
	if elemental, most := b.s.srv.book().equipLevels(1302099); !elemental || most != 3 {
		t.Fatalf("elemental %v up to %d", elemental, most)
	}
	setGame(b.s.srv, func(g *config.ServerConfig) { g.UseEquipmentLvlupSlot = true })
	it := b.put(character.InventoryEquipped, -11, 1302099, 1)
	it.Equip.ItemLevel, it.Equip.Vicious, it.Equip.UpgradeSlots = 1, 2, 7
	it.Equip.ItemExp = float32(character.EquipExpNeededForLevel(1))
	// No luck: each stat takes its least, and a slot and a use of the hammer come.
	b.s.increaseEquipExp(1)
	e := it.Equip
	if e.ItemLevel != 2 || e.Str != 2 || e.Dex != 1 || e.UpgradeSlots != 8 || e.Vicious != 1 {
		t.Errorf("level %d, %d STR, %d DEX, %d slots, vicious %d", e.ItemLevel, e.Str, e.Dex, e.UpgradeSlots, e.Vicious)
	}
}

func TestRidingAsItWasKept(t *testing.T) {
	b := newBagger(t, nil)
	b.put(character.InventoryEquipped, mountSlot, 1902000, 1)
	b.s.resumeMount()
	// A Noblesse rides by the Noblesse's Monster Rider.
	if b.p.gear.mountItem != 1902000 || b.p.gear.mountSkill != 10001004 {
		t.Errorf("rides %d by %d", b.p.gear.mountItem, b.p.gear.mountSkill)
	}
	got := hexes([][]byte{giveRiding(itemBattleship, skillBattleship, nil, 0).Bytes()})[0]
	if !strings.HasPrefix(got, le16(int(opcodes.Send_GIVE_BUFF))) || !strings.Contains(got, le32(itemBattleship)+le32(skillBattleship)) {
		t.Errorf("got %s", got)
	}
}
