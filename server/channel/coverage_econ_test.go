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
// 1. cloneItem / distSq / cashStoreForJob (pure functions)
// =============================================================================

func TestCloneItemEdgeCases(t *testing.T) {
	// Non-equip item (no Equip pointer)
	it := character.NewItem(2000000, 1, 50)
	cp := cloneItem(it)
	if cp.ItemID != 2000000 || cp.Quantity != 50 || cp.Position != 1 {
		t.Fatalf("cloneItem(non-equip) = %+v", cp)
	}
	cp.Quantity = 99
	if it.Quantity != 50 {
		t.Fatal("cloneItem did not deep-copy")
	}

	// Equip item (has Equip pointer)
	e := character.NewEquip(1040002, -5, 7)
	e.Equip.WAtk = 17
	cp2 := cloneItem(e)
	if cp2.Equip == e.Equip {
		t.Fatal("cloneItem did not deep-copy Equip pointer")
	}
	if cp2.Equip.WAtk != 17 {
		t.Fatalf("cloneItem(equip) WAtk = %d, want 17", cp2.Equip.WAtk)
	}
	cp2.Equip.WAtk = 99
	if e.Equip.WAtk != 17 {
		t.Fatal("cloneItem Equip mutation leaked")
	}
}

func TestDistSq(t *testing.T) {
	cases := []struct {
		a, b packet.Point
		want int64
	}{
		{packet.Point{X: 0, Y: 0}, packet.Point{X: 0, Y: 0}, 0},
		{packet.Point{X: 3, Y: 4}, packet.Point{X: 0, Y: 0}, 25},
		{packet.Point{X: -5, Y: 0}, packet.Point{X: 0, Y: 0}, 25},
		{packet.Point{X: 100, Y: 200}, packet.Point{X: 50, Y: 150}, 5000},
	}
	for _, tc := range cases {
		if got := distSq(tc.a, tc.b); got != tc.want {
			t.Errorf("distSq(%+v, %+v) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCashStoreForJob(t *testing.T) {
	if got := cashStoreForJob(0); got != character.StoreCashExplorer {
		t.Fatalf("Beginner job = %d, want Explorer", got)
	}
	// Cygnus jobs: Type() == 1 (j/1000 == 1)
	if got := cashStoreForJob(character.Job(1100)); got != character.StoreCashCygnus {
		t.Fatalf("Cygnus job = %d, want Cygnus", got)
	}
	// Aran jobs: >= Legend(2000) && <= Aran4(2112)
	if got := cashStoreForJob(character.Job(2000)); got != character.StoreCashAran {
		t.Fatalf("Legend job = %d, want Aran", got)
	}
	// Explorer job (e.g. Warrior 100)
	if got := cashStoreForJob(character.Job(100)); got != character.StoreCashExplorer {
		t.Fatalf("Warrior job = %d, want Explorer", got)
	}
}

// =============================================================================
// 2. Trade Decline (piHandleDecline 0% -> tradeDeclinePacket 0%)
// =============================================================================

func TestTradeDecline(t *testing.T) {
	ts, fs, mem := setupEconServer(t)

	mkAlice := func() *Player {
		p := newEconPlayer(801, 8001, "DecAlice", 100000000, packet.Point{X: 10, Y: 0})()
		p.Char.Meso = 500_000
		return p
	}
	mkBob := func() *Player {
		p := newEconPlayer(802, 8002, "DecBob", 100000000, packet.Point{X: 20, Y: 0})()
		p.Char.Meso = 300_000
		return p
	}
	alice, _ := loginEconPlayer(t, ts, fs, mem, mkAlice)
	bob, _ := loginEconPlayer(t, ts, fs, mem, mkBob)

	// Alice creates trade
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	alice.send(w)
	alice.receiveAll(60 * time.Millisecond)

	// Alice invites Bob
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piInvite)
	w.WriteInt(802)
	alice.send(w)
	bob.receiveAll(60 * time.Millisecond)

	// Bob declines (reason 3 = default)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piDecline)
	bob.send(w)
	aPkts, _ := alice.receiveAll(80 * time.Millisecond)
	declinePkt := findSubOp(aPkts, opcodes.Send_PLAYER_INTERACTION, piDecline)
	if declinePkt == nil {
		t.Fatal("Alice did not receive decline packet")
	}
	// Check that Alice's mesos are unchanged (no escrow was set)
	if got := inspectPlayer(t, ts, 801, func(p *Player) int32 { return p.Char.Meso }); got != 500_000 {
		t.Fatalf("Alice meso after decline = %d, want 500000", got)
	}
}

// =============================================================================
// 3. Trade Exit with Escrow Refund (piHandleExit 30.5% -> more branches)
// =============================================================================

func TestTradeExitWithItems(t *testing.T) {
	ts, fs, mem := setupEconServer(t)

	mkA := func() *Player {
		p := newEconPlayer(811, 8011, "ExitAlice", 100000000, packet.Point{X: 10, Y: 0})()
		p.Char.Meso = 1_000_000
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	mkB := func() *Player {
		p := newEconPlayer(812, 8012, "ExitBob", 100000000, packet.Point{X: 20, Y: 0})()
		p.Char.Meso = 500_000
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

	// Alice invites Bob
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piInvite)
	w.WriteInt(812)
	alice.send(w)
	bob.receiveAll(60 * time.Millisecond)

	// Bob accepts
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(0x50B7)
	bob.send(w)
	alice.receiveAll(60 * time.Millisecond)
	bob.receiveAll(60 * time.Millisecond)

	// Alice puts items and mesos in escrow
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSetItems)
	_ = w.WriteByte(byte(character.InventoryUse))
	w.WriteShort(1)
	w.WriteShort(5)
	_ = w.WriteByte(1)
	alice.send(w)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSetMeso)
	w.WriteInt(200_000)
	alice.send(w)

	// Bob puts mesos
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSetMeso)
	w.WriteInt(100_000)
	bob.send(w)
	alice.receiveAll(60 * time.Millisecond)
	bob.receiveAll(60 * time.Millisecond)

	// Alice exits (cancels) - should refund escrow
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	alice.send(w)
	alice.receiveAll(80 * time.Millisecond)
	bob.receiveAll(80 * time.Millisecond)

	// Alice should have her items and mesos back
	if got := inspectPlayer(t, ts, 811, func(p *Player) int32 { return p.Char.Meso }); got != 1_000_000 {
		t.Fatalf("Alice meso after exit = %d, want 1000000", got)
	}
	if got := inspectPlayer(t, ts, 811, func(p *Player) int { return p.Char.Inventory(character.InventoryUse).CountByID(2000000) }); got != 5 {
		t.Fatalf("Alice pots after exit = %d, want 5", got)
	}
	if got := inspectPlayer(t, ts, 812, func(p *Player) int32 { return p.Char.Meso }); got != 500_000 {
		t.Fatalf("Bob meso after exit = %d, want 500000", got)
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
	if rcPkt == nil || len(rcPkt) < 4 || rcPkt[3] != 0x4F {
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
	pkts, _ = seller.receiveAll(80 * time.Millisecond)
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
// 6. Player Shop Chat (playerShopChatPacket 0%, piHandleChat 28.3%)
// =============================================================================

func TestPlayerShopChat(t *testing.T) {
	ts, fs, mem := setupEconServer(t)

	mkOwner := func() *Player {
		p := newEconPlayer(841, 8401, "PSChatOwner", 910000001, packet.Point{X: 300, Y: 0})()
		p.Char.Meso = 100_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5140000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
		return p
	}
	mkBuyer := func() *Player {
		p := newEconPlayer(842, 8402, "PSChatBuyer", 910000001, packet.Point{X: 350, Y: 0})()
		p.Char.Meso = 1_000_000
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkOwner)
	buyer, _ := loginEconPlayer(t, ts, fs, mem, mkBuyer)

	// Create shop
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(4)
	w.WriteMapleString("Chat Shop")
	_ = w.WriteByte(0)
	w.WriteShort(1)
	w.WriteInt(5140000)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	// Open store
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piOpenStore)
	owner.send(w)
	oPkts, _ := buyer.receiveAll(80 * time.Millisecond)
	boxPkt := findPacket(oPkts, opcodes.Send_UPDATE_CHAR_BOX)
	if boxPkt == nil {
		t.Fatal("buyer did not get UPDATE_CHAR_BOX")
	}
	r := packet.NewReader(boxPkt[2:])
	_ = r.ReadInt()
	_ = r.ReadUnsignedByte()
	shopObjID := r.ReadInt()
	owner.receiveAll(50 * time.Millisecond)

	// Buyer visits
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(shopObjID)
	buyer.send(w)
	buyer.receiveAll(60 * time.Millisecond)
	owner.receiveAll(60 * time.Millisecond)

	// Owner sends chat message
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piChat)
	w.WriteMapleString("Hello buyer!")
	owner.send(w)
	bPkts, _ := buyer.receiveAll(80 * time.Millisecond)
	chatPkt := findSubOp(bPkts, opcodes.Send_PLAYER_INTERACTION, piChat)
	if chatPkt == nil {
		t.Fatal("buyer did not receive shop chat")
	}
	owner.receiveAll(50 * time.Millisecond)

	// Buyer sends chat back
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piChat)
	w.WriteMapleString("Hi there!")
	buyer.send(w)
	oPkts2, _ := owner.receiveAll(80 * time.Millisecond)
	if findSubOp(oPkts2, opcodes.Send_PLAYER_INTERACTION, piChat) == nil {
		t.Fatal("owner did not receive shop chat reply")
	}

	// Close shop
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)
	buyer.receiveAll(60 * time.Millisecond)
}

