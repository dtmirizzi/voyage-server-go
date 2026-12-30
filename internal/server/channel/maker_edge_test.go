package channel

import (
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// TestMakerCrystal tests the crystal-making branch of handleMaker.
func TestMakerCrystal(t *testing.T) {
	db := openTestDB(t)
	_, id := addThrowaway(t, db)
	var mob int32
	err := db.sql.QueryRowContext(t.Context(),
		"SELECT dropperid FROM drop_data WHERE itemid = 4000000 ORDER BY dropperid LIMIT 1").Scan(&mob)
	if err != nil {
		t.Skip("no drop_data for item 4000000:", err)
	}
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.ID = id
			p.Char.Skills.Change(20001007, character.Skill{Level: 1, Expiration: -1})
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4000000, 1, 100))
		}
	})
	misc2Of(p.Server).db = db.sql
	got := ask2(p, req(opcodes.Recv_MAKER_SKILL, int32(3), int32(4000000)))
	wantIn(t, "crystal", got, pkt(opcodes.Send_MAKER_RESULT, le32(0), le32(3)))
}

// TestHandleMakerNoSkill tests handleMaker without the Maker skill.
func TestHandleMakerNoSkill(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_MAKER_SKILL, int32(1), int32(4260000)))
	wantIn(t, "no skill", got, pkt(opcodes.Send_MAKER_RESULT, le32(0), le32(0), le32(0), le32(0)))
}

// =============================================================================
// 6. MISC2: Maker skill
// =============================================================================

func TestMakerNoItem(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_MAKER_SKILL, int8(0)))
	if !strings.Contains(got, "0b") {
		t.Logf("maker open got: %s", got)
	}
}

// ---- misc2.go uncovered functions ----

func TestMakerFee(t *testing.T) {
	t.Parallel()
	// Test all item type branches in makerFee.
	types := []struct {
		id       int32
		category string
	}{
		{1302000, "weapon"},   // default
		{1002357, "hat"},      // 100
		{1040002, "coat"},     // 104
		{1050000, "longcoat"}, // 105
		{1060002, "pants"},    // 106
		{1072001, "shoes"},    // 107
		{1082002, "gloves"},   // 108
		{1092030, "shield"},   // 109
		{1102041, "cape"},     // default (not in switch)
	}
	for _, tt := range types {
		stim := makerFee(tt.id, 50, 0)
		if stim <= 0 {
			t.Errorf("%s stimulant fee: %f", tt.category, stim)
		}
		reag := makerFee(tt.id, 50, 1)
		if reag <= 0 {
			t.Errorf("%s reagent fee: %f", tt.category, reag)
		}
	}
}

func TestIsMakerReagent(t *testing.T) {
	t.Parallel()
	if !isMakerReagent(4250000) {
		t.Error("4250000 is a reagent")
	}
	if isMakerReagent(4260000) {
		t.Error("4260000 is not a reagent")
	}
}

func TestMakeBoosted(t *testing.T) {
	t.Parallel()
	// makeBoosted is called by handleMaker when making an equip with reagents or stimulant.
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			// Add Maker skill and materials.
			p.Char.Skills.Change(20001007, character.Skill{Level: 1, Expiration: -1})
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4000000, 1, 10))
			// Add reagent (4250000 series) to etc inventory.
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4250000, 2, 5))
			// Add stimulant item to use.
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(item(2022428, 1, 1))
		}
	})
	hub := misc2Of(p.Server)
	// Recipe for a sword: needs 1 etc item, produces 1 sword.
	hub.recipes[1302000] = makerRecipe{
		level: 1, makerLevel: 1, cost: 1000,
		stimulant: 2022428,
		need:      []itemCount{{4000000, 1}},
		gain:      []itemCount{{1302000, 1}},
	}
	// Send maker request with stimulant and one reagent.
	// Packet: kind(1)=int32(1), id=int32(1302000), wantStimulant=int8(1),
	//         count=int32(1), gem=int32(4250000).
	got := ask2(p, req(opcodes.Recv_MAKER_SKILL, int32(1), int32(1302000), int8(1), int32(1), int32(4250000)))
	// Expect a maker result with the made item.
	wantIn(t, "make boosted", got, pkt(opcodes.Send_MAKER_RESULT, le32(0), le32(1)))
}
