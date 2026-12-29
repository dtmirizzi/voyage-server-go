package channel

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// =============================================================================
// Economy Test Helpers
// =============================================================================

func newEconPlayer(id, accID int32, name string, mapID int32, pos packet.Point) func() *Player {
	return func() *Player {
		c := character.New()
		c.ID, c.AccountID, c.Name = id, accID, name
		c.Level, c.Hair, c.Face = 50, 30030, 20000
		c.Str, c.Dex, c.Int, c.Luk = 20, 20, 20, 20
		c.HP, c.MaxHP, c.MP, c.MaxMP = 500, 500, 200, 200
		c.Meso = 5_000_000
		c.MapID, c.SpawnPoint = mapID, 0
		c.BuddyCapacity = 25
		for _, t := range []character.InventoryType{
			character.InventoryEquip, character.InventoryUse,
			character.InventorySetup, character.InventoryEtc,
		} {
			c.Inventory(t).SetSlotLimit(24)
		}
		return &Player{
			Char:     c,
			PetData:  map[int32]*Pet{},
			Keys:     map[int32]KeyBinding{},
			Position: pos,
		}
	}
}

func setupEconServer(t *testing.T, mapIDs ...int32) (*testServer, *fakeStore, *memEconomyStore) {
	t.Helper()
	fs := newFakeStore()
	maps := fakeMaps{
		100000000: {0: {X: 0, Y: 0}},
		910000001: {0: {X: 0, Y: 0}},
	}
	for _, id := range mapIDs {
		maps[id] = map[int32]packet.Point{0: {X: 0, Y: 0}}
	}
	ts := startServer(t, fs, maps, fakeData{}, nil)
	hub := economyOf(ts.Server)
	mem := hub.store.(*memEconomyStore)
	return ts, fs, mem
}

func loginEconPlayer(t *testing.T, ts *testServer, fs *fakeStore, mem *memEconomyStore, mk func() *Player) (*testClient, *Player) {
	t.Helper()
	proto := mk()
	fs.players[proto.Char.ID] = mk
	mem.mu.Lock()
	mem.charsByID[proto.Char.ID] = memCharRec{
		charID: proto.Char.ID, accountID: proto.Char.AccountID,
		name: proto.Char.Name, job: proto.Char.Job,
	}
	mem.charsByName[stringLower(proto.Char.Name)] = mem.charsByID[proto.Char.ID]
	mem.mu.Unlock()

	ts.arrive(t, proto.Char.AccountID)
	c := dial(t, ts.addr)
	c.send(loggedInRequest(proto.Char.ID))
	// Drain initial login packets until quiet.
	c.receiveAll(80 * time.Millisecond)

	waitFor(t, func() bool {
		ts.mu.Lock()
		defer ts.mu.Unlock()
		return ts.player(0, proto.Char.ID) != nil
	})
	ts.mu.Lock()
	m := ts.player(0, proto.Char.ID)
	ts.mu.Unlock()
	// Grab a snapshot pointer through ask so we can inspect player state safely via ask later.
	p, err := ask(context.Background(), m.session, func(p *Player) *Player { return p })
	if err != nil {
		t.Fatalf("ask player %d: %v", proto.Char.ID, err)
	}
	return c, p
}

func stringLower(s string) string {
	b := []byte(s)
	for i, ch := range b {
		if ch >= 'A' && ch <= 'Z' {
			b[i] = ch + ('a' - 'A')
		}
	}
	return string(b)
}

func inspectPlayer[T any](t *testing.T, ts *testServer, charID int32, fn func(*Player) T) T {
	t.Helper()
	ts.mu.Lock()
	m := ts.player(0, charID)
	ts.mu.Unlock()
	if m == nil {
		t.Fatalf("player %d not online", charID)
	}
	v, err := ask(context.Background(), m.session, fn)
	if err != nil {
		t.Fatalf("ask player %d: %v", charID, err)
	}
	return v
}

func findPacket(pkts [][]byte, op opcodes.SendOpcode) []byte {
	for _, b := range pkts {
		if len(b) >= 2 && opcodes.SendOpcode(uint16(b[0])|uint16(b[1])<<8) == op {
			return b
		}
	}
	return nil
}

func findSubOp(pkts [][]byte, op opcodes.SendOpcode, sub byte) []byte {
	for _, b := range pkts {
		if len(b) >= 3 && opcodes.SendOpcode(uint16(b[0])|uint16(b[1])<<8) == op && b[2] == sub {
			return b
		}
	}
	return nil
}

// =============================================================================
// 1. Pure Formula Tests
// =============================================================================

func TestTradeFee(t *testing.T) {
	cases := []struct {
		meso int32
		want int32
	}{
		{0, 0},
		{99_999, 0},
		{100_000, 800},
		{1_000_000, 18_000},
		{5_000_000, 150_000},
		{10_000_000, 400_000},
		{25_000_000, 1_250_000},
		{100_000_000, 6_000_000},
	}
	for _, tc := range cases {
		if got := tradeFee(tc.meso); got != tc.want {
			t.Errorf("tradeFee(%d) = %d, want %d", tc.meso, got, tc.want)
		}
	}
}

func TestMTSFees(t *testing.T) {
	if got := mtsFee(1000); got != 570 {
		t.Fatalf("mtsFee(1000) = %d, want 570", got)
	}
	if got := mtsAfterFee(1500); got != 930 {
		t.Fatalf("mtsAfterFee(1500) = %d, want 930", got)
	}
}

// =============================================================================
// 2. Trade & Cash Trade Tests
// =============================================================================

