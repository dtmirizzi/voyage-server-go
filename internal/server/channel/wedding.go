package channel

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The ceremony: presents, wishlists and blessings. The wedding is the event instance that
// its script made with newMarriage. Port of server/Marriage.java.

const (
	weddingAltar = 680000210

	giftRegistry    = 0x09
	giftsOfWishlist = 0x0A
	giftSent        = 0x0B
	giftTooMany     = 0x0C
	giftFailed      = 0x0E
	giftList        = 0x0F
)

// marriageInstance is client/Character.java getMarriageInstance: the wedding that the
// player is in, or nil.
func (s *session) marriageInstance() *script.EventInstance {
	if in := s.eventInstance(); in != nil && in.IsMarriage() {
		return in
	}
	return nil
}

// spouseOf tells whether the player marries here, and if so whether it is the groom.
// Port of Marriage.java isMarriageGroom.
func spouseOf(in *script.EventInstance, id int32) (groom, ok bool) {
	groomID, hasGroom := in.IntValue("groomId")
	brideID, hasBride := in.IntValue("brideId")
	switch {
	case !hasGroom || !hasBride:
		return false, false
	case id == groomID:
		return true, true
	}
	return false, id == brideID
}

func giftKey(groom bool) string {
	if groom {
		return "groomGiftlist"
	}
	return "brideGiftlist"
}

func wishKey(groom bool) string {
	if groom {
		return "groomWishlist"
	}
	return "brideWishlist"
}

// wishlist is Marriage.java getWishlistItems, which splits as Java does: the empty strings
// at the end are dropped, but an empty list is one empty string.
func wishlist(in *script.EventInstance, groom bool) []string {
	value := in.Property(wishKey(groom))
	if value == nil {
		return nil
	}
	if *value == "" {
		return []string{""}
	}
	all := strings.Split(*value, "\r\n")
	for len(all) > 0 && all[len(all)-1] == "" {
		all = all[:len(all)-1]
	}
	return all
}

func gifts(in *script.EventInstance, groom bool) []*character.Item {
	all, _ := in.GetObjectProperty(giftKey(groom)).([]*character.Item)
	return slices.Clone(all)
}

// weddingResult is the port of onWeddingGiftResult in tools/packets/WeddingPackets.java.
func (srv *Server) weddingResult(p *Player, mode int, wishes []string, items []*character.Item) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_WEDDING_GIFT_RESULT)
	w.WriteByteInt(mode)
	if mode == giftSent || mode == giftRegistry {
		w.WriteByteInt(len(wishes))
		for _, name := range wishes {
			w.WriteMapleString(name)
		}
	}
	if mode == giftsOfWishlist || mode == giftSent || mode == giftList {
		w.WriteLong(32)
		w.WriteByteInt(len(items))
		for _, it := range items {
			srv.addItemDetails(w, p, it)
		}
	}
	return w
}

// saveGifts stores what a character has not collected yet.
func (h *misc2Hub) saveGifts(ctx context.Context, owner int32, items []*character.Item) error {
	if h.db == nil {
		return nil
	}
	return inTx(ctx, h.db, func(tx *sql.Tx) error {
		return saveStoreItems(ctx, tx, character.StoreMarriageGifts, owner, items)
	})
}

// handleWeddingAction gives a present at a wedding, or collects one.
// Port of net/server/channel/handlers/WeddingHandler.java.
func (s *session) handleWeddingAction(ctx context.Context, p *packet.Reader) error {
	switch mode := p.ReadSignedByte(); mode {
	case 6:
		return s.giveWeddingGift(ctx, p)
	case 7:
		p.Skip(1) // the inventory
		return s.takeWeddingGift(ctx, int(p.ReadSignedByte()))
	default: // 8 is leaving the registry
		if mode != 8 {
			s.log.Warn("unhandled wedding mode", "mode", mode)
		}
		s.enableActions()
	}
	return nil
}

