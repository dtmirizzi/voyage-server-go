package channel

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The operations of the Maple Trade System: fixed-price sales, the Cart, auctions, the wanted
// list, Transfer Inventory and MY PAGE. Port of net/server/channel/handlers/MTSHandler.java.
//
// Listings are mts_items rows. transfer = 1 puts a row in its seller's Transfer Inventory.
// Buyers pay the price plus 500 NX and 7%. A bid takes the bidder's NX at once and gives it back
// when they are outbid. A wanted request holds its price until one of the items offered to it is
// bought, it is cancelled, or it runs out after 7 days.

// mtsLock is MTSHandler.LOCK: one request at a time, on every channel, so two buyers can't both
// get an item.
var mtsLock sync.Mutex

const (
	mtsHour = int64(time.Hour / time.Millisecond)
	mtsDay  = 24 * mtsHour
)

// mtsView is the page a character is on in the MTS.
type mtsView struct {
	tab, kind, page int32
	by              int32 // what a search matches: 0 the seller's name, else the item's
	search          string
}

// mtsCall is one request of one character.
type mtsCall struct {
	s     *session
	ctx   context.Context
	store economyStore
	view  *mtsView
	now   int64
}

// openMTS is what entering the MTS sends after the window itself. Port of the end of
// net/server/channel/handlers/EnterMTSHandler.java.
func (s *session) openMTS(ctx context.Context) error {
	hub, p := economyOf(s.srv), s.player
	view := &mtsView{tab: mtsTabForSale}
	hub.mu.Lock()
	hub.inMTS[p.Char.ID] = view
	hub.mu.Unlock()
	c := &mtsCall{s: s, ctx: ctx, store: hub.store, view: view, now: s.srv.now().UnixMilli()}
	if err := c.showCashShopCash(); err != nil {
		return err
	}
	mtsLock.Lock()
	defer mtsLock.Unlock()
	c.settle(s.log)
	listings, nx, err := c.store.MTSPopNotice(ctx, p.Char.ID)
	if err != nil {
		return err
	}
	s.send(mtsWantedListingOverPacket(nx, listings))
	return c.send(false)
}

// handleMTSOperation handles Recv_MTS_OPERATION (0xFD).
func (s *session) handleMTSOperation(ctx context.Context, r *packet.Reader) error {
	p, hub := s.player, economyOf(s.srv)
	hub.mu.Lock()
	view := hub.inMTS[p.Char.ID]
	hub.mu.Unlock()
	if view == nil || !p.chat.inCashShop {
		return nil
	}
	c := &mtsCall{s: s, ctx: ctx, store: hub.store, view: view, now: s.srv.now().UnixMilli()}
	if r.Available() == 0 {
		return c.showCash()
	}
	mtsLock.Lock()
	defer mtsLock.Unlock()
	c.settle(s.log)
	op := r.ReadUnsignedByte()
	var err error
	switch op {
	case 2:
		err = c.sell(r, false)
	case 3:
		err = c.sellToWanted(r)
	case 4:
		err = c.askFor(r)
	case 5:
		err = c.page(r)
	case 6:
		err = c.search(r)
	case 7:
		err = c.cancelSale(r.ReadInt())
	case 8:
		err = c.takeHome(r.ReadInt())
	case 9:
		err = c.cartAdd(r.ReadInt())
	case 10:
		err = c.cartRemove(r.ReadInt())
	case 11:
		err = c.buyList(r.ReadInt())
	case 12:
		err = c.buyOffer(r.ReadInt())
	case 13:
		err = c.cancelWanted(r.ReadInt())
	case 16, 17:
		err = c.buy(r.ReadInt())
	case 18:
		err = c.sell(r, true)
	case 19:
		id, base, added := r.ReadInt(), r.ReadInt(), r.ReadInt()
		err = c.bid(id, base, added)
	case 20:
		err = c.buyNow(r.ReadInt())
	default:
		s.log.Warn("unhandled MTS operation", "op", op)
	}
	if err != nil {
		s.log.Error("MTS request failed", "op", op, "err", err)
		c.result(0x18, 0)
	}
	return nil
}

