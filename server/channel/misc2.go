package channel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/chat"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
	"github.com/dtmirizzi/voyage-go/net/packet"
	"github.com/dtmirizzi/voyage-go/script"
)

// The second sweep of the long tail: pets that drink and loot, storage, parcels, the guild
// BBS, party search, the Owl of Minerva, the Maker, shops of the admin, the cash shop's
// surprise, field obstacles, the coconut and snowball events, and weddings.
//
// What keeps rows in the database does nothing without one.

// misc2State is what these handlers keep of a player. Its owner's alone, like the Player.
type misc2State struct {
	storage   *script.Storage // loaded when first asked for
	team      int             // in an event
	owlSearch int32           // the item last searched with the Owl
	snowball  time.Time       // its last hit
}

// misc2Hubs has the shared state of each server, as economyHubs does.
var misc2Hubs sync.Map // map[*Server]*misc2Hub

type misc2Hub struct {
	db *sql.DB // nil without a database

	mu          sync.Mutex
	owlSearched map[int]map[int32]int // world, then item: how often
	seekers     map[int32]*partySeeker
	seeking     bool // a party search is scheduled
	coconuts    map[fieldKey]*coconutEvent
	snowballs   map[fieldKey]*snowballEvent
	environment map[fieldKey]map[string]int
	weddings    map[channelKey]*wedding
	recipes     map[int32]makerRecipe
}

func misc2Of(srv *Server) *misc2Hub {
	if v, ok := misc2Hubs.Load(srv); ok {
		return v.(*misc2Hub)
	}
	h := &misc2Hub{
		owlSearched: map[int]map[int32]int{},
		seekers:     map[int32]*partySeeker{},
		coconuts:    map[fieldKey]*coconutEvent{},
		snowballs:   map[fieldKey]*snowballEvent{},
		environment: map[fieldKey]map[string]int{},
		weddings:    map[channelKey]*wedding{},
		recipes:     map[int32]makerRecipe{},
	}
	if db, ok := srv.store.(*DB); ok && db != nil {
		h.db = db.sql
	}
	v, _ := misc2Hubs.LoadOrStore(srv, h)
	return v.(*misc2Hub)
}

// handleMisc2 handles the packets of this sweep.
func (s *session) handleMisc2(ctx context.Context, op opcodes.RecvOpcode, p *packet.Reader) error {
	switch op {
	case opcodes.Recv_PET_AUTO_POT:
		s.handlePetAutoPot(p)
	case opcodes.Recv_PET_LOOT:
		s.handlePetLoot(p)
	case opcodes.Recv_STORAGE:
		s.handleStorage(p)
	case opcodes.Recv_DUEY_ACTION:
		return s.handleDuey(ctx, p)
	case opcodes.Recv_BBS_OPERATION:
		return s.handleBBS(ctx, p)
	case opcodes.Recv_PARTY_SEARCH_START:
		s.handlePartySearchStart(p)
	case opcodes.Recv_PARTY_SEARCH_UPDATE:
		s.handlePartySearchStop()
	case opcodes.Recv_OWL_ACTION:
		s.handleOwlOpen()
	case opcodes.Recv_OWL_WARP:
		return s.handleOwlWarp(p)
	case opcodes.Recv_ADMIN_SHOP:
		s.handleAdminShop(p)
	case opcodes.Recv_MAKER_SKILL:
		return s.handleMaker(ctx, p)
	case opcodes.Recv_CASHSHOP_SURPRISE:
		return s.handleCashSurprise(ctx, p)
	case opcodes.Recv_FIELD_DAMAGE_MOB:
		s.handleFieldDamageMob(p)
	case opcodes.Recv_COCONUT:
		s.handleCoconut(p)
	case opcodes.Recv_SNOWBALL:
		s.handleSnowball(p)
	case opcodes.Recv_WEDDING_ACTION:
		return s.handleWeddingAction(ctx, p)
	case opcodes.Recv_WEDDING_TALK_MORE:
		s.handleWeddingBlessing()
	}
	return nil
}

func (s *session) popup(text string) { s.tell(chat.NoticePopup, text) }

// Pets.

const (
	autopotRatio = 0.99 // PET_AUTOHP_RATIO and PET_AUTOMP_RATIO in config.yaml

	itemMesoMagnet = 1812000
	itemPouch      = 1812001
	itemPetIgnore  = 1812007
)

// handlePetAutoPot drinks as many potions as it takes to fill up, as
// USE_COMPULSORY_AUTOPOT is on.
//
// Port of net/server/channel/handlers/PetAutoPotHandler.java and
// client/processor/action/PetAutopotProcessor.java.
func (s *session) handlePetAutoPot(p *packet.Reader) {
	p.Skip(1 + 8 + 4)
	slot, id := p.ReadShort(), p.ReadInt()
	defer s.enableActions()
	c, book := s.player.Char, s.srv.book()
	inv := c.Inventory(character.InventoryUse)
	it := inv.Item(slot)
	if c.HP <= 0 || book == nil || it == nil || it.ItemID != id {
		return
	}
	e := book.use(id).effect
	maxHP, maxMP := s.player.maxPools()
	wanted := func(flat int16, rate float64, cur, most int32) int {
		gain := float64(flat)
		if gain <= 0 {
			gain = math.Ceil(float64(most) * rate)
		}
		if missing := autopotRatio*float64(most) - float64(cur); gain > 0 && missing > 0 {
			return int(math.Ceil(missing / gain))
		}
		return 0
	}
	count, used := max(wanted(e.hp, e.hpR, c.HP, maxHP), wanted(e.mp, e.mpR, c.MP, maxMP)), 0
	for count > 0 && it != nil {
		n := min(count, int(it.Quantity))
		if n <= 0 {
			break
		}
		s.take(inv, it, int16(n), false)
		count, used = count-n, used+n
		it = inv.FindByID(id) // the next stack, if this one is empty
	}
	for range used {
		s.applyItem(e)
	}
}

// ignores reports whether a pet is told to leave an item alone. math.MaxInt32 is for mesos.
func (p *Player) ignores(item int32) bool {
	if p.Char.Inventory(character.InventoryEquipped).FindByID(itemPetIgnore) == nil {
		return false
	}
	return slices.ContainsFunc(p.Exclusions, func(e PetExclusion) bool { return slices.Contains(e.Items, item) })
}

// handlePetLoot has a pet pick something up.
//
// Java does not look at how far away it is. Here it must be in reach of the pet or its
// owner, as for one's own picking up.
//
// Port of net/server/channel/handlers/PetLootHandler.java and pickupItem in
// client/Character.java.
func (s *session) handlePetLoot(p *packet.Reader) {
	defer s.enableActions()
	srv, me := s.srv, s.player
	index := me.petIndex(p.ReadInt())
	if index < 0 || srv.book() == nil {
		return
	}
	p.Skip(13)
	oid := p.ReadInt()
	pet, key := me.Pets[index], me.field()
	worn := me.Char.Inventory(character.InventoryEquipped)
	near := func(a, b packet.Point) bool {
		return max(a.X-b.X, b.X-a.X) <= pickupReachX && max(a.Y-b.Y, b.Y-a.Y) <= pickupReachY
	}
	var d *drop
	func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		f := srv.fields[key]
		if f == nil {
			return
		}
		found, now := f.drop(oid), srv.now()
		if found == nil || found.taken || now.Sub(found.since) < pickupAfter || found.owner != me.Char.ID && !found.free(now) {
			return
		}
		if !near(me.Position, found.at) && !near(pet.Position, found.at) {
			return
		}
		d, found.taken = found, true
	}()
	if d == nil {
		return
	}
	got := false
	defer func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		d.taken = false
		if f := srv.fields[key]; got && f != nil {
			w := dropRemoved(d.oid, 5, me.Char.ID)
			w.WriteByteInt(index)
			srv.removeDrop(f, d, w)
		}
	}()
	needs, ignored := int32(itemPouch), d.id
	if d.item == nil {
		needs, ignored = itemMesoMagnet, math.MaxInt32
	}
	if worn.FindByID(needs) == nil || me.ignores(ignored) {
		return
	}
	got = s.pickUp(d)
}

// Storage.

// Storage makes npcTalk a script.StorageHost. It returns nil if the storage can't be read,
// and then nothing is shown.
func (t *npcTalk) Storage() *script.Storage { return t.s.storage() }

