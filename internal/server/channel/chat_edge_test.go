package channel

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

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

// ---- megaphone ----

func TestMegaphone(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Level = 15
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(
			character.NewItem(5071000, 1, 1))
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, spouse := ts.enter(t, 20, 200)
	_ = spouse
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_CASH_ITEM)
	w.WriteShort(1) // slot
	w.WriteInt(5071000)
	w.WriteMapleString("Hello!")
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestSuperMegaphone(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Level = 15
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(
			character.NewItem(5072000, 1, 1))
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_CASH_ITEM)
	w.WriteShort(1)
	w.WriteInt(5072000)
	w.WriteMapleString("Hello world!")
	w.WriteByteInt(0) // ear
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestItemMegaphone(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Level = 15
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(
			character.NewItem(5076000, 1, 1))
		p.Char.Inventory(character.InventoryEquip).AddItemFromDB(
			character.NewEquip(1302000, 1, 7))
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_CASH_ITEM)
	w.WriteShort(1)
	w.WriteInt(5076000)
	w.WriteMapleString("Check out my sword!")
	w.WriteByteInt(1) // ear=true
	w.WriteByteInt(1) // has item
	w.WriteInt(1)     // kind=equip
	w.WriteShort(1)   // slot
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestMultiMegaphone(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Level = 15
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(
			character.NewItem(5077000, 1, 1))
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_CASH_ITEM)
	w.WriteShort(1)
	w.WriteInt(5077000)
	w.WriteByteInt(2) // 2 lines
	w.WriteMapleString("Line 1")
	w.WriteMapleString("Line 2")
	w.WriteByteInt(0) // ear
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestMegaphoneLowLevel(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Level = 5
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(
			character.NewItem(5071000, 1, 1))
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_CASH_ITEM)
	w.WriteShort(1)
	w.WriteInt(5071000)
	w.WriteMapleString("Too young!")
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- handleAdminChat ----

func TestHandleAdminChat(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_ADMIN_CHAT)
	w.WriteByteInt(0)
	w.WriteMapleString("/help")
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- handleCloseChalkboard ----

func TestHandleCloseChalkboard(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	evan.send(request(opcodes.Recv_CLOSE_CHALKBOARD))
	evan.receiveAll(quietPeriod)
}

// ---- writeChalkboard ----

func TestWriteChalkboard(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_CASH_ITEM)
	w.WriteShort(1)
	w.WriteInt(5100000) // Chalkboard
	w.WriteMapleString("Looking for party")
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- multi chat ----

func TestMultiChatParty(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_MULTI_CHAT)
	w.WriteByteInt(int(chat.MultiChatParty))
	w.WriteMapleString("Hello party!")
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- spouse chat ----

func TestSpouseChat(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1), 2: newMobMap(2)}, fakeData{}, nil)
	evan, spouse := ts.enter(t, 20, 200)
	_ = spouse
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_SPOUSE_CHAT)
	w.WriteMapleString("Hello dear!")
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- admin chat as GM ----

func TestHandleAdminChatGM(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	admin, _ := ts.enter(t, 1, 1) // Admin (GM level 6)
	admin.receiveAll(quietPeriod)

	w := request(opcodes.Recv_ADMIN_CHAT)
	w.WriteByteInt(0)
	w.WriteMapleString("/help")
	admin.send(w)
	admin.receiveAll(quietPeriod)
}

// ---- broadcast channel via admin chat ----

func TestBroadcastChannel(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	admin, _ := ts.enter(t, 1, 1) // Admin (GM level 6)
	admin.receiveAll(quietPeriod)

	w := request(opcodes.Recv_ADMIN_CHAT)
	w.WriteByteInt(0)
	w.WriteMapleString("!notice Hello channel!")
	admin.send(w)
	admin.receiveAll(quietPeriod)
}

// TestCashItemMegaphoneType6 tests the item megaphone (type 6) branch.
func TestCashItemMegaphoneType6(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Name = "Evan"
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5076000, 1, 1))
		}
	})
	w := req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5076000))
	w.WriteMapleString("hello")
	w.WriteByteInt(0)
	w.WriteByteInt(0)
	got := ask2(p, w)
	wantIn(t, "type 6", got, "440008"+mapleString("Evan : hello"))
}

// TestCashItemMegaphoneType7 tests the multi-line megaphone (type 7) branch.
func TestCashItemMegaphoneType7(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Name = "Evan"
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5077000, 1, 1))
		}
	})
	w := req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5077000))
	w.WriteByteInt(2)
	w.WriteMapleString("line1")
	w.WriteMapleString("line2")
	w.WriteByteInt(1)
	got := ask2(p, w)
	wantIn(t, "type 7", got, "44000a")
}

// TestCashItemMegaphoneType7Bad tests invalid n for type 7.
func TestCashItemMegaphoneType7Bad(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5077000, 1, 1))
		}
	})
	w := req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5077000))
	w.WriteByteInt(0)
	w.WriteMapleString("line1")
	w.WriteByteInt(1)
	got := ask2(p, w)
	wantIn(t, "bad n", got, enabled)
}

// TestChalkboardInFM tests writeChalkboard in a free market room (error path).
func TestChalkboardInFM(t *testing.T) {
	t.Parallel()
	// The chalkboard is refused in a Free Market room, so the character must be
	// on one: register 910000001 and start it there (storeOn sets the MapID).
	store := storeOn(910000001, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5370000, 1, 1))
		}
	})
	ts := startServer(t, store, mobMaps{910000001: newMobMap(910000001)}, miscGame(t, "testdata", misc2Items), nil)
	evan, _ := ts.enter(t, 20, 200)

	w := req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5370000))
	w.WriteMapleString("shop")
	evan.send(w)
	got, _ := evan.receiveAll(quietPeriod)
	wantIn(t, "FM chalkboard", strings.Join(hexes(got), " "), pinkText("You cannot use the chalkboard here."))
}
