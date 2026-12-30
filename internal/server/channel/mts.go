package channel

import (
	"context"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// =============================================================================
// Subsystem 4: Maple Trade System / MTS (0x9C, 0xFB, 0xFC, 0xFD)
// =============================================================================

// handleEnterMTS handles Recv_ENTER_MTS (0x9C).
// Port of net/server/channel/handlers/EnterMTSHandler.java.
func (s *session) handleEnterMTS(ctx context.Context) error {
	p := s.player
	hub := economyOf(s.srv)

	if p.Char.Level < 10 {
		s.send(chat.ServerNotice(1, "You must be at least level 10 to enter the Maple Trade System."))
		s.send(chat.EnableActions())
		return nil
	}

	s.cancelAllDebuffs()
	p.chat.inCashShop = true
	s.srv.publish(p)
	s.srv.mu.Lock()
	s.srv.othersOnMap(p, func(o *member, _ *view) { o.send(removePlayer(p.Char.ID)) })
	s.srv.mu.Unlock()

	acct, err := hub.store.AccountEconomy(ctx, p.Char.AccountID)
	if err != nil {
		return err
	}
	s.send(s.srv.openCashShopPacket(p, acct.Name, nil, true))
	return s.openMTS(ctx)
}

// handleMTSCharge handles Recv_MTS_CHARGE (0xFB).
// Port of net/server/channel/handlers/MTSChargeHandler.java.
func (s *session) handleMTSCharge() {
	if !s.player.chat.inCashShop {
		return
	}
	s.send(packet.NewOpcodeWriter(opcodes.Send_MTS_CHARGE_RESULT))
}

// handleMTSCheckCash handles Recv_MTS_CHECK_CASH (0xFC).
// Port of net/server/channel/handlers/MTSCheckCashHandler.java.
func (s *session) handleMTSCheckCash(ctx context.Context) error {
	if !s.player.chat.inCashShop {
		return nil
	}
	hub := economyOf(s.srv)
	acct, err := hub.store.AccountEconomy(ctx, s.player.Char.AccountID)
	if err != nil {
		return err
	}
	s.send(showMTSCashPacket(acct.NXPrepaid, acct.MaplePoint))
	return nil
}
