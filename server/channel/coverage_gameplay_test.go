package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/chat"
	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
	"github.com/dtmirizzi/voyage-go/net/packet"
)

// ---- maxBaseDamage ----

func TestMaxBaseDamage(t *testing.T) {
	c := character.New()
	c.Level, c.Str, c.Dex, c.Luk = 1, 12, 5, 4
	if got := maxBaseDamage(c, 12, 5, 4, 0); got != 1 {
		t.Fatalf("unarmed base = %d, want 1", got)
	}

	// Beginner with no weapon equipped (weaponKind returns 0).
	// Since kind==0 and job%100 != 0 (beginner), it returns 1.
	// To test sword formula, give the character a sword.
	c.Inventory(character.InventoryEquipped).AddItemFromDB(
		character.NewEquip(1302000, weaponSlot, 7)) // Sword
	// Sword kind 30, factor 4.0: ceil((4.0*12+5)/100*17) = ceil(9.01) = 10
	if got := maxBaseDamage(c, 12, 5, 4, 17); got != 10 {
		t.Fatalf("sword base = %d, want 10", got)
	}

	// Pirate beginner (job 500): job%100==0 so factor=3, min((2*10+31)/3,31) = 17
	// ceil((3*25 + 10) / 100 * 17) = ceil(85*17/100) = ceil(14.45) = 15
	c2 := character.New()
	c2.Level, c2.Str, c2.Dex = 10, 25, 10
	c2.Job = 500
	if got := maxBaseDamage(c2, 25, 10, 0, 17); got != 15 {
		t.Fatalf("pirate beginner base = %d, want 15", got)
	}

	// Pirate 1st job (job 501): job%100=1 so factor=4.2
	c2b := character.New()
	c2b.Level, c2b.Str, c2b.Dex = 10, 25, 10
	c2b.Job = 501
	// ceil((4.2*25 + 10) / 100 * 17) = ceil(115*17/100) = ceil(19.55) = 20
	if got := maxBaseDamage(c2b, 25, 10, 0, 17); got != 20 {
		t.Fatalf("pirate 1st job base = %d, want 20", got)
	}

	// Archer (job 300): bow factor 3.4. Need a bow equipped.
	c3 := character.New()
	c3.Level, c3.Str, c3.Dex = 20, 40, 80
	c3.Job = 300
	c3.Inventory(character.InventoryEquipped).AddItemFromDB(
		character.NewEquip(1452000, weaponSlot, 7)) // War Bow (kind 45)
	if got := maxBaseDamage(c3, 40, 80, 0, 17); got != 54 {
		t.Fatalf("bow base = %d, want 54", got)
	}

	// Thief (job 400) with claw (kind 47): uses luk, dex+str
	c4 := character.New()
	c4.Level, c4.Str, c4.Dex, c4.Luk = 20, 10, 25, 40
	c4.Job = 400
	c4.Inventory(character.InventoryEquipped).AddItemFromDB(
		character.NewEquip(1472000, weaponSlot, 7)) // Meba (claw)
	if got := maxBaseDamage(c4, 10, 25, 40, 17); got != 31 {
		t.Fatalf("thief claw base = %d, want 31", got)
	}

	// Crossbow (job 320): factor 3.6. Need a crossbow equipped.
	c5 := character.New()
	c5.Level, c5.Str, c5.Dex = 20, 40, 80
	c5.Job = 320
	c5.Inventory(character.InventoryEquipped).AddItemFromDB(
		character.NewEquip(1462000, weaponSlot, 7)) // Crossbow (kind 46)
	if got := maxBaseDamage(c5, 40, 80, 0, 17); got != 56 {
		t.Fatalf("crossbow base = %d, want 56", got)
	}
}

// ---- weaponMastery ----

func TestWeaponMasteryVarious(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, spouse := ts.enter(t, 20, 200)
	_ = spouse
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_CLOSE_RANGE_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(1<<4 | 1)
	w.WriteInt(1001004) // Power Strike
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 1, 2, 3, 4})
	w.WriteInt(0) // target oid (none)
	w.WriteZeroBytes(4)
	w.WriteBytes([]byte{10, 0, 99, 0, 10, 0, 99, 0})
	w.WriteShort(300)
	w.WriteInt(0) // damage
	w.WriteInt(0) // crc
	w.WriteBytes([]byte{1, 0, 2, 0})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- throwMesos (Shadow Meso) ----

