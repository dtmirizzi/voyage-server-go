package channel

import (
	"context"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// =============================================================================
// Subsystem 4: Maple Trade System / MTS (0x9C, 0xFB, 0xFC, 0xFD)
// =============================================================================

// handleEnterMTS handles Recv_ENTER_MTS (0x9C).
// Port of net/server/channel/handlers/EnterMTSHandler.java.
func (s *session) handleEnterMTS(ctx context.Context) error {
	p := s.player
	hub := economyOf(s.srv)

	// BLOCKED_SERVER frees the client's transfer lock. USE_MTS is seen to in
	// host_ops_config.go.
	m := mapData(p.Map)
	switch {
	case s.eventInstance() != nil:
		s.refuseShop(eventForbids, blockedServer(3))
		return nil
	case s.inDungeon():
		s.refuseShop(dungeonForbids, blockedServer(3))
		return nil
	case m != nil && m.HasFieldLimit(gamemap.FieldLimitCannotMigrate):
		s.popup("You can't do it here in this map.")
		s.send(blockedServer(3))
		return nil
	case p.Char.HP <= 0:
		s.send(blockedServer(3))
		return nil
	case p.Char.Level < 10:
		s.send(blockedServer(5))
		s.send(chat.EnableActions())
		return nil
	}
	if err := s.leaveForShop(ctx); err != nil {
		return err
	}
	if err := s.srv.saveLast(ctx, p); err != nil {
		return err
	}
	s.leaveFieldForShop()

	hub.mtsMu.Lock()
	defer hub.mtsMu.Unlock()

	_ = hub.store.MTSSettle(ctx, s.srv.now().UnixMilli())

	acct, err := hub.store.AccountEconomy(ctx, p.Char.AccountID)
	if err != nil {
		return err
	}
	hub.mu.Lock()
	hub.inMTS[p.Char.ID] = true
	hub.mu.Unlock()

	page0, total, _ := hub.store.MTSList(ctx, mtsTabForSale, 0, 0, "", p.Char.ID, 0)
	pages := (total + mtsPageSize - 1) / mtsPageSize
	notSold, _ := hub.store.MTSNotYetSold(ctx, p.Char.ID)
	transfer, _ := hub.store.MTSTransferInv(ctx, p.Char.ID)

	s.send(s.srv.openCashShopPacket(p, acct.Name, nil, true))
	s.send(s.srv.sendMTSPacket(p, page0, mtsTabForSale, 0, 0, pages))
	s.send(s.srv.mtsNotYetSoldPacket(p, notSold))
	s.send(s.srv.mtsTransferInventoryPacket(p, transfer))
	s.send(showMTSCashPacket(acct.NXPrepaid, acct.MaplePoint))

	if listings, nx, ok, _ := hub.store.MTSPopNotice(ctx, p.Char.ID); ok && listings > 0 {
		s.send(mtsWantedListingOverPacket(nx, listings))
	}
	return nil
}

// handleMTSCharge handles Recv_MTS_CHARGE (0xFB).
// Port of net/server/channel/handlers/MTSChargeHandler.java.
func (s *session) handleMTSCharge() {
	s.send(packet.NewOpcodeWriter(opcodes.Send_MTS_CHARGE_RESULT))
}

// handleMTSCheckCash handles Recv_MTS_CHECK_CASH (0xFC).
// Port of net/server/channel/handlers/MTSCheckCashHandler.java.
func (s *session) handleMTSCheckCash(ctx context.Context) error {
	hub := economyOf(s.srv)
	acct, err := hub.store.AccountEconomy(ctx, s.player.Char.AccountID)
	if err != nil {
		return err
	}
	s.send(showMTSCashPacket(acct.NXPrepaid, acct.MaplePoint))
	return nil
}

// handleMTSOperation handles Recv_MTS_OPERATION (0xFD).
// Port of net/server/channel/handlers/MTSHandler.java.
func (s *session) handleMTSOperation(ctx context.Context, r *packet.Reader) error {
	p := s.player
	hub := economyOf(s.srv)

	hub.mtsMu.Lock()
	defer hub.mtsMu.Unlock()

	nowMs := s.srv.now().UnixMilli()
	_ = hub.store.MTSSettle(ctx, nowMs)

	refresh := func(tab, itemType, page, subMode int) {
		items, total, _ := hub.store.MTSList(ctx, tab, itemType, page, "", p.Char.ID, subMode)
		pages := (total + mtsPageSize - 1) / mtsPageSize
		notSold, _ := hub.store.MTSNotYetSold(ctx, p.Char.ID)
		transfer, _ := hub.store.MTSTransferInv(ctx, p.Char.ID)
		acct, _ := hub.store.AccountEconomy(ctx, p.Char.AccountID)
		s.send(s.srv.sendMTSPacket(p, items, tab, itemType, page, pages))
		s.send(s.srv.mtsNotYetSoldPacket(p, notSold))
		s.send(s.srv.mtsTransferInventoryPacket(p, transfer))
		s.send(showMTSCashPacket(acct.NXPrepaid, acct.MaplePoint))
	}

	op := r.ReadUnsignedByte()
	switch op {
	case 2, 18: // 2 = sell fixed-price, 18 = sell auction
		isAuction := op == 18
		invType, ok := character.InventoryTypeByID(int8(r.ReadInt()))
		if !ok {
			s.send(mtsResultCodePacket(0x1E, 0x4F))
			return nil
		}
		itemID := r.ReadInt()
		slot := r.ReadShort()
		quantity := int16(1)
		if r.Available() >= 2 {
			quantity = r.ReadShort()
		}
		var price, buyNow, bidIncre int32
		var durationHours int32 = 168
		if isAuction {
			price = r.ReadInt()
			if r.Available() >= 4 {
				buyNow = r.ReadInt()
			}
			if r.Available() >= 4 {
				bidIncre = r.ReadInt()
			}
			if r.Available() >= 4 {
				durationHours = max(24, min(168, r.ReadInt()))
			}
		} else {
			price = r.ReadInt()
		}
		if price < mtsMinPrice || price > mtsMaxPrice {
			s.send(mtsResultCodePacket(0x1E, 0x4F))
			return nil
		}
		if p.Char.Meso < mtsListingFee {
			s.send(mtsResultCodePacket(0x1E, 0x43)) // not enough mesos
			return nil
		}
		activeCount, _ := hub.store.MTSCountActive(ctx, p.Char.ID)
		if activeCount >= mtsMaxListings {
			s.send(mtsResultCodePacket(0x1E, 0x4F))
			return nil
		}
		it := p.Char.Inventory(invType).Item(slot)
		if it == nil || it.ItemID != itemID || it.Quantity < quantity || quantity <= 0 || it.Flag&character.FlagUntradeable != 0 || s.srv.isCash(it.ItemID) {
			s.send(mtsResultCodePacket(0x1E, 0x4F))
			return nil
		}
		removed, ok := s.removePlayerItemSlot(invType, slot, quantity)
		if !ok {
			s.send(mtsResultCodePacket(0x1E, 0x4F))
			return nil
		}
		s.playerGainMeso(-mtsListingFee, false)
		tab := int32(mtsTabForSale)
		ends := nowMs + mtsSaleDurationMs
		if isAuction {
			tab = mtsTabAuction
			ends = nowMs + int64(durationHours)*60*60*1000
			if bidIncre <= 0 {
				bidIncre = max(10, price/10)
			}
		}
		_, err := hub.store.MTSInsert(ctx, &mtsItem{
			Tab:        tab,
			Type:       int32(invType),
			Seller:     p.Char.ID,
			SellerName: p.Char.Name,
			Price:      price,
			BidIncre:   bidIncre,
			BuyNow:     buyNow,
			Ends:       ends,
			Item:       removed,
		})
		if err != nil {
			s.givePlayerItem(removed)
			s.playerGainMeso(mtsListingFee, false)
			return err
		}
		s.send(mtsResultPacket(0x1D))
		refresh(int(tab), 0, 0, 0)

	case 3: // sellToWanted (offer an item to a wanted request)
		wantedID := r.ReadInt()
		invType, ok := character.InventoryTypeByID(int8(r.ReadInt()))
		if !ok {
			s.send(mtsResultPacket(0x20))
			return nil
		}
		slot := r.ReadShort()
		quantity := int16(1)
		if r.Available() >= 2 {
			quantity = r.ReadShort()
		}
		wanted, err := hub.store.MTSGet(ctx, wantedID)
		if err != nil || wanted == nil || wanted.Tab != mtsTabWanted || wanted.Transfer != 0 || wanted.Seller == p.Char.ID {
			s.send(mtsResultPacket(0x20))
			return nil
		}
		it := p.Char.Inventory(invType).Item(slot)
		if it == nil || it.ItemID != wanted.Item.ItemID || it.Quantity < quantity || quantity < wanted.Item.Quantity {
			s.send(mtsResultPacket(0x20))
			return nil
		}
		removed, ok := s.removePlayerItemSlot(invType, slot, wanted.Item.Quantity)
		if !ok {
			s.send(mtsResultPacket(0x20))
			return nil
		}
		_, err = hub.store.MTSInsert(ctx, &mtsItem{
			Tab:        mtsTabWanted,
			Type:       int32(invType),
			Seller:     p.Char.ID,
			SellerName: p.Char.Name,
			Price:      wanted.Price,
			Transfer:   2,
			Wanted:     wanted.ID,
			Ends:       wanted.Ends,
			Item:       removed,
		})
		if err != nil {
			s.givePlayerItem(removed)
			return err
		}
		s.send(mtsResultPacket(0x1F))
		refresh(mtsTabWanted, 0, 0, 0)

	case 4: // askFor (create a wanted request, holding price + fee in NX Prepaid)
		itemID := r.ReadInt()
		price := r.ReadInt()
		quantity := int16(1)
		if r.Available() >= 2 {
			quantity = max(1, r.ReadShort())
		}
		comment := ""
		if r.Available() >= 2 {
			comment = r.ReadLengthPrefixedString()
		}
		if price < mtsMinPrice || price > mtsMaxPrice {
			s.send(mtsResultPacket(0x38))
			return nil
		}
		totalHold := price + mtsFee(price)
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashNXPrepaid, totalHold)
		if err != nil || !paid {
			s.send(mtsResultPacket(0x38))
			return nil
		}
		invType := character.ItemInventoryType(itemID)
		var it *character.Item
		if invType == character.InventoryEquip {
			it = character.NewEquip(itemID, 0, 0)
		} else {
			it = character.NewItem(itemID, 0, quantity)
		}
		_, err = hub.store.MTSInsert(ctx, &mtsItem{
			Tab:        mtsTabWanted,
			Type:       int32(invType),
			Seller:     p.Char.ID,
			SellerName: p.Char.Name,
			Price:      price,
			Held:       totalHold,
			Comment:    comment,
			Ends:       nowMs + mtsWantedDurationMs,
			Item:       it,
		})
		if err != nil {
			_ = hub.store.ModifyCash(ctx, p.Char.AccountID, cashNXPrepaid, totalHold)
			return err
		}
		s.send(mtsResultPacket(0x37))
		refresh(mtsTabWanted, 0, 0, 0)

	case 5: // browse page
		tab := int(r.ReadInt())
		itemType := int(r.ReadInt())
		page := int(r.ReadInt())
		subMode := 0
		if tab == mtsTabMyPage {
			subMode = itemType
		}
		items, total, _ := hub.store.MTSList(ctx, tab, itemType, page, "", p.Char.ID, subMode)
		pages := (total + mtsPageSize - 1) / mtsPageSize
		s.send(s.srv.sendMTSPacket(p, items, tab, itemType, page, pages))

	case 6: // search
		tab := int(r.ReadInt())
		itemType := int(r.ReadInt())
		_ = r.ReadInt() // sort/mode
		query := r.ReadLengthPrefixedString()
		items, total, _ := hub.store.MTSList(ctx, tab, itemType, 0, query, p.Char.ID, 0)
		pages := (total + mtsPageSize - 1) / mtsPageSize
		s.send(s.srv.sendMTSPacket(p, items, tab, itemType, 0, pages))

	case 7: // cancelSale
		mtsID := r.ReadInt()
		it, err := hub.store.MTSGet(ctx, mtsID)
		if err != nil || it == nil || it.Seller != p.Char.ID || it.Transfer != 0 || (it.Tab == mtsTabAuction && it.Bids > 0) {
			s.send(mtsResultPacket(0x26))
			return nil
		}
		it.Transfer = 1
		if err := hub.store.MTSUpdate(ctx, it); err != nil {
			return err
		}
		_ = hub.store.MTSCartClearItem(ctx, it.ID)
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: p.Char.ID, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
			Price: it.Price, Status: mtsHistCancelled, Time: nowMs,
		})
		s.send(mtsResultPacket(0x25))
		refresh(int(it.Tab), 0, 0, 0)

	case 8: // takeHome (transfer inv -> player inventory)
		mtsID := r.ReadInt()
		it, err := hub.store.MTSGet(ctx, mtsID)
		if err != nil || it == nil || it.Seller != p.Char.ID || it.Transfer != 1 {
			s.send(mtsResultPacket(0x28))
			return nil
		}
		if !s.canPlayerHoldItems([]*character.Item{it.Item}) {
			s.send(mtsResultCodePacket(0x28, 0x47))
			return nil
		}
		if err := hub.store.MTSDelete(ctx, it.ID); err != nil {
			return err
		}
		s.givePlayerItem(it.Item)
		s.send(mtsConfirmTransferPacket(int(it.Item.InventoryType()), int(it.Item.Position)))
		refresh(mtsTabForSale, 0, 0, 0)

	case 9: // cartAdd
		mtsID := r.ReadInt()
		it, _ := hub.store.MTSGet(ctx, mtsID)
		if it == nil || it.Transfer != 0 || it.Seller == p.Char.ID {
			s.send(mtsResultPacket(0x2A))
			return nil
		}
		added, _ := hub.store.MTSCartAdd(ctx, p.Char.ID, mtsID)
		if !added {
			s.send(mtsResultPacket(0x2A))
			return nil
		}
		s.send(mtsResultPacket(0x29))

	case 10: // cartRemove
		mtsID := r.ReadInt()
		_ = hub.store.MTSCartRemove(ctx, p.Char.ID, mtsID)
		s.send(mtsResultPacket(0x2B))
		refresh(mtsTabMyPage, 0, 0, 0)

	case 11: // buyList (view offers on my wanted request)
		wantedID := r.ReadInt()
		wanted, _ := hub.store.MTSGet(ctx, wantedID)
		if wanted == nil || wanted.Tab != mtsTabWanted || wanted.Seller != p.Char.ID {
			s.send(mtsResultPacket(0x2E))
			return nil
		}
		offers, _ := hub.store.MTSWantedOffers(ctx, wantedID)
		s.send(s.srv.mtsBuyListPacket(p, offers))

	case 12: // buyOffer (accept an offered item on my wanted request)
		offerID := r.ReadInt()
		offer, _ := hub.store.MTSGet(ctx, offerID)
		if offer == nil || offer.Transfer != 2 || offer.Wanted <= 0 {
			s.send(mtsResultPacket(0x36))
			return nil
		}
		wanted, _ := hub.store.MTSGet(ctx, offer.Wanted)
		if wanted == nil || wanted.Tab != mtsTabWanted || wanted.Seller != p.Char.ID || wanted.Transfer != 0 {
			s.send(mtsResultPacket(0x36))
			return nil
		}
		// Credit offerer with wanted.Price, move offered item to requester's transfer inv, return other offers.
		if offerAcc, err := hub.store.AccountIDByCharID(ctx, offer.Seller); err == nil {
			_ = hub.store.ModifyCash(ctx, offerAcc, cashNXPrepaid, wanted.Price)
		}
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: offer.Seller, ItemID: offer.Item.ItemID, Quantity: int32(offer.Item.Quantity),
			Price: wanted.Price, Status: mtsHistSold, Time: nowMs,
		})
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: p.Char.ID, ItemID: offer.Item.ItemID, Quantity: int32(offer.Item.Quantity),
			Price: wanted.Price, Fee: wanted.Held - wanted.Price, Status: mtsHistBought, Time: nowMs,
		})
		offer.Seller = p.Char.ID
		offer.SellerName = p.Char.Name
		offer.Transfer = 1
		offer.Wanted = 0
		_ = hub.store.MTSUpdate(ctx, offer)
		_ = hub.store.MTSReturnOtherOffers(ctx, wanted.ID, offer.ID)
		_ = hub.store.MTSDelete(ctx, wanted.ID)
		s.send(mtsResultPacket(0x35))
		refresh(mtsTabWanted, 0, 0, 0)

	case 13: // cancelWanted (refund held NX + return offers)
		wantedID := r.ReadInt()
		wanted, _ := hub.store.MTSGet(ctx, wantedID)
		if wanted == nil || wanted.Tab != mtsTabWanted || wanted.Seller != p.Char.ID || wanted.Transfer != 0 {
			s.send(mtsResultPacket(0x32))
			return nil
		}
		if wanted.Held > 0 {
			_ = hub.store.ModifyCash(ctx, p.Char.AccountID, cashNXPrepaid, wanted.Held)
		}
		_ = hub.store.MTSReturnOtherOffers(ctx, wanted.ID, 0)
		_ = hub.store.MTSDelete(ctx, wanted.ID)
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: p.Char.ID, ItemID: wanted.Item.ItemID, Quantity: int32(wanted.Item.Quantity),
			Price: wanted.Price, Status: mtsHistCancelled, Time: nowMs,
		})
		s.send(mtsResultPacket(0x31))
		refresh(mtsTabWanted, 0, 0, 0)

	case 16, 17: // buy fixed-price item (16=browse, 17=cart)
		mtsID := r.ReadInt()
		it, _ := hub.store.MTSGet(ctx, mtsID)
		if it == nil || it.Tab != mtsTabForSale || it.Transfer != 0 || it.Seller == p.Char.ID {
			s.send(mtsFailBuyPacket())
			return nil
		}
		totalCost := it.Price + mtsFee(it.Price)
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashNXPrepaid, totalCost)
		if err != nil || !paid {
			s.send(mtsFailBuyPacket())
			return nil
		}
		sellerID := it.Seller
		if sellerAcc, err := hub.store.AccountIDByCharID(ctx, sellerID); err == nil {
			_ = hub.store.ModifyCash(ctx, sellerAcc, cashNXPrepaid, it.Price)
		}
		it.Seller = p.Char.ID
		it.SellerName = p.Char.Name
		it.Transfer = 1
		_ = hub.store.MTSUpdate(ctx, it)
		_ = hub.store.MTSCartClearItem(ctx, it.ID)
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: sellerID, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
			Price: it.Price, Status: mtsHistSold, Time: nowMs,
		})
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: p.Char.ID, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
			Price: it.Price, Fee: totalCost - it.Price, Status: mtsHistBought, Time: nowMs,
		})
		s.send(mtsResultPacket(0x33))
		refresh(mtsTabForSale, 0, 0, 0)

	case 19: // bid on auction
		mtsID := r.ReadInt()
		bidAmount := r.ReadInt()
		it, _ := hub.store.MTSGet(ctx, mtsID)
		if it == nil || it.Tab != mtsTabAuction || it.Transfer != 0 || it.Seller == p.Char.ID {
			s.send(mtsFailBuyPacket())
			return nil
		}
		if it.Bidder == p.Char.ID {
			s.send(mtsResultPacket(0x3C)) // cannot bid consecutively
			return nil
		}
		minBid := it.Price
		if it.Bids > 0 {
			minBid = it.Bid + max(1, it.BidIncre)
		}
		if bidAmount < minBid || bidAmount > mtsMaxPrice {
			s.send(mtsFailBuyPacket())
			return nil
		}
		totalHold := bidAmount + mtsFee(bidAmount)
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashNXPrepaid, totalHold)
		if err != nil || !paid {
			s.send(mtsFailBuyPacket())
			return nil
		}
		// Refund previous highest bidder
		if it.Bidder > 0 && it.Held > 0 {
			if prevAcc, err := hub.store.AccountIDByCharID(ctx, it.Bidder); err == nil {
				_ = hub.store.ModifyCash(ctx, prevAcc, cashNXPrepaid, it.Held)
			}
		}
		it.Bid = bidAmount
		it.Bidder = p.Char.ID
		it.Bids++
		it.Held = totalHold
		_ = hub.store.MTSUpdate(ctx, it)
		s.send(mtsResultPacket(0x33))
		refresh(mtsTabAuction, 0, 0, 0)

	case 20: // buyNow on auction
		mtsID := r.ReadInt()
		it, _ := hub.store.MTSGet(ctx, mtsID)
		if it == nil || it.Tab != mtsTabAuction || it.Transfer != 0 || it.Seller == p.Char.ID || it.BuyNow <= 0 {
			s.send(mtsFailBuyPacket())
			return nil
		}
		totalCost := it.BuyNow + mtsFee(it.BuyNow)
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashNXPrepaid, totalCost)
		if err != nil || !paid {
			s.send(mtsFailBuyPacket())
			return nil
		}
		// Refund previous highest bidder if any
		if it.Bidder > 0 && it.Held > 0 {
			if prevAcc, err := hub.store.AccountIDByCharID(ctx, it.Bidder); err == nil {
				_ = hub.store.ModifyCash(ctx, prevAcc, cashNXPrepaid, it.Held)
			}
		}
		sellerID := it.Seller
		if sellerAcc, err := hub.store.AccountIDByCharID(ctx, sellerID); err == nil {
			_ = hub.store.ModifyCash(ctx, sellerAcc, cashNXPrepaid, it.BuyNow)
		}
		it.Seller = p.Char.ID
		it.SellerName = p.Char.Name
		it.Transfer = 1
		it.Held = 0
		_ = hub.store.MTSUpdate(ctx, it)
		_ = hub.store.MTSCartClearItem(ctx, it.ID)
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: sellerID, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
			Price: it.BuyNow, Status: mtsHistSold, Time: nowMs,
		})
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: p.Char.ID, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
			Price: it.BuyNow, Fee: totalCost - it.BuyNow, Status: mtsHistBought, Time: nowMs,
		})
		s.send(mtsResultPacket(0x33))
		refresh(mtsTabAuction, 0, 0, 0)
	}
	return nil
}
