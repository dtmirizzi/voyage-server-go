package channel

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Cash shop operations: storage and character slots, crush rings, new names, package gifts,
// deleting an item and equip slots. Port of
// net/server/channel/handlers/CashOperationHandler.java.

const (
	csOpStorageSlots   = 0x07
	csOpCharacterSlot  = 0x08
	csOpEquipSlot      = 0x09
	csOpDeleteItem     = 0x1A
	csOpCrushRing      = 0x1D
	csOpPackageGift    = 0x1F
	csOpNameChange     = 0x2E
	nameChangeSN       = 50600000
	maxGiftMessage     = 73
	slotPrice          = 4000 // of the slots that have no item of their own
	cashPackageItemsOf = 910  // ItemId / 10000
)

// slotStore gives an account character slots.
type slotStore interface {
	// AddCharacterSlot adds one and returns how many there are now, or false at the most.
	AddCharacterSlot(ctx context.Context, accountID int32) (int16, bool, error)
}

var (
	_ slotStore = (*memEconomyStore)(nil)
	_ slotStore = (*mysqlEconomyStore)(nil)
)

// AddCharacterSlot is client/Client.java gainCharacterSlot.
func (m *memEconomyStore) AddCharacterSlot(_ context.Context, accountID int32) (int16, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.accounts[accountID]
	if a == nil || a.CharSlots >= maxCharacterSlots {
		return 0, false, nil
	}
	a.CharSlots++
	return a.CharSlots, true, nil
}

// AddCharacterSlot is client/Client.java gainCharacterSlot.
func (d *mysqlEconomyStore) AddCharacterSlot(ctx context.Context, accountID int32) (int16, bool, error) {
	added, err := deleted(d.db.ExecContext(ctx,
		"UPDATE accounts SET characterslots = characterslots + 1 WHERE id = ? AND characterslots < ?", accountID, maxCharacterSlots))
	if err != nil || !added {
		return 0, false, err
	}
	var slots int16
	err = d.db.QueryRowContext(ctx, "SELECT characterslots FROM accounts WHERE id = ?", accountID).Scan(&slots)
	return slots, err == nil, err
}

func (hub *economyHub) addCharacterSlot(ctx context.Context, accountID int32) (int16, bool, error) {
	store, ok := hub.store.(slotStore)
	if !ok {
		return 0, false, errors.New("channel: this store adds no character slots")
	}
	return store.AddCharacterSlot(ctx, accountID)
}

// cashShopper is one cash shop request.
type cashShopper struct {
	*session
	ctx  context.Context
	r    *packet.Reader
	cat  *cashCatalog
	st   *cashShopState
	acct accountEconomyInfo
}

// cashOperationMore carries out the operations of this file, and reports whether the action
// was one of them.
func (s *session) cashOperationMore(ctx context.Context, action byte, r *packet.Reader, cat *cashCatalog, st *cashShopState) (bool, error) {
	var do func(*cashShopper) error
	switch action {
	case csOpStorageSlots:
		do = (*cashShopper).buyStorageSlots
	case csOpCharacterSlot:
		do = (*cashShopper).buyCharacterSlot
	case csOpEquipSlot: // not sold here, but the shop waits for an answer
		s.send(showCashShopMessagePacket(0))
		return true, nil
	case csOpDeleteItem:
		do = (*cashShopper).deleteItem
	case csOpCrushRing:
		do = (*cashShopper).buyCrushRing
	case csOpPackageGift:
		do = (*cashShopper).givePackage
	case csOpNameChange:
		do = (*cashShopper).buyNameChange
	default:
		return false, nil
	}
	acct, err := economyOf(s.srv).store.AccountEconomy(ctx, s.player.Char.AccountID)
	if err != nil {
		return true, err
	}
	return true, do(&cashShopper{s, ctx, r, cat, st, acct})
}

func (c *cashShopper) wallet(kind int) int32 {
	switch kind {
	case cashNXCredit:
		return c.acct.NXCredit
	case cashMaplePoint:
		return c.acct.MaplePoint
	case cashNXPrepaid:
		return c.acct.NXPrepaid
	}
	return 0
}

// item is the catalog's entry, and reports whether it can be had for what is in a wallet.
// Port of canBuy in CashOperationHandler.java.
func (c *cashShopper) item(sn int32, kind int) (cashCatalogEntry, bool) {
	e, ok := c.cat.items[sn]
	return e, ok && e.OnSale && e.Price >= 0 && e.Price <= c.wallet(kind)
}

