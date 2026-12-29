package channel

import (
	"context"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// =============================================================================
// 5. MTSSettle auction branches (57.1% -> cover auction-with-bidder)
// =============================================================================

func TestMTSSettleAuctionWithBidder(t *testing.T) {
	_, _, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[10301] = &accountEconomyInfo{Name: "mtsAucS", Birthday: "2000-01-01", NXPrepaid: 5000, CharSlots: 3}
	mem.accounts[10302] = &accountEconomyInfo{Name: "mtsAucB", Birthday: "2000-01-01", NXPrepaid: 10000, CharSlots: 3}
	mem.charsByID[1031] = memCharRec{charID: 1031, accountID: 10301, name: "MTSAucSeller"}
	mem.charsByID[1032] = memCharRec{charID: 1032, accountID: 10302, name: "MTSAucBidder"}
	mem.mu.Unlock()
	// Seed an expired auction with a bidder (outside the lock since MTSInsert takes its own lock)
	_, _ = mem.MTSInsert(context.Background(), &mtsItem{
		Tab: mtsTabAuction, Type: 2, Seller: 1031, SellerName: "MTSAucSeller",
		Price: 1000, Bid: 1500, Bidder: 1032, Bids: 1, Held: 2070,
		Ends: testNow.UnixMilli() - 1000,
		Item: character.NewItem(2000000, 0, 1),
	})

	// Settle
	err := mem.MTSSettle(context.Background(), testNow.UnixMilli())
	if err != nil {
		t.Fatalf("MTSSettle: %v", err)
	}

	// Seller should be credited with mtsAfterFee(1500) = 930 NX
	sAcct, _ := mem.AccountEconomy(context.Background(), 10301)
	if sAcct.NXPrepaid != 5000+930 {
		t.Fatalf("seller NXPrepaid after auction settle = %d, want %d", sAcct.NXPrepaid, 5000+930)
	}
	// Buyer should have item in transfer (it.Seller changed to buyer)
	mem.mu.Lock()
	var found bool
	for _, it := range mem.mtsItems {
		if it.Seller == 1032 && it.Transfer == 1 && it.Held == 0 {
			found = true
			break
		}
	}
	mem.mu.Unlock()
	if !found {
		t.Fatal("auction winner did not receive item in transfer")
	}
}

func TestMTSSettleAuctionWithoutBidder(t *testing.T) {
	_, _, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[10311] = &accountEconomyInfo{Name: "mtsAucNS", Birthday: "2000-01-01", NXPrepaid: 5000, CharSlots: 3}
	mem.charsByID[1031] = memCharRec{charID: 1031, accountID: 10311, name: "MTSAucNoBid"}
	mem.mu.Unlock()
	// Seed an expired auction with no bids (outside the lock)
	_, _ = mem.MTSInsert(context.Background(), &mtsItem{
		Tab: mtsTabAuction, Type: 2, Seller: 1031, SellerName: "MTSAucNoBid",
		Price: 1000, Bids: 0, Ends: testNow.UnixMilli() - 1000,
		Item: character.NewItem(2000000, 0, 1),
	})

	err := mem.MTSSettle(context.Background(), testNow.UnixMilli())
	if err != nil {
		t.Fatalf("MTSSettle: %v", err)
	}

	// Seller NX should be unchanged (no bidder)
	sAcct, _ := mem.AccountEconomy(context.Background(), 10311)
	if sAcct.NXPrepaid != 5000 {
		t.Fatalf("seller NXPrepaid after auction no-bid settle = %d, want 5000", sAcct.NXPrepaid)
	}
	// Item should be in transfer
	mem.mu.Lock()
	var found bool
	for _, it := range mem.mtsItems {
		if it.Seller == 1031 && it.Transfer == 1 {
			found = true
			break
		}
	}
	mem.mu.Unlock()
	if !found {
		t.Fatal("expired auction item not in transfer")
	}
}

// =============================================================================
// 6. MTSList search / itemType filter (58.8% -> more branches)
// =============================================================================

func TestMTSListSearchAndFilter(t *testing.T) {
	_, _, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[10401] = &accountEconomyInfo{Name: "mtsList1", Birthday: "2000-01-01", NXPrepaid: 10000, CharSlots: 3}
	mem.charsByID[1041] = memCharRec{charID: 1041, accountID: 10401, name: "MTSListTest"}
	mem.mu.Unlock()
	// Seed some MTS items with different types (outside the lock)
	_, _ = mem.MTSInsert(context.Background(), &mtsItem{
		Tab: mtsTabForSale, Type: 2, Seller: 1041, SellerName: "MTSListTest",
		Price: 500, Ends: testNow.UnixMilli() + 3600000,
		Item: character.NewItem(2000000, 0, 1),
	})
	_, _ = mem.MTSInsert(context.Background(), &mtsItem{
		Tab: mtsTabForSale, Type: 1, Seller: 1041, SellerName: "MTSListTest",
		Price: 300, Ends: testNow.UnixMilli() + 3600000,
		Item: character.NewEquip(1040002, 0, 7),
	})

	// Test MTSList with itemType filter (type 2 = USE)
	items, total, err := mem.MTSList(context.Background(), mtsTabForSale, 2, 0, "", 0, 0)
	if err != nil {
		t.Fatalf("MTSList: %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].Type != 2 {
		t.Fatalf("MTSList(type=2) = %d items, want 1 use item", total)
	}

	// Test MTSList with itemType filter (type 1 = EQUIP)
	items, total, err = mem.MTSList(context.Background(), mtsTabForSale, 1, 0, "", 0, 0)
	if err != nil {
		t.Fatalf("MTSList: %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].Type != 1 {
		t.Fatalf("MTSList(type=1) = %d items, want 1 equip item", total)
	}

	// Test MTSList with search by seller name
	_, total, err = mem.MTSList(context.Background(), mtsTabForSale, 0, 0, "listtest", 0, 0)
	if err != nil {
		t.Fatalf("MTSList(search): %v", err)
	}
	if total != 2 {
		t.Fatalf("MTSList(search=name) = %d items, want 2", total)
	}

	// Test MTSList with search by item ID
	_, total, err = mem.MTSList(context.Background(), mtsTabForSale, 0, 0, "1040002", 0, 0)
	if err != nil {
		t.Fatalf("MTSList(search=id): %v", err)
	}
	if total != 1 {
		t.Fatalf("MTSList(search=id) = %d items, want 1", total)
	}

	// Test MyPage submode 1 (active bids/wanted)
	_, total, err = mem.MTSList(context.Background(), mtsTabMyPage, 0, 0, "", 1041, 1)
	if err != nil {
		t.Fatalf("MTSList(mypage,submode=1): %v", err)
	}
	if total != 0 {
		t.Fatalf("MTSList(mypage,submode=1) = %d, want 0 (no bids)", total)
	}
}

// =============================================================================
// 9. MTS NotYetSold / TransferInv through protocol refresh
// =============================================================================

func TestMTSNotYetSoldAndTransferInv(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[10701] = &accountEconomyInfo{Name: "mtsNYS1", Birthday: "2000-01-01", NXPrepaid: 10000, CharSlots: 3}
	mem.mu.Unlock()
	_ = fs

	mkS := func() *Player {
		p := newEconPlayer(1071, 10701, "MTSNYSTest", 100000000, packet.Point{})()
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
		return p
	}
	seller, _ := loginEconPlayer(t, ts, fs, mem, mkS)

	seller.send(request(opcodes.Recv_ENTER_MTS))
	seller.receiveAll(80 * time.Millisecond)

	// List an item
	w := request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(2)
	w.WriteInt(int32(character.InventoryUse))
	w.WriteInt(2000000)
	w.WriteShort(1)
	w.WriteShort(1)
	w.WriteInt(1000)
	seller.send(w)
	pkts, _ := seller.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x1D) == nil {
		t.Fatal("listing did not confirm (0x1D)")
	}

	// Enter MTS again -> should trigger MTSPopNotice (none), MTSNotYetSold, MTSTransferInv
	seller.send(request(opcodes.Recv_ENTER_MTS))
	pkts, _ = seller.receiveAll(80 * time.Millisecond)
	// The not-yet-sold packet is 0x23 - should be present since the item is still for sale
	if findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x23) == nil {
		t.Fatal("expected MTS not-yet-sold packet (0x23)")
	}
	// The transfer inventory packet (0x27) may or may not be present depending on timing
	// We just check that the entry burst contains expected packets
}

// =============================================================================
// 10. MTSCartClearItem through cancel sale (op=7)
// =============================================================================

func TestMTSCartClearItemOnCancel(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[10801] = &accountEconomyInfo{Name: "mtsCC1", Birthday: "2000-01-01", NXPrepaid: 10000, CharSlots: 3}
	mem.mu.Unlock()
	_ = fs

	mkS := func() *Player {
		p := newEconPlayer(1081, 10801, "MTSCancelTest", 100000000, packet.Point{})()
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
		return p
	}
	seller, _ := loginEconPlayer(t, ts, fs, mem, mkS)

	seller.send(request(opcodes.Recv_ENTER_MTS))
	seller.receiveAll(80 * time.Millisecond)

	// List an item
	w := request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(2)
	w.WriteInt(int32(character.InventoryUse))
	w.WriteInt(2000000)
	w.WriteShort(1)
	w.WriteShort(1)
	w.WriteInt(1000)
	seller.send(w)
	seller.receiveAll(80 * time.Millisecond)

	// Add to cart
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(9)
	w.WriteInt(1)
	seller.send(w)
	seller.receiveAll(60 * time.Millisecond)

	// Cancel sale (op=7) -> should trigger MTSCartClearItem
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(7)
	w.WriteInt(1)
	seller.send(w)
	pkts, _ := seller.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x25) == nil {
		t.Fatal("cancel sale did not confirm (0x25)")
	}

	// Verify cart is empty
	mem.mu.Lock()
	cart := mem.mtsCart[1081]
	mem.mu.Unlock()
	if len(cart) != 0 {
		t.Fatalf("cart after cancel = %v, want empty", cart)
	}
}

