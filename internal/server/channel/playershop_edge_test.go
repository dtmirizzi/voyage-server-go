package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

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

func TestCreateShopNotInFM(t *testing.T) {
	// Try to create a personal shop outside Free Market
	ts, fs, mem := setupEconServer(t)
	player, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1226, 12026, "NoFMShop", 100000000, packet.Point{X: 300, Y: 0}))

	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(4)
	w.WriteMapleString("Not FM")
	_ = w.WriteByte(0)
	w.WriteShort(0)
	w.WriteInt(5140000)
	player.send(w)
	pkts, _ := player.receiveAll(80 * time.Millisecond)
	errPkt := findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piRoom)
	if errPkt == nil {
		t.Fatal("expected error packet when not in FM")
	}
	// Error packet should contain status byte 15 (not in FM)
	if len(errPkt) < 5 || errPkt[4] != 15 {
		t.Fatalf("expected error 15, got %x", errPkt)
	}
}

// =============================================================================
// 5. checkShopProximityLocked: too-close case (71.4%)
// =============================================================================

func TestShopProximityTooClose(t *testing.T) {
	// Test checkShopProximityLocked directly through hub
	ts, fs, mem := setupEconServer(t)
	_ = fs
	hub := economyOf(ts.Server)

	// No shops -> should return true (space available)
	hub.mu.Lock()
	available := hub.checkShopProximityLocked(channelKey{}, 910000001, packet.Point{X: 100, Y: 0})
	hub.mu.Unlock()
	if !available {
		t.Fatal("expected space available with no shops")
	}

	// Add a shop manually
	hub.mu.Lock()
	hub.playerShops[1] = &playerShop{
		objID: 1, mapID: 910000001, pos: packet.Point{X: 100, Y: 0},
	}
	// Same position -> too close
	available = hub.checkShopProximityLocked(channelKey{}, 910000001, packet.Point{X: 100, Y: 0})
	if available {
		t.Fatal("expected no space at same position")
	}
	// Far away -> should be available
	available = hub.checkShopProximityLocked(channelKey{}, 910000001, packet.Point{X: 400, Y: 0})
	if !available {
		t.Fatal("expected space available far away")
	}
	// Different map -> should be available
	available = hub.checkShopProximityLocked(channelKey{}, 100000000, packet.Point{X: 100, Y: 0})
	if !available {
		t.Fatal("expected space available on different map")
	}
	hub.mu.Unlock()

	// Cleanup
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner1, _ := loginEconPlayer(t, ts, fs, mem, func() *Player {
		p := newEconPlayer(1227, 12027, "ProxClose1", 910000001, packet.Point{X: 100, Y: 0})()
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5140000, 1, 1))
		return p
	})
	owner1.send(w)
	owner1.receiveAll(50 * time.Millisecond)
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
