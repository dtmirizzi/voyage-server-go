package channel

import (
	"context"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// ---- NOTE_ACTION ----

// Port of net/server/channel/handlers/NoteActionHandler.java.
func (s *session) handleNoteAction(ctx context.Context, p *packet.Reader) error {
	action := p.ReadSignedByte()
	switch action {
	case 0: // Reply to gift in cash shop
		charname := p.ReadLengthPrefixedString()
		message := p.ReadLengthPrefixedString()
		sentAt := time.Now().UnixMilli()
		if err := s.srv.store.SendNote(ctx, message, s.player.Char.Name, charname, sentAt, 1); err != nil {
			s.log.Warn("could not send note", "from", s.player.Char.Name, "to", charname, "err", err)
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
			s.player.Char.GainFame(fame)
		}
	}
	s.send(chat.EnableActions())
	return nil
}

// ---- RING_ACTION ----

// Port of net/server/channel/handlers/RingActionHandler.java.
func (s *session) handleRingAction(ctx context.Context, p *packet.Reader) error {
	mode := p.ReadSignedByte()
	switch mode {
	case 0: // Send proposal
		name := p.ReadLengthPrefixedString()
		itemID := p.ReadInt()
		s.sendEngageProposal(name, itemID)
	case 1: // Cancel proposal
		if s.player.Char.MarriageItemID/1000000 != 4 {
			s.player.Char.MarriageItemID = -1
		}
	case 2: // Accept/Deny proposal
		s.handleEngageResponse(ctx, p)
	case 3: // Break engagement
		wItemID := p.ReadInt()
		breakMarriageRing(s, wItemID)
	case 5: // Invite to wedding
		s.handleWeddingInvite(ctx, p)
	case 6: // Open wedding invitation
		slot := int16(p.ReadInt())
		invitationID := p.ReadInt()
		s.handleWeddingInvitation(slot, invitationID)
	case 9: // Wishlist
		s.handleWeddingWishlist(p)
	}
	s.send(chat.EnableActions())
	return nil
}

// sendEngageProposal checks preconditions and sends an engagement request.
// Port of RingActionHandler.sendEngageProposal.
func (s *session) sendEngageProposal(name string, itemID int32) {
	me := s.player
	if me.Char.MarriageItemID > 0 {
		s.tell(chat.NoticePinkText, "You're already engaging someone!")
		return
	}
	if me.Char.PartnerID > 0 || me.RelationshipID > 0 {
		s.tell(chat.NoticePinkText, "You're already engaged!")
		return
	}
	if me.MarriageRing != nil && me.MarriageRing.Worn {
		s.tell(chat.NoticePinkText, "You can't propose while holding a marriage ring!")
		return
	}

	target := s.srv.memberNamed(s.world, s.channel, name)
	if target == nil {
		s.tell(chat.NoticePinkText, "Unable to find "+name+" on this channel.")
		return
	}
	if target.id == me.Char.ID {
		s.tell(chat.NoticePinkText, "You can't engage yourself.")
		return
	}
	if !s.has(itemID) {
		return
	}

	// Access target player data through its session.
	tp := target.session.player
	if tp == nil {
		s.tell(chat.NoticePinkText, "Unable to find "+name+" on this channel.")
		return
	}
	if tp.Char.Level < 50 {
		s.tell(chat.NoticePinkText, "You can only propose to someone level 50 or higher.")
		return
	}
	if me.Char.Level < 50 {
		s.tell(chat.NoticePinkText, "You can only propose being level 50 or higher.")
		return
	}
	if tp.Map.ID() != me.Map.ID() {
		s.tell(chat.NoticePinkText, "Make sure your partner is on the same map!")
		return
	}
	if tp.Char.PartnerID > 0 || tp.Char.MarriageItemID > 0 {
		s.tell(chat.NoticePinkText, "The player is already engaged!")
		return
	}
	if tp.Char.Gender == me.Char.Gender {
		pronoun := "male"
		if me.Char.Gender == 1 {
			pronoun = "female"
		}
		s.tell(chat.NoticePinkText, "You may only propose to a "+pronoun+"!")
		return
	}

	me.Char.MarriageItemID = itemID
	// Send proposal packet to the target: port of WeddingPackets.onMarriageRequest.
	target.send(marriageRequest(me.Char.Name, me.Char.ID))
}

// marriageRequest builds the proposal notification packet.
// Port of tools/packets/WeddingPackets.java onMarriageRequest.
func marriageRequest(name string, id int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MARRIAGE_REQUEST)
	w.WriteMapleString(name)
	w.WriteInt(id)
	return w
}

