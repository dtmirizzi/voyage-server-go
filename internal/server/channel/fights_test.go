package channel

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// fightData has a snail with skills and attacks, and skills of players that do something to
// monsters.
type fightData struct {
	fakeData
	mob    MobInfo
	skills map[int32]*MobSkill // by kind
	stati  map[int32]skillStatus
}

func (d fightData) Mob(id int32) (MobInfo, bool) { return d.mob, id != unknownMob }

func (d fightData) mobSkillLevel(skill, _ int32) (*MobSkill, bool) {
	k, ok := d.skills[skill]
	return k, ok
}

func (d fightData) skillStatus(id, _ int32) (skillStatus, bool) {
	s, ok := d.stati[id]
	return s, ok
}

func box(id int32) *MobSkill {
	return &MobSkill{ID: id, Level: 1, HP: 100, X: 7, Y: 1, Count: 1, Happens: true, Duration: 4 * time.Second,
		Box: true, LT: data.Point{X: -200, Y: -200}, RB: data.Point{X: 200, Y: 200}}
}

func newFightData(skills ...*MobSkill) fightData {
	d := fightData{mob: MobInfo{Level: 2, HP: 1000, MP: 100, Exp: 9}, skills: map[int32]*MobSkill{}, stati: map[int32]skillStatus{}}
	for _, k := range skills {
		d.skills[k.ID] = k
		d.mob.Skills = append(d.mob.Skills, k)
	}
	return d
}

// fight is Evan and Spouse on a map with one snail, which Evan controls.
type fight struct {
	*duo
	later *alarms
}

func newFight(t *testing.T, game GameData, change func(*Player)) *fight {
	t.Helper()
	later := &alarms{}
	p := &duo{store: storeOn(1, change)}
	p.testServer = startServer(t, p.store, mobMaps{1: newMobMap(1, snail(10, 0)), 2: newMobMap(2)}, game,
		func(s *Server) { s.after = later.after })
	p.evan, _ = p.enter(t, 20, 200)
	p.spouse, _ = p.enter(t, 21, 210)
	p.evan.send(mapLoaded())
	p.evan.receiveAll(quietPeriod)
	p.spouse.receiveAll(quietPeriod)
	return &fight{p, later}
}

func (f *fight) theMob(t *testing.T, do func(*mob)) {
	t.Helper()
	f.fieldOf(t, 1, func(fl *field) { do(fl.mobs[0]) })
}

// attack has Evan hit the snail with a skill, for one blow of damage.
func (f *fight) attack(t *testing.T, skill, damage int32) {
	t.Helper()
	onSession(t, f.testServer, 200, func(s *session) bool {
		a := &attack{kind: attackClose, skill: skill, level: 1, reached: 1, lines: 1,
			targets: []attackTarget{{oid: firstMob, blows: []int32{damage}}}}
		a.strike = s.planStrike(a)
		for _, r := range s.srv.hitMobs(s.player, a, func(int32, int64) {}) {
			r.give()
		}
		return true
	})
}

func contains(t *testing.T, got, want, what string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Errorf("%s: no %s in %s", what, want, got)
	}
}

const (
	// GIVE_BUFF of a disease: an empty first mask, then the disease's.
	stunMask = "0000000000000000" + "0000000000000200"
)

func TestMonsterSkillGivesDisease(t *testing.T) {
	t.Parallel()
	stun := box(123)
	f := newFight(t, newFightData(stun), nil)

	// The controller is told to use the skill, and does.
	f.evan.send(moveMobRequest(t, firstMob, noAct, mobPath))
	contains(t, received(f.evan), "f000"+hexInt(firstMob)+"0500"+"00"+"6400"+"7b01", "the answer")
	f.spouse.receiveAll(quietPeriod)
	f.evan.send(moveMobRequest(t, firstMob, "002a7b01"+"0000", mobPath))

	// PacketCreator.giveDebuff: the value, the skill, its level and time, then 900 ms, and a
	// byte because a stunned player does not move.
	given := "2000" + stunMask + "0700" + "7b00" + "0100" + "a00f0000" + "0000" + "8403" + "01"
	mine := received(f.evan)
	contains(t, mine, given, "the debuff")
	// giveForeignDebuff, to the other: the skill and its level.
	theirs := received(f.spouse)
	contains(t, theirs, given, "Spouse is in the box too")
	contains(t, theirs, "c700"+"c8000000"+stunMask+"7b00"+"0100"+"0000"+"8403", "what Spouse sees of Evan")

	// It ends by itself. PacketCreator.cancelDebuff: the byte is 0.
	if n := f.later.ring(4 * time.Second); n != 2 {
		t.Fatalf("%d diseases end", n)
	}
	contains(t, received(f.evan), "2100"+stunMask+"00", "the end")
	if n := onSession(t, f.testServer, 200, func(s *session) int { return len(s.player.diseases) }); n != 0 {
		t.Errorf("%d diseases", n)
	}
}

