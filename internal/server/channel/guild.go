package channel

import (
	"context"
	"slices"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// ============================================================================
// 2. GUILD (Recv_GUILD_OPERATION 0x7E, Recv_DENY_GUILD_REQUEST 0x7F)
// ============================================================================

type guildMember struct {
	id           int32
	name         string
	job          int32
	level        int32
	guildRank    int8
	allianceRank int8
	online       bool
}

type socialGuild struct {
	id          int32
	world       int
	name        string
	leaderID    int32
	capacity    int32
	logoBG      int16
	logoBGColor int8
	logo        int16
	logoColor   int8
	notice      string
	gp          int32
	signature   int32
	allianceID  int32
	rankTitles  [5]string
	members     []*guildMember
}

func (g *socialGuild) memberByID(id int32) *guildMember {
	for _, m := range g.members {
		if m.id == id {
			return m
		}
	}
	return nil
}

func (g *socialGuild) memberIDs() []int32 {
	ids := make([]int32, len(g.members))
	for i, m := range g.members {
		ids[i] = m.id
	}
	return ids
}

func (g *socialGuild) clone() *socialGuild {
	cp := *g
	cp.members = make([]*guildMember, len(g.members))
	for i, m := range g.members {
		mc := *m
		cp.members[i] = &mc
	}
	return &cp
}

func isGuildNameAcceptable(name string) bool {
	if len(name) < 3 || len(name) > 12 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return true
}

// handleGuildOperation ports net/server/channel/handlers/GuildOperationHandler.java.
func (s *session) handleGuildOperation(ctx context.Context, p *packet.Reader) error {
	typ := p.ReadUnsignedByte()
	me := s.player
	hub := s.srv.social()

	switch typ {
	case 0x00:
		hub.mu.Lock()
		g := hub.guilds[hub.guildByChar[me.Char.ID]]
		var snap *socialGuild
		if g != nil {
			snap = g.clone()
		}
		hub.mu.Unlock()
		s.send(showGuildInfoPacket(snap))

	case 0x02: // create guild
		if me.Char.GuildID > 0 {
			s.send(chat.ServerNotice(chat.NoticePopup, "You cannot create a new Guild while in one."))
			return nil
		}
		if me.Char.Meso < guildCreateCost {
			s.send(chat.ServerNotice(chat.NoticePopup, "You do not have 1,500,000 mesos to create a Guild."))
			return nil
		}
		guildName := p.ReadLengthPrefixedString()
		if !isGuildNameAcceptable(guildName) {
			s.send(chat.ServerNotice(chat.NoticePopup, "The Guild name you have chosen is not accepted."))
			return nil
		}
		lower := strings.ToLower(guildName)

		hub.mu.Lock()
		if hub.guildByChar[me.Char.ID] > 0 {
			hub.mu.Unlock()
			s.send(genericGuildMessage(33))
			return nil
		}
		if _, exists := hub.guildByName[lower]; exists {
			hub.mu.Unlock()
			s.send(genericGuildMessage(28))
			return nil
		}
		hub.nextGuildID++
		gid := hub.nextGuildID
		hub.mu.Unlock()

		// Persist to MySQL guilds table when running with *DB.
		if db := s.srv.socialDB(); db != nil {
			res, err := db.sql.ExecContext(ctx,
				"INSERT INTO guilds (`leader`, `name`, `signature`) VALUES (?, ?, ?)",
				me.Char.ID, guildName, 1)
			if err != nil {
				s.log.Warn("guild create DB insert failed", "guild", guildName, "err", err)
				s.send(genericGuildMessage(38))
				return nil
			}
			if inserted, err := res.LastInsertId(); err == nil && inserted > 0 {
				gid = int32(inserted)
			}
		}

		leader := &guildMember{
			id:           me.Char.ID,
			name:         me.Char.Name,
			job:          int32(me.Char.Job),
			level:        me.Char.Level,
			guildRank:    1,
			allianceRank: 5,
			online:       true,
		}
		g := &socialGuild{
			id:         gid,
			world:      me.world,
			name:       guildName,
			leaderID:   me.Char.ID,
			capacity:   guildDefaultCap,
			signature:  1,
			rankTitles: defaultGuildRanks,
			members:    []*guildMember{leader},
		}
		hub.mu.Lock()
		hub.guilds[gid] = g
		hub.guildByChar[me.Char.ID] = gid
		hub.guildByName[lower] = gid
		snap := g.clone()
		hub.mu.Unlock()

		me.Char.GuildID = gid
		me.Char.GuildRank = 1
		me.Char.Meso -= guildCreateCost
		s.send(statChanged(me, true, statValue{character.StatMeso, me.Char.Meso}))
		s.send(showGuildInfoPacket(snap))
		s.srv.broadcastToMap(me, guildNameChangedPacket(me.Char.ID, snap.name))
		s.srv.broadcastToMap(me, guildMarkChangedPacket(me.Char.ID, snap))
		s.saveCharGuildStatus(ctx, me.Char.ID, gid, 1, 5)

	case 0x05: // invite
		targetName := p.ReadLengthPrefixedString()
		hub.mu.Lock()
		gid := hub.guildByChar[me.Char.ID]
		g := hub.guilds[gid]
		if g == nil {
			hub.mu.Unlock()
			return nil
		}
		inviter := g.memberByID(me.Char.ID)
		if inviter == nil || inviter.guildRank > 2 {
			hub.mu.Unlock()
			return nil
		}
		full := int32(len(g.members)) >= g.capacity
		hub.mu.Unlock()

		if full {
			s.send(genericGuildMessage(41))
			return nil
		}
		target, _ := s.srv.findOnlineByName(me.world, targetName)
		if target == nil {
			s.send(genericGuildMessage(42))
			return nil
		}
		hub.mu.Lock()
		if hub.guildByChar[target.id] > 0 {
			hub.mu.Unlock()
			s.send(genericGuildMessage(40))
			return nil
		}
		if _, busy := hub.guildInvites[target.id]; busy {
			hub.mu.Unlock()
			s.send(responseGuildMessage(54, target.name))
			return nil
		}
		hub.guildInvites[target.id] = socialInvite{
			groupID:  gid,
			fromID:   me.Char.ID,
			fromName: me.Char.Name,
		}
		hub.mu.Unlock()

		target.send(guildInvitePacket(gid, me.Char.Name))

	case 0x06: // accept invite / join guild
		gid := p.ReadInt()
		cid := p.ReadInt()
		if cid != me.Char.ID || me.Char.GuildID > 0 {
			return nil
		}
		hub.mu.Lock()
		inv, ok := hub.guildInvites[me.Char.ID]
		if !ok || inv.groupID != gid {
			hub.mu.Unlock()
			return nil
		}
		delete(hub.guildInvites, me.Char.ID)
		g := hub.guilds[gid]
		if g == nil || int32(len(g.members)) >= g.capacity {
			hub.mu.Unlock()
			s.send(chat.ServerNotice(chat.NoticePopup, "The guild you are trying to join is already full."))
			return nil
		}
		gm := &guildMember{
			id:           me.Char.ID,
			name:         me.Char.Name,
			job:          int32(me.Char.Job),
			level:        me.Char.Level,
			guildRank:    5,
			allianceRank: 5,
			online:       true,
		}
		g.members = append(g.members, gm)
		hub.guildByChar[me.Char.ID] = gid
		ids := g.memberIDs()
		snap := g.clone()
		gmCopy := *gm
		hub.mu.Unlock()

		me.Char.GuildID = gid
		me.Char.GuildRank = 5
		s.send(showGuildInfoPacket(snap))
		s.srv.broadcastToIDs(me.world, ids, me.Char.ID, newGuildMemberPacket(gid, gmCopy))
		s.srv.broadcastToMap(me, guildNameChangedPacket(me.Char.ID, snap.name))
		s.srv.broadcastToMap(me, guildMarkChangedPacket(me.Char.ID, snap))
		s.saveCharGuildStatus(ctx, me.Char.ID, gid, 5, 5)

	case 0x07: // leave guild
		cid := p.ReadInt()
		name := p.ReadLengthPrefixedString()
		if cid != me.Char.ID || name != me.Char.Name || me.Char.GuildID <= 0 {
			return nil
		}
		hub.mu.Lock()
		gid := hub.guildByChar[me.Char.ID]
		g := hub.guilds[gid]
		if g == nil {
			hub.mu.Unlock()
			return nil
		}
		leaving := g.memberByID(me.Char.ID)
		if leaving == nil {
			hub.mu.Unlock()
			return nil
		}
		leavingCopy := *leaving
		disband := g.leaderID == me.Char.ID || len(g.members) <= 1
		var memberIDs []int32
		if disband {
			memberIDs = g.memberIDs()
			for _, id := range memberIDs {
				delete(hub.guildByChar, id)
			}
			delete(hub.guildByName, strings.ToLower(g.name))
			delete(hub.guilds, gid)
		} else {
			g.members = slices.DeleteFunc(g.members, func(m *guildMember) bool { return m.id == me.Char.ID })
			delete(hub.guildByChar, me.Char.ID)
			memberIDs = g.memberIDs()
		}
		hub.mu.Unlock()

		me.Char.GuildID = 0
		me.Char.GuildRank = 5
		s.send(updateGPPacket(gid, 0))
		if disband {
			for _, m := range s.srv.onlineMembersByIDs(me.world, memberIDs) {
				if m.id != me.Char.ID {
					m.session.post(func(pl *Player) { pl.Char.GuildID = 0; pl.Char.GuildRank = 5 })
				}
				m.send(guildDisbandPacket(gid))
			}
			if db := s.srv.socialDB(); db != nil {
				_, _ = db.sql.ExecContext(ctx, "UPDATE characters SET guildid = 0, guildrank = 5 WHERE guildid = ?", gid)
				_, _ = db.sql.ExecContext(ctx, "DELETE FROM guilds WHERE guildid = ?", gid)
			}
		} else {
			s.send(showGuildInfoPacket(nil))
			s.srv.broadcastToIDs(me.world, memberIDs, me.Char.ID, guildMemberLeftPacket(gid, leavingCopy, false))
			s.saveCharGuildStatus(ctx, me.Char.ID, 0, 5, 5)
		}
		s.srv.broadcastToMap(me, guildNameChangedPacket(me.Char.ID, ""))

	case 0x08: // expel member
		cid := p.ReadInt()
		name := p.ReadLengthPrefixedString()
		hub.mu.Lock()
		gid := hub.guildByChar[me.Char.ID]
		g := hub.guilds[gid]
		if g == nil {
			hub.mu.Unlock()
			return nil
		}
		actor := g.memberByID(me.Char.ID)
		victim := g.memberByID(cid)
		if actor == nil || actor.guildRank > 2 || victim == nil || victim.id == me.Char.ID {
			hub.mu.Unlock()
			return nil
		}
		victimCopy := *victim
		if name != "" {
			victimCopy.name = name
		}
		g.members = slices.DeleteFunc(g.members, func(m *guildMember) bool { return m.id == cid })
		delete(hub.guildByChar, cid)
		remainingIDs := g.memberIDs()
		hub.mu.Unlock()

		pkt := guildMemberLeftPacket(gid, victimCopy, true)
		s.srv.broadcastToIDs(me.world, remainingIDs, 0, pkt)
		if vm, _ := s.srv.findOnlineByID(me.world, cid); vm != nil {
			vm.session.post(func(pl *Player) { pl.Char.GuildID = 0; pl.Char.GuildRank = 5 })
			vm.send(pkt)
			vm.send(showGuildInfoPacket(nil))
		}
		s.saveCharGuildStatus(ctx, cid, 0, 5, 5)

	case 0x0D: // change rank titles
		var titles [5]string
		for i := range 5 {
			titles[i] = p.ReadLengthPrefixedString()
		}
		hub.mu.Lock()
		gid := hub.guildByChar[me.Char.ID]
		g := hub.guilds[gid]
		if g == nil || g.leaderID != me.Char.ID {
			hub.mu.Unlock()
			return nil
		}
		g.rankTitles = titles
		ids := g.memberIDs()
		hub.mu.Unlock()

		s.srv.broadcastToIDs(me.world, ids, 0, guildRankTitleChangePacket(gid, titles))
		if db := s.srv.socialDB(); db != nil {
			_, _ = db.sql.ExecContext(ctx,
				"UPDATE guilds SET rank1title = ?, rank2title = ?, rank3title = ?, rank4title = ?, rank5title = ? WHERE guildid = ?",
				titles[0], titles[1], titles[2], titles[3], titles[4], gid)
		}

	case 0x0E: // change member rank
		cid := p.ReadInt()
		newRank := p.ReadSignedByte()
		if newRank <= 1 || newRank > 5 {
			return nil
		}
		hub.mu.Lock()
		gid := hub.guildByChar[me.Char.ID]
		g := hub.guilds[gid]
		if g == nil {
			hub.mu.Unlock()
			return nil
		}
		actor := g.memberByID(me.Char.ID)
		target := g.memberByID(cid)
		if actor == nil || target == nil || actor.guildRank > 2 || (newRank <= 2 && actor.guildRank != 1) {
			hub.mu.Unlock()
			return nil
		}
		target.guildRank = newRank
		ids := g.memberIDs()
		hub.mu.Unlock()

		if tm, _ := s.srv.findOnlineByID(me.world, cid); tm != nil {
			tm.session.post(func(pl *Player) { pl.Char.GuildRank = int32(newRank) })
		}
		s.srv.broadcastToIDs(me.world, ids, 0, guildChangeRankPacket(gid, cid, newRank))
		s.saveCharGuildStatus(ctx, cid, gid, newRank, 5)

	case 0x0F: // change emblem
		bg := p.ReadShort()
		bgColor := p.ReadSignedByte()
		logo := p.ReadShort()
		logoColor := p.ReadSignedByte()
		if me.Char.Meso < guildEmblemCost {
			s.send(chat.ServerNotice(chat.NoticePopup, "You do not have 5,000,000 mesos to change the Guild emblem."))
			return nil
		}
		hub.mu.Lock()
		gid := hub.guildByChar[me.Char.ID]
		g := hub.guilds[gid]
		if g == nil || g.leaderID != me.Char.ID {
			hub.mu.Unlock()
			return nil
		}
		g.logoBG, g.logoBGColor, g.logo, g.logoColor = bg, bgColor, logo, logoColor
		ids := g.memberIDs()
		snap := g.clone()
		hub.mu.Unlock()

		me.Char.Meso -= guildEmblemCost
		s.send(statChanged(me, true, statValue{character.StatMeso, me.Char.Meso}))
		s.srv.broadcastToIDs(me.world, ids, 0, guildEmblemChangePacket(gid, bg, bgColor, logo, logoColor))
		s.srv.broadcastToMap(me, guildMarkChangedPacket(me.Char.ID, snap))
		if db := s.srv.socialDB(); db != nil {
			_, _ = db.sql.ExecContext(ctx,
				"UPDATE guilds SET logoBG = ?, logoBGColor = ?, logo = ?, logoColor = ? WHERE guildid = ?",
				bg, bgColor, logo, logoColor, gid)
		}

	case 0x10: // change notice
		notice := p.ReadLengthPrefixedString()
		if len(notice) > 100 {
			return nil
		}
		hub.mu.Lock()
		gid := hub.guildByChar[me.Char.ID]
		g := hub.guilds[gid]
		if g == nil {
			hub.mu.Unlock()
			return nil
		}
		actor := g.memberByID(me.Char.ID)
		if actor == nil || actor.guildRank > 2 {
			hub.mu.Unlock()
			return nil
		}
		g.notice = notice
		ids := g.memberIDs()
		hub.mu.Unlock()

		s.srv.broadcastToIDs(me.world, ids, 0, guildNoticePacket(gid, notice))
		if db := s.srv.socialDB(); db != nil {
			_, _ = db.sql.ExecContext(ctx, "UPDATE guilds SET notice = ? WHERE guildid = ?", notice, gid)
		}

	case 0x1E: // guild creation partner confirmation (MatchChecker stub)
		_ = p.ReadInt()
		if p.Available() > 0 {
			_ = p.ReadUnsignedByte()
		}
	}
	return nil
}

// handleDenyGuildRequest ports net/server/channel/handlers/DenyGuildRequestHandler.java.
func (s *session) handleDenyGuildRequest(p *packet.Reader) error {
	reason := p.ReadUnsignedByte()
	if reason < 0x35 || reason > 0x37 {
		reason = 0x37
	}
	inviterName := p.ReadLengthPrefixedString()
	me := s.player
	inviter, _ := s.srv.findOnlineByName(me.world, inviterName)
	if inviter == nil {
		return nil
	}
	hub := s.srv.social()
	hub.mu.Lock()
	inv, ok := hub.guildInvites[me.Char.ID]
	matched := ok && inv.fromID == inviter.id
	if matched {
		delete(hub.guildInvites, me.Char.ID)
	}
	hub.mu.Unlock()

	if matched {
		inviter.send(responseGuildMessage(reason, me.Char.Name))
	}
	return nil
}

func (s *session) saveCharGuildStatus(ctx context.Context, charID, guildID int32, guildRank, allianceRank int8) {
	if db := s.srv.socialDB(); db != nil {
		_, _ = db.sql.ExecContext(ctx,
			"UPDATE characters SET guildid = ?, guildrank = ?, allianceRank = ? WHERE id = ?",
			guildID, guildRank, allianceRank, charID)
	}
}

// Guild packets — ported from net/server/guild/GuildPackets.java.

func writeGuildInfoBody(w *packet.Writer, g *socialGuild) {
	w.WriteInt(g.id)
	w.WriteMapleString(g.name)
	for _, title := range g.rankTitles {
		w.WriteMapleString(title)
	}
	w.WriteByteInt(len(g.members))
	for _, m := range g.members {
		w.WriteInt(m.id)
	}
	for _, m := range g.members {
		writePadded(w, m.name, 13)
		w.WriteInt(m.job)
		w.WriteInt(m.level)
		w.WriteInt(int32(m.guildRank))
		if m.online {
			w.WriteInt(1)
		} else {
			w.WriteInt(0)
		}
		w.WriteInt(g.signature)
		w.WriteInt(int32(m.allianceRank))
	}
	w.WriteInt(g.capacity)
	w.WriteShort(int(g.logoBG))
	w.WriteByteInt(int(g.logoBGColor))
	w.WriteShort(int(g.logo))
	w.WriteByteInt(int(g.logoColor))
	w.WriteMapleString(g.notice)
	w.WriteInt(g.gp)
	w.WriteInt(g.allianceID)
}

func showGuildInfoPacket(g *socialGuild) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x1A)
	if g == nil {
		w.WriteByteInt(0)
		return w
	}
	w.WriteByteInt(1)
	writeGuildInfoBody(w, g)
	return w
}

