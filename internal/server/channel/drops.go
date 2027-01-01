package channel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Items and mesos on the ground: what monsters drop, what players drop, and picking it up.
//
// Everyone on a map sees all of it, but for quest items, which only those see who need them.
//
// Parties are in partydrops.go, what raises drops in droprates.go.
//
// Not ported: the cards' buffs that raise what drops, as nothing gives them yet, and the
// scripts of items that run when they are picked up.

const (
	ownedFor    = 15 * time.Second       // by whoever killed the monster
	pickupAfter = 400 * time.Millisecond // so that one can't take what is still falling

	// How far one can be from what one picks up.
	pickupReachX = 800
	pickupReachY = 600

	mostMesoDrop, leastMesoDrop = 50000, 10

	askForQuests = 2 * time.Second // how long to wait for what the others need

	itemNXCard100 = 4031865
	itemNXCard250 = 4031866
)

// The kinds of drops, by who may take them.
const (
	dropOwned     = 0 // at first only the owner
	dropParty     = 1 // at first only the owner's party; the number of dropGone
	dropGone      = 1 // nobody: it vanishes as it falls
	dropFree      = 2
	dropExploding = 3 // free, and spread further
)

// How a drop comes to be seen.
const (
	dropFalls    = 1
	dropLies     = 2
	dropVanishes = 3
	dropMoves    = 0
)

// drop is something on the ground. Port of server/maps/MapItem.java.
//
// Server.mu guards it, but the item itself belongs to who is taking it.
type drop struct {
	oid      int32
	item     *character.Item // nil for mesos
	id       int32           // of the item, or how many mesos
	expires  int64           // the item, not the drop
	at       packet.Point
	dropper  int32 // the object it comes from
	owner    int32
	party    int32 // of the owner, 0 or less for none
	kind     int
	byPlayer bool
	quest    int32 // only for those who need it for this one; 0 or less for none
	since    time.Time
	taken    bool // someone is putting it in its inventory
}

func (d *drop) free(now time.Time) bool {
	return d.kind >= dropFree || d.freeAfterTime(now)
}

// freeAfterTime is MapItem.java hasExpiredOwnershipTime.
func (d *drop) freeAfterTime(now time.Time) bool { return now.Sub(d.since) >= ownedFor }

// newDrop makes a drop that is on no map yet. Port of the constructors of
// server/maps/MapItem.java.
func newDrop(it *character.Item, mesos int32, owner int32, now time.Time) *drop {
	d := &drop{item: it, id: mesos, owner: owner, since: now}
	if it != nil {
		d.id, d.expires = it.ItemID, it.Expiration
	}
	return d
}

func (f *field) drop(oid int32) *drop {
	for _, d := range f.drops {
		if d.oid == oid {
			return d
		}
	}
	return nil
}

// addDrop puts a drop on the ground and shows it to all who may see it. from is where it
// falls from. If there are too many the oldest goes. srv.mu must be held.
// Port of server/maps/MapleMap.java spawnDrop, spawnMesoDrop and instantiateItemDrop.
func (srv *Server) addDrop(f *field, d *drop, from packet.Point, delay int16) {
	for len(f.drops) >= srv.cfg.game().ItemLimitOnMap {
		i := slices.IndexFunc(f.drops, func(o *drop) bool { return !o.taken })
		if i < 0 {
			break
		}
		srv.removeDrop(f, f.drops[i], dropRemoved(f.drops[i].oid, 0, 0))
	}
	f.lastID++
	d.oid = f.lastID
	f.drops = append(f.drops, d)
	if owner := srv.player(f.key.world, d.owner); owner != nil && d.party <= 0 {
		d.party = owner.party.Load()
	}
	srv.onField(f.key, func(o *member, _ *view) { srv.showDrop(o, f, d, dropFalls, from, delay) })
	srv.feedReactors(f, d)
}

// showDrop shows a drop to someone on its map. srv.mu must be held.
//
// Whether a quest needs it is for the player's own session to say, and takes game data.
func (srv *Server) showDrop(o *member, f *field, d *drop, how int, from packet.Point, delay int16) {
	if d.quest <= 0 {
		o.send(dropShown(d, o, how, from, delay, srv.now()))
		return
	}
	o.session.post(func(p *Player) {
		if !p.session.needs(d.quest, d.id) {
			return
		}
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if p.field() == f.key && f.drop(d.oid) == d { // both may be gone by now
			p.send(dropShown(d, o, how, from, delay, srv.now()))
		}
	})
}