func TestDiseaseRules(t *testing.T) {
	t.Parallel()
	f := newFight(t, newFightData(), func(p *Player) { p.Char.Job = 2100 })
	give := func(d disease) bool {
		return onSession(t, f.testServer, 200, func(s *session) bool {
			s.giveDebuff(d, box(diseases[d].skill))
			return s.player.ailment(d) != nil
		})
	}
	if !give(diseaseCurse) || !give(diseaseZombify) {
		t.Fatal("no disease")
	}
	if give(diseasePoison) {
		t.Error("a third disease") // Character.giveDebuff: fewer than 2
	}
	got := onSession(t, f.testServer, 200, func(s *session) [2]int32 {
		c := s.player.Char
		c.Exp, c.Level = 0, 100
		s.npcTalk().gainExpShown(101, false, true)
		c.HP = 10
		s.applyItem(itemEffect{hp: 101, hpR: 0, moveTo: -1, duration: -1})
		return [2]int32{c.Exp, c.HP}
	})
	if got != [2]int32{50, 60} { // Java halves both, as whole numbers
		t.Errorf("exp and HP %v", got)
	}
	// Dying and Dispel end Curse but not Zombify (Character.dispelDebuffs); Hero's Will both.
	left := onSession(t, f.testServer, 200, func(s *session) []disease {
		s.dispelDebuffs()
		var all []disease
		for _, a := range s.player.diseases {
			all = append(all, a.kind)
		}
		s.useOnMonsters(1121011, 1) // Hero's Will
		if len(s.player.diseases) != 0 {
			all = append(all, 0)
		}
		return all
	})
	if !slices.Equal(left, []disease{diseaseZombify}) {
		t.Errorf("left %v", left)
	}
	// The potions of UseItemHandler.
	cured := onSession(t, f.testServer, 200, func(s *session) (all []bool) {
		for _, c := range []struct {
			item int32
			d    disease
		}{{2050000 + 4, diseaseSeal}, {itemEyedrop, diseaseDarkness}, {itemTonic, diseaseSlow}, {itemHolyWater, diseaseCurse}} {
			s.giveDebuff(c.d, box(diseases[c.d].skill))
			all = append(all, s.cure(c.item), s.player.ailment(c.d) == nil)
		}
		return all
	})
	if slices.Contains(cured, false) {
		t.Errorf("cured %v", cured)
	}
}

func TestMonsterImmunityAndCounter(t *testing.T) {
	t.Parallel()
	counter := box(mobSkillBothCounters)
	counter.X, counter.Y = 50, 60
	f := newFight(t, newFightData(counter), nil)
	f.evan.send(moveMobRequest(t, firstMob, "002a9101"+"0000", mobPath))
	// PacketCreator.applyMonsterStatus: WEAPON_IMMUNITY, MAGIC_IMMUNITY and both reflects, all
	// 10, in the order of the bits, then what they send back and 100.
	value := "0a00" + "9100" + "0100" + "ffff"
	contains(t, received(f.evan), "f200"+hexInt(firstMob)+"0000000000000000"+"00000000"+"00000c60"+
		value+value+value+value+"32000000"+"3c000000"+"64000000"+"0000"+"00", "the statuses")
	f.spouse.receiveAll(quietPeriod)

	hp := onSession(t, f.testServer, 200, func(s *session) int32 { return s.player.Char.HP })
	f.attack(t, 0, 500)
	f.theMob(t, func(m *mob) {
		if m.hp != 999 { // an immune monster takes 1 of each blow
			t.Errorf("monster HP %d", m.hp)
		}
	})
	got := onSession(t, f.testServer, 200, func(s *session) int32 { return s.player.Char.HP })
	if maxHP := int32(1000 + 100); got != min(hp, maxHP)-50 {
		t.Errorf("HP %d, had %d", got, hp)
	}
}

