package channel

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"time"
	"unicode/utf16"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Moving, using and scrolling items. What lies on the ground is in drops.go, shops are in
// shop.go and items of the cash shop in cashitem.go.
//
// The client waits for an answer to all of these, so every refusal has one.
//
// Not ported, as there is none of it yet: trades and minigames, which forbid dropping; new
// year cards, whose records go with the item; and equipment that does something while it is
// worn, like the Pendant of the Spirit.

const (
	itemMoveCooldown = 300 * time.Millisecond
	petFoodCooldown  = 500 * time.Millisecond

	// Port of constants/id/ItemId.java.
	itemSpikesScroll    = 2040727
	itemColdScroll      = 2041058
	itemWhiteScroll     = 2340000
	itemVegas10         = 5610000
	itemVegas60         = 5610001
	itemHappyBirthday   = 2022153
	itemAllCure         = 2050004
	itemEyedrop         = 2050001
	itemTonic           = 2050002
	itemHolyWater       = 2050003
	itemFirstTownScroll = 2030000

	slotTop, slotPants, slotShield, slotWeapon = -5, -6, -10, -11
)

func (s *session) enableActions() { s.send(chat.EnableActions()) }

// tell shows the player a message. Port of client/Character.java dropMessage.
func (s *session) tell(kind chat.NoticeType, text string) { s.send(chat.ServerNotice(kind, text)) }

// showFull says that the inventory is full.
func (s *session) showFull() {
	s.send(s.srv.inventoryChange(s.player, true, nil))
	s.send(inventoryStatus(0xFF))
}

// inventoryStatus is the port of tools/PacketCreator.java getShowInventoryStatus: 0xFF for a
// full inventory, 0xFE for an item that can't be picked up.
func inventoryStatus(mode int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO)
	w.WriteByteInt(0)
	w.WriteByteInt(mode)
	return w
}

// toMap sends to everyone on the player's map, the player too.
func (s *session) toMap(w *packet.Writer) {
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.onMap(s.player, func(o *member, _ *view) { o.send(w) })
}

// tab returns the inventory with the number that the client uses, or nil.
func (s *session) tab(kind int8) *character.Inventory {
	if kind < int8(character.InventoryEquip) || kind > int8(character.InventoryCash) {
		return nil
	}
	return s.player.Char.Inventory(character.InventoryType(kind))
}

// change is a change of an item as it is now, even if it is changed again before the client
// is told.
func change(mode int32, it *character.Item, from int16) character.ModifyInventory {
	now := *it // not Copy, which leaves out rings and cash ids
	if it.Equip != nil {
		e := *it.Equip
		now.Equip = &e
	}
	return character.ModifyInventory{Mode: mode, Item: &now, OldPos: from}
}

func (s *session) sendChanges(all ...character.ModifyInventory) {
	s.player.unsaved = true
	s.send(s.srv.inventoryChanges(s.player, true, all...))
}

// refresh has the client draw an item anew. Port of client/Character.java forceUpdateItem.
func (s *session) refresh(it *character.Item) {
	s.sendChanges(change(inventoryRemove, it, 0), change(inventoryAdd, it, 0))
}

// take takes some of an item away, all of it with its slot. enable lets the client go on.
// Port of client/inventory/manipulator/InventoryManipulator.java removeFromSlot, without
// consume.
func (s *session) take(inv *character.Inventory, it *character.Item, quantity int16, enable bool) {
	s.putAwayPet(it)
	if err := inv.RemoveItem(it.Position, quantity, false); err != nil {
		s.log.Error("could not take an item", "item", it.ItemID, "err", err)
		return
	}
	mode := int32(inventoryQuantity)
	if it.Quantity == 0 {
		mode = inventoryRemove
	}
	s.player.unsaved = true
	s.send(s.srv.inventoryChange(s.player, enable, &character.ModifyInventory{Mode: mode, Item: it}))
	s.hitNumbersGone(it.ItemID)
}

// takeByID takes one of an item, wherever it is. Port of
// client/inventory/manipulator/InventoryManipulator.java removeById.
func (s *session) takeByID(kind character.InventoryType, itemID, quantity int32, enable bool) {
	inv := s.player.Char.Inventory(kind)
	for _, it := range inv.ListByID(itemID) {
		n := min(quantity, int32(it.Quantity))
		if quantity -= n; n > 0 {
			s.take(inv, it, int16(n), enable)
		}
	}
}

// give adds an item as quests do. Port of
// client/inventory/manipulator/InventoryManipulator.java addById.
func (s *session) give(itemID int32, quantity int16) bool {
	return s.npcTalk().addByID(s.srv.book(), itemID, quantity, -1)
}

// hasSpace is the port of client/inventory/manipulator/InventoryManipulator.java checkSpace.
func (s *session) hasSpace(itemID int32, quantity int16, owner string) bool {
	inv, info := s.player.Char.Inventory(character.ItemInventoryType(itemID)), s.srv.book().itemInfo(itemID)
	if inv == nil || info.only && s.has(itemID) {
		return false
	}
	if inv.Type() == character.InventoryEquip || character.IsRechargeable(itemID) || info.slotMax <= 0 {
		return !inv.IsFull(0)
	}
	left, slotMax := int(quantity), int(info.slotMax)
	for _, it := range inv.ListByID(itemID) {
		if it.Owner == owner {
			left -= min(left, max(slotMax-int(it.Quantity), 0))
		}
	}
	return !inv.IsFull((left+slotMax-1)/slotMax - 1)
}

// has reports whether the player has an item or wears it.
// Port of client/Character.java haveItemWithId with checkEquipped.
func (s *session) has(itemID int32) bool {
	c := s.player.Char
	return c.Inventory(character.ItemInventoryType(itemID)).FindByID(itemID) != nil ||
		c.Inventory(character.InventoryEquipped).FindByID(itemID) != nil
}