func TestTradeFullAndTax(t *testing.T) {
	ts, fs, mem := setupEconServer(t)

	mkAlice := func() *Player {
		p := newEconPlayer(101, 1001, "Alice", 100000000, packet.Point{X: 10, Y: 0})()
		p.Char.Meso = 2_000_000
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
		return p
	}
	mkBob := func() *Player {
		p := newEconPlayer(102, 1002, "Bob", 100000000, packet.Point{X: 20, Y: 0})()
		p.Char.Meso = 500_000
		p.Char.Inventory(character.InventoryEtc).AddItem(character.NewItem(4000000, 1, 5))
		return p
	}

	alice, _ := loginEconPlayer(t, ts, fs, mem, mkAlice)
	bob, _ := loginEconPlayer(t, ts, fs, mem, mkBob)

	// Alice creates trade (type 3)
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	alice.send(w)
	if pkts, _ := alice.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piRoom) == nil {
		t.Fatalf("Alice did not receive trade room open")
	}

	// Alice invites Bob
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piInvite)
	w.WriteInt(102)
	alice.send(w)
	if pkts, _ := bob.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piInvite) == nil {
		t.Fatalf("Bob did not receive trade invite")
	}

	// Bob accepts via VISIT (0x50B7)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(0x50B7)
	bob.send(w)
	if pkts, _ := bob.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piRoom) == nil {
		t.Fatalf("Bob did not receive trade start")
	}
	if pkts, _ := alice.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piVisit) == nil {
		t.Fatalf("Alice did not receive partner add")
	}

	// Trade chat
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piChat)
	w.WriteMapleString("hello bob")
	alice.send(w)
	if pkts, _ := bob.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piChat) == nil {
		t.Fatalf("Bob did not receive trade chat")
	}
	alice.receiveAll(50 * time.Millisecond)

	// Alice puts 4x Red Potion (inv=2, slot=1) & 1,000,000 mesos
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSetItems)
	_ = w.WriteByte(byte(character.InventoryUse))
	w.WriteShort(1)
	w.WriteShort(4)
	_ = w.WriteByte(1)
	alice.send(w)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSetMeso)
	w.WriteInt(1_000_000)
	alice.send(w)

	// Bob puts 3x Blue Snail Shell (inv=4, slot=1) & 100,000 mesos
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSetItems)
	_ = w.WriteByte(byte(character.InventoryEtc))
	w.WriteShort(1)
	w.WriteShort(3)
	_ = w.WriteByte(1)
	bob.send(w)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSetMeso)
	w.WriteInt(100_000)
	bob.send(w)

	alice.receiveAll(80 * time.Millisecond)
	bob.receiveAll(80 * time.Millisecond)

	// Simultaneous confirm (tests race & deadlock freedom)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		c := request(opcodes.Recv_PLAYER_INTERACTION)
		_ = c.WriteByte(piConfirm)
		alice.send(c)
	}()
	go func() {
		defer wg.Done()
		c := request(opcodes.Recv_PLAYER_INTERACTION)
		_ = c.WriteByte(piConfirm)
		bob.send(c)
	}()
	wg.Wait()

	aPkts, _ := alice.receiveAll(120 * time.Millisecond)
	bPkts, _ := bob.receiveAll(120 * time.Millisecond)
	if findSubOp(aPkts, opcodes.Send_PLAYER_INTERACTION, piExit) == nil ||
		findSubOp(bPkts, opcodes.Send_PLAYER_INTERACTION, piExit) == nil {
		t.Fatalf("trade completion EXIT(7) not sent to both players")
	}

	// Verify balances & items:
	// Alice: started 2,000,000 - 1,000,000 + (100,000 - 800) = 1,099,200; has 6x 2000000 and 3x 4000000.
	aMeso := inspectPlayer(t, ts, 101, func(p *Player) int32 { return p.Char.Meso })
	aPot := inspectPlayer(t, ts, 101, func(p *Player) int { return p.Char.Inventory(character.InventoryUse).CountByID(2000000) })
	aShell := inspectPlayer(t, ts, 101, func(p *Player) int { return p.Char.Inventory(character.InventoryEtc).CountByID(4000000) })
	if aMeso != 1_099_200 || aPot != 6 || aShell != 3 {
		t.Fatalf("Alice after trade: meso=%d (want 1099200), pot=%d (want 6), shell=%d (want 3)", aMeso, aPot, aShell)
	}

	// Bob: started 500,000 - 100,000 + (1,000,000 - 18,000) = 1,382,000; has 4x 2000000 and 2x 4000000.
	bMeso := inspectPlayer(t, ts, 102, func(p *Player) int32 { return p.Char.Meso })
	bPot := inspectPlayer(t, ts, 102, func(p *Player) int { return p.Char.Inventory(character.InventoryUse).CountByID(2000000) })
	bShell := inspectPlayer(t, ts, 102, func(p *Player) int { return p.Char.Inventory(character.InventoryEtc).CountByID(4000000) })
	if bMeso != 1_382_000 || bPot != 4 || bShell != 2 {
		t.Fatalf("Bob after trade: meso=%d (want 1382000), pot=%d (want 4), shell=%d (want 2)", bMeso, bPot, bShell)
	}
}

func TestTradeCancelReturnsEscrow(t *testing.T) {
	ts, fs, mem := setupEconServer(t)

	mkAlice := func() *Player {
		p := newEconPlayer(111, 1011, "AliceC", 100000000, packet.Point{X: 10, Y: 0})()
		p.Char.Meso = 500_000
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	mkBob := func() *Player {
		p := newEconPlayer(112, 1012, "BobC", 100000000, packet.Point{X: 20, Y: 0})()
		p.Char.Meso = 300_000
		return p
	}
	alice, _ := loginEconPlayer(t, ts, fs, mem, mkAlice)
	bob, _ := loginEconPlayer(t, ts, fs, mem, mkBob)

	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	alice.send(w)
	alice.receiveAll(50 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piInvite)
	w.WriteInt(112)
	alice.send(w)
	bob.receiveAll(50 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(0x50B7)
	bob.send(w)
	alice.receiveAll(50 * time.Millisecond)
	bob.receiveAll(50 * time.Millisecond)

	// Escrow item & mesos from Alice, mesos from Bob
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

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSetMeso)
	w.WriteInt(150_000)
	bob.send(w)

	alice.receiveAll(60 * time.Millisecond)
	bob.receiveAll(60 * time.Millisecond)

	// Alice cancels
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	alice.send(w)
	alice.receiveAll(80 * time.Millisecond)
	bob.receiveAll(80 * time.Millisecond)

	if got := inspectPlayer(t, ts, 111, func(p *Player) int32 { return p.Char.Meso }); got != 500_000 {
		t.Fatalf("Alice meso after cancel = %d, want 500000", got)
	}
	if got := inspectPlayer(t, ts, 111, func(p *Player) int { return p.Char.Inventory(character.InventoryUse).CountByID(2000000) }); got != 5 {
		t.Fatalf("Alice potions after cancel = %d, want 5", got)
	}
	if got := inspectPlayer(t, ts, 112, func(p *Player) int32 { return p.Char.Meso }); got != 300_000 {
		t.Fatalf("Bob meso after cancel = %d, want 300000", got)
	}
}

func TestCashTradeBirthdayStep(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[1021] = &accountEconomyInfo{Name: "acct1021", Birthday: "1995-08-24", CharSlots: 3}
	mem.mu.Unlock()
	alice, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(121, 1021, "CashAlice", 100000000, packet.Point{}))

	// Wrong birthday
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piOpenCash)
	_ = w.WriteByte(0)
	_ = w.WriteByte(6)
	w.WriteInt(20000101)
	w.WriteInt(999)
	alice.send(w)
	pkts, _ := alice.receiveAll(80 * time.Millisecond)
	pkt := findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piOpenCash)
	if pkt == nil || pkt[5] != 0 {
		t.Fatalf("expected birthday fail (0), got %x", pkt)
	}

	// Correct birthday
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piOpenCash)
	_ = w.WriteByte(0)
	_ = w.WriteByte(6)
	w.WriteInt(19950824)
	w.WriteInt(999)
	alice.send(w)
	pkts, _ = alice.receiveAll(80 * time.Millisecond)
	pkt = findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piOpenCash)
	if pkt == nil || pkt[5] != 1 {
		t.Fatalf("expected birthday success (1), got %x", pkt)
	}
}

// =============================================================================
// 3. Personal Shop Tests
// =============================================================================