func TestMonsterHealsAndSummons(t *testing.T) {
	t.Parallel()
	heal := box(mobSkillHeal)
	heal.Box, heal.X, heal.Y = false, 300, 5
	summon := box(mobSkillSummon)
	summon.Box, summon.Limit, summon.Summons = false, 1, []int32{100101, 100102}
	f := newFight(t, newFightData(heal, summon), nil)
	f.theMob(t, func(m *mob) { m.hp = 100 })
	f.evan.send(moveMobRequest(t, firstMob, "002a7201"+"0000", mobPath))
	// PacketCreator.healMonster
	contains(t, received(f.evan), "f600"+hexInt(firstMob)+"00"+"d4feffff"+"90010000"+"e8030000", "the heal")
	f.evan.send(moveMobRequest(t, firstMob, "002ac801"+"0000", mobPath))
	f.evan.send(moveMobRequest(t, firstMob, "002ac801"+"0000", mobPath))
	f.evan.receiveAll(quietPeriod)
	f.fieldOf(t, 1, func(fl *field) {
		if len(fl.mobs) != 2 || fl.mobs[0].called != 1 { // no more than the limit
			t.Fatalf("%d monsters", len(fl.mobs))
		}
		fl.take(fl.mobs[1], testNow)
		if fl.mobs[0].called != 0 {
			t.Error("a dead summon still counts")
		}
	})
}

func TestMonsterSkillBanishesAndDispels(t *testing.T) {
	t.Parallel()
	d := newFightData(box(mobSkillBanish), box(mobSkillDispel))
	d.mob.Banish = &Banish{MapID: 2, Portal: "sp", Msg: "Go away."}
	f := newFight(t, d, nil)
	onSession(t, f.testServer, 210, func(s *session) bool {
		s.applyBuff(2001002, time.Minute, []statup{{buffMagicGuard, 10}})
		return true
	})
	f.evan.send(moveMobRequest(t, firstMob, "002a7f01"+"0000", mobPath))
	f.spouse.receiveAll(quietPeriod)
	if n := onSession(t, f.testServer, 210, func(s *session) int { return len(s.player.buffs) }); n != 0 {
		t.Errorf("%d buffs after a dispel", n)
	}
	f.evan.send(moveMobRequest(t, firstMob, "002a8101"+"0000", mobPath))
	contains(t, received(f.spouse), mapleString("Go away."), "the message")
}

func TestPlayerSkillStatuses(t *testing.T) {
	t.Parallel()
	d := newFightData()
	d.mob.Elements = map[byte]int{elemIce: effectImmune}
	d.stati[1001004] = skillStatus{stati: []statusValue{{bit: statusStun, x: 1}}, prop: 1, duration: 3 * time.Second,
		anim: 500 * time.Millisecond, element: elemNeutral, attackCount: 1}
	d.stati[1001005] = skillStatus{stati: []statusValue{{bit: statusFreeze, x: 1}}, prop: 1, duration: time.Second, element: elemIce}
	d.stati[2101005] = skillStatus{stati: []statusValue{{bit: statusPoison, x: 1}}, prop: 1, duration: 8 * time.Second,
		element: elemPoison, poison: true}
	f := newFight(t, d, nil)

	f.attack(t, 1001004, 1)
	// STUN 1 of the skill, and the byte that applyMonsterStatus adds for it.
	got := received(f.evan)
	contains(t, got, "f200"+hexInt(firstMob)+"0000000000000000"+"00000000"+"80000000"+"0100"+"2c460f00"+"ffff"+"0000"+"00"+"00", "stun")
	// It lasts its time and animation, less 100 ms.
	if n := f.later.ring(3400 * time.Millisecond); n != 1 {
		t.Fatalf("%d statuses end", n)
	}
	contains(t, received(f.evan), "f300"+hexInt(firstMob)+"0000000000000000"+"00000000"+"80000000"+"00000000", "stun ends")

	f.attack(t, 1001005, 1)
	f.theMob(t, func(m *mob) {
		if len(m.statuses) != 0 {
			t.Errorf("an immune monster froze: %+v", m.statuses)
		}
	})

	// Poison: maxHP / (70 - level) + 0.999, every second, and it does not kill.
	onSession(t, f.testServer, 200, func(s *session) bool {
		s.player.Char.Skills.Change(2101005, character.Skill{Level: 1, Expiration: -1})
		return true
	})
	f.attack(t, 2101005, 1)
	f.theMob(t, func(m *mob) {
		if m.hp != 1000-3 {
			t.Errorf("HP %d", m.hp)
		}
	})
	if n := f.later.ring(time.Second); n != 1 {
		t.Fatalf("%d ticks", n)
	}
	f.theMob(t, func(m *mob) {
		if m.hp != 1000-3-15 { // 1000/69 + 0.999 = 15
			t.Errorf("HP %d", m.hp)
		}
		m.hp = 5
	})
	f.later.ring(time.Second)
	f.theMob(t, func(m *mob) {
		if m.hp != 1 {
			t.Errorf("HP %d", m.hp)
		}
	})
	f.later.ring(time.Second)
	f.theMob(t, func(m *mob) {
		if len(m.statuses) != 0 {
			t.Errorf("still poisoned: %+v", m.statuses)
		}
	})
}