// addMeso changes the mesos. Port of client/Character.java gainMeso, not in the chat.
func (s *session) addMeso(gain int32, show, enable bool) {
	c := s.player.Char
	next := min(max(int64(c.Meso)+int64(gain), 0), math.MaxInt32)
	gain = int32(next - int64(c.Meso))
	if gain == 0 {
		s.enableActions()
		return
	}
	c.Meso = int32(next)
	s.send(statChanged(s.player, enable, statValue{character.StatMeso, c.Meso}))
	if show {
		w := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO)
		w.WriteByteInt(0)
		w.WriteShort(1)
		w.WriteInt(gain)
		w.WriteShort(0)
		s.send(w)
	}
}

// Moving items.

// handleItemMove moves, wears, takes off or drops an item.
// Port of net/server/channel/handlers/ItemMoveHandler.java.
func (s *session) handleItemMove(p *packet.Reader) {
	p.Skip(4)
	me, now := s.player, s.srv.now()
	if now.Sub(me.lastItemMove) < itemMoveCooldown || s.srv.book() == nil {
		s.enableActions()
		return
	}
	inv := s.tab(p.ReadSignedByte())
	from, to, quantity := p.ReadShort(), p.ReadShort(), p.ReadShort()
	switch {
	case from < 0 && to > 0:
		s.takeOff(from, to)
	case to < 0:
		s.wear(from, to)
	case to == 0:
		s.dropItem(inv, from, quantity)
	default:
		s.moveItem(inv, from, to)
	}
	me.lastItemMove = now
}

// moveItem moves an item within its inventory: to a free slot, onto others of its kind, or in
// exchange for what is there.
// Port of client/inventory/manipulator/InventoryManipulator.java move.
func (s *session) moveItem(inv *character.Inventory, from, to int16) {
	if inv == nil || from < 0 || to < 0 || to > int16(inv.SlotLimit()) || from == to || inv.Item(from) == nil {
		s.enableActions()
		return
	}
	source, target := inv.Item(from), inv.Item(to)
	stacks := target != nil && target.ItemID == source.ItemID && target.Owner == source.Owner && !inv.IsEquip() &&
		inv.Type() != character.InventoryCash && !character.IsRechargeable(source.ItemID)
	if err := inv.Move(from, to, s.srv.book().itemInfo(source.ItemID).slotMax); err != nil {
		s.log.Error("could not move an item", "item", source.ItemID, "err", err)
		s.enableActions()
		return
	}
	switch {
	case !stacks:
		s.sendChanges(change(inventoryMove, source, from))
	case inv.Item(from) == nil:
		s.sendChanges(change(inventoryRemove, source, 0), change(inventoryQuantity, target, 0))
	default:
		s.sendChanges(change(inventoryQuantity, source, 0), change(inventoryQuantity, target, 0))
	}
}

// wear puts equipment on, in exchange for what is worn there. What does not go with it is
// taken off: pants with an overall, and a shield with a weapon for both hands.
// Port of client/inventory/manipulator/InventoryManipulator.java equip.
func (s *session) wear(from, to int16) {
	c, book := s.player.Char, s.srv.book()
	bag, worn := c.Inventory(character.InventoryEquip), c.Inventory(character.InventoryEquipped)
	it := bag.Item(from)
	if it == nil || it.Equip == nil || !s.mayWear(it, to) || isExplorerMount(it.ItemID) && c.Job.IsCygnus() ||
		isCygnusMount(it.ItemID) && !c.Job.IsCygnus() {
		s.enableActions()
		return
	}
	overall := func(it *character.Item) bool { return it.ItemID/10000 == 105 }
	at := func(slot int16, clashes func(*character.Item) bool) int16 {
		if other := worn.Item(slot); other != nil && clashes(other) {
			return slot
		}
		return 0
	}
	other := int16(0)
	switch to {
	case slotPants:
		other = at(slotTop, overall)
	case slotTop:
		other = at(slotPants, func(*character.Item) bool { return overall(it) })
	case slotShield:
		other = at(slotWeapon, func(o *character.Item) bool { return twoHanded(o.ItemID) })
	case slotWeapon:
		other = at(slotShield, func(*character.Item) bool { return twoHanded(it.ItemID) })
	}
	if other != 0 && bag.IsFull(0) {
		s.showFull()
		return
	}
	var changes []character.ModifyInventory
	if book.use(it.ItemID).bindsOnEquip {
		it.Flag |= character.FlagUntradeable
		changes = append(changes, change(inventoryRemove, it, 0), change(inventoryAdd, it, 0))
	}
	if other != 0 {
		s.takeOff(other, bag.NextFreeSlot())
	}
	bag.RemoveSlot(from)
	old := worn.Item(to)
	if old != nil {
		worn.RemoveSlot(to)
		s.player.wearRing(old, false)
	}
	it.Position = to
	worn.AddItemFromDB(it)
	s.player.wearRing(it, true)
	if to == mountSlot {
		s.player.gear.mountItem = it.ItemID
	}
	if old != nil {
		old.Position = from
		bag.AddItemFromDB(old)
	}
	s.sendChanges(append(changes, change(inventoryMove, it, from))...)
	s.equipChanged()
}

// takeOff puts worn equipment in a free slot.
// Port of client/inventory/manipulator/InventoryManipulator.java unequip.
func (s *session) takeOff(from, to int16) {
	c := s.player.Char
	bag, worn := c.Inventory(character.InventoryEquip), c.Inventory(character.InventoryEquipped)
	it := worn.Item(from)
	if it == nil || to > int16(bag.SlotLimit()) { // Java takes any slot
		s.enableActions()
		return
	}
	if bag.Item(to) != nil {
		s.send(s.srv.inventoryChange(s.player, true, nil))
		return
	}
	s.player.wearRing(it, false)
	worn.RemoveSlot(from)
	it.Position = to
	bag.AddItemFromDB(it)
	s.sendChanges(change(inventoryMove, it, from))
	s.equipChanged()
}

