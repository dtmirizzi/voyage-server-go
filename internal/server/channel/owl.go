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
	add := func(items []*shopItem, m owlMatch, owner *member) {
		if owner == nil || owner.world != world {
			return
		}
		m.channel = owner.channel
		for _, si := range items {
			if si.item.ItemID == itemID && si.bundles > 0 {
				m.bundles, m.quantity, m.price, m.item = si.bundles, si.perBundle, si.price, *si.item
				found = append(found, m)
			}
		}
	}
	for _, sh := range hub.playerShops {
		if sh.open {
			add(sh.items, owlMatch{owner: sh.ownerName, description: sh.description, ownerID: sh.ownerID, mapID: sh.mapID}, sh.ownerMember)
		}
	}
	for _, sh := range hub.hiredMerchants {
		if sh.open {
			add(sh.items, owlMatch{owner: sh.ownerName, description: sh.description, ownerID: sh.ownerID, mapID: sh.mapID}, sh.ownerMember)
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
	var channel int
	exists, sells := false, false
	look := func(objID, at int32, open bool, items []*shopItem, m *member) {
		exists = true
		if at == mapID && slices.ContainsFunc(items, func(si *shopItem) bool { return si.item.ItemID == me.misc2.owlSearch }) {
			sells = true
			if open && m != nil && m.world == me.world {
				shop, channel = objID, m.channel
			}
		}
	}
	hub.mu.Lock()
	if m := hub.merchantByOwner[owner]; m != nil {
		look(m.objID, m.mapID, m.open, m.items, m.ownerMember)
	}
	if sh := hub.playerShopByChar[owner]; sh != nil && sh.ownerID == owner && !sells {
		look(sh.objID, sh.mapID, sh.open, sh.items, sh.ownerMember)
	}
	hub.mu.Unlock()
	switch {
	case !exists:
		s.send(owlMessage(1))
	case !sells:
		s.send(owlMessage(3))
	case shop == 0:
		s.send(owlMessage(18))
	case !isFreeMarketRoom(mapID):
		s.popup(fmt.Sprintf("That shop is currently located outside of the FM area. Current location: Channel %d.", channel))
	case channel != me.channel:
		s.popup(fmt.Sprintf("That shop is currently located in another channel. Current location: Channel %d.", channel))
	default:
		if err := s.changeMap(mapID, randomSpawnPoint); err != nil {
			return err
		}
		visit := packet.NewWriter()
		visit.WriteInt(shop)
		return s.piHandleVisit(hub, packet.NewReader(visit.Bytes()))
	}
	return nil
}

// handleAdminShop answers the window of an NPC's shop of the customs folder, which is not
// ported: no such window can be open here. Java answers a trade only when one is, and the
// client waits for nothing else.
// Port of net/server/channel/handlers/AdminShopHandler.java.
func (s *session) handleAdminShop(p *packet.Reader) {
	s.log.Debug("admin shop without an open window", "character", s.player.Char.ID, "mode", p.ReadSignedByte())
}
