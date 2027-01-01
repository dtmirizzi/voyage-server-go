package channel

import (
	"context"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Going into the Cash Shop or the Maple Trade System, and out again. Who is in there is
// still connected to its channel but on no map. It comes back by changing to the channel
// it is on.
//
// Port of net/server/channel/handlers/EnterCashShopHandler.java, EnterMTSHandler.java and
// of ChangeMapHandler.java enterFromCashShop.

// awayInstance is the instance of one who is on no map, so that nothing on a map finds it.
const awayInstance = -1

const (
	eventForbids   = "Entering Cash Shop or MTS are disabled when registered on an event."
	dungeonForbids = "Changing channels or entering Cash Shop or MTS are disabled when inside a Mini-Dungeon."
)

// inDungeon reports whether the player is on a map of a mini-dungeon.
func (s *session) inDungeon() bool {
	_, in := dungeonBase(s.player.Map.ID())
	return in
}

// blockedServer answers one who may not go to another server, so that its client goes on.
// Port of tools/PacketCreator.java blockedMessage2.
func blockedServer(why int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_BLOCKED_SERVER)
	w.WriteByteInt(why)
	return w
}

// leaveForShop ends everything the player takes part in on its channel, before it is shown
// the Cash Shop or the MTS. Its buffs and diseases wait for it.
func (s *session) leaveForShop(ctx context.Context) error {
	me, srv := s.player, s.srv
	if me.chat.inCashShop { // Java lets one in the MTS enter it again
		return nil
	}
	s.unregisterChairBuff() // before the buffs are put away
	// closePlayerInteractions
	me.shop = nil
	s.cancelTrade(economyOf(srv), tradeNoResponse, tradePartnerCancel)
	if err := s.piHandleExit(ctx, economyOf(srv)); err != nil {
		return err
	}
	s.leaveMessenger()
	s.endNPCTalk()
	if me.misc.rps != nil {
		s.endRPS()
	}
	// closePartySearchInteractions
	s.handlePartySearchStop()

	srv.keepBuffs(me)
	for _, b := range me.buffs {
		b.timer.Stop()
	}
	me.buffs, me.misc.summons = nil, nil
	for _, a := range me.diseases {
		a.timer.Stop()
	}
	me.awaySince = srv.now()

	if partner := s.partnerAround(); partner != nil {
		partner.send(partnerMoved(me.Char.ID, -1))
	}
	s.dropIncomingInvites()
	s.forfeitTimedQuests()
	return nil
}

// partnerAround is the player's spouse on this world, unless it is away itself.
func (s *session) partnerAround() *member {
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	if partner := s.srv.partner(s.player); partner != nil && !partner.now.Load().inCashShop {
		return partner
	}
	return nil
}

// leaveFieldForShop takes the player off its map, once it has been shown the shop.
// Port of server/maps/MapleMap.java removePlayer and client/Character.java leaveMap.
func (s *session) leaveFieldForShop() {
	me, srv := s.player, s.srv
	s.leaveArena(false)
	from := me.field()
	me.chat.inCashShop = true
	srv.publish(me)
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.onField(from, func(o *member, _ *view) {
		o.send(removePlayer(me.Char.ID))
		if me.hasDragon() {
			o.send(removeDragon(me.Char.ID))
		}
	})
	srv.releaseMobs(from, me.member)
	endBossBar(me.member)
	srv.leaveDungeon(me, from)
}

// dropIncomingInvites forgets what others asked the player to join.
// Port of net/server/coordinator/world/InviteCoordinator.java removePlayerIncomingInvites.
func (s *session) dropIncomingInvites() {
	id := s.player.Char.ID
	hub := economyOf(s.srv)
	hub.mu.Lock()
	delete(hub.pendingTradeInvite, id)
	hub.mu.Unlock()
	social := s.srv.social()
	social.mu.Lock()
	defer social.mu.Unlock()
	delete(social.partyInvites, id)
	delete(social.guildInvites, id)
	delete(social.allianceInvites, id)
	delete(social.messengerInvites, id)
	delete(social.familyInvites, id)
	delete(social.summonInvites, id)
}

// forfeitTimedQuests gives up the quests whose time is running.
// Port of client/Character.java forfeitExpirableQuests.
func (s *session) forfeitTimedQuests() {
	book := s.srv.book()
	if book == nil {
		return
	}
	var timed []int16
	for _, q := range s.player.Quests {
		if q.Status == questStarted && q.ExpiresAt > 0 {
			timed = append(timed, q.ID)
		}
	}
	for _, id := range timed {
		s.npcTalk().forfeit(book.def(id))
	}
}

// resumeFromShop makes the time spent in the shop not count against the diseases, which
// is what Java's PlayerBuffStorage does. The owner calls it before the player is saved.
func (p *Player) resumeFromShop(now time.Time) {
	if !p.chat.inCashShop || p.awaySince.IsZero() {
		return
	}
	for _, a := range p.diseases {
		a.ends = a.ends.Add(now.Sub(p.awaySince))
	}
	p.awaySince = time.Time{}
}

// sendToChannel saves the player, takes it off this channel and has its client connect to
// a channel. It reports false, having done nothing, if that one is not to be had.
func (s *session) sendToChannel(ctx context.Context, to int) bool {
	me := s.player
	s.srv.mu.Lock()
	open := s.srv.open[channelKey{s.world, to}]
	s.srv.mu.Unlock()
	if !open || s.srv.cfg.ChannelAddr == nil {
		return false
	}
	ip, port, err := s.srv.cfg.ChannelAddr(s.remoteIP, s.world, to)
	if err != nil || ip.To4() == nil {
		s.log.Error("no address for a channel", "channel", to, "err", err)
		return false
	}
	w := packet.NewOpcodeWriter(opcodes.Send_CHANGE_CHANNEL)
	w.WriteByteInt(1)
	w.WriteBytes(ip.To4())
	w.WriteShort(port)
	s.moved = true
	s.srv.handoff.Route(me.Char.ID, s.world, to)
	s.leaveAs(ctx, database.ServerTransition)
	s.srv.handoff.Put(s.remoteIP, s.hwid)
	s.srv.cfg.Coordinator.SetTransition(s.remoteIP, me.Char.ID)
	s.send(w)
	return true
}

// leaveShop brings the player back from the Cash Shop or the MTS.
func (s *session) leaveShop(ctx context.Context) error {
	hub := economyOf(s.srv)
	id := s.player.Char.ID
	if s.sendToChannel(ctx, s.channel) {
		hub.mu.Lock()
		delete(hub.cashShop, id)
		delete(hub.inMTS, id)
		hub.mu.Unlock()
		return nil
	}
	// the channel is closing: the shop stays open
	acct, err := hub.store.AccountEconomy(ctx, s.player.Char.AccountID)
	if err != nil {
		return err
	}
	s.send(showCashPacket(acct.NXCredit, acct.MaplePoint, acct.NXPrepaid))
	return nil
}

// refuseShop tells the player why it may not go to the Cash Shop or the MTS.
func (s *session) refuseShop(why string, answer *packet.Writer) {
	s.send(chat.ServerNotice(chat.NoticePinkText, why))
	s.send(answer)
}
