package channel

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Founding a guild: its master asks everyone on the map who has no party and no guild, and
// it is founded when all of them have agreed, those who do by joining the master's party.
//
// Port of cases 0x02 and 0x1E of net/server/channel/handlers/GuildOperationHandler.java,
// of net/server/coordinator/matchchecker/MatchCheckerCoordinator.java and of
// listener/MatchCheckerGuildCreation.java.

const guildHQMap = 200000301 // MapId.GUILD_HQ

// guildMatch is a founding that waits for answers. socialHub.mu guards it.
type guildMatch struct {
	world    int
	leader   int32
	name     string
	members  []int32        // the leader's first
	accepted map[int32]bool // who has agreed
}

// disposeGuildMatch forgets a founding. hub.mu must be held.
func (h *socialHub) disposeGuildMatch(m *guildMatch) {
	for _, id := range m.members {
		if h.guildMatches[id] == m {
			delete(h.guildMatches, id)
		}
	}
}

// startGuildCreation is case 0x02.
func (s *session) startGuildCreation(p *packet.Reader) {
	me, game, hub := s.player, s.srv.cfg.game(), s.srv.social()
	if me.Char.GuildID > 0 {
		s.popup("You cannot create a new Guild while in one.")
		return
	}
	if me.Char.Meso < game.CreateGuildCost {
		s.popup("You do not have " + commas(game.CreateGuildCost) + " mesos to create a Guild.")
		return
	}
	name := p.ReadLengthPrefixedString()
	if !isGuildNameAcceptable(name) {
		s.popup("The Guild name you have chosen is not accepted.")
		return
	}

	var here []int32
	s.srv.mu.Lock()
	s.srv.onField(me.field(), func(o *member, _ *view) { here = append(here, o.id) })
	s.srv.mu.Unlock()
	eligible := []int32{me.Char.ID}
	hub.mu.Lock()
	for _, id := range here {
		if id != me.Char.ID && hub.partyByChar[id] == 0 && hub.guildByChar[id] == 0 && hub.guildMatches[id] == nil {
			eligible = append(eligible, id)
		}
	}
	hub.mu.Unlock()
	if len(eligible) < game.CreateGuildMinPartners {
		if len(here) < game.CreateGuildMinPartners {
			s.popup("Your Guild doesn't have enough cofounders present here and therefore cannot be created at this time.")
		} else {
			s.popup("Please make sure everyone you are trying to invite is neither on a guild nor on a party.")
		}
		return
	}
	if !s.createParty(hub, true) {
		s.popup("You cannot create a new Guild while in a party.")
		return
	}

	m := &guildMatch{world: me.world, leader: me.Char.ID, name: name, members: eligible, accepted: map[int32]bool{me.Char.ID: true}}
	hub.mu.Lock()
	if slices.ContainsFunc(eligible, func(id int32) bool { return hub.guildMatches[id] != nil }) {
		hub.mu.Unlock()
		return
	}
	if len(eligible) == 1 { // Java settles it before anyone is asked, and nothing comes of it
		hub.mu.Unlock()
		return
	}
	if hub.guildMatches == nil {
		hub.guildMatches = map[int32]*guildMatch{}
	}
	for _, id := range eligible {
		hub.guildMatches[id] = m
	}
	hub.mu.Unlock()
	ask := createGuildPacket(me.Char.Name, name)
	for _, o := range s.srv.onlineMembersByIDs(me.world, eligible[1:]) {
		o.send(ask)
	}
}

// answerGuildCreation is case 0x1E.
func (s *session) answerGuildCreation(ctx context.Context, p *packet.Reader) {
	me, hub := s.player, s.srv.social()
	p.ReadInt()
	hub.mu.Lock()
	inParty := hub.partyByChar[me.Char.ID] != 0
	m := hub.guildMatches[me.Char.ID]
	leaderParty := int32(0)
	if m != nil {
		leaderParty = hub.partyByChar[m.leader]
	}
	hub.mu.Unlock()
	if inParty {
		s.srv.dismissGuildCreation(me.Char.ID)
		return
	}
	if m == nil {
		return
	}
	accept := p.ReadSignedByte() != 0
	if accept && leaderParty != 0 {
		if leader, _ := s.srv.findOnlineByID(m.world, m.leader); leader != nil {
			s.joinParty(hub, leaderParty, true)
		}
	}

	hub.mu.Lock()
	if hub.guildMatches[me.Char.ID] != m {
		hub.mu.Unlock()
		return
	}
	if accept {
		m.accepted[me.Char.ID] = true
		if len(m.accepted) < len(m.members) {
			hub.mu.Unlock()
			return
		}
	}
	hub.disposeGuildMatch(m)
	hub.mu.Unlock()
	if !accept {
		s.srv.endGuildCreation(m, "")
		return
	}
	leader, _ := s.srv.findOnlineByID(m.world, m.leader)
	if leader == nil {
		s.srv.dismissGuildPackets(m.world, m.members)
		return
	}
	leader.session.later(func(*Player) { leader.session.foundGuild(context.WithoutCancel(ctx), m) })
}

