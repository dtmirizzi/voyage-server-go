package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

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