// pay takes cash, and reports whether there was enough.
func (c *cashShopper) pay(kind int, price int32) (bool, error) {
	return economyOf(c.srv).store.SpendCash(c.ctx, c.player.Char.AccountID, kind, price)
}

// showCash is what frees the shop. Port of PacketCreator.java showCash and enableCSUse.
func (c *cashShopper) showCash() error {
	a, err := economyOf(c.srv).store.AccountEconomy(c.ctx, c.player.Char.AccountID)
	if err != nil {
		return err
	}
	c.send(showCashPacket(a.NXCredit, a.MaplePoint, a.NXPrepaid))
	return nil
}

// keep puts items into an account's cash inventory.
func (c *cashShopper) keep(items ...*character.Item) error {
	hub := economyOf(c.srv)
	hub.mu.Lock()
	c.st.locker = append(c.st.locker, items...)
	snapshot := slices.Clone(c.st.locker)
	hub.mu.Unlock()
	return hub.store.SaveCashLocker(c.ctx, c.st.store, c.player.Char.AccountID, snapshot)
}

// hand puts items into another account's cash inventory, where gifts wait.
func (c *cashShopper) hand(job character.Job, accountID int32, items ...*character.Item) error {
	hub := economyOf(c.srv)
	kind := cashStoreForJob(job)
	locker, err := hub.store.LoadCashLocker(c.ctx, kind, accountID)
	if err != nil {
		return err
	}
	return hub.store.SaveCashLocker(c.ctx, kind, accountID, append(locker, items...))
}

// birthday reads one and reports whether it is the account's.
func (c *cashShopper) birthday() bool { return c.r.ReadInt() == parseBirthdayYYYYMMDD(c.acct.Birthday) }

func (c *cashShopper) buyStorageSlots() error {
	c.r.Skip(1)
	kind := int(c.r.ReadInt())
	price, slots := int32(slotPrice), int32(4)
	if c.r.ReadUnsignedByte() == 0 {
		if c.wallet(kind) < price {
			return c.showCash()
		}
	} else {
		e, ok := c.item(c.r.ReadInt(), kind)
		if !ok {
			return c.showCash()
		}
		price, slots = e.Price, 8
	}
	storage := c.storage()
	if storage == nil || !storage.CanGainSlots(slots) {
		return c.showCash()
	}
	paid, err := c.pay(kind, price)
	if err != nil || !paid {
		return errors.Join(err, c.showCash())
	}
	if storage.GainSlots(slots) {
		c.player.unsaved = true
		w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION) // showBoughtStorageSlots
		w.WriteByteInt(0x62)
		w.WriteShort(int(storage.Slots()))
		c.send(w)
	}
	return c.showCash()
}

func (c *cashShopper) buyCharacterSlot() error {
	c.r.Skip(1)
	kind := int(c.r.ReadInt())
	e, ok := c.item(c.r.ReadInt(), kind)
	if !ok {
		return c.showCash()
	}
	full := func() error {
		c.popup("You have already used up all 12 extra character slots.")
		return c.showCash()
	}
	if c.acct.CharSlots >= maxCharacterSlots {
		return full()
	}
	paid, err := c.pay(kind, e.Price)
	if err != nil || !paid {
		return errors.Join(err, c.showCash())
	}
	slots, added, err := economyOf(c.srv).addCharacterSlot(c.ctx, c.player.Char.AccountID)
	if err != nil {
		return err
	}
	if added {
		w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION) // showBoughtCharacterSlot
		w.WriteByteInt(0x64)
		w.WriteShort(int(slots))
		c.send(w)
	}
	return c.showCash()
}

func (c *cashShopper) deleteItem() error {
	mine := c.birthday()
	id := int64(int32(c.r.ReadLong()))
	if !mine {
		c.send(showCashShopMessagePacket(0xC4))
		return nil
	}
	hub := economyOf(c.srv)
	hub.mu.Lock()
	i := slices.IndexFunc(c.st.locker, func(it *character.Item) bool { return itemUniqueID(it) == id })
	if i < 0 {
		hub.mu.Unlock()
		c.send(showCashShopMessagePacket(0))
		return nil
	}
	it := c.st.locker[i]
	c.st.locker = slices.Delete(c.st.locker, i, i+1)
	snapshot := slices.Clone(c.st.locker)
	hub.mu.Unlock()
	if err := hub.store.SaveCashLocker(c.ctx, c.st.store, c.player.Char.AccountID, snapshot); err != nil {
		return err
	}
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION) // deleteCashItem
	w.WriteByteInt(0x6C)
	w.WriteLong(int64(it.CashID()))
	c.send(w)
	return nil
}

