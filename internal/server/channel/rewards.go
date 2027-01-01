package channel

import (
	"cmp"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The effects around a character.
const (
	effectLevelUp   = 0
	effectQuestDone = 9
)

// gainExp is the port of client/Character.java gainExp(int, true, true).
func (t *npcTalk) gainExp(gain int32) { t.gainExpShown(gain, true, true) }

// gainExpShown is gainExpParty without a party's bonus.
func (t *npcTalk) gainExpShown(gain int32, inChat, white bool) {
	t.gainExpParty(gain, 0, inChat, white)
}

// gainExpParty is the port of client/Character.java gainExp(int, int, true, boolean,
// boolean), gainExpInternal and announceExpGain.
func (t *npcTalk) gainExpParty(gain, party int32, inChat, white bool) {
	t.addExp(gain, party, func(gain, equip, party int32) {
		if gain == 0 {
			if party == 0 {
				return
			}
			gain, party, white = party, 0, false
		}
		t.s.send(showExpGain(gain, equip, party, inChat, white))
	})
}

// gainExpSilently is gainExpShown without a message.
func (t *npcTalk) gainExpSilently(gain int32) { t.addExp(gain, 0, func(int32, int32, int32) {}) }

func (t *npcTalk) addExp(gain, party int32, announce func(gain, equip, party int32)) {
	c := t.p.Char
	// gainExpInternal: who has turned EXP off with @toggleexp gets none outside events.
	if t.p.chat.expDisabled && t.s.eventInstance() == nil {
		return
	}
	if t.p.ailment(diseaseCurse) != nil {
		gain, party = gain/2, party/2
	}
	if gain < 0 {
		gain = math.MaxInt32
	}
	if party < 0 {
		party = math.MaxInt32
	}
	limit := c.Job.MaxLevel(false)
	equip := t.p.pendantBonus(gain)
	for show, left := true, int64(gain)+int64(equip)+int64(party); c.Level < limit; show = false {
		add := min(left, int64(math.MaxInt32-c.Exp))
		c.Exp += int32(add)
		t.p.expGained += add
		t.s.send(statChanged(t.p, false, statValue{character.StatExp, c.Exp}))
		if show {
			announce(gain, equip, party)
		}
		for c.Exp >= character.ExpNeededForLevel(c.Level) {
			t.levelUp()
			if c.Level == limit {
				c.Exp = 0
				t.s.send(statChanged(t.p, false, statValue{character.StatExp, 0}))
				break
			}
		}
		if left -= add; left <= 0 {
			if t.s.srv.cfg.game().UseExpGainLog {
				t.s.logExp(t.p.expGained)
			}
			t.p.expGained = 0
			break
		}
	}
	c.LastExpGainTime = t.s.srv.now()
}

// levelUp is the port of client/Character.java levelUp(true) with the settings of
// config.yaml.
func (t *npcTalk) levelUp() { t.levelUpTaking(true) }

// levelUpTaking is levelUp, which takes the EXP of the level if asked to.
func (t *npcTalk) levelUpTaking(takeExp bool) {
	c := t.p.Char
	random, skillX := rand.Int32N, func(id, level int32) int32 {
		effect, _ := t.s.srv.data.SkillEffect(id, level)
		return effect.X
	}
	if game := t.game(); game != nil { // without scripts one can still fight
		random, skillX = game.random, game.book.skillX
	}
	if str, dex, ok := c.StarterStats(); ok {
		c.RemainingAP = max(0, c.RemainingAP+5)
		if str+dex <= c.RemainingAP {
			c.Str, c.Dex, c.RemainingAP = c.Str+str, c.Dex+dex, c.RemainingAP-str-dex
			t.s.send(statChanged(t.p, true, statValue{character.StatStr, c.Str}, statValue{character.StatDex, c.Dex},
				statValue{character.StatInt, c.Int}, statValue{character.StatLuk, c.Luk}, statValue{character.StatAvailableAP, c.RemainingAP}))
		}
	} else {
		c.RemainingAP += c.LevelUpAP()
	}

	hp, mp := c.Job.LevelUpHPMP()
	roll := func(r character.Range) int32 { return r.Min + random(r.Max-r.Min+1) }
	addHP, addMP := roll(hp), roll(mp)
	bonus := func(skill int32) int32 {
		if s, ok := c.Skills.Get(skill); ok && s.Level > 0 {
			return skillX(skill, int32(s.Level))
		}
		return 0
	}
	switch {
	case c.Job.IsA(character.Warrior):
		addHP += bonus(1000001)
	case c.Job.IsA(character.DawnWarrior1):
		addHP += bonus(11000000)
	case c.Job.IsA(character.Pirate):
		addHP += bonus(5100000)
	case c.Job.IsA(character.ThunderBreaker1):
		addHP += bonus(15100000)
	case c.Job.IsA(character.Magician):
		addMP += bonus(2000001)
	case c.Job.IsA(character.BlazeWizard1):
		addMP += bonus(12000000)
	}
	wit := c.Int
	for _, it := range c.Inventory(character.InventoryEquipped).Items() {
		if it.Equip != nil {
			wit += int32(it.Equip.Int)
		}
	}
	if c.JobStyle() == character.Magician {
		addMP += wit / 20
	} else {
		addMP += wit / 10
	}
	c.MaxHP = max(50, int32(int16(c.MaxHP+addHP))) // a short in Java
	c.MaxMP = max(5, int32(int16(c.MaxMP+addMP)))
	c.LevelUp(takeExp)
	if c.Job.Branch() != 0 {
		c.RemainingSP[c.Job.SkillBook()] += 3
	}
	c.HP, c.MP = math.MaxInt16, math.MaxInt16
	t.p.clampPools()
	// The last level of the job, for all but game masters.
	highest := c.Level == c.Job.MaxLevel(false) && !c.IsGM()
	// Port of the PLAYERNPC_AUTODEPLOY part of client/Character.java levelUp.
	if game := t.game(); highest && game != nil && game.scripts.Settings.PlayerNPCAutoDeploy {
		t.s.srv.spawnPlayerNPC(hallOfFameMap(c.Job), t.p.playerNPCSeed())
	}
	if highest {
		t.announceHighestLevel(c.Level)
	}

	t.s.send(statChanged(t.p, true,
		statValue{character.StatAvailableAP, c.RemainingAP}, statValue{character.StatAvailableSP, c.RemainingSP[c.Job.SkillBook()]},
		statValue{character.StatHP, c.HP}, statValue{character.StatMP, c.MP}, statValue{character.StatExp, c.Exp},
		statValue{character.StatLevel, c.Level}, statValue{character.StatMaxHP, c.ClientMaxHP()}, statValue{character.StatMaxMP, c.ClientMaxMP()},
		statValue{character.StatStr, c.Str}, statValue{character.StatDex, c.Dex}))
	t.s.srv.publish(t.p)
	t.showOthers(effectLevelUp)
	t.s.updatePartyMemberAndBroadcast() // setMPC and silentPartyUpdate
	t.afterLevelUp()
}

// gainFame is the port of client/Character.java gainFame(int).
func (t *npcTalk) gainFame(delta int32) {
	if delta = t.p.Char.GainFame(delta); delta != 0 {
		t.s.send(statChanged(t.p, false, statValue{character.StatFame, t.p.Char.Fame}))
		t.s.send(showGain(4, delta))
	}
}

// gainMeso is the port of client/Character.java gainMeso(int, true, false, true).
func (t *npcTalk) gainMeso(gain int32) {
	c := t.p.Char
	next := min(max(int64(c.Meso)+int64(gain), 0), math.MaxInt32)
	gain = int32(next - int64(c.Meso))
	if gain == 0 {
		t.s.send(chat.EnableActions())
		return
	}
	c.Meso = int32(next)
	t.s.send(statChanged(t.p, false, statValue{character.StatMeso, c.Meso}))
	t.s.send(showGain(5, gain))
}

// showOthers shows an effect around the player to the others on its map.
func (t *npcTalk) showOthers(effect int) {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_FOREIGN_EFFECT)
	w.WriteInt(t.p.Char.ID)
	w.WriteByteInt(effect)
	t.s.srv.mu.Lock()
	defer t.s.srv.mu.Unlock()
	t.s.srv.othersOnMap(t.p, func(o *member, _ *view) { o.send(w) })
}

