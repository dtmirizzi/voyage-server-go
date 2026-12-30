package channel

import (
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The skills of these tests, by their ids in constants/skills.
const (
	hyperBody   = 1301007
	bless       = 2301004
	healSkill   = 2301002
	timeLeap    = 5121010
	puppet      = 3111002
	phoenix     = 3121006
	smokeScreen = 4221006
	combo       = 1111002
	powerGuard  = 1101007
	recovery    = 1001
)

// buffGame gives the tests' skills levels of their own: what is asserted is what
// server/StatEffect.java makes of them.
type buffGame struct{ fakeData }

var buffLevels = map[int32]struct {
	effect SkillEffect
	sp     spell
	length time.Duration
	stats  []statup
}{
	hyperBody: {SkillEffect{MPCon: 30}, spell{buff: true, area: true, lt: data.Point{X: -300, Y: -300}, rb: data.Point{X: 300, Y: 300}},
		100 * time.Second, []statup{{buffHyperbodyhp, 60}, {buffHyperbodymp, 40}}},
	bless: {SkillEffect{MPCon: 10}, spell{buff: true, area: true, lt: data.Point{X: -300, Y: -300}, rb: data.Point{X: 300, Y: 300}},
		100 * time.Second, []statup{{buffWDef, 20}}},
	healSkill: {SkillEffect{MPCon: 12}, spell{area: true, lt: data.Point{X: -300, Y: -300}, rb: data.Point{X: 300, Y: 300}, hp: 100}, 0, nil},
	timeLeap:  {SkillEffect{}, spell{}, 0, nil},
	puppet:    {SkillEffect{}, spell{x: 500}, 30 * time.Second, []statup{{buffPuppet, 1}}},
	phoenix:   {SkillEffect{WAtk: 100}, spell{x: 1}, 200 * time.Second, []statup{{buffSummon, 1}}},
	smokeScreen: {SkillEffect{}, spell{area: true, lt: data.Point{X: -10, Y: -20}, rb: data.Point{X: 30, Y: 40}, length: 20 * time.Second},
		0, nil},
	combo:      {SkillEffect{X: 5}, spell{buff: true}, 200 * time.Second, []statup{{buffCombo, 1}}},
	powerGuard: {SkillEffect{}, spell{buff: true}, 90 * time.Second, []statup{{buffPowerguard, 40}}},
	recovery:   {SkillEffect{}, spell{buff: true}, 30 * time.Second, []statup{{buffRecovery, 24}}},
	5110001:    {SkillEffect{}, spell{length: 50 * time.Second}, 0, nil}, // Energy Charge
	21000000:   {SkillEffect{X: 2}, spell{}, 0, nil},                     // Combo Ability
}

func (g buffGame) SkillEffect(id, level int32) (SkillEffect, bool) {
	if l, ok := buffLevels[id]; ok && level > 0 {
		return l.effect, true
	}
	return g.fakeData.SkillEffect(id, level)
}

func (buffGame) Spell(id, level int32) (spell, bool) {
	l, ok := buffLevels[id]
	return l.sp, ok && level > 0
}

func (buffGame) SkillBuff(id, level int32) (time.Duration, []statup) {
	if l, ok := buffLevels[id]; ok && level > 0 {
		return l.length, l.stats
	}
	return 0, nil
}

// newBuffDuo is newDuo where both know the skills, and the alarms are rung by hand.
func newBuffDuo(t *testing.T, m mobMap, change func(*Player)) (*duo, *alarms) {
	t.Helper()
	clock := &alarms{}
	p := &duo{store: storeOn(1, func(p *Player) {
		p.Char.HP, p.Char.MaxHP, p.Char.MP, p.Char.MaxMP = 500, 1000, 500, 1000
		p.Cooldowns = nil
		for id := range buffLevels {
			p.Char.Skills.Change(id, character.Skill{Level: 1, Expiration: -1})
		}
		if change != nil {
			change(p)
		}
	})}
	p.testServer = startServer(t, p.store, mobMaps{1: m, 2: newMobMap(2)}, buffGame{}, func(srv *Server) { srv.after = clock.after })
	p.evan, _ = p.enter(t, 20, 200)
	p.spouse, _ = p.enter(t, 21, 210)
	p.evan.receiveAll(quietPeriod)
	return p, clock
}

func (c *testClient) got(t *testing.T) []string {
	t.Helper()
	got, _ := c.receiveAll(quietPeriod)
	return hexes(got)
}

func shows(t *testing.T, who string, got []string, want string) {
	t.Helper()
	for _, g := range got {
		if strings.HasPrefix(g, want) {
			return
		}
	}
	t.Errorf("%s: no %s in %v", who, want, got)
}

func TestPartyBuffsAndHyperBody(t *testing.T) {
	p, _ := newBuffDuo(t, newMobMap(1), nil)
	partyOf(&socialServer{testServer: p.testServer}, 200, 210)

	p.evan.send(specialMove(hyperBody, 1))
	p.evan.got(t)
	seen := p.spouse.got(t)
	// SHOW_ITEM_GAIN_INCHAT 2: the party member is told the skill reached it
	shows(t, "reached", seen, pkt(opcodes.Send_SHOW_ITEM_GAIN_INCHAT, "02", le32(hyperBody)))
	shows(t, "buffed", seen, le16(int(opcodes.Send_GIVE_BUFF)))
	// client/Character.java reapplyLocalStats: the maximum with equips, plus 60% and 40%.
	// Evan has 1100 and 1060 with what he wears, the Spouse 1000 and 1000.
	for id, want := range map[int32][3]int32{200: {1760, 1484, 1100}, 210: {1600, 1400, 1000}} {
		p.change(t, id, func(p *Player) {
			if hp, mp := p.maxPools(); hp != want[0] || mp != want[1] {
				t.Errorf("%d: %d HP and %d MP", p.Char.ID, hp, mp)
			}
			// the party's HP bar shows that maximum too
			if most := uint32(p.hpBar()); most != uint32(want[0]) {
				t.Errorf("%d: the bar says %d", p.Char.ID, most)
			}
			p.Char.HP = want[0]
			p.session.cancelBuffs(func(*buff) bool { return true })
			// enforceMaxHpMp
			if p.Char.HP != want[2] {
				t.Errorf("%d: %d HP after it", p.Char.ID, p.Char.HP)
			}
		})
	}
}

func TestPartyHealIsShared(t *testing.T) {
	p, _ := newBuffDuo(t, newMobMap(1), func(p *Player) { p.Char.HP = 100 })
	partyOf(&socialServer{testServer: p.testServer}, 200, 210)
	p.evan.send(specialMove(healSkill, 1))
	p.evan.got(t)
	p.spouse.got(t)
	for _, id := range []int32{200, 210} {
		p.change(t, id, func(p *Player) {
			// calcHPChange: the caster's 1100 (with equips) * 100 / (100 * 2 of them)
			if p.Char.HP != 650 {
				t.Errorf("%d: %d HP", p.Char.ID, p.Char.HP)
			}
		})
	}
}

func TestBuffsOfNoPartyStayHome(t *testing.T) {
	p, _ := newBuffDuo(t, newMobMap(1), nil)
	p.evan.send(specialMove(bless, 1))
	p.evan.got(t)
	p.change(t, 210, func(p *Player) {
		if len(p.buffs) != 0 {
			t.Errorf("buffs %v", p.buffs)
		}
	})
}

func TestPuppet(t *testing.T) {
	p, _ := newBuffDuo(t, newMobMap(1), nil)
	cast := req(opcodes.Recv_SPECIAL_MOVE, 0, int32(puppet), int8(1), int16(50), int16(60), int8(0))
	p.evan.send(cast)
	p.evan.got(t)
	seen := p.spouse.got(t)
	var oid int32
	p.change(t, 200, func(p *Player) { oid = p.misc.summons[0].oid })
	// tools/PacketCreator.java spawnSummon: owner, oid, skill, 0x0A, level, position,
	// stance, 0, movement 0 (stationary), assist 0 (a puppet), animated
	want := pkt(opcodes.Send_SPAWN_SPECIAL_MAPOBJECT, evanID, le32(oid), le32(puppet), "0a01", le16(50)+le16(60), "00", "0000", "00", "00", "00")
	shows(t, "spawned", seen, want)

	// It takes x = 500 damage, and then its buff goes with it.
	p.evan.send(req(opcodes.Recv_DAMAGE_SUMMON, oid, int8(-1), 500, 100100))
	p.evan.got(t)
	shows(t, "removed", p.spouse.got(t), pkt(opcodes.Send_REMOVE_SPECIAL_MAPOBJECT, evanID, le32(oid), "04"))
	p.change(t, 200, func(p *Player) {
		if len(p.misc.summons) != 0 || len(p.buffs) != 0 {
			t.Errorf("%d summons, %d buffs", len(p.misc.summons), len(p.buffs))
		}
	})
}

func TestSummonIsShownToLateComersAndGoesAlong(t *testing.T) {
	p, clock := newBuffDuo(t, newMobMap(1), nil)
	p.evan.send(req(opcodes.Recv_SPECIAL_MOVE, 0, int32(phoenix), int8(1), int16(5), int16(60), int8(0)))
	p.evan.got(t)
	p.spouse.got(t)

	change := func(id, to int32) {
		p.change(t, id, func(p *Player) {
			if err := p.session.changeMapAt(to, packet.Point{}); err != nil {
				t.Error(err)
			}
		})
	}
	change(210, 2)
	p.spouse.got(t)
	change(210, 1)
	shows(t, "a late comer", p.spouse.got(t), le16(int(opcodes.Send_SPAWN_SPECIAL_MAPOBJECT))+evanID)
	change(200, 2)
	shows(t, "taken along", p.evan.got(t), le16(int(opcodes.Send_SPAWN_SPECIAL_MAPOBJECT))+evanID)

	p.spouse.got(t)
	if clock.ring(200*time.Second) != 1 {
		t.Fatal("no end of the buff")
	}
	shows(t, "gone with its buff", p.evan.got(t), le16(int(opcodes.Send_REMOVE_SPECIAL_MAPOBJECT))+evanID)
}

func TestSmokeScreen(t *testing.T) {
	p, clock := newBuffDuo(t, newMobMap(1), nil)
	p.evan.send(specialMove(smokeScreen, 1))
	p.evan.got(t)
	var oid int32
	p.fieldOf(t, 1, func(f *field) { oid = f.mists[0].oid })
	// spawnMist: oid, 2 for a smoke screen, owner, skill, level, delay 8, the box, 0. Evan
	// stands at 0,0 facing right, so calculateBoundingBox mirrors lt and rb.
	want := pkt(opcodes.Send_SPAWN_MIST, le32(oid), le32(2), evanID, le32(smokeScreen), "01", "0800",
		le32(-30), le32(-20), le32(10), le32(40), le32(0))
	shows(t, "mist", p.spouse.got(t), want)
	if clock.ring(20*time.Second) != 1 {
		t.Fatal("no end of the mist")
	}
	shows(t, "gone", p.evan.got(t), pkt(opcodes.Send_REMOVE_MIST, le32(oid)))
}

func TestRecoveryTicks(t *testing.T) {
	p, clock := newBuffDuo(t, newMobMap(1), nil)
	p.evan.send(specialMove(recovery, 1))
	p.evan.got(t)
	p.spouse.got(t)
	if clock.ring(5*time.Second) != 1 {
		t.Fatal("no tick")
	}
	// x = 24 HP, then showOwnRecovery and showRecovery
	shows(t, "healed", p.evan.got(t), pkt(opcodes.Send_SHOW_ITEM_GAIN_INCHAT, "0a18"))
	shows(t, "seen", p.spouse.got(t), pkt(opcodes.Send_SHOW_FOREIGN_EFFECT, evanID, "0a18"))
	p.change(t, 200, func(p *Player) {
		if p.Char.HP != 524 {
			t.Errorf("%d HP", p.Char.HP)
		}
	})
}

func TestComboOrbs(t *testing.T) {
	p, _ := newBuffDuo(t, newMobMap(1), nil)
	p.evan.send(specialMove(combo, 1))
	p.evan.got(t)
	p.change(t, 200, func(p *Player) {
		p.session.afterMelee(&attack{reached: 1})
		p.session.afterMelee(&attack{reached: 1})
		if v, _ := p.buffValue(buffCombo); v != 3 {
			t.Errorf("%d after two hits", v)
		}
		// a finisher leaves one, which shows no orb
		if !p.session.afterMelee(&attack{skill: 1111003, reached: 1}) {
			t.Error("the finisher did nothing")
		}
		if v, _ := p.buffValue(buffCombo); v != 1 {
			t.Errorf("%d after the finisher", v)
		}
		if p.session.afterMelee(&attack{skill: 1111003, reached: 1}) {
			t.Error("a finisher without orbs hit")
		}
	})
}

func TestPowerGuard(t *testing.T) {
	p, _ := newBuffDuo(t, newMobMap(1, snail(0, 0)), nil)
	p.evan.send(specialMove(powerGuard, 1))
	p.evan.got(t)
	p.change(t, 200, func(p *Player) {
		var oid int32
		p.session.srv.mu.Lock()
		oid = p.session.srv.fields[p.field()].mobs[0].oid
		p.session.srv.mu.Unlock()
		// TakeDamageHandler.java: 40% of 20 goes back, but no more than a tenth of the mob's HP
		if got := p.session.reduceFromMob(damageFromMobTouch, oid, 20); got != 19 {
			t.Errorf("%d damage", got)
		}
	})
}

func TestBuffsGoToAnotherChannel(t *testing.T) {
	p, clock := newBuffDuo(t, newMobMap(1), nil)
	p.change(t, 200, func(p *Player) {
		p.session.applyBuff(bless, time.Minute, []statup{{buffWDef, 20}})
		p.session.srv.keepBuffs(p)
		p.session.cancelBuffs(func(*buff) bool { return true })
		p.session.giveBackBuffs()
		if v, ok := p.buffValue(buffWDef); !ok || v != 20 {
			t.Errorf("buff %d %v", v, ok)
		}
		p.session.giveBackBuffs() // only once
		if len(p.buffs) != 1 {
			t.Errorf("%d buffs", len(p.buffs))
		}
	})
	if clock.ring(time.Minute) == 0 {
		t.Error("no end for it")
	}
}

// The data of real skills, as server/StatEffect.java loadFromData reads them.
func TestBuffDataOfRealSkills(t *testing.T) {
	assets, err := OpenAssets(assetsDir(t), discard)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int32][]buffStat{
		hyperBody: {buffHyperbodyhp, buffHyperbodymp}, combo: {buffCombo}, puppet: {buffPuppet}, phoenix: {buffSummon},
		powerGuard: {buffPowerguard}, 1121000: {buffMapleWarrior}, 5121009: {buffSpeedInfusion},
	} {
		length, stats := assets.SkillBuff(id, 1)
		if length <= 0 || len(stats) != len(want) {
			t.Errorf("%d: %v %v", id, length, stats)
			continue
		}
		for i, s := range stats {
			if s.stat != want[i] {
				t.Errorf("%d: %v", id, stats)
			}
		}
	}
	if sp, ok := assets.Spell(healSkill, 1); !ok || !sp.area || sp.hp <= 0 || sp.buff {
		t.Errorf("heal %+v", sp)
	}
}