func (c *mtsCall) id() int32 { return c.s.player.Char.ID }

func (c *mtsCall) result(mode byte, code ...byte) {
	if len(code) > 0 {
		c.s.send(mtsResultCodePacket(mode, code[0]))
		return
	}
	c.s.send(mtsResultPacket(mode))
}

func (c *mtsCall) cash() (accountEconomyInfo, error) {
	return c.store.AccountEconomy(c.ctx, c.s.player.Char.AccountID)
}

func (c *mtsCall) showCash() error {
	acct, err := c.cash()
	if err != nil {
		return err
	}
	c.s.send(showMTSCashPacket(acct.NXPrepaid, acct.MaplePoint))
	return nil
}

// showCashShopCash is Client.enableCSActions.
func (c *mtsCall) showCashShopCash() error {
	acct, err := c.cash()
	if err != nil {
		return err
	}
	c.s.send(showCashPacket(acct.NXCredit, acct.MaplePoint, acct.NXPrepaid))
	return nil
}

// canPay says whether the account has that much NX Prepaid, and says so to the client if not.
func (c *mtsCall) canPay(amount int32) (bool, error) {
	acct, err := c.cash()
	if err != nil {
		return false, err
	}
	if acct.NXPrepaid < amount {
		c.result(0x18, 0x42)
		return false, nil
	}
	return true, nil
}

func (c *mtsCall) charge(amount int32) error {
	return c.store.ModifyCash(c.ctx, c.s.player.Char.AccountID, cashNXPrepaid, -amount)
}

// credit gives NX to a character: a seller's pay or a refund.
func (c *mtsCall) credit(charID, amount int32) error {
	if amount <= 0 {
		return nil
	}
	account, err := c.store.AccountIDByCharID(c.ctx, charID)
	if err != nil {
		return err
	}
	return c.store.ModifyCash(c.ctx, account, cashNXPrepaid, amount)
}

func (c *mtsCall) history(charID int32, it *mtsItem, price, fee, status int32) error {
	return c.store.MTSInsertHistory(c.ctx, mtsHistoryRow{
		CharID: charID, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
		Price: price, Fee: fee, Status: status, Time: c.now,
	})
}

// toTransfer puts a listing into a character's Transfer Inventory.
func (c *mtsCall) toTransfer(it *mtsItem, owner int32) error {
	moved := *it
	moved.Seller, moved.Transfer, moved.Bidder, moved.Held = owner, 1, 0, 0
	return c.store.MTSUpdate(c.ctx, &moved)
}

func (c *mtsCall) returnOffers(wantedID int32) error {
	offers, _, err := c.store.MTSFind(c.ctx, mtsQuery{Tabs: []int32{mtsTabOffer}, Wanted: wantedID, Page: -1})
	if err != nil {
		return err
	}
	for _, offer := range offers {
		offer.Transfer = 1
		if err := c.store.MTSUpdate(c.ctx, offer); err != nil {
			return err
		}
	}
	return nil
}

// settle ends what ran out: an auction goes to its top bidder or back to its seller, a request's
// NX to its owner and its offers to their sellers, a listing back to its seller. Port of
// MTSHandler.settle.
func (c *mtsCall) settle(log *slog.Logger) {
	ended, _, err := c.store.MTSFind(c.ctx, mtsQuery{
		Tabs: []int32{mtsTabForSale, mtsTabWanted, mtsTabAuction}, EndedBy: c.now, Page: -1,
	})
	if err != nil {
		log.Error("could not settle the MTS", "err", err)
		return
	}
	for _, it := range ended {
		if err := c.settleOne(it); err != nil {
			log.Error("could not settle the MTS", "listing", it.ID, "err", err)
		}
	}
}

