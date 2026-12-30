package channel

import (
	"context"
	"fmt"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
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
	return s.enterPortal(portal)
}

// handleChangeChannel takes the player to another channel: it is saved and leaves, and its
// client connects to the other channel, which finds it the way it finds one that comes from
// the login server.
//
// Not ported, as there is none of it yet: buffs, which go along, and mini dungeons.
//
// Port of net/server/channel/handlers/ChangeChannelHandler.java and client/Client.java
// changeChannel.
func (s *session) handleChangeChannel(ctx context.Context, p *packet.Reader) {
	to := int(p.ReadSignedByte()) + 1
	if to == s.channel {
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
		s.blockedServer(1)
		return
	}
	s.changeChannel(ctx, to)
}

// changeChannel is client/Client.java changeChannel.
func (s *session) changeChannel(ctx context.Context, to int) {
	me := s.player
	refuse := func() { s.blockedServer(1) }
	m := mapData(me.Map)
	if me.chat.inCashShop || me.Char.HP <= 0 || m != nil && m.HasFieldLimit(gamemap.FieldLimitCannotMigrate) {
		refuse()
		return
	}
	s.srv.mu.Lock()
	open := s.srv.open[channelKey{s.world, to}]
	s.srv.mu.Unlock()
	w := packet.NewOpcodeWriter(opcodes.Send_CHANGE_CHANNEL)
	if open = open && s.srv.cfg.ChannelAddr != nil; open {
		ip, port, err := s.srv.cfg.ChannelAddr(s.remoteIP, s.world, to)
		if open = err == nil && ip.To4() != nil; !open {
			s.log.Error("no address for a channel", "channel", to, "err", err)
		}
		w.WriteByteInt(1)
		w.WriteBytes(ip.To4())
		w.WriteShort(port)
	}
	if !open {
		s.tell(chat.NoticePopup, fmt.Sprintf("Channel %d is currently disabled. Try another channel.", to))
		refuse()
		return
	}
	s.moved = true
	s.leaveAs(ctx, database.ServerTransition)
	s.srv.handoff.Put(s.remoteIP, s.hwid)
	s.srv.cfg.Coordinator.SetTransition(s.remoteIP, me.Char.ID)
	s.send(w)
}

// blockedServer tells the client why it does not move, which frees its transfer lock.
// Port of tools/PacketCreator.java blockedMessage2.
func (s *session) blockedServer(reason int) {
	w := packet.NewOpcodeWriter(opcodes.Send_BLOCKED_SERVER)
	w.WriteByteInt(reason)
	s.send(w)
}
