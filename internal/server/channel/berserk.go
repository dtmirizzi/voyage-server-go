package channel

import (
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// A Dark Knight whose HP is under its Berserk skill's share is shown with an aura.
// Port of client/Character.java checkBerserk, and of showOwnBerserk and showBerserk of
// tools/PacketCreator.java.

const skillBerserk = 1320006 // DarkKnight.BERSERK

// checkBerserk looks at the HP again, and starts showing what it finds every 3 seconds,
// from 5 seconds on.
func (s *session) checkBerserk() {
	me := s.player
	if t := me.misc.berserkTimer; t != nil {
		t.Stop()
		me.misc.berserkTimer = nil
	}
	if me.Char.Job != character.DarkKnight {
		return
	}
	skill, _ := me.Char.Skills.Get(skillBerserk)
	if skill.Level <= 0 {
		return
	}
	maxHP, _ := me.maxPools()
	berserk := me.Char.HP*100/max(maxHP, 1) < s.skillEffect(skillBerserk).X
	if berserk != me.misc.berserk {
		me.misc.berserk = berserk
		s.srv.publish(me) // for those who come later
	}
	me.misc.berserkRun++
	s.showBerserkIn(5*time.Second, me.misc.berserkRun, int(skill.Level))
}

func (s *session) showBerserkIn(wait time.Duration, run, level int) {
	s.player.misc.berserkTimer = s.laterFor(wait, func() {
		me := s.player
		if me.misc.berserkRun != run {
			return
		}
		own := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
		writeBerserk(own, level, me.misc.berserk)
		s.send(own)
		shown := ints(opcodes.Send_SHOW_FOREIGN_EFFECT, me.Char.ID)
		writeBerserk(shown, level, me.misc.berserk)
		s.srv.mu.Lock()
		s.srv.witnesses(me, func(o *member, _ *view) { o.send(shown) })
		s.srv.mu.Unlock()
		s.showBerserkIn(3*time.Second, run, level)
	})
}

func writeBerserk(w *packet.Writer, level int, on bool) {
	w.WriteByteInt(1)
	w.WriteInt(skillBerserk)
	w.WriteByteInt(0xA9)
	w.WriteByteInt(level)
	w.WriteBool(on)
}