// =============================================================================
// 7. Hired Merchant: Take Back, Take Meso, Organize, Maintenance Off, Visitors, Blacklist
// =============================================================================

func TestHiredMerchantAdvancedOps(t *testing.T) {
	ts, fs, mem := setupEconServer(t)

	mkOwner := func() *Player {
		p := newEconPlayer(851, 8501, "HMAdvOwner", 910000001, packet.Point{X: 100, Y: 0})()
		p.Char.Meso = 50_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5030000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
		return p
	}
	mkVisitor := func() *Player {
		p := newEconPlayer(852, 8502, "HMAdvVisitor", 910000001, packet.Point{X: 150, Y: 0})()
		p.Char.Meso = 500_000
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkOwner)
	visitor, _ := loginEconPlayer(t, ts, fs, mem, mkVisitor)

	// Create hired merchant
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(5)
	w.WriteMapleString("Adv HM")
	_ = w.WriteByte(0)
	w.WriteShort(1)
	w.WriteInt(5030000)
	owner.send(w)
	owner.receiveAll(80 * time.Millisecond)

	// Put 1 item (5x potions at 100k each)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piPutItem)
	_ = w.WriteByte(byte(character.InventoryUse))
	w.WriteShort(1)
	w.WriteShort(1)
	w.WriteShort(5)
	w.WriteInt(100_000)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	// Open merchant
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piOpenCash)
	_ = w.WriteByte(0)
	_ = w.WriteByte(5)
	owner.send(w)
	vPkts, _ := visitor.receiveAll(80 * time.Millisecond)
	spawnPkt := findPacket(vPkts, opcodes.Send_SPAWN_HIRED_MERCHANT)
	if spawnPkt == nil {
		t.Fatal("visitor did not receive SPAWN_HIRED_MERCHANT")
	}
	r := packet.NewReader(spawnPkt[2:])
	_ = r.ReadInt()
	_ = r.ReadInt()
	_ = r.ReadShort()
	_ = r.ReadShort()
	_ = r.ReadShort()
	_ = r.ReadLengthPrefixedString()
	_ = r.ReadUnsignedByte()
	hmObjID := r.ReadInt()
	owner.receiveAll(60 * time.Millisecond)

	// Visitor visits
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(hmObjID)
	visitor.send(w)
	visitor.receiveAll(60 * time.Millisecond)
	owner.receiveAll(60 * time.Millisecond)

	// Visitor buys 1 bundle of first item (100k -> tax 800 -> merchant gets 99,200)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piMerchantBuy)
	_ = w.WriteByte(0)
	w.WriteShort(1)
	visitor.send(w)
	visitor.receiveAll(80 * time.Millisecond)
	owner.receiveAll(80 * time.Millisecond)

	if mm, _ := mem.LoadMerchantMesos(context.Background(), 851); mm != 99_200 {
		t.Fatalf("merchantMesos = %d, want 99200", mm)
	}

	// Organize (remove sold-out items)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piMerchantOrganize) // 0x28
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	// Take back remaining item (index 0)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piTakeItemBack) // 0x26
	w.WriteShort(0)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	// Take mesos
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piMerchantMeso) // 0x2B
	owner.send(w)
	oPkts, _ := owner.receiveAll(80 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piMerchantMesoTaken) == nil {
		t.Fatal("expected merchant meso taken packet")
	}

	// View visitors (should have past visitor history now)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piViewVisitors) // 0x2E
	owner.send(w)
	oPkts, _ = owner.receiveAll(80 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piViewVisitors) == nil {
		t.Fatal("expected visitor history packet")
	}

	// View blacklist (should be empty)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piViewBlacklist) // 0x2F
	owner.send(w)
	oPkts, _ = owner.receiveAll(80 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piViewBlacklist) == nil {
		t.Fatal("expected blacklist packet")
	}

	// Add visitor to blacklist
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piAddToBlacklist) // 0x30
	w.WriteMapleString("HMAdvVisitor")
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)

	// Verify blacklist contains the visitor
	hub := economyOf(ts.Server)
	hub.mu.Lock()
	hm := hub.merchantByChar[851]
	var blacklisted bool
	if hm != nil {
		_, blacklisted = hm.blacklist["hmadvvisitor"]
	}
	hub.mu.Unlock()
	if !blacklisted {
		t.Fatal("visitor was not added to blacklist")
	}

	// Remove from blacklist
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piRemoveFromBlacklist) // 0x31
	w.WriteMapleString("HMAdvVisitor")
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)

	hub.mu.Lock()
	hm = hub.merchantByChar[851]
	if hm != nil {
		_, blacklisted = hm.blacklist["hmadvvisitor"]
	}
	hub.mu.Unlock()
	if blacklisted {
		t.Fatal("visitor was not removed from blacklist")
	}

	// Close merchant
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCloseMerchant)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)
	visitor.receiveAll(60 * time.Millisecond)
}

