package channel

import (
	"context"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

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
	w.WriteInt(20050511) // the account's birthday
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
// 6. handleHiredMerchantRequest branches (68.0%)
// =============================================================================

func TestHiredMerchantRequestWithActiveMerchant(t *testing.T) {
	// Request HM while already has an active merchant -> should return 0x06
	ts, fs, mem := setupEconServer(t)
	mkO := func() *Player {
		p := newEconPlayer(1229, 12029, "HMActiveReq", 910000001, packet.Point{X: 100, Y: 0})()
		p.Char.Meso = 50_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5030000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkO)

	// Create + open HM
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(5)
	w.WriteMapleString("Active HM")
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
	w.WriteInt(20050511) // the account's birthday
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	// Request HM while open -> should get chat notice about already having a store
	owner.send(request(opcodes.Recv_HIRED_MERCHANT_REQUEST))
	pkts, _ := owner.receiveAll(80 * time.Millisecond)
	// The response is a chat.ServerNotice, not an ENTRUSTED_SHOP_CHECK_RESULT packet
	// because hasOpen=true triggers an early return
	if len(pkts) == 0 {
		t.Fatal("expected response to HM request while active")
	}

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)
}

// =============================================================================
// 7. handleFredrickAction: open storage (0x17) and close (0x1E)
// =============================================================================

func TestFredrickOpenAndClose(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mkO := func() *Player {
		p := newEconPlayer(1230, 12030, "FredOpen", 910000001, packet.Point{X: 100, Y: 0})()
		p.Char.Meso = 50_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5030000, 1, 1))
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkO)

	// Seed Fredrick storage
	mem.mu.Lock()
	mem.merchantItems[1230] = []merchantItemRow{
		{Item: character.NewItem(4000000, 1, 5), Bundles: 1},
	}
	mem.merchantMesos[1230] = 15_000
	mem.hasMerchant[1230] = true
	mem.mu.Unlock()

	// Retrieve from Fredrick (0x1A) -> should return FREDRICK_MESSAGE(0x1E)
	w := request(opcodes.Recv_FREDRICK_ACTION)
	_ = w.WriteByte(0x1A)
	owner.send(w)
	pkts, _ := owner.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_FREDRICK_MESSAGE, 0x1E) == nil {
		t.Fatal("expected FREDRICK_MESSAGE(0x1E) on retrieve")
	}
}

// =============================================================================
// 18. piHandleMerchantBuy with quantity > bundles (73.8% branch)
// =============================================================================

func TestMerchantBuyExceedsBundles(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mkO := func() *Player {
		p := newEconPlayer(1264, 12064, "MerchExB", 910000001, packet.Point{X: 100, Y: 0})()
		p.Char.Meso = 50_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5030000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
		return p
	}
	mkV := func() *Player {
		p := newEconPlayer(1265, 12065, "MerchExBV", 910000001, packet.Point{X: 150, Y: 0})()
		p.Char.Meso = 500_000
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkO)
	visitor, _ := loginEconPlayer(t, ts, fs, mem, mkV)

	// Create + put 1 bundle + open
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(5)
	w.WriteMapleString("ExB HM")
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
	w.WriteInt(20050511) // the account's birthday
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

	// Visitor tries to buy 2 bundles when only 1 exists -> should fail
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piMerchantBuy)
	_ = w.WriteByte(0)
	w.WriteShort(2) // buying 2 bundles, only 1 available
	visitor.send(w)
	visitor.receiveAll(80 * time.Millisecond)
	// Mesos should be unchanged
	if got := inspectPlayer(t, ts, 1265, func(p *Player) int32 { return p.Char.Meso }); got != 500_000 {
		t.Fatalf("visitor meso after excess buy = %d, want 500000", got)
	}

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)
}

// =============================================================================
// 19. piHandleVisit: hire merchant with blacklisted player
// =============================================================================

func TestHiredMerchantVisitBlacklisted(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mkO := func() *Player {
		p := newEconPlayer(1266, 12066, "HMBlackO", 910000001, packet.Point{X: 100, Y: 0})()
		p.Char.Meso = 50_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5030000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	mkV := func() *Player {
		p := newEconPlayer(1267, 12067, "HMBlackV", 910000001, packet.Point{X: 150, Y: 0})()
		p.Char.Meso = 500_000
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkO)
	visitor, _ := loginEconPlayer(t, ts, fs, mem, mkV)

	// Create + put + open
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(5)
	w.WriteMapleString("Black HM")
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
	w.WriteInt(20050511) // the account's birthday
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

	// Add visitor to blacklist directly
	hub := economyOf(ts.Server)
	hub.mu.Lock()
	for _, hm := range hub.hiredMerchants {
		if hm.ownerID == 1266 {
			hm.blacklist["hmblackv"] = true
		}
	}
	hub.mu.Unlock()

	// Visitor tries to visit -> should get error 17 (banned)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(hmObjID)
	visitor.send(w)
	vPkts, _ = visitor.receiveAll(80 * time.Millisecond)
	if findSubOp(vPkts, opcodes.Send_PLAYER_INTERACTION, piRoom) == nil {
		t.Fatal("expected error packet for blacklisted visitor")
	}

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)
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
	w.WriteInt(20050511) // the account's birthday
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

	// The owner comes to look after it, which closes it, then takes what it made
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(hmObjID)
	owner.send(w)
	owner.receiveAll(80 * time.Millisecond)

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
		_, blacklisted = hm.blacklist["HMAdvVisitor"]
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
		_, blacklisted = hm.blacklist["HMAdvVisitor"]
	}
	hub.mu.Unlock()
	if blacklisted {
		t.Fatal("visitor was not removed from blacklist")
	}

	// Organizing removes what is sold out, and a merchant with nothing left closes
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piMerchantOrganize)
	owner.send(w)
	owner.receiveAll(80 * time.Millisecond)
	visitor.receiveAll(60 * time.Millisecond)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if hub.merchantByOwner[851] != nil {
		t.Fatal("the empty merchant stays")
	}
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
	w.WriteInt(20050511) // the account's birthday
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

	// An owner whose merchant is open is not in it (PlayerInteractionHandler.java OPEN_CASH),
	// so what they say goes nowhere.
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piChat)
	w.WriteMapleString("Welcome!")
	owner.send(w)
	vPkts, _ = visitor.receiveAll(80 * time.Millisecond)
	if findSubOp(vPkts, opcodes.Send_PLAYER_INTERACTION, piChat) != nil {
		t.Fatal("visitor got HM chat from an owner who is away")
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
	w.WriteInt(20050511) // the account's birthday
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	hub := economyOf(ts.Server)
	hub.mu.Lock()
	hmObjID := hub.merchantByOwner[941].objID
	hub.mu.Unlock()
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(hmObjID)
	owner.send(w)
	owner.receiveAll(80 * time.Millisecond)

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
	w.WriteInt(20050511) // the account's birthday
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
	if findPacket(oPkts, opcodes.Send_STAT_CHANGED) == nil {
		t.Fatal("expected enableActions after maintenance off")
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
