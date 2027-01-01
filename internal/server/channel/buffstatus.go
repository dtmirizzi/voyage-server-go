package channel

import (
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// What a player's buffs, mists and summons do to monsters.

const (
	statusNeutralise = 0x2 // first

	skillSnowCharge     = 21111005
	skillBodyPressure   = 21101003
	skillEvanSlow       = 22141003
	skillSwordIceCharge = 1211005
	skillBWIceCharge    = 1211006
	skillSwordHoly      = 1221003

	summonStatusTime = 4 * time.Second
)

// hitStatus is a status that a buff may add to a hit.
type hitStatus struct {
	skill, level int32
	st           skillStatus
	damaging     bool // only a hit that does damage gives it
}

// learnedStatus is what a skill that the player has does to monsters.
func (s *session) learnedStatus(id int32) (hitStatus, bool) {
	st, level, ok := s.monsterSkillStatus(id)
	return hitStatus{skill: id, level: level, st: st}, ok
}

// buffHits adds to a strike what the player's buffs do to the monsters it hits: an Aran's
// Snow Charge, Hamstring, an Evan's Slow, Blind and a knight's charges.
// Port of that part of applyAttack in
// net/server/channel/handlers/AbstractDealDamageHandler.java. As in Java, the fire charges
// and Blunt Weapon's holy charge weaken nothing.
func (s *session) buffHits(k *strike) {
	me := s.player
	on := func(stat buffStat) bool { _, ok := me.buffValue(stat); return ok }
	add := func(id int32, bit int32, unit time.Duration, damaging bool) {
		h, ok := s.learnedStatus(id)
		if !ok {
			return
		}
		h.st.stati = []statusValue{{bit: bit, x: h.st.x}}
		h.st.duration = time.Duration(h.st.y) * unit
		h.st.poison, h.damaging = false, damaging
		if damaging { // Snow Charge always takes
			h.st.prop = 1
		}
		k.extra = append(k.extra, h)
	}
	job := me.Char.Job
	// Java's isAran.
	if job >= 2000 && job <= 2112 && on(buffWkCharge) {
		add(skillSnowCharge, statusSpeed, time.Second, true)
	}
	if on(buffHamstring) {
		add(skillHamstring, statusSpeed, time.Second, false)
	}
	if on(buffSlow) {
		add(skillEvanSlow, statusSpeed, time.Minute, false)
	}
	if on(buffBlind) {
		add(skillBlind, statusAcc, time.Second, false)
	}
	if job != character.Job(121) && job != character.Job(122) {
		return
	}
	charge := me.best(buffWkCharge)
	if charge == nil {
		return
	}
	element := byte(0)
	switch {
	case charge.source == skillSwordIceCharge || charge.source == skillBWIceCharge:
		element = elemIce
	case charge.source == skillSwordHoly && job == character.Job(122):
		element = elemHoly
	default:
		return
	}
	if h, ok := s.learnedStatus(charge.source); ok {
		k.charged, k.chargedFor = element, time.Duration(h.st.y)*time.Second
	}
}

// buffAffect does what buffHits added. srv.mu must be held.
func (srv *Server) buffAffect(f *field, m *mob, by giver, k *strike, damage int32) {
	for _, h := range k.extra {
		if h.damaging && damage <= 0 || !h.st.chance() {
			continue
		}
		srv.applyStatus(f, m, by, h.skill, h.level, h.st, false, false)
	}
	if k.charged != 0 && damage > 0 {
		srv.weaken(m, k.charged, k.chargedFor)
	}
}

// bodyPressure has an Aran's Body Pressure neutralize a monster that touches it.
// Port of that part of net/server/channel/handlers/TakeDamageHandler.java.
func (s *session) bodyPressure(oid int32) {
	me := s.player
	if _, ok := me.buffValue(buffBodyPressure); !ok {
		return
	}
	h, ok := s.learnedStatus(skillBodyPressure)
	if !ok {
		return
	}
	h.st.stati = []statusValue{{bit: statusNeutralise, x: 1, first: true}}
	// Java gives it the duration in milliseconds, a tenth of it twice.
	h.st.duration = h.st.duration / 10 * 2
	h.st.poison = false
	s.onMob(oid, func(f *field, m *mob) {
		if slices.ContainsFunc(m.statuses, func(o mobStatus) bool { return o.first && o.bit == statusNeutralise }) {
			return
		}
		if !m.info.Boss && h.st.chance() {
			s.srv.applyStatus(f, m, giver{p: me, job: me.Char.Job}, h.skill, h.level, h.st, false, false)
		}
	})
}

// manaReflection has a magician's Mana Reflection give a monster's attack back to it.
// Port of that part of net/server/channel/handlers/TakeDamageHandler.java.
func (s *session) manaReflection(oid, damage int32) {
	me := s.player
	job := int32(me.Char.Job)
	if _, ok := me.buffValue(buffManaReflection); !ok || damage <= 0 || job != 212 && job != 222 && job != 232 {
		return
	}
	id := job*10000 + 1002
	learned, _ := me.Char.Skills.Get(id)
	d, ok := s.srv.data.(spellData)
	if b := me.best(buffManaReflection); b.source != id || learned.Level <= 0 || !ok {
		return
	}
	sp, ok := d.Spell(id, int32(learned.Level))
	if !ok || sp.prop < 1 && float64(s.random(1000)) >= sp.prop*1000 {
		return
	}
	var rewards []reward
	reflected := false
	s.onMob(oid, func(f *field, m *mob) {
		if m.info.Boss {
			return
		}
		reflected = true
		back := min(damage*s.skillEffect(id).X/100, m.info.HP/5)
		rewards = s.srv.hurtMob(f, m, me, back, 0)
		w := ints(opcodes.Send_DAMAGE_MONSTER, oid)
		w.WriteByteInt(0)
		w.WriteInt(back)
		w.WriteInt(0)
		w.WriteInt(0)
		s.srv.toField(f, w)
	})
	for _, r := range rewards { // once srv.mu is free
		r.give()
	}
	if reflected {
		s.send(showOwnBuffEffect(id, 5))
		s.showOthers(showBuffEffect(me.Char.ID, id, 5))
	}
}

// pulsePoison poisons the monsters in a poison mist while it lies there.
// Port of the poison task of spawnMist in server/maps/MapleMap.java.
func (s *session) pulsePoison(f *field, m *mist, h hitStatus, by giver, in time.Duration) {
	srv := s.srv
	srv.after(in, func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if !slices.Contains(f.mists, m) {
			return
		}
		for _, o := range slices.Clone(f.mobs) {
			if m.box.holds(packet.Point{X: o.at.X, Y: o.at.Y}) && h.st.chance() {
				srv.applyStatus(f, o, by, h.skill, h.level, h.st, true, false)
			}
		}
		s.pulsePoison(f, m, h, by, mistPulses)
	})
}

// mistPoisonOf is the status that the mist of a skill gives, for as long as the mist lasts.
func (s *session) mistPoisonOf(id int32, lasts time.Duration) (hitStatus, bool) {
	h, ok := s.learnedStatus(id)
	h.st.stati = []statusValue{{bit: statusPoison, x: 1}}
	h.st.duration = lasts
	return h, ok
}
