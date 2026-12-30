package channel

import (
	"context"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// merchantCloseWait bounds the wait for an owner's session to take its shop back.
const merchantCloseWait = 5 * time.Second

// closeMerchants closes the hired merchants of a channel that is shutting down, before
// its players are disconnected. An owner who is managing theirs gets its items back; the
// items of the others stay in store, where Fredrick has them. Port of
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
			owner.session.later(func(p *Player) {
				defer close(done)
				srv.forceCloseMerchant(ctx, hm, p)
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
		srv.forceCloseMerchant(ctx, hm, nil)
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
