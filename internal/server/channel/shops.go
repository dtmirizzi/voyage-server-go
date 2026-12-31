package channel

import (
	"context"
	"math"
	"slices"
	"sync"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Player shops and hired merchants. Port of
// net/server/channel/handlers/PlayerInteractionHandler.java, server/maps/PlayerShop.java and
// server/maps/HiredMerchant.java.

// shopsMu is the items lock of every shop: what changes a shop's items or a merchant's mesos
// holds it, and stores them before it lets go. It is taken before the hub's mu.
var shopsMu sync.Mutex

const (
	shopSlots           = 16
	shopStockLimit      = 2000 // perBundle * bundles
	visitorHistoryLimit = 10
	blacklistLimit      = 20
	shopChatLimit       = 25

	msgShopItem = "Could not perform shop operation with that item."
)

// isOpen is HiredMerchant.java isOpen: open is set once it has been opened, which puts it on
// the map, and a merchant in maintenance is not open.
func (hm *hiredMerchant) isOpen() bool { return hm.open && !hm.inMaintenance }

// miniroomStatus is establishMiniroomStatus: 0 when a room may be made here.
func (s *session) miniroomStatus(minigame bool) byte {
	if m := mapData(s.player.Map); minigame && m != nil && m.HasFieldLimit(gamemap.FieldLimitCannotMinigame) {
		return 11
	}
	if s.player.chat.chalkboard != "" {
		return 13
	}
	if s.eventInstance() != nil {
		return 5
	}
	return 0
}

// canPlaceStore refuses a place near another shop or near a portal within the map.
func (s *session) canPlaceStore(hub *economyHub) bool {
	p := s.player
	at := channelKey{p.world, p.channel}
	hub.mu.Lock()
	taken := false
	for _, sh := range hub.playerShops {
		if sh.ownerID != p.Char.ID && sh.at == at && sh.mapID == p.Map.ID() && distSq(sh.pos, p.Position) <= 23000 {
			taken = true
		}
	}
	for _, hm := range hub.hiredMerchants {
		if hm.open && hm.at == at && hm.mapID == p.Map.ID() && distSq(hm.pos, p.Position) <= 23000 {
			taken = true
		}
	}
	hub.mu.Unlock()
	if taken {
		s.send(miniRoomErrorPacket(13))
		return false
	}
	if m := mapData(p.Map); m != nil {
		closest, shortest := (*gamemap.Portal)(nil), math.Inf(1)
		for _, portal := range m.Portals {
			if portal.Type != gamemap.PortalTypeTeleport || portal.TargetMap == gamemap.MapIDNone {
				continue
			}
			if d := distanceSq(portal, p.Position); float64(d) < shortest {
				closest, shortest = portal, float64(d)
			}
		}
		if closest != nil && math.Sqrt(shortest) < 120 {
			s.send(miniRoomErrorPacket(10))
			return false
		}
	}
	return true
}

// createShop is Action.CREATE for a player shop (4) or a hired merchant (5).
func (s *session) createShop(ctx context.Context, hub *economyHub, r *packet.Reader) error {
	p := s.player
	if !isFreeMarketRoom(p.Map.ID()) {
		s.send(miniRoomErrorPacket(15))
		return nil
	}
	if status := s.miniroomStatus(false); status > 0 {
		s.send(miniRoomErrorPacket(status))
		return nil
	}
	if !s.canPlaceStore(hub) {
		return nil
	}
	desc := r.ReadLengthPrefixedString()
	r.Skip(3)
	itemID := r.ReadInt()
	if p.Char.Inventory(character.InventoryCash).CountByID(itemID) < 1 {
		s.send(miniRoomErrorPacket(6))
		return nil
	}
	switch itemID / 10000 {
	case 514:
		hub.mu.Lock()
		if hub.isBusyLocked(p.Char.ID) {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(13))
			return nil
		}
		shop := &playerShop{
			at:          channelKey{p.world, p.channel},
			objID:       hub.nextObjID.Add(1),
			mapID:       p.Map.ID(),
			pos:         p.Position,
			itemID:      itemID,
			description: desc,
			ownerID:     p.Char.ID,
			ownerName:   p.Char.Name,
			ownerMember: p.member,
			ownerLook:   charLookBytes(p),
			banned:      make(map[string]bool),
			chatSlot:    make(map[int32]byte),
		}
		hub.playerShops[shop.objID] = shop
		hub.playerShopByChar[p.Char.ID] = shop
		pkt := s.srv.playerShopPacket(p, shop, true)
		hub.mu.Unlock()
		s.send(pkt)
	case 503:
		// Fredrick's things would be written over by the new merchant's. HiredMerchantRequest
		// refuses the window for them; this refuses a client that did not ask.
		items, err := hub.store.LoadMerchantItems(ctx, p.Char.ID)
		if err != nil {
			return err
		}
		mesos, err := hub.store.LoadMerchantMesos(ctx, p.Char.ID)
		if err != nil {
			return err
		}
		if len(items) > 0 || mesos > 0 {
			s.send(retrieveFirstMessagePacket())
			return nil
		}
		hub.mu.Lock()
		if hub.isBusyLocked(p.Char.ID) || hub.merchantByOwner[p.Char.ID] != nil {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(13))
			return nil
		}
		hm := &hiredMerchant{
			at:          channelKey{p.world, p.channel},
			objID:       hub.nextObjID.Add(1),
			mapID:       p.Map.ID(),
			pos:         p.Position,
			itemID:      itemID,
			description: desc,
			ownerID:     p.Char.ID,
			ownerName:   p.Char.Name,
			ownerMember: p.member,
			openedAt:    s.srv.now(),
			blacklist:   make(map[string]bool),
		}
		hm.runs = s.srv.merchantStartRuns(hub)
		hub.hiredMerchants[hm.objID] = hm
		hub.merchantByOwner[p.Char.ID] = hm
		hub.merchantByChar[p.Char.ID] = hm
		pkt := s.srv.hiredMerchantPacket(p, hm, true, true)
		hub.mu.Unlock()
		s.send(pkt)
	}
	return nil
}

