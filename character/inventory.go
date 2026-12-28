package character

import (
	"fmt"
	"math"
	"slices"
	"sync/atomic"
)

// InventoryType is an inventory tab. Port of client/inventory/InventoryType.java.
type InventoryType int8

// The inventory types.
const (
	InventoryUndefined InventoryType = 0
	InventoryEquip     InventoryType = 1
	InventoryUse       InventoryType = 2
	InventorySetup     InventoryType = 3
	InventoryEtc       InventoryType = 4
	InventoryCash      InventoryType = 5
	InventoryCanHold   InventoryType = 6 // scratch space for "would it fit" checks
	InventoryEquipped  InventoryType = -1
)

// inventoryTypes is in the declaration order of the Java enum, which is the order
// inventories are saved in.
var inventoryTypes = [...]InventoryType{
	InventoryUndefined, InventoryEquip, InventoryUse, InventorySetup,
	InventoryEtc, InventoryCash, InventoryCanHold, InventoryEquipped,
}

// InventoryTypeByID returns the type with an id, and whether there is one.
// Port of client/inventory/InventoryType.java getByType.
func InventoryTypeByID(id int8) (InventoryType, bool) {
	t := InventoryType(id)
	return t, slices.Contains(inventoryTypes[:], t)
}

// InventoryTypeByWZName returns the type a WZ item folder belongs to.
// Port of client/inventory/InventoryType.java getByWZName.
func InventoryTypeByWZName(name string) InventoryType {
	switch name {
	case "Install":
		return InventorySetup
	case "Consume":
		return InventoryUse
	case "Etc":
		return InventoryEtc
	case "Cash", "Pet":
		return InventoryCash
	default:
		return InventoryUndefined
	}
}

// BitfieldEncoding returns the type's bit in client masks. Java shifts by the low
// five bits of the type, so InventoryEquipped gives 0.
// Port of client/inventory/InventoryType.java getBitfieldEncoding.
func (t InventoryType) BitfieldEncoding() int16 {
	return int16(int32(2) << (uint32(int32(t)) & 31))
}

// Item flags. Port of constants/inventory/ItemConstants.java.
const (
	FlagLock             int16 = 0x01
	FlagSpikes           int16 = 0x02 // on equips
	FlagKarmaUse         int16 = 0x02 // on other items
	FlagCold             int16 = 0x04
	FlagUntradeable      int16 = 0x08
	FlagKarmaEquip       int16 = 0x10
	FlagSandbox          int16 = 0x40
	FlagPetCome          int16 = 0x80
	FlagAccountSharing   int16 = 0x100
	FlagMergeUntradeable int16 = 0x200
)

// ItemInventoryType returns the tab an item id belongs in.
// Port of constants/inventory/ItemConstants.java getInventoryType.
func ItemInventoryType(itemID int32) InventoryType {
	if t := int8(itemID / 1000000); t >= 1 && t <= 5 {
		return InventoryType(t)
	}
	return InventoryUndefined
}

// IsRechargeable reports whether an item is throwing stars or bullets, which never stack.
// Port of constants/inventory/ItemConstants.java isRechargeable.
func IsRechargeable(itemID int32) bool {
	return itemID/10000 == 207 || itemID/10000 == 233
}

// IsPet reports whether an item is a pet.
// Port of constants/inventory/ItemConstants.java isPet.
func IsPet(itemID int32) bool {
	return itemID/1000 == 5000
}

// IsPermanentItem reports whether an item is one of the pets that never expire.
// Port of constants/inventory/ItemConstants.java isPermanentItem and
// constants/id/ItemId.java getPermaPets.
func IsPermanentItem(itemID int32) bool {
	switch itemID {
	case 5000060, 5000100, 5000101, 5000102:
		return true
	}
	return false
}

// runningCashID is shared by every item. Port of client/inventory/Item.java runningCashId.
var runningCashID atomic.Int32

func init() { runningCashID.Store(777000000) }

// ResetRunningCashID sets the shared cash id counter back to its first value.
// A test that replays a recording of a freshly started server calls it so the
// cash ids it generates are the ones the recording holds. Port of
// client/inventory/Item.java runningCashId.
func ResetRunningCashID() { runningCashID.Store(777000000) }

