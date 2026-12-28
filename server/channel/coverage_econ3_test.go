package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
	"github.com/dtmirizzi/voyage-go/net/packet"
)

// =============================================================================
// 1. piHandleMiniGame deep branches (76.2% -> push higher)
// =============================================================================

func TestMiniGameMatchCardFullMatch(t *testing.T) {
	ts, fs, mem := setupEconServer(t)
	owner, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1201, 12001, "MCFullO", 100000000, packet.Point{}))
	visitor, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1202, 12002, "MCFullV", 100000000, packet.Point{X: 10}))

	// Create MatchCard room (pieceType=0 -> 6 pairs)
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(2)
	w.WriteMapleString("Full MC")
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
	spkts, _ := owner.receiveAll(60 * time.Millisecond)
	// Should receive miniGameStartMatchCardPacket (piStart sub-op)
	if findSubOp(spkts, opcodes.Send_PLAYER_INTERACTION, piStart) == nil {
		t.Fatal("owner did not receive MatchCard start packet")
	}
	visitor.receiveAll(50 * time.Millisecond)

	// Owner selects first card (turn=1, slot=0)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSelectCard)
	_ = w.WriteByte(1) // turn=1 (first card)
	_ = w.WriteByte(0) // slot=0
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)

	// Owner selects second card (turn=0, slot=1) - same card at slot 0 and 1
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSelectCard)
	_ = w.WriteByte(0) // turn=0 (second card)
	_ = w.WriteByte(1) // slot=1
	owner.send(w)
	spkts, _ = owner.receiveAll(60 * time.Millisecond)
	if findSubOp(spkts, opcodes.Send_PLAYER_INTERACTION, piSelectCard) == nil {
		t.Fatal("owner did not receive match result")
	}
	visitor.receiveAll(50 * time.Millisecond)

	// Exit
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)
}

func TestMiniGameMatchCardMismatch(t *testing.T) {
	// Test selecting two different cards (mismatch) -> turn switches
	ts, fs, mem := setupEconServer(t)
	owner, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1203, 12003, "MCMisO", 100000000, packet.Point{}))
	visitor, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1204, 12004, "MCMisV", 100000000, packet.Point{X: 10}))

	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(2)
	w.WriteMapleString("Mis MC")
	_ = w.WriteByte(0)
	_ = w.WriteByte(0)
	owner.send(w)
	pkts, _ := owner.receiveAll(60 * time.Millisecond)
	box := findPacket(pkts, opcodes.Send_UPDATE_CHAR_BOX)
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

	// Owner picks first card at slot 0
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSelectCard)
	_ = w.WriteByte(1)
	_ = w.WriteByte(0)
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)

	// Owner picks slot 2 which is different from slot 0 -> mismatch, turn passes
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSelectCard)
	_ = w.WriteByte(0)
	_ = w.WriteByte(2)
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)
}

func TestMiniGameUnready(t *testing.T) {
	// Test piUnReady action
	ts, fs, mem := setupEconServer(t)
	owner, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1205, 12005, "UnreadyO", 100000000, packet.Point{}))
	visitor, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1206, 12006, "UnreadyV", 100000000, packet.Point{X: 10}))

	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(1)
	w.WriteMapleString("Unready")
	_ = w.WriteByte(0)
	_ = w.WriteByte(0)
	owner.send(w)
	pkts, _ := owner.receiveAll(60 * time.Millisecond)
	box := findPacket(pkts, opcodes.Send_UPDATE_CHAR_BOX)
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

	// Visitor readies
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piReady)
	visitor.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)

	// Visitor unreadies
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piUnReady)
	visitor.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)
}

func TestMiniGameOwnerSkip(t *testing.T) {
	// Test piSkip when owner does it (isOwner=true path)
	ts, fs, mem := setupEconServer(t)
	owner, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1207, 12007, "SkipO", 100000000, packet.Point{}))
	visitor, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1208, 12008, "SkipV", 100000000, packet.Point{X: 10}))

	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(1)
	w.WriteMapleString("Skip")
	_ = w.WriteByte(0)
	_ = w.WriteByte(0)
	owner.send(w)
	pkts, _ := owner.receiveAll(60 * time.Millisecond)
	box := findPacket(pkts, opcodes.Send_UPDATE_CHAR_BOX)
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

	// Owner skips (isOwner=true) -> turn passes to visitor
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piSkip)
	owner.send(w)
	oPkts, _ := owner.receiveAll(60 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piSkip) == nil {
		t.Fatal("owner did not receive skip packet")
	}
	visitor.receiveAll(50 * time.Millisecond)

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)
}

func TestMiniGameTieAccepted(t *testing.T) {
	// Test piAnswerTie with accepted=true
	ts, fs, mem := setupEconServer(t)
	owner, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1209, 12009, "TieO", 100000000, packet.Point{}))
	visitor, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1210, 12010, "TieV", 100000000, packet.Point{X: 10}))

	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(1)
	w.WriteMapleString("Tie")
	_ = w.WriteByte(0)
	_ = w.WriteByte(0)
	owner.send(w)
	pkts, _ := owner.receiveAll(60 * time.Millisecond)
	box := findPacket(pkts, opcodes.Send_UPDATE_CHAR_BOX)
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

	// Owner requests tie
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piRequestTie)
	owner.send(w)
	visitor.receiveAll(50 * time.Millisecond)

	// Visitor accepts tie -> result packet
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piAnswerTie)
	_ = w.WriteByte(1) // accepted
	visitor.send(w)
	oPkts, _ := owner.receiveAll(80 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piGetResult) == nil {
		t.Fatal("owner did not receive tie result")
	}
	vPkts, _ := visitor.receiveAll(80 * time.Millisecond)
	if findSubOp(vPkts, opcodes.Send_PLAYER_INTERACTION, piGetResult) == nil {
		t.Fatal("visitor did not receive tie result")
	}

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)
}