// dismissGuildCreation ends the founding that a character is asked about, if there is one.
func (srv *Server) dismissGuildCreation(id int32) {
	hub := srv.social()
	hub.mu.Lock()
	m := hub.guildMatches[id]
	if m == nil {
		hub.mu.Unlock()
		return
	}
	hub.disposeGuildMatch(m)
	text := "The Guild creation has been dismissed since a member was already in a party when they answered."
	if hub.partyByChar[m.leader] == 0 {
		text = "The Guild creation has been dismissed since the leader left the founding party."
	}
	hub.mu.Unlock()
	srv.endGuildCreation(m, text)
}

// endGuildCreation breaks up the founding party and tells everyone asked that it is off.
func (srv *Server) endGuildCreation(m *guildMatch, text string) {
	for _, o := range srv.onlineMembersByIDs(m.world, m.members) {
		if o.id == m.leader {
			o.session.later(func(p *Player) { p.session.partyLeave(p.session.srv.social()) })
		}
		if text != "" {
			o.send(chat.ServerNotice(chat.NoticePinkText, text))
		}
		o.send(genericGuildMessage(0x26))
	}
}

func (srv *Server) dismissGuildPackets(world int, ids []int32) {
	for _, o := range srv.onlineMembersByIDs(world, ids) {
		o.send(genericGuildMessage(0x26))
	}
}

// foundGuild founds the guild that all have agreed to, on its master's goroutine.
// Port of onMatchAccepted of MatchCheckerGuildCreation.java.
func (s *session) foundGuild(ctx context.Context, m *guildMatch) {
	me, game, hub := s.player, s.srv.cfg.game(), s.srv.social()
	others := s.srv.onlineMembersByIDs(m.world, m.members[1:])
	refuse := func(text string) {
		s.popup(text)
		for _, o := range others {
			o.send(genericGuildMessage(0x26))
		}
	}
	if me.Char.GuildID > 0 {
		refuse("You cannot create a new Guild while in one.")
		return
	}
	hub.mu.Lock()
	party := hub.parties[hub.partyByChar[me.Char.ID]]
	partyID := int32(0)
	if party != nil && party.leaderID == me.Char.ID {
		partyID = party.id
	}
	hub.mu.Unlock()
	if partyID == 0 {
		refuse("You cannot establish the creation of a new Guild without leading a party.")
		return
	}
	if me.Map.ID() != guildHQMap {
		refuse("You cannot establish the creation of a new Guild outside of the Guild Headquarters.")
		return
	}
	for _, o := range others {
		if v := o.now.Load(); o.channel != me.channel || v.mapID != me.Map.ID() || v.instance != me.instance {
			refuse("You cannot establish the creation of a new Guild if one of the members is not present here.")
			return
		}
	}
	if me.Char.Meso < game.CreateGuildCost {
		refuse("You do not have " + commas(game.CreateGuildCost) + " mesos to create a Guild.")
		return
	}

	g := s.establishGuild(ctx, m.name)
	if g == nil {
		s.send(genericGuildMessage(0x23))
		for _, o := range others {
			o.send(genericGuildMessage(0x26))
		}
		return
	}
	gid := g.id
	s.popup("You have successfully created a Guild.")

	for _, o := range others {
		v := o.now.Load()
		hub.mu.Lock()
		if int32(len(g.members)) >= g.capacity || hub.guildByChar[o.id] != 0 {
			hub.mu.Unlock()
			continue
		}
		rank, text := int8(5), "You have successfully joined the new Guild."
		if hub.partyByChar[o.id] == partyID {
			rank, text = 2, "You have successfully cofounded a Guild."
		}
		joined := &guildMember{id: o.id, name: o.name, level: v.level, job: hub.jobOf(o.id), guildRank: rank, allianceRank: 5, online: true}
		g.members = append(g.members, joined)
		hub.guildByChar[o.id] = gid
		ids, snap, copied := g.memberIDs(), g.clone(), *joined
		hub.mu.Unlock()

		s.srv.broadcastToIDs(me.world, ids, o.id, newGuildMemberPacket(gid, copied))
		o.send(showGuildInfoPacket(snap))
		o.send(chat.ServerNotice(chat.NoticePopup, text))
		o.session.later(func(p *Player) { p.Char.GuildID, p.Char.GuildRank = gid, int32(rank) })
		s.saveCharGuildStatus(ctx, o.id, gid, rank, 5)
	}
	s.srv.guildLooksChanged(me.world, gid)
}

