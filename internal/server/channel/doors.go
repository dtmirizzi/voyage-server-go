package channel

import (
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Mystic Doors: one stands where a priest cast it and leads to a door portal of the nearest
// town, and back. Only its owner and that one's party can use it.
//
// They come from a skill, see castDoor in skills.go.
//
// What a change of party does to them is in groups_doors.go.

const (
	firstDoorPortal = 0x80 // of a town; each member of a party has the next one
	doorReach       = 42   // how far above the ground a door can be
	doorOpens       = 3 * time.Second
	doorMostSlots   = 6 // the client can't have a party door beyond

	specialEffectPortal = 7
	blockedNotAllowed   = 6
)

// Why a door can't be opened, as the player is told.
const (
	doorOnSlope  = "Mystic Door cannot be cast on a slope, try elsewhere."
	doorNoPortal = "There are no door portals available for the town at this moment. Try again later."
)

// door is a Mystic Door, both ends of it. Port of server/maps/Door.java and DoorObject.java.
// Only portal and linkAt change, under Server.mu, which guards the list of them too.
type door struct {
	owner      int32
	area, town fieldKey
	at, townAt packet.Point
	portal     int32        // the one in town
	linkAt     packet.Point // where that one is, for the area's end
	opened     time.Time
}

// party returns the ids of a player's party in the order they joined, or nil if it has none.
// srv.mu must not be held.
func (srv *Server) party(id int32) []int32 {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if p := hub.parties[hub.partyByChar[id]]; p != nil {
		return p.memberIDs()
	}
	return nil
}

// doorOf returns a player's door, or nil. srv.mu must be held.
func (srv *Server) doorOf(world int, owner int32) *door {
	for _, d := range srv.doors {
		if d.owner == owner && d.area.world == world {
			return d
		}
	}
	return nil
}

// openDoor puts a door where the player is, in place of the one it had. If it can't, it
// returns what to tell the player. On a map without doors it does nothing.
// Port of the Mystic Door in server/StatEffect.java applyTo and of the constructor of
// server/maps/Door.java, with USE_ENFORCE_MDOOR_POSITION off as in config.yaml.
func (s *session) openDoor() (problem string) {
	srv, me := s.srv, s.player
	m := mapData(me.Map)
	if m == nil || m.HasFieldLimit(gamemap.FieldLimitDoor) {
		return ""
	}
	at := data.Point{X: int(me.Position.X), Y: int(me.Position.Y)}
	if fh := m.FindFootholdBelow(data.Point{X: at.X, Y: at.Y - 6}); fh != nil && fh.Y1 != 0 {
		at.Y = fh.Y1
	} else if below, ok := m.CalcPointBelow(data.Point{X: at.X, Y: at.Y - 14}); ok {
		at.Y = below.Y - 1
	}
	if below, ok := m.CalcPointBelow(at); !ok || below.Y-at.Y > doorReach {
		return doorOnSlope
	}
	to, err := srv.maps.Map(int32(m.ReturnMap))
	if err != nil || to == nil {
		return doorNoPortal
	}
	party, town := srv.party(me.Char.ID), mapData(to)
	portal := town.PortalByID(firstDoorPortal + max(slices.Index(party, me.Char.ID), 0))
	if portal == nil {
		if portal = town.PortalByID(firstDoorPortal); portal == nil {
			return doorNoPortal
		}
	}
	d := &door{
		owner: me.Char.ID, area: me.field(), town: fieldKey{me.world, me.channel, to.ID(), 0},
		at: packet.Point{X: int32(at.X), Y: int32(at.Y)}, portal: int32(portal.ID),
		townAt: packet.Point{X: int32(portal.Pos.X), Y: int32(portal.Pos.Y)}, opened: srv.now(),
	}
	d.linkAt = d.townAt
	info := d.listed()
	srv.listDoor(me.world, d.owner, &info) // before it is shown, as in Java
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if old := srv.doorOf(me.world, d.owner); old != nil {
		srv.removeDoor(old, party)
	}
	srv.doors = append(srv.doors, d)
	for _, key := range []fieldKey{d.area, d.town} {
		srv.onField(key, func(o *member, _ *view) { d.show(o, key, party, false) })
	}
	return ""
}

// closeDoor takes a player's door away, once it has opened for good: a client crashes if it
// goes before. srv.mu must not be held.
// Port of server/maps/Door.java attemptRemoveDoor.
func (srv *Server) closeDoor(p *Player) {
	srv.mu.Lock()
	d := srv.doorOf(p.world, p.Char.ID)
	srv.mu.Unlock()
	if d == nil {
		return
	}
	party := srv.party(d.owner)
	world, owner := p.world, d.owner
	remove := func() {
		removed := func() bool {
			srv.mu.Lock()
			defer srv.mu.Unlock()
			return srv.removeDoor(d, party)
		}()
		if removed {
			srv.listDoor(world, owner, nil)
		}
	}
	if wait := doorOpens - srv.now().Sub(d.opened); wait > 0 {
		srv.after(wait, remove)
		return
	}
	remove()
}

// removeDoor takes a door away, unless it is gone, and reports whether it did. srv.mu must
// be held.
// Port of server/maps/Door.java broadcastRemoveDoor.
func (srv *Server) removeDoor(d *door, party []int32) bool {
	i := slices.Index(srv.doors, d)
	if i < 0 {
		return false
	}
	srv.doors = slices.Delete(srv.doors, i, i+1)
	hide := func(key fieldKey, w *packet.Writer) {
		srv.onField(key, func(o *member, _ *view) {
			if slot := slices.Index(party, d.owner); slot >= 0 && slot < doorMostSlots && slices.Contains(party, o.id) {
				o.send(partyDoor(slot, noMap, noMap, packet.Point{}))
			}
			o.send(w)
		})
	}
	gone := packet.NewOpcodeWriter(opcodes.Send_REMOVE_DOOR)
	gone.WriteByteInt(0)
	gone.WriteInt(d.owner)
	hide(d.area, gone)
	hide(d.town, ints(opcodes.Send_SPAWN_PORTAL, noMap, noMap))
	return true
}

// show shows someone the end of a door on the map key. party is that of the owner, and
// opened is false for a door that is just being cast.
// Port of server/maps/DoorObject.java sendSpawnData and sendPartyDoor.
func (d *door) show(o *member, key fieldKey, party []int32, opened bool) {
	if slot := slices.Index(party, d.owner); slot >= 0 && slot < doorMostSlots && slices.Contains(party, o.id) {
		at := d.townAt
		if key != d.town {
			at = d.linkAt
		}
		o.send(partyDoor(slot, d.town.mapID, d.area.mapID, at))
	}
	if key == d.town {
		o.send(portalShown(d.town.mapID, d.area.mapID, d.at))
		return
	}
	o.send(portalShown(d.area.mapID, d.town.mapID, d.linkAt))
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_DOOR)
	w.WriteBool(opened)
	w.WriteInt(d.owner)
	w.WritePos(d.at)
	o.send(w)
}

