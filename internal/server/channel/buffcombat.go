package channel

import (
	"math"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// What buffs have to do with fighting: combos, charges, energy, what takes away from a hit,
// and the passive skills that answer an attack.
//
// Not ported: the statuses that charges, Hamstring, Blind, venom and the like give monsters,
// Body Pressure's, and the elements of charges.

// forever is how long a buff lasts that only something else ends.
const forever = time.Duration(math.MaxInt64 / 4)

// addBuff puts a buff in effect that the client has been told of in its own way, or is not
// told of.
func (s *session) addBuff(source int32, length time.Duration, stats []statup) *buff {
	me := s.player
	me.buffs = slices.DeleteFunc(me.buffs, func(old *buff) bool {
		if old.source == source {
			old.timer.Stop()
		}
		return old.source == source
	})
	b := &buff{source: source, stats: stats, ends: s.srv.now().Add(length)}
	me.buffs = append(me.buffs, b)
	s.expireIn(b, length)
	s.srv.publish(me)
	return b
}

// setCombo is the port of client/Character.java setCombo: an Aran's count that falls ends
// the combo's buff.
func (s *session) setCombo(count int16) {
	m := &s.player.misc
	if count < m.combo {
		s.cancelStat(buffAranCombo)
	}
	m.combo = min(maxCombo, count)
	if count > 0 {
		s.send(ints(opcodes.Send_SHOW_COMBO, int32(m.combo)))
	}
}

// comboBuff gives the buff of every tenth hit. Port of the switch in net/server/channel/
// handlers/AranComboHandler.java and of server/StatEffect.java applyComboBuff.
func (s *session) comboBuff(combo int16, learned int32) {
	level := int32(combo) / 10
	if combo%10 != 0 || level < 1 || level > 10 || s.player.Char.Job != legend && level > learned {
		return
	}
	effect, ok := s.srv.data.SkillEffect(21000000, level)
	if !ok {
		return
	}
	s.send(giveBuff(21000000, 99999*time.Millisecond, []statup{{buffAranCombo, int32(combo)}}))
	s.addBuff(21000000, forever, []statup{{buffAranCombo, 100}})
	s.player.misc.comboWatk = effect.X
}

// gainCombo adds an orb to Combo Attack. Port of that part of net/server/channel/handlers/
// CloseRangeDamageHandler.java.
func (s *session) gainCombo() {
	me := s.player
	orbs, ok := me.buffValue(buffCombo)
	if !ok {
		return
	}
	base, advanced := int32(1111002), int32(1120003)
	if me.Char.Job/1000 == 1 {
		base, advanced = 11111001, 11110005
	}
	levels, _ := s.srv.data.(interface{ SkillLevels(int32) int32 })
	level := func(id int32) int32 {
		learned, _ := me.Char.Skills.Get(id)
		return int32(learned.Level)
	}
	source, at := advanced, level(advanced)
	if at == 0 {
		source, at = base, level(base)
		if (at <= 0 || me.Char.IsGM()) && levels != nil {
			at = levels.SkillLevels(base)
		}
	}
	effect, known := s.srv.data.SkillEffect(source, at)
	if !known || orbs >= effect.X+1 {
		return
	}
	more := orbs + 1
	if d, has := s.srv.data.(spellData); has && source == advanced {
		if sp, _ := d.Spell(source, at); (sp.prop >= 1 || float64(s.random(1000)) < sp.prop*1000) && more <= effect.X {
			more++
		}
	}
	if left, ok := s.setBuffValue(buffCombo, more); ok {
		s.send(giveBuff(base, left, []statup{{buffCombo, more}}))
		s.showBuffToOthers(giveForeignBuff(me.Char.ID, []statup{{buffCombo, more}}))
	}
}

// consumeOrbs is what a finisher does to the orbs: one is left, which is none shown.
// Port of client/Character.java handleOrbconsume.
func (s *session) consumeOrbs() {
	me := s.player
	left, ok := s.setBuffValue(buffCombo, 1)
	if !ok {
		return
	}
	id := int32(1111002)
	if me.Char.Job/1000 == 1 {
		id = 11111001
	}
	s.send(giveBuff(id, left, []statup{{buffCombo, 1}}))
	s.showBuffToOthers(giveForeignBuff(me.Char.ID, []statup{{buffCombo, 1}}))
}

// energySkill is the player's Energy Charge and its level, 0 if it has none that it may use.
func (p *Player) energySkill() (id, level int32) {
	c := p.Char
	id = 5110001
	if c.Job/1000 == 1 {
		id = 15100004
	}
	if !c.Job.IsA(character.Marauder) && !c.Job.IsA(character.ThunderBreaker2) {
		return id, 0
	}
	skill, _ := c.Skills.Get(id)
	return id, int32(skill.Level)
}

const (
	energyPerHit  = 102
	energyMost    = 10000
	energyCharged = 15000
)

// gainEnergy charges the energy bar by one monster hit, and once full keeps it full for the
// skill's duration. Port of client/Character.java handleEnergyChargeGain.
func (s *session) gainEnergy() {
	me := s.player
	id, level := me.energySkill()
	d, ok := s.srv.data.(spellData)
	if level == 0 || !ok {
		return
	}
	sp, ok := d.Spell(id, level)
	if !ok {
		return
	}
	if me.misc.energy < energyMost {
		me.misc.energy = min(me.misc.energy+energyPerHit, energyMost)
		s.srv.publish(me)
		s.send(giveEnergyCharge(id, me.misc.energy))
		s.send(showOwnBuffEffect(id, 2))
		s.showOthers(showBuffEffect(me.Char.ID, id, 2))
		s.showOthers(giveForeignPirateBuff(me.Char.ID, id, int(sp.length/time.Millisecond), []statup{{buffEnergyCharge, me.misc.energy}}))
	}
	if me.misc.energy >= energyMost && me.misc.energy < energyCharged {
		me.misc.energy = energyCharged
		s.srv.publish(me)
		s.srv.after(sp.length, func() {
			s.later(func(*Player) {
				me.misc.energy = 0
				s.srv.publish(me)
				s.send(giveEnergyCharge(id, 0))
				// Port of tools/PacketCreator.java cancelForeignFirstDebuff.
				w := ints(opcodes.Send_CANCEL_FOREIGN_BUFF, me.Char.ID)
				w.WriteLong(1 << 50)
				w.WriteLong(0)
				s.showOthers(w)
			})
		})
	}
}

// handleTouchAttack hits the monsters that a charged Energy Charge or Body Pressure touches.
// Port of net/server/channel/handlers/TouchMonsterDamageHandler.java.
func (s *session) handleTouchAttack(p *packet.Reader) error {
	_, pressing := s.player.buffValue(buffBodyPressure)
	if s.player.misc.energy != energyCharged && !pressing {
		return nil
	}
	a, err := s.parseAttack(p, attackClose)
	if err != nil {
		return err
	}
	s.applyAttack(a)
	return nil
}

// revealed ends Dark Sight or Wind Walk, which attacking does.
func (s *session) revealed(skills []int32, stat buffStat) {
	for _, id := range skills {
		if learned, _ := s.player.Char.Skills.Get(id); learned.Level > 0 {
			s.cancelStat(stat)
			return
		}
	}
}

// afterMelee is what a close range attack does to buffs, after it has been shown. It reports
// whether the attack goes on: a finisher without orbs hits nothing.
// Port of net/server/channel/handlers/CloseRangeDamageHandler.java.
func (s *session) afterMelee(a *attack) bool {
	me := s.player
	orbs := int32(0)
	_, combo := me.buffValue(buffCombo)
	switch {
	case isFinisher(a.skill):
		if v, ok := me.buffValue(buffCombo); ok {
			orbs = v - 1
		}
		s.consumeOrbs()
	case a.reached > 0:
		if a.skill != 1111008 && combo {
			s.gainCombo()
		} else {
			for range a.reached {
				s.gainEnergy()
			}
		}
	}
	if a.reached > 0 && a.skill == 1211002 {
		advanced := s.skillEffect(1220010)
		keep := false
		if d, ok := s.srv.data.(spellData); ok && advanced != (SkillEffect{}) {
			learned, _ := me.Char.Skills.Get(1220010)
			sp, _ := d.Spell(1220010, int32(learned.Level))
			keep = sp.prop >= 1 || float64(s.random(1000)) < sp.prop*1000
		}
		if !keep {
			s.cancelStat(buffWkCharge)
		}
	}
	if orbs == 0 && isFinisher(a.skill) {
		return false
	}
	if _, ok := me.buffValue(buffDarkSight); ok {
		s.revealed([]int32{14100005, 4001003}, buffDarkSight)
	}
	if _, ok := me.buffValue(buffWindWalk); ok {
		s.revealed([]int32{13101006}, buffWindWalk)
	}
	return true
}

// comboDrain heals an Aran by a part of the damage it did.
// Port of that part of net/server/channel/handlers/AbstractDealDamageHandler.java.
func (s *session) comboDrain(damage int64) {
	if _, ok := s.player.buffValue(buffComboDrain); !ok {
		return
	}
	if heal := damage * int64(s.skillEffect(21100005).X) / 100; heal > 0 {
		s.changePools(int32(min(heal, maxPool)), 0)
	}
}

// eatMP lets a magician's MP Eater take MP from the monsters its attack hit.
// Port of net/server/channel/handlers/MagicDamageHandler.java and of
// server/StatEffect.java applyPassive.
func (s *session) eatMP(a *attack) {
	me := s.player
	job := int32(me.Char.Job)
	id := (job - job%10) * 10000
	if id != 2100000 && id != 2200000 && id != 2300000 {
		return
	}
	learned, _ := me.Char.Skills.Get(id)
	d, ok := s.srv.data.(spellData)
	if learned.Level <= 0 || !ok {
		return
	}
	sp, ok := d.Spell(id, int32(learned.Level))
	if !ok {
		return
	}
	for _, t := range a.targets {
		if sp.prop < 1 && float64(s.random(1000)) >= sp.prop*1000 {
			continue
		}
		taken := int32(0)
		s.onMob(t.oid, func(_ *field, m *mob) {
			if !m.info.Boss {
				taken = max(min(int32(float64(m.info.MP)*(float64(sp.x)/100)), m.mp), 0)
				m.mp -= taken
			}
		})
		if taken > 0 {
			s.changePools(0, taken)
			s.send(showOwnBuffEffect(id, 1))
			level, _ := me.Char.Skills.Get(id)
			s.showOthers(skillShown(me, id, int32(level.Level)))
		}
	}
}

// reduceTouch is what Power Guard and Combo Barrier make of a hit that a monster deals:
// Power Guard gives a part of it back to one that touches. It returns what is left.
// Port of net/server/channel/handlers/TakeDamageHandler.java.
func (s *session) reduceFromMob(from int8, oid, damage int32) int32 {
	me := s.player
	var rewards []reward
	if percent, ok := me.buffValue(buffPowerguard); ok && from == damageFromMobTouch {
		s.onMob(oid, func(f *field, m *mob) {
			over := float64(100)
			if m.info.Boss {
				over = 200
			}
			back := min(int32(float64(damage)*(float64(percent)/over)), m.info.HP/10)
			damage -= back
			w := ints(opcodes.Send_DAMAGE_MONSTER, oid)
			w.WriteByteInt(0)
			w.WriteInt(back)
			w.WriteInt(0)
			w.WriteInt(0)
			s.srv.toField(f, w)
			s.srv.provoke(f, m, me.member, back)
			rewards = s.srv.hurtMob(f, m, me, back, 0)
		})
	}
	for _, r := range rewards { // once srv.mu is free
		r.give()
	}
	if _, ok := me.buffValue(buffComboBarrier); ok {
		damage = int32(float64(damage) * (float64(s.skillEffect(21120007).X) / 1000))
	}
	return damage
}

// reducePassive is what Achilles and High Defense make of a hit.
func (s *session) reducePassive(from int8, damage int32) int32 {
	if from == -3 || from == -4 {
		return damage
	}
	job := int32(s.player.Char.Job)
	if job < 200 && job%10 == 2 {
		id := job * 10000
		if job == 112 {
			id += 4
		} else {
			id += 5
		}
		if x := s.skillEffect(id).X; x != 0 {
			damage = int32(float64(damage) * (float64(x) / 1000))
		}
	}
	if x := s.skillEffect(21120004).X; x != 0 {
		damage = int32(float64(damage) * math.Ceil(float64(x)/1000))
	}
	return damage
}

// mesoGuard halves a hit, for mesos. It reports the new damage, and whether it guarded.
func (s *session) mesoGuard(damage int32) (int32, bool) {
	me := s.player
	percent, ok := me.buffValue(buffMesoguard)
	if _, magic := me.buffValue(buffMagicGuard); !ok || magic {
		return damage, false
	}
	damage /= 2 // Java divides whole numbers before it rounds
	cost := int32(float64(damage) * (float64(percent) / 100))
	c := me.Char
	paid := min(cost, c.Meso)
	c.Meso -= paid
	s.send(statChanged(me, false, statValue{character.StatMeso, c.Meso}))
	if paid < cost {
		s.cancelStat(buffMesoguard)
	}
	return damage, true
}

// attackSkill is the rest of what server/StatEffect.java applyTo does for a skill that
// attacks: Dragon Roar takes HP, and some leave a mist.
func (s *session) attackSkill(a *attack) {
	me := s.player
	d, ok := s.srv.data.(spellData)
	if !ok {
		return
	}
	sp, ok := d.Spell(a.skill, a.level)
	if !ok {
		return
	}
	if a.skill == 1311006 {
		maxHP, _ := me.maxPools()
		lose := int32(float64(maxHP) * float64(sp.x) / 100)
		if me.Char.HP > lose {
			s.changePools(-lose, 0)
		}
	}
	if isMist(a.skill) {
		s.castMist(a.skill, a.level, sp, a.bomb)
	}
	// Homing Beacon and Bullseye mark the monster they hit. Port of server/StatEffect.java
	// applyBeaconBuff.
	if (a.skill == 5211006 || a.skill == 5220011) && len(a.targets) > 0 {
		mob := a.targets[0].oid
		s.send(giveHomingBeacon(a.skill, mob))
		s.addBuff(a.skill, forever, []statup{{buffHomingBeacon, mob}})
	}
}
