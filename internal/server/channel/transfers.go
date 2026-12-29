package channel

import (
	"context"
	"database/sql"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Port of net/server/channel/handlers/TransferNameHandler.java.
// A birthday of 0 accepts any (the client sends 0 when checking without one).
func (s *session) handleNameTransfer(ctx context.Context, r *packet.Reader) error {
	_ = r.ReadInt()
	bday := r.ReadInt()
	p := s.player
	if srvCfg().CashShop.AllowNameChange != 1 {
		s.send(nameTransferRules(4))
		s.enableActions()
		return nil
	}
	if p.Char.Level < 10 {
		s.send(nameTransferRules(4))
		s.enableActions()
		return nil
	}
	hub := economyOf(s.srv)
	info, err := hub.store.AccountEconomy(ctx, p.Char.AccountID)
	if err != nil {
		s.send(nameTransferRules(4))
		s.enableActions()
		return nil
	}
	if bday != 0 && parseBirthdayYYYYMMDD(info.Birthday) != bday {
		s.send(showCashShopMessagePacket(csErrBadBirthday))
		s.enableActions()
		return nil
	}
	pending, recent, err := s.srv.store.NameChangeHistory(ctx, p.Char.ID)
	if err != nil || pending {
		s.send(nameTransferRules(1))
		s.enableActions()
		return nil
	}
	if recent {
		s.send(nameTransferRules(3))
		s.enableActions()
		return nil
	}
	s.send(nameTransferRules(0))
	return nil
}

// Port of net/server/channel/handlers/TransferWorldHandler.java.
func (s *session) handleWorldTransfer(ctx context.Context, r *packet.Reader) error {
	_ = r.ReadInt()
	bday := r.ReadInt()
	p := s.player
	if srvCfg().CashShop.AllowWorldTransfer != 1 || worldsVisible() <= 1 {
		s.send(worldTransferRules(9, s.srv))
		s.enableActions()
		return nil
	}
	if p.Char.Level < 10 {
		s.send(worldTransferRules(9, s.srv))
		s.enableActions()
		return nil
	}
	hub := economyOf(s.srv)
	info, err := hub.store.AccountEconomy(ctx, p.Char.AccountID)
	if err != nil {
		s.send(worldTransferRules(9, s.srv))
		s.enableActions()
		return nil
	}
	if bday != 0 && parseBirthdayYYYYMMDD(info.Birthday) != bday {
		s.send(showCashShopMessagePacket(csErrBadBirthday))
		s.enableActions()
		return nil
	}
	pending, recent, err := s.srv.store.WorldTransferHistory(ctx, p.Char.ID)
	if err != nil || pending {
		s.send(worldTransferRules(6, s.srv))
		s.enableActions()
		return nil
	}
	if recent {
		s.send(worldTransferRules(7, s.srv))
		s.enableActions()
		return nil
	}
	s.send(worldTransferRules(0, s.srv))
	return nil
}

// Port of net/server/channel/handlers/RemoteStoreHandler.java.
func (s *session) handleRemoteStore(ctx context.Context, _ *packet.Reader) error {
	hub := economyOf(s.srv)
	hub.mu.Lock()
	p := s.player
	hm := hub.merchantByOwner[p.Char.ID]
	if hm == nil {
		hub.mu.Unlock()
		s.send(chat.ServerNotice(chat.NoticePinkText, "You don't have a Merchant open."))
		s.enableActions()
		return nil
	}
	if hm.ownerMember == p.member {
		hm.inMaintenance = false
		hm.open = true
		hm.openedAt = s.srv.now()
		hub.mu.Unlock()
		s.send(s.srv.hiredMerchantPacket(p, hm, true, false))
		return nil
	}
	if !hm.open || hm.inMaintenance {
		hub.mu.Unlock()
		s.send(miniRoomErrorPacket(18))
		s.enableActions()
		return nil
	}
	var slot int
	for i := range hm.visitors {
		if hm.visitors[i] == nil {
			slot = i
			break
		}
	}
	hm.visitors[slot] = &shopVisitor{charID: p.Char.ID, name: p.Char.Name, member: p.member, joinedAt: s.srv.now()}
	hub.merchantByChar[p.Char.ID] = hm
	pkt := s.srv.hiredMerchantPacket(p, hm, false, false)
	joinPkt := hiredMerchantVisitorAddPacket(charLookBytes(p), p.Char.Name, slot+1)
	boxPkt := updateHiredMerchantBoxPacket(hm)
	recipients := slicesClone(merchantRecipientsLocked(hm, p.Char.ID))
	hub.mu.Unlock()

	s.send(pkt)
	for _, r := range recipients {
		r.send(joinPkt)
	}
	s.broadcastOnMap(boxPkt)
	return nil
}

// ---- packet builders ----

func nameTransferRules(error int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_CHECK_NAME_CHANGE_POSSIBLE_RESULT)
	w.WriteInt(0)
	w.WriteByteInt(error)
	w.WriteInt(0)
	return w
}

