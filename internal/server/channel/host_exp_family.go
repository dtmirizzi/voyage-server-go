package channel

import (
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Family reputation for kills and level-ups.
// Port of client/FamilyEntry.java giveReputationToSenior and gainReputation.

const familyRepPerLevelUp = 200 // FAMILY_REP_PER_LEVELUP

// giveFamilyRep gives the senior of a character, and the senior's senior, reputation, and
// returns the senior, or 0 if it has none. A senior of a lower level gets half. srv.mu must
// not be held.
func (srv *Server) giveFamilyRep(world int, character, level, gain int32) (seniorID int32) {
	hub := srv.social()
	type gained struct {
		to     int32
		amount int32
	}
	var told []gained
	name := ""
	func() {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		e := hub.familyByChar[character]
		if e == nil {
			return
		}
		e.level, name = level, e.name
		f := hub.families[e.familyID]
		if f == nil {
			return
		}
		senior := f.entries[e.seniorID]
		if senior == nil {
			return
		}
		seniorID = senior.charID
		if senior.level < level && gain > 0 {
			gain /= 2
		}
		add := func(x *socialFamilyEntry) {
			x.reputation += gain
			x.todayRep += gain
			if gain > 0 {
				x.totalRep += gain
			}
			told = append(told, gained{x.charID, gain})
		}
		add(senior)
		if gain > 0 {
			e.repsToSenior += gain
		}
		if above := f.entries[senior.seniorID]; above != nil {
			add(above)
		}
	}()
	for _, g := range told {
		if m, _ := srv.findOnlineByID(world, g.to); m != nil {
			m.send(familyRepGain(g.amount, name))
		}
	}
	return seniorID
}

// familyRepReward is Monster.java giveFamilyRep, once the lock is free.
func (srv *Server) familyRepReward(o *member, level int32, gain int) reward {
	if gain == 0 {
		return reward{}
	}
	return reward{after: func() { srv.giveFamilyRep(o.world, o.id, level, int32(gain)) }}
}

// familyRepGain is the port of tools/PacketCreator.java sendGainRep.
func familyRepGain(gain int32, from string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FAMILY_REP_GAIN)
	w.WriteInt(gain)
	w.WriteMapleString(from)
	return w
}
