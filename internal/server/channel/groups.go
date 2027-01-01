package channel

import (
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// What parties, guilds, alliances and families have to do with chat, with entering and
// leaving the world, and with the HP bars of a party. Players of every channel of a world
// are in Server.players, so all of it reaches across channels.

// ---- chat ----

// PartyChat is the port of net/server/world/World.java partyChat.
func (r channelMultiChatRouter) PartyChat(senderID int32, senderName, text string) {
	r.srv.broadcastToIDs(r.world, r.srv.party(senderID), senderID, chat.MultiChat(senderName, text, chat.MultiChatParty))
}

// GuildChat is the port of net/server/guild/Guild.java guildChat.
func (r channelMultiChatRouter) GuildChat(guildID, senderID int32, senderName, text string) {
	hub := r.srv.social()
	hub.mu.Lock()
	var ids []int32
	if g := hub.guilds[guildID]; g != nil {
		ids = g.memberIDs()
	}
	hub.mu.Unlock()
	r.srv.broadcastToIDs(r.world, ids, senderID, chat.MultiChat(senderName, text, chat.MultiChatGuild))
}

// AllianceChat is the port of net/server/Server.java allianceMessage for the chat.
func (r channelMultiChatRouter) AllianceChat(allianceID, senderID int32, senderName, text string) {
	hub := r.srv.social()
	hub.mu.Lock()
	var ids []int32
	if a := hub.alliances[allianceID]; a != nil {
		_, _, ids = hub.allianceSnapshotLocked(a)
	}
	hub.mu.Unlock()
	r.srv.broadcastToIDs(r.world, ids, senderID, chat.MultiChat(senderName, text, chat.MultiChatAlliance))
}

// allianceOf returns the id of the alliance of a player's guild, or 0.
func (srv *Server) allianceOf(charID int32) int32 {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if g := hub.guilds[hub.guildByChar[charID]]; g != nil {
		return g.allianceID
	}
	return 0
}

// ---- entering the world ----

// loginGroups is what entering the world sends about a player's groups. It is put together
// before Server.mu is held, as the social tables are never locked under it.
type loginGroups struct {
	family  *packet.Writer // FAMILY_INFO_RESULT, nil for a player in none
	seniors []int32        // of the family, who hear of the login
	guild   []*packet.Writer
	party   *socialParty // nil for a player in none
}

// groupsEntering marks a player that is coming online in its party and its guild, and tells
// the guild and the alliance.
// Port of lines 275 to 342 of net/server/channel/handlers/PlayerLoggedinHandler.java and of
// net/server/guild/Guild.java setOnline.
//
// Unlike Java, a guild or alliance that is not loaded leaves the character as it is: Java
// takes it out of the guild.
func (srv *Server) groupsEntering(p *Player) loginGroups {
	var in loginGroups
	id := p.Char.ID
	hub := srv.social()
	hub.mu.Lock()
	if e := hub.familyByChar[id]; e != nil {
		if f := hub.families[e.familyID]; f != nil {
			e.seen(p.Char)
			in.family = familyInfoPacket(f, e)
			// Port of client/FamilyEntry.java announceToSenior, with the senior's senior.
			if senior := f.entries[e.seniorID]; senior != nil {
				in.seniors = append(in.seniors, senior.charID)
				if senior.seniorID > 0 {
					in.seniors = append(in.seniors, senior.seniorID)
				}
			}
		}
	}

	// A change of channel leaves the member online, which is how Java's "newcomer" is told.
	newcomer := false
	var guildIDs, allianceIDs []int32
	var online *packet.Writer
	var allianceID, guildID int32
	if g := hub.guilds[hub.guildByChar[id]]; g != nil {
		if m := g.memberByID(id); m != nil {
			newcomer = !m.online
			m.online = true
			if newcomer {
				guildIDs, online = g.memberIDs(), guildMemberOnlinePacket(g.id, id, true)
			}
		}
		in.guild = append(in.guild, showGuildInfoPacket(g.clone()))
		if a := hub.alliances[g.allianceID]; a != nil {
			asnap, gsnaps, ids := hub.allianceSnapshotLocked(a)
			in.guild = append(in.guild, updateAllianceInfoPacket(asnap, gsnaps), allianceNoticePacket(asnap.id, asnap.notice))
			allianceIDs, allianceID, guildID = ids, a.id, g.id
		}
	}

	p.Char.PartyID = max(p.Char.PartyID, 0)
	party := hub.parties[hub.partyByChar[id]]
	if party == nil {
		p.Char.PartyID = 0
	} else if m := party.memberByID(id); m != nil {
		p.Char.PartyID = party.id
		*m = *partyMemberFromPlayer(p)
		in.party = party.clone()
	}
	hub.mu.Unlock()

	if online != nil {
		srv.broadcastToIDs(p.world, guildIDs, id, online)
	}
	if newcomer && allianceID > 0 {
		srv.broadcastToIDs(p.world, allianceIDs, id, allianceMemberOnlinePacket(allianceID, guildID, id, true))
	}
	return in
}

// partyOnline tells the party of a player that entered, and exchanges the HP bars with
// those on its map. srv.mu must be held, and the player listed.
func (srv *Server) partyOnline(p *Player, party *socialParty) {
	if party == nil {
		return
	}
	p.member.party.Store(party.id)
	for _, id := range party.memberIDs() {
		if m := srv.player(p.world, id); m != nil {
			m.send(updatePartyPacket(m.channel, party, partyOpSilentUpdate, partyMember{}))
		}
	}
	srv.sendPartyHP(p.member, party.memberIDs())
	srv.receivePartyHP(p.member, party.memberIDs())
}

// ---- leaving the world ----

// groupsLeft tells the party and the guild of a player that logs off, not of one that
// changes channel. A party leader hands on to the member of the highest level on its map.
// srv.mu must not be held, and s.player still set.
// Port of client/Client.java removePartyPlayer and the guild
// part of disconnectInternal.
func (s *session) groupsLeft() {
	srv, me := s.srv, s.player
	id := me.Char.ID
	here := map[int32]bool{}
	for _, other := range srv.party(id) {
		if m, v := srv.findOnlineByID(me.world, other); m != nil && m.channel == me.channel && v.mapID == me.Map.ID() && v.instance == me.instance {
			here[other] = true
		}
	}

	hub := srv.social()
	hub.mu.Lock()
	var offline, led *socialParty
	var leader partyMember
	if party := hub.parties[hub.partyByChar[id]]; party != nil {
		if m := party.memberByID(id); m != nil {
			*m = *partyMemberFromPlayer(me)
			m.online = false
		}
		offline = party.clone()
		if party.leaderID == id {
			var next *partyMember
			for _, m := range party.members {
				if m.id != id && here[m.id] && (next == nil || next.level <= m.level) {
					next = m
				}
			}
			if next != nil {
				party.leaderID, leader = next.id, *next
				led = party.clone()
			}
		}
	}
	var guildIDs []int32
	var guildOff *packet.Writer
	if g := hub.guilds[hub.guildByChar[id]]; g != nil {
		if m := g.memberByID(id); m != nil {
			m.online = false
			guildIDs, guildOff = g.memberIDs(), guildMemberOnlinePacket(g.id, id, false)
		}
	}
	hub.mu.Unlock()

	if offline != nil {
		for _, m := range srv.onlineMembersByIDs(me.world, offline.memberIDs()) {
			m.send(updatePartyPacket(m.channel, offline, partyOpSilentUpdate, partyMember{}))
		}
	}
	if led != nil {
		for _, m := range srv.onlineMembersByIDs(me.world, led.memberIDs()) {
			m.send(updatePartyPacket(m.channel, led, partyOpChangeLeader, leader))
		}
		s.leaderPassedOn(leader)
	}
	if guildOff != nil {
		srv.broadcastToIDs(me.world, guildIDs, id, guildOff)
	}
}

// ---- party HP bars ----

// hpBar is the HP and the most HP of a player, as one number that others can read.
func (p *Player) hpBar() uint64 {
	most, _ := p.maxPools()
	return uint64(uint32(p.Char.HP))<<32 | uint64(uint32(most))
}

// watchPartyHP shows the party a change of the player's HP or most HP. The session calls it
// after whatever it did with the player.
// Port of the calls of client/Character.java updatePartyMemberHP from hpChangeAction and
// recalcLocalStats.
func (s *session) watchPartyHP() {
	p := s.player
	if p == nil || p.member == nil {
		return
	}
	now := p.hpBar()
	// Java also looks at Berserk when the player logs in and when its HP changes, unless it
	// dies of it.
	if p.misc.berserkHP != now {
		p.misc.berserkHP = now
		if p.Char.HP > 0 {
			s.checkBerserk()
		}
	}
	if p.member.hp.Swap(now) != now {
		ids := s.srv.party(p.Char.ID)
		if ids == nil {
			return
		}
		s.srv.mu.Lock()
		defer s.srv.mu.Unlock()
		s.srv.sendPartyHP(p.member, ids)
	}
}

// exchangePartyHP is updatePartyMemberHP and receivePartyMemberHP, for a player that came
// to a map or a party. srv.mu must not be held.
func (s *session) exchangePartyHP() {
	p := s.player
	ids := s.srv.party(p.Char.ID)
	if ids == nil {
		return
	}
	p.member.hp.Store(p.hpBar())
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.sendPartyHP(p.member, ids)
	s.srv.receivePartyHP(p.member, ids)
}

// onSameMap returns those of ids that are on the map of who. srv.mu must be held.
// Port of client/Character.java getPartyMembersOnSameMap.
func (srv *Server) onSameMap(who *member, ids []int32) (out []*member) {
	at := who.now.Load()
	for _, m := range srv.players {
		if m.world != who.world || m.channel != who.channel || !slices.Contains(ids, m.id) {
			continue
		}
		if v := m.now.Load(); v.mapID == at.mapID && v.instance == at.instance {
			out = append(out, m)
		}
	}
	return out
}

// sendPartyHP shows who's HP to its party on its map, itself too. srv.mu must be held.
func (srv *Server) sendPartyHP(who *member, party []int32) {
	w := partyMemberHPPacket(who.id, who.hp.Load())
	for _, m := range srv.onSameMap(who, party) {
		m.send(w)
	}
}

// receivePartyHP shows who the HP of its party on its map. srv.mu must be held.
func (srv *Server) receivePartyHP(who *member, party []int32) {
	for _, m := range srv.onSameMap(who, party) {
		who.send(partyMemberHPPacket(m.id, m.hp.Load()))
	}
}

// ---- packets ----

// Port of tools/PacketCreator.java updatePartyMemberHP.
func partyMemberHPPacket(id int32, bar uint64) *packet.Writer {
	return ints(opcodes.Send_UPDATE_PARTYMEMBER_HP, id, int32(uint32(bar>>32)), int32(uint32(bar)))
}

// Port of tools/PacketCreator.java sendFamilyLoginNotice.
func familyLoginNotice(name string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FAMILY_NOTIFY_LOGIN_OR_LOGOUT)
	w.WriteBool(true)
	w.WriteMapleString(name)
	return w
}

// Port of net/server/guild/GuildPackets.java guildMemberOnline.
func guildMemberOnlinePacket(guildID, charID int32, online bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x3D)
	w.WriteInt(guildID)
	w.WriteInt(charID)
	w.WriteBool(online)
	return w
}

// Port of net/server/guild/GuildPackets.java allianceMemberOnline.
func allianceMemberOnlinePacket(allianceID, guildID, charID int32, online bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ALLIANCE_OPERATION)
	w.WriteByteInt(0x0E)
	w.WriteInt(allianceID)
	w.WriteInt(guildID)
	w.WriteInt(charID)
	w.WriteBool(online)
	return w
}