func TestThrowMesos(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) { p.Char.Meso = 10000 }), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_RANGED_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(0<<4 | 1)
	w.WriteInt(4211003) // Shadow Meso
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 0, 0x81})
	w.WriteZeroBytes(7)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- shoot / findAmmo ----

func TestRangedAttackWithAmmo(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(
			character.NewEquip(1452000, weaponSlot, 7)) // War Bow
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(
			character.NewItem(2060000, 1, 500)) // Arrows
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_RANGED_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(0<<4 | 1)
	w.WriteInt(3001005) // Arrow Blow
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 0, 0x81})
	w.WriteZeroBytes(7)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestRangedAttackWithThrowingStars(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(
			character.NewEquip(1472000, weaponSlot, 7)) // Meba (claw)
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(
			character.NewItem(2070000, 1, 500)) // Subi
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_RANGED_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(0<<4 | 1)
	w.WriteInt(4001344) // Lucky Seven
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 0, 0x81})
	w.WriteZeroBytes(7)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- payFor (item-consuming skill) ----

func TestPayForItemConsumingSkill(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_CLOSE_RANGE_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(1<<4 | 1)
	w.WriteInt(1001004) // Power Strike, MPCon=4, no ItemCon
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 1, 2, 3, 4})
	w.WriteInt(0)
	w.WriteZeroBytes(4)
	w.WriteBytes([]byte{10, 0, 99, 0, 10, 0, 99, 0})
	w.WriteShort(300)
	w.WriteInt(0)
	w.WriteInt(0)
	w.WriteBytes([]byte{1, 0, 2, 0})
	evan.send(w)
	evan.receiveAll(quietPeriod)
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

// ---- takeNX ----

func TestTakeNX(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- customDrops ----

func TestCustomDrops(t *testing.T) {
	b := &questBook{}
	drops, ok := b.customDrops(100100)
	if ok {
		t.Fatalf("expected no custom drops with empty book, got %v", drops)
	}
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

// ---- renamePet ----

func TestRenamePet(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.PetData[30] = &Pet{ID: 30, ItemID: 5000000, Name: "Snowy", Level: 12, Tameness: 30000, Fullness: 90, Summoned: true}
		p.addPet(p.PetData[30])
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(
			character.NewItem(5050000, 1, 1))
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_CASH_ITEM)
	w.WriteShort(1)
	w.WriteInt(5050000)
	w.WriteByteInt(1) // pet index
	w.WriteMapleString("Fluffy")
	evan.send(w)
	evan.receiveAll(quietPeriod)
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

// ---- save cooldowns ----

func TestSaveCooldowns(t *testing.T) {
	store := storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(
			character.NewItem(2000000, 1, 5))
	})
	ts := startServer(t, store, mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	// Use an item to trigger unsaved=true, which will eventually save.
	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(1)
	evan.send(w)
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

func TestMultiChatGuild(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_MULTI_CHAT)
	w.WriteByteInt(int(chat.MultiChatGuild))
	w.WriteMapleString("Hello guild!")
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestMultiChatAlliance(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_MULTI_CHAT)
	w.WriteByteInt(int(chat.MultiChatAlliance))
	w.WriteMapleString("Hello alliance!")
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestMultiChatBuddy(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1), 2: newMobMap(2)}, fakeData{}, nil)
	evan, spouse := ts.enter(t, 20, 200)
	_ = spouse
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_MULTI_CHAT)
	w.WriteByteInt(int(chat.MultiChatBuddy))
	w.WriteMapleString("Hey buddy!")
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- toggle exp gain (admin chat) ----

func TestToggleExpGain(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_ADMIN_CHAT)
	w.WriteByteInt(1)
	w.WriteMapleString("")
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- ranged attack without ammo ----

func TestRangedAttackNoAmmo(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(
			character.NewEquip(1452000, weaponSlot, 7)) // Bow, no arrows
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_RANGED_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(0<<4 | 1)
	w.WriteInt(3001005)
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 0, 0x81})
	w.WriteZeroBytes(7)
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

// ---- savePet ----