func TestEnergyChargeAndTouch(t *testing.T) {
	p, clock := newBuffDuo(t, newMobMap(1, snail(0, 0)), func(p *Player) {
		p.Char.Job = character.Marauder
		p.Char.Skills.Change(5110001, character.Skill{Level: 1, Expiration: -1})
	})
	p.change(t, 200, func(p *Player) { p.session.gainEnergy() })
	// giveEnergyCharge: the mask of ENERGY_CHARGE, two bytes, the bar, the skill
	shows(t, "one hit", p.evan.got(t), pkt(opcodes.Send_GIVE_BUFF, "0000000000000400", "0000000000000000", "0000", le32(102), le32(5110001)))
	p.change(t, 200, func(p *Player) {
		for range 100 {
			p.session.gainEnergy()
		}
		// handleEnergyChargeGain: full at 10000, which is kept as 15000
		if p.misc.energy != 15000 {
			t.Errorf("energy %d", p.misc.energy)
		}
	})
	p.evan.got(t)
	if clock.ring(50*time.Second) != 1 {
		t.Fatal("no end of the charge")
	}
	shows(t, "over", p.evan.got(t), pkt(opcodes.Send_GIVE_BUFF, "0000000000000400", "0000000000000000", "0000", le32(0)))
}

func TestAranComboBuff(t *testing.T) {
	p, _ := newBuffDuo(t, newMobMap(1), func(p *Player) {
		p.Char.Job = 2110
		p.Char.Skills.Change(21000000, character.Skill{Level: 1, Expiration: -1})
	})
	for range 10 {
		p.evan.send(req(opcodes.Recv_ARAN_COMBO_COUNTER))
	}
	got := p.evan.got(t)
	// applyComboBuff: ARAN_COMBO of the count for 99999
	shows(t, "the tenth", got, pkt(opcodes.Send_GIVE_BUFF))
	p.change(t, 200, func(p *Player) {
		if v, ok := p.buffValue(buffAranCombo); !ok || v != 100 || p.misc.combo != 10 {
			t.Errorf("buff %d %v, combo %d", v, ok, p.misc.combo)
		}
		p.session.setCombo(0) // setCombo: a fall ends the buff
		if _, ok := p.buffValue(buffAranCombo); ok {
			t.Error("the buff stayed")
		}
	})
}