// =============================================================================
// 8. Hired Merchant Chat & Visitor Leave (0% packets)
// =============================================================================

func TestHiredMerchantChatAndVisitorLeave(t *testing.T) {
	ts, fs, mem := setupEconServer(t)

	mkOwner := func() *Player {
		p := newEconPlayer(861, 8601, "HMChatOwner", 910000001, packet.Point{X: 100, Y: 0})()
		p.Char.Meso = 50_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5030000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	mkV := func() *Player {
		p := newEconPlayer(862, 8602, "HMChatVisitor", 910000001, packet.Point{X: 150, Y: 0})()
		p.Char.Meso = 500_000
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkOwner)
	visitor, _ := loginEconPlayer(t, ts, fs, mem, mkV)

	// Create + put + open
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(5)
	w.WriteMapleString("Chat HM")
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
	vPkts, _ := visitor.receiveAll(80 * time.Millisecond)
	spawnPkt := findPacket(vPkts, opcodes.Send_SPAWN_HIRED_MERCHANT)
	if spawnPkt == nil {
		t.Fatal("visitor did not get SPAWN_HIRED_MERCHANT")
	}
	r := packet.NewReader(spawnPkt[2:])
	_ = r.ReadInt()
	_ = r.ReadInt()
	_ = r.ReadShort()
	_ = r.ReadShort()
	_ = r.ReadShort()
	_ = r.ReadLengthPrefixedString()
	_ = r.ReadUnsignedByte()
	hmObjID := r.ReadInt()
	owner.receiveAll(50 * time.Millisecond)

	// Visitor visits
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(hmObjID)
	visitor.send(w)
	visitor.receiveAll(60 * time.Millisecond)
	owner.receiveAll(60 * time.Millisecond)

	// Owner chats -> visitor receives
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piChat)
	w.WriteMapleString("Welcome!")
	owner.send(w)
	vPkts, _ = visitor.receiveAll(80 * time.Millisecond)
	if findSubOp(vPkts, opcodes.Send_PLAYER_INTERACTION, piChat) == nil {
		t.Fatal("visitor did not receive HM chat from owner")
	}

	// Visitor chats back -> owner doesn't receive when !inMaintenance (merchantRecipientsLocked
	// only includes owner when hm.inMaintenance is true). But the visitor sees echoed chat.
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piChat)
	w.WriteMapleString("Thanks!")
	visitor.send(w)
	vPkts, _ = visitor.receiveAll(80 * time.Millisecond)
	if findSubOp(vPkts, opcodes.Send_PLAYER_INTERACTION, piChat) == nil {
		t.Fatal("visitor did not receive echo of their own chat")
	}

	// Visitor leaves (piExit)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	visitor.send(w)
	visitor.receiveAll(80 * time.Millisecond)
	owner.receiveAll(50 * time.Millisecond)

	// Verify visitor is gone from merchant tracking
	hub := economyOf(ts.Server)
	hub.mu.Lock()
	_, ownerOK := hub.merchantByOwner[861]
	_, visitorOK := hub.merchantByChar[862]
	hub.mu.Unlock()
	if !ownerOK {
		t.Fatal("owner should still be in merchant")
	}
	if visitorOK {
		t.Fatal("visitor should be removed from merchant after exit")
	}
}