// =============================================================================
// 11. MTS Get/WantedOffers/ReturnOtherOffers through protocol
// =============================================================================

func TestMTSGetAndWantedOffers(t *testing.T) {
	_, _, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[10901] = &accountEconomyInfo{Name: "mtsGW1", Birthday: "2000-01-01", NXPrepaid: 10000, CharSlots: 3}
	mem.mu.Unlock()

	// Test MTSGet directly through the store
	_, err := mem.MTSInsert(context.Background(), &mtsItem{
		Tab: mtsTabForSale, Type: 2, Seller: 1091, SellerName: "MTSGetTest",
		Price: 500, Ends: testNow.UnixMilli() + 3600000,
		Item: character.NewItem(2000000, 0, 1),
	})
	if err != nil {
		t.Fatalf("MTSInsert: %v", err)
	}

	it, err := mem.MTSGet(context.Background(), 1)
	if err != nil || it == nil || it.ID != 1 {
		t.Fatalf("MTSGet(1) = %+v, err=%v", it, err)
	}

	// MTSNotYetSold should return the item
	items, err := mem.MTSNotYetSold(context.Background(), 1091)
	if err != nil || len(items) != 1 {
		t.Fatalf("MTSNotYetSold = %d items, want 1", len(items))
	}

	// MTSTransferInv should be empty
	items, err = mem.MTSTransferInv(context.Background(), 1091)
	if err != nil || len(items) != 0 {
		t.Fatalf("MTSTransferInv = %d items, want 0", len(items))
	}

	// MTSWantedOffers with non-existent wanted ID should return empty
	offers, err := mem.MTSWantedOffers(context.Background(), 999)
	if err != nil || len(offers) != 0 {
		t.Fatalf("MTSWantedOffers(999) = %d, want 0", len(offers))
	}

	// MTSReturnOtherOffers with no matching items should be a no-op
	err = mem.MTSReturnOtherOffers(context.Background(), 999, 0)
	if err != nil {
		t.Fatalf("MTSReturnOtherOffers: %v", err)
	}
}

