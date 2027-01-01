package channel

import (
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Monsters go for a puppet that stands near them: its owner controls them, and its client
// leads them to it.
//
// Port of the puppet parts of server/life/Monster.java (isPuppetInVicinity,
// aggroAddPuppet, aggroRemovePuppet, aggroUpdatePuppetController and
// aggroUpdatePuppetVisibility) and of server/StatEffect.java's BuffStat.PUPPET.

// puppetBuffs are the summons whose buff is BuffStat.PUPPET.
var puppetBuffs = []int32{3111002, 3211002, 13111004, 5211001, 5220002}

// puppetReach is how near a puppet must be, as the square of the distance.
const puppetReach = 177777

// puppetOf returns the puppet of a player that stands near a monster. srv.mu must be held.
func puppetOf(f *field, m *mob, o *member) (shownSummon, bool) {
	v := o.now.Load()
	if v.mapID != f.key.mapID || v.instance != f.key.instance {
		return shownSummon{}, false
	}
	for _, c := range v.summons {
		if !slices.Contains(puppetBuffs, c.skill) {
			continue
		}
		dx, dy := int64(c.at.X-m.at.X), int64(c.at.Y-m.at.Y)
		return c, dx*dx+dy*dy < puppetReach
	}
	return shownSummon{}, false
}

func nearPuppet(f *field, m *mob, o *member) bool {
	_, near := puppetOf(f, m, o)
	return near
}

// puppetsChanged has every monster of the player's map look for a puppet again. owner is
// who has just put one down, nil when one was taken away. srv.mu must not be held.
func (srv *Server) puppetsChanged(p *Player, owner *member) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f := srv.fields[p.field()]
	if f == nil {
		return
	}
	for _, m := range f.mobs {
		srv.seekPuppet(f, m, owner)
		if m.angry {
			srv.showPuppet(f, m)
		}
	}
}

// seekPuppet is aggroUpdatePuppetController. srv.mu must be held.
func (srv *Server) seekPuppet(f *field, m *mob, owner *member) {
	if m.fake {
		return
	}
	update := false
	if cur := m.controller; cur != nil && !cur.now.Load().dead {
		if nearPuppet(f, m, cur) {
			return
		}
	} else {
		update = true
	}
	next := owner
	if next == nil || !nearPuppet(f, m, next) {
		srv.onField(f.key, func(o *member, v *view) {
			if (next == nil || !nearPuppet(f, m, next)) && !v.hidden && nearPuppet(f, m, o) {
				next = o
			}
		})
		if next == nil || !nearPuppet(f, m, next) {
			if update && (m.controller == nil || m.controller.now.Load().dead) {
				m.release()
				srv.giveMob(f, m)
			}
			return
		}
	} else if m.controller == next {
		srv.showPuppet(f, m)
	}
	if m.controller != next {
		m.control(next, m.angry)
		srv.showPuppet(f, m)
	}
}

// showPuppet makes the controller's client lead its monsters to its puppet, by showing
// them anew. srv.mu must be held.
func (srv *Server) showPuppet(f *field, m *mob) {
	by := m.controller
	if by == nil {
		return
	}
	puppet, near := puppetOf(f, m, by)
	if !near {
		if m.puppeted {
			m.puppeted = false
			by.send(stopControl(m.oid))
			by.send(controlMob(m))
		}
		return
	}
	var led []*mob
	for _, o := range f.mobs {
		if o.controller == by {
			if _, near := puppetOf(f, o, by); near {
				o.puppeted = true
				led = append(led, o)
				by.send(stopControl(o.oid))
			}
		}
	}
	by.send(hideSummon(by.id, puppet.oid))
	for _, o := range led {
		by.send(controlMob(o))
	}
	by.send(spawnSummon(by.id, puppet, false))
}

// hideSummon is removeSummon of tools/PacketCreator.java, not animated.
func hideSummon(owner, oid int32) *packet.Writer {
	w := ints(opcodes.Send_REMOVE_SPECIAL_MAPOBJECT, owner, oid)
	w.WriteByteInt(1)
	return w
}