// handleEngageResponse processes the accept/deny of a proposal.
// Port of RingActionHandler.handlePacket mode 2.
func (s *session) handleEngageResponse(ctx context.Context, p *packet.Reader) {
	accepted := p.ReadSignedByte() > 0
	name := p.ReadLengthPrefixedString()
	id := p.ReadInt()

	me := s.player
	source := s.srv.memberNamed(s.world, s.channel, name)
	if source == nil {
		s.send(chat.EnableActions())
		return
	}
	sp := source.session.player
	if sp == nil {
		s.send(chat.EnableActions())
		return
	}

	itemID := sp.Char.MarriageItemID
	if me.Char.PartnerID > 0 || source.id != id || itemID <= 0 || !s.has(itemID) || sp.Char.PartnerID > 0 {
		s.send(chat.EnableActions())
		return
	}

	if !accepted {
		source.send(chat.ServerNotice(chat.NoticePinkText, "She has politely declined your engagement request."))
		sp.Char.MarriageItemID = -1
		return
	}

	// Accepted: create relationship.
	sp.Char.PartnerID = me.Char.ID
	me.Char.PartnerID = source.id
	me.RelationshipID = source.id
	sp.RelationshipID = me.Char.ID

	// Send engagement confirmation packets.
	source.send(marriageResult(source.id, me.Char.Name, false))
	s.send(marriageResult(me.Char.ID, me.Char.Name, false))
	source.send(partnerMoved(me.Char.ID, me.Map.ID()))
	s.send(partnerMoved(source.id, sp.Map.ID()))
}

// marriageResult builds the marriage result packet.
// Port of tools/packets/WeddingPackets.java OnMarriageResult.
func marriageResult(charID int32, partnerName string, married bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MARRIAGE_RESULT)
	if married {
		w.WriteByteInt(3) // married
	} else {
		w.WriteByteInt(1) // engaged
	}
	w.WriteInt(charID)
	w.WriteMapleString(partnerName)
	return w
}

// breakMarriageRing handles breaking a ring or engagement token.
// Port of RingActionHandler.breakMarriageRing.
func breakMarriageRing(s *session, wItemID int32) {
	chr := s.player
	weddingRing := wItemID/10 == 111280
	weddingToken := wItemID/10000 == 403

	if weddingRing && chr.Char.PartnerID > 0 {
		breakMarriage(s)
	} else if weddingToken && chr.Char.PartnerID > 0 {
		breakEngagement(s)
	}
}

// breakMarriage ends a marriage. Port of RingActionHandler.breakMarriage.
func breakMarriage(s *session) {
	chr := s.player
	partnerID := chr.Char.PartnerID
	if partnerID <= 0 {
		return
	}

	partner := s.srv.player(s.world, partnerID)
	if partner != nil {
		partner.send(chat.ServerNotice(chat.NoticePinkText, chr.Char.Name+" has decided to break up the marriage."))
		partner.send(partnerMoved(0, 0))
		pp := partner.session.player
		if pp != nil {
			pp.Char.PartnerID = -1
			pp.Char.MarriageItemID = -1
			pp.MarriageRing = nil
		}
	}

	s.tell(chat.NoticePinkText, "You have successfully broken the marriage with "+characterNameByID(s, partnerID)+".")
	s.send(partnerMoved(0, 0))
	chr.Char.PartnerID = -1
	chr.Char.MarriageItemID = -1
	chr.MarriageRing = nil
}

