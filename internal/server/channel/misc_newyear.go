package channel

import (
	"context"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

const (
	newYearCard         = 2160101
	newYearCardSent     = 4300000
	newYearCardReceived = 4301000
)

// The kinds of NEW_YEAR_CARD_RES.
const (
	newYearSent    = 4
	newYearFailed  = 5
	newYearGot     = 6
	newYearShow    = 0xD
	newYearWaiting = 0xC
	newYearDropped = "[New Year] The sender of the New Year card already dropped it. Nothing to receive."
)

// Why a card was not sent.
const (
	newYearToSelf    = 0xF
	newYearNoSpace   = 0x10
	newYearNoCard    = 0x11
	newYearWrongSlot = 0x12
	newYearNobody    = 0x13
	newYearBadItem   = 0x14
)

func newYearResult(kind int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_NEW_YEAR_CARD_RES)
	w.WriteByteInt(kind)
	return w
}

// newYearWhole is the port of tools/PacketCreator.java encodeNewYearCard.
func newYearWhole(kind int, c *NewYearCard) *packet.Writer {
	at := func(ms int64) int64 {
		if ms == 0 {
			return 0
		}
		return fileTime(ms)
	}
	w := newYearResult(kind)
	w.WriteInt(c.ID)
	w.WriteInt(c.SenderID)
	w.WriteMapleString(c.SenderName)
	w.WriteBool(c.SenderDiscarded)
	w.WriteLong(at(c.SentAt))
	w.WriteInt(c.ReceiverID)
	w.WriteMapleString(c.ReceiverName)
	w.WriteBool(c.ReceiverDiscarded)
	w.WriteBool(c.Received)
	w.WriteLong(at(c.ReceivedAt))
	w.WriteMapleString(c.Message)
	return w
}

// handleNewYearCard sends a new year card, or accepts one.
//
// Port of net/server/channel/handlers/NewYearCardHandler.java.
func (s *session) handleNewYearCard(ctx context.Context, p *packet.Reader) error {
	if s.npcTalk().game() == nil {
		return nil
	}
	if p.ReadSignedByte() != 0 {
		return s.acceptNewYearCard(ctx, p.ReadInt())
	}
	why, err := s.sendNewYearCard(ctx, p)
	if why != 0 {
		w := newYearResult(newYearFailed)
		w.WriteByteInt(why)
		s.send(w)
	}
	return err
}

// sendNewYearCard returns why it did not, or 0.
func (s *session) sendNewYearCard(ctx context.Context, p *packet.Reader) (why int, err error) {
	me, t := s.player, s.npcTalk()
	use := me.Char.Inventory(character.InventoryUse)
	if use.FindByID(newYearCard) == nil {
		return newYearNoCard, nil
	}
	slot, item := p.ReadShort(), p.ReadInt()
	if item/10000 != newYearCard/10000 {
		return newYearBadItem, nil
	}
	if it := use.Item(slot); it == nil || it.ItemID != item {
		return newYearWrongSlot, nil
	}
	if !t.canHold([]script.ItemStack{{ID: newYearCardSent, Quantity: 1}}) {
		return newYearNoSpace, nil
	}
	to := p.ReadLengthPrefixedString()
	receiver, world, err := s.srv.store.CharacterID(ctx, to)
	if err != nil {
		return 0, err
	}
	if receiver < 0 || world != s.world {
		return newYearNobody, nil
	}
	if receiver == me.Char.ID {
		return newYearToSelf, nil
	}
	card := NewYearCard{
		SenderID: me.Char.ID, SenderName: me.Char.Name, ReceiverID: receiver, ReceiverName: to,
		Message: p.ReadLengthPrefixedString(), SentAt: s.srv.now().UnixMilli(),
	}
	if card.ID, err = s.srv.store.AddNewYearCard(ctx, card); err != nil {
		return 0, err
	}
	me.NewYearCards = append(me.NewYearCards, card)
	t.remove(character.InventoryUse, newYearCard, 1)
	s.send(showItemGain(newYearCard, -1))
	if t.addByID(t.game().book, newYearCardSent, 1, -1) {
		s.send(showItemGain(newYearCardSent, 1))
	}
	s.send(newYearWhole(newYearSent, &card))
	// Its reminders start at once. Port of the startNewYearCardTask of the handler.
	if there, _ := s.srv.findOnlineByID(s.world, receiver); there != nil {
		there.send(newYearArrived(card.ID, card.SenderName))
	}
	return 0, nil
}

func (s *session) acceptNewYearCard(ctx context.Context, id int32) error {
	me, t := s.player, s.npcTalk()
	card, err := s.srv.store.NewYearCard(ctx, id)
	switch {
	case err != nil:
		return err
	case card == nil, card.ReceiverID == me.Char.ID && !card.Received && card.SenderDiscarded:
		s.tell(chat.NoticeLightBlue, newYearDropped)
		return nil
	case card.ReceiverID != me.Char.ID || card.Received:
		return nil
	case !t.canHold([]script.ItemStack{{ID: newYearCardReceived, Quantity: 1}}):
		w := newYearResult(newYearFailed)
		w.WriteByteInt(newYearNoSpace)
		s.send(w)
		return nil
	}
	card.Received, card.ReceivedAt = true, s.srv.now().UnixMilli()
	if err := s.srv.store.AcceptNewYearCard(ctx, id, time.UnixMilli(card.ReceivedAt)); err != nil {
		return err
	}
	if t.addByID(t.game().book, newYearCardReceived, 1, -1) {
		s.send(showItemGain(newYearCardReceived, 1))
	}
	if card.Message != "" {
		s.tell(chat.NoticeLightBlue, "[New Year] "+card.SenderName+": "+card.Message)
	}
	me.NewYearCards = append(me.NewYearCards, *card)
	s.srv.publish(me) // it is seen
	s.send(newYearWhole(newYearGot, card))
	shown := func(of int32) *packet.Writer {
		w := newYearResult(newYearShow)
		w.WriteInt(id)
		w.WriteInt(of)
		return w
	}
	s.toMap(shown(me.Char.ID))

	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	if sender := s.srv.player(s.world, card.SenderID); sender != nil {
		v := sender.now.Load()
		where := fieldKey{sender.world, sender.channel, v.mapID, v.instance}
		s.srv.onField(where, func(o *member, _ *view) { o.send(shown(sender.id)) })
		sender.send(chat.ServerNotice(chat.NoticeLightBlue, "[New Year] Your addressee successfully received the New Year card."))
		got := *card
		sender.session.post(func(o *Player) { // so that the sender's own copy says so
			for i := range o.NewYearCards {
				if o.NewYearCards[i].ID == got.ID {
					o.NewYearCards[i] = got
				}
			}
			s.srv.publish(o)
		})
	}
	return nil
}