// openStore is Action.OPEN_STORE (a player shop) and Action.OPEN_CASH (a merchant, which
// asks for the birthday).
func (s *session) openStore(ctx context.Context, hub *economyHub, r *packet.Reader, merchant bool) error {
	p := s.player
	if !merchant {
		if r.Available() > 0 {
			r.Skip(1)
		}
	} else {
		birthday := r.ReadInt()
		info, err := hub.store.AccountEconomy(ctx, p.Char.AccountID)
		if err != nil {
			return err
		}
		if parseBirthdayYYYYMMDD(info.Birthday) != birthday {
			s.popup("Please check again the birthday date.")
			return nil
		}
		s.send(hiredMerchantOwnerMaintenanceLeavePacket())
	}
	if !s.canPlaceStore(hub) {
		return nil
	}

	hub.mu.Lock()
	shop := hub.playerShopByChar[p.Char.ID]
	hm := hub.merchantByChar[p.Char.ID]
	switch {
	case shop != nil && shop.ownerID == p.Char.ID:
		shop.open = true
		boxPkt, permit := updatePlayerShopBoxPacket(shop), shop.itemID
		hub.mu.Unlock()
		// USE_ERASE_PERMIT_ON_OPENSHOP: a shop permit is used up each time the shop opens.
		s.takeByID(character.InventoryCash, permit, 1, true)
		s.broadcastOnMap(boxPkt)
	case hm != nil && hm.ownerID == p.Char.ID:
		hm.open, hm.inMaintenance = true, false
		hm.openedAt = s.srv.now()
		delete(hub.merchantByChar, p.Char.ID)
		spawn := spawnHiredMerchantBoxPacket(hm)
		hub.mu.Unlock()
		p.Char.HasMerchant, p.unsaved = true, true
		s.broadcastOnMap(spawn)
		return hub.store.SetHasMerchant(ctx, p.Char.ID, true)
	default:
		hub.mu.Unlock()
	}
	return nil
}

// ownedShop is the shop or merchant the player is in and owns.
func (s *session) ownedShop(hub *economyHub) (shop *playerShop, hm *hiredMerchant) {
	id := s.player.Char.ID
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if sh := hub.playerShopByChar[id]; sh != nil && sh.ownerID == id {
		shop = sh
	}
	if m := hub.merchantByChar[id]; m != nil && m.ownerID == id {
		hm = m
	}
	return shop, hm
}