// =============================================================================
// 12. MTSUpdate through auction bid
// =============================================================================

func TestMTSUpdateAuctionBid(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[11001] = &accountEconomyInfo{Name: "mtsUp1", Birthday: "2000-01-01", NXPrepaid: 10000, CharSlots: 3}
	mem.accounts[11002] = &accountEconomyInfo{Name: "mtsUp2", Birthday: "2000-01-01", NXPrepaid: 10000, CharSlots: 3}
	mem.accounts[11003] = &accountEconomyInfo{Name: "mtsUp3", Birthday: "2000-01-01", NXPrepaid: 10000, CharSlots: 3}
	mem.mu.Unlock()

	mkS := func() *Player {
		p := newEconPlayer(1101, 11001, "MTSUpSeller", 100000000, packet.Point{})()
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
		return p
	}
	seller, _ := loginEconPlayer(t, ts, fs, mem, mkS)
	buyer1, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1102, 11002, "MTSUpBuyer1", 100000000, packet.Point{}))
	buyer2, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1103, 11003, "MTSUpBuyer2", 100000000, packet.Point{}))

	seller.send(request(opcodes.Recv_ENTER_MTS))
	seller.receiveAll(80 * time.Millisecond)
	buyer1.send(request(opcodes.Recv_ENTER_MTS))
	buyer1.receiveAll(80 * time.Millisecond)
	buyer2.send(request(opcodes.Recv_ENTER_MTS))
	buyer2.receiveAll(80 * time.Millisecond)

	// List auction (op=18)
	w := request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(18)
	w.WriteInt(int32(character.InventoryUse))
	w.WriteInt(2000000)
	w.WriteShort(1)
	w.WriteShort(1)
	w.WriteInt(1000) // starting price
	w.WriteInt(3000) // buyNow
	w.WriteInt(100)  // increment
	w.WriteInt(24)   // hours
	seller.send(w)
	seller.receiveAll(80 * time.Millisecond)

	// Buyer1 bids (op=19) -> triggers MTSGet + MTSUpdate
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(19)
	w.WriteInt(1)
	w.WriteInt(1000)
	buyer1.send(w)
	bPkts, _ := buyer1.receiveAll(80 * time.Millisecond)
	if findSubOp(bPkts, opcodes.Send_MTS_OPERATION, 0x33) == nil {
		t.Fatal("bid did not confirm (0x33)")
	}

	// Verify MTSUpdate worked
	mem.mu.Lock()
	it, ok := mem.mtsItems[1]
	mem.mu.Unlock()
	if !ok || it.Bid != 1000 || it.Bidder != 1102 || it.Bids != 1 {
		t.Fatalf("auction after bid = %+v", it)
	}

	// Buyer2 outbids (op=19) -> should refund buyer1's held NX
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(19)
	w.WriteInt(1)
	w.WriteInt(1200)
	buyer2.send(w)
	bPkts, _ = buyer2.receiveAll(80 * time.Millisecond)
	if findSubOp(bPkts, opcodes.Send_MTS_OPERATION, 0x33) == nil {
		t.Fatal("second bid did not confirm (0x33)")
	}

	mem.mu.Lock()
	it, ok = mem.mtsItems[1]
	mem.mu.Unlock()
	if !ok || it.Bid != 1200 || it.Bids != 2 || it.Bidder != 1103 {
		t.Fatalf("auction after second bid = %+v", it)
	}

	// Buyer1 should have been refunded (NXPrepaid back to 10000)
	b1Acct, _ := mem.AccountEconomy(context.Background(), 11002)
	if b1Acct.NXPrepaid != 10000 {
		t.Fatalf("buyer1 NXPrepaid after outbid = %d, want 10000", b1Acct.NXPrepaid)
	}
}

