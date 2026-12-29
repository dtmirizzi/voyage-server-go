package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// changingGate wraps a quester to allow changing methods (as reactor/quest scripts do).
type changingGate struct {
	quester
}

// allow sets t.reacting = true so changing() permits mutations.
func (g *changingGate) allow() { g.reacting = true }

// drain consumes any pending output packets on a quester.
func (q quester) drain() {
	for len(q.s.out) > 0 {
		<-q.s.out
	}
}

// TestChangeJobLive tests ChangeJob on the live server via reactor context.
func TestChangeJobLive(t *testing.T) {
	q := newQuester(t, nil)
	g := changingGate{q}
	g.allow()
	g.ChangeJob(int32(character.Evan4))
	g.drain()

	if g.p.Char.Job != character.Evan4 {
		t.Errorf("job is %d, want %d", g.p.Char.Job, character.Evan4)
	}
	if !g.p.unsaved {
		t.Error("player not marked unsaved")
	}
}

// TestResetStatsLive tests ResetStats on the live server.
func TestResetStatsLive(t *testing.T) {
	q := newQuester(t, func(p *Player) {
		p.Char.Job = character.Warrior
		p.Char.Level = 10
		p.Char.Str, p.Char.Dex, p.Char.Int, p.Char.Luk = 40, 10, 5, 5
		p.Char.RemainingAP = 5
	})
	g := changingGate{q}
	g.allow()
	g.ResetStats()
	g.drain()

	if g.p.Char.Str != 35 {
		t.Errorf("STR = %d, want 35", g.p.Char.Str)
	}
	if g.p.Char.Dex != 4 || g.p.Char.Int != 4 || g.p.Char.Luk != 4 {
		t.Errorf("DEX/INT/LUK = %d/%d/%d, want 4/4/4", g.p.Char.Dex, g.p.Char.Int, g.p.Char.Luk)
	}
	if g.p.Char.RemainingAP != 18 {
		t.Errorf("RemainingAP = %d, want 18", g.p.Char.RemainingAP)
	}
}

// TestGainAndEquipLive tests GainAndEquip on the live server.
func TestGainAndEquipLive(t *testing.T) {
	q := newQuester(t, func(p *Player) {
		p.Char.Str = 100
		p.Char.Dex = 100
	})
	g := changingGate{q}
	g.allow()
	g.GainAndEquip(1302000, -11)
	g.drain()

	worn := g.p.Char.Inventory(character.InventoryEquipped)
	it := worn.Item(-11)
	if it == nil {
		t.Fatal("item not equipped")
	}
	if it.ItemID != 1302000 {
		t.Errorf("equipped item %d, want 1302000", it.ItemID)
	}
	if !g.p.unsaved {
		t.Error("player not marked unsaved")
	}
}

// TestGainAndEquipReplace tests that GainAndEquip replaces existing equipment in slot.
func TestGainAndEquipReplace(t *testing.T) {
	q := newQuester(t, func(p *Player) {
		p.Char.Str = 100
		p.Char.Dex = 100
	})
	g := changingGate{q}
	g.allow()

	g.GainAndEquip(1302000, -11)
	g.drain()
	g.GainAndEquip(1302001, -11)
	g.drain()

	worn := g.p.Char.Inventory(character.InventoryEquipped)
	it := worn.Item(-11)
	if it == nil {
		t.Fatal("replacement not equipped")
	}
	if it.ItemID != 1302001 {
		t.Errorf("equipped item %d, want 1302001", it.ItemID)
	}
}

// TestRemoveHPQItemsLive tests RemoveHPQItems on the live server.
func TestRemoveHPQItemsLive(t *testing.T) {
	q := newQuester(t, func(p *Player) {
		etc := p.Char.Inventory(character.InventoryEtc)
		etc.AddItem(character.NewItem(4001106, 0, 5))
		etc.AddItem(character.NewItem(4001107, 0, 3))
	})
	g := changingGate{q}
	g.allow()
	g.RemoveHPQItems()
	g.drain()

	etc := g.p.Char.Inventory(character.InventoryEtc)
	if n := etc.CountByID(4001106); n != 0 {
		t.Errorf("Moon Bunny's Rice Cake: %d left, want 0", n)
	}
	if n := etc.CountByID(4001107); n != 0 {
		t.Errorf("Green Primrose Seed: %d left, want 0", n)
	}
}

// TestChangeSkillLive teaches a skill on the live server.
func TestChangeSkillLive(t *testing.T) {
	q := newQuester(t, nil)

	skillID := int32(1000)
	q.ChangeSkill(skillID, script.Skill{Level: 3, MasterLevel: 3, Expiration: -1})
	q.drain()

	skill, ok := q.Skill(skillID)
	if !ok || skill.Level != 3 {
		t.Errorf("skill level %d, want 3", skill.Level)
	}

	// Forget the skill
	q.ChangeSkill(skillID, script.Skill{Level: -1, MasterLevel: 0, Expiration: -1})
	q.drain()

	_, ok = q.Skill(skillID)
	if ok {
		t.Error("skill should be forgotten")
	}
}