// shopAddItem is Action.ADD_ITEM and Action.PUT_ITEM.
func (s *session) shopAddItem(ctx context.Context, hub *economyHub, r *packet.Reader) error {
	p := s.player
	inv := s.tab(int8(r.ReadUnsignedByte()))
	slot, bundles := r.ReadShort(), r.ReadShort()
	var it *character.Item
	if inv != nil {
		it = inv.Item(slot)
	}
	refuse := func(text string) error {
		s.popup(text)
		s.enableActions()
		return nil
	}
	switch {
	case it == nil || s.srv.isUntradeable(it):
		return refuse(msgShopItem)
	case s.srv.isUnmerchable(it.ItemID):
		if it.ItemID/1000 == 5000 {
			return refuse("Pets are not allowed to be sold on the Player Store.")
		}
		return refuse("Cash items are not allowed to be sold on the Player Store.")
	}
	perBundle := r.ReadShort()
	rechargeable := character.IsRechargeable(it.ItemID)
	if rechargeable {
		perBundle, bundles = 1, 1
	} else if int(it.Quantity) < int(bundles)*int(perBundle) {
		return refuse(msgShopItem)
	}
	price := r.ReadInt()
	if perBundle <= 0 || int(perBundle)*int(bundles) > shopStockLimit || bundles <= 0 || price <= 0 {
		s.autobanAlert(abPacketEdit, p.Char.Name+" tried to packet edit with hired merchants.")
		s.log.Warn("a bad shop item", "character", p.Char.ID, "perBundle", perBundle, "bundles", bundles, "price", price)
		return nil
	}
	sell, quantity := it.Copy(), bundles*perBundle
	if rechargeable {
		quantity = it.Quantity
	} else {
		sell.Quantity = perBundle
	}
	entry := &shopItem{item: sell, bundles: bundles, perBundle: perBundle, price: price}

	shopsMu.Lock()
	defer shopsMu.Unlock()
	shop, hm := s.ownedShop(hub)
	hub.mu.Lock()
	switch {
	case shop != nil:
		full := shop.open || len(shop.items) >= shopSlots
		if !full {
			shop.items = append(shop.items, entry)
		}
		upd := s.srv.playerShopItemUpdatePacket(p, shop)
		hub.mu.Unlock()
		if full {
			s.popup("You can't sell it anymore.")
			return nil
		}
		s.take(inv, it, quantity, true)
		s.send(upd)
	case hm != nil:
		full := hm.isOpen() || len(hm.items) >= shopSlots
		if !full {
			hm.items = append(hm.items, entry)
		}
		upd, rows := s.srv.updateHiredMerchantPacket(p, hm, true), merchantRowsLocked(hm)
		hub.mu.Unlock()
		if full {
			s.popup("You can't sell it anymore.")
			return nil
		}
		s.take(inv, it, quantity, true)
		s.send(upd)
		return hub.store.SaveMerchantItems(ctx, p.Char.ID, rows)
	default:
		hub.mu.Unlock()
		s.popup("You can't sell without owning a shop.")
	}
	return nil
}

// stock is everything a shop item still has, as one item.
func (si *shopItem) stock() *character.Item {
	it := si.item.Copy()
	if it.Equip == nil {
		it.Quantity = int16(min(int(it.Quantity)*int(si.bundles), math.MaxInt16))
	}
	return it
}

// hasSpots is the port of client/inventory/Inventory.java checkSpot: room for all of these.
func (s *session) hasSpots(items []*character.Item) bool {
	stacks := make([]script.ItemStack, len(items))
	for i, it := range items {
		stacks[i] = script.ItemStack{ID: it.ItemID, Quantity: it.Quantity}
	}
	return s.npcTalk().canHold(stacks)
}

// shopTakeBack is Action.REMOVE_ITEM (a player shop) and Action.TAKE_ITEM_BACK (a merchant).
func (s *session) shopTakeBack(ctx context.Context, hub *economyHub, r *packet.Reader, merchant bool) error {
	p := s.player
	shopsMu.Lock()
	defer shopsMu.Unlock()
	shop, hm := s.ownedShop(hub)
	if merchant && hm == nil || !merchant && shop == nil {
		return nil
	}
	hub.mu.Lock()
	var items []*shopItem
	var open bool
	if merchant {
		items, open = hm.items, hm.isOpen()
	} else {
		items, open = shop.items, shop.open
	}
	hub.mu.Unlock()
	if open {
		s.popup("You can't take it with the store open.")
		return nil
	}
	slot := int(r.ReadShort())
	if slot < 0 || slot >= len(items) {
		s.hangUp("taking back a shop item that is not there", "slot", slot)
		return nil
	}
	if si := items[slot]; si.bundles > 0 {
		it := si.stock()
		if !s.hasSpots([]*character.Item{it}) {
			s.popup("Have a slot available on your inventory to claim back the item.")
			s.enableActions()
			return nil
		}
		s.addFromDrop(it)
	}
	hub.mu.Lock()
	if !merchant {
		shop.items = slices.Delete(shop.items, slot, slot+1)
		upd := s.srv.playerShopItemUpdatePacket(p, shop)
		hub.mu.Unlock()
		s.send(upd)
		return nil
	}
	hm.items = slices.Delete(hm.items, slot, slot+1)
	upd, rows := s.srv.updateHiredMerchantPacket(p, hm, true), merchantRowsLocked(hm)
	hub.mu.Unlock()
	s.send(upd)
	return hub.store.SaveMerchantItems(ctx, p.Char.ID, rows)
}

// shopPrice is the price of some bundles, in Java's float arithmetic.
func shopPrice(price int32, quantity int16) int32 {
	total := float32(price) * float32(quantity)
	if total >= float32(math.MaxInt32) {
		return math.MaxInt32
	}
	return int32(total)
}