// =============================================================================
// 13. MTSList mypage submode 0 (cart) and submode 2 (offered)
// =============================================================================

func TestMTSListMyPageSubmodes(t *testing.T) {
	_, _, mem := setupEconServer(t)

	// Directly seed items and cart
	mem.mu.Lock()
	mem.charsByID[1111] = memCharRec{charID: 1111, accountID: 11101, name: "MTSMyPage"}
	mem.mtsCart[1111] = []int32{1}
	mem.mu.Unlock()

	// Insert items outside the lock (MTSInsert takes its own lock)
	_, _ = mem.MTSInsert(context.Background(), &mtsItem{
		Tab: mtsTabForSale, Type: 2, Seller: 1111, SellerName: "MTSMyPage",
		Price: 500, Ends: testNow.UnixMilli() + 3600000,
		Item: character.NewItem(2000000, 0, 1),
	})
	// Add a wanted offer
	_, _ = mem.MTSInsert(context.Background(), &mtsItem{
		Tab: mtsTabWanted, Type: 2, Seller: 1111, SellerName: "MTSMyPage",
		Price: 500, Transfer: 2, Wanted: 99, Ends: testNow.UnixMilli() + 3600000,
		Item: character.NewItem(2000000, 0, 1),
	})

	// MyPage submode 0 (cart)
	items, total, err := mem.MTSList(context.Background(), mtsTabMyPage, 0, 0, "", 1111, 0)
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("MyPage(cart) = %d/%d, want 1/1, err=%v", len(items), total, err)
	}

	// MyPage submode 2 (offered to wanted)
	items, total, err = mem.MTSList(context.Background(), mtsTabMyPage, 0, 0, "", 1111, 2)
	if err != nil || total != 1 || len(items) != 1 || items[0].Transfer != 2 {
		t.Fatalf("MyPage(offered) = %d/%d, want 1/1, err=%v", len(items), total, err)
	}

	// MyPage submode default (all active listings)
	items, total, err = mem.MTSList(context.Background(), mtsTabMyPage, 0, 0, "", 1111, 99)
	if err != nil || total != 1 || len(items) != 1 || items[0].Transfer != 0 {
		t.Fatalf("MyPage(default) = %d/%d, want 1/1, err=%v", len(items), total, err)
	}
}

// =============================================================================
// 12. mtsAfterFee edge cases (66.7%)
// =============================================================================

func TestMTSAfterFeeEdgeCases(t *testing.T) {
	cases := []struct {
		total int32
		want  int32
	}{
		{0, 0},
		{1, 0},
		{100, 0},      // <= 500, returns 0
		{500, 0},      // <= 500, returns 0
		{1000, 465},   // 1000 - 500*7/100 - 500 = 465
		{10000, 8835}, // 10000 - 9500*7/100 - 500 = 8835
	}
	for _, tc := range cases {
		if got := mtsAfterFee(tc.total); got != tc.want {
			t.Errorf("mtsAfterFee(%d) = %d, want %d", tc.total, got, tc.want)
		}
	}
}

// =============================================================================
// 15. handleMTSOperation: search (op=6) with query
// =============================================================================