// ringMaker makes pairs of rings. *DB implements it.
type ringMaker interface {
	CreateRings(ctx context.Context, itemID, first int32, firstName string, second int32, secondName string) (int32, int32, error)
}

func (c *cashShopper) buyCrushRing() error {
	if !c.birthday() {
		c.send(showCashShopMessagePacket(0xC4))
		return c.showCash()
	}
	if err := c.crushRing(); err != nil {
		return err
	}
	return c.showCash()
}

func (c *cashShopper) crushRing() error {
	p, hub := c.player, economyOf(c.srv)
	kind := int(c.r.ReadInt())
	sn := c.r.ReadInt()
	name, text := c.r.ReadLengthPrefixedString(), c.r.ReadLengthPrefixedString()
	e, ok := c.item(sn, kind)
	partner := c.srv.memberNamed(c.world, c.channel, name)
	switch {
	case !ok:
		c.send(showCashShopMessagePacket(0xA5))
		return nil
	case partner == nil || partner.now.Load().inCashShop: // Java takes one in there off its channel
		c.send(chat.ServerNotice(chat.NoticePopup,
			"The partner you specified cannot be found.\r\nPlease make sure your partner is online and in the same channel."))
		return nil
	case character.ItemInventoryType(e.ItemID) != character.InventoryEquip:
		return nil
	}
	rings, ok := c.srv.store.(ringMaker)
	if !ok {
		return errors.New("channel: this store keeps no rings")
	}
	_, partnerAccount, partnerJob, found, err := hub.store.CharInfoByName(c.ctx, partner.name)
	if err != nil || !found {
		return err
	}
	mine, theirs, err := rings.CreateRings(c.ctx, e.ItemID, p.Char.ID, p.Char.Name, partner.id, partner.name)
	if err != nil {
		return err
	}
	paid, err := c.pay(kind, e.Price)
	if err != nil || !paid {
		return err
	}
	ring := c.srv.newCashItem(c.ctx, e, "")
	ring.Equip.RingID = mine
	if err := c.keep(ring); err != nil {
		return err
	}
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION) // showBoughtCashRing
	w.WriteByteInt(0x87)
	addCashItemInformation(w, ring, p.Char.AccountID, nil)
	w.WriteMapleString(partner.name)
	w.WriteInt(ring.ItemID)
	w.WriteShort(1)
	c.send(w)
	other := c.srv.newCashItem(c.ctx, e, p.Char.Name)
	other.Equip.RingID = theirs
	if err := c.hand(partnerJob, partnerAccount, other); err != nil {
		return err
	}
	if err := hub.store.InsertGift(c.ctx, partner.id, p.Char.Name, text, sn, theirs); err != nil {
		return err
	}
	p.addRing(Ring{ID: mine, PartnerRingID: theirs, PartnerID: partner.id, ItemID: e.ItemID, PartnerName: partner.name})
	// a note that brings fame
	if err := c.srv.store.SendNote(c.ctx, text, p.Char.Name, partner.name, c.srv.now().UnixMilli(), 1); err != nil {
		c.log.Error("could not send the note of a ring", "to", partner.name, "err", err)
		return nil
	}
	c.srv.showUnreadNotes(partner)
	return nil
}

// showUnreadNotes is NoteService.java show.
func (srv *Server) showUnreadNotes(m *member) {
	m.session.post(func(p *Player) {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		notes, err := srv.store.Notes(ctx, p.Char.Name)
		if err != nil {
			p.session.log.Error("could not load the notes", "character", p.Char.ID, "err", err)
		} else if len(notes) > 0 {
			p.session.send(showNotes(notes))
		}
	})
}

// Port of PacketCreator.java showPackageGiftFailed.
func (c *cashShopper) packageRefused(why byte) error {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	w.WriteByteInt(0x8C)
	w.WriteByteInt(int(why))
	c.send(w)
	return nil
}