// bundlesOf is what a buyer would get, or nil when the order cannot be filled.
func (s *session) bundlesOf(si *shopItem, quantity int16) *character.Item {
	it := si.item.Copy()
	it.Quantity = si.item.Quantity * quantity
	if si.bundles < quantity || it.InventoryType() == character.InventoryEquip && it.Quantity > 1 {
		s.enableActions()
		return nil
	}
	clearKarma(it) // KarmaManipulator.toggleKarmaFlagToUntradeable
	return it
}

// canBuy gives the buyer the item if there is room for it, and tells them if not.
func (s *session) canBuy(it *character.Item, price int32) bool {
	switch {
	case s.player.Char.Meso < price:
		s.popup("You don't have enough mesos to purchase this item.")
	case !s.hasSpace(it.ItemID, it.Quantity, it.Owner) || !s.putFromDrop(it):
		s.popup("Your inventory is full. Please clear a slot before buying this item.")
	default:
		return true
	}
	s.enableActions()
	return false
}

// shopBuy is Action.BUY and Action.MERCHANT_BUY.
func (s *session) shopBuy(ctx context.Context, hub *economyHub, r *packet.Reader) error {
	p := s.player
	index := int(r.ReadSignedByte())
	quantity := r.ReadShort()
	if quantity < 1 {
		s.autobanAlert(abPacketEdit, p.Char.Name+" tried to packet edit with a hired merchant and or player shop.")
		s.hangUp("buying a bad quantity from a shop", "item", index, "quantity", quantity)
		return nil
	}
	hub.mu.Lock()
	shop, hm := hub.playerShopByChar[p.Char.ID], hub.merchantByChar[p.Char.ID]
	hub.mu.Unlock()
	switch {
	case shop != nil && shop.ownerID != p.Char.ID:
		return s.buyFromShop(ctx, hub, shop, index, quantity)
	case hm != nil && hm.ownerID != p.Char.ID:
		return s.buyFromMerchant(ctx, hub, hm, index, quantity)
	}
	return nil
}

// buyFromShop is PlayerShop.buy.
func (s *session) buyFromShop(ctx context.Context, hub *economyHub, shop *playerShop, index int, quantity int16) error {
	p := s.player
	owner := shop.ownerMember
	// asked before the lock: the owner's session may be waiting for it
	ownerMeso, err := ask(ctx, owner.session, func(o *Player) int32 { return o.Char.Meso })
	if err != nil {
		s.enableActions()
		return nil
	}

	shopsMu.Lock()
	defer shopsMu.Unlock()
	hub.mu.Lock()
	if hub.playerShopByChar[p.Char.ID] != shop || !shop.open || index < 0 || index >= len(shop.items) {
		hub.mu.Unlock()
		return nil
	}
	si := shop.items[index]
	hub.mu.Unlock()
	bought := s.bundlesOf(si, quantity)
	if bought == nil {
		return nil
	}
	price := shopPrice(si.price, quantity)
	if p.Char.Meso >= price && int64(ownerMeso)+int64(price) > math.MaxInt32 {
		s.popup("Transaction failed since the shop owner can't hold any more mesos.")
		s.enableActions()
		return nil
	}
	if !s.canBuy(bought, price) {
		return nil
	}
	s.addMeso(-price, false, false)
	net := price - tradeFee(price)
	sold := soldRecord{itemID: si.item.ItemID, quantity: quantity, mesos: net, buyer: p.Char.Name}

	hub.mu.Lock()
	si.bundles -= quantity
	soldOut := !slices.ContainsFunc(shop.items, func(x *shopItem) bool { return x.bundles > 0 })
	hub.mu.Unlock()
	owner.session.post(func(o *Player) {
		o.session.addMeso(net, true, false)
		o.session.send(playerShopOwnerUpdatePacket(sold, index))
	})
	if soldOut {
		s.closePlayerShop(hub, shop)
		owner.session.post(func(o *Player) {
			o.session.popup("Your items are sold out, and therefore your shop is closed.")
		})
	}
	hub.mu.Lock()
	upd := s.srv.playerShopItemUpdatePacket(p, shop)
	recipients := shopRecipientsLocked(shop, 0)
	hub.mu.Unlock()
	for _, m := range recipients {
		m.send(upd)
	}
	return nil
}