// space returns how many slots of an inventory are used once an item is in it, counting
// used ones that are spoken for already, and whether it fits.
// Port of client/inventory/manipulator/InventoryManipulator.java checkSpaceProgressively.
func (t *npcTalk) space(inv *character.Inventory, item script.ItemStack, used int) (slots int, ok bool) {
	info, quantity := t.s.srv.book().itemInfo(item.ID), int(item.Quantity)
	if info.only && (inv.FindByID(item.ID) != nil || t.wornCount(item.ID) > 0) {
		return 0, false
	}
	if inv.Type() == character.InventoryEquip {
		return quantity + used, !inv.IsFullAfterSomeItems(0, used)
	}
	need := 1
	if slotMax := int(info.slotMax); !character.IsRechargeable(item.ID) && slotMax > 0 {
		for _, it := range inv.ListByID(item.ID) {
			if it.Owner == "" {
				quantity -= min(quantity, max(slotMax-int(it.Quantity), 0))
			}
		}
		need = (quantity + slotMax - 1) / slotMax
	}
	return need + used, need == 0 || !inv.IsFullAfterSomeItems(need-1, used)
}

// fits is the port of client/inventory/Inventory.java checkSpots. in returns where an item
// goes.
func (t *npcTalk) fits(items []script.ItemStack, in func(itemID int32) *character.Inventory) bool {
	var sums []script.ItemStack // what stacks together counts together
	for _, it := range items {
		if t.s.srv.book().itemInfo(it.ID).only && it.Quantity > 1 {
			return false
		}
		i := slices.IndexFunc(sums, func(s script.ItemStack) bool { return s.ID == it.ID })
		if i < 0 || character.ItemInventoryType(it.ID) == character.InventoryEquip || character.IsRechargeable(it.ID) {
			sums = append(sums, it)
		} else {
			sums[i].Quantity += it.Quantity
		}
	}
	used := make(map[*character.Inventory]int)
	for _, it := range sums {
		inv := in(it.ID)
		if inv == nil {
			return false
		}
		slots, ok := t.space(inv, it, used[inv])
		if !ok {
			return false
		}
		used[inv] = slots
	}
	return true
}

