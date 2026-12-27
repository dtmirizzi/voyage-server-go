package character

import (
	"math"
	"testing"
)

const (
	potion = 2000000
	stars  = 2070000
	sword  = 1302000
)

// slots returns the inventory as slot, id, quantity triples in list order, checking
// that each item knows its slot.
func slots(t *testing.T, inv *Inventory) [][3]int {
	t.Helper()
	var ret [][3]int
	for _, it := range inv.Items() {
		if inv.Item(it.Position) != it {
			t.Errorf("item %d thinks it is in slot %d", it.ItemID, it.Position)
		}
		ret = append(ret, [3]int{int(it.Position), int(it.ItemID), int(it.Quantity)})
	}
	return ret
}

func wantSlots(t *testing.T, inv *Inventory, want ...[3]int) {
	t.Helper()
	got := slots(t, inv)
	if len(got) != len(want) {
		t.Fatalf("slots %v, want %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("slots %v, want %v", got, want)
		}
	}
}

func TestInventoryAdd(t *testing.T) {
	inv := NewInventory(InventoryUse, 3)
	if inv.AddItem(nil) != -1 || inv.NumFreeSlot() != 3 {
		t.Error("nil item")
	}
	for i := int16(1); i <= 3; i++ {
		if slot := inv.AddItem(NewItem(potion, 0, i)); slot != i {
			t.Errorf("slot %d, want %d", slot, i)
		}
	}
	if inv.AddItem(NewItem(potion, 0, 1)) != -1 || !inv.IsFull(0) || inv.NumFreeSlot() != 0 {
		t.Error("full inventory took an item")
	}
	inv.RemoveSlot(2)
	if inv.IsFull(0) || !inv.IsFull(1) || !inv.IsFullAfterSomeItems(0, 1) || inv.NumFreeSlot() != 1 {
		t.Error("fullness")
	}
	inv.AddItem(NewItem(stars, 0, 9))
	wantSlots(t, inv, [3]int{1, potion, 1}, [3]int{3, potion, 3}, [3]int{2, stars, 9})

	// The database can hold slots past the limit, but no negative ones.
	inv.AddItemFromDB(NewItem(potion, 50, 5))
	inv.AddItemFromDB(NewItem(potion, -5, 5))
	if inv.Len() != 4 || inv.NextFreeSlot() != -1 {
		t.Errorf("slots %v", slots(t, inv))
	}
	worn := NewInventory(InventoryEquipped, 24)
	worn.AddItemFromDB(NewEquip(sword, -11, 7))
	if worn.Item(-11) == nil {
		t.Error("worn item dropped")
	}
}

func TestInventorySlotLimit(t *testing.T) {
	c := New()
	use := c.Inventory(InventoryUse)
	if use.SlotLimit() != 24 || c.Inventory(InventoryCash).SlotLimit() != 96 || c.Inventory(InventoryCanHold).SlotLimit() != 0 {
		t.Error("default limits")
	}
	if c.Inventory(9) != nil || len(c.Inventories()) != 8 || c.Inventories()[7].Type() != InventoryEquipped {
		t.Error("inventories")
	}
	if !c.GainSlots(InventoryUse, 8) || use.SlotLimit() != 32 {
		t.Errorf("limit %d, want 32", use.SlotLimit())
	}
	if !c.GainSlots(InventoryUse, 64) || c.GainSlots(InventoryUse, 1) || use.SlotLimit() != 96 {
		t.Errorf("limit %d, want 96", use.SlotLimit())
	}
	use.AddItemFromDB(NewItem(potion, 24, 1))
	use.AddItemFromDB(NewItem(potion, 25, 1))
	use.SetSlotLimit(24)
	wantSlots(t, use, [3]int{24, potion, 1})

	for typ, want := range map[InventoryType][2]bool{InventoryUndefined: {}, InventoryEquip: {true, true}, InventoryEtc: {true, false}, InventoryCash: {}, InventoryEquipped: {false, true}} {
		if inv := NewInventory(typ, 24); inv.IsExtendable() != want[0] || inv.IsEquip() != want[1] {
			t.Errorf("type %d: extendable %v equip %v", typ, inv.IsExtendable(), inv.IsEquip())
		}
	}
}