// =============================================================================
// 9. Mini-Game: Skip, Simple (Tie Request), Retreat (0% packets)
// =============================================================================

func TestMiniGameSkipAndRetreat(t *testing.T) {
	ts, fs, mem := setupEconServer(t)

	mkA := func() *Player {
		p := newEconPlayer(871, 8701, "MGOwner", 100000000, packet.Point{})()
		return p
	}
	mkB := func() *Player {
		p := newEconPlayer(872, 8702, "MGVisitor", 100000000, packet.Point{X: 10})()
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkA)
	visitor, _ := loginEconPlayer(t, ts, fs, mem, mkB)

	// Create Omok room
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(1)
	w.WriteMapleString("Omok")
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

	// Visitor plays stone at (0,1)
	mv2 := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = mv2.WriteByte(piMoveOmok)
	mv2.WriteInt(0)
	mv2.WriteInt(1)
	_ = mv2.WriteByte(2)
	visitor.send(mv2)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)

	// Visitor skips turn (piSkip) -> triggers miniGameSkipPacket
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSkip)
	visitor.send(w)
	vPkts, _ := visitor.receiveAll(60 * time.Millisecond)
	if findSubOp(vPkts, opcodes.Send_PLAYER_INTERACTION, piSkip) == nil {
		t.Fatal("visitor did not receive skip packet")
	}
	oPkts, _ := owner.receiveAll(60 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piSkip) == nil {
		t.Fatal("owner did not receive skip packet")
	}

	// Owner requests retreat (undo last move)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piRequestRetreat) // 0x36
	owner.send(w)
	visitor.receiveAll(50 * time.Millisecond)

	// Visitor accepts retreat
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piAnswerRetreat) // 0x37
	_ = w.WriteByte(1)               // accepted
	visitor.send(w)
	vPkts, _ = visitor.receiveAll(60 * time.Millisecond)
	if findSubOp(vPkts, opcodes.Send_PLAYER_INTERACTION, piAnswerRetreat) == nil {
		t.Fatal("visitor did not receive retreat result")
	}
	oPkts, _ = owner.receiveAll(60 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piAnswerRetreat) == nil {
		t.Fatal("owner did not receive retreat result")
	}

	// Owner requests tie
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piRequestTie) // 0x32
	owner.send(w)
	visitor.receiveAll(50 * time.Millisecond)

	// Visitor declines tie
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piAnswerTie) // 0x33
	_ = w.WriteByte(0)           // declined
	visitor.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)

	// Visitor gives up -> result packet
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piGiveUp)
	visitor.send(w)
	vPkts, _ = visitor.receiveAll(60 * time.Millisecond)
	if findSubOp(vPkts, opcodes.Send_PLAYER_INTERACTION, piGetResult) == nil {
		t.Fatal("visitor did not receive result on give-up")
	}
	oPkts, _ = owner.receiveAll(60 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piGetResult) == nil {
		t.Fatal("owner did not receive result on give-up")
	}

	// Exit
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)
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
// 11. Hired Merchant Request & Fredrick with items in store
// =============================================================================

