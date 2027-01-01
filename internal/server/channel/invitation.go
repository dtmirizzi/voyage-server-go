package channel

import (
	"context"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Invitations to a wedding. Port of RingActionHandler.java, modes 5 and 6.

// handleWeddingInvite invites a guest to a wedding, and reports whether the client is to be
// let on.
func (s *session) handleWeddingInvite(ctx context.Context, p *packet.Reader) bool {
	name := p.ReadLengthPrefixedString()
	marriageID := p.ReadInt()
	slot := p.ReadSignedByte()

	me := s.player
	item := me.Char.Inventory(character.InventoryEtc).Item(int16(slot))
	if item == nil || item.ItemID != invitationChapel && item.ItemID != invitationCathedral {
		return true
	}
	_, bride := s.partnerOf(me.Char.PartnerID)
	guest, _, err := s.srv.store.CharacterID(ctx, name)
	if err != nil || guest <= 0 || bride == "" {
		s.tell(chat.NoticePinkText, "Unable to find "+name+"!")
		return false
	}
	s.invite(ctx, marriageID, guest, name, bride)
	s.takeByID(character.InventoryEtc, item.ItemID, 1, false)
	return true
}

// invite adds a guest to a booked wedding and sends the invitation.
func (s *session) invite(ctx context.Context, marriageID, guest int32, name, bride string) {
	srv, me := s.srv, s.player
	isCathedral, booked := srv.queuedWedding(me.world, marriageID)
	if !booked {
		s.tell(chat.NoticePinkText, "Invitation was not sent to '"+name+
			"'. Either the time for your marriage reservation already came or it was not found.")
		return
	}
	if !srv.addWeddingGuest(me.world, marriageID, guest) {
		s.tell(chat.NoticePinkText, "'"+name+"' is already invited for your marriage.")
		return
	}
	invitation := int32(receivedInvitationChapel)
	if isCathedral {
		invitation = receivedInvitationCathedral
	}
	hub := misc2Of(srv)
	hub.mu.Lock()
	hall := hub.channelHall(srv, channelKey{me.world, me.channel})
	status, start := hall.reservationStatus(marriageID, venueOf(isCathedral)), hall.start
	hub.mu.Unlock()
	if status <= 0 {
		s.tell(chat.NoticePinkText, "Wedding is already under way. You cannot invite any more guests for the event.")
		return
	}
	// Channel.java getWeddingTicketExpireTime of the slot after the wedding's
	expires := start.Add(time.Duration(status+1) * srv.weddingInterval()).UnixMilli()
	welcome := "You've been invited to " + me.Char.Name + " and " + bride + "'s Wedding!"
	online, _ := srv.findOnlineByID(me.world, guest)
	if online != nil && s.handOver(ctx, online, invitation, expires, "[Wedding] "+welcome) {
		return
	}
	message := welcome + " Receive your invitation from Duey!"
	if online != nil {
		online.send(chat.ServerNotice(chat.NoticeType(6), "[Wedding] "+message))
	} else if err := srv.store.SendNote(ctx, message, me.Char.Name, name, srv.now().UnixMilli(), 0); err != nil {
		s.log.Error("could not send an invitation note", "to", name, "err", err)
	}
	if hub.db == nil {
		s.log.Error("there is nowhere that parcels are kept", "guest", guest)
		return
	}
	ticket := character.NewItem(invitation, 0, 1)
	ticket.SetExpiration(expires)
	if _, err := hub.addParcel(ctx, guest, parcel{from: me.Char.Name, item: ticket, sent: srv.now()}, false); err != nil {
		s.log.Error("could not send an invitation by parcel", "to", name, "err", err)
	}
}

// handOver puts the invitation into the inventory of a guest who is online, if it fits.
func (s *session) handOver(ctx context.Context, guest *member, itemID int32, expires int64, welcome string) bool {
	give := func(p *Player) bool {
		o := p.session
		if !o.hasSpace(itemID, 1, "") || !o.npcTalk().addByID(o.srv.book(), itemID, 1, expires) {
			return false
		}
		o.tell(chat.NoticeType(6), welcome)
		return true
	}
	if guest == s.player.member {
		return give(s.player)
	}
	asking, cancel := context.WithTimeout(ctx, askOther)
	defer cancel()
	given, err := ask(asking, guest.session, give)
	if err != nil {
		s.log.Warn("could not hand over an invitation", "guest", guest.id, "err", err)
	}
	return given
}

// openWeddingInvitation shows a guest whose wedding the invitation is for.
func (s *session) openWeddingInvitation(p *packet.Reader) {
	slot := p.ReadInt()
	itemID := p.ReadInt()
	if itemID != receivedInvitationChapel && itemID != receivedInvitationCathedral {
		return
	}
	me := s.player
	it := me.Char.Inventory(character.InventoryEtc).Item(int16(int8(slot)))
	if it == nil || it.ItemID != itemID {
		return
	}
	groom, bride, ok := s.srv.coupleForGuest(me.world, me.Char.ID, itemID == receivedInvitationCathedral)
	if !ok {
		return
	}
	s.send(invitationCard(s.srv.characterName(groom), s.srv.characterName(bride)))
}

// Port of tools/packets/WeddingPackets.java sendWeddingInvitation.
func invitationCard(groom, bride string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MARRIAGE_RESULT)
	w.WriteByteInt(15)
	w.WriteMapleString(groom)
	w.WriteMapleString(bride)
	w.WriteShort(1)
	return w
}