// storage returns the account's storage, loading it the first time. Once loaded it is saved
// with the character, in the same transaction.
func (s *session) storage() *script.Storage {
	me := s.player
	if me.misc2.storage != nil {
		return me.misc2.storage
	}
	data := script.StorageData{
		WriteItem: func(w *packet.Writer, it *character.Item) { s.srv.addItemDetails(w, me, it) },
		// TODO: info/trunkPut and info/trunkGet of the NPC; these are what Java takes for one without.
		Fees: func(int32) (int32, int32) { return 100, 0 },
	}
	db := misc2Of(s.srv).db
	if db == nil {
		me.misc2.storage = script.NewStorage(0, 4, 0, nil, data)
		return me.misc2.storage
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	storage, err := script.LoadStorage(ctx, db, me.Char.AccountID, int32(me.world), data)
	if err != nil {
		s.log.Error("could not load a storage", "account", me.Char.AccountID, "err", err)
		return nil
	}
	me.misc2.storage = storage
	return storage
}

const (
	storageFull      = 0x11
	storageNoMesos   = 0x0B
	storageNoSpace   = 0x0A
	storageHasUnique = 0x0C
	storageRefused   = 0x12

	minStorageGM = 4 // MINIMUM_GM_LEVEL_TO_USE_STORAGE
)

func (s *session) storageError(code int) {
	w := packet.NewOpcodeWriter(opcodes.Send_STORAGE)
	w.WriteByteInt(code)
	s.send(w)
}

func isWeddingToken(id int32) bool { return id == 4031357 || id == 4031358 }

// handleStorage moves things into and out of the storage whose window is open. Every
// request has exactly one answer.
//
// Port of client/processor/npc/StorageProcessor.java.
func (s *session) handleStorage(p *packet.Reader) {
	me := s.player
	c, mode := me.Char, p.ReadSignedByte()
	if c.Level < 15 {
		s.popup("You may only use the storage once you have reached level 15.")
		s.enableActions()
		return
	}
	storage := me.misc2.storage
	if storage == nil || s.srv.book() == nil { // no window was ever opened
		s.enableActions()
		return
	}
	blocked := c.IsGM() && c.GMLevel < minStorageGM
	if blocked && (mode == 4 || mode == 5 || mode == 7) {
		s.popup("You cannot use the storage as a GM of this level.")
		s.storageError(storageRefused)
		return
	}
	t := s.npcTalk()
	switch mode {
	case 4: // take out
		kind, slot := character.InventoryType(p.ReadSignedByte()), p.ReadSignedByte()
		if slot < 0 || slot > storage.Slots() {
			s.hangUp("a bad storage slot", "slot", slot)
			return
		}
		it := storage.ItemAt(kind, slot)
		fee := storage.TakeOutFee()
		switch {
		case it == nil:
			s.storageError(storageRefused)
		case s.srv.book().itemInfo(it.ItemID).only && s.has(it.ItemID):
			s.storageError(storageHasUnique)
		case c.Meso < fee:
			s.storageError(storageNoMesos)
		case !s.hasSpace(it.ItemID, it.Quantity, it.Owner):
			s.storageError(storageNoSpace)
		case !storage.TakeOut(it):
			s.storageError(storageRefused)
		default:
			me.unsaved = true
			if fee != 0 {
				s.addMeso(-fee, false, false)
			}
			clearKarma(it)
			s.addFromDrop(it.Copy())
			storage.SendTakenOut(t.client, kind)
		}
	case 5: // put in
		slot, id, quantity := p.ReadShort(), p.ReadInt(), p.ReadShort()
		inv := c.Inventory(character.ItemInventoryType(id))
		if inv == nil || slot < 1 || slot > int16(inv.SlotLimit()) {
			s.hangUp("a bad inventory slot to store", "slot", slot)
			return
		}
		fee, it := storage.StoreFee(), inv.Item(slot)
		switch {
		case quantity < 1:
			s.storageError(storageRefused)
		case storage.Full():
			s.storageError(storageFull)
		case c.Meso < fee:
			s.storageError(storageNoMesos)
		case it == nil || it.ItemID != id || it.Quantity < quantity && !character.IsRechargeable(id),
			slices.Contains(weddingRings, id), isWeddingToken(id):
			s.storageError(storageRefused)
		default:
			if character.IsRechargeable(id) {
				quantity = it.Quantity
			}
			stored := it.Copy()
			stored.Quantity = quantity
			clearKarma(stored)
			s.take(inv, it, quantity, false)
			if fee != 0 {
				s.addMeso(-fee, false, false)
			}
			storage.Store(stored)
			me.unsaved = true
			storage.SendStored(t.client, inv.Type())
		}
	case 6: // arrange; Storage has no arrangeItems, so nothing moves
		s.storageError(storageRefused)
		s.enableActions()
	case 7: // mesos: more than 0 takes out
		meso, have, held := int64(p.ReadInt()), int64(storage.Meso()), int64(c.Meso)
		if (meso <= 0 || have < meso) && (meso >= 0 || held < -meso) {
			if meso == 0 {
				s.storageError(storageRefused)
			} else {
				s.storageError(storageNoMesos)
			}
			return
		}
		if have-meso > math.MaxInt32 || held+meso > math.MaxInt32 {
			s.storageError(storageRefused)
			return
		}
		storage.SetMeso(int32(have - meso))
		me.unsaved = true
		s.addMeso(int32(meso), false, false)
		storage.SendMeso(t.client)
	case 8:
		storage.Close()
	}
}

// clearKarma takes away the mark that lets an item be traded once, and makes it
// untradeable again. Port of client/inventory/manipulator/KarmaManipulator.java
// toggleKarmaFlagToUntradeable.
func clearKarma(it *character.Item) {
	if hasKarma(it) {
		it.Flag = it.Flag&^karmaFlag(it) | character.FlagUntradeable
	}
}

// Items kept outside an inventory.

func saveStoreItems(ctx context.Context, tx *sql.Tx, store character.ItemStore, owner int32, items []*character.Item) error {
	if _, err := tx.ExecContext(ctx, character.DeleteItemsSQL(store), store, owner); err != nil {
		return err
	}
	for _, it := range items {
		query, args := character.InsertItemSQL(store, owner, it.InventoryType(), it)
		res, err := tx.ExecContext(ctx, query, args...)
		if err == nil && it.Equip != nil {
			var row int64
			if row, err = res.LastInsertId(); err == nil {
				query, args = character.InsertEquipSQL(int32(row), it.Equip)
				_, err = tx.ExecContext(ctx, query, args...)
			}
		}
		if err != nil {
			return fmt.Errorf("item %d: %w", it.ItemID, err)
		}
	}
	return nil
}

func loadStoreItems(ctx context.Context, db *sql.DB, store character.ItemStore, owner int32) (items []*character.Item, err error) {
	rows, err := db.QueryContext(ctx, character.SelectItemsSQL(store, false), store, owner)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		row, err := character.ScanItemRow(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, row.Item)
	}
	return items, rows.Err()
}

func inTx(ctx context.Context, db *sql.DB, do func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // does nothing after Commit
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Parcels.

// The operations and answers of Duey. Port of client/processor/npc/DueyProcessor.java
// Actions.
const (
	dueyOpen    = 0x00
	dueySend    = 0x02
	dueyClaim   = 0x04
	dueyRemove  = 0x05
	dueyList    = 0x08
	dueyEnable  = 0x09
	dueyNoMesos = 0x0A
	dueyBad     = 0x0B
	dueyNoName  = 0x0C
	dueySameAcc = 0x0D
	dueySent    = 0x12
	dueyUnknown = 0x13
	dueyNoSlots = 0x15
	dueyUnique  = 0x16
	dueyRemoved = 0x17

	itemQuickTicket = 5330000
	minDueyGM       = 4 // MINIMUM_GM_LEVEL_TO_USE_DUEY
)

type parcel struct {
	id    int32
	from  string
	mesos int32
	sent  time.Time
	msg   sql.NullString
	item  *character.Item // nil for only mesos
}

// parcels returns those for a character, or the one with an id if that is not 0.
func (h *misc2Hub) parcels(ctx context.Context, receiver, id int32) (all []parcel, err error) {
	rows, err := h.db.QueryContext(ctx, "SELECT PackageId, SenderName, Mesos, TimeStamp, Message FROM dueypackages "+
		"WHERE ReceiverId = ? AND (? = 0 OR PackageId = ?) ORDER BY PackageId", receiver, id, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var d parcel
		if err := rows.Scan(&d.id, &d.from, &d.mesos, &d.sent, &d.msg); err != nil {
			return nil, err
		}
		all = append(all, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range all {
		items, err := loadStoreItems(ctx, h.db, character.StoreDuey, all[i].id)
		if err != nil {
			return nil, err
		}
		if len(items) > 0 { // there is at most one
			all[i].item = items[0]
		}
	}
	return all, nil
}

// addParcel stores a parcel and its item, both or neither.
func (h *misc2Hub) addParcel(ctx context.Context, to int32, d parcel, quick bool) (id int32, err error) {
	err = inTx(ctx, h.db, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "INSERT INTO dueypackages (ReceiverId, SenderName, Mesos, TimeStamp, Message, Type, Checked) "+
			"VALUES (?, ?, ?, ?, ?, ?, 1)", to, d.from, d.mesos, d.sent, d.msg, quick)
		if err != nil {
			return err
		}
		row, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if id = int32(row); d.item == nil {
			return nil
		}
		return saveStoreItems(ctx, tx, character.StoreDuey, id, []*character.Item{d.item})
	})
	return id, err
}

// removeParcel deletes a character's parcel, and reports whether there was one. Java does
// not ask whose it is.
func (h *misc2Hub) removeParcel(ctx context.Context, receiver, id int32) (found bool, err error) {
	err = inTx(ctx, h.db, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM dueypackages WHERE PackageId = ? AND ReceiverId = ?", id, receiver)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if found = n == 1; !found || err != nil {
			return err
		}
		return saveStoreItems(ctx, tx, character.StoreDuey, id, nil)
	})
	return found, err
}

func dueyMsg(code int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PARCEL)
	w.WriteByteInt(code)
	return w
}