func TestDefences(t *testing.T) {
	p, _ := newBuffDuo(t, newMobMap(1), func(p *Player) { p.Char.Meso = 30 })
	p.change(t, 200, func(p *Player) {
		// no Achilles or High Defense: nothing is taken off
		if got := p.session.reducePassive(damageFromMobTouch, 100); got != 100 {
			t.Errorf("%d", got)
		}
		p.session.applyBuff(4211005, time.Minute, []statup{{buffMesoguard, 80}})
		// half the hit, and 80% of that half in mesos; too few end the buff
		if got, ok := p.session.mesoGuard(101); !ok || got != 50 || p.Char.Meso != 0 {
			t.Errorf("%d %v, %d mesos", got, ok, p.Char.Meso)
		}
		if _, ok := p.buffValue(buffMesoguard); ok {
			t.Error("still guarding")
		}
	})
}

func TestDragonBloodTicks(t *testing.T) {
	p, clock := newBuffDuo(t, newMobMap(1), nil)
	p.change(t, 200, func(p *Player) { p.session.applyBuff(1311008, time.Minute, []statup{{buffDragonblood, 25}}) })
	p.evan.got(t)
	p.spouse.got(t)
	if clock.ring(4*time.Second) != 1 {
		t.Fatal("no tick")
	}
	shows(t, "hurt", p.evan.got(t), pkt(opcodes.Send_STAT_CHANGED))
	shows(t, "seen", p.spouse.got(t), pkt(opcodes.Send_SHOW_FOREIGN_EFFECT, evanID, "05", le32(1311008)))
	p.change(t, 200, func(p *Player) {
		if p.Char.HP != 475 {
			t.Errorf("%d HP", p.Char.HP)
		}
	})
}