// mayWear reports whether the character can wear equipment in a slot.
// Port of server/ItemInformationProvider.java canWearEquipment(Character, Equip, int).
func (s *session) mayWear(it *character.Item, slot int16) bool {
	c := s.player.Char
	if !fitsSlot(s.srv.book().use(it.ItemID).slot, slot, s.srv.isCash(it.ItemID)) {
		s.log.Warn("equipment for another slot", "character", c.ID, "item", it.ItemID, "slot", slot)
		s.warnGMs(chat.YellowTip(fmt.Sprintf("[Warning]: %s tried to equip %s into slot %d.", c.Name, s.srv.book().name(it.ItemID), slot)))
		s.autobanAlert(abPacketEdit, c.Name+" tried to forcibly equip an item.")
		return false
	}
	if c.Job.IsGM() {
		return true
	}
	str, dex, luk, _ := s.fightingStats()
	wit := c.Int
	for _, o := range c.Inventory(character.InventoryEquipped).Items() {
		if o.Equip != nil {
			wit += int32(o.Equip.Int)
		}
	}
	r := s.srv.data.Equip(it.ItemID)
	return r.ReqLevel <= c.Level && r.ReqStr <= str && r.ReqDex <= dex && r.ReqLuk <= luk && r.ReqInt <= wit &&
		(r.ReqFame <= 0 || r.ReqFame <= c.Fame)
}

// Port of constants/id/ItemId.java isExplorerMount and isCygnusMount.
func isExplorerMount(id int32) bool { return id >= 1902000 && id <= 1902002 || id == 1912000 }
func isCygnusMount(id int32) bool   { return id >= 1902005 && id <= 1902007 || id == 1912005 }

// wearRing notes whether a ring of a pair is worn, if the item is one.
func (p *Player) wearRing(it *character.Item, worn bool) {
	if it.Equip == nil || it.Equip.RingID < 0 {
		return
	}
	for _, rings := range [][]Ring{p.CrushRings, p.FriendshipRings} {
		for i := range rings {
			if rings[i].ID == it.Equip.RingID {
				rings[i].Worn = worn
			}
		}
	}
	if p.MarriageRing != nil && p.MarriageRing.ID == it.Equip.RingID {
		p.MarriageRing.Worn = worn
	}
}

// equipChanged shows the others what the player wears now, and brings HP and MP within what
// it allows. Port of client/Character.java equipChanged.
func (s *session) equipChanged() {
	me := s.player
	s.pendantChanged()
	s.srv.publish(me)
	start := packet.NewOpcodeWriter(opcodes.Send_UPDATE_CHAR_LOOK)
	start.WriteInt(me.Char.ID)
	start.WriteByteInt(1)
	addCharLook(start, me, me.Char.Inventory(character.InventoryEquipped).Items())
	addRingLook(start, me.CrushRings)
	addRingLook(start, me.FriendshipRings)
	ring := me.member.now.Load().looks.ring
	func() {
		s.srv.mu.Lock()
		defer s.srv.mu.Unlock()
		s.srv.othersOnMap(me, func(o *member, v *view) {
			w := packet.NewWriter()
			w.WriteBytes(start.Bytes())
			addMarriageRingLook(w, v, me.Char.ID, ring)
			o.send(w)
		})
	}()
	if maxHP, maxMP := me.maxPools(); me.Char.HP > maxHP || me.Char.MP > maxMP {
		s.changePools(0, 0)
	}
}

// Sorting.

// handleItemMerge stacks what goes together and closes the gaps.
// Port of net/server/channel/handlers/InventoryMergeHandler.java.
func (s *session) handleItemMerge(p *packet.Reader) {
	p.Skip(4)
	if s.setTimestamp(stampMerge, 4) {
		return
	}
	kind := p.ReadSignedByte()
	inv, book := s.tab(kind), s.srv.book()
	if inv == nil {
		s.close()
		return
	}
	if book == nil {
		s.enableActions()
		return
	}
	limit := int16(inv.SlotLimit())
	for to := int16(1); to <= limit; to++ {
		if inv.Item(to) == nil {
			continue
		}
		for from := to + 1; from <= limit; from++ {
			source, target := inv.Item(from), inv.Item(to)
			if source == nil || source.ItemID != target.ItemID {
				continue
			}
			if target.Quantity == book.itemInfo(target.ItemID).slotMax {
				break
			}
			s.moveItem(inv, from, to)
		}
	}
	for {
		free := inv.NextFreeSlot()
		if free < 0 {
			break
		}
		next := free + 1
		for next <= limit && inv.Item(next) == nil {
			next++
		}
		if next > limit {
			break
		}
		s.moveItem(inv, next, free)
	}
	s.finishSort(opcodes.Send_GATHER_ITEM_RESULT, kind)
}

// finishSort is the port of tools/PacketCreator.java finishedSort and finishedSort2.
func (s *session) finishSort(op opcodes.SendOpcode, kind int8) {
	w := packet.NewOpcodeWriter(op)
	w.WriteByteInt(0)
	w.WriteByteInt(int(kind))
	s.send(w)
	s.enableActions()
}