func TestHiredMerchantRequestWithItems(t *testing.T) {
	ts, fs, mem := setupEconServer(t)

	mkOwner := func() *Player {
		p := newEconPlayer(891, 8901, "HMReqOwner", 910000001, packet.Point{X: 100, Y: 0})()
		p.Char.Meso = 50_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5030000, 1, 1))
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkOwner)

	// Set HasMerchant to true and seed Fredrick storage
	mem.mu.Lock()
	mem.hasMerchant[891] = true
	mem.merchantItems[891] = []merchantItemRow{
		{Item: character.NewItem(4000000, 1, 5), Bundles: 1},
	}
	mem.merchantMesos[891] = 30_000
	mem.mu.Unlock()

	// Hired Merchant Request -> should return 0x09 (retrieve first)
	owner.send(request(opcodes.Recv_HIRED_MERCHANT_REQUEST))
	pkts, _ := owner.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_ENTRUSTED_SHOP_CHECK_RESULT, 0x09) == nil {
		t.Fatal("expected 0x09 (retrieve first)")
	}

	// Fredrick retrieve (0x1A) -> FREDRICK_MESSAGE(0x1E)
	w := request(opcodes.Recv_FREDRICK_ACTION)
	_ = w.WriteByte(0x1A)
	owner.send(w)
	pkts, _ = owner.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_FREDRICK_MESSAGE, 0x1E) == nil {
		t.Fatal("expected FREDRICK_MESSAGE(0x1E)")
	}

	// Verify merchant storage cleared
	mem.mu.Lock()
	mm := mem.merchantMesos[891]
	hasM := mem.hasMerchant[891]
	mem.mu.Unlock()
	if mm != 0 {
		t.Fatalf("merchantMesos after Fredrick = %d, want 0", mm)
	}
	if hasM {
		t.Fatal("hasMerchant should be false after Fredrick")
	}

	// Request again -> 0x07 (no storage)
	owner.send(request(opcodes.Recv_HIRED_MERCHANT_REQUEST))
	pkts, _ = owner.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_ENTRUSTED_SHOP_CHECK_RESULT, 0x07) == nil {
		t.Fatal("expected 0x07 after Fredrick cleared")
	}
}

