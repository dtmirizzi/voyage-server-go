package channel

import (
	"context"
	"database/sql"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Notes and the withdrawal of new names and worlds.
// Port of the 509 and 540 of UseCashItemHandler.java.

const (
	dueyQuickOpen     = 0x1A // the window of quick delivery
	itemNameChange    = 5400000
	itemWorldTransfer = 5401000
)

// sendCashNote sends a note to whoever is named.
// Port of service/NoteService.java sendNormal and net/packet/out/SendNoteSuccessPacket.java.
func (s *session) sendCashNote(p *packet.Reader) bool {
	to, text := p.ReadLengthPrefixedString(), p.ReadLengthPrefixedString()
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := s.srv.store.SendNote(ctx, text, s.player.Char.Name, to, s.srv.now().UnixMilli(), 0); err != nil {
		s.log.Error("could not send a note", "to", to, "err", err)
		return false
	}
	w := packet.NewOpcodeWriter(opcodes.Send_MEMO_RESULT)
	w.WriteByteInt(4)
	s.send(w)
	return true
}

// transferCanceller withdraws what waits for a restart. *DB implements it.
type transferCanceller interface {
	CancelNameChange(ctx context.Context, charID int32) (bool, error)
	CancelWorldTransfer(ctx context.Context, charID int32) (bool, error)
}

var _ transferCanceller = (*DB)(nil)

func deleted(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// CancelNameChange is client/Character.java cancelPendingNameChange.
func (d *DB) CancelNameChange(ctx context.Context, charID int32) (bool, error) {
	return deleted(d.sql.ExecContext(ctx, "DELETE FROM namechanges WHERE characterid=? AND completionTime IS NULL", charID))
}

// CancelWorldTransfer is client/Character.java cancelPendingWorldTranfer.
func (d *DB) CancelWorldTransfer(ctx context.Context, charID int32) (bool, error) {
	return deleted(d.sql.ExecContext(ctx, "DELETE FROM worldtransfers WHERE characterid=? AND completionTime IS NULL", charID))
}

// cancelTransfer takes back a name or world that was bought. The item goes even if there
// was nothing to take back.
// Port of PacketCreator.java showNameChangeCancel and showWorldTransferCancel.
func (s *session) cancelTransfer(id int32, p *packet.Reader) bool {
	p.ReadSignedByte()
	p.ReadInt()
	if id != itemNameChange && id != itemWorldTransfer {
		return true
	}
	store, ok := s.srv.store.(transferCanceller)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	op, failed, do := opcodes.Send_CANCEL_NAME_CHANGE_RESULT, 1, store.CancelNameChange
	if id == itemWorldTransfer {
		op, failed, do = opcodes.Send_CANCEL_TRANSFER_WORLD_RESULT, 2, store.CancelWorldTransfer
	}
	done, err := do(ctx, s.player.Char.ID)
	if err != nil { // Java answers a failure and uses the item up
		s.log.Error("could not take back a transfer", "item", id, "err", err)
	}
	w := packet.NewOpcodeWriter(op)
	if done {
		w.WriteByteInt(0)
	} else {
		w.WriteByteInt(failed)
		w.WriteByteInt(0)
	}
	s.send(w)
	return true
}