// parcelList is the port of tools/PacketCreator.java sendDuey with operation 8.
func (srv *Server) parcelList(p *Player, all []parcel) *packet.Writer {
	w := dueyMsg(dueyList)
	w.WriteByteInt(0)
	w.WriteByteInt(len(all))
	for _, d := range all {
		w.WriteInt(d.id)
		writePadded(w, d.from, 13)
		w.WriteInt(d.mesos)
		w.WriteLong(fileTime(d.sent.AddDate(0, 1, 0).UnixMilli()))
		w.WriteInt(int32(btoi(d.msg.Valid)))
		writePadded(w, d.msg.String, 200)
		w.WriteByteInt(0)
		w.WriteBool(d.item != nil)
		if d.item != nil {
			srv.addItemDetails(w, p, d.item)
		}
	}
	w.WriteByteInt(0)
	return w
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// dueyFee is the port of server/Trade.java getFee.
func dueyFee(meso int64) int64 {
	switch {
	case meso >= 100000000:
		return meso * 6 / 100
	case meso >= 25000000:
		return meso * 5 / 100
	case meso >= 10000000:
		return meso * 4 / 100
	case meso >= 5000000:
		return meso * 3 / 100
	case meso >= 1000000:
		return meso * 18 / 1000
	case meso >= 100000:
		return meso * 8 / 1000
	}
	return 0
}

// handleDuey opens the parcel window, and sends, claims and removes parcels.
//
// Port of net/server/channel/handlers/DueyHandler.java and
// client/processor/npc/DueyProcessor.java.
func (s *session) handleDuey(ctx context.Context, p *packet.Reader) error {
	me, hub := s.player, misc2Of(s.srv)
	op := p.ReadSignedByte()
	if hub.db == nil || s.srv.book() == nil {
		s.enableActions()
		return nil
	}
	switch op {
	case dueyOpen:
		all, err := hub.parcels(ctx, me.Char.ID, 0)
		if err != nil {
			return err
		}
		s.send(s.srv.parcelList(me, all))
	case dueySend:
		return s.sendParcel(ctx, hub, p)
	case dueyRemove:
		id := p.ReadInt()
		found, err := hub.removeParcel(ctx, me.Char.ID, id)
		if err != nil || !found {
			s.send(dueyMsg(dueyUnknown))
			return err
		}
		s.send(parcelGone(id, true))
	case dueyClaim:
		id := p.ReadInt()
		all, err := hub.parcels(ctx, me.Char.ID, id)
		if err != nil || id == 0 || len(all) != 1 {
			s.send(dueyMsg(dueyUnknown))
			return err
		}
		d := all[0]
		if int64(me.Char.Meso)+int64(d.mesos) > math.MaxInt32 {
			s.send(dueyMsg(dueyUnknown))
			return nil
		}
		if d.item != nil && !s.hasSpace(d.item.ItemID, d.item.Quantity, d.item.Owner) {
			if s.srv.book().itemInfo(d.item.ItemID).only && s.has(d.item.ItemID) {
				s.send(dueyMsg(dueyUnique))
			} else {
				s.send(dueyMsg(dueyNoSlots))
			}
			return nil
		}
		// The parcel goes first: what is gone can't be claimed twice.
		if found, err := hub.removeParcel(ctx, me.Char.ID, id); err != nil || !found {
			s.send(dueyMsg(dueyUnknown))
			return err
		}
		if d.item != nil {
			s.addFromDrop(d.item.Copy())
		}
		if d.mesos != 0 {
			s.addMeso(d.mesos, false, false)
		}
		s.send(parcelGone(id, false))
	}
	return nil
}

// parcelGone is the port of tools/PacketCreator.java removeItemFromDuey.
func parcelGone(id int32, removed bool) *packet.Writer {
	w := dueyMsg(dueyRemoved)
	w.WriteInt(id)
	if removed {
		w.WriteByteInt(3)
	} else {
		w.WriteByteInt(4)
	}
	return w
}

// sendParcel checks all of it before it takes anything. Java takes the mesos and then finds
// out whether the item may be sent, and lets one send a negative number of mesos or items.
func (s *session) sendParcel(ctx context.Context, hub *misc2Hub, p *packet.Reader) error {
	me := s.player
	c := me.Char
	kind, slot, amount := character.InventoryType(p.ReadSignedByte()), p.ReadShort(), p.ReadShort()
	mesos, to, quick := p.ReadInt(), p.ReadLengthPrefixedString(), p.ReadSignedByte() != 0
	d := parcel{from: c.Name, mesos: mesos, sent: s.srv.now()}
	if quick {
		d.msg = sql.NullString{String: p.ReadLengthPrefixedString(), Valid: true}
	}
	answer := func(code int) error {
		s.send(dueyMsg(code))
		return nil
	}
	if c.IsGM() && c.GMLevel < minDueyGM {
		s.tell(chat.NoticePinkText, "You cannot use Duey to send items at your GM level.")
		return answer(dueyBad)
	}
	fee := dueyFee(int64(mesos))
	switch {
	case len(d.msg.String) > 100:
		s.hangUp("a parcel with too long a message")
		return nil
	case !quick:
		fee += 5000
	case !s.has(itemQuickTicket):
		s.hangUp("quick delivery without a ticket")
		return nil
	}
	cost := int64(mesos) + fee
	if mesos < 0 || cost > math.MaxInt32 || kind <= 0 && mesos == 0 || kind > 0 && amount < 1 {
		s.hangUp("a bad parcel", "mesos", mesos, "amount", amount)
		return nil
	}
	if int64(c.Meso) < cost {
		return answer(dueyNoMesos)
	}
	var receiver, account int32
	err := hub.db.QueryRowContext(ctx, "SELECT id, accountid FROM characters WHERE name = ?", to).Scan(&receiver, &account)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return answer(dueyNoName)
	case err != nil:
		return err
	case account == c.AccountID:
		return answer(dueySameAcc)
	}
	var inv *character.Inventory
	var it *character.Item
	taken := amount
	if kind > 0 {
		if inv = s.tab(int8(kind)); inv == nil {
			return answer(dueyBad)
		}
		it = inv.Item(slot)
		if it == nil || it.Quantity < amount || s.srv.isUntradeable(it) || it.PetID > -1 {
			return answer(dueyBad)
		}
		d.item = it.Copy()
		d.item.Quantity = amount
		if character.IsRechargeable(it.ItemID) {
			taken, d.item.Quantity = it.Quantity, it.Quantity
		}
		clearKarma(d.item)
	}
	if _, err := hub.addParcel(ctx, receiver, d, quick); err != nil {
		s.send(dueyMsg(dueyEnable))
		return err
	}
	if quick {
		s.takeByID(character.InventoryCash, itemQuickTicket, 1, false)
	}
	if it != nil {
		s.take(inv, it, taken, false)
	}
	s.addMeso(int32(-cost), false, false)
	s.send(dueyMsg(dueySent))
	s.srv.tellOfParcel(receiver, c.Name, quick)
	return nil
}

// tellOfParcel tells a receiver who is online. Port of showDueyNotification.
func (srv *Server) tellOfParcel(receiver int32, from string, quick bool) {
	w := dueyMsg(0x19)
	w.WriteMapleString(from)
	w.WriteBool(quick)
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, m := range srv.players {
		if m.id == receiver {
			m.send(w)
		}
	}
}

// The guild's bulletin board.

type bbsThread struct {
	id, localID, poster, icon, replies int32
	at                                 int64
	title, text                        string
}

// guildOf returns the player's guild, 0 for none, and its rank in it.
func (s *session) guildOf() (guild, rank int32) {
	hub, id := s.srv.social(), s.player.Char.ID
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if g := hub.guilds[hub.guildByChar[id]]; g != nil {
		if m := g.memberByID(id); m != nil {
			return g.id, int32(m.guildRank)
		}
	}
	return s.player.Char.GuildID, s.player.Char.GuildRank
}

const bbsColumns = "threadid, localthreadid, postercid, icon, replycount, timestamp, name, startpost"

func scanThread(row character.Row) (t bbsThread, err error) {
	err = row.Scan(&t.id, &t.localID, &t.poster, &t.icon, &t.replies, &t.at, &t.title, &t.text)
	return t, err
}