// buyFromMerchant is HiredMerchant.buy, after which the visitors see what is left.
func (s *session) buyFromMerchant(ctx context.Context, hub *economyHub, hm *hiredMerchant, index int, quantity int16) error {
	p := s.player
	shopsMu.Lock()
	defer shopsMu.Unlock()
	hub.mu.Lock()
	if hub.merchantByChar[p.Char.ID] != hm || !hm.isOpen() || index < 0 || index >= len(hm.items) {
		hub.mu.Unlock()
		return nil
	}
	si := hm.items[index]
	hub.mu.Unlock()

	var err error
	if bought := s.bundlesOf(si, quantity); bought != nil {
		if price := shopPrice(si.price, quantity); s.canBuy(bought, price) {
			taken := si.item.Quantity * quantity
			s.addMeso(-price, false, false)
			net := price - tradeFee(price)
			var mesos int32
			if mesos, err = hub.store.LoadMerchantMesos(ctx, hm.ownerID); err != nil {
				return err
			}
			mesos = int32(min(int64(mesos)+int64(net), math.MaxInt32))
			hub.mu.Lock()
			si.bundles -= quantity
			hm.merchantMesos = mesos
			hm.sold = append(hm.sold, soldRecord{itemID: si.item.ItemID, quantity: taken, mesos: net, buyer: p.Char.Name})
			rows := merchantRowsLocked(hm)
			left := int32(0) // of this item, as getQuantityLeft counts it
			for _, o := range hm.items {
				if o.item.ItemID == si.item.ItemID {
					left += int32(o.bundles) * int32(o.item.Quantity)
				}
			}
			hub.mu.Unlock()
			s.announceItemSold(hm.ownerID, si.item.ItemID, taken, net, left)
			if err = hub.store.SetMerchantMesos(ctx, hm.ownerID, mesos); err != nil {
				return err
			}
			err = hub.store.SaveMerchantItems(ctx, hm.ownerID, rows)
		}
	}
	hub.mu.Lock()
	upd := s.srv.updateHiredMerchantPacket(p, hm, false)
	var visitors []*member
	for _, v := range hm.visitors {
		if v != nil {
			visitors = append(visitors, v.member)
		}
	}
	hub.mu.Unlock()
	for _, m := range visitors {
		m.send(upd)
	}
	return err
}

// withdrawMerchantMesos is the port of client/Character.java withdrawMerchantMesos: the
// player takes as much of the merchant's mesos as they can hold. It returns what stays.
func (s *session) withdrawMerchantMesos(ctx context.Context) (int32, error) {
	p := s.player
	hub := economyOf(s.srv)
	net := s.npcTalk().netMerchantMesos(ctx)
	left := int32(0)
	if net > 0 {
		give := min(net, math.MaxInt32-p.Char.Meso)
		if give <= 0 {
			return net, nil
		}
		s.addMeso(give, false, false)
		left = net - give
	}
	p.Char.MerchantMesos, p.unsaved = left, true
	return left, hub.store.SetMerchantMesos(ctx, p.Char.ID, left)
}

// merchantTakeMeso is Action.MERCHANT_MESO.
func (s *session) merchantTakeMeso(ctx context.Context, hub *economyHub) error {
	shopsMu.Lock()
	defer shopsMu.Unlock()
	_, hm := s.ownedShop(hub)
	if hm == nil {
		return nil
	}
	left, err := s.withdrawMerchantMesos(ctx)
	if err != nil {
		return err
	}
	hub.mu.Lock()
	hm.merchantMesos = left
	hub.mu.Unlock()
	s.send(hiredMerchantMesoTakenPacket())
	return nil
}

// merchantOrganize is Action.MERCHANT_ORGANIZE: the mesos are taken, what is sold out goes,
// and a merchant with nothing left closes.
func (s *session) merchantOrganize(ctx context.Context, hub *economyHub) error {
	p := s.player
	_, hm := s.ownedShop(hub)
	if hm == nil {
		return nil
	}
	if err := s.merchantTakeMeso(ctx, hub); err != nil {
		return err
	}
	shopsMu.Lock()
	hub.mu.Lock()
	hm.items = slices.DeleteFunc(hm.items, func(si *shopItem) bool { return si.bundles <= 0 })
	rows, empty := merchantRowsLocked(hm), len(hm.items) == 0
	upd := s.srv.updateHiredMerchantPacket(p, hm, true)
	hub.mu.Unlock()
	err := hub.store.SaveMerchantItems(ctx, p.Char.ID, rows)
	shopsMu.Unlock()
	if err != nil {
		return err
	}
	if empty {
		s.srv.forceCloseMerchant(ctx, hm, p)
		return nil
	}
	s.send(upd)
	return nil
}

// merchantClose is Action.CLOSE_MERCHANT (HiredMerchant.closeOwnerMerchant).
func (s *session) merchantClose(ctx context.Context, hub *economyHub) error {
	if _, hm := s.ownedShop(hub); hm != nil {
		s.srv.forceCloseMerchant(ctx, hm, s.player)
	}
	return nil
}

// merchantMaintenanceOff is Action.MAINTENANCE_OFF.
func (s *session) merchantMaintenanceOff(ctx context.Context, hub *economyHub) error {
	if _, hm := s.ownedShop(hub); hm != nil {
		hub.mu.Lock()
		empty, published := len(hm.items) == 0, hm.open
		if published && !empty {
			hm.messages = nil
			hm.inMaintenance = false
		}
		boxPkt := updateHiredMerchantBoxPacket(hm)
		hub.mu.Unlock()
		switch {
		case empty:
			s.srv.forceCloseMerchant(ctx, hm, s.player)
		case published:
			hub.mu.Lock()
			delete(hub.merchantByChar, s.player.Char.ID)
			hub.mu.Unlock()
			s.broadcastOnMap(boxPkt)
		}
	}
	s.enableActions()
	return nil
}