// handleItemSort sorts an inventory by item.
// Port of net/server/channel/handlers/InventorySortHandler.java.
func (s *session) handleItemSort(p *packet.Reader) {
	p.Skip(4)
	if s.setTimestamp(stampSort, 4) {
		return
	}
	kind := p.ReadSignedByte()
	inv := s.tab(kind)
	if inv == nil {
		s.close()
		return
	}
	if s.srv.book() == nil || inv.Len() > int(inv.SlotLimit()) { // the rest would have no slot
		s.enableActions()
		return
	}
	items := bySlot(inv)
	changes := make([]character.ModifyInventory, 0, 2*len(items))
	for _, it := range items {
		changes = append(changes, change(inventoryRemove, it, 0))
		inv.RemoveSlot(it.Position)
	}
	s.srv.book().sortItems(items, s.srv.cfg.game().UseItemSortByName, inv.Type() == character.InventoryEquip)
	for _, it := range items {
		inv.AddItem(it)
		changes = append(changes, change(inventoryAdd, it, 0))
	}
	s.sendChanges(changes...)
	s.finishSort(opcodes.Send_SORT_ITEM_RESULT, kind)
}

// sortItems sorts by item, or by name with USE_ITEM_SORT_BY_NAME, and then by quantity
// or, for an inventory of equipment, by the scrolls that worked. Strong stars, bullets and
// arrows come before weak ones, more or less, if what sorts first is of the use inventory.
//
// Where that leaves a choice it must be Java's, or the client would see another order, so
// this is its quicksort with all its habits: i goes on from where the left half left it.
//
// Port of PairedQuicksort in net/server/channel/handlers/InventorySortHandler.java.
func (b *questBook) sortItems(items []*character.Item, byName, byLevel bool) {
	if len(items) == 0 {
		return
	}
	i, j := 0, 0
	type order func(x, y *character.Item) int
	by := func(key func(*character.Item) int32) order {
		return func(x, y *character.Item) int { return cmp.Compare(key(x), key(y)) }
	}
	partition := func(from, to int, compare order) {
		i, j = from, to
		x := items[(i+j)/2]
		for i <= j {
			for compare(x, items[i]) > 0 {
				i++
			}
			for compare(x, items[j]) < 0 {
				j--
			}
			if i <= j {
				items[i], items[j] = items[j], items[i]
				i++
				j--
			}
		}
	}
	var sort func(from, to int, compare order)
	sort = func(from, to int, compare order) {
		partition(from, to, compare)
		if from < j {
			sort(from, j, compare)
		}
		if i < to {
			sort(i, to, compare)
		}
	}
	primary := by(func(it *character.Item) int32 { return it.ItemID })
	if byName {
		primary = func(x, y *character.Item) int {
			xn, _ := b.ItemName(x.ItemID)
			yn, _ := b.ItemName(y.ItemID)
			return javaCompare(xn, yn)
		}
	}
	sort(0, len(items)-1, primary)
	if items[0].InventoryType() == character.InventoryUse {
		for _, group := range []int32{206, 207, 233} {
			in := func(it *character.Item) bool { return it.ItemID/10000 == group }
			if from := slices.IndexFunc(items, in); from >= 0 {
				to := from
				for to+1 < len(items) && in(items[to+1]) {
					to++
				}
				partition(from, to, by(func(it *character.Item) int32 { return -int32(b.itemInfo(it.ItemID).stats.WAtk) }))
			}
		}
	}
	second := by(func(it *character.Item) int32 { return int32(it.Quantity) })
	if byLevel {
		second = by(func(it *character.Item) int32 {
			if it.Equip == nil {
				return 0
			}
			return int32(it.Equip.Level)
		})
	}
	for from := 0; from < len(items); {
		to := from + 1
		for to < len(items) && items[to].ItemID == items[from].ItemID {
			to++
		}
		sort(from, to-1, second)
		from = to
	}
}

// javaCompare is java/lang/String.java compareTo, which compares UTF-16 units.
func javaCompare(a, b string) int {
	return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
}

// Using items.

// itemInUse reads the slot and the id that the client sends, and returns the item of the use
// inventory that is there, nil if it is another one.
func (s *session) itemInUse(p *packet.Reader) *character.Item {
	slot, id := p.ReadShort(), p.ReadInt()
	it := s.player.Char.Inventory(character.InventoryUse).Item(slot)
	if it == nil || it.ItemID != id || it.Quantity < 1 || s.srv.book() == nil {
		return nil
	}
	return it
}

// handleUseItem uses a potion or a return scroll. The latter is only gone if it worked.
//
// Of buffs only the plain stats are ported, see skills.go, so what only gives others is not
// used up. For the cures see diseases.go.
//
// Port of net/server/channel/handlers/UseItemHandler.java.
func (s *session) handleUseItem(p *packet.Reader) {
	p.Skip(4)
	it := s.itemInUse(p)
	if s.player.Char.HP <= 0 || it == nil {
		s.enableActions()
		return
	}
	id, use, inv := it.ItemID, s.srv.book().use(it.ItemID).effect, s.player.Char.Inventory(character.InventoryUse)
	switch {
	case s.cure(id):
		s.take(inv, it, 1, false)
		s.enableActions()
	case use.onlyBuffs() && !s.srv.hasItemBuff(id):
		s.tell(chat.NoticePinkText, "This item can't be used yet.")
		s.enableActions()
	case id >= itemFirstTownScroll:
		if s.applyItem(use) {
			s.useItemBuff(id)
			s.cureByData(id)
			s.take(inv, it, 1, false)
		}
		s.enableActions()
	default:
		s.take(inv, it, 1, false)
		s.enableActions()
		if s.applyItem(use) {
			s.useItemBuff(id)
			s.cureByData(id)
		}
		if id == itemHappyBirthday {
			s.srv.mu.Lock()
			defer s.srv.mu.Unlock()
			s.srv.othersOnMap(s.player, func(o *member, _ *view) {
				o.session.post(func(p *Player) { p.session.applyItem(use) })
			})
		}
	}
}