// showDrops shows a player who entered a map what lies there. srv.mu must be held.
// Port of server/maps/MapItem.java sendSpawnData.
func (srv *Server) showDrops(p *Player) {
	if f := srv.fields[p.field()]; f != nil {
		for _, d := range f.drops {
			srv.showDrop(p.member, f, d, dropLies, packet.Point{}, 0)
		}
	}
}

// removeDrop takes a drop off the map and tells everyone how. srv.mu must be held.
// Port of server/maps/MapleMap.java pickItemDrop.
func (srv *Server) removeDrop(f *field, d *drop, how *packet.Writer) {
	f.drops = slices.DeleteFunc(f.drops, func(o *drop) bool { return o == d })
	srv.onField(f.key, func(o *member, _ *view) { o.send(how) })
}

// expireDrops takes away what has been lying there for too long. srv.mu must be held.
// Port of server/maps/MapleMap.java makeDisappearExpiredItemDrops.
func (srv *Server) expireDrops(f *field) {
	if f.land != nil && f.land.Everlast {
		return
	}
	now, life := srv.now(), time.Duration(srv.cfg.game().ItemExpireTime)*time.Millisecond
	for _, d := range slices.Clone(f.drops) {
		if !d.taken && now.Sub(d.since) > life {
			srv.removeDrop(f, d, dropRemoved(d.oid, 0, 0))
		}
	}
}

// landing returns where something that falls at a place comes to lie, or else at another.
func (f *field) landing(at, or packet.Point) packet.Point {
	to := f.land.CalcDropPos(data.Point{X: int(at.X), Y: int(at.Y)}, data.Point{X: int(or.X), Y: int(or.Y)})
	return packet.Point{X: int32(to.X), Y: int32(to.Y)}
}

// Port of tools/PacketCreator.java dropItemFromMapObject.
func dropShown(d *drop, viewer *member, how int, from packet.Point, delay int16, now time.Time) *packet.Writer {
	kind := d.kind
	// MapItem.java hasClientsideOwnership.
	if kind < dropExploding && (d.owner == viewer.id || d.party > 0 && d.party == viewer.party.Load() || d.freeAfterTime(now)) {
		kind = dropFree
	}
	w := packet.NewOpcodeWriter(opcodes.Send_DROP_ITEM_FROM_MAPOBJECT)
	w.WriteByteInt(how)
	w.WriteInt(d.oid)
	w.WriteBool(d.item == nil)
	w.WriteInt(d.id)
	w.WriteInt(d.clientOwner())
	w.WriteByteInt(kind)
	w.WritePos(d.at)
	w.WriteInt(d.dropper)
	if how != dropLies {
		w.WritePos(from)
		w.WriteShort(int(delay))
	}
	if d.item != nil {
		w.WriteLong(fileTime(d.expires))
	}
	w.WriteBool(!d.byPlayer)
	return w
}

// dropRemoved is the port of tools/PacketCreator.java removeItemFromMap: 0 is that it
// expired, 2 that a character took it.
func dropRemoved(oid int32, how int, characterID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_REMOVE_ITEM_FROM_MAP)
	w.WriteByteInt(how)
	w.WriteInt(oid)
	if how >= 2 {
		w.WriteInt(characterID)
	}
	return w
}

// What players drop.

// mayDrop reports whether the player's rank allows it to drop things, and tells it if not.
func (s *session) mayDrop(what string) bool {
	c := s.player.Char
	if c.IsGM() && c.GMLevel < s.srv.cfg.game().MinGMLevelToDrop {
		s.tell(chat.NoticePinkText, "You cannot drop "+what+" at your GM level.")
		return false
	}
	return true
}

