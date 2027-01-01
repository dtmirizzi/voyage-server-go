package channel

import (
	"context"
	"fmt"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

type channelKey struct{ world, channel int }

func (srv *Server) setOpen(ch *world.Channel, open bool) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.open[channelKey{ch.WorldID(), ch.ID()}] = open
}

// handleSpecialPortal enters a portal that one does not walk into.
// Port of net/server/channel/handlers/ChangeMapSpecialHandler.java.
func (s *session) handleSpecialPortal(p *packet.Reader) error {
	p.Skip(1)
	portal := mapData(s.player.Map).PortalByName(p.ReadLengthPrefixedString())
	if portal == nil || !s.player.mapLoaded {
		s.send(chat.EnableActions())
		return nil
	}
	s.cancelTrade(economyOf(s.srv), tradeAnotherMap, tradeAnotherMap)
	return s.enterPortal(portal)
}

// handleChangeChannel takes the player to another channel: it is saved and leaves, and its
// client connects to the other channel, which finds it the way it finds one that comes from
// the login server.
//
// Port of net/server/channel/handlers/ChangeChannelHandler.java and client/Client.java
// changeChannel.
func (s *session) handleChangeChannel(ctx context.Context, p *packet.Reader) {
	to := int(p.ReadSignedByte()) + 1
	if s.setTimestamp(stampChannel, 3) {
		return
	}
	if to == s.channel {
		s.autobanAlert(abGeneral, "CCing to same channel.")
		s.hangUp("the channel it is on already", "channel", to)
		return
	}
	// not from the cash shop, a minigame or a player's shop
	hub := economyOf(s.srv)
	hub.mu.Lock()
	id := s.player.Char.ID
	busy := hub.miniGameByChar[id] != nil || hub.playerShopByChar[id] != nil
	hub.mu.Unlock()
	if busy {
		s.send(blockedServer(1))
		return
	}
	s.changeChannel(ctx, to)
}

// changeChannel is client/Client.java changeChannel.
func (s *session) changeChannel(ctx context.Context, to int) {
	me := s.player
	refuse := func() { s.send(blockedServer(1)) }
	m := mapData(me.Map)
	if me.chat.inCashShop || me.Char.HP <= 0 || m != nil && m.HasFieldLimit(gamemap.FieldLimitCannotMigrate) {
		refuse()
		return
	}
	if s.inDungeon() {
		s.send(chat.ServerNotice(chat.NoticePinkText, dungeonForbids))
		refuse()
		return
	}
	if !s.sendToChannel(ctx, to) {
		s.tell(chat.NoticePopup, fmt.Sprintf("Channel %d is currently disabled. Try another channel.", to))
		refuse()
	}
}