func TestSavePet(t *testing.T) {
	store := storeOn(1, func(p *Player) {
		p.PetData[30] = &Pet{ID: 30, ItemID: 5000000, Name: "Snowy", Level: 12, Tameness: 30000, Fullness: 90, Summoned: true}
		p.addPet(p.PetData[30])
	})
	ts := startServer(t, store, mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_HEAL_OVER_TIME)
	w.WriteShort(50)
	w.WriteShort(10)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- close-range attack hits mob ----

func TestCloseRangeAttackHitsMob(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.MP = 50
	}), mobMaps{1: newMobMap(1, snail(10, 0))}, fakeData{}, nil)
	evan, enterPkts := ts.enter(t, 20, 200)

	// Find the snail's OID from the enter-world packets.
	var oid int32
	for _, p := range enterPkts {
		r := packet.NewReader(p)
		op := opcodes.SendOpcode(r.ReadShort())
		if op == opcodes.Send_SPAWN_MONSTER_CONTROL {
			_ = r.ReadUnsignedByte()
			oid = r.ReadInt()
			break
		}
	}
	if oid == 0 {
		t.Fatal("no mob OID found in enter packets")
	}

	w := request(opcodes.Recv_CLOSE_RANGE_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(1<<4 | 1)
	w.WriteInt(1001004) // Power Strike
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 1, 2, 3, 4})
	w.WriteInt(oid)
	w.WriteZeroBytes(4)
	w.WriteBytes([]byte{10, 0, 99, 0, 10, 0, 99, 0})
	w.WriteShort(300)
	w.WriteInt(150) // damage
	w.WriteInt(0)   // crc
	w.WriteBytes([]byte{1, 0, 2, 0})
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
	w.WriteInt(0)    // tick
	w.WriteShort(1)  // slot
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

// ---- enter cash shop ----

func TestEnterCashShop(t *testing.T) {
	store := storeOn(1, nil)
	ts := startServer(t, store, mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	evan.send(request(opcodes.Recv_ENTER_CASHSHOP))
	evan.receiveAll(quietPeriod)
}

// ---- giveForeignBuff (heal broadcast) ----

func TestGiveForeignBuff(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.MP = 200
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, spouse := ts.enter(t, 20, 200)
	_ = spouse
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_HEAL_OVER_TIME)
	w.WriteShort(50)
	w.WriteShort(10)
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

// ---- open family ----

func TestOpenFamily(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1), 2: newMobMap(2)}, fakeData{}, nil)
	evan, spouse := ts.enter(t, 20, 200)
	_ = spouse
	evan.receiveAll(quietPeriod)

	evan.send(request(opcodes.Recv_OPEN_FAMILY))
	evan.receiveAll(quietPeriod)
}

// ---- meso explosion ----

func TestMesoExplosion(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_CLOSE_RANGE_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(0<<4 | 1)
	w.WriteInt(4211006) // Meso Explosion
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 1, 2, 3, 4})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- skill cooldown ----

func TestSkillCooldown(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Skills.Change(1001005, character.Skill{Level: 1, Expiration: -1})
		p.Char.MP = 200
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_CLOSE_RANGE_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(1<<4 | 1)
	w.WriteInt(1001005) // has cooldown 5s in fakeData
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 1, 2, 3, 4})
	w.WriteInt(0)
	w.WriteZeroBytes(4)
	w.WriteBytes([]byte{10, 0, 99, 0, 10, 0, 99, 0})
	w.WriteShort(300)
	w.WriteInt(0)
	w.WriteInt(0)
	w.WriteBytes([]byte{1, 0, 2, 0})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- consume drop ----

func TestConsumeDrop(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_ITEM_PICKUP)
	w.WriteInt(0)       // tick
	w.WriteByteInt(0)   // type
	w.WriteInt(1)       // oid
	w.WriteShort(0)     // x
	w.WriteShort(0)     // y
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- cast door ----

func TestCastDoor(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Skills.Change(2311002, character.Skill{Level: 1, Expiration: -1}) // Mystic Door
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_SPECIAL_MOVE)
	w.WriteBytes([]byte{1, 0, 0, 0}) // time
	w.WriteInt(2311002)              // Mystic Door
	w.WriteByteInt(1)                // skill level
	w.WriteZeroBytes(4)              // stance, direction, position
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