func TestInventoryMove(t *testing.T) {
	setup := func(typ InventoryType, a, b *Item) *Inventory {
		inv := NewInventory(typ, 24)
		inv.AddItemFromDB(a)
		if b != nil {
			inv.AddItemFromDB(b)
		}
		return inv
	}
	owned := NewItem(potion, 2, 5)
	owned.Owner = "x"
	tests := []struct {
		name string
		inv  *Inventory
		want [][3]int
	}{
		{"to a free slot", setup(InventoryUse, NewItem(potion, 1, 5), nil), [][3]int{{2, potion, 5}}},
		{"stack", setup(InventoryUse, NewItem(potion, 1, 5), NewItem(potion, 2, 6)), [][3]int{{2, potion, 11}}},
		{"stack with rest", setup(InventoryUse, NewItem(potion, 1, 50), NewItem(potion, 2, 60)), [][3]int{{1, potion, 10}, {2, potion, 100}}},
		{"other item", setup(InventoryUse, NewItem(potion, 1, 5), NewItem(2000001, 2, 6)), [][3]int{{1, 2000001, 6}, {2, potion, 5}}},
		{"other owner", setup(InventoryUse, NewItem(potion, 1, 3), owned), [][3]int{{1, potion, 5}, {2, potion, 3}}},
		{"rechargeable", setup(InventoryUse, NewItem(stars, 1, 3), NewItem(stars, 2, 4)), [][3]int{{1, stars, 4}, {2, stars, 3}}},
		{"cash", setup(InventoryCash, NewItem(5010000, 1, 3), NewItem(5010000, 2, 4)), [][3]int{{1, 5010000, 4}, {2, 5010000, 3}}},
		{"nothing there", setup(InventoryUse, NewItem(potion, 3, 3), nil), [][3]int{{3, potion, 3}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.inv.Move(1, 2, 100); err != nil {
				t.Fatal(err)
			}
			wantSlots(t, tt.inv, tt.want...)
		})
	}

	// Two of the same worn equip would stack, which Java throws on.
	worn := setup(InventoryEquipped, NewEquip(sword, 1, 7), NewEquip(sword, 2, 7))
	if worn.Move(1, 2, 100) == nil {
		t.Error("equips stacked")
	}
}

func TestInventoryRemove(t *testing.T) {
	inv := NewInventory(InventoryUse, 24)
	inv.AddItem(NewItem(potion, 0, 5))
	inv.AddItem(NewItem(stars, 0, 5))
	for _, r := range []struct {
		slot, n int16
		zero    bool
	}{{1, 2, false}, {2, 9, true}, {7, 1, false}} {
		if err := inv.RemoveItem(r.slot, r.n, r.zero); err != nil {
			t.Fatal(err)
		}
	}
	wantSlots(t, inv, [3]int{1, potion, 3}, [3]int{2, stars, 0})
	if err := inv.RemoveItem(1, 3, false); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, inv, [3]int{2, stars, 0})

	equips := NewInventory(InventoryEquip, 24)
	equips.AddItem(NewEquip(sword, 0, 7))
	if equips.RemoveItem(1, 2, false) == nil || equips.Item(1).Quantity != 1 {
		t.Error("removed two of one equip")
	}
	if err := equips.RemoveItem(1, 1, false); err != nil || equips.Len() != 0 {
		t.Error("equip not removed", err)
	}
}

func TestInventoryCounts(t *testing.T) {
	inv := NewInventory(InventoryUse, 24)
	inv.AddItemFromDB(NewItem(potion, 5, 10))
	inv.AddItemFromDB(NewItem(potion, 2, 4))
	inv.AddItemFromDB(NewItem(stars, 3, 500))
	inv.AddItemFromDB(NewItem(stars, 1, 500))
	inv.Item(2).Owner = "x"
	if inv.CountByID(potion) != 14 || inv.CountNotOwnedByID(potion) != 10 || inv.CountByID(1) != 0 {
		t.Error("counts")
	}
	if l := inv.ListByID(potion); len(l) != 2 || l[0].Position != 2 {
		t.Error("ListByID is not by slot")
	}
	if inv.FindByID(potion).Position != 5 || inv.FindByID(1) != nil {
		t.Error("FindByID is not the first added")
	}
	for _, tt := range []struct {
		id             int32
		required, want int
	}{{potion, 3, 0}, {potion, 4, 1}, {potion, 13, 1}, {potion, 14, 2}, {potion, 15, -1}, {stars, 1, 1}, {stars, 2, 2}, {stars, 3, -1}} {
		if got := inv.FreeSlotCountByID(tt.id, tt.required); got != tt.want {
			t.Errorf("FreeSlotCountByID(%d, %d) = %d, want %d", tt.id, tt.required, got, tt.want)
		}
	}
}