func TestForeignBuffsForLateComers(t *testing.T) {
	p, _ := newBuffDuo(t, newMobMap(1), nil)
	p.change(t, 200, func(p *Player) {
		p.session.applyBuff(combo, time.Minute, []statup{{buffCombo, 4}})
		w := packet.NewWriter()
		p.foreignBuffs(w)
		// writeForeignBuffs: two empty ints around the two-state mask, then COMBO's bit
		// (0x20000000000000 >> 32) and the count
		if want := "00000000" + "0000fc01" + "00000000" + "00002000" + "04"; !strings.HasPrefix(hexes([][]byte{w.Bytes()})[0], want) {
			t.Errorf("%x", w.Bytes())
		}
	})
}

// A Power Guard that kills must still hand out the kill.
func TestPowerGuardKills(t *testing.T) {
	p, _ := newBuffDuo(t, newMobMap(1, snail(0, 0)), nil)
	p.evan.send(specialMove(powerGuard, 1))
	p.evan.got(t)
	p.spouse.got(t)
	p.change(t, 200, func(p *Player) {
		p.session.srv.mu.Lock()
		m := p.session.srv.fields[p.field()].mobs[0]
		m.hp = 1
		oid := m.oid
		p.session.srv.mu.Unlock()
		p.session.reduceFromMob(damageFromMobTouch, oid, 1000)
	})
	// DAMAGE_MONSTER: oid, 0, damage, 0, 0
	got := p.spouse.got(t)
	shows(t, "seen", got, le16(int(opcodes.Send_DAMAGE_MONSTER)))
	shows(t, "killed", got, le16(int(opcodes.Send_KILL_MONSTER)))
}