// dropItem drops an item, a part of a stack or, with a slot below 0, worn equipment. What may
// not be traded vanishes.
// Port of client/inventory/manipulator/InventoryManipulator.java drop.
func (s *session) dropItem(inv *character.Inventory, slot, quantity int16) {
	if slot < 0 {
		inv = s.player.Char.Inventory(character.InventoryEquipped)
	}
	var it *character.Item
	if inv != nil {
		it = inv.Item(slot)
	}
	stars := it != nil && character.IsRechargeable(it.ItemID)
	if it == nil || !s.mayDrop("items") || quantity < 0 || !stars && (quantity == 0 || quantity > it.Quantity) || !s.onGround() {
		s.enableActions()
		return
	}
	gone := it
	if quantity < it.Quantity && !stars {
		gone = it.Copy()
		gone.Quantity = quantity
		it.Quantity -= quantity
		s.sendChanges(change(inventoryQuantity, it, 0))
	} else {
		s.putAwayPet(it)
		s.player.wearRing(it, false)
		inv.RemoveSlot(slot)
		s.sendChanges(change(inventoryRemove, it, 0))
		if slot < 0 {
			s.equipChanged()
		}
	}
	s.throw(newDrop(gone, 0, s.player.Char.ID, s.srv.now()), s.vanishes(gone))
	if gone.ItemID == ariantJewel { // Java counts what is left as dropped
		s.updateAriantScore(int32(s.player.Char.Inventory(character.InventoryEtc).CountByID(ariantJewel)))
	}
}

// vanishes is the port of isDisappearingItemDrop in InventoryManipulator.java.
func (s *session) vanishes(it *character.Item) bool {
	return s.srv.book().use(it.ItemID).dropRestricted || s.srv.isCash(it.ItemID) || s.srv.isUntradeable(it) ||
		slices.Contains(weddingRings, it.ItemID)
}

// handleMesoDrop drops mesos, or takes them as bait, see fishing.go.
// Port of net/server/channel/handlers/MesoDropHandler.java.
func (s *session) handleMesoDrop(p *packet.Reader) {
	p.Skip(4)
	mesos, c := p.ReadInt(), s.player.Char
	if c.HP <= 0 || !s.mayDrop("mesos") || mesos > c.Meso || mesos < leastMesoDrop || mesos > mostMesoDrop || !s.onGround() {
		s.enableActions()
		return
	}
	s.addMeso(-mesos, false, true)
	s.throw(newDrop(nil, mesos, c.ID, s.srv.now()), s.attemptCatchFish(mesos))
}

// onGround reports whether the player's map can hold drops.
func (s *session) onGround() bool {
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	return s.srv.fields[s.player.field()] != nil
}

// throw puts something from the player on the ground, unless it vanishes there.
// Port of server/maps/MapleMap.java spawnItemDrop, spawnMesoDrop and disappearingItemDrop.
func (s *session) throw(d *drop, vanishes bool) {
	srv, me := s.srv, s.player
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f := srv.fields[me.field()]
	if f == nil {
		return
	}
	d.dropper, d.at = me.Char.ID, f.landing(me.Position, me.Position)
	if vanishes || d.item != nil && f.land.HasFieldLimit(gamemap.FieldLimitDropLimit) {
		d.kind = dropGone
		f.lastID++
		d.oid = f.lastID
		srv.onField(f.key, func(o *member, _ *view) { o.send(dropShown(d, o, dropVanishes, me.Position, 0, srv.now())) })
		return
	}
	d.kind, d.byPlayer = dropFree, true
	srv.addDrop(f, d, me.Position, 0)
	if d.item != nil {
		srv.onField(f.key, func(o *member, _ *view) { o.send(dropShown(d, o, dropMoves, me.Position, 0, srv.now())) })
	}
}

// Picking up.

// handlePickup picks up what lies near the player.
//
// Nobody else can have it from when it is marked as taken until it is in the inventory, or
// is left where it was. Java holds the drop's lock for that long.
//
// Port of net/server/channel/handlers/ItemPickupHandler.java and client/Character.java
// pickupItem.
func (s *session) handlePickup(p *packet.Reader) {
	defer s.enableActions()
	p.Skip(4 + 1 + 4)
	oid := p.ReadInt()
	if s.srv.book() != nil {
		s.pickUpDrop(oid, true)
	}
}

