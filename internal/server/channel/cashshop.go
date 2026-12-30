package channel

import (
	"context"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// =============================================================================
// Subsystem 3: Cash Shop (0x28, 0xE4, 0xE5) & Coupons (0xE6)
// =============================================================================

type cashCatalogEntry struct {
	SN     int32
	ItemID int32
	Count  int16
	Price  int32
	Period int32 // days; 0 = permanent
	OnSale bool
}

type cashCatalog struct {
	items    map[int32]cashCatalogEntry
	packages map[int32][]int32 // package itemID -> component SNs
}

type cashShopState struct {
	store    character.ItemStore
	locker   []*character.Item
	wishlist []int32
}

func (hub *economyHub) getCatalog(srv *Server) *cashCatalog {
	hub.catalogOnce.Do(func() {
		cat := &cashCatalog{
			items:    make(map[int32]cashCatalogEntry),
			packages: make(map[int32][]int32),
		}
		if srv.data != nil {
			if a, ok := srv.data.(*Assets); ok && a != nil && a.character != nil {
				// Assets opens sibling folders below ASSETS_PATH; attempt to read Etc/Commodity.img
				// and Etc/CashPackage.img if present on disk.
				if etcDir := findEtcDir(a); etcDir != "" {
					if etc, err := data.NewProvider(etcDir); err == nil {
						loadCashCatalogFromEtc(cat, etc)
					}
				}
			}
		}
		hub.catalog = cat
	})
	return hub.catalog
}

func findEtcDir(a *Assets) string {
	// Derive ASSETS_PATH from character provider's root name if possible; fallback empty.
	_ = a
	for _, cand := range []string{"Etc", "wz/Etc", "../Etc"} {
		if _, err := data.NewProvider(cand); err == nil {
			return cand
		}
	}
	return ""
}

func loadCashCatalogFromEtc(cat *cashCatalog, etc *data.Provider) {
	if n, err := etc.GetData("Commodity.img"); err == nil && n != nil {
		for _, c := range n.Children() {
			sn := int32(data.GetIntPathDefault("SN", c, 0))
			if sn == 0 {
				continue
			}
			cat.items[sn] = cashCatalogEntry{
				SN:     sn,
				ItemID: int32(data.GetIntPathDefault("ItemId", c, 0)),
				Count:  int16(max(1, data.GetIntPathDefault("Count", c, 1))),
				Price:  int32(data.GetIntPathDefault("Price", c, 0)),
				Period: int32(data.GetIntPathDefault("Period", c, 0)),
				OnSale: data.GetIntPathDefault("OnSale", c, 0) == 1,
			}
		}
	}
	if n, err := etc.GetData("CashPackage.img"); err == nil && n != nil {
		for _, pkg := range n.Children() {
			pkgID, err := strconv.Atoi(pkg.Name())
			if err != nil {
				continue
			}
			snNode := pkg.ChildByPath("SN")
			if snNode == nil {
				continue
			}
			var sns []int32
			for _, child := range snNode.Children() {
				if v := int32(data.GetIntConvert(child, 0)); v != 0 {
					sns = append(sns, v)
				}
			}
			cat.packages[int32(pkgID)] = sns
		}
	}
}

func makeCashShopItem(entry cashCatalogEntry, now time.Time, giftFrom string) *character.Item {
	var it *character.Item
	if character.ItemInventoryType(entry.ItemID) == character.InventoryEquip {
		it = character.NewEquip(entry.ItemID, 0, 0)
	} else {
		it = character.NewItem(entry.ItemID, 0, max(1, entry.Count))
	}
	it.SN = entry.SN
	it.GiftFrom = giftFrom
	_ = it.CashID()
	if entry.Period > 0 && !character.IsPermanentItem(entry.ItemID) {
		it.SetExpiration(now.UnixMilli() + int64(entry.Period)*24*60*60*1000)
	} else {
		it.SetExpiration(-1)
	}
	return it
}

// handleEnterCashShop handles Recv_ENTER_CASHSHOP (0x28).
// Port of net/server/channel/handlers/EnterCashShopHandler.java.
func (s *session) handleEnterCashShop(ctx context.Context) error {
	p := s.player
	hub := economyOf(s.srv)

	s.cancelAllDebuffs()
	p.chat.inCashShop = true
	s.srv.publish(p)
	s.srv.mu.Lock()
	s.srv.othersOnMap(p, func(o *member, _ *view) { o.send(removePlayer(p.Char.ID)) })
	s.srv.mu.Unlock()

	acct, err := hub.store.AccountEconomy(ctx, p.Char.AccountID)
	if err != nil {
		return err
	}
	csStore := cashStoreForJob(p.Char.Job)
	locker, err := hub.store.LoadCashLocker(ctx, csStore, p.Char.AccountID)
	if err != nil {
		return err
	}
	gifts, err := hub.store.LoadAndConsumeGifts(ctx, p.Char.ID)
	if err != nil {
		return err
	}
	cat := hub.getCatalog(s.srv)
	for i := range gifts {
		if entry, ok := cat.items[gifts[i].SN]; ok {
			gifts[i].Item = makeCashShopItem(entry, s.srv.now(), gifts[i].FromName)
		} else {
			it := character.NewItem(5000000, 0, 1)
			it.SN = gifts[i].SN
			it.GiftFrom = gifts[i].FromName
			gifts[i].Item = it
		}
		if gifts[i].RingID > -1 && gifts[i].Item.Equip != nil {
			gifts[i].Item.Equip.RingID = gifts[i].RingID
		}
	}
	wishlist, err := hub.store.LoadWishlist(ctx, p.Char.ID)
	if err != nil {
		return err
	}
	specials, _ := hub.store.LoadSpecialCashItems(ctx)

	hub.mu.Lock()
	hub.cashShop[p.Char.ID] = &cashShopState{
		store:    csStore,
		locker:   locker,
		wishlist: wishlist,
	}
	hub.mu.Unlock()

	s.send(s.srv.openCashShopPacket(p, acct.Name, specials, false))
	s.send(showCashInventoryPacket(locker, p.Char.AccountID, 4, acct.CharSlots))
	s.send(showGiftsPacket(gifts))
	s.send(showWishListPacket(wishlist, false))
	s.send(showCashPacket(acct.NXCredit, acct.MaplePoint, acct.NXPrepaid))
	return nil
}

// handleCheckCash handles Recv_CHECK_CASH (0xE4).
// Port of net/server/channel/handlers/TouchingCashShopHandler.java.
func (s *session) handleCheckCash(ctx context.Context) error {
	hub := economyOf(s.srv)
	acct, err := hub.store.AccountEconomy(ctx, s.player.Char.AccountID)
	if err != nil {
		return err
	}
	s.send(showCashPacket(acct.NXCredit, acct.MaplePoint, acct.NXPrepaid))
	return nil
}

// handleCashOperation handles Recv_CASHSHOP_OPERATION (0xE5).
// Port of net/server/channel/handlers/CashOperationHandler.java.
func (s *session) handleCashOperation(ctx context.Context, r *packet.Reader) error {
	p := s.player
	hub := economyOf(s.srv)
	cat := hub.getCatalog(s.srv)
	action := r.ReadUnsignedByte()

	hub.mu.Lock()
	st := hub.cashShop[p.Char.ID]
	if st == nil {
		st = &cashShopState{store: cashStoreForJob(p.Char.Job)}
		hub.cashShop[p.Char.ID] = st
	}
	hub.mu.Unlock()

	sendCash := func() {
		if acct, err := hub.store.AccountEconomy(ctx, p.Char.AccountID); err == nil {
			s.send(showCashPacket(acct.NXCredit, acct.MaplePoint, acct.NXPrepaid))
		}
	}

	switch action {
	case csOpBuy: // 0x03: buy single item
		r.Skip(1)
		cashType := int(r.ReadInt())
		sn := r.ReadInt()
		entry, ok := cat.items[sn]
		if !ok || !entry.OnSale || entry.Price < 0 {
			s.send(showCashShopMessagePacket(0x00))
			sendCash()
			return nil
		}
		if isRateCoupon(entry.ItemID) && s.srv.cmds.noRateCoupons.Load() {
			s.tell(chat.NoticePopup, "Rate coupons are currently unavailable to purchase.")
			sendCash()
			return nil
		}
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashType, entry.Price)
		if err != nil {
			return err
		}
		if !paid {
			s.send(showCashShopMessagePacket(csErrNoCash))
			sendCash()
			return nil
		}
		it := makeCashShopItem(entry, s.srv.now(), "")
		hub.mu.Lock()
		st.locker = append(st.locker, it)
		snapshot := slices.Clone(st.locker)
		hub.mu.Unlock()
		if err := hub.store.SaveCashLocker(ctx, st.store, p.Char.AccountID, snapshot); err != nil {
			return err
		}
		s.send(showBoughtCashItemPacket(it, p.Char.AccountID))
		sendCash()

	case csOpBuyPackage: // 0x1E: buy cash package
		r.Skip(1)
		cashType := int(r.ReadInt())
		sn := r.ReadInt()
		entry, ok := cat.items[sn]
		if !ok || !entry.OnSale || entry.Price < 0 {
			s.send(showCashShopMessagePacket(0x00))
			sendCash()
			return nil
		}
		partSNs := cat.packages[entry.ItemID]
		if len(partSNs) == 0 {
			s.send(showCashShopMessagePacket(0x00))
			sendCash()
			return nil
		}
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashType, entry.Price)
		if err != nil {
			return err
		}
		if !paid {
			s.send(showCashShopMessagePacket(csErrNoCash))
			sendCash()
			return nil
		}
		now := s.srv.now()
		bought := make([]*character.Item, 0, len(partSNs))
		for _, psn := range partSNs {
			pe, ok := cat.items[psn]
			if !ok {
				continue
			}
			bought = append(bought, makeCashShopItem(pe, now, ""))
		}
		hub.mu.Lock()
		st.locker = append(st.locker, bought...)
		snapshot := slices.Clone(st.locker)
		hub.mu.Unlock()
		if err := hub.store.SaveCashLocker(ctx, st.store, p.Char.AccountID, snapshot); err != nil {
			return err
		}
		s.send(showBoughtCashPackagePacket(bought, p.Char.AccountID))
		sendCash()

	case csOpGift: // 0x04: gift item to another player
		bday := r.ReadInt()
		sn := r.ReadInt()
		recipient := r.ReadLengthPrefixedString()
		message := r.ReadLengthPrefixedString()

		acct, err := hub.store.AccountEconomy(ctx, p.Char.AccountID)
		if err != nil {
			return err
		}
		if parseBirthdayYYYYMMDD(acct.Birthday) != bday {
			s.send(showGiftFailedPacket(csErrBadBirthday))
			return nil
		}
		recCID, recAccID, recJob, found, err := hub.store.CharInfoByName(ctx, recipient)
		if err != nil {
			return err
		}
		if !found {
			s.send(showGiftFailedPacket(csErrBadRecipient))
			return nil
		}
		if recAccID == p.Char.AccountID {
			s.send(showGiftFailedPacket(csErrSelfGift))
			return nil
		}
		entry, ok := cat.items[sn]
		if !ok || !entry.OnSale || entry.Price < 0 {
			s.send(showGiftFailedPacket(0x00))
			return nil
		}
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashNXPrepaid, entry.Price)
		if err != nil {
			return err
		}
		if !paid {
			s.send(showCashShopMessagePacket(csErrNoCash))
			sendCash()
			return nil
		}
		giftItem := makeCashShopItem(entry, s.srv.now(), p.Char.Name)
		recStore := cashStoreForJob(recJob)
		recLocker, _ := hub.store.LoadCashLocker(ctx, recStore, recAccID)
		recLocker = append(recLocker, giftItem)
		if err := hub.store.SaveCashLocker(ctx, recStore, recAccID, recLocker); err != nil {
			return err
		}
		if err := hub.store.InsertGift(ctx, recCID, p.Char.Name, message, sn, -1); err != nil {
			return err
		}
		_ = hub.store.InsertNote(ctx, recipient, p.Char.Name, message, s.srv.now().UnixMilli(), 0)
		s.send(showGiftSucceedPacket(recipient, entry))
		sendCash()

	case csOpWishlist: // 0x05: update 10 wishlist slots
		sns := make([]int32, 0, 10)
		for i := 0; i < 10 && r.Available() >= 4; i++ {
			if sn := r.ReadInt(); sn != 0 {
				sns = append(sns, sn)
			}
		}
		hub.mu.Lock()
		st.wishlist = sns
		hub.mu.Unlock()
		if err := hub.store.SaveWishlist(ctx, p.Char.ID, sns); err != nil {
			return err
		}
		s.send(showWishListPacket(sns, true))
		sendCash()

	case csOpExpandSlots: // 0x06: expand inventory tab slots (+4 or +8, max 96)
		r.Skip(1)
		cashType := int(r.ReadInt())
		mode := r.ReadUnsignedByte()
		var invType character.InventoryType
		var addSlots int8 = 4
		var cost int32 = 4000
		if mode == 0 {
			t, ok := character.InventoryTypeByID(int8(r.ReadUnsignedByte()))
			if !ok {
				sendCash()
				return nil
			}
			invType = t
		} else {
			sn := r.ReadInt()
			if entry, ok := cat.items[sn]; ok {
				cost = entry.Price
				switch entry.ItemID {
				case 9110000:
					invType = character.InventoryEquip
				case 9110001:
					invType = character.InventoryEquip
					addSlots = 8
				case 9110002:
					invType = character.InventoryUse
				case 9110003:
					invType = character.InventoryUse
					addSlots = 8
				case 9110004:
					invType = character.InventorySetup
				case 9110005:
					invType = character.InventorySetup
					addSlots = 8
				case 9110006:
					invType = character.InventoryEtc
				case 9110007:
					invType = character.InventoryEtc
					addSlots = 8
				default:
					invType = character.InventoryEquip
				}
			} else {
				sendCash()
				return nil
			}
		}
		inv := p.Char.Inventory(invType)
		if inv == nil || inv.SlotLimit() >= 96 {
			s.send(showCashShopMessagePacket(0x00))
			sendCash()
			return nil
		}
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashType, cost)
		if err != nil {
			return err
		}
		if !paid {
			s.send(showCashShopMessagePacket(csErrNoCash))
			sendCash()
			return nil
		}
		newLimit := min(96, int(inv.SlotLimit())+int(addSlots))
		inv.SetSlotLimit(newLimit)
		p.unsaved = true
		s.send(showBoughtInventorySlotsPacket(invType, int16(newLimit)))
		sendCash()

	case csOpTakeFromCS: // 0x0D: move item from CS locker into character inventory
		uniqueID := r.ReadLong()
		hub.mu.Lock()
		idx := slices.IndexFunc(st.locker, func(it *character.Item) bool { return itemUniqueID(it) == uniqueID })
		if idx < 0 {
			hub.mu.Unlock()
			sendCash()
			return nil
		}
		it := st.locker[idx]
		if !s.canPlayerHoldItems([]*character.Item{it}) {
			hub.mu.Unlock()
			s.send(showCashShopMessagePacket(csErrInvFull))
			sendCash()
			return nil
		}
		st.locker = slices.Delete(st.locker, idx, idx+1)
		snapshot := slices.Clone(st.locker)
		hub.mu.Unlock()

		inv := p.Char.Inventory(it.InventoryType())
		slot := inv.NextFreeSlot()
		it.Position = slot
		inv.AddItem(it)
		p.unsaved = true
		if err := hub.store.SaveCashLocker(ctx, st.store, p.Char.AccountID, snapshot); err != nil {
			return err
		}
		s.send(s.srv.takeFromCashInventoryPacket(p, it))
		sendCash()

	case csOpPutIntoCS: // 0x0E: move item from character inventory into CS locker
		uniqueID := r.ReadLong()
		invType, ok := character.InventoryTypeByID(int8(r.ReadUnsignedByte()))
		if !ok {
			sendCash()
			return nil
		}
		inv := p.Char.Inventory(invType)
		if inv == nil {
			sendCash()
			return nil
		}
		var found *character.Item
		for _, it := range inv.Items() {
			if itemUniqueID(it) == uniqueID {
				found = it
				break
			}
		}
		if found == nil {
			sendCash()
			return nil
		}
		inv.RemoveSlot(found.Position)
		p.unsaved = true
		hub.mu.Lock()
		st.locker = append(st.locker, found)
		snapshot := slices.Clone(st.locker)
		hub.mu.Unlock()
		if err := hub.store.SaveCashLocker(ctx, st.store, p.Char.AccountID, snapshot); err != nil {
			return err
		}
		s.send(putIntoCashInventoryPacket(found, p.Char.AccountID))
		sendCash()

	default:
		handled, err := s.cashOperationMore(ctx, action, r, cat, st)
		if err != nil {
			return err
		}
		if !handled {
			sendCash()
		}
	}
	return nil
}