func (e itemEffect) onlyBuffs() bool {
	return e.duration > -1 && e.hp == 0 && e.mp == 0 && e.hpR == 0 && e.mpR == 0 && e.moveTo == -1 && e.fatigue == 0
}

// applyItem has an item do what it does, and reports whether it could.
// Port of server/StatEffect.java applyTo for items, but for the buff, which is useItemBuff,
// and of client/Character.java applyHpMpChange.
func (s *session) applyItem(e itemEffect) bool {
	c := s.player.Char
	maxHP, maxMP := s.player.maxPools()
	hp, share := s.alchemy(int32(e.hp)), int32(float64(maxHP)*e.hpR)
	if s.player.ailment(diseaseZombify) != nil { // it halves what heals
		hp, share = hp/2, share/2
	}
	hp += share
	mp := s.alchemy(int32(e.mp)) + int32(float64(maxMP)*e.mpR)
	deadly := hp != 0 && c.HP+hp <= 0
	if deadly || mp != 0 && c.MP+mp < 0 {
		if !c.IsGM() {
			s.enableActions()
			return false
		}
		if deadly {
			hp = 1 - c.HP
		}
	}
	s.changePools(hp, mp)
	if e.moveTo != -1 && !s.useReturnScroll(e.moveTo) {
		return false
	}
	c.Mount.Tiredness = max(c.Mount.Tiredness+e.fatigue, 0)
	return true
}

// alchemy is what a potion gives to a character that may know how to make more of it.
// Port of server/StatEffect.java alchemistModifyVal.
func (s *session) alchemy(value int32) int32 {
	job, x := s.player.Char.Job, int32(0)
	switch {
	case job.IsA(character.Hermit):
		x = s.skillEffect(4110000).X
	case job.IsA(character.NightWalker3):
		x = s.skillEffect(14110003).X
	}
	if x == 0 {
		return value
	}
	return int32(float64(value) * (float64(x) / 100))
}

// useReturnScroll takes the player to a town, noMap for the nearest one. Another continent is
// too far for most of them.
func (s *session) useReturnScroll(to int32) bool {
	here := s.player.Map.ID()
	if to == here {
		return false
	}
	if to == noMap {
		m := mapData(s.player.Map)
		if m == nil {
			return false
		}
		to = int32(m.ReturnMap)
	} else {
		from, area := here/10000000, to/10000000
		if area != from && from != 61 && from != 10 && from != 12 && !slices.Contains([]int32{60, 21, 20, 12}, area) {
			return false
		}
	}
	if err := s.changeMap(to, randomSpawnPoint); err != nil {
		s.log.Warn("a return scroll leads nowhere", "from", here, "to", to, "err", err)
		return false
	}
	return true
}

// Scrolls.

// handleScroll has a scroll improve equipment, or destroy it. With the skill Legendary Spirit
// the equipment need not be worn.
// Port of net/server/channel/handlers/ScrollHandler.java.
func (s *session) handleScroll(p *packet.Reader) {
	p.Skip(4)
	scrollSlot, slot, white := p.ReadShort(), p.ReadShort(), p.ReadShort()&2 != 0
	c, book := s.player.Char, s.srv.book()
	use, inv, spirit := c.Inventory(character.InventoryUse), c.Inventory(character.InventoryEquipped), false
	if slot >= 0 {
		for _, id := range []int32{1003, 10001003, 20001003} {
			skill, _ := c.Skills.Get(id)
			spirit = spirit || skill.Level > 0
		}
		if spirit {
			inv = c.Inventory(character.InventoryEquip)
		}
	}
	it, scroll := inv.Item(slot), use.Item(scrollSlot)
	if book == nil || it == nil || it.Equip == nil || scroll == nil || scroll.Quantity < 1 || scroll.ItemID/10000 != 204 {
		s.enableActions()
		return
	}
	if !book.takesScroll(it, scroll.ItemID) {
		if spirit {
			s.send(scrollEffect(c.ID, scrollFailed, false, false))
		} else {
			s.send(s.srv.inventoryChange(s.player, true, nil))
		}
		return
	}
	var whiteScroll *character.Item
	if white {
		whiteScroll = use.FindByID(itemWhiteScroll)
		white = whiteScroll != nil
	}

	id := scroll.ItemID
	result := s.scroll(it, id, white, 0)
	if white && !isCleanSlate(id) {
		s.take(use, whiteScroll, 1, false)
	}
	s.take(use, scroll, 1, false)
	if result == scrollCursed && slices.Contains(weddingRings, it.ItemID) {
		result = scrollFailed
	}
	if result == scrollCursed {
		gone := change(inventoryRemove, it, 0)
		inv.RemoveSlot(it.Position)
		s.sendChanges(gone)
	} else {
		s.refresh(it)
	}
	s.toMap(scrollEffect(c.ID, result, spirit, white))
	if slot < 0 && result != scrollFailed {
		s.equipChanged()
	}
}

type scrollResult int

const (
	scrollFailed scrollResult = iota
	scrollWorked
	scrollCursed
)

// Port of constants/inventory/ItemConstants.java isCleanSlate, isModifierScroll and
// isChaosScroll.
func isCleanSlate(id int32) bool     { return id >= 2049000 && id <= 2049003 }
func isModifierScroll(id int32) bool { return id == itemSpikesScroll || id == itemColdScroll }
func isChaosScroll(id int32) bool    { return id >= 2049100 && id <= 2049103 }