// visitShop is PlayerShop.visitShop. It is called with the hub's mu held and releases it.
func (s *session) visitShop(hub *economyHub, shop *playerShop) {
	p := s.player
	if shop.banned[p.Char.Name] {
		hub.mu.Unlock()
		s.popup("You have been banned from this store.")
		return
	}
	if !shop.open {
		hub.mu.Unlock()
		s.popup("This store is not yet open.")
		return
	}
	slot := slices.Index(shop.visitors[:], nil)
	if slot < 0 {
		hub.mu.Unlock()
		return
	}
	look := charLookBytes(p)
	shop.visitors[slot] = &shopVisitor{charID: p.Char.ID, name: p.Char.Name, member: p.member, look: look, joinedAt: s.srv.now()}
	hub.playerShopByChar[p.Char.ID] = shop
	joinPkt := playerShopNewVisitorPacket(look, p.Char.Name, slot+1)
	boxPkt := updatePlayerShopBoxPacket(shop)
	recipients := shopRecipientsLocked(shop, p.Char.ID)
	shopPkt := s.srv.playerShopPacket(p, shop, false)
	hub.mu.Unlock()

	for _, m := range recipients {
		m.send(joinPkt)
	}
	s.send(shopPkt)
	s.broadcastOnMap(boxPkt)
}

// removeAllVisitorsLocked is HiredMerchant.removeAllVisitors. The caller sends what it returns.
func (s *session) removeAllVisitorsLocked(hub *economyHub, hm *hiredMerchant) func() {
	var tell []func()
	for i, v := range hm.visitors {
		if v == nil {
			continue
		}
		delete(hub.merchantByChar, v.charID)
		hm.addPastVisitor(v, s.srv)
		hm.visitors[i] = nil
		tell = append(tell, func() {
			v.member.send(leaveHiredMerchantPacket(byte(i+1), 0x11))
			v.member.send(miniRoomErrorPacket(0x12)) // hiredMerchantMaintenanceMessage
		})
	}
	return func() {
		for _, f := range tell {
			f()
		}
	}
}

func (hm *hiredMerchant) addPastVisitor(v *shopVisitor, srv *Server) {
	hm.pastVisitors = slices.Insert(hm.pastVisitors, 0, pastVisitor{name: v.name, duration: srv.now().Sub(v.joinedAt)})
	if len(hm.pastVisitors) > visitorHistoryLimit {
		hm.pastVisitors = hm.pastVisitors[:visitorHistoryLimit]
	}
}

// visitMerchant is HiredMerchant.visitShop. It is called with the hub's mu held and releases
// it. The owner closes it to look after it.
func (s *session) visitMerchant(hub *economyHub, hm *hiredMerchant) {
	p := s.player
	refuse := func(code byte) {
		hub.mu.Unlock()
		s.send(miniRoomErrorPacket(code))
	}
	if hm.ownerID == p.Char.ID {
		hm.inMaintenance = true
		hm.ownerMember = p.member
		tell := s.removeAllVisitorsLocked(hub, hm)
		hub.merchantByChar[p.Char.ID] = hm
		pkt := s.srv.hiredMerchantPacket(p, hm, true, false)
		boxPkt := updateHiredMerchantBoxPacket(hm)
		hub.mu.Unlock()
		tell()
		s.broadcastOnMap(boxPkt)
		s.send(pkt)
		return
	}
	switch {
	case !hm.isOpen():
		refuse(18)
		return
	case hm.blacklist[p.Char.Name]:
		refuse(17)
		return
	}
	if slices.Index(hm.visitors[:], nil) < 0 {
		refuse(2)
		return
	}
	s.addMerchantVisitor(hub, hm)
}

// addMerchantVisitor seats the player, who there is room for. It is called with the hub's mu
// held and releases it.
func (s *session) addMerchantVisitor(hub *economyHub, hm *hiredMerchant) {
	p := s.player
	slot := slices.Index(hm.visitors[:], nil)
	look := charLookBytes(p)
	hm.visitors[slot] = &shopVisitor{charID: p.Char.ID, name: p.Char.Name, member: p.member, look: look, joinedAt: s.srv.now()}
	hub.merchantByChar[p.Char.ID] = hm
	pkt := s.srv.hiredMerchantPacket(p, hm, false, false)
	joinPkt := hiredMerchantVisitorAddPacket(look, p.Char.Name, slot+1)
	boxPkt := updateHiredMerchantBoxPacket(hm)
	recipients := merchantRecipientsLocked(hm, p.Char.ID)
	hub.mu.Unlock()

	for _, m := range recipients {
		m.send(joinPkt)
	}
	s.broadcastOnMap(boxPkt)
	s.send(pkt)
}

