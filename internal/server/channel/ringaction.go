package channel

import (
	"context"
	"errors"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Proposals, invitations and wishlists. Port of
// net/server/channel/handlers/RingActionHandler.java.

// The items of constants/id/ItemId.java that a proposal and a wedding are made with.
const (
	engagementBoxMoonstone = 2240000
	engagementBoxSilver    = 2240003
	caratRingBoxBase       = 2240004
	engagementBoxMax       = 2240015 // CARAT_RING_BOX_MAX
	emptyBoxMoonstone      = 4031357
	caratRingBase          = 1112300

	invitationChapel            = 4031377
	invitationCathedral         = 4031395
	receivedInvitationChapel    = 4031406
	receivedInvitationCathedral = 4031407
)

// askOther bounds the wait for another player's session, which may be waiting for this one.
const askOther = 2 * time.Second

// engagementBox is what a proposer gets for a box that was accepted; the partner gets the
// next item. Port of getEngagementBoxId.
func engagementBox(useItemID int32) int32 {
	if useItemID >= engagementBoxMoonstone && useItemID <= engagementBoxSilver {
		return emptyBoxMoonstone + 2*(useItemID-engagementBoxMoonstone)
	}
	return caratRingBase + (useItemID - caratRingBoxBase)
}

func (s *session) handleRingAction(ctx context.Context, p *packet.Reader) error {
	switch mode := p.ReadSignedByte(); mode {
	case 0: // Send proposal
		name := p.ReadLengthPrefixedString()
		s.sendEngageProposal(ctx, name, p.ReadInt())
	case 1: // Cancel proposal
		if s.player.Char.MarriageItemID/1000000 != 4 {
			s.player.Char.MarriageItemID = -1
		}
	case 2: // Accept/Deny proposal
		s.handleEngageResponse(ctx, p)
	case 3: // Break engagement
		breakMarriageRing(s, p.ReadInt())
	case 5: // Invite to wedding
		if !s.handleWeddingInvite(ctx, p) {
			return nil
		}
	case 6: // Open wedding invitation
		// Java looks for the wedding the guest is invited to. No wedding can be reserved here,
		// so there is never one to show.
	case 9: // Wishlist
		s.handleWeddingWishlist(p)
	default:
		s.log.Warn("unhandled ring action", "mode", mode)
	}
	s.enableActions()
	return nil
}

func (p *Player) haveWeddingRing() bool {
	for _, id := range weddingRings {
		if p.Char.Inventory(character.InventoryEquip).FindByID(id) != nil ||
			p.Char.Inventory(character.InventoryEquipped).FindByID(id) != nil {
			return true
		}
	}
	return false
}

func (p *Player) married() bool { return p.MarriageRing != nil && p.Char.PartnerID > 0 }

// suitor is what the one proposed to needs to know about the proposer.
type suitor struct {
	id, mapID     int32
	level, gender int
	ring          bool
}

// refusal is why a proposal cannot be made: a message of some kind, or none.
type refusal struct {
	kind chat.NoticeType
	text string
}

// sendEngageProposal checks the preconditions and asks the other. Port of
// RingActionHandler.java sendEngageProposal.
func (s *session) sendEngageProposal(ctx context.Context, name string, itemID int32) {
	me := s.player
	refuse := func(r refusal) {
		if r.text != "" {
			s.tell(r.kind, r.text)
		}
		s.send(marriageCancelled())
	}
	popup := func(text string) { refuse(refusal{chat.NoticePopup, text}) }
	switch {
	case me.married():
		popup("You're already married!")
		return
	case me.Char.PartnerID > 0:
		popup("You're already engaged!")
		return
	case me.Char.MarriageItemID > 0:
		popup("You're already engaging someone!")
		return
	}
	target := s.srv.memberNamed(s.world, s.channel, name)
	if target == nil {
		popup("Unable to find " + name + " on this channel.")
		return
	}
	if target.id == me.Char.ID {
		popup("You can't engage yourself.")
		return
	}
	from := suitor{
		id: me.Char.ID, mapID: me.Map.ID(), level: int(me.Char.Level), gender: int(me.Char.Gender),
		ring: me.haveWeddingRing(),
	}
	haveBox := s.has(itemID) && itemID >= engagementBoxMoonstone && itemID <= engagementBoxMax
	var box int32
	var room bool
	if haveBox {
		box = engagementBox(itemID)
		room = s.hasSpace(box, 1, "")
	}
	asking, cancel := context.WithTimeout(ctx, askOther)
	defer cancel()
	other := target.session
	r, err := ask(asking, other, func(them *Player) *refusal {
		popup := func(text string) *refusal { return &refusal{chat.NoticePopup, text} }
		pink := func(text string) *refusal { return &refusal{chat.NoticePinkText, text} }
		switch {
		case them.Char.Level < 50:
			return popup("You can only propose to someone level 50 or higher.")
		case from.level < 50:
			return popup("You can only propose being level 50 or higher.")
		case them.Map.ID() != from.mapID:
			return popup("Make sure your partner is on the same map!")
		case !haveBox:
			return &refusal{}
		case them.married():
			return popup("The player is already married!")
		case them.Char.PartnerID > 0 || them.Char.MarriageItemID > 0:
			return popup("The player is already engaged!")
		case them.haveWeddingRing():
			return popup("The player already holds a marriage ring...")
		case from.ring:
			return popup("You can't propose while holding a marriage ring!")
		case int(them.Char.Gender) == from.gender:
			pronoun := "female"
			if from.gender == 1 {
				pronoun = "male"
			}
			return popup("You may only propose to a " + pronoun + "!")
		case !room:
			return pink("You don't have a ETC slot available right now!")
		case !other.hasSpace(box+1, 1, ""):
			return pink("The girl you proposed doesn't have a ETC slot available right now.")
		}
		return nil
	})
	switch {
	case err != nil:
		popup("Unable to find " + name + " on this channel.")
	case r != nil:
		refuse(*r)
	default:
		me.Char.MarriageItemID = itemID
		target.send(marriageRequest(me.Char.Name, me.Char.ID))
	}
}

// Port of tools/packets/WeddingPackets.java onMarriageRequest.
func marriageRequest(name string, id int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MARRIAGE_REQUEST)
	w.WriteByteInt(0) // engage
	w.WriteMapleString(name)
	w.WriteInt(id)
	return w
}

