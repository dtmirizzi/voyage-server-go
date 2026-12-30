package channel

import (
	"context"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// merchantCloseWait bounds the wait for an owner's session to take its shop back.
const merchantCloseWait = 5 * time.Second

// closeMerchants closes the hired merchants of a channel that is shutting down, before
// its players are disconnected. An owner who is on gets its items back; the items of the
// others stay in store, where Fredrick has them. Port of
// net/server/channel/Channel.java closeAllMerchants and server/maps/HiredMerchant.java
// forceClose.
func (srv *Server) closeMerchants(at channelKey) {
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	hub := economyOf(srv)
	hub.mu.Lock()
	var closing []*hiredMerchant
	for _, hm := range hub.hiredMerchants {
		if hm.at == at {
			closing = append(closing, hm)
		}
	}
	hub.mu.Unlock()

	for _, hm := range closing {
		srv.mu.Lock()
		owner := srv.player(at.world, hm.ownerID)
		srv.mu.Unlock()
		if owner != nil {
			done := make(chan struct{})
			// it runs on the owner's goroutine, as its inventory changes
			owner.session.later(func(*Player) {
				defer close(done)
				if err := owner.session.piHandleMerchantClose(ctx, hub); err != nil {
					srv.log.Error("could not close a merchant", "owner", hm.ownerID, "err", err)
				}
			})
			select {
			case <-done:
				continue
			case <-owner.session.leaving:
			case <-time.After(merchantCloseWait):
				srv.log.Error("a merchant's owner did not answer", "owner", hm.ownerID)
				continue
			}
		}
		srv.closeAbsentMerchant(ctx, hub, hm)
	}
}

// closeAbsentMerchant closes the merchant of an owner that is not on.
func (srv *Server) closeAbsentMerchant(ctx context.Context, hub *economyHub, hm *hiredMerchant) {
	hub.mu.Lock()
	if hub.merchantByOwner[hm.ownerID] != hm {
		hub.mu.Unlock()
		return
	}
	delete(hub.hiredMerchants, hm.objID)
	delete(hub.merchantByOwner, hm.ownerID)
	delete(hub.merchantByChar, hm.ownerID)
	var visitors []*member
	for i, v := range hm.visitors {
		if v != nil {
			delete(hub.merchantByChar, v.charID)
			visitors = append(visitors, v.member)
			hm.visitors[i] = nil
		}
	}
	var rows []merchantItemRow
	for _, si := range slices.Clone(hm.items) {
		if si.bundles > 0 {
			rows = append(rows, merchantItemRow{Item: cloneItem(si.item), Bundles: si.bundles})
		}
	}
	hm.items, hm.open = nil, false
	hub.mu.Unlock()

	for _, v := range visitors {
		v.send(leaveHiredMerchantPacket(0, 17))
	}
	srv.mu.Lock()
	srv.onField(fieldKey{hm.at.world, hm.at.channel, hm.mapID, 0}, func(m *member, _ *view) {
		m.send(removeHiredMerchantBoxPacket(hm.ownerID))
	})
	srv.mu.Unlock()
	if err := hub.store.SaveMerchantItems(ctx, hm.ownerID, rows); err != nil {
		srv.log.Error("could not save a merchant's items", "owner", hm.ownerID, "err", err)
	}
	if err := hub.store.SetHasMerchant(ctx, hm.ownerID, false); err != nil {
		srv.log.Error("could not mark a merchant closed", "owner", hm.ownerID, "err", err)
	}
}

// remoteChannelChangePacket tells the owner which channel its store is on. Port of
// tools/PacketCreator.java remoteChannelChange.
func remoteChannelChangePacket(channel int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ENTRUSTED_SHOP_CHECK_RESULT)
	w.WriteByteInt(0x10)
	w.WriteInt(0)
	w.WriteByteInt(channel - 1)
	return w
}
