package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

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

// =============================================================================
// 2. piHandleInvite error branches (68.2%)
// =============================================================================

func TestTradeInviteSelf(t *testing.T) {
	// Inviting self should fail
	ts, fs, mem := setupEconServer(t)
	alice, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1221, 12021, "InvSelf", 100000000, packet.Point{X: 10, Y: 0}))

	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	alice.send(w)
	alice.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piInvite)
	w.WriteInt(1221) // self
	alice.send(w)
	pkts, _ := alice.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piExit) == nil {
		t.Fatal("expected trade result packet after self-invite")
	}
}

func TestTradeInviteNotOnMap(t *testing.T) {
	// Invite someone not on the same map
	ts, fs, mem := setupEconServer(t)
	alice, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1222, 12022, "InvNoMap", 100000000, packet.Point{X: 10, Y: 0}))
	// Bob on a different map
	mkB := func() *Player {
		p := newEconPlayer(1223, 12023, "InvNoMapB", 910000001, packet.Point{X: 20, Y: 0})()
		return p
	}
	_, _ = loginEconPlayer(t, ts, fs, mem, mkB)

	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	alice.send(w)
	alice.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piInvite)
	w.WriteInt(1223) // Bob on different map
	alice.send(w)
	pkts, _ := alice.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piExit) == nil {
		t.Fatal("expected error result after cross-map invite")
	}
}

// =============================================================================
// 3. piHandleVisit: visit without pending invite (should fail)
// =============================================================================

func TestTradeVisitWithoutInvite(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	bob, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1224, 12024, "NoInvV", 100000000, packet.Point{X: 20, Y: 0}))

	// Bob tries to accept a trade without being invited (objID=0x50B7)
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(0x50B7)
	bob.send(w)
	// This should be a no-op (no matching room). The code falls through all checks.
	// Just verify the player is still not in any interaction.
	hub := economyOf(ts.Server)
	hub.mu.Lock()
	busy := hub.isBusyLocked(1224)
	hub.mu.Unlock()
	if busy {
		t.Fatal("Bob should not be busy after failed visit")
	}
}

// =============================================================================
// 4. piHandleCreate: trade while busy (isBusyLocked), shop not in FM
// =============================================================================

func TestCreateTradeWhileBusy(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	alice, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1225, 12025, "BusyCr", 100000000, packet.Point{X: 10, Y: 0}))

	// Create first trade
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	alice.send(w)
	alice.receiveAll(60 * time.Millisecond)

	// Try to create second trade while already in one -> should be blocked
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	alice.send(w)
	pkts, _ := alice.receiveAll(80 * time.Millisecond)
	if findSubOp(pkts, opcodes.Send_PLAYER_INTERACTION, piRoom) != nil {
		t.Fatal("should not get room packet when busy")
	}

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	alice.send(w)
	alice.receiveAll(50 * time.Millisecond)
}

// =============================================================================
// 8. piHandleChat trade chat more branches (73.6%)
// =============================================================================

func TestTradeChatBothParties(t *testing.T) {
	// Chat flows to both parties in a trade
	ts, fs, mem := setupEconServer(t)
	mkA := func() *Player {
		p := newEconPlayer(1231, 12031, "ChatBothA", 100000000, packet.Point{X: 10, Y: 0})()
		p.Char.Meso = 500_000
		return p
	}
	mkB := func() *Player {
		p := newEconPlayer(1232, 12032, "ChatBothB", 100000000, packet.Point{X: 20, Y: 0})()
		p.Char.Meso = 300_000
		return p
	}
	alice, _ := loginEconPlayer(t, ts, fs, mem, mkA)
	bob, _ := loginEconPlayer(t, ts, fs, mem, mkB)

	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	alice.send(w)
	alice.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piInvite)
	w.WriteInt(1232)
	alice.send(w)
	bob.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(0x50B7)
	bob.send(w)
	alice.receiveAll(60 * time.Millisecond)
	bob.receiveAll(60 * time.Millisecond)

	// Alice sends chat -> both should receive
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piChat)
	w.WriteMapleString("Hello from Alice")
	alice.send(w)
	aPkts, _ := alice.receiveAll(80 * time.Millisecond)
	bPkts, _ := bob.receiveAll(80 * time.Millisecond)
	if findSubOp(aPkts, opcodes.Send_PLAYER_INTERACTION, piChat) == nil {
		t.Fatal("Alice did not receive her own trade chat echo")
	}
	if findSubOp(bPkts, opcodes.Send_PLAYER_INTERACTION, piChat) == nil {
		t.Fatal("Bob did not receive Alice's trade chat")
	}

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	alice.send(w)
	alice.receiveAll(50 * time.Millisecond)
	bob.receiveAll(50 * time.Millisecond)
}

// =============================================================================
// 9. piHandleSetItems edge cases (67.4%)
// =============================================================================