// marriageCancelled closes the window of one who waits for an answer. Port of
// WeddingPackets.java OnMarriageResult(byte).
func marriageCancelled() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MARRIAGE_RESULT)
	w.WriteByteInt(0)
	return w
}

// engaged shows the engagement window. Port of WeddingPackets.java
// OnMarriageResult(int, Character, boolean) for one who is not yet married.
func engaged(marriageID, groomID, brideID int32, groom, bride string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MARRIAGE_RESULT)
	w.WriteByteInt(11)
	w.WriteInt(marriageID)
	w.WriteInt(groomID)
	w.WriteInt(brideID)
	w.WriteShort(1)
	// the ring shown does not matter for an engagement
	w.WriteInt(1112803)
	w.WriteInt(1112803)
	for _, name := range []string{groom, bride} {
		var fixed [13]byte
		copy(fixed[:], name)
		w.WriteBytes(fixed[:])
	}
	return w
}

// handleEngageResponse answers a proposal. Port of RingActionHandler.java, mode 2.
func (s *session) handleEngageResponse(ctx context.Context, p *packet.Reader) {
	accepted := p.ReadSignedByte() > 0
	name := p.ReadLengthPrefixedString()
	id := p.ReadInt()
	me := s.player
	source := s.srv.memberNamed(s.world, s.channel, name)
	store, ok := s.srv.store.(marriageStore)
	if source == nil || source.id != id || source.id == me.Char.ID || !ok ||
		me.Char.PartnerID > 0 || me.Char.HP <= 0 {
		return
	}
	// what the proposer's session needs of this one
	myID, myName, myMap := me.Char.ID, me.Char.Name, me.Map.ID()
	roomFor := func(item int32) bool { return s.hasSpace(item, 1, "") }
	type result struct {
		marriage, box, mapID int32
		gender               int
		name                 string
	}
	asking, cancel := context.WithTimeout(ctx, askOther)
	defer cancel()
	other := source.session
	// The proposer's side is done by the proposer's session, while this one waits for it.
	done, err := ask(asking, other, func(sp *Player) *result {
		itemID := sp.Char.MarriageItemID
		if asking.Err() != nil || itemID <= 0 || !other.has(itemID) || sp.Char.PartnerID > 0 || sp.Char.HP <= 0 {
			return nil
		}
		if !accepted {
			other.popup("She has politely declined your engagement request.")
			other.send(marriageCancelled())
			sp.Char.MarriageItemID = -1
			return nil
		}
		box := engagementBox(itemID)
		if !roomFor(box) || !other.hasSpace(box, 1, "") {
			return nil
		}
		marriage, err := store.CreateRelationship(asking, sp.Char.ID, myID)
		if err != nil {
			other.log.Error("could not engage", "err", err)
			return nil
		}
		other.takeByID(character.InventoryUse, itemID, 1, false)
		sp.Char.PartnerID, sp.Char.MarriageItemID = myID, box
		sp.RelationshipID, sp.PartnerName = marriage, myName
		sp.unsaved = true
		other.give(box, 1)
		return &result{marriage, box, sp.Map.ID(), int(sp.Char.Gender), sp.Char.Name}
	})
	if err != nil {
		if !errors.Is(err, errLeaving) {
			s.log.Warn("could not answer a proposal", "err", err)
		}
		return
	}
	if done == nil {
		return
	}
	me.Char.PartnerID, me.Char.MarriageItemID = source.id, done.box+1
	me.RelationshipID, me.PartnerName = done.marriage, done.name
	me.unsaved = true
	s.give(done.box+1, 1)
	// both see the proposer's side of it
	groomID, brideID, groom, bride := source.id, myID, done.name, myName
	if done.gender != 0 {
		groomID, brideID, groom, bride = brideID, groomID, bride, groom
	}
	window := engaged(done.marriage, groomID, brideID, groom, bride)
	source.send(window)
	s.send(window)
	source.send(partnerMoved(myID, myMap))
	s.send(partnerMoved(source.id, done.mapID))
}