// takesScroll reports whether a scroll can be used on equipment.
// Port of the checks in ScrollHandler.java handlePacket, and of its canScroll.
func (b *questBook) takesScroll(it *character.Item, scroll int32) bool {
	// A Clean Slate too needs a slot left: ScrollHandler.java's second check does not except it.
	if isCleanSlate(scroll) && !b.takesCleanSlate(it) || !isModifierScroll(scroll) && it.Equip.UpgradeSlots < 1 {
		return false
	}
	if only := b.use(scroll).scrolls; len(only) > 0 && !slices.Contains(only, it.ItemID) {
		return false
	}
	kind := it.ItemID / 10000 % 100
	switch {
	case isChaosScroll(scroll), isCleanSlate(scroll):
		return true
	case scroll/100 == 20492: // for rings, pendants and belts
		return kind >= 11 && kind <= 13
	}
	return scroll/100%100 == kind
}

// takesCleanSlate reports whether equipment has lost an upgrade slot.
// Port of server/ItemInformationProvider.java canUseCleanSlate.
func (b *questBook) takesCleanSlate(it *character.Item) bool {
	slots := int(b.itemInfo(it.ItemID).slots)
	return slots != 0 && int(it.Equip.UpgradeSlots)+int(it.Equip.Level) < slots+int(it.Equip.Vicious)
}

// scroll changes equipment as a scroll does, with a Vega's Spell or 0. With
// USE_PERFECT_GM_SCROLL a game master's scrolls always work, and cost no slot.
//
// Java takes the slot of a White Scroll's failure as spared only; what it says here of the
// result is what ScrollHandler.java finds out afterwards.
//
// Port of server/ItemInformationProvider.java scrollEquipWithId.
func (s *session) scroll(it *character.Item, scroll int32, white bool, vega int32) scrollResult {
	game := s.srv.cfg.game()
	e, use, perfect := it.Equip, s.srv.book().use(scroll), game.UsePerfectGMScroll && s.player.Char.IsGM()
	free := isCleanSlate(scroll) || isModifierScroll(scroll) || perfect // of an upgrade slot
	chance := use.success
	if vega == itemVegas10 && chance == 10 {
		chance = 30
	} else if vega == itemVegas60 && chance == 60 {
		chance = 90
	}
	if !perfect && !s.scrollSucceeds(chance) {
		if !free && !white && !game.UsePerfectScrolling {
			e.UpgradeSlots--
		}
		if s.srv.random(100) < use.cursed {
			return scrollCursed
		}
		return scrollFailed
	}
	switch {
	case scroll == itemSpikesScroll:
		it.Flag |= character.FlagSpikes
	case scroll == itemColdScroll:
		it.Flag |= character.FlagCold
	case isCleanSlate(scroll):
		e.UpgradeSlots++
		return scrollWorked
	case isChaosScroll(scroll) && scroll != 2049103: // Java's switch forgets that one
		s.chaosStats(e)
	default:
		add := s.srv.book().itemInfo(scroll).stats
		stats := equipStats(e)
		for i, by := range equipStats(&add) {
			stat := stats[i]
			*stat = int16(min(int32(*stat)+int32(*by), math.MaxInt16))
		}
	}
	if !free {
		e.UpgradeSlots--
	}
	e.Level++
	return scrollWorked
}

// scrollSucceeds rolls a chance out of 100, SCROLL_CHANCE_ROLLS times.
// Port of server/ItemInformationProvider.java rollSuccessChance.
func (s *session) scrollSucceeds(chance int32) bool {
	rolls := s.srv.cfg.game().ScrollChanceRolls
	if rolls == 1 {
		return s.srv.random(100) >= 100-chance
	}
	const fine = 1 << 30
	failed := math.Pow(1-float64(chance)/100, float64(rolls))
	return float64(s.srv.random(fine))/fine >= failed
}

// chaosStats rerolls the stats of equipment that it has, within CHSCROLL_STAT_RANGE. With
// CHSCROLL_STAT_RATE over 0 the best of that many rolls counts, and USE_ENHANCED_CHSCROLL
// never lowers a stat, each roll starting from the best so far.
// Port of server/ItemInformationProvider.java scrollEquipWithChaos.
func (s *session) chaosStats(e *character.Equip) {
	game := s.srv.cfg.game()
	spread, rolls, enhanced := game.ChaosStatRange, game.ChaosStatRolls, game.UseEnhancedChaos
	random := func() int32 { return s.srv.random(2*spread+1) - spread }
	most := func(a, b int32) int32 { return min(max(a, b), math.MaxInt16) }
	for _, stat := range equipStats(e) {
		old := int32(*stat)
		if old <= 0 {
			continue
		}
		floor := int32(0)
		if enhanced {
			floor = old
		}
		if rolls <= 0 {
			*stat = int16(most(floor, old+random()))
			continue
		}
		best := int32(math.MinInt16)
		if enhanced {
			best = old
		}
		for range rolls {
			from := old
			if enhanced {
				from = best
			}
			best = most(from+random(), best)
		}
		*stat = int16(max(0, best))
	}
}

// equipStats returns what scrolls can change, in the order in which a Chaos Scroll does.
func equipStats(e *character.Equip) []*int16 {
	return []*int16{&e.Str, &e.Dex, &e.Int, &e.Luk, &e.Acc, &e.Avoid,
		&e.WAtk, &e.WDef, &e.MAtk, &e.MDef, &e.Speed, &e.Jump, &e.HP, &e.MP}
}

// Port of tools/PacketCreator.java getScrollEffect.
func scrollEffect(characterID int32, result scrollResult, spirit, white bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_SCROLL_EFFECT)
	w.WriteInt(characterID)
	w.WriteBool(result == scrollWorked)
	w.WriteBool(result == scrollCursed)
	w.WriteBool(spirit)
	w.WriteBool(white)
	return w
}

