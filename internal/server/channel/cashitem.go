package channel

import (
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Items of the cash shop.

const (
	cashItemCooldown = 3 * time.Second
	vegaDelay        = 3 * time.Second // while the client shows the spell

	itemNameTag     = 5060000
	itemSealingLock = 5060001
	itemIncubator   = 5060002

	itemViciousHammer = 5570000

	travelStore = 1338 // the shop of MiuMiu

	slotMedal = -49
)

// sealDays is for how long each lock seals an item; the plain one does for good.
var sealDays = map[int32]int64{itemSealingLock: 0, 5061000: 7, 5061001: 30, 5061002: 90, 5061003: 365}

// handleCashItem uses an item of the cash shop, which is gone if it worked.
//
// Java leaves the client waiting after some requests that a changed client makes. Here all
// have an answer.
//
// Port of net/server/channel/handlers/UseCashItemHandler.java.
func (s *session) handleCashItem(p *packet.Reader) {
	me, now := s.player, s.srv.now()
	slot, id := p.ReadShort(), p.ReadInt()
	if isHitNumbers(id) { // put on and taken off as clothes are: no wait between two
		s.useHitNumbers(slot, id)
		return
	}
	if now.Sub(me.lastCashItem) < cashItemCooldown {
		s.tell(chat.NoticePopup, "You have used a cash item recently. Wait a moment, then try again.")
		s.enableActions()
		return
	}
	me.lastCashItem = now
	inv := me.Char.Inventory(character.InventoryCash)
	it := inv.Item(slot)
	if it == nil || it.ItemID != id {
		it = inv.FindByID(id)
	}
	if it == nil || it.Quantity < 1 || s.srv.book() == nil {
		s.enableActions()
		return
	}
	if s.useBeautyCoupon(id) {
		return
	}
	used := false
	switch id / 10000 {
	case 504:
		used = s.teleportRock(id, p)
	case 505: // AP and SP resets
		if me.Char.HP > 0 {
			if id > itemAPReset {
				used = s.spReset(p)
			} else {
				used = s.apReset(p)
			}
		}
	case 506:
		if id == itemIncubator {
			used = s.incubate(p)
		} else {
			used = s.markItem(id, p)
		}
	case 507:
		used = s.megaphone(id, p)
	case 508:
		used = s.flyKite(id, p.ReadLengthPrefixedString())
	case 509:
		used = s.sendCashNote(p)
	case 510:
		w := packet.NewOpcodeWriter(opcodes.Send_PLAY_JUKEBOX)
		w.WriteInt(id)
		w.WriteMapleString(me.Char.Name)
		s.toMap(w)
		used = true
	case 512:
		used = s.weather(id, p)
	case 517:
		used = s.renamePet(p.ReadLengthPrefixedString())
	case 520:
		if mesos := s.srv.book().use(id).meso; mesos > 0 {
			s.addMeso(mesos, false, false)
			w := packet.NewOpcodeWriter(opcodes.Send_LUCKSACK_FAIL) // mesoBagUsed
			w.WriteInt(mesos)
			defer s.send(w)
			used = true
		}
	case 523: // the Owl of Minerva
		used = s.searchShops(p.ReadInt())
	case 524:
		used = s.feedCashFood(id)
	case 530:
		// Java takes the card whatever its effect did.
		if s.applyItem(s.srv.book().use(id).effect) {
			s.useItemBuff(id)
		}
		used = true
	case 533: // quick delivery: the ticket goes when a parcel does
		s.send(dueyMsg(dueyQuickOpen))
	case 537: // which is never used up
		s.writeChalkboard(p.ReadLengthPrefixedString())
	case 539:
		s.avatarMegaphone(id, p)
		used = true
	case 540:
		used = s.cancelTransfer(id, p)
	case 543:
		used = s.mapleLife(id, p)
	case 545:
		if me.shop == nil {
			if sh := s.srv.shop(travelStore, false); sh != nil {
				s.openShop(sh)
				used = true
			}
		}
	case 550: // Java does nothing for one that extends an expiration
	case 552:
		used = s.allowTrade(p)
	case 557:
		used = s.hammer(p)
	case 561:
		used = s.vegasSpell(id, p)
	default:
		s.log.Info("a cash item that can't be used yet", "character", me.Char.ID, "item", id)
		s.tell(chat.NoticePinkText, "This item can't be used yet.")
	}
	if used {
		s.take(inv, it, 1, true)
	}
	s.enableActions()
}

// teleportRock takes the player to a map, or with a better rock to another player on the
// channel, and reports whether it did.
// Port of teleportRock in UseCashItemHandler.java.
func (s *session) teleportRock(id int32, p *packet.Reader) bool {
	const illegal = "Either the player could not be found or you were trying to teleport to an illegal location."
	refuse := func(why string) bool {
		s.tell(chat.NoticePopup, why)
		return false
	}
	allows := func(m *gamemap.Map) bool {
		return m != nil && !m.HasFieldLimit(gamemap.FieldLimitCannotVIPRock) &&
			(m.ForcedReturnMap == gamemap.MapIDNone || isMapleIsland(int32(m.ID)))
	}
	me, anywhere := s.player, id/1000 >= 5041
	to, instance, choose := int32(0), int32(0), randomSpawnPoint // a map by its id is the channel's
	why := illegal
	if byName := p.ReadSignedByte() == 1; !byName {
		to = p.ReadInt()
		if !anywhere && to/100000000 != me.Map.ID()/100000000 {
			return refuse("You cannot teleport between continents with this teleport rock.")
		}
	} else {
		name := p.ReadLengthPrefixedString()
		if !anywhere && id/10000 == 504 { // a plain one of the cash shop goes to maps only
			return refuse(illegal)
		}
		o := s.srv.memberNamed(s.world, s.channel, name)
		if o == nil {
			return refuse("Player could not be found in this channel.")
		}
		if o.gmLevel.Load() > 1 && o.gmLevel.Load() > me.Char.GMLevel {
			return refuse(illegal)
		}
		v := o.now.Load()
		to, instance, why = v.mapID, v.instance, "You cannot teleport to this map."
		choose = closestSpawn(v.position)
	}
	m, err := s.srv.maps.Map(to)
	if err != nil || !allows(mapData(m)) {
		return refuse(why)
	}
	if err := s.forceChangeMap(to, instance, choose); err != nil {
		s.log.Warn("a teleport rock leads nowhere", "map", to, "err", err)
		return refuse(why)
	}
	return true
}

// Port of constants/id/MapId.java isMapleIsland.
func isMapleIsland(id int32) bool { return id >= 0 && id <= 2000001 }

// memberNamed returns the player with a name on a channel, or nil.
func (srv *Server) memberNamed(world, channel int, name string) *member {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, m := range srv.players {
		if m.world == world && m.channel == channel && strings.EqualFold(m.name, name) {
			return m
		}
	}
	return nil
}

// markItem writes the player's name on what it wears, or seals an item.
func (s *session) markItem(id int32, p *packet.Reader) bool {
	c := s.player.Char
	var it *character.Item
	if id == itemNameTag {
		if it = c.Inventory(character.InventoryEquipped).Item(p.ReadShort()); it == nil {
			return false
		}
		it.Owner = c.Name
	} else {
		days, isLock := sealDays[id]
		if !isLock {
			return false
		}
		if it = s.pointedAt(p); it == nil || it.Expiration > -1 && it.Flag&character.FlagLock == 0 {
			return false // an item that expires would last longer
		}
		it.Flag |= character.FlagLock
		if days > 0 {
			from := it.Expiration
			if from < 0 {
				from = s.srv.now().UnixMilli()
			}
			it.Expiration = from + days*(24*time.Hour).Milliseconds()
		}
	}
	s.refresh(it)
	return true
}

// incubate takes the egg that is pointed at, and reports whether the incubator goes too.
// Java asks for an amount of its prizes that is always none, so nothing is given.
// Port of the incubator of UseCashItemHandler.java and getIncubatedItem.
func (s *session) incubate(p *packet.Reader) bool {
	inv, slot := s.tab(int8(p.ReadInt())), int16(p.ReadInt())
	if inv == nil {
		return false
	}
	egg := inv.Item(slot)
	if egg == nil || s.player.Char.Inventory(character.InventoryCash).IsFull(0) {
		return false
	}
	s.take(inv, egg, 1, false)
	return true
}

// pointedAt reads an inventory and a slot, and returns the item there or nil.
func (s *session) pointedAt(p *packet.Reader) *character.Item {
	inv, slot := s.tab(int8(p.ReadInt())), int16(p.ReadInt())
	if inv == nil {
		return nil
	}
	return inv.Item(slot)
}

// megaphone shouts to the channel or to the world.
func (s *session) megaphone(id int32, p *packet.Reader) bool {
	c := s.player.Char
	name := c.Name + " : "
	if medal := c.Inventory(character.InventoryEquipped).Item(slotMedal); medal != nil {
		name = "<" + s.srv.book().name(medal.ItemID) + "> " + name
	}
	channel := 0 // all of them
	var w *packet.Writer
	switch id / 1000 % 10 {
	case 5:
		return s.mapleTV(id, name, p)
	case 1:
		if c.Level < 10 {
			s.tell(chat.NoticePopup, "You may not use this until you're level 10.")
			return false
		}
		channel = s.channel
		w = chat.ServerNotice(chat.NoticeMegaphone, name+p.ReadLengthPrefixedString())
	case 2:
		text := p.ReadLengthPrefixedString()
		w = chat.ServerMessage(chat.NoticeSuperMega, s.channel, name+text, false, p.ReadSignedByte() != 0, 0)
	case 6: // with an item to look at. Port of tools/PacketCreator.java itemMegaphone.
		text, ear := p.ReadLengthPrefixedString(), p.ReadSignedByte() == 1
		var it *character.Item
		if p.ReadSignedByte() == 1 {
			kind, slot := p.ReadInt(), int16(p.ReadInt())
			inv := c.Inventory(character.InventoryType(int8(kind)))
			if inv == nil || inv.Item(slot) == nil {
				return false
			}
			it = inv.Item(slot)
		}
		w = packet.NewOpcodeWriter(opcodes.Send_SERVERMESSAGE)
		w.WriteByteInt(8)
		w.WriteMapleString(name + text)
		w.WriteByteInt(s.channel - 1)
		w.WriteBool(ear)
		if it == nil {
			w.WriteByteInt(0)
		} else {
			w.WriteByteInt(int(it.Position))
			s.srv.addItemDetails(w, s.player, it)
		}
	case 7: // three lines. Port of tools/PacketCreator.java getMultiMegaphone.
		n := int(p.ReadSignedByte())
		if n < 1 || n > 3 {
			return false
		}
		w = packet.NewOpcodeWriter(opcodes.Send_SERVERMESSAGE)
		w.WriteByteInt(0x0A)
		for i := range n {
			w.WriteMapleString(name + p.ReadLengthPrefixedString())
			if i == 0 {
				w.WriteByteInt(n)
			}
		}
		w.WriteByteInt(s.channel - 1)
		w.WriteBool(p.ReadSignedByte() == 1)
	default: // Java uses up the others, the heart and skull megaphones too, and says nothing
		return true
	}
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	for _, m := range s.srv.players {
		if m.world == s.world && (channel == 0 || m.channel == channel) {
			m.send(w)
		}
	}
	return true
}

func (s *session) renamePet(name string) bool {
	const longest = 13 // of the column
	pet := s.player.Pets[0]
	if pet == nil || name == "" || len(name) > longest {
		return false
	}
	pet.Name = name
	s.savePet(pet)
	if it := s.petItem(pet); it != nil {
		s.refresh(it)
	}
	s.srv.publish(s.player)
	w := packet.NewOpcodeWriter(opcodes.Send_PET_NAMECHANGE)
	w.WriteInt(s.player.Char.ID)
	w.WriteByteInt(0)
	w.WriteMapleString(name)
	w.WriteByteInt(0)
	s.toMap(w)
	return true
}

// feedCashFood feeds the first pet that eats it.
// Port of the 524 of UseCashItemHandler.java and of client/inventory/Pet.java canConsume.
func (s *session) feedCashFood(id int32) bool {
	use := s.srv.book().use(id)
	for i, pet := range s.player.Pets {
		if pet == nil {
			break
		}
		for _, eats := range use.pets {
			if eats == pet.ItemID {
				s.feedPet(i, use.tameness, 100, true)
				return true
			}
		}
	}
	return false
}

func (s *session) writeChalkboard(text string) {
	me := s.player
	if isFreeMarketRoom(me.Map.ID()) {
		s.tell(chat.NoticePinkText, "You cannot use the chalkboard here.")
		return
	}
	me.chat.chalkboard = text
	s.srv.publish(me)
	s.toMap(chat.Chalkboard(me.Char.ID, text, false))
}

// allowTrade lets an item be traded once, with the Scissors of Karma.
// Port of client/inventory/manipulator/KarmaManipulator.java setKarmaFlag.
func (s *session) allowTrade(p *packet.Reader) bool {
	it := s.pointedAt(p)
	if it == nil || hasKarma(it) || !s.srv.book().use(it.ItemID).karma {
		return false
	}
	it.Flag = it.Flag&^character.FlagUntradeable | karmaFlag(it)
	s.refresh(it)
	return true
}

// hammer gives equipment another upgrade slot, twice at most.
func (s *session) hammer(p *packet.Reader) bool {
	p.Skip(4)
	it := s.player.Char.Inventory(character.InventoryEquip).Item(int16(p.ReadInt()))
	hammers := s.player.Char.Inventory(character.InventoryCash).FindByID(itemViciousHammer)
	if it == nil || it.Equip == nil || it.Equip.Vicious >= 2 || hammers == nil {
		return false
	}
	it.Equip.Vicious++
	it.Equip.UpgradeSlots++
	w := packet.NewOpcodeWriter(opcodes.Send_VICIOUS_HAMMER) // sendHammerData
	w.WriteByteInt(0x39)
	w.WriteInt(0)
	w.WriteInt(int32(it.Equip.Vicious))
	s.send(w)
	s.refresh(it)
	return true
}

// vegasSpell uses a scroll with a better chance. The client shows the outcome before the
// equipment changes. Unlike Java it takes only a scroll that fits.
func (s *session) vegasSpell(id int32, p *packet.Reader) bool {
	c := s.player.Char
	if p.ReadInt() != 1 {
		return false
	}
	bag, use := c.Inventory(character.InventoryEquip), c.Inventory(character.InventoryUse)
	it := bag.Item(int16(int8(p.ReadInt())))
	if p.ReadInt() != 2 {
		return false
	}
	scroll := use.Item(int16(int8(p.ReadInt())))
	if it == nil || it.Equip == nil || scroll == nil || scroll.ItemID/10000 != 204 {
		return false
	}
	if it.Equip.UpgradeSlots < 1 || !s.srv.book().takesScroll(it, scroll.ItemID) {
		s.send(s.srv.inventoryChange(s.player, true, nil))
		return false
	}
	show := func(op int) {
		w := packet.NewOpcodeWriter(opcodes.Send_VEGA_SCROLL)
		w.WriteByteInt(op)
		s.send(w)
	}
	show(0x40)
	result := s.scroll(it, scroll.ItemID, false, id)
	if result == scrollCursed { // Java fails here
		result = scrollFailed
	}
	if result == scrollWorked {
		show(0x41)
	} else {
		show(0x43)
	}
	s.take(use, scroll, 1, false)
	s.player.unsaved = true
	s.player.cashShopBlocked = true
	time.AfterFunc(vegaDelay, func() {
		s.post(func(p *Player) {
			p.cashShopBlocked = false
			if p.Char.Inventory(character.InventoryEquip).Item(it.Position) == it {
				s.refresh(it)
			}
			s.toMap(scrollEffect(p.Char.ID, result, false, false))
			s.enableActions()
		})
	})
	return true
}