// showDoors shows a player who entered a map the doors there. srv.mu must be held, so what
// needs the parties is left to the player's session.
func (srv *Server) showDoors(p *Player) {
	key := p.field()
	for _, d := range srv.doors {
		if d.area != key && d.town != key {
			continue
		}
		p.session.post(func(p *Player) {
			party := srv.party(d.owner)
			srv.mu.Lock()
			defer srv.mu.Unlock()
			if p.field() == key && slices.Contains(srv.doors, d) { // both may be gone by now
				d.show(p.member, key, party, true)
			}
		})
	}
}

// handleUseDoor takes the player through a door. In a party one comes out at the door, and
// alone at the town's portal.
// Port of net/server/channel/handlers/DoorHandler.java and server/maps/DoorObject.java warp.
func (s *session) handleUseDoor(p *packet.Reader) error {
	owner := p.ReadInt()
	p.Skip(1) // from the town, which the map tells too
	srv, me := s.srv, s.player
	key := me.field()
	srv.mu.Lock()
	d := srv.doorOf(me.world, owner)
	if d != nil {
		now := *d // the party may move it
		d = &now
	}
	srv.mu.Unlock()
	party := srv.party(me.Char.ID)
	if d == nil || d.area != key && d.town != key || owner != me.Char.ID && !slices.Contains(party, owner) {
		s.send(blockedMap(blockedNotAllowed))
		s.send(chat.EnableActions())
		return nil
	}
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	w.WriteByteInt(specialEffectPortal)
	s.send(w)
	var err error
	switch {
	case d.town == key:
		err = s.changeMapAt(d.area.mapID, d.at)
	case party == nil:
		err = s.changeMap(d.town.mapID, func(m *gamemap.Map) *gamemap.Portal { return m.PortalByID(int(d.portal)) })
	default:
		err = s.changeMapAt(d.town.mapID, d.linkAt)
	}
	if err != nil {
		s.send(chat.EnableActions())
	}
	return err
}

// Port of tools/PacketCreator.java spawnPortal.
func portalShown(from, to int32, at packet.Point) *packet.Writer {
	w := ints(opcodes.Send_SPAWN_PORTAL, from, to)
	w.WritePos(at)
	return w
}

// Port of tools/PacketCreator.java partyPortal.
func partyDoor(slot int, town, area int32, at packet.Point) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PARTY_OPERATION)
	w.WriteByteInt(0x25)
	w.WriteByteInt(slot)
	w.WriteInt(town)
	w.WriteInt(area)
	w.WritePos(at)
	return w
}