// pickUpDrop takes a drop off the player's map, if it may have it. reach says whether it
// must be near, as for a player's own hands.
func (s *session) pickUpDrop(oid int32, reach bool) {
	srv, me := s.srv, s.player
	key := me.field()
	members := srv.party(me.Char.ID)
	party := srv.partyOf(me.Char.ID)
	var d *drop
	unavailable := false
	func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		f := srv.fields[key]
		if f == nil {
			return
		}
		found, now := f.drop(oid), srv.now()
		if found == nil {
			return
		}
		if dx, dy := me.Position.X-found.at.X, me.Position.Y-found.at.Y; reach && (max(dx, -dx) > pickupReachX || max(dy, -dy) > pickupReachY) {
			s.log.Warn("tried to pick up something too far away", "character", me.Char.ID, "map", key.mapID, "at", me.Position, "drop", found.at)
			return
		}
		if now.Sub(found.since) < pickupAfter || !found.claim(me.Char.ID, party, members, found.free(now)) {
			return
		}
		if unavailable = found.taken; !unavailable {
			d, found.taken = found, true
		}
	}()
	if unavailable {
		s.send(inventoryStatus(0xFE))
	}
	if d == nil {
		return
	}

	got := false
	defer func() { // even if something fails
		srv.mu.Lock()
		defer srv.mu.Unlock()
		d.taken = false
		if f := srv.fields[key]; got && f != nil {
			srv.removeDrop(f, d, dropRemoved(d.oid, 2, me.Char.ID))
		}
	}()
	got = s.pickUp(d)
}

// pickUp gives the player a drop, and reports whether it could take it.
func (s *session) pickUp(d *drop) bool {
	it := d.item
	switch {
	case it == nil:
		if !s.mayHave(d) {
			return false
		}
		s.takeMeso(d.id)
		return true
	case d.id == itemNXCard100, d.id == itemNXCard250:
		return s.mayHave(d) && s.takeNX(d.id)
	case s.srv.book().use(d.id).consumeOnPickup:
		if !s.mayHave(d) {
			return false
		}
		s.consumeDrop(d.id)
		return true
	case !s.hasSpace(d.id, it.Quantity, it.Owner):
		s.showFull()
		return false
	}
	if npc, script, runs := s.srv.runsOnPickup(d.id); runs {
		if !s.mayHave(d) {
			return false
		}
		s.runPickedUp(npc, script)
		return true
	}
	took := s.mayHave(d) && s.addFromDrop(it)
	if took && d.id == ariantJewel {
		s.updateAriantScore(0)
	}
	return took
}

// mayHave reports whether the player may take a drop, and tells it if not: one that only a
// quest needs, or someone else's in a few maps.
func (s *session) mayHave(d *drop) bool {
	id := s.player.Map.ID()
	// Happyville's trees and a guild quest's fountain. Port of constants/id/MapId.java
	// isSelfLootableOnly.
	if id >= 209000001 && id <= 209000015 || id >= 990000500 && id <= 990000502 {
		if !d.byPlayer || d.dropper == s.player.Char.ID {
			return true
		}
	} else if s.needs(d.quest, d.id) {
		return true
	}
	s.send(inventoryStatus(0xFE))
	return false
}

// addFromDrop puts an item into the inventory as it is. If only a part of it fits, the rest
// stays in it.
// Port of client/inventory/manipulator/InventoryManipulator.java addFromDrop.
func (s *session) addFromDrop(it *character.Item) bool {
	quantity := it.Quantity
	if !s.putFromDrop(it) {
		return false
	}
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO) // getShowItemGain, not in the chat
	w.WriteShort(0)
	w.WriteInt(it.ItemID)
	w.WriteInt(int32(quantity))
	s.send(w)
	return true
}

// putFromDrop is addFromDrop with show false: the gain is not shown.
func (s *session) putFromDrop(it *character.Item) bool {
	info, t := s.srv.book().itemInfo(it.ItemID), s.npcTalk()
	slotMax := s.slotMax(it.ItemID) // ItemInformationProvider.getSlotMax
	if info.only && s.has(it.ItemID) || it.Equip != nil && it.Quantity != 1 {
		s.send(s.srv.inventoryChange(s.player, true, nil))
		s.send(inventoryStatus(0xFE))
		return false
	}
	switch {
	case it.InventoryType() == character.InventoryEquip:
		if !t.addNew(it) {
			return false
		}
	case character.IsRechargeable(it.ItemID) || it.PetID > -1:
		if !t.addNew(it.Copy()) {
			return false
		}
		s.enableActions()
	default:
		for _, have := range s.player.Char.Inventory(it.InventoryType()).ListByID(it.ItemID) {
			n := min(it.Quantity, slotMax-have.Quantity)
			if n <= 0 || have.Flag != it.Flag || have.Owner != it.Owner {
				continue
			}
			it.Quantity -= n
			have.Quantity += n
			t.changed(inventoryQuantity, have)
		}
		for it.Quantity > 0 && slotMax > 0 {
			more := it.Copy()
			more.Quantity = min(it.Quantity, slotMax)
			if !t.addNew(more) {
				return false
			}
			it.Quantity -= more.Quantity
		}
	}
	return true
}

