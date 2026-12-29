package channel

import (
	"context"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

func TestCov3HandlePetFood(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_PET_FOOD)
	w.WriteInt(0)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3PetCommand(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_PET_COMMAND)
	w.WriteInt(30)
	w.WriteByteInt(0)
	w.WriteZeroBytes(7)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3SpawnPet(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_SPAWN_PET)
	w.WriteInt(30)
	w.WriteByteInt(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3MovePet(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_MOVE_PET)
	w.WriteInt(30)
	w.WriteZeroBytes(1 + 8*2 + 4)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3PetLoot(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_PET_LOOT)
	w.WriteInt(30)
	w.WriteInt(1)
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

// =============================================================================
// Third-pass coverage: misc2.go deep branches + social.go family/alliance
// =============================================================================

// =============================================================================
// 1. MISC2: Pet auto-pot error branches
// =============================================================================

func TestPetAutoPotDead(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.HP = 0
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(item(2000000, 1, 5))
		}
	})
	ask2(p, req(opcodes.Recv_PET_AUTO_POT, int8(0), int64(30), 0, int16(99), 2000000))
}

func TestPetAutoPotWrongItem(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.HP = p.Char.MaxHP - 120
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(item(2000000, 1, 5))
		}
	})
	ask2(p, req(opcodes.Recv_PET_AUTO_POT, int8(0), int64(30), 0, int16(1), 4000000))
}

// =============================================================================
// 2. MISC2: Pet loot error branches
// =============================================================================

func TestPetLootNoPet(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	ask2(p, req(opcodes.Recv_PET_LOOT, int32(0), make([]byte, 13), int32(1)))
}

// coverage_store2_test.go — store.go + transfers.go + cashitem.go uncovered branches.

// ---- store.go ----

// TestPetDB tests the pet loading method.
func TestPetDB(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	res, err := db.sql.ExecContext(ctx,
		"INSERT INTO pets (name, level, closeness, fullness, summoned, flag) VALUES ('TestPet', 5, 500, 80, 1, 0)")
	if err != nil {
		t.Fatal(err)
	}
	petID, _ := res.LastInsertId()
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM pets WHERE petid = ?", petID)
	})
	it := character.NewItem(5000000, 1, 1)
	it.PetID = int32(petID)
	pet, err := db.pet(ctx, it)
	if err != nil {
		t.Fatal(err)
	}
	if pet == nil || pet.Name != "TestPet" || pet.Level != 5 || pet.Tameness != 500 || pet.Fullness != 80 || !pet.Summoned {
		t.Errorf("pet: %+v", pet)
	}
	it.PetID = -999
	pet, err = db.pet(ctx, it)
	if err != nil || pet != nil {
		t.Errorf("nonexistent pet: %+v, %v", pet, err)
	}
}