// thread returns a guild's thread, by the number the client knows it by, or nil.
func (h *misc2Hub) thread(ctx context.Context, guild, localID int32) (*bbsThread, error) {
	t, err := scanThread(h.db.QueryRowContext(ctx, "SELECT "+bbsColumns+" FROM bbs_threads WHERE guildid = ? AND localthreadid = ?", guild, localID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// threadList is the port of BBSThreadList in net/server/guild/GuildPackets.java. Thread 0
// is the notice.
func (h *misc2Hub) threadList(ctx context.Context, guild, start int32) (*packet.Writer, error) {
	rows, err := h.db.QueryContext(ctx, "SELECT "+bbsColumns+" FROM bbs_threads WHERE guildid = ? ORDER BY localthreadid DESC", guild)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var all []bbsThread
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_BBS_PACKET)
	w.WriteByteInt(0x06)
	if len(all) == 0 {
		w.WriteByteInt(0)
		w.WriteInt(0)
		w.WriteInt(0)
		return w, nil
	}
	add := func(t bbsThread) {
		w.WriteInt(t.localID)
		w.WriteInt(t.poster)
		w.WriteMapleString(t.title)
		w.WriteLong(fileTime(t.at))
		w.WriteInt(t.icon)
		w.WriteInt(t.replies)
	}
	count := len(all)
	if notice := all[count-1]; notice.localID == 0 {
		w.WriteByteInt(1)
		add(notice)
		count--
	} else {
		w.WriteByteInt(0)
	}
	first := int(start)
	if first < 0 || first >= len(all) {
		first = 0
	}
	n := max(min(10, count-first), 0)
	w.WriteInt(int32(count))
	w.WriteInt(int32(n))
	for _, t := range all[first : first+n] {
		add(t)
	}
	return w, nil
}

// showThread is the port of displayThread in BBSOperationHandler.java and showThread in
// GuildPackets.java.
func (s *session) showThread(ctx context.Context, hub *misc2Hub, guild, localID int32) error {
	t, err := hub.thread(ctx, guild, localID)
	if err != nil || t == nil {
		return err
	}
	rows, err := hub.db.QueryContext(ctx, "SELECT replyid, postercid, timestamp, content FROM bbs_replies WHERE threadid = ? ORDER BY replyid", t.id)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	replies := packet.NewWriter()
	n := int32(0)
	for rows.Next() {
		var id, poster int32
		var at int64
		var text string
		if err := rows.Scan(&id, &poster, &at, &text); err != nil {
			return err
		}
		replies.WriteInt(id)
		replies.WriteInt(poster)
		replies.WriteLong(fileTime(at))
		replies.WriteMapleString(text)
		n++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_BBS_PACKET)
	w.WriteByteInt(0x07)
	w.WriteInt(t.localID)
	w.WriteInt(t.poster)
	w.WriteLong(fileTime(t.at))
	w.WriteMapleString(t.title)
	w.WriteMapleString(t.text)
	w.WriteInt(t.icon)
	w.WriteInt(n)
	w.WriteBytes(replies.Bytes())
	s.send(w)
	return nil
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// handleBBS lists, shows, writes and deletes what is on the guild's board. Those of rank 1
// and 2 may change what others wrote.
//
// Java answers the deletion of a reply with the thread of the reply's thread row, which
// this does too, and lets members delete replies of other guilds; this does not.
//
// Port of net/server/channel/handlers/BBSOperationHandler.java.
func (s *session) handleBBS(ctx context.Context, p *packet.Reader) error {
	me, hub := s.player, misc2Of(s.srv)
	guild, rank := s.guildOf()
	if guild < 1 || hub.db == nil {
		return nil
	}
	boss := rank < 3
	now := s.srv.now().UnixMilli()
	switch p.ReadSignedByte() {
	case 0: // a new thread, or a changed one
		edit, id := p.ReadSignedByte() == 1, int32(0)
		if edit {
			id = p.ReadInt()
		}
		notice := p.ReadSignedByte() == 1
		title, text := cut(p.ReadLengthPrefixedString(), 25), cut(p.ReadLengthPrefixedString(), 600)
		icon := p.ReadInt()
		if icon >= 0x64 && icon <= 0x6a {
			if me.Char.Inventory(character.InventoryCash).FindByID(5290000+icon-0x64) == nil {
				return nil
			}
		} else if icon < 0 || icon > 3 {
			return nil
		}
		if edit {
			if _, err := hub.db.ExecContext(ctx, "UPDATE bbs_threads SET name = ?, timestamp = ?, icon = ?, startpost = ? "+
				"WHERE guildid = ? AND localthreadid = ? AND (postercid = ? OR ?)", title, now, icon, text, guild, id, me.Char.ID, boss); err != nil {
				return err
			}
			return s.showThread(ctx, hub, guild, id)
		}
		if !notice {
			if err := hub.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(localthreadid), 0) + 1 FROM bbs_threads WHERE guildid = ?", guild).Scan(&id); err != nil {
				return err
			}
		}
		if _, err := hub.db.ExecContext(ctx, "INSERT INTO bbs_threads (postercid, name, timestamp, icon, replycount, startpost, guildid, localthreadid) "+
			"VALUES (?, ?, ?, ?, 0, ?, ?, ?)", me.Char.ID, title, now, icon, text, guild, id); err != nil {
			return err
		}
		return s.showThread(ctx, hub, guild, id)
	case 1: // delete a thread
		t, err := hub.thread(ctx, guild, p.ReadInt())
		if err != nil || t == nil || t.poster != me.Char.ID && !boss {
			return err
		}
		return inTx(ctx, hub.db, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "DELETE FROM bbs_replies WHERE threadid = ?", t.id); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "DELETE FROM bbs_threads WHERE threadid = ?", t.id)
			return err
		})
	case 2: // list
		w, err := hub.threadList(ctx, guild, p.ReadInt()*10)
		if err != nil {
			return err
		}
		s.send(w)
	case 3:
		return s.showThread(ctx, hub, guild, p.ReadInt())
	case 4: // reply
		id := p.ReadInt()
		text := cut(p.ReadLengthPrefixedString(), 25)
		t, err := hub.thread(ctx, guild, id)
		if err != nil || t == nil {
			return err
		}
		if err := inTx(ctx, hub.db, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "INSERT INTO bbs_replies (threadid, postercid, timestamp, content) VALUES (?, ?, ?, ?)",
				t.id, me.Char.ID, now, text); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "UPDATE bbs_threads SET replycount = replycount + 1 WHERE threadid = ?", t.id)
			return err
		}); err != nil {
			return err
		}
		return s.showThread(ctx, hub, guild, id)
	case 5: // delete a reply
		p.Skip(4)
		reply := p.ReadInt()
		var poster, thread, local int32
		err := hub.db.QueryRowContext(ctx, "SELECT r.postercid, r.threadid, t.localthreadid FROM bbs_replies r JOIN bbs_threads t USING(threadid) "+
			"WHERE r.replyid = ? AND t.guildid = ?", reply, guild).Scan(&poster, &thread, &local)
		if errors.Is(err, sql.ErrNoRows) || err == nil && poster != me.Char.ID && !boss {
			return nil
		}
		if err != nil {
			return err
		}
		if err := inTx(ctx, hub.db, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "DELETE FROM bbs_replies WHERE replyid = ?", reply); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "UPDATE bbs_threads SET replycount = replycount - 1 WHERE threadid = ?", thread)
			return err
		}); err != nil {
			return err
		}
		return s.showThread(ctx, hub, guild, local)
	}
	return nil
}

// Party search.

const (
	partySearchEvery   = 10 * time.Second // the schedule of PartySearchTask in World.java
	partySearchRetries = 10               // PARTY_SEARCH_REENTRY_LIMIT
)

// partySeeker is a party leader looking for members.
type partySeeker struct {
	id          int32
	name        string
	world       int
	mapID       int32
	low, high   int32
	jobs        []int32
	tries       int
	invited     map[int32]bool
	thisRoundID int32 // who got this round's invitation, 0 for nobody yet
}

// searchJobs are the jobs of the client's check boxes, in order.
// Port of instantiateJobTable in PartySearchCoordinator.java.
var searchJobs = []int32{
	900, 0, 2100, 100, 110, 120, 130, 1100, 200, 210, 220, 230, 1200, 500, 510, 520, 1500,
	400, 410, 420, 1400, 300, 310, 320, 1300, 2200,
}

// searchJob is the port of getPartySearchJob.
func searchJob(job int32) int32 {
	switch {
	case job%1000 == 0: // beginners of all kinds
		return 0
	case job < 600:
		return job / 10 * 10
	case job >= 1000:
		return job / 100 * 100
	}
	return 900
}