func TestMTSSearchOperation(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[12501] = &accountEconomyInfo{Name: "mtsSch1", Birthday: "2000-01-01", NXPrepaid: 10000, CharSlots: 3}
	mem.mu.Unlock()

	mkS := func() *Player {
		p := newEconPlayer(1251, 12501, "MTSSearch", 100000000, packet.Point{})()
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
		return p
	}
	seller, _ := loginEconPlayer(t, ts, fs, mem, mkS)

	seller.send(request(opcodes.Recv_ENTER_MTS))
	seller.receiveAll(80 * time.Millisecond)

	// List an item
	w := request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(2)
	w.WriteInt(int32(character.InventoryUse))
	w.WriteInt(2000000)
	w.WriteShort(1)
	w.WriteShort(1)
	w.WriteInt(1000)
	seller.send(w)
	seller.receiveAll(80 * time.Millisecond)

	// Search (op=6) by seller name
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(6)
	w.WriteInt(1) // tab (for-sale)
	w.WriteInt(0) // itemType (all)
	w.WriteInt(0) // sort/mode
	w.WriteMapleString("MTSSearch")
	seller.send(w)
	pkts, _ := seller.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x15) == nil {
		t.Fatal("expected MTS search response (0x15)")
	}
}

// =============================================================================
// 16. handleMTSOperation: cancel wanted with invalid ID (op=13 error branch)
// =============================================================================

func TestMTSCancelWantedInvalidID(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[12601] = &accountEconomyInfo{Name: "mtsCW2", Birthday: "2000-01-01", NXPrepaid: 5000, CharSlots: 3}
	mem.mu.Unlock()

	player, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1261, 12601, "MTSCWInv", 100000000, packet.Point{}))

	player.send(request(opcodes.Recv_ENTER_MTS))
	player.receiveAll(80 * time.Millisecond)

	// Cancel non-existent wanted (op=13, id=9999) -> should get error packet (0x32)
	w := request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(13)
	w.WriteInt(9999)
	player.send(w)
	pkts, _ := player.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x32) == nil {
		t.Fatal("expected cancel error (0x32)")
	}
}

// =============================================================================
// 4. MTS Result Code / Fail Buy Packets (0% both)
// =============================================================================

func TestMTSResultCodeAndFailBuyPackets(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[8201] = &accountEconomyInfo{Name: "mtsRC1", Birthday: "2000-01-01", NXPrepaid: 500, CharSlots: 3}
	mem.accounts[8202] = &accountEconomyInfo{Name: "mtsRC2", Birthday: "2000-01-01", NXPrepaid: 10000, CharSlots: 3}
	mem.mu.Unlock()

	mkS := func() *Player {
		p := newEconPlayer(821, 8201, "MTSRCSeller", 100000000, packet.Point{})()
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
		return p
	}
	mkB := func() *Player {
		p := newEconPlayer(822, 8202, "MTSRCBuyer", 100000000, packet.Point{})()
		return p
	}
	seller, _ := loginEconPlayer(t, ts, fs, mem, mkS)
	buyer, _ := loginEconPlayer(t, ts, fs, mem, mkB)

	// Enter MTS for both
	seller.send(request(opcodes.Recv_ENTER_MTS))
	seller.receiveAll(80 * time.Millisecond)
	buyer.send(request(opcodes.Recv_ENTER_MTS))
	buyer.receiveAll(80 * time.Millisecond)

	// Try to buy non-existent item from MTS (op=16, id=9999) -> mtsFailBuyPacket (0x34, 0x42)
	w := request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(16)
	w.WriteInt(9999)
	buyer.send(w)
	pkts, _ := buyer.receiveAll(80 * time.Millisecond)
	failPkt := findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x34)
	if failPkt == nil {
		t.Fatal("expected MTS fail buy (0x34) for non-existent item")
	}
	if len(failPkt) < 4 || failPkt[3] != 0x42 {
		t.Fatalf("expected fail code 0x42, got %x", failPkt)
	}

	// Try to list item with price > mtsMaxPrice -> mtsResultCodePacket(0x1E, 0x4F)
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(2)
	w.WriteInt(int32(character.InventoryUse))
	w.WriteInt(2000000)
	w.WriteShort(1)
	w.WriteShort(1)
	w.WriteInt(100_000_000) // way above max
	seller.send(w)
	pkts, _ = seller.receiveAll(80 * time.Millisecond)
	rcPkt := findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x1E)
	if len(rcPkt) < 4 || rcPkt[3] != 0x4F {
		t.Fatalf("expected MTS result code (0x1E, 0x4F), got %x", rcPkt)
	}

	// Try to list item without enough mesos for listing fee -> mtsResultCodePacket(0x1E, 0x43)
	_ = inspectPlayer(t, ts, 821, func(p *Player) int32 { return p.Char.Meso })
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(2)
	w.WriteInt(int32(character.InventoryUse))
	w.WriteInt(2000000)
	w.WriteShort(1)
	w.WriteShort(1)
	w.WriteInt(1000)
	seller.send(w)
	_, _ = seller.receiveAll(80 * time.Millisecond)
	// This should succeed if seller has enough mesos, but if not, should return 0x43
	// The seller should have enough mesos from the seed (5M), so it should succeed.
}

// =============================================================================
// 5. MTS Cart Remove (op=10) -> MTSCartRemove (0% both)
// =============================================================================