// Item is a stack of items or, when Equip is set, one piece of equipment.
// Port of client/inventory/Item.java; Java's Equip subclass is the Equip field.
//
// The Java class also resolves the pet behind PetID; here the owner of the database
// connection does that, and must set PetID to -1 if the pet does not exist.
type Item struct {
	ItemID     int32
	Position   int16 // negative when worn
	Quantity   int16 // change it with SetQuantity
	Owner      string
	PetID      int32 // -1 for none
	Flag       int16
	Expiration int64 // Unix milliseconds, -1 for never; change it with SetExpiration
	GiftFrom   string
	SN         int32

	Equip *Equip // nil for items that are not equipment

	cashID int32
}

// Equip is the part of an item only equipment has.
// Port of the fields of client/inventory/Equip.java.
type Equip struct {
	UpgradeSlots int8
	Level        int8 // number of scrolls passed
	Str, Dex     int16
	Int, Luk     int16
	HP, MP       int16
	WAtk, MAtk   int16
	WDef, MDef   int16
	Acc, Avoid   int16
	Hands        int16
	Speed, Jump  int16
	Locked       int32 // read from the row, but always saved as 0, as in Java
	Vicious      int16 // hammers used
	ItemLevel    int8
	ItemExp      float32
	RingID       int32 // -1 for none
	Wearing      bool  // not stored
}

// NewItem returns a stack of items.
// Port of the constructor of client/inventory/Item.java.
func NewItem(itemID int32, position, quantity int16) *Item {
	return &Item{ItemID: itemID, Position: position, Quantity: quantity, PetID: -1, Expiration: -1}
}

// NewEquip returns a piece of equipment with no stats.
// Port of the constructor of client/inventory/Equip.java.
func NewEquip(itemID int32, position int16, slots int8) *Item {
	it := NewItem(itemID, position, 1)
	it.Equip = &Equip{UpgradeSlots: slots, ItemLevel: 1, RingID: -1}
	return it
}

// Copy returns a copy with the fields Java copies. That leaves out SN and the cash id,
// GiftFrom of stackable items, and PetID, RingID, Wearing and Locked of equipment.
// Port of copy in client/inventory/Item.java and client/inventory/Equip.java.
func (it *Item) Copy() *Item {
	ret := NewItem(it.ItemID, it.Position, it.Quantity)
	ret.Flag = it.Flag
	ret.Owner = it.Owner
	if it.Equip == nil {
		ret.PetID = it.PetID
		ret.Expiration = it.Expiration
		return ret
	}
	ret.SetExpiration(it.Expiration)
	ret.GiftFrom = it.GiftFrom
	e := *it.Equip
	e.RingID = -1
	e.Wearing = false
	e.Locked = 0
	ret.Equip = &e
	return ret
}

// InventoryType returns the tab the item belongs in.
// Port of client/inventory/Item.java getInventoryType.
func (it *Item) InventoryType() InventoryType {
	return ItemInventoryType(it.ItemID)
}

// ItemType returns the client's item kind: 1 equipment, 2 other, 3 pet.
// Port of getItemType in client/inventory/Item.java and client/inventory/Equip.java.
func (it *Item) ItemType() byte {
	switch {
	case it.Equip != nil:
		return 1
	case it.PetID > -1:
		return 3
	default:
		return 2
	}
}

// CashID returns the item's cash id, giving it one on the first call.
// Port of client/inventory/Item.java getCashId.
func (it *Item) CashID() int32 {
	if it.cashID == 0 {
		it.cashID = runningCashID.Add(1) - 1
	}
	return it.cashID
}

// SetQuantity sets the quantity. For equipment only 0 and 1 are allowed; Java throws
// on anything else.
// Port of setQuantity in client/inventory/Item.java and client/inventory/Equip.java.
func (it *Item) SetQuantity(quantity int16) error {
	if it.Equip != nil && (quantity < 0 || quantity > 1) {
		return fmt.Errorf("character: quantity %d on equip %d", quantity, it.ItemID)
	}
	it.Quantity = quantity
	return nil
}