// establishGuild makes the guild with the player as its master, who pays for it and is
// shown it. It returns nil if the name is taken or it cannot be stored.
func (s *session) establishGuild(ctx context.Context, name string) *socialGuild {
	me, cost, hub := s.player, s.srv.cfg.game().CreateGuildCost, s.srv.social()
	gid, ok := s.storeGuild(ctx, name)
	if !ok {
		return nil
	}
	me.Char.Meso -= cost
	s.send(statChanged(me, true, statValue{character.StatMeso, me.Char.Meso}))

	hub.mu.Lock()
	g := &socialGuild{
		id: gid, world: me.world, name: name, leaderID: me.Char.ID, capacity: guildDefaultCap,
		signature: int32(s.srv.now().UnixMilli()), rankTitles: defaultGuildRanks,
		members: []*guildMember{{
			id: me.Char.ID, name: me.Char.Name, job: int32(me.Char.Job), level: me.Char.Level,
			guildRank: 1, allianceRank: 5, online: true,
		}},
	}
	hub.guilds[gid] = g
	hub.guildByChar[me.Char.ID] = gid
	hub.guildByName[strings.ToLower(name)] = gid
	snap := g.clone()
	hub.mu.Unlock()

	me.Char.GuildID, me.Char.GuildRank = gid, 1
	s.saveCharGuildStatus(ctx, me.Char.ID, gid, 1, 5)
	s.send(showGuildInfoPacket(snap))
	return g
}

// jobOf is the job of a party member as the party has it. hub.mu must be held.
func (h *socialHub) jobOf(id int32) int32 {
	if p := h.parties[h.partyByChar[id]]; p != nil {
		if m := p.memberByID(id); m != nil {
			return m.job
		}
	}
	return 0
}

// storeGuild writes the row of a new guild. It fails if the name is taken.
// Port of net/server/guild/Guild.java createGuild.
func (s *session) storeGuild(ctx context.Context, name string) (int32, bool) {
	hub := s.srv.social()
	hub.mu.Lock()
	if _, taken := hub.guildByName[strings.ToLower(name)]; taken {
		hub.mu.Unlock()
		return 0, false
	}
	hub.nextGuildID++
	id := hub.nextGuildID
	hub.mu.Unlock()
	if db := s.srv.socialDB(); db != nil {
		res, err := db.sql.ExecContext(ctx, "INSERT INTO guilds (`leader`, `name`, `signature`) VALUES (?, ?, ?)",
			s.player.Char.ID, name, int32(s.srv.now().UnixMilli()))
		if err != nil {
			s.log.Warn("could not create a guild", "guild", name, "err", err)
			return 0, false
		}
		if inserted, err := res.LastInsertId(); err == nil && inserted > 0 {
			id = int32(inserted)
		}
	}
	return id, true
}

// guildLooksChanged shows those around each member of a guild its name and mark.
// Port of broadcastNameChanged and broadcastEmblemChanged of Guild.java.
func (srv *Server) guildLooksChanged(world int, gid int32) {
	hub := srv.social()
	hub.mu.Lock()
	g := hub.guilds[gid]
	if g == nil {
		hub.mu.Unlock()
		return
	}
	snap := g.clone()
	hub.mu.Unlock()
	for _, m := range srv.onlineMembersByIDs(world, snap.memberIDs()) {
		v := m.now.Load()
		name, mark := guildNameChangedPacket(m.id, snap.name), guildMarkChangedPacket(m.id, snap)
		srv.mu.Lock()
		srv.onField(fieldKey{m.world, m.channel, v.mapID, v.instance}, func(o *member, _ *view) {
			if o != m {
				o.send(name)
				o.send(mark)
			}
		})
		srv.mu.Unlock()
	}
}

// createGuildPacket asks a player to agree to a new guild.
// Port of createGuildMessage of net/server/guild/GuildPackets.java.
func createGuildPacket(master, guild string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(3)
	w.WriteInt(0)
	w.WriteMapleString(master)
	w.WriteMapleString(guild)
	return w
}

// commas is constants/game/GameConstants.java numberWithCommas.
func commas(n int32) string {
	digits, sign := strconv.FormatInt(int64(n), 10), ""
	if n < 0 {
		digits, sign = digits[1:], "-"
	}
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return sign + digits
}