func guildInvitePacket(guildID int32, fromName string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteInt(guildID)
	w.WriteMapleString(fromName)
	return w
}

func genericGuildMessage(code byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(int(code))
	return w
}

func responseGuildMessage(code byte, targetName string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(int(code))
	w.WriteMapleString(targetName)
	return w
}

func newGuildMemberPacket(guildID int32, m guildMember) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x27)
	w.WriteInt(guildID)
	w.WriteInt(m.id)
	writePadded(w, m.name, 13)
	w.WriteInt(m.job)
	w.WriteInt(m.level)
	w.WriteInt(int32(m.guildRank))
	if m.online {
		w.WriteInt(1)
	} else {
		w.WriteInt(0)
	}
	w.WriteInt(1)
	w.WriteInt(3)
	return w
}

func guildMemberLeftPacket(guildID int32, m guildMember, expelled bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	if expelled {
		w.WriteByteInt(0x2F)
	} else {
		w.WriteByteInt(0x2C)
	}
	w.WriteInt(guildID)
	w.WriteInt(m.id)
	w.WriteMapleString(m.name)
	return w
}

func guildDisbandPacket(guildID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x32)
	w.WriteInt(guildID)
	w.WriteByteInt(1)
	return w
}

func guildRankTitleChangePacket(guildID int32, titles [5]string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x3E)
	w.WriteInt(guildID)
	for _, t := range titles {
		w.WriteMapleString(t)
	}
	return w
}

