package channel

import (
	"context"
	"math"
	"slices"
	"strconv"
	"strings"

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
		if etc := srv.etcData(); etc != nil {
			loadCashCatalogFromEtc(cat, etc)
		}
		hub.catalog = cat
	})
	return hub.catalog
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
				Period: int32(data.GetIntPathDefault("Period", c, 1)),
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

// handleEnterCashShop handles Recv_ENTER_CASHSHOP (0x28).
// Port of net/server/channel/handlers/EnterCashShopHandler.java.
func (s *session) handleEnterCashShop(ctx context.Context) error {
	p := s.player
	hub := economyOf(s.srv)

	switch {
	case p.cashShopBlocked:
		s.send(chat.EnableActions())
		return nil
	case s.eventInstance() != nil:
		s.refuseShop(eventForbids, chat.EnableActions())
		return nil
	case s.inDungeon():
		s.refuseShop(dungeonForbids, chat.EnableActions())
		return nil
	case p.chat.inCashShop:
		return nil
	}
	if err := s.leaveForShop(ctx); err != nil {
		return err
	}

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
	p.giftNotes += len(gifts) // CashShop.java loadGifts: each may be answered with a note
	cat := hub.getCatalog(s.srv)
	shown := map[*character.Item]bool{}
	for i := range gifts {
		// a gift went into the locker when it was made
		at := slices.IndexFunc(locker, func(it *character.Item) bool {
			return !shown[it] && it.SN == gifts[i].SN && it.GiftFrom == gifts[i].FromName
		})
		if at >= 0 {
			shown[locker[at]] = true
			gifts[i].Item = cloneItem(locker[at])
		} else if entry, ok := cat.items[gifts[i].SN]; ok {
			gifts[i].Item = s.srv.buildCashItem(entry, gifts[i].FromName)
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
	s.leaveFieldForShop()
	return s.srv.saveLast(ctx, p)
}

// showCashLocker is PacketCreator.java showCashInventory, of the open cash shop.
func (s *session) showCashLocker(ctx context.Context) error {
	hub, p := economyOf(s.srv), s.player
	acct, err := hub.store.AccountEconomy(ctx, p.Char.AccountID)
	if err != nil {
		return err
	}
	hub.mu.Lock()
	var locker []*character.Item
	if state := hub.cashShop[p.Char.ID]; state != nil {
		locker = state.locker
	}
	hub.mu.Unlock()
	s.send(showCashInventoryPacket(locker, p.Char.AccountID, 4, acct.CharSlots))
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

	if !p.chat.inCashShop { // the shop waits for an answer
		acct, err := hub.store.AccountEconomy(ctx, p.Char.AccountID)
		if err != nil {
			return err
		}
		s.send(showCashPacket(acct.NXCredit, acct.MaplePoint, acct.NXPrepaid))
		return nil
	}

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
		if isCashStore(entry.ItemID) && p.Char.Level < 16 || isMapleLife(entry.ItemID) && p.Char.Level < 30 {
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
		it := s.srv.newCashItem(ctx, entry, "")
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
		bought := make([]*character.Item, 0, len(partSNs))
		for _, psn := range partSNs {
			pe, ok := cat.items[psn]
			if !ok {
				continue
			}
			bought = append(bought, s.srv.newCashItem(ctx, pe, ""))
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
		if message == "" || len(message) > maxGiftMessage {
			sendCash()
			return nil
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
		giftItem := s.srv.newCashItem(ctx, entry, p.Char.Name)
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

		s.takePet(ctx, it)
		inv := p.Char.Inventory(it.InventoryType())
		slot := inv.NextFreeSlot()
		it.Position = slot
		inv.AddItem(it)
		p.unsaved = true
		s.takeRing(ctx, it)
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
		if found.PetID > -1 && p.petIndex(found.PetID) >= 0 {
			s.popup("You cannot put the pet you currently equip into the Cash Shop inventory.")
			sendCash()
			return nil
		}
		if slices.Contains(weddingRings, found.ItemID) || isWeddingToken(found.ItemID) {
			s.popup("You cannot put relationship items into the Cash Shop inventory.")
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

	case csOpBuyQuestItem:
		if s.buyQuestItem(r, cat) { // a refusal is answered by its message alone
			sendCash()
		}

	case csOpBuyFriendRing:
		if err := s.buyFriendshipRing(ctx, r, cat, st); err != nil {
			return err
		}
		sendCash()

	case csOpWorldTransfer:
		enable, err := s.buyWorldTransfer(ctx, r, cat, st)
		if err != nil {
			return err
		}
		if enable {
			sendCash()
		}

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
	// What is given of one item counts together, and must fit before the code is used up.
	items := s.couponItems(rewards)
	if !s.canReceive(items.check) {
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
	cash := func(kind int, quantity int32) {
		if err := hub.store.ModifyCash(ctx, p.Char.AccountID, kind, quantity); err != nil {
			s.log.Error("could not give the cash of a coupon", "character", p.Char.ID, "kind", kind, "quantity", quantity, "err", err)
		}
	}
	for _, rw := range rewards {
		switch rw.Type {
		case 0: // mesos
			s.playerGainMeso(rw.Quantity, false)
			mesos += rw.Quantity
		case 1: // maplePoint
			cash(cashMaplePoint, rw.Quantity)
			maplePoints += rw.Quantity
		case 2: // nxPrepaid
			cash(cashNXPrepaid, rw.Quantity)
			nxPrepaid += rw.Quantity
		case 3: // nxCredit + nxPrepaid/5000
			cash(cashNXCredit, rw.Quantity)
			nxCredit += rw.Quantity
			if bonus := rw.Quantity / 5000; bonus > 0 {
				cash(cashNXPrepaid, bonus)
				nxPrepaid += bonus
			}
		case 4: // nxCredit
			cash(cashNXCredit, rw.Quantity)
			nxCredit += rw.Quantity
		}
	}
	for _, it := range items.check {
		if s.srv.isCash(it.ItemID) {
			e := cashCatalogEntry{SN: couponItemSN, ItemID: it.ItemID, Count: it.Quantity}
			if character.IsPet(it.ItemID) {
				e.Period = 30
			}
			cashItems = append(cashItems, s.srv.newCashItem(ctx, e, ""))
			continue
		}
		if book := s.srv.book(); book != nil && it.InventoryType() == character.InventoryEquip {
			s.givePlayerItem(book.newEquip(it.ItemID))
		} else {
			s.givePlayerItem(it)
		}
		regItems = append(regItems, [2]int32{int32(it.Quantity), it.ItemID})
	}
	if len(cashItems) > 0 {
		hub.mu.Lock()
		st.locker = append(st.locker, cashItems...)
		snapshot := slices.Clone(st.locker)
		hub.mu.Unlock()
		if err := hub.store.SaveCashLocker(ctx, st.store, p.Char.AccountID, snapshot); err != nil {
			return err
		}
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

// couponItemList is what a coupon gives in items.
type couponItemList struct{ check []*character.Item }

// couponItems adds up the items of a coupon's rewards. One that the data does not name
// becomes a Blue Snail shell.
// Port of net/server/channel/handlers/CouponCodeHandler.java getNXCodeItems.
func (s *session) couponItems(rewards []couponReward) (list couponItemList) {
	book := s.srv.book()
	for _, rw := range rewards {
		if rw.Type < 5 {
			continue
		}
		id, quantity := rw.ItemID, rw.Quantity
		if book != nil {
			if _, named := book.ItemName(id); !named {
				s.log.Warn("a coupon gives an item that does not exist", "item", id)
				id, quantity = 4000000, 1
			}
		}
		q := int16(min(max(1, quantity), math.MaxInt16))
		if i := slices.IndexFunc(list.check, func(it *character.Item) bool { return it.ItemID == id }); i >= 0 {
			list.check[i].Quantity = int16(min(int(list.check[i].Quantity)+int(q), math.MaxInt16))
			continue
		}
		it := character.NewItem(id, 0, q)
		list.check = append(list.check, it)
	}
	return list
}