// takeWeddingGift gives the groom or the bride a present: at the wedding, or later from the
// NPC that keeps them.
func (s *session) takeWeddingGift(ctx context.Context, pos int) error {
	me, hub := s.player, misc2Of(s.srv)
	in := s.marriageInstance()
	var groom bool
	var items []*character.Item
	wishes := []string{""}
	if in != nil {
		var ok bool
		if groom, ok = spouseOf(in, me.Char.ID); !ok {
			return nil
		}
		items, wishes = gifts(in, groom), wishlist(in, groom)
	} else {
		if hub.db == nil {
			s.enableActions()
			return nil
		}
		var err error
		if items, err = loadStoreItems(ctx, hub.db, character.StoreMarriageGifts, me.Char.ID); err != nil {
			return err
		}
	}
	refuse := func(why string) error {
		s.popup(why)
		s.send(s.srv.weddingResult(me, giftFailed, wishes, items))
		return nil
	}
	if pos < 0 || pos >= len(items) {
		return refuse("You have already collected this item.")
	}
	it := items[pos]
	if !s.hasSpace(it.ItemID, it.Quantity, it.Owner) {
		return refuse("Free a slot on your inventory before collecting this item.")
	}
	if in != nil {
		in.UpdateObject(giftKey(groom), func(old any) any {
			all, _ := old.([]*character.Item)
			return slices.DeleteFunc(slices.Clone(all), func(o *character.Item) bool { return o == it })
		})
		items = gifts(in, groom)
	} else {
		items = slices.Delete(items, pos, pos+1)
	}
	if err := hub.saveGifts(ctx, me.Char.ID, items); err != nil {
		return err
	}
	s.addFromDrop(it.Copy())
	s.send(s.srv.weddingResult(me, giftList, wishes, items))
	return nil
}

// giveWeddingGift gives to the groom or the bride: the one whose registry the guest has
// last looked at.
func (s *session) giveWeddingGift(ctx context.Context, p *packet.Reader) error {
	me, hub := s.player, misc2Of(s.srv)
	slot, id, quantity := p.ReadShort(), p.ReadInt(), p.ReadShort()
	in := s.marriageInstance()
	inv := me.Char.Inventory(character.ItemInventoryType(id))
	if in == nil || inv == nil {
		s.enableActions()
		return nil
	}
	// Marriage.java giftItemToSpouse. Java's handler ignores what is not a number.
	selection, ok := in.IntValue("wishlistSelection")
	if !ok {
		return nil
	}
	groom := selection == 0
	counter := "giftedItemB"
	if groom {
		counter = "giftedItemG"
	}
	counter += strconv.Itoa(int(me.Char.ID))
	count, ok := in.IntValue(counter)
	spouseKey := "brideId"
	if groom {
		spouseKey = "groomId"
	}
	to, known := in.IntValue(spouseKey)
	if !ok || !known {
		return nil
	}
	wishes := wishlist(in, groom)
	answer := func(mode int) error {
		s.send(s.srv.weddingResult(me, mode, wishes, nil))
		return nil
	}
	switch {
	case count >= s.srv.cfg.game().WeddingGiftLimit:
		return answer(giftTooMany)
	case to == me.Char.ID || in.PlayerByID(to) == nil:
		return answer(giftFailed)
	}
	it := inv.Item(slot)
	switch {
	case it != nil && s.srv.isUntradeable(it):
		return answer(giftFailed)
	case it == nil || it.ItemID != id || quantity < 1 || quantity > it.Quantity:
		return nil // Java answers nothing
	}
	gift := it.Copy()
	gift.Quantity = quantity
	clearKarma(gift)
	in.UpdateObject(giftKey(groom), func(old any) any {
		all, _ := old.([]*character.Item)
		return append(slices.Clone(all), gift)
	})
	in.SetProperty(counter, strconv.Itoa(int(count)+1))
	if err := hub.saveGifts(ctx, to, gifts(in, groom)); err != nil {
		return err
	}
	s.take(inv, it, quantity, false)
	s.send(s.srv.weddingResult(me, giftSent, wishes, []*character.Item{gift}))
	return nil
}