// handleSkillBook raises how far a skill can be learned.
// Port of net/server/channel/handlers/SkillBookHandler.java.
func (s *session) handleSkillBook(p *packet.Reader) {
	p.Skip(4)
	it, c := s.itemInUse(p), s.player.Char
	if c.HP <= 0 || it == nil {
		s.enableActions()
		return
	}
	use := s.srv.book().use(it.ItemID)
	if len(use.skills) == 0 { // no skill book
		s.enableActions()
		return
	}
	id, bookID := use.skillFor(c.Job), it.ItemID
	skill, _ := c.Skills.Get(id)
	usable := id != 0 && (int32(skill.Level) >= use.reqSkillLevel || use.reqSkillLevel == 0) && skill.MasterLevel < use.masterLevel
	learned := false
	if usable {
		s.take(c.Inventory(character.InventoryUse), it, 1, false)
		if learned = s.srv.random(100) >= 100-use.success; learned {
			skill = character.Skill{Level: skill.Level, MasterLevel: use.masterLevel, Expiration: -1}
			c.Skills.Change(id, skill)
			if !character.IsHiddenSkill(id) {
				s.send(updateSkill(id, skill))
			}
		}
	}
	w := packet.NewOpcodeWriter(opcodes.Send_SKILL_LEARN_ITEM_RESULT)
	w.WriteInt(c.ID)
	w.WriteBool(bookID/10000 == 229)
	w.WriteInt(0) // Java never says which skill, nor how far
	w.WriteInt(0)
	w.WriteBool(usable)
	w.WriteBool(learned)
	s.toMap(w)
}

// Catching monsters.

// catching is an item that takes a monster in.
type catching struct {
	monster, gives int32
	below          int32 // tenths of its HP, 0 for any
	cooldown       time.Duration
	chance         int32 // percent
	needsSpace     bool
}

// Port of the cases in net/server/channel/handlers/UseCatchItemHandler.java.
var catchItems = map[int32]catching{
	2270000:     {monster: 9300101, gives: 1902000, chance: 100},                                                              // Pheromone Perfume: a hog
	2270001:     {monster: 9500197, gives: 4031830, below: 4, cooldown: time.Second, chance: 100},                             // Pouch: a ghost
	2270002:     {monster: 9300157, gives: 4031868, below: 4, cooldown: 800 * time.Millisecond, chance: 50, needsSpace: true}, // Element Rock: a scorpion
	2270003:     {monster: 9500320, gives: 4031887, below: 4, chance: 100},                                                    // Magic Cane: Rudolph
	2270005:     {monster: 9300187, gives: 2109001, below: 3, chance: 100},                                                    // Transparent Marbles: King Slime,
	2270006:     {monster: 9300189, gives: 2109002, below: 3, chance: 100},                                                    // Faust
	2270007:     {monster: 9300191, gives: 2109003, below: 3, chance: 100},                                                    // and Mushmom
	2270004:     {monster: 9300175, gives: 4001169, below: 4, chance: 100},                                                    // Purification Marble: a poison flower
	itemFishNet: {monster: mobPJunior, gives: 2022323, cooldown: 3 * time.Second, chance: 100},
}

const (
	itemElementRock = 2270002
	itemFishNet     = 2270008
	mobPJunior      = 9500336
)

// handleCatchItem catches a monster that is weak enough.
//
// Port of net/server/channel/handlers/UseCatchItemHandler.java.
func (s *session) handleCatchItem(p *packet.Reader) {
	defer s.enableActions()
	p.Skip(4)
	if s.setTimestamp(stampCatch, 4) {
		return
	}
	p.Skip(2)
	id, oid := p.ReadInt(), p.ReadInt()
	me, book, now := s.player, s.srv.book(), s.srv.now()
	inv := me.Char.Inventory(character.InventoryUse)
	if book == nil || inv.CountByID(id) <= 0 {
		return
	}
	how, special := catchItems[id]
	use, percent := book.use(id), int32(0)
	if !special {
		if use.gives == 0 || use.catchDelay == 0 || use.catchHP == 0 {
			return
		}
		how = catching{monster: use.catches, gives: use.gives, cooldown: time.Duration(use.catchDelay) * time.Millisecond, chance: 100}
		percent = use.catchHP
	}
	if how.needsSpace && !s.hasSpace(how.gives, 1, "") {
		s.tell(chat.NoticePinkText, "Make a ETC slot available before using this item.")
		return
	}
	lucky := s.srv.random(100) < how.chance

	caught := false
	func() {
		s.srv.mu.Lock()
		defer s.srv.mu.Unlock()
		f := s.srv.fields[me.field()]
		if f == nil {
			return
		}
		m := f.mob(oid)
		if m == nil || m.id != how.monster {
			return
		}
		if how.cooldown > 0 && now.Sub(me.lastCatch) <= how.cooldown {
			if id == itemFishNet {
				s.tell(chat.NoticePinkText, "You cannot use the Fishing Net yet.")
			}
			return
		}
		if how.below > 0 && m.hp >= m.info.HP/10*how.below || percent > 0 && m.hp >= m.info.HP/100*percent {
			if how.cooldown > 0 && id != itemElementRock { // with that one may try again at once
				me.lastCatch = now
			}
			s.send(catchFailed())
			return
		}
		if id == itemFishNet || id == itemElementRock {
			me.lastCatch = now
		}
		w := packet.NewOpcodeWriter(opcodes.Send_CATCH_MONSTER_WITH_ITEM)
		w.WriteInt(oid)
		w.WriteInt(id)
		w.WriteBool(lucky)
		s.srv.onMap(me, func(o *member, _ *view) { o.send(w) })
		if caught = lucky; caught {
			s.srv.removeMob(f, m)
		}
	}()
	if caught {
		s.takeByID(character.InventoryUse, id, 1, true)
		s.give(how.gives, 1)
		if how.gives == ariantJewel {
			s.updateAriantScore(0)
		}
	}
}