func TestPlayerShopLifecycle(t *testing.T) {
	ts, fs, mem := setupEconServer(t)

	mkOwner := func() *Player {
		p := newEconPlayer(201, 2001, "ShopOwner", 910000001, packet.Point{X: 300, Y: 0})()
		p.Char.Meso = 100_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5140000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
		p.Char.Inventory(character.InventoryEtc).AddItem(character.NewItem(4000000, 1, 5))
		return p
	}
	mkBuyer := func() *Player {
		p := newEconPlayer(202, 2002, "ShopBuyer", 910000001, packet.Point{X: 350, Y: 0})()
		p.Char.Meso = 1_000_000
		return p
	}
	mkTroll := func() *Player {
		return newEconPlayer(203, 2003, "ShopTroll", 910000001, packet.Point{X: 360, Y: 0})()
	}

	owner, _ := loginEconPlayer(t, ts, fs, mem, mkOwner)
	buyer, _ := loginEconPlayer(t, ts, fs, mem, mkBuyer)
	troll, _ := loginEconPlayer(t, ts, fs, mem, mkTroll)

	// Create personal shop in FM room 1
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(4)
	w.WriteMapleString("Best Potions")
	_ = w.WriteByte(0)
	w.WriteShort(1)
	w.WriteInt(5140000)
	owner.send(w)
	owner.receiveAll(80 * time.Millisecond)

	// Add 2 items: 2 bundles of 5x Red Potion at 100,000 each, and 1 bundle of 5x Shell at 50,000
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piAddItem)
	_ = w.WriteByte(byte(character.InventoryUse))
	w.WriteShort(1)
	w.WriteShort(2)
	w.WriteShort(5)
	w.WriteInt(100_000)
	owner.send(w)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piAddItem)
	_ = w.WriteByte(byte(character.InventoryEtc))
	w.WriteShort(1)
	w.WriteShort(1)
	w.WriteShort(5)
	w.WriteInt(50_000)
	owner.send(w)
	owner.receiveAll(80 * time.Millisecond)

	// Remove second item (index 1) -> returns 5x 4000000 to owner
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piRemoveItem)
	w.WriteShort(1)
	owner.send(w)
	owner.receiveAll(80 * time.Millisecond)
	if cnt := inspectPlayer(t, ts, 201, func(p *Player) int { return p.Char.Inventory(character.InventoryEtc).CountByID(4000000) }); cnt != 5 {
		t.Fatalf("owner shells after remove = %d, want 5", cnt)
	}

	// Open store -> broadcasts UPDATE_CHAR_BOX with shop objID
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piOpenStore)
	owner.send(w)
	pkts, _ := buyer.receiveAll(80 * time.Millisecond)
	boxPkt := findPacket(pkts, opcodes.Send_UPDATE_CHAR_BOX)
	if boxPkt == nil {
		t.Fatalf("buyer did not receive UPDATE_CHAR_BOX on shop open")
	}
	r := packet.NewReader(boxPkt[2:])
	_ = r.ReadInt()          // ownerID
	_ = r.ReadUnsignedByte() // type 4
	shopObjID := r.ReadInt()
	owner.receiveAll(50 * time.Millisecond)
	troll.receiveAll(50 * time.Millisecond)

	// Troll visits, owner bans troll (slot 1)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(shopObjID)
	troll.send(w)
	troll.receiveAll(60 * time.Millisecond)
	owner.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piBanPlayer)
	_ = w.WriteByte(1)
	owner.send(w)
	troll.receiveAll(60 * time.Millisecond)
	owner.receiveAll(60 * time.Millisecond)

	// Banned troll tries to revisit -> error 17
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(shopObjID)
	troll.send(w)
	tPkts, _ := troll.receiveAll(80 * time.Millisecond)
	errPkt := findSubOp(tPkts, opcodes.Send_PLAYER_INTERACTION, piRoom)
	if len(errPkt) < 5 || errPkt[4] != 17 {
		t.Fatalf("expected ban error 17, got %x", errPkt)
	}

	// Buyer visits and buys all 2 bundles (total 200,000 mesos -> tax 1,600 -> owner gets 198,400)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(shopObjID)
	buyer.send(w)
	buyer.receiveAll(60 * time.Millisecond)
	owner.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piBuy)
	_ = w.WriteByte(0)
	w.WriteShort(2)
	buyer.send(w)
	buyer.receiveAll(100 * time.Millisecond)
	owner.receiveAll(100 * time.Millisecond)

	if got := inspectPlayer(t, ts, 202, func(p *Player) int32 { return p.Char.Meso }); got != 800_000 {
		t.Fatalf("buyer meso = %d, want 800000", got)
	}
	if got := inspectPlayer(t, ts, 202, func(p *Player) int { return p.Char.Inventory(character.InventoryUse).CountByID(2000000) }); got != 10 {
		t.Fatalf("buyer potions = %d, want 10", got)
	}
	if got := inspectPlayer(t, ts, 201, func(p *Player) int32 { return p.Char.Meso }); got != 100_000+198_400 {
		t.Fatalf("owner meso = %d, want %d", got, 100_000+198_400)
	}
	// Shop should have auto-closed after selling out
	hub := economyOf(ts.Server)
	hub.mu.Lock()
	_, stillOpen := hub.playerShops[shopObjID]
	hub.mu.Unlock()
	if stillOpen {
		t.Fatalf("shop did not auto-close after selling out")
	}
}

// =============================================================================
// 4. MiniGame (Omok & MatchCard) Tests
// =============================================================================

func TestMiniGameOmokAndMatchCard(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	p1, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(301, 3001, "Omok1", 100000000, packet.Point{}))
	p2, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(302, 3002, "Omok2", 100000000, packet.Point{X: 10}))

	// --- Omok with password ---
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(1) // Omok
	w.WriteMapleString("Omok Duel")
	_ = w.WriteByte(1)
	w.WriteMapleString("secret")
	_ = w.WriteByte(0)
	p1.send(w)
	pkts, _ := p1.receiveAll(80 * time.Millisecond)
	box := findPacket(pkts, opcodes.Send_UPDATE_CHAR_BOX)
	if box == nil {
		t.Fatalf("no minigame announce box")
	}
	r := packet.NewReader(box[2:])
	_ = r.ReadInt()
	_ = r.ReadUnsignedByte()
	objID := r.ReadInt()
	p2.receiveAll(50 * time.Millisecond)

	// Wrong password -> error 22
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(objID)
	_ = w.WriteByte(1)
	w.WriteMapleString("wrong")
	p2.send(w)
	if rpkts, _ := p2.receiveAll(80 * time.Millisecond); findSubOp(rpkts, opcodes.Send_PLAYER_INTERACTION, piRoom) == nil {
		t.Fatalf("expected wrong password error packet")
	}

	// Right password -> join
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(objID)
	_ = w.WriteByte(1)
	w.WriteMapleString("secret")
	p2.send(w)
	p1.receiveAll(60 * time.Millisecond)
	p2.receiveAll(60 * time.Millisecond)

	// Ready + Start
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piReady)
	p2.send(w)
	p1.receiveAll(50 * time.Millisecond)
	p2.receiveAll(50 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piStart)
	p1.send(w)
	if spkts, _ := p2.receiveAll(60 * time.Millisecond); findSubOp(spkts, opcodes.Send_PLAYER_INTERACTION, piStart) == nil {
		t.Fatalf("visitor did not receive Omok start")
	}
	p1.receiveAll(50 * time.Millisecond)

	// Play 5-in-a-row for owner (row 0, cols 0..4) while visitor plays row 1 cols 0..3
	for i := 0; i < 5; i++ {
		mv := request(opcodes.Recv_PLAYER_INTERACTION)
		_ = mv.WriteByte(piMoveOmok)
		mv.WriteInt(int32(i))
		mv.WriteInt(0)
		_ = mv.WriteByte(1)
		p1.send(mv)
		resPkts, _ := p1.receiveAll(60 * time.Millisecond)
		p2.receiveAll(60 * time.Millisecond)
		if i == 4 {
			if findSubOp(resPkts, opcodes.Send_PLAYER_INTERACTION, piGetResult) == nil {
				t.Fatalf("expected Omok win result packet on 5th stone")
			}
			break
		}
		mv2 := request(opcodes.Recv_PLAYER_INTERACTION)
		_ = mv2.WriteByte(piMoveOmok)
		mv2.WriteInt(int32(i))
		mv2.WriteInt(1)
		_ = mv2.WriteByte(2)
		p2.send(mv2)
		p1.receiveAll(60 * time.Millisecond)
		p2.receiveAll(60 * time.Millisecond)
	}

	// Owner closes Omok room
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	p1.send(w)
	p1.receiveAll(60 * time.Millisecond)
	p2.receiveAll(60 * time.Millisecond)

	// --- MatchCard ---
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(2) // MatchCard
	w.WriteMapleString("Cards")
	_ = w.WriteByte(0)
	_ = w.WriteByte(0) // 12 cards (6 pairs)
	p1.send(w)
	pkts, _ = p1.receiveAll(60 * time.Millisecond)
	box = findPacket(pkts, opcodes.Send_UPDATE_CHAR_BOX)
	r = packet.NewReader(box[2:])
	_ = r.ReadInt()
	_ = r.ReadUnsignedByte()
	mcID := r.ReadInt()
	p2.receiveAll(50 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(mcID)
	p2.send(w)
	p1.receiveAll(50 * time.Millisecond)
	p2.receiveAll(50 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piReady)
	p2.send(w)
	p1.receiveAll(50 * time.Millisecond)
	p2.receiveAll(50 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piStart)
	p1.send(w)
	if spkts, _ := p1.receiveAll(60 * time.Millisecond); findSubOp(spkts, opcodes.Send_PLAYER_INTERACTION, piStart) == nil {
		t.Fatalf("no MatchCard start packet")
	}
	p2.receiveAll(50 * time.Millisecond)

	// Select matching pair (slots 0 and 1 both have card 0)
	s1 := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = s1.WriteByte(piSelectCard)
	_ = s1.WriteByte(1)
	_ = s1.WriteByte(0)
	p1.send(s1)
	s2 := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = s2.WriteByte(piSelectCard)
	_ = s2.WriteByte(0)
	_ = s2.WriteByte(1)
	p1.send(s2)
	if pkts, _ := p1.receiveAll(60 * time.Millisecond); findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piSelectCard) == nil {
		t.Fatalf("no MatchCard select response")
	}
	p2.receiveAll(50 * time.Millisecond)

	// Give up -> result packet
	gu := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = gu.WriteByte(piGiveUp)
	p2.send(gu)
	if pkts, _ := p1.receiveAll(60 * time.Millisecond); findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piGetResult) == nil {
		t.Fatalf("no MatchCard give-up result packet")
	}
}