// handlePartySearchStart has a leader look for members.
// Port of net/server/channel/handlers/PartySearchStartHandler.java.
func (s *session) handlePartySearchStart(p *packet.Reader) {
	me := s.player
	low, high := p.ReadInt(), p.ReadInt()
	refuse := func(why string) {
		s.popup(why)
		s.enableActions()
	}
	switch {
	case low > high:
		refuse("The min. value is higher than the max!")
		return
	case int64(high)-int64(low) > 30:
		refuse("You can only search for party members within a range of 30 levels.")
		return
	case me.Char.Level < low || me.Char.Level > high:
		refuse("The range of level for search has to include your own level.")
		return
	}
	p.Skip(4) // members
	mask := p.ReadInt()
	social := s.srv.social()
	social.mu.Lock()
	party := social.parties[social.partyByChar[me.Char.ID]]
	leads := party != nil && party.leaderID == me.Char.ID
	social.mu.Unlock()
	if !leads {
		return
	}
	seeker := &partySeeker{
		id: me.Char.ID, name: me.Char.Name, world: me.world, mapID: me.Map.ID(),
		low: low, high: high, invited: map[int32]bool{},
	}
	for i, job := range searchJobs {
		if mask&(1<<i) != 0 {
			seeker.jobs = append(seeker.jobs, job)
		}
	}
	hub := misc2Of(s.srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if hub.seekers[seeker.id] == nil {
		hub.seekers[seeker.id] = seeker
	}
	s.srv.schedulePartySearch(hub)
}

func (s *session) handlePartySearchStop() {
	hub := misc2Of(s.srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	delete(hub.seekers, s.player.Char.ID)
}

// schedulePartySearch runs the search while someone is looking. hub.mu must be held.
func (srv *Server) schedulePartySearch(hub *misc2Hub) {
	if hub.seeking || len(hub.seekers) == 0 {
		return
	}
	hub.seeking = true
	srv.after(partySearchEvery, func() {
		srv.runPartySearch()
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hub.seeking = false
		srv.schedulePartySearch(hub)
	})
}

// runPartySearch asks everyone in a seeker's world whether it wants to join; the first who
// fits gets the invitation. Who has left or whose party is full stops looking.
//
// Port of runPartySearch in net/server/coordinator/partysearch/PartySearchCoordinator.java,
// without its queue of 100 and its second chance after expiring, and with the fallback of
// isInVicinity instead of Etc/MapNeighbors.img.
func (srv *Server) runPartySearch() {
	hub, social := misc2Of(srv), srv.social()
	online := map[int32]*member{}
	var members []*member
	srv.mu.Lock()
	for _, m := range srv.players {
		online[m.id] = m
		members = append(members, m)
	}
	srv.mu.Unlock()

	hub.mu.Lock()
	var round []*partySeeker
	for id, k := range hub.seekers {
		social.mu.Lock()
		party := social.parties[social.partyByChar[id]]
		open := party != nil && party.leaderID == id && len(party.members) < 6
		social.mu.Unlock()
		k.thisRoundID = 0
		if k.tries++; online[id] == nil || !open || k.tries > partySearchRetries {
			delete(hub.seekers, id)
			continue
		}
		round = append(round, k)
	}
	hub.mu.Unlock()

	for _, k := range round {
		for _, m := range members {
			if m.id != k.id && m.world == k.world {
				m.session.post(func(p *Player) { p.session.offerParty(k) })
			}
		}
	}
}

func inVicinity(a, b int32) bool {
	if a/10000000 >= 90 {
		return a/10000000 == b/1000000
	}
	return a/10000000 == b/10000000
}

// offerParty invites the player to a seeker's party if it fits. Its owner calls it.
func (s *session) offerParty(k *partySeeker) {
	me, hub, social := s.player, misc2Of(s.srv), s.srv.social()
	c := me.Char
	if c.Level < k.low || c.Level > k.high || !slices.Contains(k.jobs, searchJob(int32(c.Job))) || !inVicinity(k.mapID, me.Map.ID()) {
		return
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if k.thisRoundID != 0 || k.invited[c.ID] {
		return
	}
	social.mu.Lock()
	defer social.mu.Unlock()
	party := social.parties[social.partyByChar[k.id]]
	if _, busy := social.partyInvites[c.ID]; busy || party == nil || social.partyByChar[c.ID] > 0 {
		return
	}
	social.partyInvites[c.ID] = socialInvite{groupID: party.id, fromID: k.id, fromName: k.name}
	k.thisRoundID, k.invited[c.ID] = c.ID, true
	s.send(partyInvitePacket(party.id, "PS: "+k.name))
}

// The Owl of Minerva.

// owlItems are listed until five different items have been searched for.
// Port of getOwlItems in constants/id/ItemId.java.
var owlItems = []int32{1082002, 2070005, 2070006, 1022047, 1102041, 2044705, 2340000, 2040017, 1092030, 2040804}

// Port of net/server/channel/handlers/UseOwlOfMinervaHandler.java.
func (s *session) handleOwlOpen() {
	hub := misc2Of(s.srv)
	hub.mu.Lock()
	searched := hub.owlSearched[s.player.world]
	list := owlItems
	if len(searched) >= 5 {
		list = nil
		for id := range searched {
			list = append(list, id)
		}
		slices.SortFunc(list, func(a, b int32) int {
			if d := searched[b] - searched[a]; d != 0 {
				return d
			}
			return int(a - b)
		})
		list = list[:min(10, len(list))]
	}
	hub.mu.Unlock()
	w := packet.NewOpcodeWriter(opcodes.Send_SHOP_SCANNER_RESULT)
	w.WriteByteInt(7)
	w.WriteByteInt(len(list))
	for _, id := range list {
		w.WriteInt(id)
	}
	s.send(w)
}

// owlMatch is a bundle of an item for sale.
type owlMatch struct {
	owner, description string
	ownerID, mapID     int32
	channel            int
	bundles, quantity  int16
	price              int32
	item               character.Item
}

const mostOwlMatches = 200 // getAvailableItemBundles in World.java

// shopsSelling returns what the open shops of a world have of an item, cheapest first.
func (srv *Server) shopsSelling(world int, itemID int32) (found []owlMatch) {
	hub := economyOf(srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	add := func(items []*shopItem, m owlMatch, owner *member) {
		if owner == nil || owner.world != world {
			return
		}
		m.channel = owner.channel
		for _, si := range items {
			if si.item.ItemID == itemID && si.bundles > 0 {
				m.bundles, m.quantity, m.price, m.item = si.bundles, si.perBundle, si.price, *si.item
				found = append(found, m)
			}
		}
	}
	for _, sh := range hub.playerShops {
		if sh.open {
			add(sh.items, owlMatch{owner: sh.ownerName, description: sh.description, ownerID: sh.ownerID, mapID: sh.mapID}, sh.ownerMember)
		}
	}
	for _, sh := range hub.hiredMerchants {
		if sh.open {
			add(sh.items, owlMatch{owner: sh.ownerName, description: sh.description, ownerID: sh.ownerID, mapID: sh.mapID}, sh.ownerMember)
		}
	}
	slices.SortStableFunc(found, func(a, b owlMatch) int { return int(a.price) - int(b.price) })
	return found[:min(mostOwlMatches, len(found))]
}

// searchShops is what using the Owl does, and reports whether it found anything: only then
// is it used up. Port of the branch for 523 of UseCashItemHandler.java and of
// tools/PacketCreator.java owlOfMinerva.
func (s *session) searchShops(itemID int32) bool {
	me, hub := s.player, misc2Of(s.srv)
	me.misc2.owlSearch = itemID
	hub.mu.Lock()
	if hub.owlSearched[me.world] == nil {
		hub.owlSearched[me.world] = map[int32]int{}
	}
	hub.owlSearched[me.world][itemID]++
	hub.mu.Unlock()

	found := s.srv.shopsSelling(me.world, itemID)
	kind := character.ItemInventoryType(itemID)
	w := packet.NewOpcodeWriter(opcodes.Send_SHOP_SCANNER_RESULT)
	w.WriteByteInt(6)
	w.WriteInt(0)
	w.WriteInt(itemID)
	w.WriteInt(int32(len(found)))
	for _, m := range found {
		w.WriteMapleString(m.owner)
		w.WriteInt(m.mapID)
		w.WriteMapleString(m.description)
		w.WriteInt(int32(m.bundles))
		w.WriteInt(int32(m.quantity))
		w.WriteInt(m.price)
		w.WriteInt(m.ownerID)
		w.WriteByteInt(m.channel - 1)
		w.WriteByteInt(int(kind))
		if kind == character.InventoryEquip {
			s.srv.addItemDetails(w, me, &m.item)
		}
	}
	s.send(w)
	return len(found) > 0
}

func owlMessage(code int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOP_LINK_RESULT)
	w.WriteByteInt(code)
	return w
}

// handleOwlWarp takes the player to a shop that the Owl found, and into it.
// Port of net/server/channel/handlers/OwlWarpHandler.java.
func (s *session) handleOwlWarp(p *packet.Reader) error {
	me := s.player
	owner, mapID := p.ReadInt(), p.ReadInt()
	if owner == me.Char.ID {
		s.popup("You cannot visit your own shop.")
		return nil
	}
	hub := economyOf(s.srv)
	var shop int32
	var channel int
	exists, sells := false, false
	look := func(objID, at int32, open bool, items []*shopItem, m *member) {
		exists = true
		if at == mapID && slices.ContainsFunc(items, func(si *shopItem) bool { return si.item.ItemID == me.misc2.owlSearch }) {
			sells = true
			if open && m != nil && m.world == me.world {
				shop, channel = objID, m.channel
			}
		}
	}
	hub.mu.Lock()
	if m := hub.merchantByOwner[owner]; m != nil {
		look(m.objID, m.mapID, m.open, m.items, m.ownerMember)
	}
	if sh := hub.playerShopByChar[owner]; sh != nil && sh.ownerID == owner && !sells {
		look(sh.objID, sh.mapID, sh.open, sh.items, sh.ownerMember)
	}
	hub.mu.Unlock()
	switch {
	case !exists:
		s.send(owlMessage(1))
	case !sells:
		s.send(owlMessage(3))
	case shop == 0:
		s.send(owlMessage(18))
	case !isFreeMarketRoom(mapID):
		s.popup(fmt.Sprintf("That shop is currently located outside of the FM area. Current location: Channel %d.", channel))
	case channel != me.channel:
		s.popup(fmt.Sprintf("That shop is currently located in another channel. Current location: Channel %d.", channel))
	default:
		if err := s.changeMap(mapID, randomSpawnPoint); err != nil {
			return err
		}
		visit := packet.NewWriter()
		visit.WriteInt(shop)
		return s.piHandleVisit(hub, packet.NewReader(visit.Bytes()))
	}
	return nil
}

// handleAdminShop answers the window of an NPC's shop of the customs folder, which is not
// ported: no such window can be open here. Java answers a trade only when one is, and the
// client waits for nothing else.
// Port of net/server/channel/handlers/AdminShopHandler.java.
func (s *session) handleAdminShop(p *packet.Reader) {
	s.log.Debug("admin shop without an open window", "character", s.player.Char.ID, "mode", p.ReadSignedByte())
}

// The Maker skill.

const (
	makerCrystal     = 3
	makerDisassemble = 4
)

type itemCount struct{ id, n int32 }

// makerRecipe is what making something takes and gives. Port of MakerItemCreateEntry.
type makerRecipe struct {
	level, makerLevel int32 // level < 0 for no recipe
	cost, stimulant   int32 // stimulant: the item, 0 for none
	need, gain        []itemCount
}

// recipe reads a recipe of the database. Port of getMakerItemEntry.
func (h *misc2Hub) recipe(ctx context.Context, itemID int32) (makerRecipe, error) {
	h.mu.Lock()
	r, ok := h.recipes[itemID]
	h.mu.Unlock()
	if ok || h.db == nil {
		if !ok {
			r.level = -1
		}
		return r, nil
	}
	r = makerRecipe{level: -1}
	var quantity int32
	err := h.db.QueryRowContext(ctx, "SELECT req_level, req_maker_level, req_meso, quantity, catalyst FROM makercreatedata WHERE itemid = ?",
		itemID).Scan(&r.level, &r.makerLevel, &r.cost, &quantity, &r.stimulant)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	r.gain = []itemCount{{itemID, quantity}}
	rows, err := h.db.QueryContext(ctx, "SELECT req_item, count FROM makerrecipedata WHERE itemid = ?", itemID)
	if err != nil {
		return r, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var c itemCount
		if err := rows.Scan(&c.id, &c.n); err != nil {
			return r, err
		}
		r.need = append(r.need, c)
	}
	if err := rows.Err(); err != nil {
		return r, err
	}
	h.mu.Lock()
	h.recipes[itemID] = r
	h.mu.Unlock()
	return r, nil
}

// crystalFor is the Monster Crystal of a level. Port of getCrystalForLevel.
func crystalFor(level int32) int32 {
	return 4260000 + min(max((level-1)/10-4, 0), 8)
}

// makerFee is what a stimulant (reagentLevel 0) or a reagent adds to the price of making
// equipment, with USE_MAKER_FEE_HEURISTICS on. Port of server/maker/MakerItemFactory.java.
func makerFee(itemID, level, reagentLevel int32) float64 {
	// a and b of a*e^(b*level), for a stimulant and for a reagent
	f := [4]float64{4313.581428, 0.03147837094, 4538.650247, 0.0371980303} // weapons
	switch itemID / 10000 {
	case 100:
		f = [4]float64{1145.736246, 0.03336832546, 5592.01613, 0.02914576018}
	case 104:
		f = [4]float64{1770.630579, 0.03359768677, 2955.89017, 0.0339948456}
	case 105:
		f = [4]float64{2117.469118, 0.03355349137, 3405.23441, 0.03413001038}
	case 106:
		f = [4]float64{1442.98837, 0.03444783295, 1774.722181, 0.03854321409}
	case 107:
		f = [4]float64{1218.624674, 0.0342266043, 2115.697484, 0.0354881705}
	case 108:
		f = [4]float64{2129.531152, 0.03421778102, 4684.040894, 0.03166500585}
	case 109:
		f = [4]float64{6312.40136, 0.0237929527, 12014.11296, 0.02185471162}
	}
	if reagentLevel == 0 {
		return f[0] * math.Exp(f[1]*float64(level))
	}
	return f[2] * math.Exp(f[3]*float64(level)) * float64(reagentLevel)
}

func isMakerReagent(id int32) bool { return id/10000 == 425 }

func isWeapon(id int32) bool { return id >= 1302000 && id < 1493000 }

// pickReagents keeps one of each kind of gem, the better one. Attack gems are only for
// weapons. Port of removeOddMakerReagents.
func pickReagents(itemID int32, chosen []int32) (kept []int32, ok bool) {
	for _, id := range chosen {
		if id/100 < 42502 && !isWeapon(itemID) {
			return nil, false
		}
		i := slices.IndexFunc(kept, func(k int32) bool { return k/100 == id/100 })
		switch {
		case i < 0:
			kept = append(kept, id)
		case kept[i] < id:
			kept[i] = id
		}
	}
	return kept, true
}

// makerRoom reports whether what is made fits once what it takes is gone.
func (s *session) makerRoom(r makerRecipe) bool {
	c, book := s.player.Char, s.srv.book()
	for kind := character.InventoryEquip; kind <= character.InventoryCash; kind++ {
		inv := c.Inventory(kind)
		free, wanted := int(inv.SlotLimit())-inv.Len(), 0
		for _, n := range r.need {
			if character.ItemInventoryType(n.id) != kind {
				continue
			}
			left := n.n
			for _, it := range inv.ListByID(n.id) {
				if int32(it.Quantity) <= left {
					left -= int32(it.Quantity)
					free++
				}
			}
		}
		for _, g := range r.gain {
			if character.ItemInventoryType(g.id) != kind {
				continue
			}
			slotMax := max(int(book.itemInfo(g.id).slotMax), 1)
			if kind == character.InventoryEquip {
				slotMax = 1
			}
			left := int(g.n)
			for _, it := range inv.ListByID(g.id) {
				left -= max(slotMax-int(it.Quantity), 0)
			}
			wanted += (max(left, 0) + slotMax - 1) / slotMax
		}
		if wanted > free {
			return false
		}
	}
	return true
}

func makerReply(values ...int32) *packet.Writer { return ints(opcodes.Send_MAKER_RESULT, values...) }

// handleMaker makes equipment and crystals, and takes equipment apart.
// Port of client/processor/action/MakerProcessor.java.
func (s *session) handleMaker(ctx context.Context, p *packet.Reader) error {
	me, hub, book := s.player, misc2Of(s.srv), s.srv.book()
	c := me.Char
	kind, id := p.ReadInt(), p.ReadInt()
	refuse := func(why string) error {
		if why != "" {
			s.popup(why)
		}
		s.send(makerReply(0, 0, 0, 0))
		return nil
	}
	if book == nil {
		return refuse("")
	}
	var r makerRecipe
	var reagents []int32
	stimulant, pos := int32(0), int16(0)
	switch kind {
	case makerCrystal: // from 100 of what a monster leaves
		crystal := int32(-1)
		if hub.db != nil {
			var mob int32
			err := hub.db.QueryRowContext(ctx, "SELECT dropperid FROM drop_data WHERE itemid = ? ORDER BY dropperid LIMIT 1", id).Scan(&mob)
			if err == nil {
				if info, ok := s.srv.data.Mob(mob); ok {
					crystal = crystalFor(info.Level)
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if crystal < 0 {
			return refuse("This item is unavailable for Monster Crystal conversion.")
		}
		r = makerRecipe{makerLevel: 1, need: []itemCount{{id, 100}}, gain: []itemCount{{crystal, 1}}}
	case makerDisassemble:
		p.Skip(4) // the inventory
		pos = int16(p.ReadInt())
		if it := c.Inventory(character.InventoryEquip).Item(pos); it == nil || it.ItemID != id {
			return refuse("An unknown error occurred when trying to apply that item for disassembly.")
		}
		full, err := hub.recipe(ctx, id)
		if err != nil {
			return err
		}
		var gain []itemCount
		for _, n := range full.need {
			if n.id >= 4260000 && n.id < 4270000 && n.n/2 > 0 {
				gain = append(gain, itemCount{n.id, n.n / 2}) // half of the crystals come back
			}
		}
		if full.level < 0 || len(gain) == 0 {
			return refuse("This item is unavailable for Monster Crystal disassembly.")
		}
		fee := int32(float32(float64(full.cost)*0.13636363636364)/1000) * 1000
		r = makerRecipe{cost: fee, makerLevel: 1, need: []itemCount{{id, 1}}, gain: gain}
	default:
		wantStimulant, count := false, int32(0)
		if character.ItemInventoryType(id) == character.InventoryEquip {
			wantStimulant = p.ReadSignedByte() != 0
			count = p.ReadInt()
		}
		var err error
		if r, err = hub.recipe(ctx, id); err != nil {
			return err
		}
		level := s.srv.data.Equip(id).ReqLevel
		slots := int32(1)
		if level >= 108 {
			slots = 3
		} else if level >= 78 {
			slots = 2
		}
		var chosen []int32
		for range max(min(count, slots), 0) {
			gem := p.ReadInt()
			// only as many as it has
			have := c.Inventory(character.ItemInventoryType(gem))
			if isMakerReagent(gem) && have != nil && have.CountByID(gem) > 0 {
				chosen = append(chosen, gem)
			}
		}
		var ok bool
		if reagents, ok = pickReagents(id, chosen); !ok {
			return refuse("You can only use WATK and MATK Strengthening Gems on weapon items.")
		}
		if wantStimulant && r.stimulant > 0 && s.has(r.stimulant) {
			stimulant = r.stimulant
		}
		if r.level >= 0 && (stimulant != 0 || len(reagents) > 0) {
			cost := float64(r.cost)
			if stimulant != 0 {
				cost += makerFee(id, level, 0)
			}
			for _, gem := range reagents {
				cost += makerFee(id, level, gem%10+1)
			}
			r.cost = int32(cost/1000) * 1000
		}
	}

	skill, _ := c.Skills.Get(int32(c.Job)/1000*10000000 + 1007)
	lacks := slices.ContainsFunc(r.need, func(n itemCount) bool {
		inv := c.Inventory(character.ItemInventoryType(n.id))
		return inv == nil || int32(inv.CountByID(n.id)) < n.n
	})
	switch {
	case r.level < 0:
		return refuse("The requested item could not be crafted on this operation.")
	case lacks:
		return refuse("You don't have all required items in your inventory to make this.")
	case c.Meso < r.cost:
		return refuse(fmt.Sprintf("You don't have enough mesos (%d) to complete this operation.", r.cost))
	case c.Level < r.level:
		return refuse("You don't have enough level to complete this operation.")
	case int32(skill.Level) < r.makerLevel:
		return refuse("You don't have enough Maker level to complete this operation.")
	case !s.makerRoom(r):
		return refuse("Your inventory is full.")
	}

	if kind == makerDisassemble {
		inv := c.Inventory(character.InventoryEquip)
		s.take(inv, inv.Item(pos), 1, false)
	} else {
		for _, n := range r.need {
			s.takeByID(character.ItemInventoryType(n.id), n.id, n.n, false)
		}
	}
	for _, used := range append(slices.Clone(reagents), stimulant) {
		if used != 0 {
			s.takeByID(character.ItemInventoryType(used), used, 1, false)
		}
	}
	if r.cost > 0 {
		s.addMeso(-r.cost, false, false)
	}
	made := true
	if stimulant == 0 && len(reagents) == 0 {
		for _, g := range r.gain {
			s.give(g.id, int16(g.n))
		}
	} else {
		var err error
		if made, err = s.makeBoosted(ctx, hub, r.gain[0].id, stimulant != 0, reagents); err != nil {
			return err
		}
	}

	switch kind {
	case makerCrystal:
		s.send(makerReply(0, 3, r.gain[0].id, r.need[0].id))
	case makerDisassemble:
		w := makerReply(0, 4, id, int32(len(r.gain)))
		for _, g := range r.gain {
			w.WriteInt(g.id)
			w.WriteInt(g.n)
		}
		w.WriteInt(r.cost)
		s.send(w)
	default:
		w := makerReply(int32(btoi(!made)), 1)
		w.WriteBool(!made)
		if made {
			w.WriteInt(r.gain[0].id)
			w.WriteInt(r.gain[0].n)
		}
		w.WriteInt(int32(len(r.need)))
		for _, n := range r.need {
			w.WriteInt(n.id)
			w.WriteInt(n.n)
		}
		w.WriteInt(int32(len(reagents)))
		for _, gem := range reagents {
			w.WriteInt(gem)
		}
		w.WriteBool(stimulant != 0)
		if stimulant != 0 {
			w.WriteInt(stimulant)
		}
		w.WriteInt(r.cost)
		s.send(w)
	}

	own := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	own.WriteByteInt(16)
	own.WriteInt(int32(btoi(!made)))
	s.send(own)
	shown := ints(opcodes.Send_SHOW_FOREIGN_EFFECT, c.ID)
	shown.WriteByteInt(16)
	shown.WriteInt(int32(btoi(!made)))
	s.showOthers(shown)
	return nil
}

// makeBoosted makes equipment with gems in it. With a stimulant one in ten fails, and the
// rest come out a little better. USE_ENHANCED_CRAFTING is off.
// Port of addBoostedMakerItem.
func (s *session) makeBoosted(ctx context.Context, hub *misc2Hub, id int32, stimulant bool, reagents []int32) (bool, error) {
	if stimulant && s.random(100) >= 90 {
		return false, nil
	}
	it := s.srv.book().newEquip(id)
	e := it.Equip
	if id >= 1110000 && id < 1140000 && e.UpgradeSlots <= 0 {
		e.UpgradeSlots = 3
	}
	stats := []*int16{&e.Str, &e.Dex, &e.Int, &e.Luk, &e.Acc, &e.Avoid} // the first six
	options := []*int16{&e.WAtk, &e.WDef, &e.MAtk, &e.MDef, &e.Speed, &e.Jump, &e.HP, &e.MP}
	clamp := func(v int32) int16 { return int16(min(max(v, 0), math.MaxInt16)) }
	named := map[string]*int16{
		"STR": &e.Str, "DEX": &e.Dex, "INT": &e.Int, "LUK": &e.Luk, "ACC": &e.Acc, "EVA": &e.Avoid,
		"PAD": &e.WAtk, "PDD": &e.WDef, "MAD": &e.MAtk, "MDD": &e.MDef, "Speed": &e.Speed, "Jump": &e.Jump,
		"MaxHP": &e.HP, "MaxMP": &e.MP,
	}
	var chaos []func()
	roll := func(fields []*int16, by int32) {
		chaos = append(chaos, func() {
			for _, f := range fields {
				if *f > 0 {
					*f = clamp(int32(*f) + s.between(-by, by))
				}
			}
		})
	}
	for _, gem := range reagents {
		if hub.db == nil {
			break
		}
		var stat string
		var value int32
		err := hub.db.QueryRowContext(ctx, "SELECT stat, value FROM makerreagentdata WHERE itemid = ? LIMIT 1", gem).Scan(&stat, &value)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return false, err
		case stat == "randStat":
			roll(stats, value)
		case len(stat) >= 4 && stat[:4] == "rand":
			roll(options, value)
		case len(stat) > 3 && named[stat[3:]] != nil: // "incSTR" and so on
			f := named[stat[3:]]
			*f = clamp(int32(*f) + value)
		}
	}
	for _, do := range chaos {
		do()
	}
	if stimulant {
		for _, f := range append(slices.Clone(stats), options...) {
			by := int32(2)
			if f == &e.WDef || f == &e.MDef || f == &e.HP || f == &e.MP {
				by = 5
			}
			if *f > 0 && f != &e.Speed {
				*f = clamp(int32(*f) + s.between(0, by))
			}
		}
	}
	s.addFromDrop(it)
	return true, nil
}

// The cash shop's surprise.

const (
	itemCashSurprise = 5222000
	lockerLimit      = 100
)

// handleCashSurprise opens a box in the cash shop's locker and puts what it had next to it.
// Port of net/server/channel/handlers/CashShopSurpriseHandler.java and of
// openCashShopSurprise in server/CashShop.java.
func (s *session) handleCashSurprise(ctx context.Context, p *packet.Reader) error {
	me := s.player
	if !me.chat.inCashShop {
		return nil
	}
	cashID := p.ReadLong()
	hub := economyOf(s.srv)
	cat := hub.getCatalog(s.srv)
	var pool []cashCatalogEntry
	for _, e := range cat.items {
		if e.OnSale && e.ItemID/10000 != 910 { // not a package
			pool = append(pool, e)
		}
	}
	slices.SortFunc(pool, func(a, b cashCatalogEntry) int { return int(a.SN - b.SN) })
	failed := func() {
		w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_CASH_ITEM_GACHAPON_RESULT)
		w.WriteByteInt(0xE4)
		s.send(w)
	}
	var box, reward *character.Item
	var snapshot []*character.Item
	var store character.ItemStore
	var left int16
	func() {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		st := hub.cashShop[me.Char.ID]
		if st == nil || len(pool) == 0 || len(st.locker) >= lockerLimit {
			return
		}
		i := slices.IndexFunc(st.locker, func(it *character.Item) bool { return itemUniqueID(it) == cashID })
		if i < 0 || st.locker[i].ItemID != itemCashSurprise || st.locker[i].Quantity <= 0 {
			return
		}
		box = st.locker[i]
		reward = makeCashShopItem(pool[s.srv.random(int32(len(pool)))], s.srv.now(), "")
		box.Quantity--
		left = box.Quantity
		if left <= 0 {
			st.locker = slices.Delete(st.locker, i, i+1)
		}
		st.locker = append(st.locker, reward)
		snapshot, store = slices.Clone(st.locker), st.store
	}()
	if reward == nil {
		failed()
		return nil
	}
	if err := hub.store.SaveCashLocker(ctx, store, me.Char.AccountID, snapshot); err != nil {
		return err
	}
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_CASH_ITEM_GACHAPON_RESULT)
	w.WriteByteInt(0xE5)
	w.WriteLong(cashID)
	w.WriteInt(int32(left))
	addCashItemInformation(w, reward, me.Char.AccountID, nil)
	w.WriteInt(reward.ItemID)
	w.WriteByteInt(int(reward.Quantity))
	w.WriteBool(true) // jackpot
	s.send(w)
	return nil
}

// Obstacles of a map.

// maxFieldMobDamage is twice the most an obstacle does in Map/Obj, as
// getMaxObstacleMobDamageFromWz in constants/game/GameConstants.java finds it.
const maxFieldMobDamage = 2 * 1000

// moveEnvironment moves an object of a map, which makes obstacles able to hurt. Scripts do
// not call it yet. Port of server/maps/MapleMap.java moveEnvironment.
func (srv *Server) moveEnvironment(key fieldKey, name string, mode int) {
	hub := misc2Of(srv)
	hub.mu.Lock()
	if hub.environment[key] == nil {
		hub.environment[key] = map[string]int{}
	}
	hub.environment[key][name] = mode
	hub.mu.Unlock()
	w := packet.NewOpcodeWriter(opcodes.Send_FIELD_OBSTACLE_ONOFF)
	w.WriteMapleString(name)
	w.WriteInt(int32(mode))
	srv.sendField(key, w)
}

// sendField sends to everyone on a map.
func (srv *Server) sendField(key fieldKey, w *packet.Writer) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.onField(key, func(o *member, _ *view) { o.send(w) })
}

// handleFieldDamageMob hurts a monster that a moving obstacle hit.
// Port of net/server/channel/handlers/FieldDamageMobHandler.java.
func (s *session) handleFieldDamageMob(p *packet.Reader) {
	me, srv := s.player, s.srv
	oid, damage := p.ReadInt(), p.ReadInt()
	key, hub := me.field(), misc2Of(srv)
	hub.mu.Lock()
	active := len(hub.environment[key]) > 0
	hub.mu.Unlock()
	if !active || damage < 0 || damage > maxFieldMobDamage {
		s.log.Warn("tried to use an obstacle to attack", "character", me.Char.ID, "map", key.mapID, "damage", damage)
		return
	}
	var rewards []reward
	func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		f := srv.fields[key]
		if f == nil {
			return
		}
		i := slices.IndexFunc(f.mobs, func(m *mob) bool { return m.oid == oid })
		if i < 0 {
			return
		}
		w := ints(opcodes.Send_DAMAGE_MONSTER, oid)
		w.WriteByteInt(0)
		w.WriteInt(damage)
		w.WriteInt(0)
		w.WriteInt(0)
		srv.onField(key, func(o *member, _ *view) {
			if o != me.member {
				o.send(w)
			}
		})
		rewards = srv.hurtMob(f, f.mobs[i], me, damage, 0)
	}()
	for _, r := range rewards {
		r.give()
	}
}

// The coconut event: two teams knock coconuts off a tree.
// Port of server/events/gm/Coconut.java and Coconuts.java, without the clock and the end.

const coconutCount = 506

type coconut struct {
	hits     int
	hittable bool
	after    time.Time // it can't be hit before this
}

type coconutEvent struct {
	nuts                            [coconutCount]coconut
	maple, story                    int
	bombings, fallings, stoppedLeft int
}

func coconutHit(id, delay, kind int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_COCONUT_HIT)
	w.WriteShort(id)
	w.WriteShort(delay)
	w.WriteByteInt(kind)
	return w
}