// catchFailed says that the monster is still too strong.
// Port of tools/PacketCreator.java catchMessage.
func catchFailed() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_BRIDLE_MOB_CATCH_FAIL)
	w.WriteZeroBytes(1 + 4 + 4)
	return w
}

// Food.

// handleMountFood lets the mount rest, from which it learns.
// Port of net/server/channel/handlers/UseMountFoodHandler.java.
func (s *session) handleMountFood(p *packet.Reader) {
	p.Skip(4)
	it := s.itemInUse(p)
	if it == nil {
		s.enableActions()
		return
	}
	mount := &s.player.Char.Mount
	rested := min(mount.Tiredness, 30)
	mount.Tiredness -= rested
	levelUp := false
	if rested > 0 {
		mount.Exp += int32(math.Ceil(float64(float32(rested) / 30 * float32(2*mount.Level+6))))
		if levelUp = mount.Level < maxMountLevel && mount.Exp >= character.MountExpNeededForLevel(mount.Level); levelUp {
			mount.Level++
		}
	}
	s.takeByID(character.InventoryUse, it.ItemID, 1, true)
	if rested > 0 {
		s.toMap(updateMount(s.player.Char.ID, *mount, levelUp))
	}
}

// maxMountLevel is how far the table of exp goes. Java fails past it.
const maxMountLevel = 29

// handlePetFood feeds the hungriest pet. Port of net/server/channel/handlers/PetFoodHandler.java.
func (s *session) handlePetFood(p *packet.Reader) {
	me, now := s.player, s.srv.now()
	if now.Sub(me.lastPetFood) < petFoodCooldown {
		s.enableActions()
		return
	}
	me.lastPetFood = now
	if s.setTimestamp(stampPetFood, 3) {
		return
	}
	p.Skip(4)
	hungriest := 0
	for i, pet := range me.Pets {
		if pet != nil && (me.Pets[hungriest] == nil || pet.Fullness < me.Pets[hungriest].Fullness) {
			hungriest = i
		}
	}
	it := s.itemInUse(p)
	if me.Pets[hungriest] == nil || it == nil || it.ItemID/10000 != 212 {
		s.enableActions()
		return
	}
	tameness := int32(0)
	if me.Pets[hungriest].Fullness <= 75 {
		tameness = 1
	}
	s.feedPet(hungriest, tameness, 30, false)
	s.take(me.Char.Inventory(character.InventoryUse), it, 1, false)
}

// feedPet makes a pet fuller and tamer. One that is full already does not like it, unless it
// must. Port of client/inventory/Pet.java gainTamenessFullness.
func (s *session) feedPet(index int, tameness, fullness int32, force bool) {
	const mostTame = 30000
	id, pet := s.player.Char.ID, s.player.Pets[index]
	enjoyed := pet.Fullness < 100 || force
	if enjoyed {
		pet.Fullness = min(pet.Fullness+fullness, 100)
		if tameness > 0 && pet.Tameness < mostTame {
			pet.Tameness = min(pet.Tameness+tameness, mostTame)
			for pet.Tameness >= character.TamenessNeededForLevel(int32(pet.Level)) {
				pet.Level++
				own := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
				own.WriteBytes([]byte{4, 0, byte(index)})
				s.send(own)
				shown := packet.NewOpcodeWriter(opcodes.Send_SHOW_FOREIGN_EFFECT)
				shown.WriteInt(id)
				shown.WriteBytes([]byte{4, 0, byte(index)})
				s.toMap(shown)
			}
		}
	} else {
		pet.Tameness = max(pet.Tameness-1, 0)
		if pet.Level > 1 && pet.Tameness < character.TamenessNeededForLevel(int32(pet.Level)-1) {
			pet.Level--
		}
	}
	w := packet.NewOpcodeWriter(opcodes.Send_PET_COMMAND) // petFoodResponse
	w.WriteInt(id)
	w.WriteByteInt(index)
	w.WriteByteInt(1)
	w.WriteBool(enjoyed)
	w.WriteBool(false)
	s.toMap(w)
	s.savePet(pet)
	if it := s.petItem(pet); it != nil {
		s.refresh(it)
	}
}

func (s *session) petItem(pet *Pet) *character.Item {
	for _, it := range s.player.Char.Inventory(character.InventoryCash).Items() {
		if it.PetID == pet.ID {
			return it
		}
	}
	return nil
}

func (s *session) savePet(pet *Pet) {
	store, ok := s.srv.store.(ItemStore)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := store.SavePet(ctx, *pet); err != nil {
		s.log.Error("could not save a pet", "pet", pet.ID, "err", err)
	}
}

// putAwayPet calls the pet of an item back if it is out, before the item goes.
// Port of client/Character.java unequipPet.
func (s *session) putAwayPet(it *character.Item) {
	me := s.player
	index := -1
	if it.PetID > -1 {
		index = me.petIndex(it.PetID)
	}
	if index < 0 {
		return
	}
	s.putPetAway(index, true)
}

// closestSpawn returns the place where players appear that is closest to one of them.
// Port of server/maps/MapleMap.java findClosestPlayerSpawnpoint.
func closestSpawn(at packet.Point) func(*gamemap.Map) *gamemap.Portal {
	return func(m *gamemap.Map) *gamemap.Portal {
		var best *gamemap.Portal
		for _, p := range m.Portals {
			if p.Type >= 0 && p.Type <= 1 && p.TargetMap == gamemap.MapIDNone && (best == nil || distanceSq(p, at) < distanceSq(best, at)) {
				best = p
			}
		}
		return best
	}
}
