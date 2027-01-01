package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

const (
	dispelSkill     = 2311001
	poisonMist      = 2111003
	manaReflect     = 2121002
	hamstring       = 3121007
	iceCharge       = 1211005
	aranBodyPress   = 21101003
	heroesWillSkill = 1121011
)

// statusGame is buffGame whose snail has 1000 HP and whose skills do something to it.
type statusGame struct {
	buffGame
	stati map[int32]skillStatus
}

func (g statusGame) Mob(int32) (MobInfo, bool) {
	return MobInfo{Level: 2, HP: 1000, MP: 100, Exp: 9}, true
}

func (g statusGame) skillStatus(id, _ int32) (skillStatus, bool) {
	s, ok := g.stati[id]
	return s, ok
}

// newStatusFight is Evan and Spouse, who know the skills, on a map with one snail.
func newStatusFight(t *testing.T, change func(*Player)) *fight {
	t.Helper()
	around := spell{buff: true, area: true, prop: 1, lt: data.Point{X: -300, Y: -300}, rb: data.Point{X: 300, Y: 300}, length: 10 * time.Second}
	for id, sp := range map[int32]spell{
		dispelSkill: around, heroesWillSkill: {buff: true}, poisonMist: around, manaReflect: {buff: true, prop: 1},
		hamstring: {buff: true}, iceCharge: {buff: true}, aranBodyPress: {buff: true},
	} {
		l := buffLevels[id]
		l.sp = sp
		if id == manaReflect {
			l.effect = SkillEffect{X: 50}
		}
		buffLevels[id] = l
	}
	stati := map[int32]skillStatus{
		dispelSkill: {prop: 1},
		poisonMist:  {prop: 1, element: elemNeutral},
		phoenix:     {prop: 1, element: elemNeutral, stati: []statusValue{{bit: statusStun, x: 1}}},
		hamstring:   {prop: 1, element: elemNeutral, x: -40, y: 5},
		iceCharge:   {prop: 1, element: elemNeutral, y: 30},
		// Body Pressure lasts 200s here, so what it gives lasts 40s.
		aranBodyPress: {prop: 1, element: elemNeutral, duration: 200 * time.Second},
	}
	later := &alarms{}
	p := &duo{store: storeOn(1, func(p *Player) {
		p.Char.HP, p.Char.MaxHP, p.Char.MP, p.Char.MaxMP = 500, 1000, 500, 1000
		for id := range buffLevels {
			p.Char.Skills.Change(id, character.Skill{Level: 1, Expiration: -1})
		}
		if change != nil {
			change(p)
		}
	})}
	p.testServer = startServer(t, p.store, mobMaps{1: newMobMap(1, snail(10, 0))}, statusGame{stati: stati},
		func(s *Server) { s.after = later.after })
	p.evan, _ = p.enter(t, 20, 200)
	p.spouse, _ = p.enter(t, 21, 210)
	p.evan.receiveAll(quietPeriod)
	p.spouse.receiveAll(quietPeriod)
	return &fight{p, later}
}

// StatEffect.java: Dispel ends the diseases of its caster and of the party it reaches.
func TestPartyDispelEndsDiseases(t *testing.T) {
	p := newStatusFight(t, nil)
	partyOf(&socialServer{testServer: p.testServer}, 200, 210)
	for _, id := range []int32{200, 210} {
		p.change(t, id, func(p *Player) { p.session.giveDebuff(diseasePoison, box(125)) })
	}
	p.evan.send(specialMove(dispelSkill, 1))
	p.evan.got(t)
	p.spouse.got(t)
	for _, id := range []int32{200, 210} {
		p.change(t, id, func(p *Player) {
			if len(p.diseases) != 0 {
				t.Errorf("%d still has %d diseases", p.Char.ID, len(p.diseases))
			}
		})
	}
}

// StatEffect.java calcHPChange and Character.java applyHpMpChange: a zombified caster's heal
// hurts, and does nothing to one that it would kill.
func TestZombifiedHealHurts(t *testing.T) {
	p := newStatusFight(t, nil)
	partyOf(&socialServer{testServer: p.testServer}, 200, 210)
	p.change(t, 200, func(p *Player) {
		p.Char.HP = 600
		p.session.giveDebuff(diseaseZombify, box(133))
	})
	p.evan.send(specialMove(healSkill, 1))
	p.evan.got(t)
	p.spouse.got(t)
	// Evan's 1100 * 100 / (100 * 2) = 550 is taken from each.
	for id, want := range map[int32]int32{200: 50, 210: 500} {
		p.change(t, id, func(p *Player) {
			if p.Char.HP != want {
				t.Errorf("%d: %d HP, not %d", p.Char.ID, p.Char.HP, want)
			}
		})
	}
}

