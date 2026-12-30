package channel

import (
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Mystic Doors and parties: the doors the party window lists, and what happens to the doors
// when someone comes into a party or goes out of one.

// partyDoorInfo is the town end of a member's door, as the party window lists it.
type partyDoorInfo struct {
	town, area int32
	at         packet.Point // of the town portal the door was opened to
}

func (d *door) listed() partyDoorInfo {
	return partyDoorInfo{town: d.town.mapID, area: d.area.mapID, at: d.townAt}
}

// listDoor puts a player's door in its party's list, or with nil takes it off, and sends the
// party the list. srv.mu must not be held.
// Port of client/Character.java applyPartyDoor and removePartyDoor.
func (srv *Server) listDoor(world int, owner int32, info *partyDoorInfo) {
	hub := srv.social()
	hub.mu.Lock()
	party := hub.parties[hub.partyByChar[owner]]
	if party == nil {
		hub.mu.Unlock()
		return
	}
	if info == nil {
		delete(party.doors, owner)
	} else {
		if party.doors == nil {
			party.doors = make(map[int32]partyDoorInfo)
		}
		party.doors[owner] = *info
	}
	snap := party.clone()
	hub.mu.Unlock()
	for _, m := range srv.onlineMembersByIDs(world, snap.memberIDs()) {
		m.send(updatePartyPacket(m.channel, snap, partyOpSilentUpdate, partyMember{}))
	}
}

// unlistDoor takes the door of one who went out of the party of member off its list. The
// party has the list already, so nothing is sent.
// Port of client/Character.java removePartyDoor(Party).
func (srv *Server) unlistDoor(member, owner int32) {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if p := hub.parties[hub.partyByChar[member]]; p != nil {
		delete(p.doors, owner)
	}
}

// partyDoorsChanged moves and shows the doors after a party changed. members are those in
// it now, in the order they joined, or those left of a party that disbanded. leaver is who
// went out of it, or 0 when someone came in. srv.mu must not be held.
//
// Port of client/Character.java partyOperationUpdate and updatePartyTownDoors. As there, the
// party window keeps the place the door was first opened to, and only the way out of the
// area moves to the portal of the owner's new slot.
func (srv *Server) partyDoorsChanged(world int, members []int32, leaver int32, disbanded bool) {
	changed := slices.Clone(members)
	if leaver != 0 {
		changed = append(changed, leaver)
	}
	srv.partyChanged(world, changed)
	party := members // whose party the clients think they are in
	if disbanded {
		party = nil
	}
	srv.mu.Lock()
	var doors []*door // of the members, in their order
	for _, id := range members {
		if d := srv.doorOf(world, id); d != nil {
			doors = append(doors, d)
		}
	}
	var left *door
	if leaver != 0 {
		left = srv.doorOf(world, leaver)
	}
	srv.mu.Unlock()

	if leaver == 0 {
		for _, d := range doors {
			if info, listed := srv.listedDoor(d.owner); !listed || info != d.listed() {
				info = d.listed()
				srv.listDoor(world, d.owner, &info)
			}
		}
	} else if len(members) > 0 {
		srv.unlistDoor(members[0], leaver)
	}
	for _, d := range doors {
		srv.moveDoor(d, max(slices.Index(party, d.owner), 0))
	}

	srv.mu.Lock()
	defer srv.mu.Unlock()
	// destroy takes the town end of a door from someone, and its line in the party window.
	destroy := func(m *member, d *door) {
		if !d.onTown(m) {
			return
		}
		if party != nil && slices.Contains(party, m.id) {
			slot := slices.Index(party, d.owner)
			if slot < 0 {
				slot = len(party)
			}
			if slot < doorMostSlots {
				m.send(partyDoor(slot, noMap, noMap, packet.Point{}))
			}
		}
		m.send(ints(opcodes.Send_SPAWN_PORTAL, noMap, noMap))
	}
	var online []*member
	for _, id := range members {
		if m := srv.player(world, id); m != nil {
			online = append(online, m)
		}
	}
	for _, d := range doors {
		for _, m := range online {
			destroy(m, d)
		}
	}
	if left != nil {
		for _, m := range online {
			destroy(m, left)
		}
	}
	for _, d := range doors {
		for _, m := range online {
			if d.onTown(m) && slices.Contains(srv.doors, d) {
				d.show(m, d.town, party, true)
			}
		}
	}

	if leaver == 0 {
		return
	}
	out := srv.player(world, leaver)
	if out == nil {
		return
	}
	gone := func(d *door) {
		if d.onTown(out) {
			out.send(ints(opcodes.Send_SPAWN_PORTAL, noMap, noMap))
		}
	}
	for _, d := range doors {
		gone(d)
	}
	if left != nil {
		gone(left)
		srv.mu.Unlock()
		srv.moveDoor(left, 0)
		srv.mu.Lock()
		if left.onTown(out) && slices.Contains(srv.doors, left) {
			left.show(out, left.town, nil, true)
		}
	}
}

// listedDoor returns the door a player has in its party's list.
func (srv *Server) listedDoor(owner int32) (partyDoorInfo, bool) {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if p := hub.parties[hub.partyByChar[owner]]; p != nil {
		info, ok := p.doors[owner]
		return info, ok
	}
	return partyDoorInfo{}, false
}

// onTown reports whether someone is on the town map of a door.
func (d *door) onTown(m *member) bool {
	v := m.now.Load()
	return m.world == d.town.world && m.channel == d.town.channel && v.mapID == d.town.mapID && v.instance == d.town.instance
}

// moveDoor gives a door the town portal of a slot, or the first one if the town has none for
// it. srv.mu must not be held, as the town may have to be read.
// Port of server/maps/Door.java updateDoorPortal and MapleMap.java getDoorPortal.
func (srv *Server) moveDoor(d *door, slot int) {
	to, err := srv.maps.Map(d.town.mapID)
	if err != nil || to == nil {
		return
	}
	town := mapData(to)
	portal := town.PortalByID(firstDoorPortal + slot)
	if portal == nil {
		if portal = town.PortalByID(firstDoorPortal); portal == nil {
			return
		}
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	d.portal, d.linkAt = int32(portal.ID), packet.Point{X: int32(portal.Pos.X), Y: int32(portal.Pos.Y)}
}