// takeNX adds what a card is worth to the account, which nobody is told unless
// USE_ANNOUNCE_NX_COUPON_LOOT is on. Java stores it with the next save.
func (s *session) takeNX(card int32) bool {
	store, ok := s.srv.store.(ItemStore)
	if !ok {
		return false
	}
	worth := int32(100)
	if card == itemNXCard250 {
		worth = 250
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := store.AddNX(ctx, s.player.Char.AccountID, worth); err != nil {
		s.log.Error("could not add NX", "account", s.player.Char.AccountID, "err", err)
		return false
	}
	if s.srv.cfg.game().UseAnnounceNxCouponLoot {
		if info, err := economyOf(s.srv).store.AccountEconomy(ctx, s.player.Char.AccountID); err == nil {
			s.showHint(fmt.Sprintf("You have earned #e#b%d NX#k#n. (%d NX)", worth, info.NXCredit), 300)
		}
	}
	return true
}

// addCard is the port of client/MonsterBook.java addCard.
func (s *session) addCard(id int32) {
	const mostOfACard = 5
	me := s.player
	func() {
		shown := packet.NewOpcodeWriter(opcodes.Send_SHOW_FOREIGN_EFFECT)
		shown.WriteInt(me.Char.ID)
		shown.WriteByteInt(effectCard)
		s.srv.mu.Lock()
		defer s.srv.mu.Unlock()
		s.srv.othersOnMap(me, func(o *member, _ *view) { o.send(shown) })
	}()
	i := slices.IndexFunc(me.Cards, func(c MonsterCard) bool { return c.ID == id })
	if i < 0 {
		i = len(me.Cards)
		me.Cards = append(me.Cards, MonsterCard{ID: id})
	}
	card := &me.Cards[i]
	full := card.Level >= mostOfACard
	if !full {
		card.Level++
		me.unsaved = true
	}
	w := packet.NewOpcodeWriter(opcodes.Send_MONSTER_BOOK_SET_CARD)
	w.WriteBool(!full)
	w.WriteInt(id)
	w.WriteInt(min(card.Level, mostOfACard))
	s.send(w)
	if !full {
		s.send(showEffect(effectCard))
	}
}

const effectCard = 0x0D

// Quests.

// wanted returns how many of an item a quest asks for as it stands, and whether it asks.
// done is that the quest has no use for anything.
func (s *session) wanted(quest, item int32) (count int32, asks, done bool) {
	status := int32(0)
	if q := s.player.quest(int16(quest)); q != nil {
		status = q.Status
	}
	if status != 0 && status != questStarted {
		return 0, false, true
	}
	part := atStart
	if status == questStarted {
		part = atEnd
	}
	count, asks = s.srv.book().def(int16(quest)).itemCounts[part][item]
	return count, asks, false
}

// needs reports whether the player needs an item for a quest. One that is under way needs any
// number of what it does not ask for; without a quest one can always have it.
// Port of client/Character.java needQuestItem.
func (s *session) needs(quest, item int32) bool {
	if quest <= 0 {
		return true
	}
	count, asks, done := s.wanted(quest, item)
	if done || !asks {
		return !done && s.player.quest(int16(quest)) != nil && s.player.quest(int16(quest)).Status == questStarted
	}
	inv := s.player.Char.Inventory(character.ItemInventoryType(item))
	return inv != nil && int32(inv.CountByID(item)) < count
}

// lacks reports whether a monster that the player has hurt may drop an item for a quest.
// Port of server/loot/LootManager.java isRelevantDrop.
func (s *session) lacks(quest, item int32) bool {
	count, asks, done := s.wanted(quest, item)
	if done {
		return false
	}
	c, have := s.player.Char, 0
	for _, inv := range c.Inventories() {
		have += inv.CountByID(item)
	}
	if !asks { // before it starts one is enough, and then none is
		q := s.player.quest(int16(quest))
		return have == 0 || q != nil && q.Status == questStarted
	}
	return have == 0 || int32(have) < count
}

// What monsters drop.

// MobDrop is something that a kind of monster can drop. ItemID 0 is mesos.
type MobDrop struct {
	ItemID, Chance int32 // out of a million
	Min, Max       int32
	Quest          int32
}

// GlobalDrop is something that every monster of a continent can drop, or with a negative one
// every monster anywhere.
type GlobalDrop struct {
	MobDrop
	Continent int32
}

// lootTables remembers what monsters and reactors drop. Port of the caches of
// server/life/MonsterInformationProvider.java, and of the one of
// scripting/reactor/ReactorScriptManager.java.
type lootTables struct {
	mobs     onceMap[int32, []MobDrop]
	global   onceMap[struct{}, []GlobalDrop]
	reactors onceMap[int32, []ReactorDrop]
}

// loot is what is left of a dead monster until it has dropped.
type loot struct {
	srv    *Server
	field  *field
	mob    *mob
	at     packet.Point
	owner  int32
	hurtBy []*member // those still on its map
	delay  int16

	looter   *member // the owner
	showdown int32   // the monster's, in percent
	baseRate bool    // no rate applies, as for what friendly monsters are given
	stolen   bool    // it is one thing taken from a living monster, see attackmesos.go

	coupon int32             // the looter's own drop rate: coupon and level, 0 for none
	meso   int32             // its own meso rate, likewise
	cards  map[int32]float32 // by item id, what the looter's cards raise
}

// lootOf returns the loot of a monster that a player has killed. It belongs to who did the
// most damage and is still there. srv.mu must be held.
// Port of the end of killBy in server/life/Monster.java and of its getHighestDamagerId.
func (srv *Server) lootOf(f *field, m *mob, p *Player, delay int16) *loot {
	l := &loot{srv: srv, field: f, mob: m, at: packet.Point{X: m.at.X, Y: m.at.Y}, owner: p.Char.ID, delay: delay,
		looter: p.member, showdown: m.showdown()}
	most, best := int64(0), int32(0)
	for _, h := range m.hurtBy {
		if h.damage > most {
			most, best = h.damage, h.character
		}
	}
	for _, h := range m.hurtBy {
		srv.onField(f.key, func(o *member, _ *view) {
			if o.id == h.character {
				l.hurtBy = append(l.hurtBy, o)
				if o.id == best {
					l.owner, l.looter = o.id, o
				}
			}
		})
	}
	return l
}

// drop has a monster drop what it has. p is the player that is calling, who killed it. It
// may read game data and the database, so srv.mu must not be held.
//
// What is for a quest only drops if someone who hurt the monster lacks it. The others know
// best what they lack, and as they may be asking too, waiting for them is left to a
// goroutine.
//
// Port of server/maps/MapleMap.java dropFromMonster.
func (l *loot) drop(p *Player) {
	srv, book := l.srv, l.srv.book()
	if book == nil || l.field.land == nil {
		return
	}
	table := srv.mobDrops(l.mob.id)
	if len(table) == 0 {
		return
	}
	type answer struct {
		lacks, needs []bool // by row
		mesoUp       int32  // Meso Up, 0 for none
		coupon, meso int32
		cards        map[int32]float32
	}
	answerOf := func(p *Player) (a answer) {
		a.mesoUp, _ = p.buffValue(buffMesoup)
		_, a.meso, a.coupon = p.session.ownRates()
		a.cards = map[int32]float32{}
		for _, d := range table {
			a.cards[d.ItemID] = p.cardRate(d.ItemID)
			a.lacks = append(a.lacks, d.Quest <= 0 || p.session.lacks(d.Quest, d.ItemID))
			a.needs = append(a.needs, p.session.needs(d.Quest, d.ItemID))
		}
		return a
	}
	fall := func(answers map[*member]answer) {
		var rows, visible, hidden []MobDrop
		for i, d := range table {
			// USE_SPAWN_RELEVANT_LOOT off: every row falls, wanted or not
			relevant := d.Quest <= 0 || !srv.cfg.game().UseSpawnRelevantLoot
			mine := false
			for o, a := range answers {
				relevant = relevant || a.lacks[i]
				mine = mine || o.id == l.owner && a.needs[i]
			}
			switch {
			case !relevant:
			case d.ItemID == 0 || !book.itemInfo(d.ItemID).quest:
				rows = append(rows, d)
			case mine || d.Quest <= 0:
				visible = append(visible, d)
			default:
				hidden = append(hidden, d)
			}
		}
		if len(rows)+len(visible)+len(hidden) > 0 {
			mesoUp := int32(0)
			for o, a := range answers {
				if o == l.looter {
					mesoUp, l.coupon, l.meso, l.cards = a.mesoUp, a.coupon, a.meso, a.cards
				}
			}
			l.fall(rows, visible, hidden, mesoUp)
		}
	}
	quests := slices.ContainsFunc(table, func(d MobDrop) bool { return d.Quest > 0 })
	answers := map[*member]answer{p.member: answerOf(p)}
	others := quests && slices.ContainsFunc(l.hurtBy, func(o *member) bool { return o != p.member })
	if !others && l.looter == p.member {
		fall(answers)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), askForQuests)
		defer cancel()
		for _, o := range l.hurtBy {
			if o == p.member || !quests && o != l.looter {
				continue
			}
			if a, err := ask(ctx, o.session, answerOf); err == nil { // else it has just left
				answers[o] = a
			}
		}
		fall(answers)
	}()
}