func (c *mtsCall) settleOne(it *mtsItem) error {
	switch {
	case it.Tab == mtsTabAuction && it.Bidder > 0:
		if err := c.toTransfer(it, it.Bidder); err != nil {
			return err
		}
		if err := c.credit(it.Seller, it.Bid); err != nil {
			return err
		}
		if err := c.history(it.Seller, it, it.Bid, 0, mtsHistSold); err != nil {
			return err
		}
		if err := c.history(it.Bidder, it, it.Bid, mtsFee(it.Bid), mtsHistBought); err != nil {
			return err
		}
	case it.Tab == mtsTabWanted:
		if err := c.store.MTSDelete(c.ctx, it.ID); err != nil {
			return err
		}
		if err := c.credit(it.Seller, it.Held); err != nil {
			return err
		}
		if err := c.returnOffers(it.ID); err != nil {
			return err
		}
		if err := c.store.MTSAddNotice(c.ctx, it.Seller, it.Held); err != nil {
			return err
		}
	default:
		if err := c.toTransfer(it, it.Seller); err != nil {
			return err
		}
	}
	return c.store.MTSCartClearItem(c.ctx, it.ID)
}

// Selling.

// readListed reads an item as the listing forms send it, returning its id, or false for a pet.
func readListed(r *packet.Reader) (itemID int32, ok bool) {
	kind := r.ReadSignedByte()
	itemID = r.ReadInt()
	cash := r.ReadSignedByte() != 0
	if cash {
		r.Skip(8)
	}
	r.Skip(8) // the end date
	switch kind {
	case 1:
		r.Skip(32) // slots, level and the stats
		r.ReadLengthPrefixedString()
		if cash {
			r.Skip(2 + 10 + 8 + 4)
		} else {
			r.Skip(2 + 10 + 8 + 8 + 4)
		}
	case 2:
		r.ReadShort()
		r.ReadLengthPrefixedString()
		r.ReadShort()
		if rechargeableListing(itemID) {
			r.Skip(8)
		}
	default:
		return 0, false
	}
	return itemID, true
}

func rechargeableListing(itemID int32) bool { return itemID/10000 == 207 || itemID/10000 == 233 }

// tradeRestricted: cash, untradeable, account-bound, quest and one-of-a-kind items.
func (c *mtsCall) tradeRestricted(itemID int32) bool {
	srv := c.s.srv
	if srv.isCash(itemID) {
		return true
	}
	book := srv.book()
	return book != nil && (book.use(itemID).dropRestricted || book.itemInfo(itemID).only)
}

// refusal is why an item can't go up (a reason code the client shows), or 0.
func (c *mtsCall) refusal(it *character.Item, itemID, quantity int32) byte {
	switch {
	case c.s.player.Char.Level < 10:
		return 0x53
	case rechargeableListing(itemID):
		return 0x52
	case it == nil || it.ItemID != itemID || quantity < 1 || int32(it.Quantity) < quantity,
		c.tradeRestricted(itemID), it.Expiration > 0, it.Flag&character.FlagUntradeable != 0:
		return 0x4F
	}
	return 0
}

