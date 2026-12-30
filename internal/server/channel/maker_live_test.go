package channel

import (
	"slices"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

const makerItems = `{
	"4000000": {"info": {"price": 1}},
	"4250000": {"info": {}},
	"4250200": {"info": {}},
	"4130000": {"info": {}},
	"4260000": {"info": {}},
	"1302000": {"info": {"tuc": 7, "incPAD": 17, "incSTR": 3, "incPDD": 4}},
	"1002000": {"info": {"tuc": 7}}
}`

// crafting has Evan with the Maker skill, 10000 mesos and materials, and the recipes of
// recipes. No database is needed for those.
func crafting(t *testing.T, recipes map[int32]makerRecipe) *duo {
	t.Helper()
	d := newDuo(t, miscGame(t, "testdata", makerItems), newMobMap(1), func(p *Player) {
		if p.Char.ID != 200 {
			return
		}
		for _, kind := range []character.InventoryType{character.InventoryEquip, character.InventoryUse, character.InventoryEtc} {
			inv := p.Char.Inventory(kind)
			for _, it := range inv.Items() {
				inv.RemoveSlot(it.Position)
			}
		}
		p.Char.Level, p.Char.Meso = 100, 1_000_000
		p.Char.Skills.Change(20001007, character.Skill{Level: 2, Expiration: -1})
		etc := p.Char.Inventory(character.InventoryEtc)
		for i, id := range []int32{4000000, 4250000, 4250200, 4130000} {
			etc.AddItemFromDB(item(id, int16(i+1), 20))
		}
	})
	hub := misc2Of(d.Server)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for id, r := range recipes {
		hub.recipes[id] = r
	}
	return d
}

func owned(t *testing.T, d *duo, id int32) int {
	t.Helper()
	return read(t, d.testServer, 200, func(p *Player) int {
		return p.Char.Inventory(character.ItemInventoryType(id)).CountByID(id)
	})
}

func mesos(t *testing.T, d *duo) int32 {
	t.Helper()
	return read(t, d.testServer, 200, func(p *Player) int32 { return p.Char.Meso })
}

func TestMakerMakesAndRefuses(t *testing.T) {
	t.Parallel()
	d := crafting(t, map[int32]makerRecipe{
		4260000: {level: 1, makerLevel: 1, cost: 1000, need: []itemCount{{4000000, 5}}, gain: []itemCount{{4260000, 2}}},
		4260001: {level: 1, makerLevel: 1, need: []itemCount{{4000000, 50}}, gain: []itemCount{{4260001, 1}}},
		4260002: {level: 1, makerLevel: 1, cost: 2_000_000, gain: []itemCount{{4260002, 1}}},
		4260003: {level: 200, makerLevel: 1, gain: []itemCount{{4260003, 1}}},
		4260004: {level: 1, makerLevel: 3, gain: []itemCount{{4260004, 1}}},
	})
	make_ := func(id int32) []string { return sends(d.evan, req(opcodes.Recv_MAKER_SKILL, int32(1), id)) }
	refused := wire(makerReply(0, 0, 0, 0))
	for id, why := range map[int32]string{
		4260009: "The requested item could not be crafted on this operation.",
		4260001: "You don't have all required items in your inventory to make .",
		4260002: "You don't have enough mesos (2,000,000) to complete this operation.",
		4260003: "You don't have enough level to complete this operation.",
		4260004: "You don't have enough Maker level to complete this operation.",
	} {
		if got := make_(id); !slices.Equal(got, []string{popupText(why), refused}) {
			t.Errorf("recipe %d: %v", id, got)
		}
	}
	got := make_(4260000)
	if owned(t, d, 4260000) != 2 || owned(t, d, 4000000) != 15 || mesos(t, d) != 999_000 {
		t.Errorf("made %d, left %d and %d mesos: %v", owned(t, d, 4260000), owned(t, d, 4000000), mesos(t, d), got)
	}
}

func TestMakerFullInventory(t *testing.T) {
	t.Parallel()
	d := crafting(t, map[int32]makerRecipe{
		1302000: {level: 1, makerLevel: 1, gain: []itemCount{{1302000, 1}}},
	})
	d.change(t, 200, func(p *Player) {
		equip := p.Char.Inventory(character.InventoryEquip)
		for i := range equip.SlotLimit() {
			equip.AddItemFromDB(character.NewEquip(1002000, int16(i)+1, 7))
		}
	})
	got := sends(d.evan, req(opcodes.Recv_MAKER_SKILL, int32(1), int32(1302000), int8(0), int32(0)))
	want := []string{popupText("Your inventory is full."), wire(makerReply(0, 0, 0, 0))}
	if !slices.Equal(got, want) || owned(t, d, 1302000) != 0 {
		t.Errorf("made into a full inventory: %v", got)
	}
}

func TestMakerDisassembly(t *testing.T) {
	t.Parallel()
	d := crafting(t, map[int32]makerRecipe{
		1302000: {level: 1, makerLevel: 1, cost: 100_000, need: []itemCount{{4000000, 5}, {4260000, 9}}},
		1002000: {level: 1, makerLevel: 1, need: []itemCount{{4000000, 5}}},
	})
	d.change(t, 200, func(p *Player) {
		equip := p.Char.Inventory(character.InventoryEquip)
		equip.AddItemFromDB(character.NewEquip(1302000, 1, 7))
		equip.AddItemFromDB(character.NewEquip(1002000, 2, 7))
	})
	apart := func(id int32, slot int32) []string {
		return sends(d.evan, req(opcodes.Recv_MAKER_SKILL, int32(makerDisassemble), id, int32(1), slot))
	}
	refused := wire(makerReply(0, 0, 0, 0))
	want := []string{popupText("An unknown error occurred when trying to apply that item for disassembly."), refused}
	if got := apart(1302000, 2); !slices.Equal(got, want) {
		t.Errorf("the wrong slot: %v", got)
	}
	want = []string{popupText(" is unavailable for Monster Crystal disassembly."), refused}
	if got := apart(1002000, 2); !slices.Equal(got, want) {
		t.Errorf("nothing to get back: %v", got)
	}
	apart(1302000, 1)
	// half of the crystals come back. It costs nothing: MakerItemCreateEntry.getCost is 0
	// for an entry that was not trimmed.
	if owned(t, d, 1302000) != 0 || owned(t, d, 4260000) != 4 || mesos(t, d) != 1_000_000 {
		t.Errorf("after: %d swords, %d crystals, %d mesos", owned(t, d, 1302000), owned(t, d, 4260000), mesos(t, d))
	}
}

func TestMakerStimulantAndGems(t *testing.T) {
	t.Parallel()
	recipe := func(id int32) makerRecipe {
		return makerRecipe{level: 1, makerLevel: 1, cost: 1000, stimulant: 4130000,
			need: []itemCount{{4000000, 1}}, gain: []itemCount{{id, 1}}}
	}
	d := crafting(t, map[int32]makerRecipe{1302000: recipe(1302000), 1002000: recipe(1002000)})
	got := sends(d.evan, req(opcodes.Recv_MAKER_SKILL, int32(1), int32(1002000), int8(0), int32(1), int32(4250000)))
	want := []string{popupText("You can only use WATK and MATK Strengthening Gems on weapon items."), wire(makerReply(0, 0, 0, 0))}
	if !slices.Equal(got, want) || owned(t, d, 4250000) != 20 {
		t.Fatalf("an attack gem in a hat: %v", got)
	}
	// Making with a stimulant fails one time in ten; everything is used up either way.
	const tries = 12
	for range tries {
		sends(d.evan, req(opcodes.Recv_MAKER_SKILL, int32(1), int32(1302000), int8(1), int32(1), int32(4250000)))
	}
	made := owned(t, d, 1302000)
	if made == 0 || owned(t, d, 4130000) != 20-tries || owned(t, d, 4250000) != 20-tries || owned(t, d, 4000000) != 20-tries {
		t.Errorf("made %d; %d stimulants, %d gems, %d materials left", made,
			owned(t, d, 4130000), owned(t, d, 4250000), owned(t, d, 4000000))
	}
	// the sword is at least as good as a plain one
	worst := read(t, d.testServer, 200, func(p *Player) (worst character.Equip) {
		worst = character.Equip{WAtk: 999, Str: 999}
		for _, it := range p.Char.Inventory(character.InventoryEquip).ListByID(1302000) {
			worst.WAtk, worst.Str = min(worst.WAtk, it.Equip.WAtk), min(worst.Str, it.Equip.Str)
		}
		return worst
	})
	if worst.WAtk < 17 || worst.Str < 3 {
		t.Errorf("worse than plain: %d attack, %d strength", worst.WAtk, worst.Str)
	}
	// the fees of the stimulant and the gem are on top, in thousands
	spent := 1_000_000 - mesos(t, d)
	if fee := int32((1000+makerFee(1302000, 0, 0)+makerFee(1302000, 0, 1))/1000) * 1000; spent != tries*fee {
		t.Errorf("spent %d, want %d each", spent, fee)
	}
}

// MakerItemFactory.java trimCost: the price of making is in whole thousands. MakerProcessor.java
// marks quest 6033 when a crystal 4260003 comes of leftovers, not of a recipe.
func TestMakerPriceInThousands(t *testing.T) {
	t.Parallel()
	d := crafting(t, map[int32]makerRecipe{
		4260000: {level: 1, makerLevel: 1, cost: 1999, need: []itemCount{{4000000, 1}}, gain: []itemCount{{4260000, 1}}},
	})
	sends(d.evan, req(opcodes.Recv_MAKER_SKILL, int32(1), int32(4260000)))
	if owned(t, d, 4260000) != 1 || mesos(t, d) != 999_000 {
		t.Errorf("made %d with %d mesos left", owned(t, d, 4260000), mesos(t, d))
	}
}
