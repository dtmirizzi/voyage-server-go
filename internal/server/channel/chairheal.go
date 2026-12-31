package channel

// What USE_CHAIR_EXTRAHEAL does on a map's seat for who has the Chair Mastery skill: its buff,
// and HP and MP on top. Port of client/Character.java registerChairBuff, unregisterChairBuff,
// getChairTaskIntervalRate and startChairTask.

import (
	"math"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// mapChair is the Map Chair skill of the player's kind.
func (p *Player) mapChair() int32 {
	switch p.Char.Job.Type() {
	case 0:
		return 100
	case 1:
		return 10000100
	default:
		return 20000100
	}
}

// writeChairMask is writeLongMaskChair of tools/PacketCreator.java.
func writeChairMask(w *packet.Writer) {
	w.WriteInt(0)
	w.WriteInt(262144)
	w.WriteLong(0)
}

// Port of giveForeignChairSkillEffect.
func foreignChairShown(charID int32) *packet.Writer {
	w := ints(opcodes.Send_GIVE_FOREIGN_BUFF, charID)
	writeChairMask(w)
	w.WriteShort(0)
	w.WriteShort(0)
	w.WriteShort(100)
	w.WriteShort(1)
	w.WriteShort(0)
	w.WriteShort(900)
	for range 7 {
		w.WriteByteInt(0)
	}
	return w
}

// Port of cancelForeignChairSkillEffect.
func foreignChairGone(charID int32) *packet.Writer {
	w := ints(opcodes.Send_CANCEL_FOREIGN_BUFF, charID)
	writeChairMask(w)
	return w
}

// registerChairBuff gives the buff of a seat, and reports whether the player has it.
func (s *session) registerChairBuff() bool {
	if !s.srv.cfg.game().UseChairExtraHeal {
		return false
	}
	id := s.player.mapChair()
	skill, _ := s.player.Char.Skills.Get(id)
	if skill.Level <= 0 {
		return false
	}
	s.npcTalk().ApplySkillEffect(id, int32(skill.Level))
	return true
}

// unregisterChairBuff takes it away, and reports whether there was one.
func (s *session) unregisterChairBuff() bool {
	if !s.srv.cfg.game().UseChairExtraHeal {
		return false
	}
	id := s.player.mapChair()
	had := slices.ContainsFunc(s.player.buffs, func(b *buff) bool { return b.source == id })
	if had {
		s.cancelBuffs(func(b *buff) bool { return b.source == id })
	}
	return had
}

// chairInterval is how often a chair heals, and how much HP and MP, for these pools: all of
// the greater one within CHAIR_EXTRA_HEAL_MAX_DELAY.
func chairInterval(maxHP, maxMP, multiplier, maxDelay int32) (every time.Duration, hp, mp int32) {
	toHeal := float32(max(maxHP, maxMP))
	longest := float32(maxDelay * 1000)
	rate, low, high, mid := int32(0), int32(1), 256*multiplier-1, int32(1)
	for low < high {
		mid = int32(float64(low+high) * 0.94)
		procs := toHeal / float32(mid)
		next := longest / procs
		rate = int32(next)
		if next < 420 {
			low = int32(1.2 * float64(mid))
		} else if next > 5000 {
			high = int32(0.8 * float64(mid))
		} else {
			break
		}
	}
	procs := longest / float32(rate)
	if maxHP > maxMP {
		return time.Duration(rate) * time.Millisecond, mid, int32(math.Ceil(float64(float32(maxMP) / procs)))
	}
	return time.Duration(rate) * time.Millisecond, int32(math.Ceil(float64(float32(maxHP) / procs))), mid
}

// healOnChair heals for as long as the chair's buff lasts, or until both pools are full.
func (s *session) healOnChair(b *buff) {
	game := s.srv.cfg.game()
	me, multiplier := s.player, max(game.ChairExtraHealMultiplier, 1)
	maxHP, maxMP := me.maxPools()
	every, _, _ := chairInterval(maxHP, maxMP, multiplier, game.ChairExtraHealMaxDelay)
	if every <= 0 {
		return
	}
	full := false
	s.every(b, every, func() {
		if full {
			return
		}
		maxHP, maxMP := me.maxPools()
		_, hp, mp := chairInterval(maxHP, maxMP, multiplier, game.ChairExtraHealMaxDelay)
		if me.Char.HP < maxHP {
			heal := int8(hp / multiplier)
			s.send(showOwnRecovery(heal))
			s.showOthers(showRecovery(me.Char.ID, heal))
		} else if me.Char.MP >= maxMP {
			full = true
		}
		s.changePools(hp, mp)
	})
}