func guildChangeRankPacket(guildID, charID int32, rank int8) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x40)
	w.WriteInt(guildID)
	w.WriteInt(charID)
	w.WriteByteInt(int(rank))
	return w
}

func guildEmblemChangePacket(guildID int32, bg int16, bgColor int8, logo int16, logoColor int8) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x42)
	w.WriteInt(guildID)
	w.WriteShort(int(bg))
	w.WriteByteInt(int(bgColor))
	w.WriteShort(int(logo))
	w.WriteByteInt(int(logoColor))
	return w
}

func guildNoticePacket(guildID int32, notice string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x44)
	w.WriteInt(guildID)
	w.WriteMapleString(notice)
	return w
}

func updateGPPacket(guildID, gp int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x48)
	w.WriteInt(guildID)
	w.WriteInt(gp)
	return w
}

func guildNameChangedPacket(charID int32, name string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_NAME_CHANGED)
	w.WriteInt(charID)
	w.WriteMapleString(name)
	return w
}

func guildMarkChangedPacket(charID int32, g *socialGuild) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_MARK_CHANGED)
	w.WriteInt(charID)
	w.WriteShort(int(g.logoBG))
	w.WriteByteInt(int(g.logoBGColor))
	w.WriteShort(int(g.logo))
	w.WriteByteInt(int(g.logoColor))
	return w
}
