package channel

// Cash shop operations of the ops area: the quest item (0x20), the friendship ring (0x23)
// and the world transfer (0x31), with the checks before a transfer. Port of
// net/server/channel/handlers/CashOperationHandler.java and TransferWorldHandler.java.

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

const (
	csOpWorldTransfer   = 0x31
	worldTransferSN     = 50600001
	worldCharacterLimit = 3
)

// ringStore makes pairs of rings and reads one back. *DB implements it.
type ringStore interface {
	CreateRings(ctx context.Context, itemID, first int32, firstName string, second int32, secondName string) (int32, int32, error)
	LoadRing(ctx context.Context, id int32) (Ring, bool, error)
}

// worldMoveStore keeps the world transfers that wait for a restart. *DB implements it.
type worldMoveStore interface {
	// WorldCharacters counts an account's characters on a world and in all of them.
	WorldCharacters(ctx context.Context, accountID int32, world int) (on, all int, err error)
	// RegisterWorldTransfer records a transfer unless one is pending, or one was done
	// less than cooldown ago.
	RegisterWorldTransfer(ctx context.Context, charID int32, from, to int, cooldown time.Duration) (bool, error)
}

var (
	_ ringStore      = (*DB)(nil)
	_ worldMoveStore = (*DB)(nil)
)

// LoadRing is client/Ring.java loadFromDb.
func (d *DB) LoadRing(ctx context.Context, id int32) (Ring, bool, error) {
	r := Ring{ID: id}
	err := d.sql.QueryRowContext(ctx, "SELECT partnerRingId, partnerChrId, itemid, partnername FROM rings WHERE id = ?", id).
		Scan(&r.PartnerRingID, &r.PartnerID, &r.ItemID, &r.PartnerName)
	if errors.Is(err, sql.ErrNoRows) {
		return Ring{}, false, nil
	}
	return r, err == nil, err
}

// WorldCharacters is Server.getAccountWorldCharacterCount and getAccountCharacterCount.
func (d *DB) WorldCharacters(ctx context.Context, accountID int32, world int) (on, all int, err error) {
	err = d.sql.QueryRowContext(ctx,
		"SELECT COALESCE(SUM(world = ?), 0), COUNT(*) FROM characters WHERE accountid = ?", world, accountID).Scan(&on, &all)
	return on, all, err
}