// sell lists an item for a fixed price, or puts it up for auction.
func (c *mtsCall) sell(r *packet.Reader, auction bool) error {
	itemID, ok := readListed(r)
	if !ok {
		c.result(0x1E, 0x4F)
		return nil
	}
	slot := int16(r.ReadInt())
	quantity, price := r.ReadInt(), r.ReadInt()
	var buyNow, hours, step int32
	if auction {
		buyNow = r.ReadInt()
		hours = int32(r.ReadUnsignedByte())
		r.ReadSignedByte()
		step = r.ReadInt()
	}
	p := c.s.player
	invType := character.ItemInventoryType(itemID)
	if invType == character.InventoryEquip {
		quantity = 1
	}
	inv := p.Char.Inventory(invType)
	if inv == nil {
		c.result(0x1E, 0x4F)
		return nil
	}
	it := inv.Item(slot)
	why := c.refusal(it, itemID, quantity)
	if why == 0 && (price < mtsMinPrice || price > mtsMaxPrice) {
		why = 0x4F
	}
	if why == 0 && auction && (buyNow < mtsMinPrice || buyNow > mtsMaxPrice || step <= 0 ||
		int64(price)+int64(step) > int64(buyNow) || hours < 24 || hours > 168) {
		why = 0x4F
	}
	if why == 0 && p.Char.Meso < mtsListingFee {
		why = 0x43
	}
	if why != 0 {
		c.result(0x1E, why)
		return nil
	}
	_, active, err := c.store.MTSFind(c.ctx, mtsQuery{Tabs: []int32{mtsTabForSale, mtsTabAuction, mtsTabOffer}, Seller: c.id()})
	if err != nil {
		return err
	}
	if active >= mtsMaxListings {
		c.s.popup("You already have 10 items up for sale.")
		c.result(0x1E, 0)
		return nil
	}
	listed := cloneItem(it)
	listed.Quantity = int16(quantity)
	listing := &mtsItem{
		Tab: mtsTabForSale, Type: int32(invType), Seller: c.id(), SellerName: p.Char.Name, Price: price,
		BidIncre: step, BuyNow: buyNow, Ends: c.now + 7*mtsDay, Item: listed,
	}
	if auction {
		listing.Tab, listing.Ends = mtsTabAuction, c.now+int64(hours)*mtsHour
	}
	if _, err := c.store.MTSInsert(c.ctx, listing); err != nil {
		return err
	}
	c.s.take(inv, it, int16(quantity), false)
	c.s.addMeso(-mtsListingFee, false, false)
	c.result(0x1D)
	return c.send(true)
}

// cancelSale takes a listing down, unless it is an auction that already has bids.
func (c *mtsCall) cancelSale(id int32) error {
	it, err := c.store.MTSGet(c.ctx, id)
	if err != nil {
		return err
	}
	if it == nil || it.Seller != c.id() || it.Transfer != 0 || it.Tab == mtsTabWanted {
		why := byte(0)
		if it != nil && it.Transfer != 0 {
			why = 0x51
		}
		c.result(0x26, why)
		return nil
	}
	if it.Tab == mtsTabAuction && it.Bids > 0 {
		c.result(0x26, 0x4E)
		return nil
	}
	if err := c.toTransfer(it, c.id()); err != nil {
		return err
	}
	if err := c.store.MTSCartClearItem(c.ctx, id); err != nil {
		return err
	}
	if err := c.history(c.id(), it, it.Price, 0, mtsHistCancelled); err != nil {
		return err
	}
	c.result(0x25)
	return c.send(true)
}

// takeHome moves an item from Transfer Inventory into the bag, if there's room.
func (c *mtsCall) takeHome(id int32) error {
	listing, err := c.store.MTSGet(c.ctx, id)
	if err != nil {
		return err
	}
	if listing == nil || listing.Seller != c.id() || listing.Transfer != 1 {
		c.result(0x28, 0)
		return nil
	}
	it := cloneItem(listing.Item)
	if !c.s.hasSpace(it.ItemID, it.Quantity, it.Owner) {
		c.result(0x28, 0x47)
		return nil
	}
	if err := c.store.MTSDelete(c.ctx, id); err != nil {
		return err
	}
	kind := it.InventoryType()
	it.Position = c.s.player.Char.Inventory(kind).NextFreeSlot()
	c.s.putFromDrop(it)
	c.s.send(mtsConfirmTransferPacket(int(kind), int(it.Position)))
	return c.send(true)
}

// Buying.

// buy buys a fixed-price listing, from the lists or from the Cart.
func (c *mtsCall) buy(id int32) error {
	it, err := c.store.MTSGet(c.ctx, id)
	if err != nil {
		return err
	}
	if it == nil || it.Tab != mtsTabForSale || it.Transfer != 0 || it.Seller == c.id() {
		c.s.send(mtsFailBuyPacket())
		return nil
	}
	fee := mtsFee(it.Price)
	if ok, err := c.canPay(it.Price + fee); !ok {
		return err
	}
	if err := c.charge(it.Price + fee); err != nil {
		return err
	}
	if err := c.credit(it.Seller, it.Price); err != nil {
		return err
	}
	if err := c.toTransfer(it, c.id()); err != nil {
		return err
	}
	if err := c.store.MTSCartClearItem(c.ctx, id); err != nil {
		return err
	}
	if err := c.history(it.Seller, it, it.Price, 0, mtsHistSold); err != nil {
		return err
	}
	if err := c.history(c.id(), it, it.Price, fee, mtsHistBought); err != nil {
		return err
	}
	c.result(0x33)
	return c.send(true)
}

