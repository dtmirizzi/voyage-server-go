package channel

import (
	"context"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// --- Hired Merchant Handlers ---

func (s *session) piHandleMerchantPutItem(ctx context.Context, hub *economyHub, r *packet.Reader) error {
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
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID || len(hm.items) >= 16 {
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
	hm.items = append(hm.items, &shopItem{item: removed, bundles: bundles, perBundle: perBundle, price: price})
	rows := merchantRowsLocked(hm)
	upd := s.srv.updateHiredMerchantPacket(p, hm, true)
	hub.mu.Unlock()

	_ = hub.store.SaveMerchantItems(ctx, p.Char.ID, rows)
	s.send(upd)
	return nil
}

func (s *session) piHandleMerchantTakeBack(ctx context.Context, hub *economyHub, r *packet.Reader) error {
	p := s.player
	index := int(r.ReadShort())
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID || index < 0 || index >= len(hm.items) {
		hub.mu.Unlock()
		return nil
	}
	si := hm.items[index]
	hm.items = slices.Delete(hm.items, index, index+1)
	rows := merchantRowsLocked(hm)
	upd := s.srv.updateHiredMerchantPacket(p, hm, true)
	hub.mu.Unlock()

	if si.bundles > 0 {
		ret := cloneItem(si.item)
		_ = ret.SetQuantity(si.bundles * si.perBundle)
		s.givePlayerItem(ret)
	}
	_ = hub.store.SaveMerchantItems(ctx, p.Char.ID, rows)
	s.send(upd)
	return nil
}

func (s *session) piHandleMerchantBuy(ctx context.Context, hub *economyHub, r *packet.Reader) error {
	p := s.player
	index := int(r.ReadUnsignedByte())
	quantity := r.ReadShort()
	if quantity <= 0 {
		return nil
	}
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID == p.Char.ID || !hm.open || hm.inMaintenance || index < 0 || index >= len(hm.items) {
		hub.mu.Unlock()
		return nil
	}
	si := hm.items[index]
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
	hm.merchantMesos = int32(min(int64(hm.merchantMesos)+int64(net), math.MaxInt32))
	hm.sold = append(hm.sold, soldRecord{itemID: si.item.ItemID, quantity: quantity, mesos: int32(totalCost), buyer: p.Char.Name})
	ownerID := hm.ownerID
	newMesos := hm.merchantMesos
	rows := merchantRowsLocked(hm)
	updVisitor := s.srv.updateHiredMerchantPacket(p, hm, false)
	rec := merchantRecipientsLocked(hm, 0)
	left := int32(0) // of this item, as getQuantityLeft counts it
	for _, o := range hm.items {
		if o.item.ItemID == bought.ItemID {
			left += int32(o.bundles) * int32(o.perBundle)
		}
	}
	hub.mu.Unlock()

	s.playerGainMeso(-int32(totalCost), false)
	s.givePlayerItem(bought)
	s.announceItemSold(ownerID, bought.ItemID, quantity*si.perBundle, net, left)
	_ = hub.store.SetMerchantMesos(ctx, ownerID, newMesos)
	_ = hub.store.SaveMerchantItems(ctx, ownerID, rows)
	for _, m := range rec {
		m.send(updVisitor)
	}
	return nil
}

func (s *session) piHandleMerchantTakeMeso(ctx context.Context, hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID {
		hub.mu.Unlock()
		return nil
	}
	take := hm.merchantMesos
	hm.merchantMesos = 0
	hub.mu.Unlock()

	if take > 0 {
		s.playerGainMeso(take, false)
	}
	p.Char.MerchantMesos = 0
	p.unsaved = true
	_ = hub.store.SetMerchantMesos(ctx, p.Char.ID, 0)
	s.send(hiredMerchantMesoTakenPacket())
	return nil
}

func (s *session) piHandleMerchantOrganize(ctx context.Context, hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID {
		hub.mu.Unlock()
		return nil
	}
	hm.items = slices.DeleteFunc(hm.items, func(si *shopItem) bool { return si.bundles <= 0 })
	rows := merchantRowsLocked(hm)
	upd := s.srv.updateHiredMerchantPacket(p, hm, true)
	hub.mu.Unlock()

	_ = hub.store.SaveMerchantItems(ctx, p.Char.ID, rows)
	s.send(upd)
	return nil
}

func (s *session) piHandleMerchantMaintenanceOff(hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID {
		hub.mu.Unlock()
		return nil
	}
	hm.open = true
	hm.inMaintenance = false
	delete(hub.merchantByChar, p.Char.ID)
	boxPkt := updateHiredMerchantBoxPacket(hm)
	hub.mu.Unlock()

	s.send(hiredMerchantOwnerMaintenanceLeavePacket())
	s.broadcastOnMap(boxPkt)
	return nil
}

func (s *session) piHandleMerchantClose(ctx context.Context, hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	hm := hub.merchantByOwner[p.Char.ID]
	if hm == nil {
		hub.mu.Unlock()
		return nil
	}
	delete(hub.hiredMerchants, hm.objID)
	delete(hub.merchantByOwner, p.Char.ID)
	delete(hub.merchantByChar, p.Char.ID)
	var visitors []*member
	for i, v := range hm.visitors {
		if v != nil {
			delete(hub.merchantByChar, v.charID)
			visitors = append(visitors, v.member)
			hm.visitors[i] = nil
		}
	}
	leftItems := slices.Clone(hm.items)
	mesos := hm.merchantMesos
	hm.items = nil
	hm.merchantMesos = 0
	hub.mu.Unlock()

	// Return items that fit; leave anything that doesn't fit in Fredrick storage.
	var remaining []merchantItemRow
	for _, si := range leftItems {
		if si.bundles <= 0 {
			continue
		}
		ret := cloneItem(si.item)
		_ = ret.SetQuantity(si.bundles * si.perBundle)
		if !s.givePlayerItem(ret) {
			remaining = append(remaining, merchantItemRow{Item: cloneItem(si.item), Bundles: si.bundles})
		}
	}
	if mesos > 0 {
		s.playerGainMeso(mesos, false)
	}
	p.Char.HasMerchant = false
	p.Char.MerchantMesos = 0
	p.unsaved = true
	if len(remaining) == 0 {
		_ = hub.store.ClearMerchantStorage(ctx, p.Char.ID)
	} else {
		_ = hub.store.SetHasMerchant(ctx, p.Char.ID, false)
		_ = hub.store.SetMerchantMesos(ctx, p.Char.ID, 0)
		_ = hub.store.SaveMerchantItems(ctx, p.Char.ID, remaining)
	}
	for _, v := range visitors {
		v.send(leaveHiredMerchantPacket(0, 17))
	}
	s.send(hiredMerchantOwnerLeavePacket())
	s.broadcastOnMap(removeHiredMerchantBoxPacket(p.Char.ID))
	return nil
}

func (s *session) piHandleMerchantViewVisitors(hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID {
		hub.mu.Unlock()
		return nil
	}
	list := slices.Clone(hm.pastVisitors)
	hub.mu.Unlock()
	s.send(viewMerchantVisitorHistoryPacket(list))
	return nil
}

func (s *session) piHandleMerchantViewBlacklist(hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID {
		hub.mu.Unlock()
		return nil
	}
	names := make([]string, 0, len(hm.blacklist))
	for n := range hm.blacklist {
		names = append(names, n)
	}
	sort.Strings(names)
	hub.mu.Unlock()
	s.send(viewMerchantBlacklistPacket(names))
	return nil
}

func (s *session) piHandleMerchantAddBlacklist(hub *economyHub, r *packet.Reader) error {
	p := s.player
	name := strings.ToLower(strings.TrimSpace(r.ReadLengthPrefixedString()))
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm != nil && hm.ownerID == p.Char.ID && name != "" {
		hm.blacklist[name] = true
	}
	hub.mu.Unlock()
	return nil
}

func (s *session) piHandleMerchantRemoveBlacklist(hub *economyHub, r *packet.Reader) error {
	p := s.player
	name := strings.ToLower(strings.TrimSpace(r.ReadLengthPrefixedString()))
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm != nil && hm.ownerID == p.Char.ID {
		delete(hm.blacklist, name)
	}
	hub.mu.Unlock()
	return nil
}

func merchantRowsLocked(hm *hiredMerchant) []merchantItemRow {
	rows := make([]merchantItemRow, 0, len(hm.items))
	for _, si := range hm.items {
		if si.bundles > 0 {
			rows = append(rows, merchantItemRow{Item: cloneItem(si.item), Bundles: si.bundles})
		}
	}
	return rows
}

func shopRecipientsLocked(shop *playerShop, exceptCharID int32) []*member {
	var out []*member
	if shop.ownerMember != nil && shop.ownerID != exceptCharID {
		out = append(out, shop.ownerMember)
	}
	for _, v := range shop.visitors {
		if v != nil && v.charID != exceptCharID {
			out = append(out, v.member)
		}
	}
	return out
}

func merchantRecipientsLocked(hm *hiredMerchant, exceptCharID int32) []*member {
	var out []*member
	if hm.ownerMember != nil && hm.inMaintenance && hm.ownerID != exceptCharID {
		out = append(out, hm.ownerMember)
	}
	for _, v := range hm.visitors {
		if v != nil && v.charID != exceptCharID {
			out = append(out, v.member)
		}
	}
	return out
}
