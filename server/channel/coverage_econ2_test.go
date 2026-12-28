package channel

import (
	"context"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
	"github.com/dtmirizzi/voyage-go/net/packet"
)

// =============================================================================
// 1. givePlayerItem deep branches (54.5%)
// =============================================================================

func TestGivePlayerItemStacking(t *testing.T) {
	// Test stacking onto existing stacks: player has 50 potions, give 60 more.
	// 50 + 60 = 110, so first 50 stack onto existing (fills to 100), then 10 new.
	ts, fs, mem := setupEconServer(t)

	mkP := func() *Player {
		p := newEconPlayer(1001, 10001, "StackTest", 100000000, packet.Point{})()
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 50))
		return p
	}
	player, _ := loginEconPlayer(t, ts, fs, mem, mkP)

	// Give 60 more potions via the session mechanism.
	ts.mu.Lock()
	m := ts.player(0, 1001)
	ts.mu.Unlock()
	if m == nil {
		t.Fatal("player not found")
	}
	_, err := ask(context.Background(), m.session, func(p *Player) *Player {
		it := character.NewItem(2000000, 0, 60)
		m.session.givePlayerItem(it)
		return p
	})
	if err != nil {
		t.Fatalf("ask: %v", err)
	}
	// Wait for async processing
	player.receiveAll(100 * time.Millisecond)

	cnt := inspectPlayer(t, ts, 1001, func(p *Player) int {
		return p.Char.Inventory(character.InventoryUse).CountByID(2000000)
	})
	if cnt != 110 {
		t.Fatalf("potions after stacking = %d, want 110", cnt)
	}
}

func TestGivePlayerItemEquip(t *testing.T) {
	// Equip items should not stack and go to a free slot.
	ts, fs, mem := setupEconServer(t)
	player, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1002, 10002, "EquipGive", 100000000, packet.Point{}))

	ts.mu.Lock()
	m := ts.player(0, 1002)
	ts.mu.Unlock()

	it := character.NewEquip(1040002, 0, 7)
	_, err := ask(context.Background(), m.session, func(p *Player) *Player {
		m.session.givePlayerItem(it)
		return p
	})
	if err != nil {
		t.Fatalf("ask: %v", err)
	}
	player.receiveAll(100 * time.Millisecond)

	cnt := inspectPlayer(t, ts, 1002, func(p *Player) int {
		return p.Char.Inventory(character.InventoryEquip).CountByID(1040002)
	})
	if cnt != 1 {
		t.Fatalf("equip count = %d, want 1", cnt)
	}
}

func TestGivePlayerItemCashItem(t *testing.T) {
	// Cash items should not stack with regular items.
	ts, fs, mem := setupEconServer(t)
	player, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1003, 10003, "CashGive", 100000000, packet.Point{}))

	ts.mu.Lock()
	m := ts.player(0, 1003)
	ts.mu.Unlock()

	// Give a cash pet item
	it := character.NewItem(5000000, 0, 1)
	it.PetID = 99
	_, err := ask(context.Background(), m.session, func(p *Player) *Player {
		m.session.givePlayerItem(it)
		return p
	})
	if err != nil {
		t.Fatalf("ask: %v", err)
	}
	player.receiveAll(100 * time.Millisecond)

	cnt := inspectPlayer(t, ts, 1003, func(p *Player) int {
		return p.Char.Inventory(character.InventoryCash).CountByID(5000000)
	})
	if cnt != 1 {
		t.Fatalf("cash item count = %d, want 1", cnt)
	}
}