// RegisterWorldTransfer is Character.java registerWorldTransfer.
func (d *DB) RegisterWorldTransfer(ctx context.Context, charID int32, from, to int, cooldown time.Duration) (ok bool, err error) {
	err = inTx(ctx, d.sql, func(tx *sql.Tx) error {
		ok = false
		rows, err := tx.QueryContext(ctx, "SELECT completionTime FROM worldtransfers WHERE characterid = ? FOR UPDATE", charID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var done sql.NullTime
			if err := rows.Scan(&done); err != nil {
				return err
			}
			if !done.Valid || done.Time.Add(cooldown).After(time.Now()) {
				return rows.Err()
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO worldtransfers (characterid, `from`, `to`) VALUES (?, ?, ?)", charID, from, to)
		ok = err == nil
		return err
	})
	return ok, err
}

// worldTransferEligibility is Character.java checkWorldTransferEligibility, 0 if the
// character may move. Java's "recently banned" (3) looks at a ban time that a channel
// never loads, so it cannot happen here either.
func (s *session) worldTransferEligibility() int {
	p := s.player
	switch {
	case p.Char.Level < 20:
		return 2
	case p.Char.MarriageItemID > 0 && p.Char.PartnerID > 0:
		return 4
	case p.Char.GuildRank < 2:
		return 5
	case p.Char.FamilyID > 0:
		return 8
	}
	return 0
}

// cashShopWallet is Character.getCashShop().getCash of a kind of cash.
func (s *session) cashShopWallet(ctx context.Context, kind int) (int32, error) {
	acct, err := economyOf(s.srv).store.AccountEconomy(ctx, s.player.Char.AccountID)
	if err != nil {
		return 0, err
	}
	switch kind {
	case cashNXCredit:
		return acct.NXCredit, nil
	case cashMaplePoint:
		return acct.MaplePoint, nil
	}
	return acct.NXPrepaid, nil
}

// lockerAdd puts an item into the account's cash inventory and saves it.
func (s *session) lockerAdd(ctx context.Context, st *cashShopState, it *character.Item) error {
	hub := economyOf(s.srv)
	hub.mu.Lock()
	st.locker = append(st.locker, it)
	snapshot := slices.Clone(st.locker)
	hub.mu.Unlock()
	return hub.store.SaveCashLocker(ctx, st.store, s.player.Char.AccountID, snapshot)
}

// buyQuestItem buys an item for mesos (0x20). It reports false when the item is not one
// to buy so.
func (s *session) buyQuestItem(r *packet.Reader, cat *cashCatalog) bool {
	sn := r.ReadInt()
	entry, ok := cat.items[sn]
	if sn/10000000 != 8 || !ok || !entry.OnSale || entry.Price <= 0 {
		s.send(showCashShopMessagePacket(0xC0))
		return false
	}
	if s.player.Char.Meso >= entry.Price && s.canPlayerHoldItems([]*character.Item{character.NewItem(entry.ItemID, 0, 1)}) {
		s.playerGainMeso(-entry.Price, false)
		s.npcTalk().AddItem(script.ItemStack{ID: entry.ItemID, Quantity: 1}, false, -1)
		s.send(showBoughtQuestItemPacket(entry.ItemID))
	}
	return true
}

// takeRing gives the player the ring of an item it takes out of the cash inventory.
func (s *session) takeRing(ctx context.Context, it *character.Item) {
	store, ok := s.srv.store.(ringStore)
	if !ok || it.Equip == nil || it.Equip.RingID <= -1 {
		return
	}
	ring, found, err := store.LoadRing(ctx, it.Equip.RingID)
	if err != nil {
		s.log.Error("could not load a ring", "ring", it.Equip.RingID, "err", err)
	} else if found {
		s.player.addRing(ring)
	}
}

// etcData opens Etc.wz of the server's game data, or returns nil.
func (srv *Server) etcData() *data.Provider {
	game := srv.data
	if n, ok := game.(*NPCs); ok {
		game = n.GameData
	}
	a, ok := game.(*Assets)
	if !ok || a == nil || a.dir == "" {
		return nil
	}
	etc, err := data.NewProvider(filepath.Join(a.dir, "Etc"))
	if err != nil {
		srv.log.Warn("the cash shop sells nothing: no Etc data", "err", err)
		return nil
	}
	return etc
}

// buyFriendshipRing buys a pair of rings and gives the other one away (0x23).
func (s *session) buyFriendshipRing(ctx context.Context, r *packet.Reader, cat *cashCatalog, st *cashShopState) error {
	p, hub := s.player, economyOf(s.srv)
	bday := r.ReadInt()
	acct, err := hub.store.AccountEconomy(ctx, p.Char.AccountID)
	if err != nil {
		return err
	}
	if parseBirthdayYYYYMMDD(acct.Birthday) != bday {
		s.send(showCashShopMessagePacket(0xC4))
		return nil
	}
	payment := int(r.ReadUnsignedByte())
	r.Skip(3)
	sn := r.ReadInt()
	sentTo := r.ReadLengthPrefixedString()
	text := r.ReadLengthPrefixedString()
	entry, ok := cat.items[sn]
	wallet, err := s.cashShopWallet(ctx, payment)
	if err != nil {
		return err
	}
	if payment != cashNXCredit && payment != cashMaplePoint && payment != cashNXPrepaid ||
		!ok || !entry.OnSale || entry.Price > wallet {
		s.send(showCashShopMessagePacket(0xA5))
		return nil
	}
	partner := s.srv.memberNamed(s.world, s.channel, sentTo)
	if partner == nil || partner.now.Load().inCashShop {
		s.send(showCashShopMessagePacket(0xBE))
		return nil
	}
	if character.ItemInventoryType(entry.ItemID) != character.InventoryEquip {
		return nil
	}
	rings, ok := s.srv.store.(ringStore)
	if !ok {
		return errors.New("channel: this store keeps no rings")
	}
	_, partnerAccount, partnerJob, found, err := hub.store.CharInfoByName(ctx, partner.name)
	if err != nil || !found {
		return err
	}
	paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, payment, entry.Price)
	if err != nil {
		return err
	}
	if !paid {
		s.send(showCashShopMessagePacket(0xA5))
		return nil
	}
	mine, theirs, err := rings.CreateRings(ctx, entry.ItemID, p.Char.ID, p.Char.Name, partner.id, partner.name)
	if err != nil {
		return errors.Join(err, hub.store.ModifyCash(ctx, p.Char.AccountID, payment, entry.Price))
	}
	it := makeCashShopItem(entry, s.srv.now(), "")
	it.Equip.RingID = mine
	if err := s.lockerAdd(ctx, st, it); err != nil {
		return err
	}
	s.send(showBoughtCashRingPacket(it, partner.name, p.Char.AccountID, 0x91))
	// Java adds the partner's ring when it next enters the shop (CashShop.loadGifts). Here,
	// as for every gift, it goes into the locker now and the gift only tells of it.
	other := makeCashShopItem(entry, s.srv.now(), p.Char.Name)
	other.Equip.RingID = theirs
	giver := &cashShopper{session: s, ctx: ctx}
	if err := giver.hand(partnerJob, partnerAccount, other); err != nil {
		return err
	}
	if err := hub.store.InsertGift(ctx, partner.id, p.Char.Name, text, sn, theirs); err != nil {
		return err
	}
	p.addRing(Ring{ID: mine, PartnerRingID: theirs, PartnerID: partner.id, ItemID: entry.ItemID, PartnerName: partner.name})
	if err := hub.store.InsertNote(ctx, partner.name, p.Char.Name, text, s.srv.now().UnixMilli(), 1); err != nil {
		s.log.Error("could not send the note of a ring", "to", partner.name, "err", err)
		return nil
	}
	s.srv.showNewNotes(partner)
	return nil
}

// buyWorldTransfer pays for a move to another world, which is made when the server next
// starts (0x31). It reports whether the handler goes on to enable the shop again.
func (s *session) buyWorldTransfer(ctx context.Context, r *packet.Reader, cat *cashCatalog, st *cashShopState) (bool, error) {
	p, hub := s.player, economyOf(s.srv)
	entry, ok := cat.items[r.ReadInt()]
	wallet, err := s.cashShopWallet(ctx, cashNXPrepaid)
	if err != nil {
		return false, err
	}
	if !ok || !entry.OnSale || entry.Price > wallet {
		s.send(showCashShopMessagePacket(0))
		return true, nil
	}
	if entry.SN != worldTransferSN || !s.srv.cfg.game().AllowCashShopWorldTransfer {
		return true, nil
	}
	to, worlds := int(r.ReadInt()), s.srv.worldsVisible()
	store, ok := s.srv.store.(worldMoveStore)
	switch {
	case s.worldTransferEligibility() != 0 || to < 0 || to >= worlds || worlds <= 1 || !ok:
		s.send(showCashShopMessagePacket(0))
		return false, nil
	case to == s.world:
		s.send(showCashShopMessagePacket(0xDC))
		return false, nil
	}
	on, _, err := store.WorldCharacters(ctx, p.Char.AccountID, to)
	if err != nil {
		return false, err
	}
	if int(acctSlots(ctx, hub, p))-on < 1 || on >= worldCharacterLimit {
		s.send(showCashShopMessagePacket(0xDF))
		return false, nil
	}
	cooldown := time.Duration(s.srv.cfg.game().WorldTransferCooldown) * time.Millisecond
	registered, err := store.RegisterWorldTransfer(ctx, p.Char.ID, s.world, to, cooldown)
	if err != nil {
		return false, err
	}
	paid := false
	if registered {
		if paid, err = hub.store.SpendCash(ctx, p.Char.AccountID, cashNXPrepaid, entry.Price); err != nil {
			return false, err
		}
	}
	if !paid {
		s.send(showCashShopMessagePacket(0))
		return true, nil
	}
	it := makeCashShopItem(entry, s.srv.now(), "")
	s.send(showWorldTransferSuccessPacket(it, p.Char.AccountID))
	return true, s.lockerAdd(ctx, st, it)
}

// acctSlots is Client.getCharacterSlots.
func acctSlots(ctx context.Context, hub *economyHub, p *Player) int32 {
	acct, err := hub.store.AccountEconomy(ctx, p.Char.AccountID)
	if err != nil {
		return 0
	}
	return int32(acct.CharSlots)
}

// showNewNotes is NoteService.show: the player is sent the notes it has not read.
func (srv *Server) showNewNotes(m *member) {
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

// Port of tools/PacketCreator.java showBoughtCashRing.
func showBoughtCashRingPacket(it *character.Item, recipient string, accountID int32, result byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(result)
	addCashItemInformation(w, it, accountID, nil)
	w.WriteMapleString(recipient)
	w.WriteInt(it.ItemID)
	w.WriteShort(1) // quantity
	return w
}

// Port of tools/PacketCreator.java showWorldTransferSuccess.
func showWorldTransferSuccessPacket(it *character.Item, accountID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0xA0)
	addCashItemInformation(w, it, accountID, nil)
	return w
}
