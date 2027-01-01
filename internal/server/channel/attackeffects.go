package channel

import (
	"math"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// What attacks and skills do to monsters besides damage.
// Port of those parts of net/server/channel/handlers/AbstractDealDamageHandler.java
// applyAttack and of server/StatEffect.java applyMonsterBuff.
//
// What the player's buffs add to a hit is in buffstatus.go.

// strike is what an attack may do to each monster. It is read before srv.mu is taken, as it
// comes from the data files.
type strike struct {
	skill, level int32
	status       *skillStatus // of the attack's skill
	venom        *skillStatus
	venomSkill   int32
	venomLevel   int32
	count        int // how often venom may strike
	flame        bool
	weaken       byte // the element that the monster gets weak to
	weakFor      time.Duration
	extra        []hitStatus // of the player's buffs
	charged      byte        // the element a knight's charge weakens the monster to
	chargedFor   time.Duration

	kill                   *skillKill // the server's own damage, see skillkills.go
	mortalHP, mortalChance int32      // of Mortal Blow, 0 without it
}

// monsterSkillStatus returns what a skill of the player does to monsters, at its level.
func (s *session) monsterSkillStatus(id int32) (skillStatus, int32, bool) {
	skill, _ := s.player.Char.Skills.Get(id)
	d, ok := s.srv.data.(statusData)
	if !ok || skill.Level <= 0 {
		return skillStatus{}, 0, false
	}
	st, ok := d.skillStatus(id, int32(skill.Level))
	return st, int32(skill.Level), ok
}

func (s *session) planStrike(a *attack) *strike {
	k := &strike{skill: a.skill, level: a.level, count: 1}
	if d, ok := s.srv.data.(statusData); ok && a.skill != 0 {
		if st, ok := d.skillStatus(a.skill, a.level); ok {
			k.status, k.count = &st, st.attackCount
		}
	}
	if a.kind == attackRanged {
		k.count = 1
		if a.effect != nil && !slices.Contains(thrownAlone, a.skill) {
			k.count = int(a.effect.BulletCount)
		}
	}
	switch s.player.Char.Job {
	case character.NightLord:
		k.venomSkill = skillVenomStar
	case character.Shadower:
		k.venomSkill = skillVenomStab
	case 1411:
		k.venomSkill = skillNightVenom
	}
	if st, level, ok := s.monsterSkillStatus(k.venomSkill); ok {
		k.venom, k.venomLevel = &st, level
	}
	switch a.skill {
	case skillFireDemon, skillIceDemon:
		if k.status != nil {
			// Java takes its milliseconds for seconds.
			k.weakFor = k.status.duration * 1000
			k.weaken = elemIce
			if a.skill == skillIceDemon {
				k.weaken = elemFire
			}
		}
	case skillFlameThrower:
		k.flame = k.status != nil
	}
	s.buffHits(k)
	s.planKill(a, k)
	return k
}

// immune returns the blows as a monster that is immune takes them: each does 1.
func immune(m *mob, kind attackKind, t attackTarget) attackTarget {
	bit := int32(statusWeaponImmunity)
	if kind == attackMagic {
		bit = statusMagicImmunity
	}
	if !m.buffed(bit) {
		return t
	}
	t.blows = make([]int32, len(t.blows))
	for i := range t.blows {
		t.blows[i] = 1
	}
	return t
}

// affect does what an attack does to a monster that it hits, before the damage.
func (srv *Server) affect(f *field, m *mob, p *Player, k *strike, damage int32) {
	if k == nil {
		return
	}
	by := giver{p: p, job: p.Char.Job}
	if k.weaken != 0 {
		srv.weaken(m, k.weaken, k.weakFor)
	}
	if k.flame && !m.info.Boss {
		st := *k.status
		st.stati = []statusValue{{bit: statusPoison, x: 1}}
		srv.applyStatus(f, m, by, k.skill, k.level, st, true, false)
	}
	if k.venom != nil {
		for range k.count {
			if k.venom.chance() && m.venom < maxVenom {
				m.venom++
				st := *k.venom
				st.stati = []statusValue{{bit: statusPoison, x: 1}}
				srv.applyStatus(f, m, by, k.venomSkill, k.venomLevel, st, false, true)
			}
		}
	}
	if damage > 0 && k.status != nil && len(k.status.stati) > 0 && k.status.chance() {
		srv.applyStatus(f, m, by, k.skill, k.level, *k.status, k.status.poison, false)
	}
	srv.buffAffect(f, m, by, k, damage)
}

// reflected is what a monster that reflects sends back to who hit it, after the hit.
func (srv *Server) reflected(m *mob, p *Player, kind attackKind) (rewards []reward) {
	magic := kind == attackMagic
	if magic && !m.buffed(statusMReflect) || !magic && !m.buffed(statusWReflect) {
		return nil
	}
	for _, k := range m.info.Skills {
		if k.ID != mobSkillBothCounters {
			continue
		}
		amount := k.X
		if magic {
			amount = k.Y
		}
		w := damagePlayer(0, m.id, p.Char.ID, amount, 0, 0)
		rewards = append(rewards, reward{after: func() { p.session.takeReflected(amount, w) }})
	}
	return rewards
}

func (s *session) takeReflected(amount int32, w *packet.Writer) {
	s.applyDamageHPMP(-min(amount, math.MaxInt16), 0)
	s.send(w)
	s.showOthers(w)
}

// The skills that are used on monsters without hitting them. Port of server/StatEffect.java
// isMonsterBuff.
var monsterBuffs = []int32{
	skillThreaten, skillFPSlow, skillILSlow, skillFPSeal, skillILSeal, skillDoom, skillShadowWeb, skillNinjaAmbush,
	skillStabAmbush, skillBWSlow, skillBWSeal, skillNightWeb, skillArmorCrash, skillPowerCrash, skillMagicCrash,
	skillDispel, skillHealDispel,
}

// heroesWills are Hero's Will of every job. Port of server/StatEffect.java isHerosWill.
var heroesWills = []int32{
	1121011, 1221012, 1321010, 2121008, 2221008, 2321009, 3121009, 3221008, 4121009, 4221008, 5121008, 21121008,
}

// useOnMonsters is what a skill that is not an attack does to the monsters around, and to the
// diseases of who uses it.
func (s *session) useOnMonsters(id, level int32) {
	if slices.Contains(heroesWills, id) {
		s.purgeDebuffs()
		return
	}
	d, ok := s.srv.data.(statusData)
	if !ok || !slices.Contains(monsterBuffs, id) {
		return
	}
	st, ok := d.skillStatus(id, level)
	if !ok {
		return
	}
	dispel := id == skillDispel || id == skillHealDispel
	if dispel && st.chance() {
		s.dispelDebuffs()
	}
	if !st.box {
		return
	}
	me := s.player
	lt, rb := st.lt, st.rb
	if me.Stance%2 == 0 { // facing right
		lt.X, rb.X = -st.rb.X, -st.lt.X
	}
	in := within(lt, rb, me.Position.X, me.Position.Y)
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	f := s.srv.fields[me.field()]
	if f == nil {
		return
	}
	left := st.mobCount
	for _, m := range slices.Clone(f.mobs) {
		if !in(packet.Point{X: m.at.X, Y: m.at.Y}) {
			continue
		}
		seal := id == skillFPSeal || id == skillILSeal || id == skillBWSeal
		switch {
		case dispel:
			s.srv.debuff(f, m, id)
		case seal && m.info.Boss:
		case st.chance():
			s.srv.applyStatus(f, m, giver{p: me, job: me.Char.Job}, id, level, st, st.poison, false)
			if id == skillArmorCrash || id == skillPowerCrash || id == skillMagicCrash {
				s.srv.debuff(f, m, id)
			}
		}
		if left--; left <= 0 {
			break
		}
	}
}