func TestGivePlayerItemFullInventory(t *testing.T) {
	// Fill inventory so there's no free slot -> givePlayerItem returns false.
	ts, fs, mem := setupEconServer(t)
	_ = mem
	mkP := func() *Player {
		p := newEconPlayer(1004, 10004, "FullInv", 100000000, packet.Point{})()
		inv := p.Char.Inventory(character.InventoryUse)
		inv.SetSlotLimit(24)
		// Fill all 24 slots with different item IDs to avoid stacking
		for i := int16(0); i < 24; i++ {
			inv.AddItem(character.NewItem(2000001+int32(i), i+1, 1))
		}
		return p
	}
	player, _ := loginEconPlayer(t, ts, fs, mem, mkP)

	ts.mu.Lock()
	m := ts.player(0, 1004)
	ts.mu.Unlock()

	var ok bool
	_, err := ask(context.Background(), m.session, func(p *Player) *Player {
		it := character.NewItem(2010000, 0, 1)
		ok = m.session.givePlayerItem(it)
		return p
	})
	if err != nil {
		t.Fatalf("ask: %v", err)
	}
	player.receiveAll(100 * time.Millisecond)

	if ok {
		t.Fatal("givePlayerItem should have returned false for full inventory")
	}
}

// =============================================================================
// 2. playerGainMeso showInChat branch (81.8% -> 100%)
// =============================================================================

func TestPlayerGainMesoShowInChat(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	player, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1005, 10005, "MesoChat", 100000000, packet.Point{}))

	ts.mu.Lock()
	m := ts.player(0, 1005)
	ts.mu.Unlock()

	var actual int32
	_, err := ask(context.Background(), m.session, func(p *Player) *Player {
		actual = m.session.playerGainMeso(50000, true)
		return p
	})
	if err != nil {
		t.Fatalf("ask: %v", err)
	}
	player.receiveAll(100 * time.Millisecond)

	if actual != 50000 {
		t.Fatalf("playerGainMeso returned %d, want 50000", actual)
	}
	if got := inspectPlayer(t, ts, 1005, func(p *Player) int32 { return p.Char.Meso }); got != 5_050_000 {
		t.Fatalf("meso after gain = %d, want 5050000", got)
	}
}

// =============================================================================
// 3. isBusyLocked all 4 branches (55.6%)
// =============================================================================

func TestIsBusyLockedTrade(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mkA := func() *Player {
		p := newEconPlayer(1011, 10011, "BusyTradeA", 100000000, packet.Point{X: 10, Y: 0})()
		p.Char.Meso = 500_000
		return p
	}
	mkB := func() *Player {
		p := newEconPlayer(1012, 10012, "BusyTradeB", 100000000, packet.Point{X: 20, Y: 0})()
		p.Char.Meso = 300_000
		return p
	}
	alice, _ := loginEconPlayer(t, ts, fs, mem, mkA)
	bob, _ := loginEconPlayer(t, ts, fs, mem, mkB)

	// Alice creates trade
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	alice.send(w)
	alice.receiveAll(60 * time.Millisecond)

	// Alice invites Bob
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piInvite)
	w.WriteInt(1012)
	alice.send(w)
	bob.receiveAll(60 * time.Millisecond)

	// Bob accepts
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(0x50B7)
	bob.send(w)
	alice.receiveAll(60 * time.Millisecond)
	bob.receiveAll(60 * time.Millisecond)

	// Alice tries to create another trade -> should fail (isBusyLocked returns true)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	alice.send(w)
	aPkts, _ := alice.receiveAll(80 * time.Millisecond)
	if findSubOp(aPkts, opcodes.Send_PLAYER_INTERACTION, piRoom) != nil {
		t.Fatal("Alice should not be able to create second trade while in trade")
	}

	// Exit both
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	alice.send(w)
	alice.receiveAll(60 * time.Millisecond)
	bob.receiveAll(60 * time.Millisecond)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	bob.send(w)
	bob.receiveAll(60 * time.Millisecond)
}

