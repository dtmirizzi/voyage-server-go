package channel

import (
	"context"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// ---- NOTE_ACTION ----

// Port of net/server/channel/handlers/NoteActionHandler.java.
func (s *session) handleNoteAction(ctx context.Context, p *packet.Reader) error {
	action := p.ReadSignedByte()
	switch action {
	case 0: // Reply to gift in cash shop
		if s.player.giftNotes <= 0 {
			break
		}
		charname := p.ReadLengthPrefixedString()
		message := p.ReadLengthPrefixedString()
		if s.player.chat.inCashShop {
			if err := s.showCashLocker(ctx); err != nil {
				return err
			}
		}
		sentAt := time.Now().UnixMilli()
		if err := s.srv.store.SendNote(ctx, message, s.player.Char.Name, charname, sentAt, 1); err != nil {
			s.log.Warn("could not send note", "from", s.player.Char.Name, "to", charname, "err", err)
		} else {
			s.player.giftNotes--
		}
	case 1: // Discard notes in game
		num := int(p.ReadSignedByte())
		p.ReadSignedByte() // unknown
		p.ReadSignedByte() // unknown
		var fame int32
		for range num {
			id := p.ReadInt()
			typ := p.ReadSignedByte() // fame flag
			if typ == 3 && p.Available() >= 4 {
				p.ReadInt() // wedding invitation number
			}
			gained, err := s.srv.store.DeleteNote(ctx, id)
			if err != nil {
				s.log.Warn("could not discard note", "id", id, "err", err)
				continue
			}
			fame += gained
		}
		if fame > 0 {
			s.npcTalk().gainFame(fame)
		}
	}
	s.send(chat.EnableActions())
	return nil
}
