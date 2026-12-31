package channel

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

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
)

type parcel struct {
	id    int32
	from  string
	mesos int32
	sent  time.Time
	quick bool
	msg   sql.NullString
	item  *character.Item // nil for only mesos
}

// parcels returns those for a character, or the one with an id if that is not 0.
func (h *misc2Hub) parcels(ctx context.Context, receiver, id int32) (all []parcel, err error) {
	rows, err := h.db.QueryContext(ctx, "SELECT PackageId, SenderName, Mesos, TimeStamp, Message, Type FROM dueypackages "+
		"WHERE ReceiverId = ? AND (? = 0 OR PackageId = ?) ORDER BY PackageId", receiver, id, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var d parcel
		if err := rows.Scan(&d.id, &d.from, &d.mesos, &d.sent, &d.msg, &d.quick); err != nil {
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
		w.WriteLong(fileTime(d.shownUntil(srv.now()).UnixMilli()))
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

// shownUntil is the time the parcel list gives for a parcel: a month after it was sent, or
// a day less for one sent by quick delivery within the last day. Port of server/DueyPackage.java
// setSentTime and sentTimeInMilliseconds.
func (d parcel) shownUntil(now time.Time) time.Time {
	at := d.sent
	if d.quick && now.Sub(at) < 24*time.Hour {
		at = at.AddDate(0, 0, -1)
	}
	next := at.AddDate(0, 1, 0)
	if next.Day() != at.Day() { // Java's calendar stops at the end of a shorter month
		next = next.AddDate(0, 0, -next.Day())
	}
	return next
}

// isUnmerchable says that an item may not be sent or sold to another: a Cash Shop item or a
// pet. Port of ItemInformationProvider.java isUnmerchable, with config.yaml's
// USE_ENFORCE_UNMERCHABLE_CASH and _PET as shipped.
func (srv *Server) isUnmerchable(itemID int32) bool {
	return srv.isCash(itemID) || itemID/1000 == 5000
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
		talk := s.npcTalk()
		if s.srv.now().Sub(talk.cooldown) < npcCooldown {
			s.enableActions()
			return nil
		}
		talk.cooldown = s.srv.now()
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
			if s.srv.book().itemInfo(d.item.ItemID).only &&
				me.Char.Inventory(d.item.InventoryType()).FindByID(d.item.ItemID) != nil {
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
			s.putFromDrop(d.item.Copy())
		}
		s.addMeso(d.mesos, false, false)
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
	if c.IsGM() && c.GMLevel < s.srv.cfg.game().MinGMLevelToUseDuey {
		s.tell(chat.NoticePinkText, "You cannot use Duey to send items at your GM level.")
		return answer(dueyBad)
	}
	fee := dueyFee(int64(mesos))
	switch {
	case len(d.msg.String) > 100:
		s.autobanAlert(abPacketEdit, me.Char.Name+" tried to packet edit with Quick Delivery on duey.")
		s.hangUp("a parcel with too long a message")
		return nil
	case !quick:
		fee += 5000
	case !s.has(itemQuickTicket):
		s.autobanAlert(abPacketEdit, me.Char.Name+" tried to packet edit with Quick Delivery on duey.")
		s.hangUp("quick delivery without a ticket")
		return nil
	}
	cost := int64(mesos) + fee
	if mesos < 0 || cost > math.MaxInt32 || kind <= 0 && mesos == 0 || kind > 0 && amount < 1 {
		s.autobanAlert(abPacketEdit, me.Char.Name+" tried to packet edit with duey.")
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
		if it == nil || it.Quantity < amount || s.srv.isUntradeable(it) || it.PetID > -1 || s.srv.isUnmerchable(it.ItemID) {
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
	s.srv.tellOfParcel(ctx, receiver, c.Name)
	return nil
}

// tellOfParcel tells a receiver who is online, and not away in the Cash Shop, of the parcels
// it has not heard of. Port of DueyProcessor.java showDueyNotification.
func (srv *Server) tellOfParcel(ctx context.Context, receiver int32, from string) {
	srv.mu.Lock()
	var here *member
	for _, m := range srv.players {
		if m.id == receiver && !m.now.Load().inCashShop {
			here = m
		}
	}
	srv.mu.Unlock()
	if here == nil {
		return
	}
	arrived, quick, err := srv.store.TakeParcelNotice(ctx, receiver)
	if err != nil {
		srv.log.Error("could not look for parcels", "character", receiver, "err", err)
	}
	if !arrived {
		return
	}
	w := dueyMsg(0x19)
	w.WriteMapleString(from)
	w.WriteBool(quick)
	here.send(w)
}