func (t *npcTalk) canHold(items []script.ItemStack) bool {
	return t.fits(items, func(id int32) *character.Inventory { return t.p.Char.Inventory(character.ItemInventoryType(id)) })
}

// canHoldAfterRemoving is the port of scripting/AbstractPlayerInteraction.java
// canHoldAllAfterRemoving. Like it, it does not look at cash items.
func (t *npcTalk) canHoldAfterRemoving(add, remove []script.ItemStack) bool {
	for kind := character.InventoryEquip; kind < character.InventoryCash; kind++ {
		here := func(items []script.ItemStack) []script.ItemStack {
			return slices.DeleteFunc(slices.Clone(items), func(it script.ItemStack) bool { return character.ItemInventoryType(it.ID) != kind })
		}
		proof := character.NewInventory(character.InventoryCanHold, 0)
		proof.CloneContents(t.p.Char.Inventory(kind))
		for _, it := range here(remove) {
			left := it.Quantity
			for _, have := range proof.ListByID(it.ID) {
				n := min(left, have.Quantity)
				if left -= n; n > 0 {
					_ = proof.RemoveItem(have.Position, n, false) // a plain item can have any quantity
				}
			}
		}
		if !t.fits(here(add), func(int32) *character.Inventory { return proof }) {
			return false
		}
	}
	return true
}