// =============================================================================
// 5. Cash Shop & Coupon Tests
// =============================================================================

func TestCashShopBuyPackageGiftWishlistSlotsLocker(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	hub := economyOf(ts.Server)

	// Seed catalog with a single item, a package, and a giftable item
	cat := hub.getCatalog(ts.Server)
	cat.items[100001] = cashCatalogEntry{SN: 100001, ItemID: 5072000, Count: 1, Price: 1000, Period: 30, OnSale: true}
	cat.items[100002] = cashCatalogEntry{SN: 100002, ItemID: 5073000, Count: 1, Price: 500, Period: 30, OnSale: true}
	cat.items[200001] = cashCatalogEntry{SN: 200001, ItemID: 9100001, Count: 1, Price: 1200, Period: 30, OnSale: true}
	cat.packages[9100001] = []int32{100001, 100002}

	mem.mu.Lock()
	mem.accounts[4001] = &accountEconomyInfo{Name: "csalice", Birthday: "1998-03-15", NXCredit: 10000, MaplePoint: 5000, NXPrepaid: 10000, CharSlots: 3}
	mem.accounts[4002] = &accountEconomyInfo{Name: "csbob", Birthday: "1999-04-20", NXCredit: 0, MaplePoint: 0, NXPrepaid: 0, CharSlots: 3}
	mem.mu.Unlock()

	alice, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(401, 4001, "CSAlice", 100000000, packet.Point{}))
	bob, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(402, 4002, "CSBob", 100000000, packet.Point{}))

	// 1. Enter Cash Shop -> 5-packet entry burst
	alice.send(request(opcodes.Recv_ENTER_CASHSHOP))
	pkts, _ := alice.receiveAll(100 * time.Millisecond)
	if findPacket(pkts, opcodes.Send_SET_CASH_SHOP) == nil ||
		findSubOp(pkts, opcodes.Send_CASHSHOP_OPERATION, 0x4B) == nil ||
		findSubOp(pkts, opcodes.Send_CASHSHOP_OPERATION, 0x4D) == nil ||
		findSubOp(pkts, opcodes.Send_CASHSHOP_OPERATION, 0x4F) == nil ||
		findPacket(pkts, opcodes.Send_QUERY_CASH_RESULT) == nil {
		t.Fatalf("incomplete CS entry burst (got %d packets)", len(pkts))
	}

	// 2. CHECK_CASH
	alice.send(request(opcodes.Recv_CHECK_CASH))
	if pkts, _ := alice.receiveAll(80 * time.Millisecond); findPacket(pkts, opcodes.Send_QUERY_CASH_RESULT) == nil {
		t.Fatalf("CHECK_CASH did not reply with QUERY_CASH_RESULT")
	}

	// 3. Buy single item (0x03) using NX Credit (1000)
	w := request(opcodes.Recv_CASHSHOP_OPERATION)
	_ = w.WriteByte(csOpBuy)
	_ = w.WriteByte(0)
	w.WriteInt(cashNXCredit)
	w.WriteInt(100001)
	alice.send(w)
	pkts, _ = alice.receiveAll(80 * time.Millisecond)
	boughtPkt := findSubOp(pkts, opcodes.Send_CASHSHOP_OPERATION, 0x57)
	if boughtPkt == nil {
		t.Fatalf("buy single item did not return 0x57")
	}
	br := packet.NewReader(boughtPkt[3:])
	boughtUniqueID := br.ReadLong()
	acct, _ := mem.AccountEconomy(context.Background(), 4001)
	if acct.NXCredit != 9000 {
		t.Fatalf("NXCredit after buy = %d, want 9000", acct.NXCredit)
	}

	// 4. Buy package (0x1E) using Maple Points (1200) -> adds 2 items
	w = request(opcodes.Recv_CASHSHOP_OPERATION)
	_ = w.WriteByte(csOpBuyPackage)
	_ = w.WriteByte(0)
	w.WriteInt(cashMaplePoint)
	w.WriteInt(200001)
	alice.send(w)
	pkts, _ = alice.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_CASHSHOP_OPERATION, 0x89) == nil {
		t.Fatalf("buy package did not return 0x89")
	}
	acct, _ = mem.AccountEconomy(context.Background(), 4001)
	if acct.MaplePoint != 3800 {
		t.Fatalf("MaplePoint after package = %d, want 3800", acct.MaplePoint)
	}
	locker, _ := mem.LoadCashLocker(context.Background(), character.StoreCashExplorer, 4001)
	if len(locker) != 3 {
		t.Fatalf("locker len after buy+package = %d, want 3", len(locker))
	}

	// 5. Take from CS locker (0x0D) -> Put back into CS locker (0x0E)
	w = request(opcodes.Recv_CASHSHOP_OPERATION)
	_ = w.WriteByte(csOpTakeFromCS)
	w.WriteLong(boughtUniqueID)
	alice.send(w)
	pkts, _ = alice.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_CASHSHOP_OPERATION, 0x68) == nil {
		t.Fatalf("takeFromCS did not return 0x68")
	}
	if cnt := inspectPlayer(t, ts, 401, func(p *Player) int { return p.Char.Inventory(character.InventoryCash).CountByID(5072000) }); cnt != 1 {
		t.Fatalf("player cash inv count = %d, want 1", cnt)
	}

	w = request(opcodes.Recv_CASHSHOP_OPERATION)
	_ = w.WriteByte(csOpPutIntoCS)
	w.WriteLong(boughtUniqueID)
	_ = w.WriteByte(byte(character.InventoryCash))
	alice.send(w)
	pkts, _ = alice.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_CASHSHOP_OPERATION, 0x6A) == nil {
		t.Fatalf("putIntoCS did not return 0x6A")
	}

	// 6. Update wishlist (0x05)
	w = request(opcodes.Recv_CASHSHOP_OPERATION)
	_ = w.WriteByte(csOpWishlist)
	w.WriteInt(100001)
	w.WriteInt(100002)
	for i := 2; i < 10; i++ {
		w.WriteInt(0)
	}
	alice.send(w)
	pkts, _ = alice.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_CASHSHOP_OPERATION, 0x55) == nil {
		t.Fatalf("wishlist update did not return 0x55")
	}
	wl, _ := mem.LoadWishlist(context.Background(), 401)
	if len(wl) != 2 || wl[0] != 100001 || wl[1] != 100002 {
		t.Fatalf("saved wishlist = %v, want [100001 100002]", wl)
	}

	// 7. Expand Equip slots (0x06): +4 slots for 4000 NX Credit
	w = request(opcodes.Recv_CASHSHOP_OPERATION)
	_ = w.WriteByte(csOpExpandSlots)
	_ = w.WriteByte(0)
	w.WriteInt(cashNXCredit)
	_ = w.WriteByte(0)
	_ = w.WriteByte(byte(character.InventoryEquip))
	alice.send(w)
	pkts, _ = alice.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_CASHSHOP_OPERATION, 0x60) == nil {
		t.Fatalf("expand slots did not return 0x60")
	}
	if lim := inspectPlayer(t, ts, 401, func(p *Player) int8 { return p.Char.Inventory(character.InventoryEquip).SlotLimit() }); lim != 28 {
		t.Fatalf("equip slot limit = %d, want 28", lim)
	}

	// 8. Gift errors (bad birthday -> 0xC4, self-gift -> 0xA8, missing -> 0xA9) & success (-> 0x5E)
	sendGift := func(bday int32, to string) []byte {
		gw := request(opcodes.Recv_CASHSHOP_OPERATION)
		_ = gw.WriteByte(csOpGift)
		gw.WriteInt(bday)
		gw.WriteInt(100001)
		gw.WriteMapleString(to)
		gw.WriteMapleString("Enjoy!")
		alice.send(gw)
		gp, _ := alice.receiveAll(80 * time.Millisecond)
		if p := findSubOp(gp, opcodes.Send_CASHSHOP_OPERATION, 0x5F); p != nil {
			return p
		}
		return findSubOp(gp, opcodes.Send_CASHSHOP_OPERATION, 0x5E)
	}
	if p := sendGift(20000101, "CSBob"); p == nil || p[2] != 0x5F || p[3] != csErrBadBirthday {
		t.Fatalf("expected bad birthday 0xC4, got %x", p)
	}
	if p := sendGift(19980315, "CSAlice"); p == nil || p[2] != 0x5F || p[3] != csErrSelfGift {
		t.Fatalf("expected self-gift 0xA8, got %x", p)
	}
	if p := sendGift(19980315, "Nobody"); p == nil || p[2] != 0x5F || p[3] != csErrBadRecipient {
		t.Fatalf("expected bad recipient 0xA9, got %x", p)
	}
	if p := sendGift(19980315, "CSBob"); p == nil || p[2] != 0x5E {
		t.Fatalf("expected gift success 0x5E, got %x", p)
	}

	// Bob enters CS and sees the gift!
	bob.send(request(opcodes.Recv_ENTER_CASHSHOP))
	bPkts, _ := bob.receiveAll(100 * time.Millisecond)
	gPkt := findSubOp(bPkts, opcodes.Send_CASHSHOP_OPERATION, 0x4D)
	if len(gPkt) < 5 || (uint16(gPkt[3])|uint16(gPkt[4])<<8) != 1 {
		t.Fatalf("Bob did not receive 1 gift in 0x4D packet: %x", gPkt)
	}
	bobLocker, _ := mem.LoadCashLocker(context.Background(), character.StoreCashExplorer, 4002)
	if len(bobLocker) != 1 || bobLocker[0].ItemID != 5072000 {
		t.Fatalf("Bob locker after gift = %+v", bobLocker)
	}
}