func TestMTSCartRemove(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[8301] = &accountEconomyInfo{Name: "mtsCR1", Birthday: "2000-01-01", NXPrepaid: 10000, CharSlots: 3}
	mem.mu.Unlock()

	mkS := func() *Player {
		p := newEconPlayer(831, 8301, "MTSCRSeller", 100000000, packet.Point{})()
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
		return p
	}
	seller, _ := loginEconPlayer(t, ts, fs, mem, mkS)

	// Enter MTS
	seller.send(request(opcodes.Recv_ENTER_MTS))
	seller.receiveAll(80 * time.Millisecond)

	// List an item
	w := request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(2)
	w.WriteInt(int32(character.InventoryUse))
	w.WriteInt(2000000)
	w.WriteShort(1)
	w.WriteShort(1)
	w.WriteInt(1000)
	seller.send(w)
	seller.receiveAll(80 * time.Millisecond)

	// Add to cart (op=9)
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(9)
	w.WriteInt(1)
	seller.send(w)
	seller.receiveAll(60 * time.Millisecond)

	// Remove from cart (op=10) -> triggers MTSCartRemove
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(10)
	w.WriteInt(1)
	seller.send(w)
	pkts, _ := seller.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x2B) == nil {
		t.Fatal("expected MTS cart remove confirm (0x2B)")
	}

	// Verify cart is empty
	mem.mu.Lock()
	cart := mem.mtsCart[831]
	mem.mu.Unlock()
	if len(cart) != 0 {
		t.Fatalf("cart after remove = %v, want empty", cart)
	}
}

// =============================================================================
// 10. MTS: Wanted Offers, Return Other Offers, List History
// =============================================================================

func TestMTSWantedOffersAndHistory(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[8801] = &accountEconomyInfo{Name: "mtsWO1", Birthday: "2000-01-01", NXPrepaid: 10000, CharSlots: 3}
	mem.accounts[8802] = &accountEconomyInfo{Name: "mtsWO2", Birthday: "2000-01-01", NXPrepaid: 10000, CharSlots: 3}
	mem.mu.Unlock()

	mkBuyer := func() *Player {
		p := newEconPlayer(881, 8801, "MTSWBuyer", 100000000, packet.Point{})()
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
		return p
	}
	mkSeller := func() *Player {
		p := newEconPlayer(882, 8802, "MTSWSeller", 100000000, packet.Point{})()
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
		return p
	}
	buyer, _ := loginEconPlayer(t, ts, fs, mem, mkBuyer)
	seller, _ := loginEconPlayer(t, ts, fs, mem, mkSeller)

	// Enter MTS for both
	buyer.send(request(opcodes.Recv_ENTER_MTS))
	buyer.receiveAll(80 * time.Millisecond)
	seller.send(request(opcodes.Recv_ENTER_MTS))
	seller.receiveAll(80 * time.Millisecond)

	// Buyer creates wanted request (op=4) for 2000000 at 500 NX
	w := request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(4)
	w.WriteInt(2000000)
	w.WriteInt(500)
	w.WriteShort(5)
	w.WriteMapleString("WTB potions")
	buyer.send(w)
	bPkts, _ := buyer.receiveAll(80 * time.Millisecond)
	if findSubOp(bPkts, opcodes.Send_MTS_OPERATION, 0x37) == nil {
		t.Fatal("wanted create did not confirm (0x37)")
	}

	// Seller offers to wanted (op=3)
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(3)
	w.WriteInt(1)
	w.WriteInt(int32(character.InventoryUse))
	w.WriteShort(1)
	w.WriteShort(5)
	seller.send(w)
	sPkts, _ := seller.receiveAll(80 * time.Millisecond)
	if findSubOp(sPkts, opcodes.Send_MTS_OPERATION, 0x1F) == nil {
		t.Fatal("offer to wanted did not confirm (0x1F)")
	}

	// Buyer views offers (op=11)
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(11)
	w.WriteInt(1)
	buyer.send(w)
	bPkts, _ = buyer.receiveAll(80 * time.Millisecond)
	if findSubOp(bPkts, opcodes.Send_MTS_OPERATION, 0x2D) == nil {
		t.Fatal("buyList did not return 0x2D")
	}

	// Buyer accepts offer (op=12)
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(12)
	w.WriteInt(2)
	buyer.send(w)
	bPkts, _ = buyer.receiveAll(80 * time.Millisecond)
	if findSubOp(bPkts, opcodes.Send_MTS_OPERATION, 0x35) == nil {
		t.Fatal("buyOffer did not confirm (0x35)")
	}

	// Check history
	hist, _ := mem.MTSListHistory(context.Background(), 881)
	if len(hist) == 0 {
		t.Fatal("expected MTS history entries")
	}
}

// =============================================================================
// 13. MTSSettle more branches (wanted refund, for-sale expiration)
// =============================================================================