// givePackage gives a package from a friend's wish list, for NX Prepaid.
func (c *cashShopper) givePackage() error {
	p, hub := c.player, economyOf(c.srv)
	mine := c.birthday()
	sn := c.r.ReadInt()
	recipient, message := c.r.ReadLengthPrefixedString(), c.r.ReadLengthPrefixedString()
	entry, known := c.cat.items[sn]
	if !known || entry.ItemID/10000 != cashPackageItemsOf || len(message) > maxGiftMessage {
		return c.packageRefused(0)
	}
	if _, ok := c.item(sn, cashNXPrepaid); !ok {
		return c.packageRefused(0xA5)
	}
	if !mine {
		return c.packageRefused(0xC4)
	}
	to, account, job, found, err := hub.store.CharInfoByName(c.ctx, recipient)
	switch {
	case err != nil:
		return err
	case !found:
		return c.packageRefused(0xA9)
	case account == p.Char.AccountID:
		return c.packageRefused(0xA8)
	}
	var parts []*character.Item
	for _, part := range c.cat.packages[entry.ItemID] {
		e, ok := c.cat.items[part]
		if !ok { // Java fails on such a package
			return c.packageRefused(0)
		}
		parts = append(parts, c.srv.buildCashItem(e, p.Char.Name))
	}
	paid, err := c.pay(cashNXPrepaid, entry.Price)
	if err != nil || !paid {
		return errors.Join(err, c.packageRefused(0xA5))
	}
	if err := c.hand(job, account, parts...); err != nil {
		return err
	}
	if err := hub.store.InsertGift(c.ctx, to, p.Char.Name, message, sn, -1); err != nil {
		return err
	}
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION) // showPackageGiftSucceed
	w.WriteByteInt(0x8B)
	w.WriteMapleString(recipient)
	w.WriteInt(entry.ItemID)
	w.WriteShort(0)
	w.WriteShort(0)
	w.WriteInt(entry.Price)
	c.send(w)
	if err := c.showCash(); err != nil {
		return err
	}
	note := p.Char.Name + " has sent you a gift! Go check out the Cash Shop."
	if err := c.srv.store.SendNote(c.ctx, note, p.Char.Name, recipient, c.srv.now().UnixMilli(), 0); err != nil {
		c.log.Error("could not send the note of a gift", "to", recipient, "err", err)
		return nil
	}
	if receiver := c.srv.memberNamed(c.world, c.channel, recipient); receiver != nil && !receiver.now.Load().inCashShop {
		c.srv.showUnreadNotes(receiver)
	}
	return nil
}

// buyNameChange asks for a new name, which the character gets when the server next starts.
// Java's look at a ban of the last 30 days is left out: a channel never loads that date.
// Port of Character.java registerNameChange and PacketCreator.java showNameChangeSuccess.
func (c *cashShopper) buyNameChange() error {
	p := c.player
	sn := c.r.ReadInt()
	entry, ok := c.item(sn, cashNXPrepaid)
	if !ok {
		c.send(showCashShopMessagePacket(0))
		return c.showCash()
	}
	if entry.SN != nameChangeSN || !c.srv.cfg.game().AllowCashShopNameChange {
		return c.showCash()
	}
	c.r.ReadLengthPrefixedString() // the old name
	name := c.r.ReadLengthPrefixedString()
	free, err := c.canName(c.ctx, name)
	if err != nil {
		return err
	}
	if free && p.Char.Level >= 10 {
		pending, recent, err := c.srv.store.NameChangeHistory(c.ctx, p.Char.ID,
			time.Duration(c.srv.cfg.game().NameChangeCooldown)*time.Millisecond)
		if err != nil {
			return err
		}
		if !pending && !recent {
			paid, err := c.pay(cashNXPrepaid, entry.Price)
			if err != nil {
				return err
			}
			if paid {
				if err := c.srv.store.RecordNameChange(c.ctx, p.Char.ID, p.Char.Name, name); err != nil {
					return err
				}
				it := c.srv.newCashItem(c.ctx, entry, "")
				w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
				w.WriteByteInt(0x9E)
				addCashItemInformation(w, it, p.Char.AccountID, nil)
				c.send(w)
				if err := c.keep(it); err != nil {
					return err
				}
				return c.showCash()
			}
		}
	}
	c.send(showCashShopMessagePacket(0))
	return c.showCash()
}