// addByID adds an item as quests do: equipment has no flags, and what it is stacked on
// takes over when it expires. Port of
// client/inventory/manipulator/InventoryManipulator.java addById.
func (t *npcTalk) addByID(b *questBook, itemID int32, quantity int16, expires int64) bool {
	if character.ItemInventoryType(itemID) == character.InventoryEquip {
		it := b.newEquip(itemID)
		it.Flag = 0
		it.SetExpiration(expires)
		return t.addNew(it)
	}
	it := character.NewItem(itemID, 0, quantity)
	it.SetExpiration(expires)
	return t.addStack(b, it, true)
}

// addStack puts an item on top of others of its kind, and the rest in free slots. renew
// gives those others its expiration. Port of the part for items that are not equipment of
// addByIdInternal and addFromDropInternal in InventoryManipulator.java.
func (t *npcTalk) addStack(b *questBook, it *character.Item, renew bool) bool {
	if character.IsRechargeable(it.ItemID) {
		return t.addNew(it)
	}
	slotMax, left := b.itemInfo(it.ItemID).slotMax, it.Quantity
	if slotMax <= 0 {
		t.s.send(chat.EnableActions())
		return false
	}
	for _, have := range t.p.Char.Inventory(it.InventoryType()).ListByID(it.ItemID) {
		n := min(left, slotMax-have.Quantity)
		if n <= 0 || have.Owner != it.Owner || have.Flag != it.Flag {
			continue
		}
		left -= n
		have.Quantity += n
		if renew {
			have.SetExpiration(it.Expiration)
		}
		t.changed(inventoryQuantity, have)
	}
	for left > 0 {
		more := it.Copy()
		more.Quantity = min(left, slotMax)
		if !t.addNew(more) {
			return false
		}
		left -= more.Quantity
	}
	return true
}

func (t *npcTalk) addNew(it *character.Item) bool {
	if t.p.Char.Inventory(it.InventoryType()).AddItem(it) < 0 {
		t.s.send(t.s.srv.inventoryChange(t.p, true, nil))
		w := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO) // getShowInventoryFull
		w.WriteByteInt(0)
		w.WriteByteInt(0xFF)
		t.s.send(w)
		return false
	}
	t.changed(inventoryAdd, it)
	return true
}

// remove takes an item away. It panics if there are not enough, which ends a script; Java
// does that after it took what there was. Port of
// client/inventory/manipulator/InventoryManipulator.java removeById.
func (t *npcTalk) remove(kind character.InventoryType, itemID, quantity int32) {
	inv := t.p.Char.Inventory(kind)
	if inv == nil || int32(inv.CountByID(itemID)) < quantity {
		panic("not enough of an item to remove")
	}
	items := inv.ListByID(itemID)
	if kind == character.InventoryEquipped { // slot -1 comes first
		slices.Reverse(items)
	}
	for _, it := range items {
		t.s.putAwayPet(it) // one that is out goes back first, as in removeFromSlot
	}
	for _, it := range items {
		n := min(quantity, int32(it.Quantity))
		quantity -= n
		if err := inv.RemoveItem(it.Position, int16(n), false); err != nil {
			panic(err)
		}
		if it.Quantity == 0 {
			t.changed(inventoryRemove, it)
		} else {
			t.changed(inventoryQuantity, it)
		}
		if quantity <= 0 {
			break
		}
	}
	if kind == character.InventoryEquipped {
		t.s.srv.publish(t.p)
	}
}

// The changes of an inventory. Port of the modes of client/inventory/ModifyInventory.java.
const (
	inventoryAdd      = 0
	inventoryQuantity = 1
	inventoryMove     = 2
	inventoryRemove   = 3
)

func (t *npcTalk) changed(mode int32, it *character.Item) {
	t.p.unsaved = true
	t.s.send(t.s.srv.inventoryChange(t.p, true, &character.ModifyInventory{Mode: mode, Item: it}))
}

// The packets.

// inventoryChange tells the client of a change, or of none, which it takes for a full
// inventory. enableActions is for a change that the client waits for.
func (srv *Server) inventoryChange(p *Player, enableActions bool, m *character.ModifyInventory) *packet.Writer {
	if m == nil {
		return srv.inventoryChanges(p, enableActions)
	}
	return srv.inventoryChanges(p, enableActions, *m)
}