// startCoconut begins the event on a map. Only game masters' commands start it in Java, and
// there is none here yet.
func (srv *Server) startCoconut(key fieldKey) {
	e := &coconutEvent{bombings: 80, fallings: 401, stoppedLeft: 20}
	for i := range e.nuts {
		e.nuts[i] = coconut{hittable: true}
	}
	hub := misc2Of(srv)
	hub.mu.Lock()
	hub.coconuts[key] = e
	hub.mu.Unlock()
	srv.sendField(key, coconutHit(-1, 5000, 0))
}

// Port of net/server/channel/handlers/CoconutHandler.java. chance says how likely a random
// thing is, in percent.
func (s *session) handleCoconut(p *packet.Reader) {
	me, hub := s.player, misc2Of(s.srv)
	id := int(p.ReadShort())
	chance := func(percent int32) bool { return s.random(100) < percent }
	var send []*packet.Writer
	func() {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		e := hub.coconuts[me.field()]
		if e == nil || id < 0 || id >= coconutCount {
			return
		}
		nut, now := &e.nuts[id], s.srv.now()
		if !nut.hittable || now.Before(nut.after) {
			return
		}
		if nut.hits <= 2 || !chance(40) {
			nut.after, nut.hits = now.Add(750*time.Millisecond), nut.hits+1
			send = append(send, coconutHit(id, 1000, 1))
			return
		}
		nut.hittable = false
		if chance(1) && e.stoppedLeft > 0 {
			e.stoppedLeft--
			send = append(send, coconutHit(id, 1000, 1))
			return
		}
		nut.hits = 0
		switch {
		case chance(5) && e.bombings > 0:
			e.bombings--
			send = append(send, coconutHit(id, 1000, 2))
		case e.fallings > 0:
			e.fallings--
			team := "Maple"
			if me.misc2.team == 0 {
				e.maple++
			} else {
				e.story++
				team = "Story"
			}
			score := packet.NewOpcodeWriter(opcodes.Send_COCONUT_SCORE)
			score.WriteShort(e.maple)
			score.WriteShort(e.story)
			send = append(send, coconutHit(id, 1000, 3),
				chat.ServerNotice(chat.NoticePinkText, me.Char.Name+" of Team "+team+" knocks down a coconut."), score)
		}
	}()
	for _, w := range send {
		s.toMap(w)
	}
}