// SetExpiration sets when the item expires. Permanent pets never do.
// Port of client/inventory/Item.java setExpiration.
func (it *Item) SetExpiration(expire int64) {
	if IsPermanentItem(it.ItemID) {
		expire = -1
		if IsPet(it.ItemID) {
			expire = math.MaxInt64
		}
	}
	it.Expiration = expire
}

// ItemExpInt returns ItemExp as Java casts it to int.
// Port of client/inventory/Equip.java getItemExp.
func (e *Equip) ItemExpInt() int32 {
	f := float64(e.ItemExp)
	switch {
	case math.IsNaN(f):
		return 0
	case f >= math.MaxInt32:
		return math.MaxInt32
	case f <= math.MinInt32:
		return math.MinInt32
	}
	return int32(f)
}

// orderedMap is a map that lists its entries in the order their keys were first put
// in, like Java's LinkedHashMap. The order shows in saved rows and in packets.
type orderedMap[K comparable, V any] struct {
	m    map[K]V
	keys []K
}

func (o *orderedMap[K, V]) get(k K) (V, bool) {
	v, ok := o.m[k]
	return v, ok
}

func (o *orderedMap[K, V]) put(k K, v V) {
	if o.m == nil {
		o.m = make(map[K]V)
	}
	if _, ok := o.m[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.m[k] = v
}

func (o *orderedMap[K, V]) remove(k K) {
	if _, ok := o.m[k]; ok {
		delete(o.m, k)
		o.keys = slices.DeleteFunc(o.keys, func(x K) bool { return x == k })
	}
}

func (o *orderedMap[K, V]) clear() {
	clear(o.m)
	o.keys = nil
}

func (o *orderedMap[K, V]) len() int { return len(o.keys) }

// Slot limits. Port of the Character constructor and canGainSlots in client/Character.java.
const (
	DefaultSlotLimit = 24
	CashSlotLimit    = 96
	MaxSlotLimit     = 96
)

// Inventory is one inventory tab. Slots count from 1; worn items have negative slots.
// Port of client/inventory/Inventory.java, without the checks that need game data and
// the coupon rate updates it starts when a coupon comes or goes.
//
// It is not safe for concurrent use, unlike the Java class.
type Inventory struct {
	typ       InventoryType
	slotLimit int8
	items     orderedMap[int16, *Item]
}

// NewInventory returns an empty inventory.
func NewInventory(t InventoryType, slotLimit int8) *Inventory {
	return &Inventory{typ: t, slotLimit: slotLimit}
}

// Type returns the inventory's type.
func (inv *Inventory) Type() InventoryType { return inv.typ }

// SlotLimit returns the number of slots.
func (inv *Inventory) SlotLimit() int8 { return inv.slotLimit }

// Len returns the number of items.
func (inv *Inventory) Len() int { return inv.items.len() }

// IsExtendable reports whether the inventory can gain slots.
// Port of client/inventory/Inventory.java isExtendableInventory.
func (inv *Inventory) IsExtendable() bool {
	return inv.typ != InventoryUndefined && inv.typ != InventoryEquipped && inv.typ != InventoryCash
}

// IsEquip reports whether the inventory holds equipment.
// Port of client/inventory/Inventory.java isEquipInventory.
func (inv *Inventory) IsEquip() bool {
	return inv.typ == InventoryEquip || inv.typ == InventoryEquipped
}

// SetSlotLimit changes the number of slots. Lowering it drops the items past the end.
// Port of client/inventory/Inventory.java setSlotLimit.
func (inv *Inventory) SetSlotLimit(limit int) {
	if limit < int(inv.slotLimit) {
		for _, it := range inv.Items() {
			if int(it.Position) > limit {
				inv.RemoveSlot(it.Position)
			}
		}
	}
	inv.slotLimit = int8(limit)
}

// Items returns the items in the order their slots were filled.
// Port of client/inventory/Inventory.java list.
func (inv *Inventory) Items() []*Item {
	ret := make([]*Item, 0, inv.items.len())
	for _, slot := range inv.items.keys {
		ret = append(ret, inv.items.m[slot])
	}
	return ret
}

// Item returns the item in a slot, or nil.
// Port of client/inventory/Inventory.java getItem.
func (inv *Inventory) Item(slot int16) *Item {
	it, _ := inv.items.get(slot)
	return it
}

// FindByID returns the first item with an id, or nil.
// Port of client/inventory/Inventory.java findById.
func (inv *Inventory) FindByID(itemID int32) *Item {
	for _, it := range inv.Items() {
		if it.ItemID == itemID {
			return it
		}
	}
	return nil
}

// FindByCashID returns the item whose pet id, ring id or cash id is cashID, or nil.
// The search gives a cash id to each item it compares by cash id. As in Java, the ring
// of an equip also stands in for the items after it that are not equips.
// Port of client/inventory/Inventory.java findByCashId.
func (inv *Inventory) FindByCashID(cashID int32) *Item {
	ringID := int32(-1)
	for _, it := range inv.Items() {
		if it.InventoryType() == InventoryEquip {
			ringID = -1
			if it.Equip != nil {
				ringID = it.Equip.RingID
			}
		}
		var id int32
		switch {
		case it.PetID > -1:
			id = it.PetID
		case ringID > -1:
			id = ringID
		default:
			id = it.CashID()
		}
		if id == cashID {
			return it
		}
	}
	return nil
}

// CountByID returns the total quantity of an item.
// Port of client/inventory/Inventory.java countById.
func (inv *Inventory) CountByID(itemID int32) int {
	n := 0
	for _, it := range inv.Items() {
		if it.ItemID == itemID {
			n += int(it.Quantity)
		}
	}
	return n
}

// CountNotOwnedByID is CountByID for items without an owner tag.
// Port of client/inventory/Inventory.java countNotOwnedById.
func (inv *Inventory) CountNotOwnedByID(itemID int32) int {
	n := 0
	for _, it := range inv.Items() {
		if it.ItemID == itemID && it.Owner == "" {
			n += int(it.Quantity)
		}
	}
	return n
}

// ListByID returns the items with an id, ordered by slot.
// Port of client/inventory/Inventory.java listById.
func (inv *Inventory) ListByID(itemID int32) []*Item {
	var ret []*Item
	for _, it := range inv.Items() {
		if it.ItemID == itemID {
			ret = append(ret, it)
		}
	}
	slices.SortStableFunc(ret, func(a, b *Item) int { return int(a.Position) - int(b.Position) })
	return ret
}

// FreeSlotCountByID returns how many slots taking required of an item would empty,
// or -1 if there are not that many. Rechargeable items count one per slot.
// Port of client/inventory/Inventory.java freeSlotCountById.
func (inv *Inventory) FreeSlotCountByID(itemID int32, required int) int {
	open := 0
	for _, it := range inv.ListByID(itemID) {
		if IsRechargeable(itemID) {
			required--
		} else {
			required -= int(it.Quantity)
		}
		if required < 0 {
			return open
		}
		open++
		if required == 0 {
			return open
		}
	}
	return -1
}

// AddItem puts an item in the first free slot and returns the slot, or -1 if the
// inventory is full. Port of client/inventory/Inventory.java addItem.
func (inv *Inventory) AddItem(it *Item) int16 {
	if it == nil {
		return -1
	}
	slot := inv.NextFreeSlot()
	if slot < 0 {
		return -1
	}
	inv.items.put(slot, it)
	it.Position = slot
	return slot
}

// AddItemFromDB puts an item in the slot it was saved in, whatever the slot limit.
// Items with a negative slot are dropped unless the inventory is InventoryEquipped.
// Port of client/inventory/Inventory.java addItemFromDB.
func (inv *Inventory) AddItemFromDB(it *Item) {
	if it.Position < 0 && inv.typ != InventoryEquipped {
		return
	}
	inv.items.put(it.Position, it)
}

// Move moves the item in slot src to slot dst, swapping or stacking as needed.
// slotMax is the most the item stacks to. The error is Item.SetQuantity's.
// Port of client/inventory/Inventory.java move.
func (inv *Inventory) Move(src, dst, slotMax int16) error {
	source, target := inv.Item(src), inv.Item(dst)
	if source == nil {
		return nil
	}
	if target == nil {
		source.Position = dst
		inv.items.put(dst, source)
		inv.items.remove(src)
		return nil
	}
	stacks := target.ItemID == source.ItemID && !IsRechargeable(source.ItemID) && source.Owner == target.Owner &&
		inv.typ != InventoryEquip && inv.typ != InventoryCash
	if !stacks {
		inv.swap(target, source)
		return nil
	}
	total := int(source.Quantity) + int(target.Quantity)
	if total > int(slotMax) {
		if err := source.SetQuantity(int16(total - int(slotMax))); err != nil {
			return err
		}
		return target.SetQuantity(slotMax)
	}
	if err := target.SetQuantity(int16(total)); err != nil {
		return err
	}
	inv.items.remove(src)
	return nil
}

// swap is a port of client/inventory/Inventory.java swap.
func (inv *Inventory) swap(a, b *Item) {
	inv.items.remove(a.Position)
	inv.items.remove(b.Position)
	a.Position, b.Position = b.Position, a.Position
	inv.items.put(a.Position, a)
	inv.items.put(b.Position, b)
}

// RemoveItem takes quantity from the item in a slot, and empties the slot at zero
// unless allowZero is set. The error is Item.SetQuantity's.
// Port of client/inventory/Inventory.java removeItem.
func (inv *Inventory) RemoveItem(slot, quantity int16, allowZero bool) error {
	it := inv.Item(slot)
	if it == nil {
		return nil
	}
	if err := it.SetQuantity(it.Quantity - quantity); err != nil {
		return err
	}
	if it.Quantity < 0 {
		it.Quantity = 0
	}
	if it.Quantity == 0 && !allowZero {
		inv.RemoveSlot(slot)
	}
	return nil
}

// RemoveSlot empties a slot. Port of client/inventory/Inventory.java removeSlot.
func (inv *Inventory) RemoveSlot(slot int16) {
	inv.items.remove(slot)
}

// IsFull reports whether margin more items would fill the inventory.
// Port of client/inventory/Inventory.java isFull.
func (inv *Inventory) IsFull(margin int) bool {
	return inv.items.len()+margin >= int(inv.slotLimit)
}

// IsFullAfterSomeItems is IsFull with used slots already spoken for.
// Port of client/inventory/Inventory.java isFullAfterSomeItems.
func (inv *Inventory) IsFullAfterSomeItems(margin, used int) bool {
	return inv.items.len()+margin >= int(inv.slotLimit)-used
}

// NextFreeSlot returns the first free slot, or -1.
// Port of client/inventory/Inventory.java getNextFreeSlot.
func (inv *Inventory) NextFreeSlot() int16 {
	if inv.IsFull(0) {
		return -1
	}
	for i := int16(1); i <= int16(inv.slotLimit); i++ {
		if _, ok := inv.items.get(i); !ok {
			return i
		}
	}
	return -1
}

// NumFreeSlot returns the number of free slots.
// Port of client/inventory/Inventory.java getNumFreeSlot.
func (inv *Inventory) NumFreeSlot() int16 {
	if inv.IsFull(0) {
		return 0
	}
	var free int16
	for i := int16(1); i <= int16(inv.slotLimit); i++ {
		if _, ok := inv.items.get(i); !ok {
			free++
		}
	}
	return free
}

// CloneContents replaces the contents with plain copies of another inventory's items
// (id, slot and quantity only). It is for InventoryCanHold.
// Port of client/inventory/InventoryProof.java cloneContents.
func (inv *Inventory) CloneContents(src *Inventory) {
	items := src.Items()
	inv.items.clear()
	inv.slotLimit = src.slotLimit
	for _, it := range items {
		inv.items.put(it.Position, NewItem(it.ItemID, it.Position, it.Quantity))
	}
}

// FlushContents removes every item.
// Port of client/inventory/InventoryProof.java flushContents.
func (inv *Inventory) FlushContents() {
	inv.items.clear()
}

// ModifyInventory is one change of the client's inventory packet.
// Port of client/inventory/ModifyInventory.java.
type ModifyInventory struct {
	Mode   int32
	Item   *Item // a copy, so later changes do not show
	OldPos int16
}

// NewModifyInventory returns a change of item, copying it. oldPos is 0 for changes
// that do not move the item.
func NewModifyInventory(mode int32, item *Item, oldPos int16) ModifyInventory {
	return ModifyInventory{Mode: mode, Item: item.Copy(), OldPos: oldPos}
}