func worldTransferRules(code int, srv *Server) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_CHECK_TRANSFER_WORLD_POSSIBLE_RESULT)
	w.WriteInt(0)
	w.WriteByteInt(code)
	w.WriteInt(0)
	ok := code == 0
	w.WriteBool(ok)
	if ok {
		names := visibleWorldNames(srv)
		w.WriteInt(int32(len(names)))
		for _, n := range names {
			w.WriteMapleString(n)
		}
	}
	return w
}

// ---- Store extensions ----

func (d *DB) NameChangeHistory(ctx context.Context, charID int32) (bool, bool, error) {
	if d.sql == nil {
		return false, false, nil
	}
	row := d.sql.QueryRowContext(ctx,
		`SELECT completionTime IS NULL,
		        completionTime + INTERVAL 30 DAY > NOW()
		 FROM namechanges WHERE characterid=? ORDER BY id DESC LIMIT 1`, charID)
	var pending, recent sql.NullBool
	if err := row.Scan(&pending, &recent); err == sql.ErrNoRows {
		return false, false, nil
	} else if err != nil {
		return false, false, err
	}
	return pending.Bool, recent.Bool, nil
}

func (d *DB) WorldTransferHistory(ctx context.Context, charID int32) (bool, bool, error) {
	if d.sql == nil {
		return false, false, nil
	}
	row := d.sql.QueryRowContext(ctx,
		`SELECT completionTime IS NULL,
		        completionTime + INTERVAL 30 DAY > NOW()
		 FROM worldtransfers WHERE characterid=? ORDER BY id DESC LIMIT 1`, charID)
	var pending, recent sql.NullBool
	if err := row.Scan(&pending, &recent); err == sql.ErrNoRows {
		return false, false, nil
	} else if err != nil {
		return false, false, err
	}
	return pending.Bool, recent.Bool, nil
}

func (d *DB) CharNameExists(ctx context.Context, name string) (bool, error) {
	if d.sql == nil {
		return false, nil
	}
	row := d.sql.QueryRowContext(ctx, `SELECT 1 FROM characters WHERE name=? LIMIT 1`, name)
	var one int
	if err := row.Scan(&one); err == sql.ErrNoRows {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, nil
}

func (d *DB) RecordNameChange(ctx context.Context, charID int32, oldName, newName string) error {
	if d.sql == nil {
		return nil
	}
	_, err := d.sql.ExecContext(ctx,
		`INSERT INTO namechanges (characterid, old, new) VALUES (?, ?, ?)`, charID, oldName, newName)
	return err
}

// ---- helpers ----

func srvCfg() struct {
	CashShop struct {
		AllowNameChange    int
		AllowWorldTransfer int
	}
} {
	return struct {
		CashShop struct {
			AllowNameChange    int
			AllowWorldTransfer int
		}
	}{CashShop: struct {
		AllowNameChange    int
		AllowWorldTransfer int
	}{AllowNameChange: 1, AllowWorldTransfer: 1}}
}

func worldsVisible() int                   { return 1 }
func visibleWorldNames(_ *Server) []string { return []string{"Scania"} }
func slicesClone[T any](s []T) []T         { return append([]T(nil), s...) }