func itemUniqueID(it *character.Item) int64 {
	if it.PetID > -1 {
		return int64(it.PetID)
	}
	if it.Equip != nil && it.Equip.RingID > -1 {
		return int64(it.Equip.RingID)
	}
	return int64(it.CashID())
}

// handleCouponCode handles Recv_COUPON_CODE (0xE6).
// Port of net/server/channel/handlers/CouponCodeHandler.java.
func (s *session) handleCouponCode(ctx context.Context, r *packet.Reader) error {
	p := s.player
	hub := economyOf(s.srv)
	r.Skip(2)
	code := strings.ToUpper(strings.TrimSpace(r.ReadLengthPrefixedString()))

	sendCash := func() {
		if acct, err := hub.store.AccountEconomy(ctx, p.Char.AccountID); err == nil {
			s.send(showCashPacket(acct.NXCredit, acct.MaplePoint, acct.NXPrepaid))
		}
	}

	hub.mu.Lock()
	fails := hub.failedCoupons[p.Char.ID]
	hub.mu.Unlock()
	if fails >= 3 {
		s.send(showCashShopMessagePacket(csErrThreeWrongCoupon))
		sendCash()
		return nil
	}

	codeID, retriever, expiration, found, err := hub.store.LookupCoupon(ctx, code)
	if err != nil {
		return err
	}
	if !found {
		hub.mu.Lock()
		hub.failedCoupons[p.Char.ID]++
		fails = hub.failedCoupons[p.Char.ID]
		hub.mu.Unlock()
		if fails >= 3 {
			s.send(showCashShopMessagePacket(csErrThreeWrongCoupon))
		} else {
			s.send(showCashShopMessagePacket(csErrWrongCoupon))
		}
		sendCash()
		return nil
	}
	if retriever.Valid {
		s.send(showCashShopMessagePacket(csErrUsedCoupon))
		sendCash()
		return nil
	}
	if expiration > 0 && expiration < s.srv.now().UnixMilli() {
		s.send(showCashShopMessagePacket(csErrExpiredCoupon))
		sendCash()
		return nil
	}

	rewards, err := hub.store.LoadCouponItems(ctx, codeID)
	if err != nil {
		return err
	}
	// Pre-check inventory space for regular items.
	var regularCheck []*character.Item
	for _, rw := range rewards {
		if rw.Type >= 5 && !s.srv.isCash(rw.ItemID) {
			regularCheck = append(regularCheck, character.NewItem(rw.ItemID, 0, int16(min(rw.Quantity, math.MaxInt16))))
		}
	}
	if !s.canPlayerHoldItems(regularCheck) {
		s.send(showCashShopMessagePacket(csErrInvFull))
		sendCash()
		return nil
	}

	claimed, err := hub.store.ClaimCoupon(ctx, codeID, p.Char.Name)
	if err != nil {
		return err
	}
	if !claimed {
		s.send(showCashShopMessagePacket(csErrUsedCoupon))
		sendCash()
		return nil
	}
	hub.mu.Lock()
	hub.failedCoupons[p.Char.ID] = 0
	st := hub.cashShop[p.Char.ID]
	if st == nil {
		st = &cashShopState{store: cashStoreForJob(p.Char.Job)}
		hub.cashShop[p.Char.ID] = st
	}
	hub.mu.Unlock()

	var (
		mesos       int32
		maplePoints int32
		nxCredit    int32
		nxPrepaid   int32
		cashItems   []*character.Item
		regItems    [][2]int32 // [qty, itemID]
	)
	for _, rw := range rewards {
		switch rw.Type {
		case 0: // mesos
			s.playerGainMeso(rw.Quantity, false)
			mesos += rw.Quantity
		case 1: // maplePoint
			_ = hub.store.ModifyCash(ctx, p.Char.AccountID, cashMaplePoint, rw.Quantity)
			maplePoints += rw.Quantity
		case 2: // nxPrepaid
			_ = hub.store.ModifyCash(ctx, p.Char.AccountID, cashNXPrepaid, rw.Quantity)
			nxPrepaid += rw.Quantity
		case 3: // nxCredit + nxPrepaid/5000
			_ = hub.store.ModifyCash(ctx, p.Char.AccountID, cashNXCredit, rw.Quantity)
			nxCredit += rw.Quantity
			if bonus := rw.Quantity / 5000; bonus > 0 {
				_ = hub.store.ModifyCash(ctx, p.Char.AccountID, cashNXPrepaid, bonus)
				nxPrepaid += bonus
			}
		case 4: // nxCredit
			_ = hub.store.ModifyCash(ctx, p.Char.AccountID, cashNXCredit, rw.Quantity)
			nxCredit += rw.Quantity
		default: // item
			qty := int16(min(max(1, rw.Quantity), math.MaxInt16))
			if s.srv.isCash(rw.ItemID) {
				var it *character.Item
				if character.ItemInventoryType(rw.ItemID) == character.InventoryEquip {
					it = character.NewEquip(rw.ItemID, 0, 0)
				} else {
					it = character.NewItem(rw.ItemID, 0, qty)
				}
				_ = it.CashID()
				cashItems = append(cashItems, it)
			} else {
				var it *character.Item
				if character.ItemInventoryType(rw.ItemID) == character.InventoryEquip {
					it = character.NewEquip(rw.ItemID, 0, 0)
				} else {
					it = character.NewItem(rw.ItemID, 0, qty)
				}
				s.givePlayerItem(it)
				regItems = append(regItems, [2]int32{int32(qty), rw.ItemID})
			}
		}
	}
	if len(cashItems) > 0 {
		hub.mu.Lock()
		st.locker = append(st.locker, cashItems...)
		snapshot := slices.Clone(st.locker)
		hub.mu.Unlock()
		_ = hub.store.SaveCashLocker(ctx, st.store, p.Char.AccountID, snapshot)
	}
	if nxCredit > 0 || nxPrepaid > 0 {
		s.send(showBoughtQuestItemPacket(5021013))
	}
	if maplePoints > 0 || mesos > 0 || len(cashItems) > 0 || len(regItems) > 0 {
		s.send(showCouponRedeemedItemsPacket(p.Char.AccountID, maplePoints, mesos, cashItems, regItems))
	}
	sendCash()
	return nil
}