func (c *mtsCall) cartAdd(id int32) error {
	it, err := c.store.MTSGet(c.ctx, id)
	if err != nil {
		return err
	}
	placed := false
	if it != nil && it.Tab == mtsTabForSale && it.Transfer == 0 && it.Seller != c.id() {
		if placed, err = c.store.MTSCartAdd(c.ctx, c.id(), id); err != nil {
			return err
		}
	}
	if placed {
		c.result(0x29)
	} else {
		c.result(0x2A)
	}
	return c.send(true)
}

func (c *mtsCall) cartRemove(id int32) error {
	if err := c.store.MTSCartRemove(c.ctx, c.id(), id); err != nil {
		return err
	}
	c.result(0x2B)
	return c.send(true)
}

// Auctions.

// bid takes a listing, the highest bid the bidder saw, and what they add to it.
func (c *mtsCall) bid(id, base, added int32) error {
	it, err := c.store.MTSGet(c.ctx, id)
	if err != nil {
		return err
	}
	if it == nil || it.Tab != mtsTabAuction || it.Transfer != 0 || it.Ends <= c.now || it.Seller == c.id() {
		c.result(0x18, 0)
		return nil
	}
	if it.Bidder == c.id() {
		c.result(0x3C) // no consecutive bids
		return nil
	}
	current := it.Price
	if it.Bid > 0 {
		current = it.Bid
	}
	bid := int64(current) + int64(added)
	if base != current || added < it.BidIncre || bid >= int64(it.BuyNow) {
		c.result(0x18, 0)
		return c.send(true)
	}
	cost := int32(bid) + mtsFee(int32(bid))
	if ok, err := c.canPay(cost); !ok {
		return err
	}
	if err := c.charge(cost); err != nil {
		return err
	}
	if err := c.outbid(it); err != nil {
		return err
	}
	it.Bid, it.Bidder, it.Bids, it.Held = int32(bid), c.id(), it.Bids+1, cost
	if err := c.store.MTSUpdate(c.ctx, it); err != nil {
		return err
	}
	return c.send(true)
}

// buyNow buys an auctioned item outright; the top bidder gets their NX back.
func (c *mtsCall) buyNow(id int32) error {
	it, err := c.store.MTSGet(c.ctx, id)
	if err != nil {
		return err
	}
	if it == nil || it.Tab != mtsTabAuction || it.Transfer != 0 || it.Ends <= c.now || it.Seller == c.id() {
		c.result(0x36)
		return nil
	}
	fee := mtsFee(it.BuyNow)
	cost, refund := it.BuyNow+fee, int32(0)
	if it.Bidder == c.id() {
		refund = it.Held
	}
	if ok, err := c.canPay(cost - refund); !ok {
		return err
	}
	if it.Bidder == c.id() {
		err = c.credit(c.id(), it.Held) // their own bid back first, no "Bid Lost"
	} else {
		err = c.outbid(it)
	}
	if err != nil {
		return err
	}
	if err := c.charge(cost); err != nil {
		return err
	}
	if err := c.credit(it.Seller, it.BuyNow); err != nil {
		return err
	}
	if err := c.toTransfer(it, c.id()); err != nil {
		return err
	}
	if err := c.history(it.Seller, it, it.BuyNow, 0, mtsHistSold); err != nil {
		return err
	}
	if err := c.history(c.id(), it, it.BuyNow, fee, mtsHistBought); err != nil {
		return err
	}
	c.result(0x33)
	return c.send(true)
}

// outbid gives an auction's top bidder, if any, the NX they put down back, and a "Bid Lost".
func (c *mtsCall) outbid(it *mtsItem) error {
	if it.Bidder <= 0 {
		return nil
	}
	if err := c.credit(it.Bidder, it.Held); err != nil {
		return err
	}
	return c.history(it.Bidder, it, it.Bid, mtsFee(it.Bid), mtsHistBidLost)
}