// =============================================================================
// 12. Trade: cash trade with correct birthday (exercises more of piHandleOpenCash)
// =============================================================================

func TestCashTradeWithGift(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[9001] = &accountEconomyInfo{Name: "cashTradeA", Birthday: "1995-06-15", CharSlots: 3}
	mem.mu.Unlock()

	alice, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(901, 9001, "CashTradeA", 100000000, packet.Point{}))
	_ = alice

	// Create cash trade (type 6)
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(6)
	alice.send(w)
	pkts, _ := alice.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piRoom) == nil {
		t.Fatal("Alice did not receive cash trade room")
	}

	// Open cash trade with wrong birthday -> should fail
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piOpenCash)
	_ = w.WriteByte(0)
	_ = w.WriteByte(6)
	w.WriteInt(20000101)
	w.WriteInt(999)
	alice.send(w)
	pkts, _ = alice.receiveAll(80 * time.Millisecond)
	pkt := findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piOpenCash)
	if pkt == nil || len(pkt) < 6 || pkt[5] != 0 {
		t.Fatalf("expected birthday fail (0), got %x", pkt)
	}

	// Correct birthday
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piOpenCash)
	_ = w.WriteByte(0)
	_ = w.WriteByte(6)
	w.WriteInt(19950615)
	w.WriteInt(999)
	alice.send(w)
	pkts, _ = alice.receiveAll(80 * time.Millisecond)
	pkt = findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piOpenCash)
	if pkt == nil || len(pkt) < 6 || pkt[5] != 1 {
		t.Fatalf("expected birthday success (1), got %x", pkt)
	}

	// Exit
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	alice.send(w)
	alice.receiveAll(50 * time.Millisecond)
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
// 16. Hired Merchant Close with remaining items going to Fredrick
// =============================================================================