// MapleMap.java spawnMist: a poison mist poisons what is in it, from 2s on.
func TestPoisonMistPoisons(t *testing.T) {
	p := newStatusFight(t, nil)
	p.change(t, 200, func(p *Player) {
		sp, _ := buffGame{}.Spell(poisonMist, 1)
		p.session.castMist(poisonMist, 1, sp, nil)
	})
	p.theMob(t, func(m *mob) {
		if m.buffed(statusPoison) {
			t.Error("poisoned at once")
		}
	})
	if p.later.ring(mistFirstPulse) != 1 {
		t.Fatal("no first pulse")
	}
	p.theMob(t, func(m *mob) {
		if !m.buffed(statusPoison) {
			t.Error("not poisoned")
		}
	})
}

// SummonDamageHandler.java: a hit that does damage gives the status of the summon's skill.
func TestSummonAttackGivesItsStatus(t *testing.T) {
	p := newStatusFight(t, nil)
	p.evan.send(req(opcodes.Recv_SPECIAL_MOVE, 0, int32(phoenix), int8(1), int16(5), int16(60), int8(0)))
	p.evan.got(t)
	var oid int32
	p.change(t, 200, func(p *Player) { oid = p.misc.summons[0].oid })
	p.evan.send(req(opcodes.Recv_SUMMON_ATTACK, oid, 0, int8(0), int8(1), int64(0),
		int32(firstMob), int64(0), 0, 0, int16(0), 1))
	p.evan.got(t)
	p.theMob(t, func(m *mob) {
		if !m.buffed(statusStun) || m.hp != 999 {
			t.Errorf("stunned %v, %d HP", m.buffed(statusStun), m.hp)
		}
	})
}

// AbstractDealDamageHandler.java: Hamstring slows what is hit, and a White Knight's ice
// charge makes it weak to ice.
func TestBuffsActOnHits(t *testing.T) {
	p := newStatusFight(t, func(p *Player) { p.Char.Job = character.Job(121) })
	p.change(t, 200, func(p *Player) {
		p.session.applyBuff(hamstring, time.Minute, []statup{{buffHamstring, 1}})
		p.session.applyBuff(iceCharge, time.Minute, []statup{{buffWkCharge, 1}})
	})
	p.attack(t, 0, 1)
	p.theMob(t, func(m *mob) {
		if s, ok := m.status(statusSpeed); !ok || s.x != -40 {
			t.Errorf("speed %v %v", s, ok)
		}
		if m.effectiveness(elemIce) != effectWeak {
			t.Errorf("effectiveness %d", m.effectiveness(elemIce))
		}
	})
}

// TakeDamageHandler.java: Body Pressure neutralizes what touches, and Mana Reflection gives
// x percent of an attack back, but no more than a fifth of the monster's HP.
func TestBodyPressureAndManaReflection(t *testing.T) {
	p := newStatusFight(t, func(p *Player) { p.Char.Job = character.Job(212) })
	p.change(t, 200, func(p *Player) {
		p.session.applyBuff(aranBodyPress, time.Minute, []statup{{buffBodyPressure, 1}})
		p.session.applyBuff(manaReflect, time.Minute, []statup{{buffManaReflection, 1}})
		p.session.bodyPressure(firstMob)
		p.session.manaReflection(firstMob, 100)
		p.session.manaReflection(firstMob, 1000)
	})
	p.theMob(t, func(m *mob) {
		if len(m.statuses) != 1 || !m.statuses[0].first || m.statuses[0].bit != statusNeutralise {
			t.Errorf("statuses %v", m.statuses)
		}
		if m.hp != 1000-50-200 {
			t.Errorf("%d HP", m.hp)
		}
	})
	if p.later.ring(40*time.Second-statusEarly) != 1 {
		t.Error("no end of the status after 40s")
	}
}

// MobSkill.java spawnMonsterMist: a mist of kind 0 and no delay, owned by the kind of
// monster, for x * 100 milliseconds. The snail stands at 10,99.
func TestMonsterMist(t *testing.T) {
	p := newStatusFight(t, nil)
	k := box(mobSkillAreaPoison)
	k.X = 50
	var oid, owner int32
	p.theMob(t, func(m *mob) {
		owner = m.id
		p.applyMobSkill(p.fields[fieldKey{0, 1, 1, 0}], m, k, nil, true)
	})
	p.fieldOf(t, 1, func(f *field) { oid = f.mists[0].oid })
	want := pkt(opcodes.Send_SPAWN_MIST, le32(oid), le32(0), le32(owner), le32(mobSkillAreaPoison), "01", "0000",
		le32(-190), le32(-101), le32(210), le32(299), le32(0))
	shows(t, "mist", p.evan.got(t), want)
	if p.later.ring(5*time.Second) != 1 {
		t.Fatal("no end of the mist")
	}
	shows(t, "gone", p.evan.got(t), pkt(opcodes.Send_REMOVE_MIST, le32(oid)))
}
