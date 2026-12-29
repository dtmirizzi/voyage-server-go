package channel

import (
	"context"
	"database/sql"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Weddings.

const (
	weddingAltar     = 680000210
	weddingGiftLimit = 1 // WEDDING_GIFT_LIMIT

	giftsOfWishlist = 0x0A
	giftSent        = 0x0B
	giftTooMany     = 0x0C
	giftFailed      = 0x0E
	giftList        = 0x0F
)

// wedding is a ceremony in progress on a channel. NPC scripts would start one through an
// event instance; scripts cannot do that yet, so only tests do.
// Port of server/events/... Marriage and the properties of its EventInstanceManager.
type wedding struct {
	groom, bride     int32
	stage, blessings int // as weddingStage and guestBlessings
	blessed          map[int32]bool
	wishes           [2][]string // bride's, groom's
	gifts            [2][]*character.Item
	given            map[int32]int // by guest and side
}

func (srv *Server) startWedding(key channelKey, groom, bride int32) *wedding {
	w := &wedding{groom: groom, bride: bride, blessed: map[int32]bool{}, given: map[int32]int{}}
	hub := misc2Of(srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	hub.weddings[key] = w
	return w
}

// weddingResult is the port of onWeddingGiftResult in tools/packets/WeddingPackets.java.
func (srv *Server) weddingResult(p *Player, mode int, wishes []string, items []*character.Item) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_WEDDING_GIFT_RESULT)
	w.WriteByteInt(mode)
	if mode == giftSent {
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
	me, hub := s.player, misc2Of(s.srv)
	key := channelKey{me.world, me.channel}
	switch mode := p.ReadSignedByte(); mode {
	case 6:
		return s.giveWeddingGift(ctx, hub, key, p)
	case 7:
		p.Skip(1) // the inventory
		pos := int(p.ReadSignedByte())
		var items []*character.Item
		var wishes []string
		hub.mu.Lock()
		w := hub.weddings[key]
		side := -1
		if w != nil && me.Char.ID == w.bride {
			side = 0
		} else if w != nil && me.Char.ID == w.groom {
			side = 1
		}
		if side >= 0 {
			items, wishes = slices.Clone(w.gifts[side]), w.wishes[side]
		}
		hub.mu.Unlock()
		if w != nil && side < 0 {
			return nil
		}
		if w == nil { // later, from the NPC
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
		items = slices.Delete(items, pos, pos+1)
		if w != nil {
			hub.mu.Lock()
			w.gifts[side] = slices.Clone(items)
			hub.mu.Unlock()
		}
		if err := hub.saveGifts(ctx, me.Char.ID, items); err != nil {
			return err
		}
		s.addFromDrop(it.Copy())
		s.send(s.srv.weddingResult(me, giftList, wishes, items))
	default: // 8 is leaving the registry
		if mode != 8 {
			s.log.Warn("unhandled wedding mode", "mode", mode)
		}
		s.enableActions()
	}
	return nil
}

// giveWeddingGift gives to the groom or the bride: a guest gets one side, by being asked.
func (s *session) giveWeddingGift(ctx context.Context, hub *misc2Hub, key channelKey, p *packet.Reader) error {
	me := s.player
	slot, id, quantity := p.ReadShort(), p.ReadInt(), p.ReadShort()
	inv := me.Char.Inventory(character.ItemInventoryType(id))
	hub.mu.Lock()
	w := hub.weddings[key]
	hub.mu.Unlock()
	if w == nil || inv == nil {
		s.enableActions()
		return nil
	}
	// Java asks marriage.giftItemToSpouse which side a guest gives to; guests of the bride
	// have even ids here.
	side := int(me.Char.ID & 1)
	to := [2]int32{w.bride, w.groom}[side]
	it := inv.Item(slot)
	present := s.srv.onlineMember(to) != nil
	hub.mu.Lock()
	wishes, count := w.wishes[side], w.given[me.Char.ID]
	hub.mu.Unlock()
	answer := func(mode int) error {
		s.send(s.srv.weddingResult(me, mode, wishes, nil))
		return nil
	}
	switch {
	case count >= weddingGiftLimit:
		return answer(giftTooMany)
	case to == me.Char.ID || !present:
		return answer(giftFailed)
	case it == nil || it.ItemID != id || quantity < 1 || quantity > it.Quantity:
		s.enableActions()
		return nil
	case s.srv.isUntradeable(it):
		return answer(giftFailed)
	}
	gift := it.Copy()
	gift.Quantity = quantity
	clearKarma(gift)
	hub.mu.Lock()
	w.gifts[side] = append(w.gifts[side], gift)
	w.given[me.Char.ID]++
	all := slices.Clone(w.gifts[side])
	hub.mu.Unlock()
	if err := hub.saveGifts(ctx, to, all); err != nil {
		return err
	}
	s.take(inv, it, quantity, false)
	s.send(s.srv.weddingResult(me, giftSent, wishes, []*character.Item{gift}))
	return nil
}

func (srv *Server) onlineMember(id int32) *member {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, m := range srv.players {
		if m.id == id {
			return m
		}
	}
	return nil
}

// handleWeddingBlessing is a guest's blessing at the altar.
// Port of net/server/channel/handlers/WeddingTalkMoreHandler.java.
func (s *session) handleWeddingBlessing() {
	me, hub := s.player, misc2Of(s.srv)
	if me.Map.ID() != weddingAltar {
		return
	}
	hub.mu.Lock()
	w := hub.weddings[channelKey{me.world, me.channel}]
	ok := w != nil && me.Char.ID != w.groom && me.Char.ID != w.bride &&
		w.stage == 1 && w.blessings == 1 && !w.blessed[me.Char.ID]
	if ok {
		w.blessed[me.Char.ID] = true
	}
	hub.mu.Unlock()
	if !ok {
		return
	}
	s.tell(chat.NoticePinkText, "High Priest John: Your blessings have been added to their love. What a noble act for a lovely couple!")
	// WEDDING_BLESSER_SHOWFX: the effect is on the guest
	own := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	own.WriteByteInt(9)
	s.send(own)
	shown := ints(opcodes.Send_SHOW_FOREIGN_EFFECT, me.Char.ID)
	shown.WriteByteInt(9)
	s.showOthers(shown)
}
