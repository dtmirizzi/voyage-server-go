package channel

import (
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// What a buff does beyond showing its icon: the maximum HP and MP it raises, what it does
// over time, and what goes when it ends.

// How often Recovery heals and Dragon Blood hurts, with USE_ULTRA_RECOVERY off as in
// config.yaml. Port of client/Character.java registerEffect and prepareDragonBlood.
const (
	recoveryEvery    = 5 * time.Second
	dragonBloodEvery = 4 * time.Second
)

// every runs do on the session's goroutine every interval, for as long as the buff lasts.
func (s *session) every(b *buff, interval time.Duration, do func()) {
	s.srv.after(interval, func() {
		s.later(func(p *Player) {
			if slices.Contains(p.buffs, b) {
				s.every(b, interval, do)
				do()
			}
		})
	})
}

// buffBegan does what a new buff does besides telling its owner.
func (s *session) buffBegan(b *buff, length time.Duration) {
	me := s.player
	w := foreignBuffShown(me.Char, b.source, length, b.stats)
	if _, ok := b.value(buffMonsterRiding); ok {
		w = showMonsterRiding(me.Char.ID, me.gear.mountItem, me.gear.mountSkill)
	}
	if _, ok := b.value(buffMapChair); ok {
		w = nil // sitting shows it, see handleSeat
	}
	if w != nil && !b.inactive {
		s.showBuffToOthers(w)
	}
	s.tickBuff(b)
}

// tickBuff starts what a buff does over time.
func (s *session) tickBuff(b *buff) {
	me := s.player
	if _, ok := b.value(buffMapChair); ok && s.srv.cfg.game().UseChairExtraHeal {
		s.healOnChair(b)
	}
	if heal, ok := b.value(buffRecovery); ok {
		amount := int8(heal)
		s.every(b, recoveryEvery, func() {
			if me.Char.HP <= 0 {
				return
			}
			s.changePools(int32(amount), 0)
			s.send(showOwnRecovery(amount))
			s.showOthers(showRecovery(me.Char.ID, amount))
		})
	}
	if x, ok := b.value(buffDragonblood); ok {
		s.every(b, dragonBloodEvery, func() {
			if me.Char.HP <= 0 {
				return
			}
			s.applyDamageHPMP(-x, 0)
			s.send(showOwnBuffEffect(b.source, 5))
			s.showOthers(showBuffEffect(me.Char.ID, b.source, 5))
		})
	}
}

// poolsChanged brings HP and MP back within their limits after the buffs that set those have
// changed. Port of client/Character.java enforceMaxHpMp.
func (s *session) poolsChanged(maxHP, maxMP int32) {
	me := s.player
	if hp, mp := me.maxPools(); hp == maxHP && mp == maxMP {
		return
	}
	hp, mp := me.Char.HP, me.Char.MP
	me.clampPools()
	var changed []statValue
	if me.Char.HP != hp {
		changed = append(changed, statValue{character.StatHP, me.Char.HP})
	}
	if me.Char.MP != mp {
		changed = append(changed, statValue{character.StatMP, me.Char.MP})
	}
	if len(changed) > 0 {
		s.send(statChanged(me, true, changed...))
	}
}

// buffsGone does what the end of buffs with these stats does. Port of the end of
// client/Character.java deregisterBuffStats.
func (s *session) buffsGone(gone []buffStat) {
	if slices.Contains(gone, buffSummon) {
		if _, still := s.player.buffValue(buffSummon); !still {
			s.removeSummons(false)
		}
	}
	if slices.Contains(gone, buffPuppet) {
		if _, still := s.player.buffValue(buffPuppet); !still {
			s.removeSummons(true)
		}
	}
}

// cancelStat ends the buffs that give a stat. Port of client/Character.java
// cancelEffectFromBuffStat and cancelBuffStats.
func (s *session) cancelStat(stat buffStat) {
	s.cancelBuffs(func(b *buff) bool { _, ok := b.value(stat); return ok })
}

// setBuffValue changes what a buff that is in effect gives of a stat, and returns the time it
// has left. Port of client/Character.java setBuffedValue.
func (s *session) setBuffValue(stat buffStat, v int32) (time.Duration, bool) {
	b := s.player.best(stat)
	if b == nil {
		return 0, false
	}
	b.stats = slices.Clone(b.stats)
	for i := range b.stats {
		if b.stats[i].stat == stat {
			b.stats[i].value = v
		}
	}
	s.srv.publish(s.player)
	return b.ends.Sub(s.srv.now()), true
}