// inventoryChanges is the port of tools/PacketCreator.java modifyInventory. It may read game
// data.
func (srv *Server) inventoryChanges(p *Player, enableActions bool, all ...character.ModifyInventory) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_INVENTORY_OPERATION)
	w.WriteBool(enableActions)
	w.WriteByteInt(len(all))
	worn := 0 // 1 if something was taken off, 2 if something was put on or lost
	for _, m := range all {
		w.WriteByteInt(int(m.Mode))
		w.WriteByteInt(int(m.Item.InventoryType()))
		if m.Mode == inventoryMove {
			w.WriteShort(int(m.OldPos))
		} else {
			w.WriteShort(int(m.Item.Position))
		}
		switch m.Mode {
		case inventoryAdd:
			srv.addItemDetails(w, p, m.Item)
		case inventoryQuantity:
			w.WriteShort(int(m.Item.Quantity))
		case inventoryMove:
			w.WriteShort(int(m.Item.Position))
			if m.OldPos < 0 {
				worn = 1
			} else if m.Item.Position < 0 {
				worn = 2
			}
		case inventoryRemove:
			if m.Item.Position < 0 {
				worn = 2
			}
		}
	}
	if worn > 0 {
		w.WriteByteInt(worn)
	}
	return w
}

type statValue struct {
	stat  character.Stat
	value int32
}

// statChanged is the port of tools/PacketCreator.java updatePlayerStats.
func statChanged(p *Player, enableActions bool, stats ...statValue) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_STAT_CHANGED)
	w.WriteBool(enableActions)
	mask := int32(0)
	for _, s := range stats {
		mask |= int32(s.stat)
	}
	w.WriteInt(mask)
	slices.SortStableFunc(stats, func(a, b statValue) int { return cmp.Compare(a.stat, b.stat) })
	for _, s := range stats {
		switch {
		case s.stat == character.StatAvailableSP && p.Char.Job.HasSPTable():
			addRemainingSP(w, p.Char)
		case s.stat == character.StatSkin, s.stat > 4 && s.stat < 0x20:
			w.WriteByteInt(int(s.value))
		case s.stat > 4 && s.stat < 0xFFFF, s.stat == character.StatFame:
			w.WriteShort(int(s.value))
		default:
			w.WriteInt(s.value)
		}
	}
	return w
}

// Port of tools/PacketCreator.java addRemainingSkillInfo.
func addRemainingSP(w *packet.Writer, c *character.Character) {
	n := 0
	for _, sp := range c.RemainingSP {
		if sp > 0 {
			n++
		}
	}
	w.WriteByteInt(n)
	for i, sp := range c.RemainingSP {
		if sp > 0 {
			w.WriteByteInt(i + 1)
			w.WriteByteInt(int(sp))
		}
	}
}

// showExpGain is the port of tools/PacketCreator.java getShowExpGain, with the party's
// bonus and no other.
func showExpGain(gain, equip, party int32, inChat, white bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO)
	w.WriteByteInt(3)
	w.WriteBool(white)
	w.WriteInt(gain)
	w.WriteBool(inChat)
	w.WriteZeroBytes(4 + 1 + 1 + 4)
	if inChat {
		w.WriteByteInt(0)
	}
	w.WriteZeroBytes(1)
	w.WriteInt(party)
	w.WriteInt(equip)
	w.WriteZeroBytes(2 * 4)
	return w
}

// showGain says in the chat how much fame (kind 4) or mesos (kind 5) came or went.
// Port of tools/PacketCreator.java getShowFameGain and getShowMesoGain.
func showGain(kind int, gain int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO)
	w.WriteByteInt(kind)
	w.WriteInt(gain)
	return w
}

// showItemGain is the port of tools/PacketCreator.java getShowItemGain, in the chat.
func showItemGain(itemID, quantity int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	w.WriteByteInt(3)
	w.WriteByteInt(1)
	w.WriteInt(itemID)
	w.WriteInt(quantity)
	return w
}

// showEffect is the port of tools/PacketCreator.java showSpecialEffect.
func showEffect(effect int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	w.WriteByteInt(effect)
	return w
}