// The snowball event: each team rolls its snowball, and can stall the other's snowman.
// Port of server/events/gm/Snowball.java, without the clock and the end.

const snowmanHP = 1000

type snowball struct {
	position, hits, hp int
}

type snowballEvent struct{ balls [2]snowball }

// rollSnowball is the port of tools/PacketCreator.java rollSnowBall, not for entering.
func (e *snowballEvent) roll(state int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SNOWBALL_STATE)
	w.WriteByteInt(state)
	w.WriteInt(int32(e.balls[0].hp / 75))
	w.WriteInt(int32(e.balls[1].hp / 75))
	for _, b := range e.balls {
		w.WriteShort(b.position)
		w.WriteByteInt(-1)
	}
	return w
}

// startSnowball begins the event on a map. Like the coconut one, nothing does yet.
func (srv *Server) startSnowball(key fieldKey) {
	e := &snowballEvent{}
	for i := range e.balls {
		e.balls[i] = snowball{hits: 3, hp: snowmanHP}
	}
	hub := misc2Of(srv)
	hub.mu.Lock()
	hub.snowballs[key] = e
	w := e.roll(1)
	hub.mu.Unlock()
	srv.sendField(key, w)
}

// Port of net/server/channel/handlers/SnowballHandler.java and Snowball.hit. what is 0 or 1
// for a hit at a snowman, 2 or 3 at a snowball; its last bit is the team.
func (s *session) handleSnowball(p *packet.Reader) {
	me, hub, key := s.player, misc2Of(s.srv), s.player.field()
	what, team := int(p.ReadSignedByte()), me.misc2.team&1
	now := s.srv.now()
	var send []*packet.Writer
	func() {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		e := hub.snowballs[key]
		if e == nil || what < 0 || what > 3 || what%2 != team {
			return
		}
		ball, other := &e.balls[team], &e.balls[1-team]
		if ball.hp == 0 || now.Sub(me.misc2.snowball) < 500*time.Millisecond {
			return
		}
		me.misc2.snowball = now
		damage := 0
		switch {
		case what < 2 && other.hp > 0:
			damage = 10
		case what >= 2 && s.random(100) < 3:
			damage = 45
		case what >= 2:
			damage = 15
		}
		// Java counts every hit with damage below 2 against the three that move the ball,
		// and takes HP only for those without.
		if what < 2 {
			if damage > 0 {
				ball.hits--
			} else {
				send = append(send, e.roll(1))
			}
		}
		if ball.hits == 0 {
			ball.position++
			ball.hits = 3
			send = append(send, e.roll(0), e.roll(1))
			if stage := slices.Index([]int{45, 290, 560}, ball.position); stage >= 0 {
				m := packet.NewOpcodeWriter(opcodes.Send_SNOWBALL_MESSAGE)
				m.WriteByteInt(1 - team)
				m.WriteByteInt(stage + 1)
				send = append(send, m)
			}
		}
		hit := packet.NewOpcodeWriter(opcodes.Send_HIT_SNOWBALL)
		hit.WriteByteInt(what)
		hit.WriteShort(damage)
		hit.WriteShort(0)
		send = append(send, hit)
	}()
	for _, w := range send {
		s.toMap(w)
	}
}