// The wanted list.

// askFor asks for an item: the price, fee included, is held now.
func (c *mtsCall) askFor(r *packet.Reader) error {
	itemID, price, quantity := r.ReadInt(), r.ReadInt(), r.ReadInt()
	r.ReadShort()
	comment := r.ReadLengthPrefixedString()
	if text := []rune(comment); len(text) > 99 {
		comment = string(text[:99])
	}
	equip := character.ItemInventoryType(itemID) == character.InventoryEquip
	if equip {
		quantity = 1
	}
	book := c.s.srv.book()
	named := false
	if book != nil {
		_, named = book.ItemName(itemID)
	}
	if c.s.player.Char.Level < 10 || price < mtsMinPrice || price > mtsMaxPrice || quantity < 1 || quantity > 999 ||
		!named || c.tradeRestricted(itemID) || rechargeableListing(itemID) {
		c.result(0x38)
		return nil
	}
	if ok, err := c.canPay(price); !ok {
		return err
	}
	var it *character.Item
	if equip {
		it = character.NewEquip(itemID, 0, 0)
	} else {
		it = character.NewItem(itemID, 0, int16(quantity))
	}
	if err := c.charge(price); err != nil {
		return err
	}
	if _, err := c.store.MTSInsert(c.ctx, &mtsItem{
		Tab: mtsTabWanted, Type: int32(character.ItemInventoryType(itemID)), Seller: c.id(),
		SellerName: c.s.player.Char.Name, Price: price, Held: price, Comment: comment, Ends: c.now + 7*mtsDay, Item: it,
	}); err != nil {
		return err
	}
	c.result(0x37)
	return c.send(true)
}

// sellToWanted offers an item to someone's request: it leaves the bag and waits in the request's
// Buy List.
func (c *mtsCall) sellToWanted(r *packet.Reader) error {
	r.ReadSignedByte()
	slot := int16(r.ReadInt())
	itemID, listed := readListed(r)
	wantedID := int32(0)
	if listed {
		wantedID = r.ReadInt()
	}
	w, err := c.store.MTSGet(c.ctx, wantedID)
	if err != nil {
		return err
	}
	if w == nil || w.Tab != mtsTabWanted || w.Transfer != 0 || w.Ends <= c.now {
		c.result(0x20, 0x50) // cancelled or sold out
		return nil
	}
	quantity := w.Item.Quantity
	inv := c.s.player.Char.Inventory(character.ItemInventoryType(w.Item.ItemID))
	it := inv.Item(slot)
	why := c.refusal(it, w.Item.ItemID, int32(quantity))
	if w.Seller == c.id() || !listed || itemID != w.Item.ItemID || why != 0 {
		if why != 0x52 {
			why = 0
		}
		c.result(0x20, why)
		return nil
	}
	offered := cloneItem(it)
	offered.Quantity = quantity
	if _, err := c.store.MTSInsert(c.ctx, &mtsItem{
		Tab: mtsTabOffer, Type: int32(offered.InventoryType()), Seller: c.id(), SellerName: c.s.player.Char.Name,
		Price: w.Price, Ends: w.Ends, Wanted: w.ID, Item: offered,
	}); err != nil {
		return err
	}
	c.s.take(inv, it, quantity, false)
	c.result(0x1F)
	return c.send(true)
}

// buyList shows the items offered to one's own request.
func (c *mtsCall) buyList(id int32) error {
	w, err := c.store.MTSGet(c.ctx, id)
	if err != nil {
		return err
	}
	if w == nil || w.Tab != mtsTabWanted || w.Seller != c.id() || w.Transfer != 0 {
		c.result(0x2E)
		return nil
	}
	offers, _, err := c.store.MTSFind(c.ctx, mtsQuery{Tabs: []int32{mtsTabOffer}, Wanted: id, Page: -1})
	if err != nil {
		return err
	}
	c.s.send(c.s.srv.mtsBuyListPacket(c.s.player, shownListings(offers)))
	return nil
}

