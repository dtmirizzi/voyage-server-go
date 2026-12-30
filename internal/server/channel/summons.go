package channel

import (
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/movement"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Casting summons and puppets, and showing them. A summon lasts as long as its buff, see
// buffsGone. Port of server/maps/Summon.java, and of the summons in server/StatEffect.java
// applyTo and in server/maps/MapleMap.java addPlayer and removePlayer.
//
// That monsters go for a puppet is in puppets.go. Not ported: what a summon's hit does to a
// monster besides damage.

// shownSummon is what the others see of a summon.
type shownSummon struct {
	oid, skill, level int32
	at                movement.Position
	movement          int
}

func (c *summon) shown() shownSummon { return shownSummon{c.oid, c.skill, c.level, c.at, c.moves} }

func isPuppet(skill int32) bool {
	return skill == 3111002 || skill == 3211002 || skill == 13111004
}

// stationary is the port of server/maps/Summon.java isStationary.
func stationary(skill int32) bool { return isPuppet(skill) || skill == 5211001 }

// Port of tools/PacketCreator.java spawnSummon.
func spawnSummon(owner int32, c shownSummon, animated bool) *packet.Writer {
	w := ints(opcodes.Send_SPAWN_SPECIAL_MAPOBJECT, owner, c.oid, c.skill)
	w.WriteByteInt(0x0A)
	w.WriteByteInt(int(c.level))
	w.WritePos(packet.Point{X: c.at.X, Y: c.at.Y})
	w.WriteByteInt(int(c.at.Stance))
	w.WriteShort(0)
	w.WriteByteInt(c.movement)
	assist := 1
	switch {
	case isPuppet(c.skill):
		assist = 0
	case c.skill == skillBeholder:
		assist = 2
	}
	w.WriteByteInt(assist)
	w.WriteBool(!animated)
	return w
}

// Port of tools/PacketCreator.java removeSummon, animated.
func removeSummon(owner, oid int32) *packet.Writer {
	w := ints(opcodes.Send_REMOVE_SPECIAL_MAPOBJECT, owner, oid)
	w.WriteByteInt(4)
	return w
}

// newObjectID numbers a new object of the player's map, 0 if it has none.
func (s *session) newObjectID() int32 {
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	f := s.srv.fields[s.player.field()]
	if f == nil {
		return 0
	}
	f.lastID++
	return f.lastID
}

// toWitnesses sends to the player and to those on its map who can see it.
func (s *session) toWitnesses(w *packet.Writer) {
	s.send(w)
	s.showBuffToOthers(w)
}

// summon puts a summon on the map in the place of one of the same skill.
func (s *session) summon(skill, level int32, at packet.Point, moves int, hp int32) {
	me := s.player
	c := &summon{oid: s.newObjectID(), skill: skill, level: level, hp: hp, moves: moves,
		at: movement.Position{X: int32(at.X), Y: int32(at.Y)}}
	if skill == skillBeholder {
		c.hp++
	}
	me.misc.summons = append(slices.DeleteFunc(me.misc.summons, func(o *summon) bool { return o.skill == skill }), c)
	s.srv.publish(me)
	s.toWitnesses(spawnSummon(me.Char.ID, c.shown(), true))
	if slices.Contains(puppetBuffs, skill) {
		s.srv.puppetsChanged(me, me.member)
	}
}

// removeSummons takes the puppets, or all the others, off the map.
func (s *session) removeSummons(puppets bool) {
	me := s.player
	hadPuppet := slices.ContainsFunc(me.misc.summons, func(c *summon) bool { return slices.Contains(puppetBuffs, c.skill) })
	me.misc.summons = slices.DeleteFunc(me.misc.summons, func(c *summon) bool {
		if stationary(c.skill) != puppets {
			return false
		}
		s.toWitnesses(removeSummon(me.Char.ID, c.oid))
		return true
	})
	s.srv.publish(me)
	if hadPuppet && !slices.ContainsFunc(me.misc.summons, func(c *summon) bool { return slices.Contains(puppetBuffs, c.skill) }) {
		s.srv.puppetsChanged(me, nil)
	}
}

// moveSummons takes the summons along to another map: a puppet stays behind and its buff
// ends, the others appear where the player does. The new map must be loaded.
func (s *session) moveSummons(at packet.Point) {
	me := s.player
	for _, c := range me.misc.summons {
		c.oid = s.newObjectID()
		c.at = movement.Position{X: int32(at.X), Y: int32(at.Y)}
	}
}

// showSummons shows one who enters a map the summons on it, and the others the summons it
// brings. srv.mu must be held.
func (srv *Server) showSummons(p *Player) {
	mine := p.member.now.Load()
	for _, c := range mine.summons {
		w := spawnSummon(p.Char.ID, c, true)
		p.send(w)
		srv.witnesses(p, func(o *member, _ *view) { o.send(w) })
	}
	srv.othersOnMap(p, func(o *member, v *view) {
		if v.hidden && p.member.gmLevel.Load() <= 1 {
			return
		}
		for _, c := range v.summons {
			p.send(spawnSummon(o.id, c, false))
		}
	})
}