// Weddings.

const (
	weddingAltar     = 680000210
	weddingGiftLimit = 1 // WEDDING_GIFT_LIMIT

	giftSent    = 0x0B
	giftTooMany = 0x0C
	giftFailed  = 0x0E
	giftList    = 0x0F
)

// wedding is a ceremony in progress on a channel. NPC scripts would start one through an
// event instance; scripts cannot do that yet, so only tests do.
// Port of server/events/... Marriage and the properties of its EventInstanceManager.
type wedding struct {
	groom, bride     int32
	stage, blessings int // as weddingStage and guestBlessings
	blessed          map[int32]bool
	wishes           [2][]string // bride's, groom's
	gifts            [2][]*character.Item
	given            map[int32]int // by guest and side
}

func (srv *Server) startWedding(key channelKey, groom, bride int32) *wedding {
	w := &wedding{groom: groom, bride: bride, blessed: map[int32]bool{}, given: map[int32]int{}}
	hub := misc2Of(srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	hub.weddings[key] = w
	return w
}

// weddingResult is the port of onWeddingGiftResult in tools/packets/WeddingPackets.java.
func (srv *Server) weddingResult(p *Player, mode int, wishes []string, items []*character.Item) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_WEDDING_GIFT_RESULT)
	w.WriteByteInt(mode)
	if mode == giftSent {
		w.WriteByteInt(len(wishes))
		for _, name := range wishes {
			w.WriteMapleString(name)
		}
	}
	if mode == giftSent || mode == giftList {
		w.WriteLong(32)
		w.WriteByteInt(len(items))
		for _, it := range items {
			srv.addItemDetails(w, p, it)
		}
	}
	return w
}

// saveGifts stores what a character has not collected yet.
func (h *misc2Hub) saveGifts(ctx context.Context, owner int32, items []*character.Item) error {
	if h.db == nil {
		return nil
	}
	return inTx(ctx, h.db, func(tx *sql.Tx) error {
		return saveStoreItems(ctx, tx, character.StoreMarriageGifts, owner, items)
	})
}

// handleWeddingAction gives a present at a wedding, or collects one.
// Port of net/server/channel/handlers/WeddingHandler.java.
func (s *session) handleWeddingAction(ctx context.Context, p *packet.Reader) error {
	me, hub := s.player, misc2Of(s.srv)
	key := channelKey{me.world, me.channel}
	switch mode := p.ReadSignedByte(); mode {
	case 6:
		return s.giveWeddingGift(ctx, hub, key, p)
	case 7:
		p.Skip(1) // the inventory
		pos := int(p.ReadSignedByte())
		var items []*character.Item
		var wishes []string
		hub.mu.Lock()
		w := hub.weddings[key]
		side := -1
		if w != nil && me.Char.ID == w.bride {
			side = 0
		} else if w != nil && me.Char.ID == w.groom {
			side = 1
		}
		if side >= 0 {
			items, wishes = slices.Clone(w.gifts[side]), w.wishes[side]
		}
		hub.mu.Unlock()
		if w != nil && side < 0 {
			return nil
		}
		if w == nil { // later, from the NPC
			if hub.db == nil {
				s.enableActions()
				return nil
			}
			var err error
			if items, err = loadStoreItems(ctx, hub.db, character.StoreMarriageGifts, me.Char.ID); err != nil {
				return err
			}
		}
		refuse := func(why string) error {
			s.popup(why)
			s.send(s.srv.weddingResult(me, giftFailed, wishes, items))
			return nil
		}
		if pos < 0 || pos >= len(items) {
			return refuse("You have already collected this item.")
		}
		it := items[pos]
		if !s.hasSpace(it.ItemID, it.Quantity, it.Owner) {
			return refuse("Free a slot on your inventory before collecting this item.")
		}
		items = slices.Delete(items, pos, pos+1)
		if w != nil {
			hub.mu.Lock()
			w.gifts[side] = slices.Clone(items)
			hub.mu.Unlock()
		}
		if err := hub.saveGifts(ctx, me.Char.ID, items); err != nil {
			return err
		}
		s.addFromDrop(it.Copy())
		s.send(s.srv.weddingResult(me, giftList, wishes, items))
	default: // 8 is leaving the registry
		if mode != 8 {
			s.log.Warn("unhandled wedding mode", "mode", mode)
		}
		s.enableActions()
	}
	return nil
}

// giveWeddingGift gives to the groom or the bride: a guest gets one side, by being asked.
func (s *session) giveWeddingGift(ctx context.Context, hub *misc2Hub, key channelKey, p *packet.Reader) error {
	me := s.player
	slot, id, quantity := p.ReadShort(), p.ReadInt(), p.ReadShort()
	inv := me.Char.Inventory(character.ItemInventoryType(id))
	hub.mu.Lock()
	w := hub.weddings[key]
	hub.mu.Unlock()
	if w == nil || inv == nil {
		s.enableActions()
		return nil
	}
	// Java asks marriage.giftItemToSpouse which side a guest gives to; guests of the bride
	// have even ids here.
	side := int(me.Char.ID & 1)
	to := [2]int32{w.bride, w.groom}[side]
	it := inv.Item(slot)
	present := s.srv.onlineMember(to) != nil
	hub.mu.Lock()
	wishes, count := w.wishes[side], w.given[me.Char.ID]
	hub.mu.Unlock()
	answer := func(mode int) error {
		s.send(s.srv.weddingResult(me, mode, wishes, nil))
		return nil
	}
	switch {
	case count >= weddingGiftLimit:
		return answer(giftTooMany)
	case to == me.Char.ID || !present:
		return answer(giftFailed)
	case it == nil || it.ItemID != id || quantity < 1 || quantity > it.Quantity:
		s.enableActions()
		return nil
	case s.srv.isUntradeable(it):
		return answer(giftFailed)
	}
	gift := it.Copy()
	gift.Quantity = quantity
	clearKarma(gift)
	hub.mu.Lock()
	w.gifts[side] = append(w.gifts[side], gift)
	w.given[me.Char.ID]++
	all := slices.Clone(w.gifts[side])
	hub.mu.Unlock()
	if err := hub.saveGifts(ctx, to, all); err != nil {
		return err
	}
	s.take(inv, it, quantity, false)
	s.send(s.srv.weddingResult(me, giftSent, wishes, []*character.Item{gift}))
	return nil
}

func (srv *Server) onlineMember(id int32) *member {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, m := range srv.players {
		if m.id == id {
			return m
		}
	}
	return nil
}

// handleWeddingBlessing is a guest's blessing at the altar.
// Port of net/server/channel/handlers/WeddingTalkMoreHandler.java.
func (s *session) handleWeddingBlessing() {
	me, hub := s.player, misc2Of(s.srv)
	if me.Map.ID() != weddingAltar {
		return
	}
	hub.mu.Lock()
	w := hub.weddings[channelKey{me.world, me.channel}]
	ok := w != nil && me.Char.ID != w.groom && me.Char.ID != w.bride &&
		w.stage == 1 && w.blessings == 1 && !w.blessed[me.Char.ID]
	if ok {
		w.blessed[me.Char.ID] = true
	}
	hub.mu.Unlock()
	if !ok {
		return
	}
	s.tell(chat.NoticePinkText, "High Priest John: Your blessings have been added to their love. What a noble act for a lovely couple!")
	// WEDDING_BLESSER_SHOWFX: the effect is on the guest
	own := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	own.WriteByteInt(9)
	s.send(own)
	shown := ints(opcodes.Send_SHOW_FOREIGN_EFFECT, me.Char.ID)
	shown.WriteByteInt(9)
	s.showOthers(shown)
}