// buyOffer buys one item of a request's Buy List: the request's NX pays for it, and the other
// offers go back.
func (c *mtsCall) buyOffer(id int32) error {
	o, err := c.store.MTSGet(c.ctx, id)
	if err != nil {
		return err
	}
	var w *mtsItem
	if o != nil {
		if w, err = c.store.MTSGet(c.ctx, o.Wanted); err != nil {
			return err
		}
	}
	if o == nil || o.Tab != mtsTabOffer || o.Transfer != 0 || w == nil || w.Tab != mtsTabWanted || w.Seller != c.id() || w.Transfer != 0 {
		c.result(0x36)
		return nil
	}
	pay := mtsAfterFee(w.Price)
	if err := c.credit(o.Seller, pay); err != nil {
		return err
	}
	seller := o.Seller
	if err := c.toTransfer(o, c.id()); err != nil {
		return err
	}
	if err := c.returnOffers(w.ID); err != nil {
		return err
	}
	if err := c.store.MTSDelete(c.ctx, w.ID); err != nil {
		return err
	}
	if err := c.history(c.id(), w, w.Price, 0, mtsHistBought); err != nil {
		return err
	}
	if err := c.history(seller, w, pay, 0, mtsHistSold); err != nil {
		return err
	}
	c.result(0x35)
	return c.send(true)
}

// cancelWanted gives a request's NX back, and its offers to their sellers.
func (c *mtsCall) cancelWanted(id int32) error {
	w, err := c.store.MTSGet(c.ctx, id)
	if err != nil {
		return err
	}
	if w == nil || w.Tab != mtsTabWanted || w.Seller != c.id() || w.Transfer != 0 {
		c.result(0x32)
		return nil
	}
	if err := c.store.MTSDelete(c.ctx, w.ID); err != nil {
		return err
	}
	if err := c.credit(c.id(), w.Held); err != nil {
		return err
	}
	if err := c.returnOffers(w.ID); err != nil {
		return err
	}
	if err := c.history(c.id(), w, w.Price, 0, mtsHistCancelled); err != nil {
		return err
	}
	c.result(0x31)
	return c.send(true)
}

// The lists.

func (c *mtsCall) page(r *packet.Reader) error {
	tab, kind, page := r.ReadInt(), r.ReadInt(), r.ReadInt()
	if tab != c.view.tab || kind != c.view.kind {
		c.view.search = ""
	}
	c.view.tab, c.view.kind, c.view.page = tab, kind, page
	return c.send(true)
}

// search looks by the seller's name (0) or the item's, on the tab and category given.
func (c *mtsCall) search(r *packet.Reader) error {
	tab, kind := r.ReadInt(), r.ReadInt()
	r.ReadInt()
	by := r.ReadInt()
	c.view.search = r.ReadLengthPrefixedString()
	c.view.tab, c.view.kind, c.view.page, c.view.by = tab, kind, 0, by
	return c.send(true)
}

// send sends the page the character is on, its Transfer Inventory, Not Yet Sold and NX. After
// an operation it is MTSHandler.refresh; on entry the NX comes first and nothing frees the shop.
func (c *mtsCall) send(afterwards bool) error {
	srv, p := c.s.srv, c.s.player
	if !afterwards {
		if err := c.showCash(); err != nil {
			return err
		}
	}
	items, pages, err := c.list()
	if err != nil {
		return err
	}
	c.s.send(srv.sendMTSPacket(p, items, int(c.view.tab), int(c.view.kind), int(max(0, c.view.page)), pages))
	transfer, _, err := c.store.MTSFind(c.ctx, mtsQuery{Transfer: 1, Seller: c.id(), Page: -1})
	if err != nil {
		return err
	}
	c.s.send(srv.mtsTransferInventoryPacket(p, shownListings(transfer)))
	unsold, _, err := c.store.MTSFind(c.ctx, mtsQuery{Tabs: []int32{mtsTabForSale, mtsTabAuction, mtsTabOffer}, Seller: c.id(), Page: -1})
	if err != nil {
		return err
	}
	c.s.send(srv.mtsNotYetSoldPacket(p, shownListings(unsold)))
	if !afterwards {
		return nil
	}
	if err := c.showCash(); err != nil {
		return err
	}
	return c.showCashShopCash()
}