func TestTradeSetInvalidSlot(t *testing.T) {
	// Setting items from an invalid inventory slot should be a no-op
	ts, fs, mem := setupEconServer(t)
	mkA := func() *Player {
		p := newEconPlayer(1233, 12033, "SetBadSl", 100000000, packet.Point{X: 10, Y: 0})()
		p.Char.Meso = 500_000
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	mkB := func() *Player {
		p := newEconPlayer(1234, 12034, "SetBadSlB", 100000000, packet.Point{X: 20, Y: 0})()
		p.Char.Meso = 300_000
		return p
	}
	alice, _ := loginEconPlayer(t, ts, fs, mem, mkA)
	bob, _ := loginEconPlayer(t, ts, fs, mem, mkB)

	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	alice.send(w)
	alice.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piInvite)
	w.WriteInt(1234)
	alice.send(w)
	bob.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(0x50B7)
	bob.send(w)
	alice.receiveAll(60 * time.Millisecond)
	bob.receiveAll(60 * time.Millisecond)

	// Try to set items from slot 99 (doesn't exist) -> should be ignored
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSetItems)
	_ = w.WriteByte(byte(character.InventoryUse))
	w.WriteShort(99) // invalid slot
	w.WriteShort(1)
	_ = w.WriteByte(1)
	alice.send(w)
	alice.receiveAll(60 * time.Millisecond)
	bob.receiveAll(60 * time.Millisecond)

	// Alice's items should be unchanged
	if cnt := inspectPlayer(t, ts, 1233, func(p *Player) int { return p.Char.Inventory(character.InventoryUse).CountByID(2000000) }); cnt != 5 {
		t.Fatalf("Alice potions = %d, want 5", cnt)
	}

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	alice.send(w)
	alice.receiveAll(50 * time.Millisecond)
	bob.receiveAll(50 * time.Millisecond)
}

// =============================================================================
// 14. piHandleSetMeso zero amount (78.3%)
// =============================================================================

func TestTradeSetZeroMeso(t *testing.T) {
	// Setting zero meso should be a no-op
	ts, fs, mem := setupEconServer(t)
	mkA := func() *Player {
		p := newEconPlayer(1242, 12042, "ZeroMesoA", 100000000, packet.Point{X: 10, Y: 0})()
		p.Char.Meso = 500_000
		return p
	}
	mkB := func() *Player {
		p := newEconPlayer(1243, 12043, "ZeroMesoB", 100000000, packet.Point{X: 20, Y: 0})()
		p.Char.Meso = 300_000
		return p
	}
	alice, _ := loginEconPlayer(t, ts, fs, mem, mkA)
	bob, _ := loginEconPlayer(t, ts, fs, mem, mkB)

	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(3)
	alice.send(w)
	alice.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piInvite)
	w.WriteInt(1243)
	alice.send(w)
	bob.receiveAll(60 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(0x50B7)
	bob.send(w)
	alice.receiveAll(60 * time.Millisecond)
	bob.receiveAll(60 * time.Millisecond)

	// Set zero mesos -> should be ignored
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSetMeso)
	w.WriteInt(0)
	alice.send(w)
	alice.receiveAll(60 * time.Millisecond)
	bob.receiveAll(60 * time.Millisecond)

	if got := inspectPlayer(t, ts, 1242, func(p *Player) int32 { return p.Char.Meso }); got != 500_000 {
		t.Fatalf("Alice meso = %d, want 500000", got)
	}

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	alice.send(w)
	alice.receiveAll(50 * time.Millisecond)
	bob.receiveAll(50 * time.Millisecond)
}

// =============================================================================
// 17. piHandleVisit: trade invite with expired/invalid trade session
// =============================================================================

func TestTradeVisitWithExpiredInvite(t *testing.T) {
	// Visit with objID=0x50B7 when pending invite exists but trade is done
	ts, fs, mem := setupEconServer(t)
	mkA := func() *Player {
		p := newEconPlayer(1262, 12062, "ExpInvA", 100000000, packet.Point{X: 10, Y: 0})()
		p.Char.Meso = 500_000
		return p
	}
	mkB := func() *Player {
		p := newEconPlayer(1263, 12063, "ExpInvB", 100000000, packet.Point{X: 20, Y: 0})()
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
	w.WriteInt(1263)
	alice.send(w)
	bob.receiveAll(60 * time.Millisecond)

	// Alice cancels (trade done)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	alice.send(w)
	alice.receiveAll(60 * time.Millisecond)
	bob.receiveAll(60 * time.Millisecond)

	// Bob tries to accept the now-expired invite
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteInt(0x50B7)
	bob.send(w)
	bob.receiveAll(80 * time.Millisecond)
	// Bob should not be in any interaction after expired invite
	hub := economyOf(ts.Server)
	hub.mu.Lock()
	busy := hub.isBusyLocked(1263)
	hub.mu.Unlock()
	if busy {
		t.Fatal("Bob should not be busy after expired invite")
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
	if len(pkt) < 6 || pkt[5] != 0 {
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
	if len(pkt) < 6 || pkt[5] != 1 {
		t.Fatalf("expected birthday success (1), got %x", pkt)
	}

	// Exit
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	alice.send(w)
	alice.receiveAll(50 * time.Millisecond)
}
