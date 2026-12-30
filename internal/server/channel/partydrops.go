package channel

import (
	"math"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Parties and what lies on the ground: who may take a drop, what a change of party does to
// drops, and the split of mesos.

// claim reports whether a player may take a drop. party is the id of its party and members
// those in it, none for a player without. A drop of one of them becomes the party's, and one
// that its owner comes back to follows it. srv.mu must be held.
// Port of server/maps/MapItem.java canBePickedBy.
func (d *drop) claim(player, party int32, members []int32, free bool) bool {
	switch {
	case d.owner <= 0 || free:
		return true
	case d.party <= 0:
		if player == d.owner {
			return true
		}
		if slices.Contains(members, d.owner) {
			d.party = party
			return true
		}
	case party == d.party:
		return true
	case player == d.owner:
		d.party = party
		return true
	}
	return false
}

// clientOwner is the owner that the client is told of: the party, if there is one.
// Port of MapItem.java getClientsideOwnerId.
func (d *drop) clientOwner() int32 {
	if d.party > 0 {
		return d.party
	}
	return d.owner
}

// partyChanged brings the drops on the ground up to date after players joined or left
// parties. ids are those that the change is about. srv.mu must not be held.
// Port of the drops part of client/Character.java partyOperationUpdate, and of
// updatePlayerItemDropsToParty and updatePartyItemDropsToNewcomer in server/maps/MapleMap.java.
func (srv *Server) partyChanged(world int, ids []int32) {
	parties := make(map[int32]int32, len(ids))
	for _, id := range ids {
		parties[id] = srv.partyOf(id)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, id := range ids {
		c := srv.player(world, id)
		if c == nil || c.party.Swap(parties[id]) == parties[id] {
			continue
		}
		party := parties[id]
		var others []*member // the party it is in now, or those it left
		for _, o := range ids {
			if m := srv.player(world, o); m != nil && o != id {
				others = append(others, m)
			}
		}
		if party > 0 {
			others = nil
			for _, m := range srv.players {
				if m.world == world && m.party.Load() == party {
					others = append(others, m)
				}
			}
		}
		at := c.now.Load()
		for key, f := range srv.fields {
			if key.world != world || key.channel != c.channel {
				continue
			}
			here := func(m *member) bool {
				v := m.now.Load()
				return m.channel == key.channel && v.mapID == key.mapID && v.instance == key.instance
			}
			for _, d := range f.drops {
				switch {
				case d.owner == id:
					d.party = party
					for _, m := range others {
						if here(m) {
							srv.reshow(f, d, m, party > 0)
						}
					}
					if party <= 0 && here(c) {
						srv.reshow(f, d, c, true)
					}
				case party > 0 && d.party == party && key.mapID == at.mapID && key.instance == at.instance:
					srv.reshow(f, d, c, true)
				}
			}
		}
	}
}

// reshow takes a drop from someone's sight and puts it back, with or without it being its
// own. One that only a quest needs comes back only if it needs it. srv.mu must be held.
func (srv *Server) reshow(f *field, d *drop, o *member, own bool) {
	o.send(dropRemoved(d.oid, 1, 0))
	update := dropUpdated(d, own, !d.freeAfterTime(srv.now()))
	if d.quest <= 0 {
		o.send(update)
		return
	}
	o.session.post(func(p *Player) {
		if p.session.needs(d.quest, d.id) {
			p.send(update)
		}
	})
}

// dropUpdated is the port of tools/PacketCreator.java updateMapItemObject. owned is that
// the time in which only the owner may take it runs.
func dropUpdated(d *drop, own, owned bool) *packet.Writer {
	owner := int32(-1)
	if own {
		owner = 0
	}
	kind := 2
	if owned {
		kind = d.kind
	}
	w := packet.NewOpcodeWriter(opcodes.Send_DROP_ITEM_FROM_MAPOBJECT)
	w.WriteByteInt(2)
	w.WriteInt(d.oid)
	w.WriteBool(d.item == nil)
	w.WriteInt(d.id)
	w.WriteInt(owner)
	w.WriteByteInt(kind)
	w.WritePos(d.at)
	w.WriteInt(owner)
	if d.item != nil {
		w.WriteLong(fileTime(d.expires))
	}
	w.WriteBool(!d.byPlayer)
	return w
}

// takeMeso gives the mesos of a drop to the player, or splits them among its party on the
// map. Port of the meso part of client/Character.java pickupItem.
func (s *session) takeMeso(mesos int32) {
	srv, me := s.srv, s.player
	var mates []*member
	if party := srv.party(me.Char.ID); party != nil {
		srv.mu.Lock()
		mates = srv.onSameMap(me.member, party)
		srv.mu.Unlock()
	}
	if len(mates) == 0 {
		s.addMeso(mesos, true, true)
		return
	}
	share := mesos / int32(min(len(mates), math.MaxInt32))
	for _, m := range mates {
		if m == me.member {
			s.addMeso(share, true, true)
			continue
		}
		m.session.post(func(p *Player) { p.session.addMeso(share, true, true) })
	}
}