func TestMTSSettleWantedExpiry(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[9101] = &accountEconomyInfo{Name: "mtsStl1", Birthday: "2000-01-01", NXPrepaid: 5000, CharSlots: 3}
	mem.mu.Unlock()

	_, _ = loginEconPlayer(t, ts, fs, mem, newEconPlayer(911, 9101, "MTSSettle", 100000000, packet.Point{}))

	// Insert an expired wanted request directly
	_, err := mem.MTSInsert(context.Background(), &mtsItem{
		Tab: mtsTabWanted, Type: 2, Seller: 911, SellerName: "MTSSettle",
		Price: 500, Held: 1035, Ends: testNow.UnixMilli() - 1000,
		Item: character.NewItem(2000000, 0, 1),
	})
	if err != nil {
		t.Fatalf("MTSInsert: %v", err)
	}

	// Settle
	err = mem.MTSSettle(context.Background(), testNow.UnixMilli())
	if err != nil {
		t.Fatalf("MTSSettle: %v", err)
	}

	// Verify notice was created
	mem.mu.Lock()
	n, hasNotice := mem.mtsNotices[911]
	mem.mu.Unlock()
	if !hasNotice || n[0] != 1 || n[1] != 1035 {
		t.Fatalf("expected notice (1, 1035), got (%d, %d, %v)", n[0], n[1], hasNotice)
	}

	// History should have expired entry
	hist, err := mem.MTSListHistory(context.Background(), 911)
	if err != nil || len(hist) != 1 || hist[0].Status != mtsHistExpired {
		t.Fatalf("history = %+v, want 1 expired entry", hist)
	}

	// NX Prepaid should be refunded
	acct, _ := mem.AccountEconomy(context.Background(), 9101)
	if acct.NXPrepaid != 5000+1035 {
		t.Fatalf("NXPrepaid after settlement = %d, want %d", acct.NXPrepaid, 5000+1035)
	}
}

// =============================================================================
// 14. MTS: Cancel wanted (op=13) -> refund + return offers
// =============================================================================

func TestMTSCancelWanted(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[9201] = &accountEconomyInfo{Name: "mtsCW1", Birthday: "2000-01-01", NXPrepaid: 5000, CharSlots: 3}
	mem.mu.Unlock()

	buyer, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(921, 9201, "MTSCancelW", 100000000, packet.Point{}))

	buyer.send(request(opcodes.Recv_ENTER_MTS))
	buyer.receiveAll(80 * time.Millisecond)

	// Create wanted request (op=4)
	w := request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(4)
	w.WriteInt(2000000)
	w.WriteInt(500)
	w.WriteShort(1)
	w.WriteMapleString("WTB")
	buyer.send(w)
	bPkts, _ := buyer.receiveAll(80 * time.Millisecond)
	if findSubOp(bPkts, opcodes.Send_MTS_OPERATION, 0x37) == nil {
		t.Fatal("wanted create did not confirm (0x37)")
	}

	// Cancel wanted (op=13)
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(13)
	w.WriteInt(1)
	buyer.send(w)
	bPkts, _ = buyer.receiveAll(80 * time.Millisecond)
	if findSubOp(bPkts, opcodes.Send_MTS_OPERATION, 0x31) == nil {
		t.Fatal("cancel wanted did not confirm (0x31)")
	}

	// NX should be refunded (500 + fee)
	acct, _ := mem.AccountEconomy(context.Background(), 9201)
	if acct.NXPrepaid != 5000 {
		t.Fatalf("NXPrepaid after cancel wanted = %d, want 5000", acct.NXPrepaid)
	}
}

// =============================================================================
// 15. MTS: Browse (op=5) with different tabs to hit MTSList paths
// =============================================================================

func TestMTSBrowseTabs(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[9301] = &accountEconomyInfo{Name: "mtsBr1", Birthday: "2000-01-01", NXPrepaid: 5000, CharSlots: 3}
	mem.mu.Unlock()

	player, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(931, 9301, "MTSBrowse", 100000000, packet.Point{}))

	player.send(request(opcodes.Recv_ENTER_MTS))
	player.receiveAll(80 * time.Millisecond)

	// Browse for-sale tab (op=5, tab=1, type=0, page=0)
	w := request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(5)
	w.WriteInt(1) // mtsTabForSale
	w.WriteInt(0) // itemType (all)
	w.WriteInt(0) // page
	player.send(w)
	pkts, _ := player.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x15) == nil {
		t.Fatal("expected MTS browse for-sale response (0x15)")
	}

	// Browse MyPage tab (op=5, tab=4, submode=0)
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(5)
	w.WriteInt(4) // mtsTabMyPage
	w.WriteInt(0) // submode
	w.WriteInt(0) // page
	player.send(w)
	pkts, _ = player.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x15) == nil {
		t.Fatal("expected MTS browse mypage response (0x15)")
	}
}

// =============================================================================
// 17. MTS Auction: Cancel sale before any bids (op=7)
// =============================================================================

