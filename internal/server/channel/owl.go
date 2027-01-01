package channel

import (
	"fmt"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The Owl of Minerva.

// owlItems are listed until five different items have been searched for.
// Port of getOwlItems in constants/id/ItemId.java.
var owlItems = []int32{1082002, 2070005, 2070006, 1022047, 1102041, 2044705, 2340000, 2040017, 1092030, 2040804}

// Port of net/server/channel/handlers/UseOwlOfMinervaHandler.java.
func (s *session) handleOwlOpen() {
	hub := misc2Of(s.srv)
	hub.mu.Lock()
	searched := hub.owlSearched[s.player.world]
	list := owlItems
	if len(searched) >= 5 {
		list = nil
		for id := range searched {
			list = append(list, id)
		}
		slices.SortFunc(list, func(a, b int32) int {
			if d := searched[b] - searched[a]; d != 0 {
				return d
			}
			return int(a - b)
		})
		list = list[:min(10, len(list))]
	}
	hub.mu.Unlock()
	w := packet.NewOpcodeWriter(opcodes.Send_SHOP_SCANNER_RESULT)
	w.WriteByteInt(7)
	w.WriteByteInt(len(list))
	for _, id := range list {
		w.WriteInt(id)
	}
	s.send(w)
}

// owlMatch is a bundle of an item for sale.
type owlMatch struct {
	owner, description string
	ownerID, mapID     int32
	channel            int
	bundles, quantity  int16
	price              int32
	item               character.Item
}

const mostOwlMatches = 200 // getAvailableItemBundles in World.java

// shopsSelling returns what the open shops of a world have of an item, cheapest first.
func (srv *Server) shopsSelling(world int, itemID int32) (found []owlMatch) {
	hub := economyOf(srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	add := func(items []*shopItem, m owlMatch, at channelKey) {
		if at.world != world {
			return
		}
		m.channel = at.channel
		for _, si := range items {
			if si.item.ItemID == itemID && si.bundles > 0 {
				m.bundles, m.quantity, m.price, m.item = si.bundles, si.perBundle, si.price, *si.item
				found = append(found, m)
			}
		}
	}
	for _, sh := range hub.playerShops {
		if sh.open {
			add(sh.items, owlMatch{owner: sh.ownerName, description: sh.description, ownerID: sh.ownerID, mapID: sh.mapID}, sh.at)
		}
	}
	for _, sh := range hub.hiredMerchants {
		if sh.open {
			add(sh.items, owlMatch{owner: sh.ownerName, description: sh.description, ownerID: sh.ownerID, mapID: sh.mapID}, sh.at)
		}
	}
	slices.SortStableFunc(found, func(a, b owlMatch) int { return int(a.price) - int(b.price) })
	return found[:min(mostOwlMatches, len(found))]
}

// searchShops is what using the Owl does, and reports whether it found anything: only then
// is it used up. Port of the branch for 523 of UseCashItemHandler.java and of
// tools/PacketCreator.java owlOfMinerva.
func (s *session) searchShops(itemID int32) bool {
	me, hub := s.player, misc2Of(s.srv)
	me.misc2.owlSearch = itemID
	hub.mu.Lock()
	if hub.owlSearched[me.world] == nil {
		hub.owlSearched[me.world] = map[int32]int{}
	}
	hub.owlSearched[me.world][itemID]++
	hub.mu.Unlock()

	found := s.srv.shopsSelling(me.world, itemID)
	kind := character.ItemInventoryType(itemID)
	w := packet.NewOpcodeWriter(opcodes.Send_SHOP_SCANNER_RESULT)
	w.WriteByteInt(6)
	w.WriteInt(0)
	w.WriteInt(itemID)
	w.WriteInt(int32(len(found)))
	for _, m := range found {
		w.WriteMapleString(m.owner)
		w.WriteInt(m.mapID)
		w.WriteMapleString(m.description)
		w.WriteInt(int32(m.bundles))
		w.WriteInt(int32(m.quantity))
		w.WriteInt(m.price)
		w.WriteInt(m.ownerID)
		w.WriteByteInt(m.channel - 1)
		w.WriteByteInt(int(kind))
		if kind == character.InventoryEquip {
			s.srv.addItemDetails(w, me, &m.item)
		}
	}
	s.send(w)
	return len(found) > 0
}

func owlMessage(code int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOP_LINK_RESULT)
	w.WriteByteInt(code)
	return w
}

// handleOwlWarp takes the player to a shop that the Owl found, and into it.
// Port of net/server/channel/handlers/OwlWarpHandler.java.
func (s *session) handleOwlWarp(p *packet.Reader) error {
	me := s.player
	owner, mapID := p.ReadInt(), p.ReadInt()
	if owner == me.Char.ID {
		s.popup("You cannot visit your own shop.")
		return nil
	}
	hub := economyOf(s.srv)
	var shop int32
	var at channelKey
	var on int32
	merchant := false
	look := func(objID, mapAt int32, where channelKey, open bool, items []*shopItem) bool {
		if mapAt != mapID || !slices.ContainsFunc(items, func(si *shopItem) bool {
			return si.item.ItemID == me.misc2.owlSearch && si.bundles > 0
		}) {
			return false
		}
		at, on = where, mapAt
		if open {
			shop = objID
		}
		return true
	}
	hub.mu.Lock()
	hm := hub.merchantByOwner[owner]
	sh := hub.playerShopByChar[owner] // which holds visitors too
	if sh != nil && sh.ownerID != owner {
		sh = nil
	}
	sells := hm != nil && look(hm.objID, hm.mapID, hm.at, hm.isOpen(), hm.items)
	if sells {
		merchant = true
	} else if sh != nil {
		sells = look(sh.objID, sh.mapID, sh.at, sh.open, sh.items)
	}
	hub.mu.Unlock()
	what := "shop"
	if merchant {
		what = "merchant"
	}
	where := func() string {
		return fmt.Sprintf(" Current location: Channel %d, '%s'.", at.channel, s.srv.mapName(on))
	}
	switch {
	case !sells && hm == nil && sh == nil:
		s.send(owlMessage(1))
	case !sells:
		s.send(owlMessage(3))
	case shop == 0 || at.world != me.world:
		s.send(owlMessage(18))
	case !isFreeMarketRoom(mapID):
		s.popup("That " + what + " is currently located outside of the FM area." + where())
	case at.channel != me.channel:
		s.popup("That " + what + " is currently located in another channel." + where())
	default:
		if err := s.changeMap(mapID, randomSpawnPoint); err != nil {
			return err
		}
		s.enterFromOwl(hub, shop, merchant)
	}
	return nil
}

// enterFromOwl goes into the shop, which may have closed on the way. A merchant found by the
// Owl does not look at its blacklist, as OwlWarpHandler.java only calls addVisitor.
func (s *session) enterFromOwl(hub *economyHub, objID int32, merchant bool) {
	me := s.player
	hub.mu.Lock()
	refuse := func(code int) {
		hub.mu.Unlock()
		s.send(owlMessage(code))
	}
	if hub.isBusyLocked(me.Char.ID) {
		hub.mu.Unlock()
		s.enableActions()
		return
	}
	if merchant {
		switch hm := hub.hiredMerchants[objID]; {
		case hm == nil || !hm.isOpen():
			refuse(18)
		case slices.Index(hm.visitors[:], nil) < 0:
			refuse(2)
		default:
			s.addMerchantVisitor(hub, hm)
		}
		return
	}
	switch shop := hub.playerShops[objID]; {
	case shop == nil || !shop.open:
		refuse(18)
	case shop.banned[me.Char.Name]:
		hub.mu.Unlock()
		s.popup("You have been banned from this store.")
		s.send(owlMessage(17))
	case slices.Index(shop.visitors[:], nil) < 0:
		refuse(2)
	default:
		s.visitShop(hub, shop)
	}
}