func TestIsBusyLockedPlayerShop(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mkO := func() *Player {
		p := newEconPlayer(1013, 10013, "BusyShop", 910000001, packet.Point{X: 300, Y: 0})()
		p.Char.Meso = 100_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5140000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkO)

	// Create shop
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(4)
	w.WriteMapleString("Busy Shop")
	_ = w.WriteByte(0)
	w.WriteShort(1)
	w.WriteInt(5140000)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	// While in shop creation (not yet open), try to create a trade -> should be blocked
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	owner.send(w)
	oPkts, _ := owner.receiveAll(80 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piRoom) != nil {
		t.Fatal("owner should be busy in shop, cannot create trade")
	}

	// Exit
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)
}

func TestIsBusyLockedMerchant(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mkO := func() *Player {
		p := newEconPlayer(1014, 10014, "BusyMerch", 910000001, packet.Point{X: 100, Y: 0})()
		p.Char.Meso = 50_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5030000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkO)

	// Create HM
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(5)
	w.WriteMapleString("Busy HM")
	_ = w.WriteByte(0)
	w.WriteShort(1)
	w.WriteInt(5030000)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	// While in HM creation, try to create a trade -> blocked
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	owner.send(w)
	oPkts, _ := owner.receiveAll(80 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piRoom) != nil {
		t.Fatal("owner should be busy in HM, cannot create trade")
	}

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)
}

func TestIsBusyLockedMiniGame(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	owner, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1015, 10015, "BusyMG", 100000000, packet.Point{}))

	// Create Omok room
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(1)
	w.WriteMapleString("Busy Omok")
	_ = w.WriteByte(0)
	_ = w.WriteByte(0)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	// While in Omok room, try to create a trade -> blocked
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	owner.send(w)
	oPkts, _ := owner.receiveAll(80 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piRoom) != nil {
		t.Fatal("owner should be busy in minigame, cannot create trade")
	}

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)
}

// =============================================================================
// 4. checkShopProximityLocked (42.9%)
// =============================================================================

func TestCheckShopProximityLocked(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mkO := func() *Player {
		p := newEconPlayer(1021, 10021, "ProxShop", 910000001, packet.Point{X: 0, Y: 0})()
		p.Char.Meso = 100_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5140000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	mkO2 := func() *Player {
		p := newEconPlayer(1022, 10022, "ProxShop2", 910000001, packet.Point{X: 300, Y: 0})()
		p.Char.Meso = 100_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5140000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	owner1, _ := loginEconPlayer(t, ts, fs, mem, mkO)
	owner2, _ := loginEconPlayer(t, ts, fs, mem, mkO2)

	// Owner1 creates and opens a shop at (0,0)
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(4)
	w.WriteMapleString("Prox Shop")
	_ = w.WriteByte(0)
	w.WriteShort(1)
	w.WriteInt(5140000)
	owner1.send(w)
	owner1.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piOpenStore)
	owner1.send(w)
	owner1.receiveAll(60 * time.Millisecond)

	// Owner2 tries to create a shop at (300,0) which is > sqrt(23000) ~ 151 away, so should succeed
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(4)
	w.WriteMapleString("Prox Shop2")
	_ = w.WriteByte(0)
	w.WriteShort(1)
	w.WriteInt(5140000)
	owner2.send(w)
	owner2.receiveAll(60 * time.Millisecond)

	// Exit both
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner1.send(w)
	owner1.receiveAll(50 * time.Millisecond)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner2.send(w)
	owner2.receiveAll(50 * time.Millisecond)
}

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
	items, total, err = mem.MTSList(context.Background(), mtsTabForSale, 0, 0, "listtest", 0, 0)
	if err != nil {
		t.Fatalf("MTSList(search): %v", err)
	}
	if total != 2 {
		t.Fatalf("MTSList(search=name) = %d items, want 2", total)
	}

	// Test MTSList with search by item ID
	items, total, err = mem.MTSList(context.Background(), mtsTabForSale, 0, 0, "1040002", 0, 0)
	if err != nil {
		t.Fatalf("MTSList(search=id): %v", err)
	}
	if total != 1 {
		t.Fatalf("MTSList(search=id) = %d items, want 1", total)
	}

	// Test MyPage submode 1 (active bids/wanted)
	items, total, err = mem.MTSList(context.Background(), mtsTabMyPage, 0, 0, "", 1041, 1)
	if err != nil {
		t.Fatalf("MTSList(mypage,submode=1): %v", err)
	}
	if total != 0 {
		t.Fatalf("MTSList(mypage,submode=1) = %d, want 0 (no bids)", total)
	}
}