func TestFindByCashID(t *testing.T) {
	cash := NewInventory(InventoryCash, 96)
	pet, plain := NewItem(5000000, 1, 1), NewItem(5010000, 2, 1)
	pet.PetID = 42
	cash.AddItemFromDB(pet)
	cash.AddItemFromDB(plain)
	if cash.FindByCashID(42) != pet || cash.FindByCashID(plain.CashID()) != plain || cash.FindByCashID(1) != nil {
		t.Error("cash inventory")
	}
	id := plain.CashID()
	if id < 777000000 || plain.CashID() != id || NewItem(potion, 1, 1).CashID() == id {
		t.Error("cash ids")
	}

	equips := NewInventory(InventoryEquip, 24)
	ring, hat := NewEquip(1112001, 1, 0), NewEquip(1002000, 2, 7)
	ring.Equip.RingID = 7
	equips.AddItemFromDB(ring)
	equips.AddItemFromDB(hat)
	if equips.FindByCashID(7) != ring || equips.FindByCashID(hat.CashID()) != hat {
		t.Error("equip inventory")
	}
}

func TestCanHold(t *testing.T) {
	c := New()
	equips, proof := c.Inventory(InventoryEquip), c.Inventory(InventoryCanHold)
	equips.AddItem(NewEquip(sword, 0, 7))
	proof.CloneContents(equips)
	if it := proof.Item(1); it == nil || it == equips.Item(1) || it.Equip != nil || proof.SlotLimit() != 24 {
		t.Error("clone")
	}
	proof.FlushContents()
	if proof.Len() != 0 || equips.Len() != 1 || proof.AddItem(NewItem(potion, 0, 1)) != 1 {
		t.Error("flush")
	}
}

func TestItemCopy(t *testing.T) {
	it := NewItem(5000000, 3, 1)
	it.PetID, it.Flag, it.Owner, it.Expiration, it.GiftFrom, it.SN = 5, FlagLock, "o", 99, "g", 8
	got := it.Copy()
	want := *it
	want.GiftFrom, want.SN = "", 0 // Java forgets these
	if *got != want {
		t.Errorf("copy %+v, want %+v", *got, want)
	}

	eq := fullEquip()
	eq.Equip.Wearing = true
	cp := eq.Copy()
	wantEquip := *eq.Equip
	wantEquip.RingID, wantEquip.Wearing, wantEquip.Locked = -1, false, 0 // and these
	if *cp.Equip != wantEquip || cp.GiftFrom != eq.GiftFrom || cp.Flag != eq.Flag || cp.Expiration != eq.Expiration || cp.Position != eq.Position {
		t.Errorf("copy %+v %+v", *cp, *cp.Equip)
	}
	cp.Equip.Str++
	if eq.Equip.Str == cp.Equip.Str {
		t.Error("copy shares its stats")
	}

	m := NewModifyInventory(2, eq, 4)
	eq.Position = 9
	if m.Item.Position != cp.Position || m.OldPos != 4 {
		t.Error("ModifyInventory does not copy")
	}
}

func TestItemRules(t *testing.T) {
	pet := NewItem(5000000, 1, 1)
	pet.PetID = 1
	if NewEquip(sword, 1, 7).ItemType() != 1 || NewItem(potion, 1, 1).ItemType() != 2 || pet.ItemType() != 3 {
		t.Error("ItemType")
	}
	perma := NewItem(5000060, 1, 1)
	perma.SetExpiration(5)
	pet.SetExpiration(5)
	if perma.Expiration != math.MaxInt64 || pet.Expiration != 5 {
		t.Error("SetExpiration")
	}
	for id, want := range map[int32]InventoryType{sword: InventoryEquip, potion: InventoryUse, 3010000: InventorySetup, 4000000: InventoryEtc, 5000000: InventoryCash, 30000: InventoryUndefined, 9000000: InventoryUndefined} {
		if got := ItemInventoryType(id); got != want {
			t.Errorf("ItemInventoryType(%d) = %d", id, got)
		}
	}
	for typ, want := range map[InventoryType]int16{InventoryUndefined: 2, InventoryEquip: 4, InventoryCash: 64, InventoryEquipped: 0} {
		if got := typ.BitfieldEncoding(); got != want {
			t.Errorf("BitfieldEncoding of %d = %d", typ, got)
		}
	}
	for name, want := range map[string]InventoryType{"Install": InventorySetup, "Consume": InventoryUse, "Etc": InventoryEtc, "Cash": InventoryCash, "Pet": InventoryCash, "Eqp": InventoryUndefined} {
		if got := InventoryTypeByWZName(name); got != want {
			t.Errorf("InventoryTypeByWZName(%q) = %d", name, got)
		}
	}
	for f, want := range map[float32]int32{1.9: 1, -1.9: -1, 3e9: math.MaxInt32, -3e9: math.MinInt32, float32(math.NaN()): 0} {
		if got := (&Equip{ItemExp: f}).ItemExpInt(); got != want {
			t.Errorf("ItemExpInt of %v = %d", f, got)
		}
	}
}