func TestBossTakesNoStatus(t *testing.T) {
	t.Parallel()
	d := newFightData()
	d.mob.Boss = true
	d.stati[1001004] = skillStatus{stati: []statusValue{{bit: statusStun, x: 1}}, prop: 1, element: elemNeutral}
	f := newFight(t, d, nil)
	f.attack(t, 1001004, 1)
	f.theMob(t, func(m *mob) {
		if len(m.statuses) != 0 {
			t.Errorf("statuses %+v", m.statuses)
		}
	})
}

func TestMonsterBuffSkillAndCrash(t *testing.T) {
	t.Parallel()
	d := newFightData()
	d.stati[skillThreaten] = skillStatus{stati: []statusValue{{bit: statusWAtk, x: -5}, {bit: statusWDef, x: -5}}, prop: 1,
		element: elemNeutral, mobCount: 6, box: true, lt: data.Point{X: -300, Y: -200}, rb: data.Point{Y: 200}}
	d.stati[skillArmorCrash] = skillStatus{stati: []statusValue{{bit: statusSealSkill, x: 1}}, prop: 1, element: elemNeutral,
		mobCount: 6, box: true, lt: data.Point{X: -300, Y: -200}, rb: data.Point{Y: 200}}
	f := newFight(t, d, nil)
	use := func(id int32) []mobStatus {
		onSession(t, f.testServer, 200, func(s *session) bool {
			s.player.Stance = 4 // faces right, so the box is mirrored
			s.useOnMonsters(id, 1)
			return true
		})
		var all []mobStatus
		f.theMob(t, func(m *mob) { all = slices.Clone(m.statuses) })
		return all
	}
	if got := use(skillThreaten); len(got) != 2 || got[0].x != -5 {
		t.Fatalf("threatened %+v", got)
	}
	f.theMob(t, func(m *mob) {
		f.putStatuses(f.fields[fieldKey{0, 1, 1, 0}], m, []mobStatus{{bit: statusWDefUp, x: 10, skill: 102, level: 1, gen: new(int)}})
	})
	if got := use(skillArmorCrash); slices.ContainsFunc(got, func(s mobStatus) bool { return s.bit == statusWDefUp }) || len(got) != 3 {
		t.Errorf("after Armor Crash %+v", got)
	}
}

func TestMobAttackEffects(t *testing.T) {
	t.Parallel()
	d := newFightData()
	poison := box(125)
	d.skills[125] = poison
	d.mob.AttackMP = []int32{0, 0}
	d.mob.Hits = []MobHit{{MPBurn: 30, Skill: poison}, {Deadly: true}}
	f := newFight(t, d, func(p *Player) { p.Char.HP, p.Char.MP = 900, 500 })
	pools := func() [2]int32 {
		return onSession(t, f.testServer, 200, func(s *session) [2]int32 { return [2]int32{s.player.Char.HP, s.player.Char.MP} })
	}
	f.evan.send(takeDamageMobRequest(0, 0, 10, 100100, firstMob, 0))
	got := received(f.evan)
	if p := pools(); p != [2]int32{890, 470} {
		t.Errorf("after MP burn %v", p)
	}
	// A disease from an attack is for who was hit only.
	contains(t, got, "2000"+"0000000000000000"+"0000000000000400"+"0700"+"7d00"+"0100", "poison")
	f.evan.send(takeDamageMobRequest(1, 0, 10, 100100, firstMob, 0))
	f.evan.receiveAll(quietPeriod)
	if p := pools(); p != [2]int32{880, 1} {
		t.Errorf("after a deadly attack %v", p)
	}
	if n := onSession(t, f.testServer, 210, func(s *session) int { return len(s.player.diseases) }); n != 0 {
		t.Error("Spouse is poisoned")
	}
}

