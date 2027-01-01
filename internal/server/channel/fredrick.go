package channel

import (
	"context"
	"math"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// =============================================================================
// Subsystem 2: Hired Merchant Request (0x3F) & Fredrick (0x40)
// =============================================================================

// handleHiredMerchantRequest handles Recv_HIRED_MERCHANT_REQUEST (0x3F).
// Port of net/server/channel/handlers/HiredMerchantRequest.java.
func (s *session) handleHiredMerchantRequest(ctx context.Context) error {
	p := s.player
	hub := economyOf(s.srv)

	if !s.canPlaceStore(hub) {
		return nil
	}
	if !isFreeMarketRoom(p.Map.ID()) {
		s.popup("You cannot open your hired merchant here.")
		return nil
	}
	hub.mu.Lock()
	hasOpen := hub.merchantByOwner[p.Char.ID] != nil
	hub.mu.Unlock()
	if p.Char.HasMerchant || hasOpen {
		s.popup("You already have a store open.")
		return nil
	}
	items, err := hub.store.LoadMerchantItems(ctx, p.Char.ID)
	if err != nil {
		return err
	}
	mesos, err := hub.store.LoadMerchantMesos(ctx, p.Char.ID)
	if err != nil {
		return err
	}
	if len(items) == 0 && mesos == 0 {
		s.send(hiredMerchantBoxPacket())
	} else {
		s.send(retrieveFirstMessagePacket())
	}
	return nil
}

// handleFredrickAction handles Recv_FREDRICK_ACTION (0x40).
// Port of net/server/channel/handlers/FredrickHandler.java and FredrickProcessor.java.
func (s *session) handleFredrickAction(ctx context.Context, r *packet.Reader) error {
	if r.ReadUnsignedByte() != 0x1A { // 0x19 never comes, 0x1C leaves
		return nil
	}
	return s.retrieveFromFredrick(ctx)
}

// retrieveFromFredrick is fredrickRetrieveItems.
func (s *session) retrieveFromFredrick(ctx context.Context) error {
	p := s.player
	hub := economyOf(s.srv)
	shopsMu.Lock()
	defer shopsMu.Unlock()
	rows, err := hub.store.LoadMerchantItems(ctx, p.Char.ID)
	if err != nil {
		return err
	}
	items := make([]*character.Item, len(rows))
	for i, row := range rows {
		items[i] = (&shopItem{item: row.Item, bundles: row.Bundles}).stock()
	}
	if !s.hasSpots(items) {
		// canHoldUniques tells a one of a kind item from a full inventory
		code := byte(0x22)
		for _, it := range items {
			if s.srv.book().itemInfo(it.ItemID).only && s.has(it.ItemID) {
				code = 0x20
			}
		}
		s.send(fredrickMessagePacket(code))
		return nil
	}
	switch net := s.npcTalk().netMerchantMesos(ctx); {
	case net > 0 && int64(p.Char.Meso)+int64(net) > math.MaxInt32:
		s.send(fredrickMessagePacket(0x1F))
		return nil
	case net < 0 && int64(p.Char.Meso) < -int64(net):
		s.send(fredrickMessagePacket(0x21))
		return nil
	}
	if _, err := s.withdrawMerchantMesos(ctx); err != nil {
		return err
	}
	// dropped from the store first, so that they cannot be had twice
	if err := hub.store.ClearMerchantStorage(ctx, p.Char.ID); err != nil {
		s.tell(chat.NoticePinkText, "An unknown error has occured.") //nolint:misspell // Java's words
		return err
	}
	// a merchant of theirs that stands has nothing left either
	hub.mu.Lock()
	if hm := hub.merchantByOwner[p.Char.ID]; hm != nil {
		hm.items = nil
	}
	hub.mu.Unlock()
	for _, it := range items {
		s.putFromDrop(it)
	}
	p.Char.HasMerchant, p.unsaved = false, true
	s.send(fredrickMessagePacket(0x1E))
	return nil
}