// handleWeddingInvite invites a guest to a wedding, and reports whether the client is to be
// let on. Port of RingActionHandler.java, mode 5.
func (s *session) handleWeddingInvite(ctx context.Context, p *packet.Reader) bool {
	name := p.ReadLengthPrefixedString()
	p.ReadInt() // marriageId
	slot := p.ReadSignedByte()

	item := s.player.Char.Inventory(character.InventoryEtc).Item(int16(slot))
	if item == nil || item.ItemID != invitationChapel && item.ItemID != invitationCathedral {
		return true
	}
	_, bride := s.partnerOf(s.player.Char.PartnerID)
	guestID, _, err := s.srv.store.CharacterID(ctx, name)
	if err != nil || guestID <= 0 || bride == "" {
		s.tell(chat.NoticePinkText, "Unable to find "+name+"!")
		return false
	}
	// Java sends the invitation if the marriage has a reservation. No wedding can be reserved
	// here, so this is what it does without one; it takes the invitation all the same.
	s.tell(chat.NoticePinkText, "Invitation was not sent to '"+name+
		"'. Either the time for your marriage reservation already came or it was not found.")
	s.takeByID(character.InventoryEtc, item.ItemID, 1, false)
	return true
}

// handleWeddingWishlist keeps the wishes of the groom or the bride, the first time they are
// made. Port of RingActionHandler.java, mode 9.
func (s *session) handleWeddingWishlist(p *packet.Reader) {
	me, hub := s.player, misc2Of(s.srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	w := hub.weddings[channelKey{me.world, me.channel}]
	if w == nil || me.Char.ID != w.bride && me.Char.ID != w.groom {
		return
	}
	side := 0 // the bride's
	if me.Char.ID == w.groom {
		side = 1
	}
	var wishes []string
	for range min(int(p.ReadShort()), 10) {
		wishes = append(wishes, p.ReadLengthPrefixedString())
	}
	if len(w.wishes[side]) == 0 {
		w.wishes[side] = wishes
	}
}