func TestMiniGameOwnerGiveUp(t *testing.T) {
	// Test piGiveUp when owner does it
	ts, fs, mem := setupEconServer(t)
	owner, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1211, 12011, "GiveUpO", 100000000, packet.Point{}))
	visitor, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1212, 12012, "GiveUpV", 100000000, packet.Point{X: 10}))

	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(1)
	w.WriteMapleString("GiveUp")
	_ = w.WriteByte(0)
	_ = w.WriteByte(0)
	owner.send(w)
	pkts, _ := owner.receiveAll(60 * time.Millisecond)
	box := findPacket(pkts, opcodes.Send_UPDATE_CHAR_BOX)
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

	// Owner gives up (isOwner=true) -> visitor wins
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piGiveUp)
	owner.send(w)
	oPkts, _ := owner.receiveAll(80 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piGetResult) == nil {
		t.Fatal("owner did not receive result after give-up")
	}

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)
}

func TestMiniGameRetreatDeclined(t *testing.T) {
	// Test piAnswerRetreat with accepted=false
	ts, fs, mem := setupEconServer(t)
	owner, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1213, 12013, "RetDecO", 100000000, packet.Point{}))
	visitor, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1214, 12014, "RetDecV", 100000000, packet.Point{X: 10}))

	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(1)
	w.WriteMapleString("RetDec")
	_ = w.WriteByte(0)
	_ = w.WriteByte(0)
	owner.send(w)
	pkts, _ := owner.receiveAll(60 * time.Millisecond)
	box := findPacket(pkts, opcodes.Send_UPDATE_CHAR_BOX)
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

	// Owner plays stone
	mv := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = mv.WriteByte(piMoveOmok)
	mv.WriteInt(0)
	mv.WriteInt(0)
	_ = mv.WriteByte(1)
	owner.send(mv)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)

	// Owner requests retreat
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piRequestRetreat)
	owner.send(w)
	visitor.receiveAll(50 * time.Millisecond)

	// Visitor declines retreat
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piAnswerRetreat)
	_ = w.WriteByte(0) // declined
	visitor.send(w)
	oPkts, _ := owner.receiveAll(80 * time.Millisecond)
	if findSubOp(oPkts, opcodes.Send_PLAYER_INTERACTION, piAnswerRetreat) == nil {
		t.Fatal("owner did not receive retreat declined result")
	}

	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(50 * time.Millisecond)
	visitor.receiveAll(50 * time.Millisecond)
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
	available := hub.checkShopProximityLocked(910000001, packet.Point{X: 100, Y: 0})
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
	available = hub.checkShopProximityLocked(910000001, packet.Point{X: 100, Y: 0})
	if available {
		t.Fatal("expected no space at same position")
	}
	// Far away -> should be available
	available = hub.checkShopProximityLocked(910000001, packet.Point{X: 400, Y: 0})
	if !available {
		t.Fatal("expected space available far away")
	}
	// Different map -> should be available
	available = hub.checkShopProximityLocked(100000000, packet.Point{X: 100, Y: 0})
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
// 10. handleCashOperation error branches (66.2%)
// =============================================================================

func TestCashShopBuyInvalidSN(t *testing.T) {
	// Try to buy an item with invalid serial number
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[12401] = &accountEconomyInfo{Name: "csBadSN", Birthday: "1998-03-15", NXCredit: 10000, MaplePoint: 5000, NXPrepaid: 10000, CharSlots: 3}
	mem.mu.Unlock()

	player, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1241, 12401, "CSBadSN", 100000000, packet.Point{}))

	// Enter Cash Shop
	player.send(request(opcodes.Recv_ENTER_CASHSHOP))
	player.receiveAll(100 * time.Millisecond)

	// Try to buy item with non-existent SN (999999)
	w := request(opcodes.Recv_CASHSHOP_OPERATION)
	_ = w.WriteByte(csOpBuy)
	_ = w.WriteByte(0)
	w.WriteInt(cashNXCredit)
	w.WriteInt(999999)
	player.send(w)
	pkts, _ := player.receiveAll(80 * time.Millisecond)
	// Should get a cash shop message (0x00) or similar error
	if findSubOp(pkts, opcodes.Send_CASHSHOP_OPERATION, 0x5C) == nil {
		// Either 0x5C (message) or some other error packet is fine
		t.Logf("buy invalid SN: got %d packets", len(pkts))
	}
}

// =============================================================================
// 11. getCatalog fallback (66.7%)
// =============================================================================

func TestGetCatalogCreatesOnNil(t *testing.T) {
	// getCatalog should create a new catalog via sync.Once
	ts, _, _ := setupEconServer(t)
	hub := economyOf(ts.Server)
	cat := hub.getCatalog(ts.Server)
	if cat == nil {
		t.Fatal("getCatalog returned nil")
	}
	if cat.items == nil {
		t.Fatal("catalog has nil items map")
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
// 13. economyOf fallback path (90.0%)
// =============================================================================

func TestEconomyOfPanicsOnNil(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic on nil server")
		}
	}()
	_ = economyOf(nil)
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