// handleWeddingBlessing is a guest's blessing at the altar.
// Port of net/server/channel/handlers/WeddingTalkMoreHandler.java.
func (s *session) handleWeddingBlessing() {
	me := s.player
	in := s.eventInstance()
	if in == nil || me.Map.ID() != weddingAltar {
		return
	}
	if _, couple := spouseOf(in, me.Char.ID); couple {
		return
	}
	stage, _ := in.IntValue("weddingStage")
	blessings, _ := in.IntValue("guestBlessings")
	if _, blessed := in.GridStatus(me.Char.ID); stage != 1 || blessings != 1 || blessed {
		return
	}
	in.SetGrid(me.Char.ID, 1)
	s.tell(chat.NoticePinkText, "High Priest John: Your blessings have been added to their love. What a noble act for a lovely couple!")
	if s.srv.cfg.game().WeddingBlesserShowFX {
		s.showBlessing()
		return
	}
	for _, key := range []string{"groomId", "brideId"} {
		id, _ := in.IntValue(key)
		if m, _ := s.srv.findOnlineByID(me.world, id); m != nil && in.PlayerByID(id) != nil {
			m.session.later(func(p *Player) { p.session.showBlessing() })
		}
	}
}

// showBlessing shows the effect of a blessing on the player.
// Port of showBlessing of WeddingTalkMoreHandler.java.
func (s *session) showBlessing() {
	own := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	own.WriteByteInt(9)
	s.send(own)
	shown := ints(opcodes.Send_SHOW_FOREIGN_EFFECT, s.player.Char.ID)
	shown.WriteByteInt(9)
	s.showOthers(shown)
}

// handleWeddingTalk is what a player at a wedding asks to see of the ceremony.
// Port of net/server/channel/handlers/WeddingTalkHandler.java.
func (s *session) handleWeddingTalk(p *packet.Reader) {
	guest := false
	if p.ReadSignedByte() == 1 {
		if in := s.eventInstance(); in != nil {
			_, couple := spouseOf(in, s.player.Char.ID)
			guest = !couple
		}
	}
	if guest {
		w := ints(opcodes.Send_WEDDING_PROGRESS)
		w.WriteByteInt(2)
		w.WriteInt(0)
		w.WriteInt(0)
		s.send(w)
	} else {
		s.send(ints(opcodes.Send_WEDDING_CEREMONY_END, 0, 0))
	}
	s.send(chat.EnableActions())
}

// handleWeddingWishlist keeps the wishes of the groom or the bride, the first time they are
// made. Port of RingActionHandler.java, mode 9.
func (s *session) handleWeddingWishlist(p *packet.Reader) {
	in := s.eventInstance()
	if in == nil {
		return
	}
	groom, ok := spouseOf(in, s.player.Char.ID)
	if !ok {
		return
	}
	var wishes strings.Builder
	for range min(int(p.ReadShort()), 10) {
		wishes.WriteString(p.ReadLengthPrefixedString() + "\r\n")
	}
	in.UpdateProperty(wishKey(groom), func(old string, set bool) (string, bool) {
		return wishes.String(), set && old == ""
	})
}

// ---- WeddingHost ----

// SendMarriageWishlist shows a spouse's own presents, or a guest what one of them wishes.
// Port of NPCConversationManager.java sendMarriageWishlist.
func (t *npcTalk) SendMarriageWishlist(groom bool) {
	in := t.s.marriageInstance()
	if in == nil {
		return
	}
	key := "brideId"
	if groom {
		key = "groomId"
	}
	id := in.IntProperty(key)
	if in.PlayerByID(id) == nil {
		return
	}
	mode := giftsOfWishlist
	if id != t.p.Char.ID {
		selection := "1"
		if groom {
			selection = "0"
		}
		in.SetProperty("wishlistSelection", selection)
		mode = giftRegistry
	}
	t.s.send(t.s.srv.weddingResult(t.p, mode, wishlist(in, groom), gifts(in, groom)))
}

// CreateMarriageWishlist opens the wishlist input dialog for the player's marriage.
// Port of NPCConversationManager.java createMarriageWishlist.
func (t *npcTalk) CreateMarriageWishlist() bool {
	in := t.s.marriageInstance()
	if in == nil {
		return false
	}
	groom, ok := spouseOf(in, t.p.Char.ID)
	if !ok {
		return false
	}
	if value := in.Property(wishKey(groom)); value == nil || *value != "" {
		return false
	}
	w := packet.NewOpcodeWriter(opcodes.Send_MARRIAGE_REQUEST)
	w.WriteByteInt(9)
	t.s.send(w)
	return true
}