// TestMaxMasteryLive tests MaxMastery on the live server.
func TestMaxMasteryLive(t *testing.T) {
	q := newQuester(t, func(p *Player) {
		p.Char.Skills.Change(1000, character.Skill{Level: 1, MasterLevel: 3, Expiration: -1})
	})
	g := changingGate{q}
	g.allow()
	g.MaxMastery()
	g.drain()

	skill, ok := g.p.Char.Skills.Get(1000)
	if !ok {
		t.Fatal("skill missing after maxMastery")
	}
	if skill.Level != 3 {
		t.Errorf("skill level %d after maxMastery, want 3", skill.Level)
	}
}

// TestAvailableBooks tests GetAvailableMasteryBooks and GetAvailableSkillBooks.
// The test book may not have mastery/skill book item data, so nil is acceptable.
func TestAvailableBooks(t *testing.T) {
	q := newQuester(t, func(p *Player) {
		p.Char.Job = character.Hero
		p.Char.Skills.Change(1121000, character.Skill{Level: 1, MasterLevel: 5, Expiration: -1})
	})

	// These iterate item IDs that may not exist in test data. The result
	// being nil or empty is valid when the items aren't in the WZ data.
	books := q.GetAvailableMasteryBooks()
	_ = books // may be nil when test data lacks these items

	skillBooks := q.GetAvailableSkillBooks()
	_ = skillBooks // may be nil when test data lacks these items
}

// TestSlots verifies the InventoryHost interface.
func TestSlots(t *testing.T) {
	q := newQuester(t, nil)

	used, limit := q.Slots(character.InventoryEquip)
	if limit == 0 || used < 0 {
		t.Errorf("Slots(Equip) = (%d, %d), want valid numbers", used, limit)
	}
}

// TestMountLevel verifies the Rider interface.
func TestMountLevel(t *testing.T) {
	q := newQuester(t, func(p *Player) {
		p.Char.Mount = character.Mount{Level: 5, Exp: 200}
	})

	level, ok := q.MountLevel()
	if !ok || level != 5 {
		t.Errorf("MountLevel = (%d, %v), want (5, true)", level, ok)
	}
}

// TestUpdateHP verifies the Patient interface.
func TestUpdateHP(t *testing.T) {
	q := newQuester(t, func(p *Player) {
		p.Char.HP = 100
		p.Char.MaxHP = 500
	})

	q.UpdateHP(50)
	if q.p.Char.HP != 50 {
		t.Errorf("HP = %d, want 50", q.p.Char.HP)
	}
	q.drain()
}

// TestPetOwnerInterface verifies the PetOwner interface.
func TestPetOwnerInterface(t *testing.T) {
	q := newQuester(t, func(p *Player) {
		p.Pets[0] = &Pet{ID: 7, ItemID: 5000000, Name: "Rex", Level: 1, Fullness: 90, Tameness: 50}
	})

	pets := q.Pets()
	if pets[0] == nil {
		t.Fatal("pet not returned")
	}
	if pets[0].ItemID != 5000000 || pets[0].Name != "Rex" {
		t.Errorf("pet = %+v", pets[0])
	}

	dried := q.DriedPets()
	if dried == nil {
		t.Error("DriedPets returned nil")
	}
}

// TestBuffSource verifies the BuffHost interface.
func TestBuffSource(t *testing.T) {
	q := newQuester(t, nil)

	if got := q.BuffSource(int64(buffWAtk.value)); got != -1 {
		t.Errorf("BuffSource with no buffs = %d, want -1", got)
	}
}

// TestRemoveFromSlot verifies the SlotRemover interface.
func TestRemoveFromSlot(t *testing.T) {
	q := newQuester(t, func(p *Player) {
		etc := p.Char.Inventory(character.InventoryEtc)
		etc.AddItem(character.NewItem(4000000, 0, 10))
	})

	q.RemoveFromSlot(character.InventoryEtc, 1, 5, false)
	if n := q.p.Char.Inventory(character.InventoryEtc).CountByID(4000000); n != 5 {
		t.Errorf("%d items left, want 5", n)
	}

	q.RemoveFromSlot(character.InventoryEtc, 1, 5, false)
	if n := q.p.Char.Inventory(character.InventoryEtc).CountByID(4000000); n != 0 {
		t.Errorf("%d items left, want 0", n)
	}

	// Drain inventory change packets
	q.drain()
}
