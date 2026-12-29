package channel

import (
	"math"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// --- Personal Shop Handlers ---

func (s *session) piHandleOpenStore(hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	shop := hub.playerShopByChar[p.Char.ID]
	if shop == nil || shop.ownerID != p.Char.ID {
		hub.mu.Unlock()
		return nil
	}
	shop.open = true
	boxPkt := updatePlayerShopBoxPacket(shop)
	hub.mu.Unlock()
	s.broadcastOnMap(boxPkt)
	return nil
}

func (s *session) piHandleShopAddItem(hub *economyHub, r *packet.Reader) error {
	p := s.player
	invType, ok := character.InventoryTypeByID(int8(r.ReadUnsignedByte()))
	if !ok {
		return nil
	}
	slot := r.ReadShort()
	bundles := r.ReadShort()
	perBundle := r.ReadShort()
	price := r.ReadInt()
	if bundles <= 0 || perBundle <= 0 || price <= 0 {
		return nil
	}
	totalQty := int32(bundles) * int32(perBundle)
	if totalQty > math.MaxInt16 {
		return nil
	}
	hub.mu.Lock()
	shop := hub.playerShopByChar[p.Char.ID]
	if shop == nil || shop.ownerID != p.Char.ID || len(shop.items) >= 16 {
		hub.mu.Unlock()
		return nil
	}
	hub.mu.Unlock()

	it := p.Char.Inventory(invType).Item(slot)
	if it == nil || it.Quantity < int16(totalQty) || it.Flag&character.FlagUntradeable != 0 || s.srv.isCash(it.ItemID) {
		s.send(chat.EnableActions())
		return nil
	}
	removed, ok := s.removePlayerItemSlot(invType, slot, int16(totalQty))
	if !ok {
		return nil
	}
	_ = removed.SetQuantity(perBundle)

	hub.mu.Lock()
	shop.items = append(shop.items, &shopItem{
		item:      removed,
		bundles:   bundles,
		perBundle: perBundle,
		price:     price,
	})
	upd := s.srv.playerShopItemUpdatePacket(p, shop)
	rec := shopRecipientsLocked(shop, 0)
	hub.mu.Unlock()
	for _, m := range rec {
		m.send(upd)
	}
	return nil
}

func (s *session) piHandleShopRemoveItem(hub *economyHub, r *packet.Reader) error {
	p := s.player
	index := int(r.ReadShort())
	hub.mu.Lock()
	shop := hub.playerShopByChar[p.Char.ID]
	if shop == nil || shop.ownerID != p.Char.ID || index < 0 || index >= len(shop.items) {
		hub.mu.Unlock()
		return nil
	}
	si := shop.items[index]
	shop.items = slices.Delete(shop.items, index, index+1)
	upd := s.srv.playerShopItemUpdatePacket(p, shop)
	rec := shopRecipientsLocked(shop, 0)
	hub.mu.Unlock()

	if si.bundles > 0 {
		ret := cloneItem(si.item)
		_ = ret.SetQuantity(si.bundles * si.perBundle)
		s.givePlayerItem(ret)
	}
	for _, m := range rec {
		m.send(upd)
	}
	return nil
}

func (s *session) piHandleShopBuy(hub *economyHub, r *packet.Reader) error {
	p := s.player
	index := int(r.ReadUnsignedByte())
	quantity := r.ReadShort()
	if quantity <= 0 {
		return nil
	}
	hub.mu.Lock()
	shop := hub.playerShopByChar[p.Char.ID]
	if shop == nil || shop.ownerID == p.Char.ID || !shop.open || index < 0 || index >= len(shop.items) {
		hub.mu.Unlock()
		return nil
	}
	si := shop.items[index]
	if si.bundles < quantity {
		hub.mu.Unlock()
		return nil
	}
	totalCost := int64(si.price) * int64(quantity)
	if totalCost > math.MaxInt32 || totalCost > int64(p.Char.Meso) {
		hub.mu.Unlock()
		s.send(chat.EnableActions())
		return nil
	}
	bought := cloneItem(si.item)
	_ = bought.SetQuantity(quantity * si.perBundle)
	if !s.canPlayerHoldItems([]*character.Item{bought}) {
		hub.mu.Unlock()
		s.send(chat.EnableActions())
		return nil
	}

	si.bundles -= quantity
	net := int32(totalCost) - tradeFee(int32(totalCost))
	sold := soldRecord{itemID: si.item.ItemID, quantity: quantity, mesos: int32(totalCost), buyer: p.Char.Name}
	ownerMember := shop.ownerMember
	upd := s.srv.playerShopItemUpdatePacket(p, shop)
	ownerUpd := playerShopOwnerUpdatePacket(sold, index)
	rec := shopRecipientsLocked(shop, 0)

	allSold := true
	for _, x := range shop.items {
		if x.bundles > 0 {
			allSold = false
			break
		}
	}
	var closeVisitors []*member
	if allSold {
		delete(hub.playerShops, shop.objID)
		delete(hub.playerShopByChar, shop.ownerID)
		for i, v := range shop.visitors {
			if v != nil {
				delete(hub.playerShopByChar, v.charID)
				closeVisitors = append(closeVisitors, v.member)
				shop.visitors[i] = nil
			}
		}
	}
	hub.mu.Unlock()

	// Deduct mesos & give item on buyer's goroutine.
	s.playerGainMeso(-int32(totalCost), false)
	s.givePlayerItem(bought)

	// Credit owner asynchronously.
	ownerMember.session.post(func(op *Player) {
		op.session.playerGainMeso(net, false)
		op.session.send(ownerUpd)
		if allSold {
			op.session.send(tradeResultPacket(0, 10))
		}
	})
	for _, m := range rec {
		m.send(upd)
	}
	if allSold {
		for _, v := range closeVisitors {
			v.send(tradeResultPacket(0, 10))
		}
		s.broadcastOnMap(removePlayerShopBoxPacket(shop.ownerID))
	}
	return nil
}

func (s *session) piHandleShopBan(hub *economyHub, r *packet.Reader) error {
	p := s.player
	slot := int(r.ReadUnsignedByte()) // 1..3
	hub.mu.Lock()
	shop := hub.playerShopByChar[p.Char.ID]
	if shop == nil || shop.ownerID != p.Char.ID || slot < 1 || slot > 3 {
		hub.mu.Unlock()
		return nil
	}
	v := shop.visitors[slot-1]
	if v == nil {
		hub.mu.Unlock()
		return nil
	}
	shop.banned[v.charID] = true
	shop.visitors[slot-1] = nil
	delete(hub.playerShopByChar, v.charID)
	rec := shopRecipientsLocked(shop, 0)
	boxPkt := updatePlayerShopBoxPacket(shop)
	hub.mu.Unlock()

	v.member.send(tradeResultPacket(byte(slot), 5))
	leavePkt := playerShopRemoveVisitorPacket(slot)
	for _, m := range rec {
		m.send(leavePkt)
	}
	s.broadcastOnMap(boxPkt)
	return nil
}