func TestCouponCodeRedemption(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[4101] = &accountEconomyInfo{Name: "coup", Birthday: "2000-01-01", CharSlots: 3}
	mem.coupons["VALIDCODE"] = &memCoupon{
		id: 1, code: "VALIDCODE", expiration: testNow.UnixMilli() + 60_000,
		items: []couponReward{
			{Type: 0, Quantity: 50_000},             // mesos
			{Type: 1, Quantity: 200},                // maplePoint
			{Type: 2, Quantity: 300},                // nxPrepaid
			{Type: 4, Quantity: 400},                // nxCredit
			{Type: 5, ItemID: 2000000, Quantity: 5}, // regular item
			{Type: 5, ItemID: 5072000, Quantity: 1}, // cash item
		},
	}
	mem.coupons["EXPIREDCODE"] = &memCoupon{
		id: 2, code: "EXPIREDCODE", expiration: testNow.UnixMilli() - 1000,
	}
	mem.mu.Unlock()

	alice, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(411, 4101, "CoupAlice", 100000000, packet.Point{}))
	alice.send(request(opcodes.Recv_ENTER_CASHSHOP))
	alice.receiveAll(80 * time.Millisecond)

	redeem := func(code string) [][]byte {
		w := request(opcodes.Recv_COUPON_CODE)
		w.WriteShort(0)
		w.WriteMapleString(code)
		alice.send(w)
		pkts, _ := alice.receiveAll(80 * time.Millisecond)
		return pkts
	}

	// Valid redemption
	pkts := redeem("validcode")
	if findSubOp(pkts, opcodes.Send_CASHSHOP_OPERATION, 0x59) == nil ||
		findSubOp(pkts, opcodes.Send_CASHSHOP_OPERATION, 0x8D) == nil {
		t.Fatalf("expected 0x59 and 0x8D on valid coupon")
	}
	acct, _ := mem.AccountEconomy(context.Background(), 4101)
	if acct.NXCredit != 400 || acct.MaplePoint != 200 || acct.NXPrepaid != 300 {
		t.Fatalf("account NX after coupon = %+v", acct)
	}
	if m := inspectPlayer(t, ts, 411, func(p *Player) int32 { return p.Char.Meso }); m != 5_050_000 {
		t.Fatalf("meso after coupon = %d, want 5050000", m)
	}
	if cnt := inspectPlayer(t, ts, 411, func(p *Player) int { return p.Char.Inventory(character.InventoryUse).CountByID(2000000) }); cnt != 5 {
		t.Fatalf("regular item count = %d, want 5", cnt)
	}

	// Reuse -> 0xB3
	if p := findSubOp(redeem("VALIDCODE"), opcodes.Send_CASHSHOP_OPERATION, 0x5C); p == nil || p[3] != csErrUsedCoupon {
		t.Fatalf("expected used coupon 0xB3, got %x", p)
	}
	// Expired -> 0xB2
	if p := findSubOp(redeem("EXPIREDCODE"), opcodes.Send_CASHSHOP_OPERATION, 0x5C); p == nil || p[3] != csErrExpiredCoupon {
		t.Fatalf("expected expired coupon 0xB2, got %x", p)
	}
	// 3 wrong codes -> 0xB0, 0xB0, 0xB1
	if p := findSubOp(redeem("NOPE1"), opcodes.Send_CASHSHOP_OPERATION, 0x5C); p == nil || p[3] != csErrWrongCoupon {
		t.Fatalf("expected wrong coupon 0xB0, got %x", p)
	}
	if p := findSubOp(redeem("NOPE2"), opcodes.Send_CASHSHOP_OPERATION, 0x5C); p == nil || p[3] != csErrWrongCoupon {
		t.Fatalf("expected wrong coupon 0xB0, got %x", p)
	}
	if p := findSubOp(redeem("NOPE3"), opcodes.Send_CASHSHOP_OPERATION, 0x5C); p == nil || p[3] != csErrThreeWrongCoupon {
		t.Fatalf("expected 3-strikes 0xB1, got %x", p)
	}
}

// =============================================================================
// 6. MTS Full Lifecycle Tests
// =============================================================================