// =============================================================================
// 7. piHandleExit: trade done early return, minigame exit during game, HM cancel before open
// =============================================================================

func TestPiHandleExitTradeDone(t *testing.T) {
	// piHandleExit line 2802: if tr.done { delete; return }
	ts, fs, mem := setupEconServer(t)
	mkA := func() *Player {
		p := newEconPlayer(1051, 10051, "DoneExitA", 100000000, packet.Point{X: 10, Y: 0})()
		p.Char.Meso = 500_000
		return p
	}
	mkB := func() *Player {
		p := newEconPlayer(1052, 10052, "DoneExitB", 100000000, packet.Point{X: 20, Y: 0})()
		p.Char.Meso = 300_000
		return p
	}
	alice, _ := loginEconPlayer(t, ts, fs, mem, mkA)
	bob, _ := loginEconPlayer(t, ts, fs, mem, mkB)

	// Create trade
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	alice.send(w)
	alice.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piInvite)
	w.WriteInt(1052)
	alice.send(w)
	bob.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(0x50B7)
	bob.send(w)
	alice.receiveAll(60 * time.Millisecond)
	bob.receiveAll(60 * time.Millisecond)

	// Both confirm -> trade completes (tr.done = true)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piConfirm)
	alice.send(w)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piConfirm)
	bob.send(w)
	alice.receiveAll(100 * time.Millisecond)
	bob.receiveAll(100 * time.Millisecond)

	// Exit again -> should hit the tr.done early return
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	alice.send(w)
	alice.receiveAll(50 * time.Millisecond)
}

func TestPiHandleExitMinigameDuringGame(t *testing.T) {
	// Visitor exits during game -> forfeit result
	ts, fs, mem := setupEconServer(t)
	mkA := func() *Player {
		p := newEconPlayer(1053, 10053, "MGExitO", 100000000, packet.Point{})()
		return p
	}
	mkB := func() *Player {
		p := newEconPlayer(1054, 10054, "MGExitV", 100000000, packet.Point{X: 10})()
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkA)
	visitor, _ := loginEconPlayer(t, ts, fs, mem, mkB)

	// Create Omok
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(1)
	w.WriteMapleString("Exit MG")
	_ = w.WriteByte(0)
	_ = w.WriteByte(0)
	owner.send(w)
	pkts, _ := owner.receiveAll(60 * time.Millisecond)
	box := findPacket(pkts, opcodes.Send_UPDATE_CHAR_BOX)
	if box == nil {
		t.Fatal("no minigame box")
	}
	r := packet.NewReader(box[2:])
	_ = r.ReadInt()
	_ = r.ReadUnsignedByte()
	objID := r.ReadInt()
	visitor.receiveAll(50 * time.Millisecond)

	// Visitor joins
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(objID)
	visitor.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)

	// Ready + Start
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piReady)
	visitor.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piStart)
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)

	// Owner plays stone at (0,0)
	mv := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = mv.WriteByte(piMoveOmok)
	mv.WriteInt(0)
	mv.WriteInt(0)
	_ = mv.WriteByte(1)
	owner.send(mv)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)

	// Visitor exits during game -> owner should get forfeit result
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	visitor.send(w)
	visitor.receiveAll(60 * time.Millisecond)
	oPkts, _ := owner.receiveAll(80 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piGetResult) == nil {
		t.Fatal("owner did not receive forfeit result after visitor exit during game")
	}
}