// fall decides what drops, and puts it on the ground around the monster: the first below it,
// and the others to its right and left in turn.
// Port of server/maps/MapleMap.java dropItemsFromMonsterOnMap and
// dropGlobalItemsFromMonsterOnMap.
func (l *loot) fall(rows, visible, hidden []MobDrop, mesoUp int32) {
	srv, book, info := l.srv, l.srv.book(), l.mob.info
	kind, step := dropOwned, int32(25)
	switch {
	case !info.Explodes && !info.FreeForAll && l.looter.party.Load() > 0:
		kind = dropParty
	case l.stolen: // MapleMap.java dropItemsFromMonster
		if l.looter.party.Load() > 0 {
			kind = dropParty
		}
	case info.Explodes:
		kind, step = dropExploding, 40
	case info.FreeForAll:
		kind = dropFree
	}
	rate := l.dropRate()
	now := srv.now()
	between := func(d MobDrop) int32 { return srv.random(d.Max-d.Min) + d.Min }
	var drops []*drop
	index := int32(1)
	roll := func(table []MobDrop, global bool) {
		for i := len(table) - 1; i > 0; i-- {
			j := srv.random(int32(i) + 1)
			table[i], table[j] = table[j], table[i]
		}
		for _, d := range table {
			chance := d.Chance // what all drop anywhere has no rate
			if !global {
				chance = dropChance(d.Chance, rate, l.cardRate(d.ItemID))
			}
			if srv.random(999999) >= chance || global && d.ItemID == 0 {
				continue
			}
			right := step * ((index + 1) / 2)
			if global {
				right = step * (index + 1) / 2
			}
			at := l.at
			if index%2 == 0 {
				at.X += right
			} else {
				at.X -= step * (index / 2)
			}
			index++
			var made *drop
			if d.ItemID == 0 {
				mesos := between(d)
				if mesos <= 0 {
					continue
				}
				mesos = l.mesoDropped(mesos, mesoUp)
				made = newDrop(nil, mesos, l.owner, now)
			} else {
				it := character.NewItem(d.ItemID, 0, 1)
				if character.ItemInventoryType(d.ItemID) == character.InventoryEquip {
					it = book.newEquip(d.ItemID)
					srv.randomizeStats(it.Equip)
				} else if d.Max != 1 {
					it.Quantity = int16(between(d))
				}
				made = newDrop(it, 0, l.owner, now)
				made.quest = d.Quest
			}
			made.kind, made.dropper, made.at = kind, l.mob.oid, l.field.landing(at, l.at)
			drops = append(drops, made)
		}
	}
	roll(rows, false)
	if !l.stolen {
		roll(srv.globalDrops(l.field.key.mapID), true)
	}
	roll(visible, false)
	roll(hidden, false)

	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, d := range drops {
		srv.addDrop(l.field, d, l.at, l.delay)
	}
}

