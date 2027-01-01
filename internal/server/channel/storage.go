package channel

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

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
	items := script.StorageData{
		WriteItem: func(w *packet.Writer, it *character.Item) { s.srv.addItemDetails(w, me, it) },
		Fees:      s.srv.trunkFees,
	}
	db := misc2Of(s.srv).db
	if db == nil {
		me.misc2.storage = script.NewStorage(0, 4, 0, nil, items)
		return me.misc2.storage
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	storage, err := script.LoadStorage(ctx, db, me.Char.AccountID, int32(me.world), items)
	if err != nil {
		s.log.Error("could not load a storage", "account", me.Char.AccountID, "err", err)
		return nil
	}
	me.misc2.storage = storage
	return storage
}

// trunkFees is what a storage keeper asks for each item put in and taken out.
// Port of server/Storage.java getStoreFee and getTakeOutFee.
func (srv *Server) trunkFees(npc int32) (put, get int32) {
	put = 100
	book := srv.book()
	if book == nil || book.npc == nil {
		return put, get
	}
	n := book.npc(npc)
	if n == nil {
		return put, get
	}
	return int32(data.GetIntConvertPath("info/trunkPut", n, int(put))), int32(data.GetIntConvertPath("info/trunkGet", n, int(get)))
}

const (
	storageFull      = 0x11
	storageNoMesos   = 0x0B
	storageNoSpace   = 0x0A
	storageHasUnique = 0x0C
	storageRefused   = 0x12
)

func (s *session) storageError(code int) {
	w := packet.NewOpcodeWriter(opcodes.Send_STORAGE)
	w.WriteByteInt(code)
	s.send(w)
}

func isWeddingToken(id int32) bool { return id >= 4031357 && id <= 4031364 }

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
	blocked := c.IsGM() && c.GMLevel < s.srv.cfg.game().MinGMLevelToUseStorage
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
			s.autobanAlert(abPacketEdit, c.Name+" tried to packet edit with storage.")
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
			s.putFromDrop(it.Copy())
			storage.SendTakenOut(t.client, kind)
		}
	case 5: // put in
		slot, id, quantity := p.ReadShort(), p.ReadInt(), p.ReadShort()
		inv := c.Inventory(character.ItemInventoryType(id))
		if inv == nil || slot < 1 || slot > int16(inv.SlotLimit()) {
			s.autobanAlert(abPacketEdit, c.Name+" tried to packet edit with storage.")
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
				s.addMeso(-fee, false, true)
			}
			storage.Store(stored)
			me.unsaved = true
			storage.SendStored(t.client, inv.Type())
		}
	case 6: // arrange
		if s.srv.cfg.game().UseStorageItemSort {
			storage.Arrange(t.client, s.arrangeStored)
			me.unsaved = true
		} else {
			s.storageError(storageRefused)
		}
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
		if have-meso > math.MaxInt32 {
			s.storageError(storageRefused)
			return
		}
		if held+meso > math.MaxInt32 { // only what there is room for
			if meso = math.MaxInt32 - held; meso > have {
				s.storageError(storageRefused)
				return
			}
		}
		storage.SetMeso(int32(have - meso))
		me.unsaved = true
		s.addMeso(int32(meso), false, true)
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