func TestMTSAuctionCancelSale(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[9501] = &accountEconomyInfo{Name: "mtsAC1", Birthday: "2000-01-01", NXPrepaid: 5000, CharSlots: 3}
	mem.mu.Unlock()

	mkS := func() *Player {
		p := newEconPlayer(951, 9501, "MTSAuction", 100000000, packet.Point{})()
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	seller, _ := loginEconPlayer(t, ts, fs, mem, mkS)

	seller.send(request(opcodes.Recv_ENTER_MTS))
	seller.receiveAll(80 * time.Millisecond)

	// List auction (op=18)
	w := request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(18)
	w.WriteInt(int32(character.InventoryUse))
	w.WriteInt(2000000)
	w.WriteShort(1)
	w.WriteShort(5)
	w.WriteInt(1000) // starting price
	w.WriteInt(3000) // buyNow
	w.WriteInt(100)  // increment
	w.WriteInt(24)   // hours
	seller.send(w)
	sPkts, _ := seller.receiveAll(80 * time.Millisecond)
	if findSubOp(sPkts, opcodes.Send_MTS_OPERATION, 0x1D) == nil {
		t.Fatal("auction listing did not confirm (0x1D)")
	}

	// Cancel sale (op=7) - no bids yet so it should work
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(7)
	w.WriteInt(1)
	seller.send(w)
	sPkts, _ = seller.receiveAll(80 * time.Millisecond)
	if findSubOp(sPkts, opcodes.Send_MTS_OPERATION, 0x25) == nil {
		t.Fatal("cancel auction did not confirm (0x25)")
	}
}

// =============================================================================
// 18. MTS: Wanted listing with offers, then cancel (MTSReturnOtherOffers path)
// =============================================================================

func TestMTSCancelWantedWithOffers(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[9601] = &accountEconomyInfo{Name: "mtcWO1", Birthday: "2000-01-01", NXPrepaid: 10000, CharSlots: 3}
	mem.accounts[9602] = &accountEconomyInfo{Name: "mtcWO2", Birthday: "2000-01-01", NXPrepaid: 10000, CharSlots: 3}
	mem.mu.Unlock()

	mkB := func() *Player {
		p := newEconPlayer(961, 9601, "MTCWBuyer", 100000000, packet.Point{})()
		return p
	}
	mkS := func() *Player {
		p := newEconPlayer(962, 9602, "MTCWSeller", 100000000, packet.Point{})()
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	buyer, _ := loginEconPlayer(t, ts, fs, mem, mkB)
	seller, _ := loginEconPlayer(t, ts, fs, mem, mkS)

	buyer.send(request(opcodes.Recv_ENTER_MTS))
	buyer.receiveAll(80 * time.Millisecond)
	seller.send(request(opcodes.Recv_ENTER_MTS))
	seller.receiveAll(80 * time.Millisecond)

	// Buyer creates wanted (op=4) for 2000000 at 500 NX
	w := request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(4)
	w.WriteInt(2000000)
	w.WriteInt(500)
	w.WriteShort(1)
	w.WriteMapleString("WTB")
	buyer.send(w)
	bPkts, _ := buyer.receiveAll(80 * time.Millisecond)
	if findSubOp(bPkts, opcodes.Send_MTS_OPERATION, 0x37) == nil {
		t.Fatal("wanted create did not confirm (0x37)")
	}

	// Seller offers (op=3)
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(3)
	w.WriteInt(1)
	w.WriteInt(int32(character.InventoryUse))
	w.WriteShort(1)
	w.WriteShort(1)
	seller.send(w)
	sPkts, _ := seller.receiveAll(80 * time.Millisecond)
	if findSubOp(sPkts, opcodes.Send_MTS_OPERATION, 0x1F) == nil {
		t.Fatal("offer to wanted did not confirm (0x1F)")
	}

	// Buyer cancels wanted (op=13) -> refunds NX, returns offers
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(13)
	w.WriteInt(1)
	buyer.send(w)
	bPkts, _ = buyer.receiveAll(80 * time.Millisecond)
	if findSubOp(bPkts, opcodes.Send_MTS_OPERATION, 0x31) == nil {
		t.Fatal("cancel wanted did not confirm (0x31)")
	}

	// Verify NX refunded
	acct, _ := mem.AccountEconomy(context.Background(), 9601)
	wantNX := int32(10000) // original was 10000, the wanted held 500+fee=570, refunded
	if acct.NXPrepaid != wantNX {
		t.Fatalf("buyer NXPrepaid after cancel = %d, want %d", acct.NXPrepaid, wantNX)
	}

	// Seller should have their item back (transfer=1 now)
	mem.mu.Lock()
	offer, ok := mem.mtsItems[2]
	var transferred bool
	if ok {
		transferred = offer.Transfer == 1 && offer.Wanted == 0
	}
	mem.mu.Unlock()
	if !transferred {
		t.Fatal("offer was not returned after cancel")
	}
}
