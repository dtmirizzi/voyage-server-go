package channel

import (
	"context"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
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

func TestCov3UseUpItem(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0))}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 20
			p.Char.Job = 310
			p.Char.Skills.Change(1100000, character.Skill{Level: 1, Expiration: -1})
			bow := character.NewEquip(1452000, weaponSlot, 7)
			p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(bow)
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(2060000, 1, 100))
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := attackRequest(opcodes.Recv_RANGED_ATTACK, 1100000, blows{firstMob, []int32{1}})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3ItemMove(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_ITEM_MOVE)
	w.WriteByteInt(1)
	w.WriteShort(1)
	w.WriteShort(2)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3ItemSort(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_ITEM_SORT)
	w.WriteByteInt(2)
	w.WriteByteInt(0)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3UseItem(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3UseReturnScroll(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(2030000)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3HandleMountFood(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_MOUNT_FOOD)
	w.WriteInt(0)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3EquipItem(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_ITEM_MOVE)
	w.WriteByteInt(1)
	w.WriteShort(1)
	w.WriteShort(-5)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3ScrollItem(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(2040000)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3Chair(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventorySetup).AddItemFromDB(character.NewItem(3010000, 1, 1))
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(3010000)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3HandleItemMoveChair(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_ITEM_MOVE)
	w.WriteByteInt(3)
	w.WriteShort(1)
	w.WriteShort(0)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3TakeOffItem(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_ITEM_MOVE)
	w.WriteByteInt(1)
	w.WriteShort(-5)
	w.WriteShort(0)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3WearRing(t *testing.T) {
	p := seedEvan()
	ring := p.Char.Inventory(character.InventoryEquipped).FindByID(1112001)
	if ring != nil {
		p.wearRing(ring, false)
	}
}

func TestCov3MountFood(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_MOUNT_FOOD)
	w.WriteInt(0)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- alchemy ----

func TestAlchemyHermit(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Job = 411 // Hermit
		p.Char.Skills.Change(4110000, character.Skill{Level: 10, Expiration: -1})
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(
			character.NewItem(2000000, 1, 5))
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0) // tick
	w.WriteShort(1) // slot
	w.WriteShort(1) // quantity
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestAlchemyNightWalker(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Job = 1411 // Night Walker 3rd
		p.Char.Skills.Change(14110003, character.Skill{Level: 10, Expiration: -1})
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(
			character.NewItem(2000000, 1, 5))
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- wearRing ----

func TestWearRing(t *testing.T) {
	p := seedEvan()
	// Find the friendship ring (1112001) and its RingID.
	ring := p.Char.Inventory(character.InventoryEquipped).FindByID(1112001)
	if ring == nil || ring.Equip == nil {
		t.Fatal("expected Evan to have a friendship ring with Equip")
	}
	rID := ring.Equip.RingID

	// Find the matching Ring. Item 1112001 (ID 12) goes to CrushRings.
	var target *Ring
	for i := range p.CrushRings {
		if p.CrushRings[i].ID == rID {
			target = &p.CrushRings[i]
			break
		}
	}
	if target == nil {
		// Try FriendshipRings as fallback.
		for i := range p.FriendshipRings {
			if p.FriendshipRings[i].ID == rID {
				target = &p.FriendshipRings[i]
				break
			}
		}
	}
	if target == nil {
		t.Fatal("no matching ring in CrushRings or FriendshipRings")
	}

	// wearRing with worn=false.
	p.wearRing(ring, false)
	if target.Worn {
		t.Fatal("expected ring unworn after wearRing(false)")
	}

	// wearRing with worn=true.
	p.wearRing(ring, true)
	if !target.Worn {
		t.Fatal("expected ring worn after wearRing(true)")
	}

	// Non-ring item (no RingID) is a no-op.
	if sword := p.Char.Inventory(character.InventoryEquipped).FindByID(1302000); sword != nil {
		p.wearRing(sword, false)
	}
}

// ---- hammer ----

func TestHammer(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(
			character.NewItem(5570000, 1, 1))
		p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(
			character.NewEquip(1302000, 1, 7))
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_CASH_ITEM)
	w.WriteShort(1)
	w.WriteInt(5570000)
	w.WriteShort(1) // slot
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- vegas spell ----

func TestCoverageVegasSpell(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(
			character.NewItem(5450000, 1, 1))
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_CASH_ITEM)
	w.WriteShort(1)
	w.WriteInt(5450000)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- scripted item ----

func TestScriptedItem(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(
			character.NewItem(5000000, 1, 1))
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_SCRIPTED_ITEM)
	w.WriteInt(0)   // tick
	w.WriteShort(1) // slot
	w.WriteInt(5000000)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- scroll handler ----

func TestScrollHandler(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(
			character.NewItem(2040000, 1, 1)) // Sword ATT scroll
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_UPGRADE_SCROLL)
	w.WriteZeroBytes(4) // tick
	w.WriteShort(1)     // scroll slot
	w.WriteShort(-11)   // equip slot (weapon)
	w.WriteShort(0)     // white scroll
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- use item ----

func TestCoverageUseItem(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(
			character.NewItem(2000000, 1, 5))
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0) // tick
	w.WriteShort(1) // slot
	w.WriteShort(1) // quantity
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- use return scroll ----

func TestUseReturnScroll(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.MapID = 100000000 // Henesys
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(
			character.NewItem(2030000, 1, 1))
	}), mobMaps{1: newMobMap(1), 100000000: newMobMap(100000000)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_RETURN_SCROLL)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- mark item ----

func TestMarkItem(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(
			character.NewItem(5060000, 1, 1)) // Item tag
		p.Char.Inventory(character.InventoryEquip).AddItemFromDB(
			character.NewEquip(1302000, 1, 7))
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_CASH_ITEM)
	w.WriteShort(1)
	w.WriteInt(5060000)
	w.WriteMapleString("My Sword")
	w.WriteInt(1)   // inventory type (equip)
	w.WriteShort(1) // slot
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- unknown cash item ----

func TestHandleCashItemUnknown(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(
			character.NewItem(5990000, 1, 1)) // Unknown cash item
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_CASH_ITEM)
	w.WriteShort(1)
	w.WriteInt(5990000)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// TestLoadItemsEmpty tests loadItems with no items.
func TestLoadItemsEmpty(t *testing.T) {
	db := openTestDB(t)
	p := NewPlayer(character.New())
	p.Char.ID = -1
	if err := db.loadItems(t.Context(), p); err != nil {
		t.Errorf("empty items: %v", err)
	}
}

// TestCashItemJukebox tests the jukebox branch (510) of handleCashItem.
// Uses misc2Duo which has a proper book (srv.book() != nil).
func TestCashItemJukebox(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5100000, 1, 1))
		}
	})
	got := ask2(p, req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5100000)))
	wantIn(t, "jukebox", got, pkt(opcodes.Send_PLAY_JUKEBOX, le32(5100000)+mapleString("Evan")))
}

// TestCashItemDefault tests the default branch of handleCashItem.
func TestCashItemDefault(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5999999, 1, 1))
		}
	})
	got := ask2(p, req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5999999)))
	wantIn(t, "default", got, pinkText("This item can't be used yet."))
}