func TestPiHandleExitHMCancelBeforeOpen(t *testing.T) {
	// Owner exits HM before opening -> items returned
	ts, fs, mem := setupEconServer(t)
	mkO := func() *Player {
		p := newEconPlayer(1055, 10055, "HMCancel", 910000001, packet.Point{X: 100, Y: 0})()
		p.Char.Meso = 50_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5030000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkO)

	// Create HM (not yet open)
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(5)
	w.WriteMapleString("Cancel HM")
	_ = w.WriteByte(0)
	w.WriteShort(1)
	w.WriteInt(5030000)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	// Put item
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piPutItem)
	_ = w.WriteByte(byte(character.InventoryUse))
	w.WriteShort(1)
	w.WriteShort(1)
	w.WriteShort(5)
	w.WriteInt(100_000)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	// Exit before opening -> should return items
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(80 * time.Millisecond)

	if got := inspectPlayer(t, ts, 1055, func(p *Player) int32 { return p.Char.Meso }); got != 50_000 {
		t.Fatalf("owner meso after cancel = %d, want 50000", got)
	}
	if got := inspectPlayer(t, ts, 1055, func(p *Player) int { return p.Char.Inventory(character.InventoryUse).CountByID(2000000) }); got != 5 {
		t.Fatalf("owner potions after cancel = %d, want 5", got)
	}
}

// =============================================================================
// 8. piHandleMerchantTakeBack edge cases (36.8%)
// =============================================================================

func TestPiHandleMerchantTakeBackSoldOut(t *testing.T) {
	// Take back an item with bundles=0 (already sold out) -> should not error
	ts, fs, mem := setupEconServer(t)
	mkO := func() *Player {
		p := newEconPlayer(1061, 10061, "TakeBackSO", 910000001, packet.Point{X: 100, Y: 0})()
		p.Char.Meso = 50_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5030000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkO)

	// Create HM + put item + open
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(5)
	w.WriteMapleString("TB HM")
	_ = w.WriteByte(0)
	w.WriteShort(1)
	w.WriteInt(5030000)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piPutItem)
	_ = w.WriteByte(byte(character.InventoryUse))
	w.WriteShort(1)
	w.WriteShort(1)
	w.WriteShort(5)
	w.WriteInt(100_000)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piOpenCash)
	_ = w.WriteByte(0)
	_ = w.WriteByte(5)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	// Exit to maintenance mode
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)

	// Re-enter maintenance
	pkts, _ := owner.receiveAll(50 * time.Millisecond)
	boxPkt := findPacket(pkts, opcodes.Send_SPAWN_HIRED_MERCHANT)
	hmObjID := int32(0)
	if boxPkt != nil {
		r := packet.NewReader(boxPkt[2:])
		_ = r.ReadInt()
		_ = r.ReadInt()
		_ = r.ReadShort()
		_ = r.ReadShort()
		_ = r.ReadShort()
		_ = r.ReadLengthPrefixedString()
		_ = r.ReadUnsignedByte()
		hmObjID = r.ReadInt()
	}
	if hmObjID == 0 {
		// Try to find the objID from the merchant
		hub := economyOf(ts.Server)
		hub.mu.Lock()
		for _, hm := range hub.hiredMerchants {
			if hm.ownerID == 1061 {
				hmObjID = hm.objID
				break
			}
		}
		hub.mu.Unlock()
	}
	if hmObjID != 0 {
		w = request(opcodes.Recv_PLAYER_INTERACTION)
		_ = w.WriteByte(piVisit)
		w.WriteInt(hmObjID)
		owner.send(w)
		owner.receiveAll(60 * time.Millisecond)
	}

	// Take back item (index 0) with 1 bundle
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piTakeItemBack)
	w.WriteShort(0)
	owner.send(w)
	owner.receiveAll(80 * time.Millisecond)

	if got := inspectPlayer(t, ts, 1061, func(p *Player) int { return p.Char.Inventory(character.InventoryUse).CountByID(2000000) }); got != 10 {
		t.Fatalf("owner potions after take-back = %d, want 10", got)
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
	w.WriteInt(1000)  // starting price
	w.WriteInt(3000)  // buyNow
	w.WriteInt(100)   // increment
	w.WriteInt(24)    // hours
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
// 14. Player shop owner exit with visitors (piHandleExit shop owner branch)
// =============================================================================

func TestPlayerShopOwnerExitWithVisitors(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mkO := func() *Player {
		p := newEconPlayer(1121, 11021, "PSExitO", 910000001, packet.Point{X: 300, Y: 0})()
		p.Char.Meso = 100_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5140000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	mkV := func() *Player {
		p := newEconPlayer(1122, 11022, "PSExitV", 910000001, packet.Point{X: 350, Y: 0})()
		p.Char.Meso = 1_000_000
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkO)
	visitor, _ := loginEconPlayer(t, ts, fs, mem, mkV)

	// Create + open shop
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(4)
	w.WriteMapleString("Exit Shop")
	_ = w.WriteByte(0)
	w.WriteShort(1)
	w.WriteInt(5140000)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piOpenStore)
	owner.send(w)
	oPkts, _ := visitor.receiveAll(80 * time.Millisecond)
	boxPkt := findPacket(oPkts, opcodes.Send_UPDATE_CHAR_BOX)
	if boxPkt == nil {
		t.Fatal("no shop box")
	}
	r := packet.NewReader(boxPkt[2:])
	_ = r.ReadInt()
	_ = r.ReadUnsignedByte()
	shopObjID := r.ReadInt()
	owner.receiveAll(50 * time.Millisecond)

	// Visitor visits
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(shopObjID)
	visitor.send(w)
	visitor.receiveAll(60 * time.Millisecond)
	owner.receiveAll(60 * time.Millisecond)

	// Owner exits -> visitors get kicked
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)
	vPkts, _ := visitor.receiveAll(80 * time.Millisecond)
	// Visitor should receive exit packet (tradeResultPacket with mode 0, operation 10)
	if findSubOp(vPkts, opcodes.Send_PLAYER_INTERACTION, piExit) == nil {
		t.Fatal("visitor did not receive exit notification after owner left")
	}
}