func TestMTSFullLifecycle(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[5001] = &accountEconomyInfo{Name: "mts1", Birthday: "2000-01-01", NXPrepaid: 5000, MaplePoint: 100, CharSlots: 3}
	mem.accounts[5002] = &accountEconomyInfo{Name: "mts2", Birthday: "2000-01-01", NXPrepaid: 20000, MaplePoint: 50, CharSlots: 3}
	mem.accounts[5003] = &accountEconomyInfo{Name: "mts3", Birthday: "2000-01-01", NXPrepaid: 20000, MaplePoint: 0, CharSlots: 3}
	mem.mu.Unlock()

	mkSeller := func() *Player {
		p := newEconPlayer(501, 5001, "MTSSeller", 100000000, packet.Point{})()
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 20))
		p.Char.Inventory(character.InventoryEtc).AddItem(character.NewItem(4000000, 1, 10))
		p.Char.Inventory(character.InventoryEtc).AddItem(character.NewItem(4000001, 1, 10))
		return p
	}
	seller, _ := loginEconPlayer(t, ts, fs, mem, mkSeller)
	buyer, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(502, 5002, "MTSBuyer", 100000000, packet.Point{}))
	bidder2, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(503, 5003, "MTSBidder2", 100000000, packet.Point{}))

	// Enter MTS + Charge + CheckCash
	seller.send(request(opcodes.Recv_ENTER_MTS))
	pkts, _ := seller.receiveAll(80 * time.Millisecond)
	if findPacket(pkts, opcodes.Send_SET_ITC) == nil || findPacket(pkts, opcodes.Send_MTS_OPERATION2) == nil {
		t.Fatalf("MTS entry burst missing SET_ITC or MTS_OPERATION2")
	}
	seller.send(request(opcodes.Recv_MTS_CHARGE))
	if pkts, _ := seller.receiveAll(60 * time.Millisecond); findPacket(pkts, opcodes.Send_MTS_CHARGE_RESULT) == nil {
		t.Fatalf("MTS_CHARGE missing reply")
	}
	seller.send(request(opcodes.Recv_MTS_CHECK_CASH))
	if pkts, _ := seller.receiveAll(60 * time.Millisecond); findPacket(pkts, opcodes.Send_MTS_OPERATION2) == nil {
		t.Fatalf("MTS_CHECK_CASH missing reply")
	}

	buyer.send(request(opcodes.Recv_ENTER_MTS))
	buyer.receiveAll(80 * time.Millisecond)
	bidder2.send(request(opcodes.Recv_ENTER_MTS))
	bidder2.receiveAll(80 * time.Millisecond)

	// 1. Seller lists fixed-price item (5x Red Potion for 1000 NX)
	w := request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(2)
	w.WriteInt(int32(character.InventoryUse))
	w.WriteInt(2000000)
	w.WriteShort(1)
	w.WriteShort(5)
	w.WriteInt(1000)
	seller.send(w)
	pkts, _ = seller.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x1D) == nil {
		t.Fatalf("MTS sell did not confirm (0x1D)")
	}
	if meso := inspectPlayer(t, ts, 501, func(p *Player) int32 { return p.Char.Meso }); meso != 5_000_000-mtsListingFee {
		t.Fatalf("seller meso after listing fee = %d", meso)
	}

	// Buyer adds to cart (op=9) and buys from cart (op=17) -> cost = 1000 + 570 = 1570
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(9)
	w.WriteInt(1)
	buyer.send(w)
	if pkts, _ := buyer.receiveAll(60 * time.Millisecond); findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x29) == nil {
		t.Fatalf("cartAdd did not confirm (0x29)")
	}

	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(17)
	w.WriteInt(1)
	buyer.send(w)
	if pkts, _ := buyer.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x33) == nil {
		t.Fatalf("MTS buy did not confirm (0x33)")
	}
	bAcct, _ := mem.AccountEconomy(context.Background(), 5002)
	sAcct, _ := mem.AccountEconomy(context.Background(), 5001)
	if bAcct.NXPrepaid != 20000-1570 || sAcct.NXPrepaid != 5000+1000 {
		t.Fatalf("after MTS buy: buyer=%d (want %d), seller=%d (want %d)", bAcct.NXPrepaid, 20000-1570, sAcct.NXPrepaid, 6000)
	}

	// Buyer takes item home from transfer inventory (op=8)
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(8)
	w.WriteInt(1)
	buyer.send(w)
	if pkts, _ := buyer.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x27) == nil {
		t.Fatalf("takeHome did not confirm (0x27)")
	}
	if cnt := inspectPlayer(t, ts, 502, func(p *Player) int { return p.Char.Inventory(character.InventoryUse).CountByID(2000000) }); cnt != 5 {
		t.Fatalf("buyer potions after takeHome = %d, want 5", cnt)
	}

	// 2. Auction (op=18) -> Bid (op=19) -> Outbid refund -> BuyNow (op=20)
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(18)
	w.WriteInt(int32(character.InventoryEtc))
	w.WriteInt(4000000)
	w.WriteShort(1)
	w.WriteShort(5)
	w.WriteInt(1000) // starting price
	w.WriteInt(3000) // buyNow
	w.WriteInt(100)  // increment
	w.WriteInt(24)   // hours
	seller.send(w)
	seller.receiveAll(80 * time.Millisecond) // MTS ID = 2

	// Buyer bids 1000 (holds 1570)
	bPreBefore := bAcct.NXPrepaid
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(19)
	w.WriteInt(2)
	w.WriteInt(1000)
	buyer.send(w)
	buyer.receiveAll(80 * time.Millisecond)

	// Bidder2 outbids with 1200 -> Buyer refunded 1570!
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(19)
	w.WriteInt(2)
	w.WriteInt(1200)
	bidder2.send(w)
	bidder2.receiveAll(80 * time.Millisecond)
	bAcct, _ = mem.AccountEconomy(context.Background(), 5002)
	if bAcct.NXPrepaid != bPreBefore {
		t.Fatalf("outbid buyer was not refunded: got %d, want %d", bAcct.NXPrepaid, bPreBefore)
	}

	// Buyer uses BuyNow (3000 + fee 710 = 3710) -> Bidder2 refunded, Seller credited 3000
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(20)
	w.WriteInt(2)
	buyer.send(w)
	if pkts, _ := buyer.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x33) == nil {
		t.Fatalf("buyNow did not confirm")
	}
	b2Acct, _ := mem.AccountEconomy(context.Background(), 5003)
	if b2Acct.NXPrepaid != 20000 {
		t.Fatalf("bidder2 was not refunded on buyNow: got %d, want 20000", b2Acct.NXPrepaid)
	}

	// 3. Wanted request (op=4) -> Offer (op=3) -> BuyList (op=11) -> Accept Offer (op=12)
	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(4)
	w.WriteInt(4000001)
	w.WriteInt(500)
	w.WriteShort(5)
	w.WriteMapleString("WTB shells")
	buyer.send(w)
	if pkts, _ := buyer.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x37) == nil {
		t.Fatalf("askFor wanted did not confirm (0x37)")
	} // wanted ID = 3

	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(3)
	w.WriteInt(3)
	w.WriteInt(int32(character.InventoryEtc))
	w.WriteShort(2) // slot 2 has 4000001
	w.WriteShort(5)
	seller.send(w)
	if pkts, _ := seller.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x1F) == nil {
		t.Fatalf("sellToWanted did not confirm (0x1F)")
	} // offer ID = 4

	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(11)
	w.WriteInt(3)
	buyer.send(w)
	if pkts, _ := buyer.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x2D) == nil {
		t.Fatalf("buyList did not return 0x2D")
	}

	w = request(opcodes.Recv_MTS_OPERATION)
	_ = w.WriteByte(12)
	w.WriteInt(4)
	buyer.send(w)
	if pkts, _ := buyer.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_MTS_OPERATION, 0x35) == nil {
		t.Fatalf("buyOffer did not confirm (0x35)")
	}

	// 4. Expired wanted settlement + notice on re-entry
	_, _ = mem.MTSInsert(context.Background(), &mtsItem{
		Tab: mtsTabWanted, Type: 2, Seller: 502, SellerName: "MTSBuyer",
		Price: 400, Held: 928, Ends: testNow.UnixMilli() - 1000,
		Item: character.NewItem(2000001, 0, 1),
	})
	buyer.send(request(opcodes.Recv_ENTER_MTS))
	rePkts, _ := buyer.receiveAll(80 * time.Millisecond)
	if findSubOp(rePkts, opcodes.Send_MTS_OPERATION, 0x3D) == nil {
		t.Fatalf("expected MTSWantedListingOver (0x3D) after expired wanted settlement")
	}
}

// =============================================================================
// 7. Hired Merchant & Fredrick Tests
// =============================================================================