// removeShopVisitorLocked takes a visitor out of a player shop, and moves those after them a
// seat up. It is PlayerShop.removeVisitor; the caller sends what it returns.
func (s *session) removeShopVisitorLocked(hub *economyHub, shop *playerShop, charID int32) func() {
	i := slices.IndexFunc(shop.visitors[:], func(v *shopVisitor) bool { return v != nil && v.charID == charID })
	if i < 0 {
		return func() {}
	}
	delete(hub.playerShopByChar, charID)
	var owner []*packet.Writer
	for j := i; j < 2; j++ {
		if shop.visitors[j] != nil {
			owner = append(owner, playerShopRemoveVisitorPacket(j+1))
		}
		shop.visitors[j] = shop.visitors[j+1]
	}
	shop.visitors[2] = nil
	for j := i; j < 2; j++ {
		if v := shop.visitors[j]; v != nil {
			owner = append(owner, playerShopNewVisitorPacket(v.look, v.name, j+1))
		}
	}
	// the others are told their seats anew, with the room and what was said
	var removes []*packet.Writer
	for j, v := range shop.visitors {
		if v != nil {
			removes = append(removes, playerShopRemoveVisitorPacket(j+1))
		}
	}
	var members []*member
	var restore []*packet.Writer
	for _, v := range shop.visitors {
		if v != nil {
			members = append(members, v.member)
			restore = append(restore, s.srv.playerShopPacket(s.player, shop, false))
		}
	}
	var said []*packet.Writer
	for _, line := range shop.chatLog {
		said = append(said, playerShopChatPacket(line.name, line.text, shop.chatSlot[line.charID]))
	}
	boxPkt, ownerMember := updatePlayerShopBoxPacket(shop), shop.ownerMember
	return func() {
		for _, w := range owner {
			ownerMember.send(w)
		}
		for k, m := range members {
			for _, w := range removes {
				m.send(w)
			}
			m.send(restore[k])
		}
		for _, m := range members {
			for _, w := range said {
				m.send(w)
			}
		}
		s.broadcastOnMap(boxPkt)
	}
}

// closePlayerShop is PlayerShop.closeShop: the visitors are told and put out, and the box
// goes. The items are the caller's business.
func (s *session) closePlayerShop(hub *economyHub, shop *playerShop) {
	hub.mu.Lock()
	delete(hub.playerShops, shop.objID)
	delete(hub.playerShopByChar, shop.ownerID)
	shop.open = false
	visitors := shop.visitors
	shop.visitors = [3]*shopVisitor{}
	for _, v := range visitors {
		if v != nil {
			delete(hub.playerShopByChar, v.charID)
		}
	}
	hub.mu.Unlock()

	for i, v := range visitors {
		if v != nil {
			v.member.send(tradeResultPacket(byte(i+1), 3)) // shopErrorMessage: the shop is closed
		}
	}
	for i, v := range visitors {
		if v == nil {
			continue
		}
		leave := playerShopRemoveVisitorPacket(i + 1)
		shop.ownerMember.send(leave)
		for _, other := range visitors[i:] {
			if other != nil {
				other.member.send(leave)
			}
		}
	}
	s.broadcastOnMap(removePlayerShopBoxPacket(shop.ownerID))
}

// leavePlayerShop is Character.closePlayerShop: the owner closes the shop and takes back what
// is left, a visitor leaves.
func (s *session) leavePlayerShop(hub *economyHub, shop *playerShop) {
	p := s.player
	shopsMu.Lock()
	defer shopsMu.Unlock()
	if shop.ownerID != p.Char.ID {
		hub.mu.Lock()
		tell := s.removeShopVisitorLocked(hub, shop, p.Char.ID)
		delete(hub.playerShopByChar, p.Char.ID)
		hub.mu.Unlock()
		tell()
		return
	}
	hub.mu.Lock()
	shop.open = false
	items := shop.items
	shop.items = nil
	hub.mu.Unlock()
	for _, si := range items {
		switch {
		case si.bundles >= 2:
			s.putFromDrop(si.stock())
		case si.bundles == 1:
			s.addFromDrop(si.stock())
		}
	}
	s.closePlayerShop(hub, shop)
}

