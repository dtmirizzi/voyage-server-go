package channel

import (
	"database/sql"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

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

func TestCov3NpcTalk(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_NPC_TALK)
	w.WriteInt(0)
	w.WriteByteInt(0)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3ChangeChannel(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_CHANGE_CHANNEL)
	w.WriteByteInt(2)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- teleport rock ----

func TestCoverageTeleportRock(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(
			character.NewItem(5040000, 1, 1))
		p.TeleportMaps[0] = 100000000
	}), mobMaps{1: newMobMap(1), 100000000: newMobMap(100000000)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_CASH_ITEM)
	w.WriteShort(1)
	w.WriteInt(5040000)
	w.WriteInt(100000000)
	w.WriteInt(0) // spawn point
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- feedCashFood ----

func TestFeedCashFood(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.PetData[30] = &Pet{ID: 30, ItemID: 5000000, Name: "Snowy", Level: 12, Tameness: 30000, Fullness: 90, Summoned: true}
		p.addPet(p.PetData[30])
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(
			character.NewItem(5240000, 1, 1))
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_CASH_ITEM)
	w.WriteShort(1)
	w.WriteInt(5240000)
	w.WriteByteInt(1) // pet index
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- isMapleIsland ----

func TestIsMapleIsland(t *testing.T) {
	if !isMapleIsland(10000) {
		t.Fatal("expected map 10000 to be Maple Island")
	}
	if !isMapleIsland(20000) {
		t.Fatal("expected map 20000 to be Maple Island")
	}
	if isMapleIsland(100000000) {
		t.Fatal("expected Henesys to NOT be Maple Island")
	}
}

// TestInTxRollback tests the inTx rollback path.
func TestInTxRollback(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	call := 0
	err := inTx(ctx, db.sql, func(tx *sql.Tx) error {
		call++
		return errors.New("boom")
	})
	if err == nil || call != 1 {
		t.Errorf("expected error, got %v, call=%d", err, call)
	}
}

func TestBtoi(t *testing.T) {
	t.Parallel()
	if btoi(true) != 1 {
		t.Error("true -> 1")
	}
	if btoi(false) != 0 {
		t.Error("false -> 0")
	}
}

func TestIgnores(t *testing.T) {
	t.Parallel()
	p := NewPlayer(character.New())
	// No pet ignore item equipped.
	if p.ignores(4000000) {
		t.Error("should not ignore without the item")
	}
	// With pet ignore item equipped.
	p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(character.NewEquip(itemPetIgnore, -119, 0))
	if p.ignores(4000000) {
		t.Error("should not ignore without exclusions")
	}
	p.Exclusions = []PetExclusion{{PetID: 30, Items: []int32{4000000}}}
	if !p.ignores(4000000) {
		t.Error("should ignore 4000000")
	}
	if p.ignores(4000001) {
		t.Error("should not ignore 4000001")
	}
	// Meso magnet: math.MaxInt32 for mesos, add to exclusions.
	p.Exclusions[0].Items = append(p.Exclusions[0].Items, math.MaxInt32)
	if !p.ignores(math.MaxInt32) {
		t.Error("should ignore mesos when meso magnet is worn and in exclusions")
	}
}