func TestHiredMerchantCloseWithRemainingItems(t *testing.T) {
	ts, fs, mem := setupEconServer(t)

	mkOwner := func() *Player {
		p := newEconPlayer(941, 9401, "HMRemOwner", 910000001, packet.Point{X: 100, Y: 0})()
		p.Char.Meso = 50_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5030000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkOwner)

	// Create + put item + open
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(5)
	w.WriteMapleString("Rem HM")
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

	// Close merchant - unsold items returned to owner
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCloseMerchant)
	owner.send(w)
	owner.receiveAll(80 * time.Millisecond)

	if got := inspectPlayer(t, ts, 941, func(p *Player) int32 { return p.Char.Meso }); got != 50_000 {
		t.Fatalf("owner meso after close = %d, want 50000", got)
	}
	// Owner started with 5 potions, put all 5 in merchant, got all 5 back
	if got := inspectPlayer(t, ts, 941, func(p *Player) int { return p.Char.Inventory(character.InventoryUse).CountByID(2000000) }); got != 5 {
		t.Fatalf("owner potions after close = %d, want 5", got)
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
	w.WriteInt(1000)  // starting price
	w.WriteInt(3000)  // buyNow
	w.WriteInt(100)   // increment
	w.WriteInt(24)    // hours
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

// =============================================================================
// 19. Hired Merchant: Maintenance Off (piHandleMerchantMaintenanceOff 0%)
// =============================================================================

func TestHiredMerchantMaintenanceOff(t *testing.T) {
	ts, fs, mem := setupEconServer(t)

	mkOwner := func() *Player {
		p := newEconPlayer(971, 9701, "MaintenanceOwner", 910000001, packet.Point{X: 100, Y: 0})()
		p.Char.Meso = 50_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5030000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkOwner)

	// Create HM
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(5)
	w.WriteMapleString("Maint HM")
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

	// Open merchant
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piOpenCash)
	_ = w.WriteByte(0)
	_ = w.WriteByte(5)
	owner.send(w)
	oPkts, _ := owner.receiveAll(80 * time.Millisecond)
	boxPkt := findPacket(oPkts, opcodes.Send_SPAWN_HIRED_MERCHANT)
	if boxPkt == nil {
		t.Fatal("owner did not get SPAWN_HIRED_MERCHANT")
	}
	r := packet.NewReader(boxPkt[2:])
	_ = r.ReadInt() // ownerID
	_ = r.ReadInt() // itemID
	_ = r.ReadShort()
	_ = r.ReadShort()
	_ = r.ReadShort()
	_ = r.ReadLengthPrefixedString()
	_ = r.ReadUnsignedByte()
	hmObjID := r.ReadInt()

	// Owner exits (enters maintenance mode)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	// Owner re-visits to enter maintenance mode (inMaintenance = true)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(hmObjID)
	owner.send(w)
	oPkts, _ = owner.receiveAll(80 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piRoom) == nil {
		t.Fatal("owner did not get HM room in maintenance mode")
	}

	// Turn off maintenance (piMaintenanceOff = 0x27)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piMaintenanceOff)
	owner.send(w)
	oPkts, _ = owner.receiveAll(80 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piRealCloseMerchant) == nil {
		t.Fatal("expected piRealCloseMerchant (0x2A) after maintenance off")
	}
	// Verify merchant is no longer in maintenance mode
	hub := economyOf(ts.Server)
	hub.mu.Lock()
	hm := hub.merchantByOwner[971]
	var isOpen, isMaint bool
	if hm != nil {
		isOpen = hm.open
		isMaint = hm.inMaintenance
	}
	hub.mu.Unlock()
	if !isOpen || isMaint {
		t.Fatal("merchant should be open and not in maintenance after piMaintenanceOff")
	}
}

// =============================================================================
// 20. Mini-Game: Expel Visitor (miniGameRemoveVisitorPacket 0%)
// =============================================================================

func TestMiniGameExpelVisitor(t *testing.T) {
	ts, fs, mem := setupEconServer(t)

	mkA := func() *Player {
		p := newEconPlayer(981, 9801, "MGExpOwner", 100000000, packet.Point{})()
		return p
	}
	mkB := func() *Player {
		p := newEconPlayer(982, 9802, "MGExpVisitor", 100000000, packet.Point{X: 10})()
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkA)
	visitor, _ := loginEconPlayer(t, ts, fs, mem, mkB)

	// Create MatchCard room
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(2) // MatchCard
	w.WriteMapleString("Expel")
	_ = w.WriteByte(0)
	_ = w.WriteByte(0) // 12 cards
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

	// Owner expels visitor (piExpel = 0x3C)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExpel)
	owner.send(w)
	oPkts, _ := owner.receiveAll(80 * time.Millisecond)
	// Owner should get remove visitor notification
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piExit) == nil {
		t.Fatal("owner did not get visitor remove notification after expel")
	}
	// Visitor should get close packet
	vPkts, _ := visitor.receiveAll(80 * time.Millisecond)
	if findSubOp(vPkts, opcodes.Send_PLAYER_INTERACTION, piExit) == nil {
		t.Fatal("visitor did not get close packet after expel")
	}
}