// breakEngagement ends an engagement. Port of RingActionHandler.breakEngagement.
func breakEngagement(s *session) {
	chr := s.player
	partnerID := chr.Char.PartnerID
	marriageItemID := chr.Char.MarriageItemID
	if partnerID <= 0 {
		return
	}

	partner := s.srv.player(s.world, partnerID)
	if partner != nil {
		partner.send(chat.ServerNotice(chat.NoticePinkText, chr.Char.Name+" has decided to break up the engagement."))
		partner.send(partnerMoved(0, 0))
		pp := partner.session.player
		if pp != nil {
			pp.Char.PartnerID = -1
			pp.Char.MarriageItemID = -1
		}
	}

	if marriageItemID > 0 {
		inv := chr.Char.Inventory(character.InventoryEtc)
		it := inv.FindByID(marriageItemID)
		if it != nil {
			_ = inv.RemoveItem(it.Position, 1, false)
		}
	}
	s.tell(chat.NoticePinkText, "You have successfully broken the engagement with "+characterNameByID(s, partnerID)+".")
	s.send(partnerMoved(0, 0))
	chr.Char.PartnerID = -1
	chr.Char.MarriageItemID = -1
}

// characterNameByID returns the name of a character by id, or "?" if unknown.
func characterNameByID(s *session, id int32) string {
	if m := s.srv.player(s.world, id); m != nil {
		return m.name
	}
	return "?"
}

// handleWeddingInvite handles inviting a guest to a wedding (mode 5).
// Port of RingActionHandler.handlePacket mode 5.
func (s *session) handleWeddingInvite(ctx context.Context, p *packet.Reader) {
	name := p.ReadLengthPrefixedString()
	p.ReadInt() // marriageId
	slot := p.ReadSignedByte()

	item := s.player.Char.Inventory(character.InventoryEtc).Item(int16(slot))
	if item == nil {
		s.send(chat.EnableActions())
		return
	}
	itemID := item.ItemID
	if (itemID != 4211000 && itemID != 4213000) || !s.has(itemID) {
		s.send(chat.EnableActions())
		return
	}

	groom := s.player.Char.Name
	bride := characterNameByID(s, s.player.Char.PartnerID)
	if bride == "" || bride == "?" {
		s.tell(chat.NoticePinkText, "Unable to find "+name+"!")
		return
	}

	guestID, _, err := s.srv.store.CharacterID(ctx, name)
	if err != nil || guestID <= 0 {
		s.tell(chat.NoticePinkText, "Unable to find "+name+"!")
		return
	}

	baseMessage := "You've been invited to " + groom + " and " + bride + "'s Wedding!"
	guest := s.srv.player(s.world, guestID)
	if guest != nil {
		guest.send(chat.ServerNotice(chat.NoticePinkText, "[Wedding] "+baseMessage))
	} else {
		_ = s.srv.store.SendNote(ctx, baseMessage+" Receive your invitation from Duey!", groom, name, time.Now().UnixMilli(), 0)
	}

	inv := s.player.Char.Inventory(character.ItemInventoryType(itemID))
	if it := inv.FindByID(itemID); it != nil {
		_ = inv.RemoveItem(it.Position, 1, false)
	}
}

// handleWeddingInvitation opens a wedding invitation (mode 6).
func (s *session) handleWeddingInvitation(slot int16, invitationID int32) {
	if invitationID != 4211001 && invitationID != 4213001 {
		s.send(chat.EnableActions())
		return
	}
	item := s.player.Char.Inventory(character.InventoryEtc).Item(slot)
	if item == nil || item.ItemID != invitationID {
		s.send(chat.EnableActions())
		return
	}
}

// handleWeddingWishlist handles the wedding wishlist (mode 9).
func (s *session) handleWeddingWishlist(p *packet.Reader) {
	amount := int(p.ReadShort())
	if amount > 10 {
		amount = 10
	}
	for range amount {
		p.ReadLengthPrefixedString() // wishlist item name
	}
}
