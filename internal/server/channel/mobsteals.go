package channel

import (
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// loseItem is an item that a monster's blow knocks out of the bag: each of the x tries does
// so with a chance of prop percent. Port of server/life/LifeFactory.java loseItem.
type loseItem struct {
	id, prop, x int32
}

// knockOutItems has the items drop that a monster knocks out of who it hits, unless an aura
// keeps them. The monster is gone afterwards, as in Java.
// Port of the loseItem part of net/server/channel/handlers/TakeDamageHandler.java.
func (s *session) knockOutItems(oid int32) {
	me := s.player
	var m *mob
	s.srv.mu.Lock()
	if f := s.srv.fields[me.field()]; f != nil {
		m = f.mob(oid)
	}
	s.srv.mu.Unlock()
	if m == nil || m.info.LoseItems == nil {
		return
	}
	if _, aura := me.buffValue(buffAura); !aura {
		step := int32(1)
		for _, l := range m.info.LoseItems {
			count := int32(0)
			for range l.x {
				if s.random(100) < l.prop {
					count++
				}
			}
			inv := me.Char.Inventory(character.ItemInventoryType(l.id))
			if count == 0 || inv == nil {
				continue
			}
			count = min(count, int32(inv.CountByID(l.id)))
			left := int16(count)
			for _, it := range inv.ListByID(l.id) {
				if n := min(left, it.Quantity); n > 0 {
					left -= n
					s.useUp(it, n)
				}
			}
			if l.id == ariantJewel {
				s.updateAriantScore(0)
			}
			for range count {
				x := me.Position.X - 25*(step/2)
				if step%2 == 0 {
					x = me.Position.X + 25*(step+1)/2
				}
				s.dropKnockedOut(l.id, packet.Point{X: x, Y: me.Position.Y})
				step++
			}
		}
	}

	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	f := s.srv.fields[me.field()]
	if f == nil {
		return
	}
	if i := slices.Index(f.mobs, m); i >= 0 {
		f.mobs = slices.Delete(slices.Clone(f.mobs), i, i+1)
		if m.controller != nil {
			m.controller.mobs--
			m.controller = nil
		}
	}
}

// dropKnockedOut puts one item on the map, for anyone to take.
// Port of server/maps/MapleMap.java spawnItemDrop.
func (s *session) dropKnockedOut(id int32, at packet.Point) {
	me, srv := s.player, s.srv
	it := character.NewItem(id, 0, 1)
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f := srv.fields[me.field()]
	if f == nil || f.land == nil {
		return
	}
	d := newDrop(it, 0, me.Char.ID, srv.now())
	d.at, d.byPlayer, d.kind = f.landing(at, me.Position), true, dropFree
	if f.land.HasFieldLimit(gamemap.FieldLimitDropLimit) {
		d.kind = dropGone
		f.lastID++
		d.oid = f.lastID
		srv.onField(f.key, func(o *member, _ *view) { o.send(dropShown(d, o, dropVanishes, me.Position, 0, srv.now())) })
		return
	}
	srv.addDrop(f, d, me.Position, 0)
}