func TestMonsterRemovedAfter(t *testing.T) {
	t.Parallel()
	d := newFightData()
	d.mob.RemoveAfter = 30
	f := newFight(t, d, nil)
	if n := f.later.ring(30 * time.Second); n != 1 {
		t.Fatalf("%d monsters leave", n)
	}
	contains(t, received(f.evan), "ed00"+hexInt(firstMob)+"00", "gone")
	f.fieldOf(t, 1, func(fl *field) {
		if len(fl.mobs) != 0 || len(fl.drops) != 0 {
			t.Errorf("%d monsters, %d drops", len(fl.mobs), len(fl.drops))
		}
	})
}

func TestEnteringShowsDiseases(t *testing.T) {
	t.Parallel()
	d := newFightData(box(125))
	store := storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.diseases = []*ailment{{kind: diseasePoison, skill: 125, level: 1, ends: time.UnixMilli(2500)}}
		}
	})
	later := &alarms{}
	ts := startServer(t, store, mobMaps{1: newMobMap(1)}, d, func(s *Server) { s.after = later.after })
	spouse, _ := ts.enter(t, 21, 210)
	_, packets := ts.enter(t, 20, 200)
	mine := strings.Join(hexes(packets), " ")
	// Its own again, with the value and the whole duration of the skill.
	contains(t, mine, "2000"+"0000000000000000"+"0000000000000400"+"0700"+"7d00"+"0100"+"a00f0000", "own poison")
	// The one there sees it, with the value of poison.
	contains(t, received(spouse), "c700"+"c8000000"+"0000000000000000"+"0000000000000400"+"0700"+"7d00"+"0100", "seen")
	// It has as long to go as was stored.
	if n := later.ring(2500 * time.Millisecond); n != 1 {
		t.Errorf("%d diseases end", n)
	}
}

func TestCarnivalDebuffTab(t *testing.T) {
	t.Parallel()
	d := carnivalData{newFightData(box(122)), carnivalSkill{cost: 16, skill: 122, level: 1, all: false}}
	m := newMobMap(980000101)
	m.m.Carnival = &gamemap.Carnival{Skills: []int{0}}
	store := storeOn(980000101, nil)
	ts := startServer(t, store, mobMaps{980000101: m}, d, nil)
	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.receiveAll(quietPeriod)
	match := &carnival{teams: [2]carnivalTeam{{players: []int32{200}}, {players: []int32{210}}}, mapID: 980000101, where: channelKey{0, 1}, rules: m.m.Carnival}
	onSession(t, ts, 200, func(s *session) bool {
		s.player.misc.carnival = &carnivalPlayer{match: match, team: 0, cp: 20}
		return true
	})
	evan.send(req(opcodes.Recv_MONSTER_CARNIVAL, int8(1), int32(0)))
	contains(t, received(spouse), "0000000000000040"+"0700"+"7a00"+"0100", "weakness")
	if cp := onSession(t, ts, 200, func(s *session) int32 { return s.player.misc.carnival.cp }); cp != 4 {
		t.Errorf("%d CP left", cp)
	}
}

type carnivalData struct {
	fightData
	debuff carnivalSkill
}

func (d carnivalData) carnivalSkill(int32) (carnivalSkill, bool) { return d.debuff, true }

func TestMonsterStati(t *testing.T) {
	t.Parallel()
	// The values of StatEffect.loadFromData.
	for _, c := range []struct {
		id      int32
		want    []statusValue
		freezes bool
	}{
		{1111008, []statusValue{{bit: 0x80, x: 1}}, false},
		{2201004, []statusValue{{bit: 0x100, x: 1}}, true},
		{2101003, []statusValue{{bit: 0x40, x: 11}}, false},
		{1201006, []statusValue{{bit: 0x1, x: 11}, {bit: 0x2, x: 12}}, false},
		{4121004, []statusValue{{bit: 0x400000, x: 13}}, false},
		{4221003, []statusValue{{bit: 0x800, x: 11}, {bit: 0x8, x: 11}, {bit: 0x2, x: 11}}, false},
		{2121003, []statusValue{{bit: 0x200, x: 1}, {bit: 0x100, x: 1}}, false},
		{22161002, []statusValue{{bit: 0x4, x: 11, first: true}}, false},
		{1000000, nil, false},
	} {
		got, freezes := monsterStati(c.id, 11, 12, 13, 40, "")
		if !slices.Equal(got, c.want) || freezes != c.freezes {
			t.Errorf("skill %d: %+v %t", c.id, got, freezes)
		}
	}
	if got, _ := monsterStati(9000, 0, 0, 0, 40, "slow"); !slices.Equal(got, []statusValue{{bit: 0x40, x: -40}}) {
		t.Errorf("a made skill that slows: %+v", got)
	}
}

func TestFightDataFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for path, content := range map[string]string{
		"Skill/MobSkill.img.json": `{"200": {"level": {"1": {"mpCon": 5, "0": 100101, "1": 100102, "limit": 2,
			"summonEffect": 3, "interval": 6, "prop": 50, "lt": [-1, -2], "rb": [3, 4]}}},
			"125": {"level": {"2": {"x": 8, "time": 9}}}}`,
		"Skill/MCSkill.img.json": `{"0": {"spendCP": 16, "mobSkillID": 121, "level": 2, "target": 2}, "1": {"spendCP": 1, "target": 2}}`,
		"Skill/210.img.json": `{"skill": {"2101005": {"elemAttr": "s", "effect": {"0": {"delay": 100}, "1": {"delay": 200}},
			"level": {"3": {"time": 8, "prop": 40, "mobCount": 2}}}}}`,
		"Skill/220.img.json": `{"skill": {"2201004": {"level": {"1": {"time": 2}}}}}`,
		"Mob/0100100.img.json": `{"info": {"maxHP": 8, "elemAttr": "F3I1", "removeAfter": 7,
			"skill": {"0": {"skill": 200, "level": 1}, "1": {"skill": 125, "level": 2}}},
			"skill1": {"0": {"delay": 120}},
			"attack1": {"info": {"deadlyAttack": 1, "mpBurn": 4, "disease": 125, "level": 2}}}`,
		"Character/x/0.img.json": `{}`, "Quest/x.img.json": `{}`,
	} {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, err := OpenAssets(dir, discard)
	if err != nil {
		t.Fatal(err)
	}
	m, ok := a.Mob(100100)
	if !ok || m.RemoveAfter != 7 || m.Elements['F'] != effectWeak || m.Elements['I'] != effectImmune || len(m.Skills) != 2 || len(m.Hits) != 1 {
		t.Fatalf("monster %+v", m)
	}
	k := m.Skills[0]
	if k.ID != 200 || k.MPCon != 5 || !slices.Equal(k.Summons, []int32{100101, 100102}) || k.Limit != 2 || k.SpawnEffect != 3 ||
		k.Cooltime != 6*time.Second || k.Happens || !k.Box || k.RB.Y != 4 || k.Animation != 120*time.Millisecond || k.HP != 100 {
		t.Errorf("skill %+v", k)
	}
	if h := m.Hits[0]; !h.Deadly || h.MPBurn != 4 || h.Skill == nil || h.Skill.X != 8 || h.Skill.Duration != 9*time.Second || !h.Skill.Happens {
		t.Errorf("attack %+v", h)
	}
	st, ok := a.skillStatus(2101005, 3)
	if !ok || st.element != elemPoison || st.anim != 300*time.Millisecond || st.duration != 8*time.Second || st.prop != 0.4 ||
		!st.poison || st.mobCount != 2 {
		t.Errorf("status %+v", st)
	}
	if st, _ := a.skillStatus(2201004, 1); st.duration != 4*time.Second { // freezing lasts twice as long
		t.Errorf("freeze %+v", st)
	}
	if got, ok := a.carnivalSkill(0); !ok || got != (carnivalSkill{16, 121, 2, true}) {
		t.Errorf("debuff %+v", got)
	}
	if got, ok := a.carnivalSkill(1); !ok || !got.all { // a random one of those for a team
		t.Errorf("random debuff %+v", got)
	}
}

func TestDiseasesStored(t *testing.T) {
	db := openTestDB(t)
	_, id := addThrowaway(t, db)
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM playerdiseases WHERE charid = ?", id)
	})
	save := func(saved ...savedDisease) []*ailment {
		t.Helper()
		if err := saveDiseases(t.Context(), db.sql, id, saved); err != nil {
			t.Fatal(err)
		}
		p, err := db.Player(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return p.diseases
	}
	got := save(savedDisease{diseasePoison, 125, 2, 1500 * time.Millisecond})
	if len(got) != 1 || got[0].kind != 7 || got[0].skill != 125 || got[0].level != 2 || got[0].ends.UnixMilli() != 1500 {
		t.Fatalf("loaded %+v", got)
	}
	if got := save(); len(got) != 0 {
		t.Errorf("loaded %+v", got)
	}
}