// mobDrops returns what a monster can drop, in a list of its own. Equipment that can drop
// more than once is in it that often. The customs folder comes before the database.
// Port of server/life/MonsterInformationProvider.java retrieveEffectiveDrop and retrieveDrop.
func (srv *Server) mobDrops(id int32) []MobDrop {
	table := srv.mobDropTable(id)
	all := slices.Clone(table)
	for _, d := range table {
		if character.ItemInventoryType(d.ItemID) == character.InventoryEquip && d.Max > 1 {
			for range srv.random(d.Max-d.Min+1) + d.Min - 1 {
				all = append(all, d)
			}
		}
	}
	return all
}

// mobDropTable is MonsterInformationProvider.java retrieveDrop. It is not to be changed.
func (srv *Server) mobDropTable(id int32) []MobDrop {
	table, err := srv.loot.mobs.get(id, func() ([]MobDrop, error) {
		if custom, ok := srv.book().customDrops(id); ok {
			return custom, nil
		}
		store, ok := srv.store.(ItemStore)
		if !ok {
			return nil, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		return store.MobDrops(ctx, id)
	})
	if err != nil {
		srv.log.Error("could not load what a monster drops", "monster", id, "err", err)
	}
	return table
}

// globalDrops returns what every monster on a map can drop, in a list of its own.
// Port of server/life/MonsterInformationProvider.java getRelevantGlobalDrops.
func (srv *Server) globalDrops(mapID int32) (drops []MobDrop) {
	all, err := srv.loot.global.get(struct{}{}, func() ([]GlobalDrop, error) {
		store, ok := srv.store.(ItemStore)
		if !ok {
			return nil, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		return store.GlobalDrops(ctx)
	})
	if err != nil {
		srv.log.Error("could not load what all monsters drop", "err", err)
	}
	for _, d := range all {
		if d.Continent < 0 || d.Continent == mapID/100000000 {
			drops = append(drops, d.MobDrop)
		}
	}
	return drops
}

// customDrops returns what the customs folder has a monster drop, and whether it says so.
// Port of server/life/CustomDrops.java. Unlike there, a change takes a reload or a restart.
func (b *questBook) customDrops(mobID int32) (drops []MobDrop, ok bool) {
	return customEntries(b.customLoot(&b.custom, "mob-drops.json"), mobID)
}

// customReactorDrops is the same for a reactor: CustomDrops.java ofReactor.
func (b *questBook) customReactorDrops(reactorID int32) (drops []MobDrop, ok bool) {
	return customEntries(b.customLoot(&b.customReactors, "reactor-drops.json"), reactorID)
}

func customEntries(root *data.Node, id int32) (drops []MobDrop, ok bool) {
	if root == nil {
		return nil, false
	}
	n := root.ChildByPath(strconv.Itoa(int(id)))
	if n == nil {
		return nil, false
	}
	for _, c := range n.Children() {
		d := MobDrop{ItemID: intOf(c, "item", 0), Chance: intOf(c, "chance", 0), Quest: intOf(c, "quest", 0)}
		d.Min = max(1, intOf(c, "min", 1))
		d.Max = max(d.Min, intOf(c, "max", d.Min))
		if d.Chance > 0 && d.ItemID >= 0 {
			drops = append(drops, d)
		}
	}
	return drops, true
}

func (b *questBook) customLoot(kept *onceMap[struct{}, *data.Node], name string) *data.Node {
	n, _ := kept.get(struct{}{}, func() (*data.Node, error) {
		if b.customs == "" {
			return nil, nil
		}
		src, err := os.ReadFile(filepath.Join(b.customs, "server", name))
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return data.Parse(src, name)
	})
	return n
}

// MobDrops is the port of the query of server/life/MonsterInformationProvider.java
// retrieveDrop.
func (d *DB) MobDrops(ctx context.Context, mobID int32) (drops []MobDrop, err error) {
	err = d.each(ctx, func(row character.Row) error {
		var m MobDrop
		err := row.Scan(&m.ItemID, &m.Chance, &m.Min, &m.Max, &m.Quest)
		drops = append(drops, m)
		return err
	}, "SELECT itemid, chance, minimum_quantity, maximum_quantity, questid FROM drop_data WHERE dropperid = ?", mobID)
	return drops, err
}

// GlobalDrops is the port of the query of server/life/MonsterInformationProvider.java
// retrieveGlobal.
func (d *DB) GlobalDrops(ctx context.Context) (drops []GlobalDrop, err error) {
	err = d.each(ctx, func(row character.Row) error {
		var g GlobalDrop
		err := row.Scan(&g.ItemID, &g.Chance, &g.Continent, &g.Min, &g.Max, &g.Quest)
		drops = append(drops, g)
		return err
	}, "SELECT itemid, chance, continent, minimum_quantity, maximum_quantity, questid FROM drop_data_global WHERE chance > 0")
	return drops, err
}