// leaveMerchant is Character.closeHiredMerchant. closing is the EXIT of the window; else the
// player leaves the map or the game, and their merchant opens again.
func (s *session) leaveMerchant(ctx context.Context, hub *economyHub, hm *hiredMerchant, closing bool) error {
	p := s.player
	shopsMu.Lock()
	hub.mu.Lock()
	if hm.ownerID != p.Char.ID {
		delete(hub.merchantByChar, p.Char.ID)
		slot := slices.IndexFunc(hm.visitors[:], func(v *shopVisitor) bool { return v != nil && v.charID == p.Char.ID })
		if slot >= 0 {
			hm.addPastVisitor(hm.visitors[slot], s.srv)
			hm.visitors[slot] = nil
		}
		recipients := merchantRecipientsLocked(hm, p.Char.ID)
		boxPkt := updateHiredMerchantBoxPacket(hm)
		hub.mu.Unlock()
		shopsMu.Unlock()
		if slot >= 0 {
			leavePkt := hiredMerchantVisitorLeavePacket(slot + 1)
			for _, m := range recipients {
				m.send(leavePkt)
			}
			s.broadcastOnMap(boxPkt)
		}
		return nil
	}
	empty := len(hm.items) == 0
	if closing && empty {
		hub.mu.Unlock()
		shopsMu.Unlock()
		s.srv.forceCloseMerchant(ctx, hm, p)
		return nil
	}
	defer shopsMu.Unlock()
	delete(hub.merchantByChar, p.Char.ID)
	if !hm.open {
		// Never opened, so nobody sees it: what is in it stays stored, for Fredrick.
		delete(hub.hiredMerchants, hm.objID)
		delete(hub.merchantByOwner, p.Char.ID)
		rows := merchantRowsLocked(hm)
		hub.mu.Unlock()
		return hub.store.SaveMerchantItems(ctx, p.Char.ID, rows)
	}
	if closing {
		hub.mu.Unlock()
		return nil
	}
	hm.inMaintenance = false
	boxPkt, rows := updateHiredMerchantBoxPacket(hm), merchantRowsLocked(hm)
	hub.mu.Unlock()
	s.broadcastOnMap(boxPkt)
	return hub.store.SaveMerchantItems(ctx, p.Char.ID, rows)
}

// exitRoom is Action.EXIT.
func (s *session) exitRoom(ctx context.Context, hub *economyHub) error {
	id := s.player.Char.ID
	hub.mu.Lock()
	trading, hm := hub.trades[id] != nil, hub.merchantByChar[id]
	if g := hub.miniGameByChar[id]; g != nil && !trading && hm == nil && hub.playerShopByChar[id] == nil {
		s.leaveMiniGame(hub, g, false)
		return nil
	}
	hub.mu.Unlock()
	if !trading && hm != nil {
		return s.leaveMerchant(ctx, hub, hm, true)
	}
	return s.piHandleExit(ctx, hub)
}

// shopBan is Action.BAN_PLAYER.
func (s *session) shopBan(hub *economyHub, r *packet.Reader) error {
	r.Skip(1)
	name := r.ReadLengthPrefixedString()
	shop, _ := s.ownedShop(hub)
	if shop == nil {
		return nil
	}
	shopsMu.Lock()
	defer shopsMu.Unlock()
	hub.mu.Lock()
	shop.banned[name] = true
	i := slices.IndexFunc(shop.visitors[:], func(v *shopVisitor) bool { return v != nil && v.name == name })
	if i < 0 {
		hub.mu.Unlock()
		return nil
	}
	v := shop.visitors[i]
	tell := s.removeShopVisitorLocked(hub, shop, v.charID)
	hub.mu.Unlock()
	v.member.send(tradeResultPacket(byte(i+1), 5)) // shopErrorMessage, with their own seat
	tell()
	return nil
}

// shopChat is PlayerShop.chat. It is called with the hub's mu held and releases it.
func (s *session) shopChat(hub *economyHub, shop *playerShop, msg string) {
	p := s.player
	slot := byte(0)
	for i, v := range shop.visitors {
		if v != nil && v.charID == p.Char.ID {
			slot = byte(i + 1)
		}
	}
	shop.chatLog = append(shop.chatLog, shopLine{p.Char.ID, p.Char.Name, msg})
	if len(shop.chatLog) > shopChatLimit {
		shop.chatLog = shop.chatLog[1:]
	}
	shop.chatSlot[p.Char.ID] = slot
	pkt, recipients := playerShopChatPacket(p.Char.Name, msg, slot), shopRecipientsLocked(shop, 0)
	hub.mu.Unlock()
	for _, m := range recipients {
		m.send(pkt)
	}
}

// merchantBlacklist is Action.ADD_TO_BLACKLIST and Action.REMOVE_FROM_BLACKLIST.
func (s *session) merchantBlacklist(hub *economyHub, r *packet.Reader, add bool) error {
	_, hm := s.ownedShop(hub)
	if hm == nil {
		return nil
	}
	name := r.ReadLengthPrefixedString()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	switch {
	case !add:
		delete(hm.blacklist, name)
	case len(hm.blacklist) < blacklistLimit:
		hm.blacklist[name] = true
	}
	return nil
}

// tellNoMerchant answers a remote store without a merchant.
func (s *session) tellNoMerchant() {
	s.send(chat.ServerNotice(chat.NoticePopup, "You don't have a Merchant open."))
	s.enableActions()
}