func TestHiredMerchantAndFredrick(t *testing.T) {
	ts, fs, mem := setupEconServer(t)

	mkOwner := func() *Player {
		p := newEconPlayer(601, 6001, "MerchOwner", 910000001, packet.Point{X: 100, Y: 0})()
		p.Char.Meso = 50_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5030000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
		return p
	}
	mkBuyer := func() *Player {
		p := newEconPlayer(602, 6002, "MerchBuyer", 910000001, packet.Point{X: 150, Y: 0})()
		p.Char.Meso = 500_000
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkOwner)
	buyer, _ := loginEconPlayer(t, ts, fs, mem, mkBuyer)

	// 1. Request hired merchant when storage is empty -> 0x07
	owner.send(request(opcodes.Recv_HIRED_MERCHANT_REQUEST))
	if pkts, _ := owner.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_ENTRUSTED_SHOP_CHECK_RESULT, 0x07) == nil {
		t.Fatalf("expected HIRED_MERCHANT_REQUEST -> 0x07")
	}

	// 2. Create Hired Merchant -> Put item -> Open merchant
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(5)
	w.WriteMapleString("Auto Store")
	_ = w.WriteByte(0)
	w.WriteShort(1)
	w.WriteInt(5030000)
	owner.send(w)
	owner.receiveAll(80 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piPutItem)
	_ = w.WriteByte(byte(character.InventoryUse))
	w.WriteShort(1)
	w.WriteShort(2)
	w.WriteShort(5)
	w.WriteInt(100_000)
	owner.send(w)
	owner.receiveAll(80 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piOpenCash)
	_ = w.WriteByte(0)
	_ = w.WriteByte(5)
	owner.send(w)
	pkts, _ := buyer.receiveAll(80 * time.Millisecond)
	spawnPkt := findPacket(pkts, opcodes.Send_SPAWN_HIRED_MERCHANT)
	if spawnPkt == nil {
		t.Fatalf("buyer did not receive SPAWN_HIRED_MERCHANT")
	}
	r := packet.NewReader(spawnPkt[2:])
	_ = r.ReadInt() // ownerID
	_ = r.ReadInt() // itemID
	_ = r.ReadShort()
	_ = r.ReadShort()
	_ = r.ReadShort()
	_ = r.ReadLengthPrefixedString()
	_ = r.ReadUnsignedByte() // 5
	hmObjID := r.ReadInt()
	owner.receiveAll(60 * time.Millisecond)

	// 3. Buyer visits & buys 1 bundle (100,000 mesos -> tax 800 -> merchantMesos 99,200)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(hmObjID)
	buyer.send(w)
	buyer.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piMerchantBuy)
	_ = w.WriteByte(0)
	w.WriteShort(1)
	buyer.send(w)
	buyer.receiveAll(80 * time.Millisecond)

	if mm, _ := mem.LoadMerchantMesos(context.Background(), 601); mm != 99_200 {
		t.Fatalf("merchantMesos in store = %d, want 99200", mm)
	}

	// Owner closes merchant -> gets remaining 5 potions & 99,200 mesos back
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCloseMerchant)
	owner.send(w)
	owner.receiveAll(80 * time.Millisecond)
	buyer.receiveAll(80 * time.Millisecond)

	if m := inspectPlayer(t, ts, 601, func(p *Player) int32 { return p.Char.Meso }); m != 50_000+99_200 {
		t.Fatalf("owner meso after close = %d, want %d", m, 50_000+99_200)
	}

	// 4. Fredrick storage check & retrieve
	_ = mem.SaveMerchantItems(context.Background(), 601, []merchantItemRow{
		{Item: character.NewItem(4000000, 1, 7), Bundles: 1},
	})
	_ = mem.SetMerchantMesos(context.Background(), 601, 25_000)

	// Request hired merchant now -> 0x09 (retrieve first!)
	owner.send(request(opcodes.Recv_HIRED_MERCHANT_REQUEST))
	if pkts, _ := owner.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_ENTRUSTED_SHOP_CHECK_RESULT, 0x09) == nil {
		t.Fatalf("expected HIRED_MERCHANT_REQUEST -> 0x09 when Fredrick has items")
	}

	// Fredrick retrieve (0x1A) -> FREDRICK_MESSAGE(0x1E) + items & mesos delivered + storage cleared
	w = request(opcodes.Recv_FREDRICK_ACTION)
	_ = w.WriteByte(0x1A)
	owner.send(w)
	if pkts, _ := owner.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_FREDRICK_MESSAGE, 0x1E) == nil {
		t.Fatalf("expected FREDRICK_MESSAGE(0x1E)")
	}
	if cnt := inspectPlayer(t, ts, 601, func(p *Player) int { return p.Char.Inventory(character.InventoryEtc).CountByID(4000000) }); cnt != 7 {
		t.Fatalf("owner etc items after Fredrick = %d, want 7", cnt)
	}
	if mm, _ := mem.LoadMerchantMesos(context.Background(), 601); mm != 0 {
		t.Fatalf("merchantMesos after Fredrick = %d, want 0", mm)
	}
	// Request hired merchant again -> 0x07
	owner.send(request(opcodes.Recv_HIRED_MERCHANT_REQUEST))
	if pkts, _ := owner.receiveAll(80 * time.Millisecond); findSubOp(pkts, opcodes.Send_ENTRUSTED_SHOP_CHECK_RESULT, 0x07) == nil {
		t.Fatalf("expected HIRED_MERCHANT_REQUEST -> 0x07 after Fredrick cleared")
	}
}

// =============================================================================
// 8. Real MySQL Schema Parity Integration Test (throwaway rows, auto-cleaned)
// =============================================================================