// list is the character's page of FOR SALE, WANTED or AUCTION by category, or of MY PAGE, and
// how many pages there are.
func (c *mtsCall) list() ([]*mtsItem, int, error) {
	v, page := c.view, int(max(0, c.view.page))
	pages := func(total int) int { return (total + mtsPageSize - 1) / mtsPageSize }
	q := mtsQuery{Page: page}
	if v.tab != mtsTabMyPage {
		q.Tabs, q.Type = []int32{v.tab}, v.kind
		switch {
		case v.search == "":
		case v.by != 0:
			q.ByItem, q.ItemIDs = true, c.itemsNamed(v.search)
		default:
			q.SellerLike = v.search
		}
	} else {
		switch v.kind {
		case mtsMyOffers:
			q.Tabs, q.Seller = []int32{mtsTabWanted}, c.id()
		case mtsMyHistory:
			items, total, err := c.historyPage(page)
			return items, pages(total), err
		case mtsMyAuctions:
			q.Tabs, q.SellerOrBidder = []int32{mtsTabAuction}, c.id()
		default:
			q.CartOf = c.id()
		}
	}
	found, total, err := c.store.MTSFind(c.ctx, q)
	if err != nil {
		return nil, 0, err
	}
	shown := shownListings(found)
	if v.tab == mtsTabMyPage && v.kind == mtsMyAuctions {
		for _, it := range shown {
			it.Status = mtsBidding
			if it.Seller == c.id() {
				it.Status = mtsExhibit
			}
		}
	}
	return shown, pages(total), nil
}

// itemsNamed is the ids of up to 2000 items whose name holds the text.
func (c *mtsCall) itemsNamed(text string) []int32 {
	book := c.s.srv.book()
	if book == nil {
		return nil
	}
	text = strings.ToLower(text)
	var ids []int32
	for _, item := range book.allItems() {
		if len(ids) < 2000 && strings.Contains(strings.ToLower(item.name), text) {
			ids = append(ids, item.id)
		}
	}
	return ids
}

func (c *mtsCall) historyPage(page int) ([]*mtsItem, int, error) {
	rows, err := c.store.MTSListHistory(c.ctx, c.id())
	if err != nil {
		return nil, 0, err
	}
	total := len(rows)
	start := min(page*mtsPageSize, total)
	var items []*mtsItem
	for _, h := range rows[start:min(start+mtsPageSize, total)] {
		var it *character.Item
		if character.ItemInventoryType(h.ItemID) == character.InventoryEquip {
			it = character.NewEquip(h.ItemID, 0, 0)
		} else {
			it = character.NewItem(h.ItemID, 0, int16(h.Quantity))
		}
		items = append(items, &mtsItem{ID: h.ID, Seller: c.id(), Price: h.Price, Fee: h.Fee, Status: int16(h.Status), Ends: h.Time, Item: it})
	}
	return items, total, nil
}

// shownListings readies rows for the client: an auction shows its highest bid, or else its
// starting price, with that bid's fee; nothing else shows bidding. Port of MTSHandler.info.
func shownListings(rows []*mtsItem) []*mtsItem {
	shown := slices.Clone(rows)
	for i, row := range rows {
		it := *row
		switch it.Tab {
		case mtsTabAuction:
			if it.Bid <= 0 {
				it.Bid = it.Price
			}
			it.Fee = mtsFee(it.Bid)
		case mtsTabWanted, mtsTabOffer:
			it.Fee, it.Bids, it.BidIncre, it.Bid, it.BuyNow = 0, 0, 0, 0, 0
		default:
			it.Fee, it.Bids, it.BidIncre, it.Bid, it.BuyNow = mtsFee(it.Price), 0, 0, 0, 0
		}
		shown[i] = &it
	}
	return shown
}