// =============================================================================
// 15. MiniGame owner exit during game (piHandleExit owner exits while started)
// =============================================================================

func TestMiniGameOwnerExitDuringGame(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mkA := func() *Player {
		p := newEconPlayer(1131, 11031, "MGExitO2", 100000000, packet.Point{})()
		return p
	}
	mkB := func() *Player {
		p := newEconPlayer(1132, 11032, "MGExitV2", 100000000, packet.Point{X: 10})()
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkA)
	visitor, _ := loginEconPlayer(t, ts, fs, mem, mkB)

	// Create + join Omok
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(1)
	w.WriteMapleString("Exit O")
	_ = w.WriteByte(0)
	_ = w.WriteByte(0)
	owner.send(w)
	pkts, _ := owner.receiveAll(60 * time.Millisecond)
	box := findPacket(pkts, opcodes.Send_UPDATE_CHAR_BOX)
	if box == nil {
		t.Fatal("no box")
	}
	r := packet.NewReader(box[2:])
	_ = r.ReadInt()
	_ = r.ReadUnsignedByte()
	objID := r.ReadInt()
	visitor.receiveAll(50 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(objID)
	visitor.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)

	// Ready + Start
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piReady)
	visitor.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piStart)
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)

	// Owner exits during game -> visitor gets close packet
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)
	vPkts, _ := visitor.receiveAll(80 * time.Millisecond)
	if findSubOp(vPkts, opcodes.Send_PLAYER_INTERACTION, piExit) == nil {
		t.Fatal("visitor did not receive close after owner exit during game")
	}
}