package channel

import (
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// killData gives the skills that the server itself hurts with their numbers.
type killData struct{ fightData }

func (d killData) SkillEffect(id, level int32) (SkillEffect, bool) {
	switch id {
	case skillHeavensHammer:
		return SkillEffect{Damage: 250, MobCount: 15, FixDamage: -1}, true
	case skillRangerMortalBlow:
		return SkillEffect{X: 50, Y: 100}, true
	case skillBerserk:
		return SkillEffect{X: 30}, true
	}
	return d.fightData.SkillEffect(id, level)
}

// use has Evan hit the snail with a skill that it has an effect of.
func (f *fight) use(t *testing.T, skill, damage int32) {
	t.Helper()
	onSession(t, f.testServer, 200, func(s *session) bool {
		effect, _ := s.srv.data.SkillEffect(skill, 1)
		a := &attack{kind: attackClose, skill: skill, effect: &effect, level: 1, reached: 1, lines: 1,
			targets: []attackTarget{{oid: firstMob, blows: []int32{damage}}}}
		a.strike = s.planStrike(a)
		for _, r := range s.srv.hitMobs(s.player, a, func(int32, int64) {}) {
			r.give()
		}
		return true
	})
}

func (f *fight) mobHP(t *testing.T) (hp int32) {
	t.Helper()
	f.fieldOf(t, 1, func(fl *field) {
		if m := fl.mob(firstMob); m != nil {
			hp = m.hp
		}
	})
	return hp
}

func TestHeavensHammerLeavesOneHP(t *testing.T) {
	t.Parallel()
	f := newFight(t, killData{newFightData()}, nil)
	f.use(t, skillHeavensHammer, 5)
	if hp := f.mobHP(t); hp != 1000 {
		t.Fatalf("HP %d before the hammer falls", hp)
	}
	if n := f.later.ring(1777 * time.Millisecond); n != 1 {
		t.Fatalf("%d hammers", n)
	}
	// PacketCreator.damageMonster with 999.
	contains(t, received(f.spouse), "f600"+hexInt(firstMob)+"00"+"e7030000"+"0000000000000000", "the number")
	onSession(t, f.testServer, 200, func(*session) bool { return true })
	if hp := f.mobHP(t); hp != 1 {
		t.Errorf("HP %d, want 1", hp)
	}
}

func TestComboTempestKillsAfterItsAnimation(t *testing.T) {
	t.Parallel()
	d := newFightData()
	d.stati[skillComboTempest] = skillStatus{anim: 900 * time.Millisecond}
	f := newFight(t, killData{d}, nil)
	f.use(t, skillComboTempest, 0)
	if hp := f.mobHP(t); hp != 1000 {
		t.Fatalf("HP %d during the animation", hp)
	}
	if n := f.later.ring(900 * time.Millisecond); n != 1 {
		t.Fatalf("%d tempests", n)
	}
	onSession(t, f.testServer, 200, func(*session) bool { return true })
	if hp := f.mobHP(t); hp != 0 {
		t.Errorf("HP %d, want dead", hp)
	}
}

func TestMortalBlowKillsTheWeak(t *testing.T) {
	t.Parallel()
	f := newFight(t, killData{newFightData()}, func(p *Player) {
		p.Char.Job = 311
		p.Char.Skills.Change(skillRangerMortalBlow, character.Skill{Level: 1, Expiration: -1})
	})
	f.attack(t, 0, 400) // 600 left, more than half
	if hp := f.mobHP(t); hp != 600 {
		t.Fatalf("HP %d, want 600", hp)
	}
	f.attack(t, 0, 100) // 600 is still more than half before the blow
	if hp := f.mobHP(t); hp != 500 {
		t.Fatalf("HP %d, want 500", hp)
	}
	f.attack(t, 0, 1) // half is weak enough
	if hp := f.mobHP(t); hp != 0 {
		t.Errorf("HP %d, want dead", hp)
	}
}

func TestBerserkIsShown(t *testing.T) {
	t.Parallel()
	f := newFight(t, killData{newFightData()}, func(p *Player) {
		if p.Char.ID != 200 {
			return
		}
		p.Char.Job = character.DarkKnight
		p.Char.Skills.Change(skillBerserk, character.Skill{Level: 7, Expiration: -1})
		p.Char.HP, p.Char.MaxHP = 10, 100
	})
	if f.later.ring(5*time.Second) == 0 {
		t.Fatal("nothing shows after 5 seconds")
	}
	onSession(t, f.testServer, 200, func(*session) bool { return true })
	id := hexInt(int32(skillBerserk))
	// showOwnBerserk and showBerserk: 0xA9, the level, and on.
	contains(t, received(f.evan), "01"+id+"a90701", "Evan's own")
	contains(t, received(f.spouse), "c8000000"+"01"+id+"a90701", "what Spouse sees of Evan")

	// Healed, the next look is off, 3 seconds after the one before.
	onSession(t, f.testServer, 200, func(s *session) bool { s.changePools(80, 0); return true })
	// the look follows what was done, which this waits for
	onSession(t, f.testServer, 200, func(*session) bool { return true })
	if f.later.ring(5*time.Second) != 1 {
		t.Fatal("the look does not start again")
	}
	onSession(t, f.testServer, 200, func(*session) bool { return true })
	contains(t, received(f.evan), "01"+id+"a90700", "off")
	// The alarm of the look before is still here, as stopping does nothing here: it shows
	// nothing, the new one does.
	f.later.ring(3 * time.Second)
	onSession(t, f.testServer, 200, func(*session) bool { return true })
	if got := received(f.evan); strings.Count(got, "01"+id+"a907") != 1 {
		t.Errorf("after 3 seconds %s", got)
	}
}