func TestEconomyMySQLIntegration(t *testing.T) {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:3307", 400*time.Millisecond)
	if err != nil {
		t.Skipf("live MariaDB at 127.0.0.1:3307 not reachable (%v); skipping MySQL parity test", err)
	}
	_ = conn.Close()

	db, err := sql.Open("mysql", "root@tcp(127.0.0.1:3307)/voyage?parseTime=true")
	if err != nil {
		t.Skipf("cannot open voyage DB: %v", err)
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		t.Skipf("cannot ping voyage DB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	ctx := context.Background()
	st := &mysqlEconomyStore{db: db}
	tag := time.Now().UnixNano() % 1_000_000
	accName1 := fmt.Sprintf("ec1_%d", tag)
	accName2 := fmt.Sprintf("ec2_%d", tag)
	charName1 := fmt.Sprintf("EcA%d", tag)
	charName2 := fmt.Sprintf("EcB%d", tag)
	couponCode := fmt.Sprintf("TESTCPN%d", tag)

	var acc1, acc2, cid1, cid2 int32
	t.Cleanup(func() {
		if cid1 > 0 {
			_, _ = db.Exec("DELETE FROM wishlists WHERE charid = ?", cid1)
			_, _ = db.Exec("DELETE FROM gifts WHERE `to` IN (?, ?)", cid1, cid2)
			_, _ = db.Exec("DELETE FROM notes WHERE `to` IN (?, ?)", charName1, charName2)
			_, _ = db.Exec("DELETE FROM inventorymerchant WHERE characterid = ?", cid1)
			_, _ = db.Exec("DELETE FROM fredstorage WHERE cid = ?", cid1)
			_, _ = db.Exec("DELETE inventoryitems, inventoryequipment FROM inventoryitems LEFT JOIN inventoryequipment USING(inventoryitemid) WHERE characterid IN (?, ?) OR accountid IN (?, ?)", cid1, cid2, acc1, acc2)
			_, _ = db.Exec("DELETE FROM mts_cart WHERE cid IN (?, ?)", cid1, cid2)
			_, _ = db.Exec("DELETE FROM mts_history WHERE cid IN (?, ?)", cid1, cid2)
			_, _ = db.Exec("DELETE FROM mts_notices WHERE cid IN (?, ?)", cid1, cid2)
			_, _ = db.Exec("DELETE FROM mts_items WHERE seller IN (?, ?)", cid1, cid2)
			_, _ = db.Exec("DELETE FROM characters WHERE id IN (?, ?)", cid1, cid2)
		}
		var codeID sql.NullInt32
		_ = db.QueryRow("SELECT id FROM nxcode WHERE code = ?", couponCode).Scan(&codeID)
		if codeID.Valid {
			_, _ = db.Exec("DELETE FROM nxcode_items WHERE codeid = ?", codeID.Int32)
			_, _ = db.Exec("DELETE FROM nxcode WHERE id = ?", codeID.Int32)
		}
		if acc1 > 0 || acc2 > 0 {
			_, _ = db.Exec("DELETE FROM accounts WHERE id IN (?, ?)", acc1, acc2)
		}
	})

	res, err := db.ExecContext(ctx, "INSERT INTO accounts (`name`, password, birthday, nxCredit, maplePoint, nxPrepaid) VALUES (?, 'x', '1997-07-07', 5000, 1000, 8000)", accName1)
	if err != nil {
		t.Fatalf("insert acc1: %v", err)
	}
	id64, _ := res.LastInsertId()
	acc1 = int32(id64)

	res, err = db.ExecContext(ctx, "INSERT INTO accounts (`name`, password, birthday, nxCredit, maplePoint, nxPrepaid) VALUES (?, 'x', '1999-09-09', 0, 0, 9000)", accName2)
	if err != nil {
		t.Fatalf("insert acc2: %v", err)
	}
	id64, _ = res.LastInsertId()
	acc2 = int32(id64)

	res, err = db.ExecContext(ctx, "INSERT INTO characters (accountid, world, `name`, level, map) VALUES (?, 0, ?, 50, 910000001)", acc1, charName1)
	if err != nil {
		t.Fatalf("insert char1: %v", err)
	}
	id64, _ = res.LastInsertId()
	cid1 = int32(id64)

	res, err = db.ExecContext(ctx, "INSERT INTO characters (accountid, world, `name`, level, map) VALUES (?, 0, ?, 50, 910000001)", acc2, charName2)
	if err != nil {
		t.Fatalf("insert char2: %v", err)
	}
	id64, _ = res.LastInsertId()
	cid2 = int32(id64)

	// 1. AccountEconomy + SpendCash + ModifyCash
	info, err := st.AccountEconomy(ctx, acc1)
	if err != nil || info.NXCredit != 5000 || parseBirthdayYYYYMMDD(info.Birthday) != 19970707 {
		t.Fatalf("AccountEconomy = %+v, err=%v", info, err)
	}
	if ok, err := st.SpendCash(ctx, acc1, cashNXCredit, 1200); err != nil || !ok {
		t.Fatalf("SpendCash failed: ok=%v err=%v", ok, err)
	}
	if err := st.ModifyCash(ctx, acc1, cashMaplePoint, 500); err != nil {
		t.Fatalf("ModifyCash: %v", err)
	}

	// 2. Cash Shop locker, gifts, notes, wishlist
	cashIt := character.NewItem(5072000, 1, 1)
	if err := st.SaveCashLocker(ctx, character.StoreCashExplorer, acc1, []*character.Item{cashIt}); err != nil {
		t.Fatalf("SaveCashLocker: %v", err)
	}
	loadedLocker, err := st.LoadCashLocker(ctx, character.StoreCashExplorer, acc1)
	if err != nil || len(loadedLocker) != 1 || loadedLocker[0].ItemID != 5072000 {
		t.Fatalf("LoadCashLocker = %+v, err=%v", loadedLocker, err)
	}
	if err := st.InsertGift(ctx, cid2, charName1, "Hi!", 100001, -1); err != nil {
		t.Fatalf("InsertGift: %v", err)
	}
	if err := st.InsertNote(ctx, charName2, charName1, "Hi!", time.Now().UnixMilli(), 0); err != nil {
		t.Fatalf("InsertNote: %v", err)
	}
	gifts, err := st.LoadAndConsumeGifts(ctx, cid2)
	if err != nil || len(gifts) != 1 || gifts[0].FromName != charName1 {
		t.Fatalf("LoadAndConsumeGifts = %+v, err=%v", gifts, err)
	}
	if err := st.SaveWishlist(ctx, cid1, []int32{100001, 100002}); err != nil {
		t.Fatalf("SaveWishlist: %v", err)
	}
	wl, err := st.LoadWishlist(ctx, cid1)
	if err != nil || len(wl) != 2 {
		t.Fatalf("LoadWishlist = %v, err=%v", wl, err)
	}

	// 3. Coupons (nxcode + nxcode_items)
	res, err = db.ExecContext(ctx, "INSERT INTO nxcode (code, expiration) VALUES (?, ?)", couponCode, time.Now().Add(time.Hour).UnixMilli())
	if err != nil {
		t.Fatalf("insert nxcode: %v", err)
	}
	codeID64, _ := res.LastInsertId()
	if _, err := db.ExecContext(ctx, "INSERT INTO nxcode_items (codeid, type, item, quantity) VALUES (?, 0, 0, 12345)", codeID64); err != nil {
		t.Fatalf("insert nxcode_items: %v", err)
	}
	cidFound, ret, _, found, err := st.LookupCoupon(ctx, couponCode)
	if err != nil || !found || ret.Valid || cidFound != int32(codeID64) {
		t.Fatalf("LookupCoupon = %d %v %v %v", cidFound, ret, found, err)
	}
	if claimed, err := st.ClaimCoupon(ctx, cidFound, charName1); err != nil || !claimed {
		t.Fatalf("ClaimCoupon = %v %v", claimed, err)
	}
	if claimedAgain, _ := st.ClaimCoupon(ctx, cidFound, charName2); claimedAgain {
		t.Fatalf("second ClaimCoupon should have failed")
	}

	// 4. Hired Merchant & Fredrick (inventoryitems type 6 + inventorymerchant + fredstorage + MerchantMesos)
	if err := st.SaveMerchantItems(ctx, cid1, []merchantItemRow{{Item: character.NewItem(2000000, 1, 5), Bundles: 3}}); err != nil {
		t.Fatalf("SaveMerchantItems: %v", err)
	}
	if err := st.SetMerchantMesos(ctx, cid1, 77_000); err != nil {
		t.Fatalf("SetMerchantMesos: %v", err)
	}
	mItems, err := st.LoadMerchantItems(ctx, cid1)
	if err != nil || len(mItems) != 1 || mItems[0].Bundles != 3 {
		t.Fatalf("LoadMerchantItems = %+v, err=%v", mItems, err)
	}
	if mm, err := st.LoadMerchantMesos(ctx, cid1); err != nil || mm != 77_000 {
		t.Fatalf("LoadMerchantMesos = %d, err=%v", mm, err)
	}
	if err := st.ClearMerchantStorage(ctx, cid1); err != nil {
		t.Fatalf("ClearMerchantStorage: %v", err)
	}

	// 5. MTS (mts_items, mts_cart, mts_history, mts_notices + MTSSettle)
	mtsID, err := st.MTSInsert(ctx, &mtsItem{
		Tab: mtsTabWanted, Type: 2, Seller: cid1, SellerName: charName1,
		Price: 500, Held: 1035, Comment: "sql test", Ends: time.Now().Add(-time.Minute).UnixMilli(),
		Item: character.NewItem(2000000, 1, 1),
	})
	if err != nil || mtsID <= 0 {
		t.Fatalf("MTSInsert = %d, err=%v", mtsID, err)
	}
	if ok, err := st.MTSCartAdd(ctx, cid2, mtsID); err != nil || !ok {
		t.Fatalf("MTSCartAdd = %v, err=%v", ok, err)
	}
	if err := st.MTSSettle(ctx, time.Now().UnixMilli()); err != nil {
		t.Fatalf("MTSSettle: %v", err)
	}
	listings, nx, ok, err := st.MTSPopNotice(ctx, cid1)
	if err != nil || !ok || listings != 1 || nx != 1035 {
		t.Fatalf("MTSPopNotice = (%d, %d, %v, %v), want (1, 1035, true, nil)", listings, nx, ok, err)
	}
	hist, err := st.MTSListHistory(ctx, cid1)
	if err != nil || len(hist) != 1 || hist[0].Status != mtsHistExpired {
		t.Fatalf("MTSListHistory = %+v, err=%v", hist, err)
	}
}
