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

	hub.mu.Lock()
	nearOther := !hub.checkShopProximityLocked(channelKey{p.world, p.channel}, p.Map.ID(), p.Position)
	hasOpen := hub.merchantByOwner[p.Char.ID] != nil
	hub.mu.Unlock()
	if nearOther {
		s.send(miniRoomErrorPacket(13))
		return nil
	}
	if !isFreeMarketRoom(p.Map.ID()) {
		s.send(chat.ServerNotice(1, "You cannot open your hired merchant here."))
		return nil
	}
	if p.Char.HasMerchant || hasOpen {
		s.send(chat.ServerNotice(1, "You already have a store open."))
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
	p := s.player
	hub := economyOf(s.srv)
	op := r.ReadUnsignedByte()

	switch op {
	case 0x1A: // Retrieve items & mesos from Fredrick
		items, err := hub.store.LoadMerchantItems(ctx, p.Char.ID)
		if err != nil {
			return err
		}
		mesos, err := hub.store.LoadMerchantMesos(ctx, p.Char.ID)
		if err != nil {
			return err
		}
		if int64(p.Char.Meso)+int64(mesos) > math.MaxInt32 {
			s.send(fredrickMessagePacket(0x1F)) // too many mesos
			return nil
		}
		expanded := make([]*character.Item, 0, len(items))
		for _, row := range items {
			cp := cloneItem(row.Item)
			if row.Bundles > 1 && cp.Equip == nil {
				_ = cp.SetQuantity(min(int16(math.MaxInt16), cp.Quantity*row.Bundles))
			}
			expanded = append(expanded, cp)
		}
		if !s.canPlayerHoldItems(expanded) {
			s.send(fredrickMessagePacket(0x22)) // inventory full
			return nil
		}
		for _, it := range expanded {
			s.givePlayerItem(it)
		}
		if mesos > 0 {
			s.playerGainMeso(mesos, false)
		}
		p.Char.MerchantMesos = 0
		p.Char.HasMerchant = false
		p.unsaved = true
		if err := hub.store.ClearMerchantStorage(ctx, p.Char.ID); err != nil {
			return err
		}
		s.send(fredrickMessagePacket(0x1E)) // retrieved all items
	case 0x1C: // Exit
	}
	return nil
}
