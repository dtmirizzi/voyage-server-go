package channel

import (
	"context"
	"slices"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// ============================================================================
// 3. ALLIANCE (Recv_ALLIANCE_OPERATION 0x8F, Recv_DENY_ALLIANCE_REQUEST 0x90)
// ============================================================================

type socialAlliance struct {
	id         int32
	name       string
	capacity   int32
	notice     string
	rankTitles [5]string
	guilds     []int32
}

func (a *socialAlliance) clone() *socialAlliance {
	cp := *a
	cp.guilds = append([]int32(nil), a.guilds...)
	return &cp
}

func (h *socialHub) allianceSnapshotLocked(a *socialAlliance) (*socialAlliance, []*socialGuild, []int32) {
	asnap := a.clone()
	gsnaps := make([]*socialGuild, 0, len(a.guilds))
	var memberIDs []int32
	for _, gid := range a.guilds {
		if g := h.guilds[gid]; g != nil {
			gsnaps = append(gsnaps, g.clone())
			memberIDs = append(memberIDs, g.memberIDs()...)
		}
	}
	return asnap, gsnaps, memberIDs
}

// createAlliance forms an alliance from guilds, with room for those only. It returns nil
// if it could not be written. Port of net/server/guild/Alliance.java createAlliance.
func (srv *Server) createAlliance(name string, guildIDs ...int32) *socialAlliance {
	hub := srv.social()
	id := int32(0)
	if records := srv.allianceStore(); records != nil {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		var err error
		if id, err = records.CreateAlliance(ctx, name, guildIDs); err != nil {
			srv.log.Error("could not create an alliance", "name", name, "err", err)
			return nil
		}
	}
	defer func() { srv.saveAlliance(id) }() // the capacity, once the lock is free
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if id == 0 {
		hub.nextAllianceID++
		id = hub.nextAllianceID
	}
	hub.nextAllianceID = max(hub.nextAllianceID, id)
	a := &socialAlliance{
		id:         id,
		name:       name,
		capacity:   int32(len(guildIDs)),
		rankTitles: defaultAllianceRanks,
	}
	for i, gid := range guildIDs {
		g := hub.guilds[gid]
		if g == nil || g.allianceID != 0 {
			continue
		}
		g.allianceID = a.id
		a.guilds = append(a.guilds, gid)
		for _, m := range g.members {
			switch {
			case i == 0 && m.id == g.leaderID:
				m.allianceRank = 1
			case m.id == g.leaderID:
				m.allianceRank = 2
			default:
				m.allianceRank = 5
			}
		}
	}
	hub.alliances[a.id] = a
	return a.clone()
}

// handleAllianceOperation ports net/server/channel/handlers/AllianceOperationHandler.java.
func (s *session) handleAllianceOperation(ctx context.Context, p *packet.Reader) error {
	me := s.player
	hub := s.srv.social()
	op := p.ReadUnsignedByte()
	// Java saves the alliance after what was done to it.
	changed := int32(0)
	var ranked []int32
	defer func() {
		if changed != 0 {
			s.srv.saveAlliance(changed)
			s.srv.saveRanks(ranked...)
		}
	}()

	hub.mu.Lock()
	gid := hub.guildByChar[me.Char.ID]
	g := hub.guilds[gid]
	if g == nil {
		hub.mu.Unlock()
		s.send(chat.EnableActions())
		return nil
	}
	actor := g.memberByID(me.Char.ID)
	if actor == nil {
		hub.mu.Unlock()
		s.send(chat.EnableActions())
		return nil
	}
	var alliance *socialAlliance
	if g.allianceID > 0 {
		alliance = hub.alliances[g.allianceID]
	}
	if alliance == nil {
		if op != 0x04 {
			hub.mu.Unlock()
			s.send(chat.EnableActions())
			return nil
		}
	} else {
		if op == 0x04 {
			hub.mu.Unlock()
			s.send(chat.ServerNotice(chat.NoticePinkText, "Your guild is already registered on a guild alliance."))
			s.send(chat.EnableActions())
			return nil
		}
		if (op != 0x01 && actor.allianceRank > 2) || !slices.Contains(alliance.guilds, gid) {
			hub.mu.Unlock()
			s.send(chat.EnableActions())
			return nil
		}
	}

	if alliance != nil && op != 0x01 {
		changed, ranked = alliance.id, slices.Clone(alliance.guilds)
	}

	switch op {
	case 0x01: // request alliance info
		asnap, gsnaps, _ := hub.allianceSnapshotLocked(alliance)
		hub.mu.Unlock()
		s.send(updateAllianceInfoPacket(asnap, gsnaps))
		s.send(allianceNoticePacket(asnap.id, asnap.notice))

	case 0x02: // leave alliance
		if actor.guildRank != 1 {
			hub.mu.Unlock()
			return nil
		}
		aid := alliance.id
		leavingSnap := g.clone()
		leavingIDs := g.memberIDs()
		alliance.guilds = slices.DeleteFunc(alliance.guilds, func(id int32) bool { return id == gid })
		g.allianceID = 0
		for _, m := range g.members {
			m.allianceRank = 5
		}
		disband := len(alliance.guilds) < 2
		var remIDs []int32
		var asnap *socialAlliance
		var gsnaps []*socialGuild
		if disband {
			for _, ogid := range alliance.guilds {
				if og := hub.guilds[ogid]; og != nil {
					og.allianceID = 0
					for _, m := range og.members {
						m.allianceRank = 5
					}
					remIDs = append(remIDs, og.memberIDs()...)
				}
			}
			delete(hub.alliances, aid)
		} else {
			asnap, gsnaps, remIDs = hub.allianceSnapshotLocked(alliance)
		}
		hub.mu.Unlock()

		if disband {
			s.srv.deleteAlliance(aid)
			s.srv.broadcastToIDs(me.world, append(remIDs, leavingIDs...), 0, disbandAlliancePacket(aid))
		} else {
			remPkt := removeGuildFromAlliancePacket(asnap, leavingSnap, false)
			s.srv.broadcastToIDs(me.world, remIDs, 0, remPkt)
			s.srv.broadcastToIDs(me.world, remIDs, 0, getGuildAlliancesPacket(gsnaps))
			s.srv.broadcastToIDs(me.world, leavingIDs, 0, disbandAlliancePacket(aid))
		}
		if db := s.srv.socialDB(); db != nil {
			_, _ = db.sql.ExecContext(ctx, "UPDATE guilds SET allianceId = 0 WHERE guildid = ?", gid)
		}

	case 0x03: // invite guild
		guildName := p.ReadLengthPrefixedString()
		if int32(len(alliance.guilds)) >= alliance.capacity {
			hub.mu.Unlock()
			s.send(chat.ServerNotice(chat.NoticePinkText, "Your alliance cannot comport any more guilds at the moment."))
			return nil
		}
		refuse := func(why string) {
			hub.mu.Unlock()
			s.send(chat.ServerNotice(chat.NoticePinkText, why))
		}
		tg := hub.guilds[hub.guildByName[strings.ToLower(guildName)]]
		if tg == nil { // Alliance.java sendInvitation
			refuse("The entered guild does not exist.")
			return nil
		}
		if tg.allianceID > 0 {
			refuse("The entered guild is already registered on a guild alliance.")
			return nil
		}
		targetLeaderID := tg.leaderID
		leader, _ := s.srv.findOnlineByID(me.world, targetLeaderID)
		if leader == nil {
			refuse("The master of the guild that you offered an invitation is currently not online.")
			return nil
		}
		if _, waiting := hub.allianceInvites[targetLeaderID]; waiting {
			refuse("The master of the guild that you offered an invitation is currently managing another invite.")
			return nil
		}
		aid := alliance.id
		hub.allianceInvites[targetLeaderID] = socialInvite{
			groupID:   aid,
			fromID:    me.Char.ID,
			fromName:  me.Char.Name,
			guildName: tg.name,
		}
		hub.mu.Unlock()

		leader.send(allianceInvitePacket(aid, me.Char.Name))

	case 0x04: // accept invite
		allianceID := p.ReadInt()
		if actor.guildRank != 1 {
			hub.mu.Unlock()
			return nil
		}
		inv, ok := hub.allianceInvites[me.Char.ID]
		if !ok || inv.groupID != allianceID {
			hub.mu.Unlock()
			return nil
		}
		delete(hub.allianceInvites, me.Char.ID)
		a := hub.alliances[allianceID]
		if a == nil || int32(len(a.guilds)) >= a.capacity {
			hub.mu.Unlock()
			s.send(chat.ServerNotice(chat.NoticePinkText, "Your alliance cannot comport any more guilds at the moment."))
			return nil
		}
		a.guilds = append(a.guilds, gid)
		g.allianceID = a.id
		changed, ranked = a.id, slices.Clone(a.guilds)
		for _, m := range g.members {
			if m.id == g.leaderID {
				m.allianceRank = 2
			} else {
				m.allianceRank = 5
			}
		}
		newGuildSnap := g.clone()
		newGuildIDs := g.memberIDs()
		asnap, gsnaps, allIDs := hub.allianceSnapshotLocked(a)
		hub.mu.Unlock()

		s.srv.broadcastToIDs(me.world, allIDs, 0, addGuildToAlliancePacket(asnap, newGuildSnap))
		s.srv.broadcastToIDs(me.world, allIDs, 0, updateAllianceInfoPacket(asnap, gsnaps))
		s.srv.broadcastToIDs(me.world, allIDs, 0, allianceNoticePacket(asnap.id, asnap.notice))
		s.srv.broadcastToIDs(me.world, newGuildIDs, 0, chat.ServerNotice(chat.NoticePinkText, "Your guild has joined the ["+asnap.name+"] union."))
		if db := s.srv.socialDB(); db != nil {
			_, _ = db.sql.ExecContext(ctx, "UPDATE guilds SET allianceId = ? WHERE guildid = ?", asnap.id, gid)
		}

	case 0x06: // expel guild
		expelGID := p.ReadInt()
		allianceID := p.ReadInt()
		if alliance.id != allianceID || !slices.Contains(alliance.guilds, expelGID) || expelGID == gid {
			hub.mu.Unlock()
			return nil
		}
		eg := hub.guilds[expelGID]
		if eg == nil {
			hub.mu.Unlock()
			return nil
		}
		egSnap := eg.clone()
		egIDs := eg.memberIDs()
		alliance.guilds = slices.DeleteFunc(alliance.guilds, func(id int32) bool { return id == expelGID })
		eg.allianceID = 0
		for _, m := range eg.members {
			m.allianceRank = 5
		}
		asnap, gsnaps, remIDs := hub.allianceSnapshotLocked(alliance)
		hub.mu.Unlock()

		s.srv.broadcastToIDs(me.world, remIDs, 0, removeGuildFromAlliancePacket(asnap, egSnap, true))
		s.srv.broadcastToIDs(me.world, remIDs, 0, getGuildAlliancesPacket(gsnaps))
		s.srv.broadcastToIDs(me.world, remIDs, 0, allianceNoticePacket(asnap.id, asnap.notice))
		s.srv.broadcastToIDs(me.world, egIDs, 0, disbandAlliancePacket(allianceID))
		s.srv.allianceSays(me.world, remIDs, "["+egSnap.name+"] guild has been expelled from the union.")
		if db := s.srv.socialDB(); db != nil {
			_, _ = db.sql.ExecContext(ctx, "UPDATE guilds SET allianceId = 0 WHERE guildid = ?", expelGID)
		}

	case 0x07: // change alliance leader
		victimID := p.ReadInt()
		var oldLeader, newLeader *guildMember
		for _, ogid := range alliance.guilds {
			if og := hub.guilds[ogid]; og != nil {
				for _, m := range og.members {
					if m.allianceRank == 1 {
						oldLeader = m
					}
					if m.id == victimID {
						newLeader = m
					}
				}
			}
		}
		if newLeader == nil || newLeader.allianceRank != 2 {
			hub.mu.Unlock()
			return nil
		}
		if oldLeader != nil {
			oldLeader.allianceRank = 2
		}
		newLeader.allianceRank = 1
		appointed := newLeader.name
		_, gsnaps, allIDs := hub.allianceSnapshotLocked(alliance)
		hub.mu.Unlock()

		s.srv.broadcastToIDs(me.world, allIDs, 0, getGuildAlliancesPacket(gsnaps))
		s.srv.allianceSays(me.world, allIDs, "'"+appointed+"' has been appointed as the new head of this Alliance.")

	case 0x08: // change rank titles
		var titles [5]string
		for i := range 5 {
			titles[i] = p.ReadLengthPrefixedString()
		}
		alliance.rankTitles = titles
		aid := alliance.id
		_, _, allIDs := hub.allianceSnapshotLocked(alliance)
		hub.mu.Unlock()

		s.srv.broadcastToIDs(me.world, allIDs, 0, changeAllianceRankTitlePacket(aid, titles))

	case 0x09: // change member alliance rank
		targetID := p.ReadInt()
		raise := p.ReadUnsignedByte() > 0
		var target *guildMember
		for _, ogid := range alliance.guilds {
			if og := hub.guilds[ogid]; og != nil {
				if m := og.memberByID(targetID); m != nil {
					target = m
					break
				}
			}
		}
		if target == nil {
			hub.mu.Unlock()
			return nil
		}
		nextRank := target.allianceRank + 1
		if raise {
			nextRank = target.allianceRank - 1
		}
		if nextRank < 3 || nextRank > 5 {
			hub.mu.Unlock()
			return nil
		}
		target.allianceRank = nextRank
		reassigned := "'" + target.name + "' has been reassigned to '" + alliance.rankTitles[nextRank-1] + "' in this Alliance."
		_, gsnaps, allIDs := hub.allianceSnapshotLocked(alliance)
		hub.mu.Unlock()

		s.srv.broadcastToIDs(me.world, allIDs, 0, getGuildAlliancesPacket(gsnaps))
		s.srv.allianceSays(me.world, allIDs, reassigned)

	case 0x0A: // change notice
		notice := p.ReadLengthPrefixedString()
		alliance.notice = notice
		aid := alliance.id
		_, _, allIDs := hub.allianceSnapshotLocked(alliance)
		hub.mu.Unlock()

		s.srv.broadcastToIDs(me.world, allIDs, 0, allianceNoticePacket(aid, notice))
		s.srv.broadcastToIDs(me.world, allIDs, 0, chat.ServerNotice(chat.NoticePinkText, "* Alliance Notice : "+notice))

	default:
		hub.mu.Unlock()
		s.send(chat.ServerNotice(chat.NoticeBlue, "Feature not available"))
	}
	return nil
}

// allianceSays is Alliance.java dropMessage, to the members of its guilds.
func (srv *Server) allianceSays(world int, ids []int32, text string) {
	srv.broadcastToIDs(world, ids, 0, chat.ServerNotice(chat.NoticePinkText, text))
}

// handleDenyAllianceRequest ports net/server/channel/handlers/DenyAllianceRequestHandler.java.
func (s *session) handleDenyAllianceRequest(p *packet.Reader) error {
	_ = p.ReadUnsignedByte()
	inviterName := p.ReadLengthPrefixedString()
	guildName := p.ReadLengthPrefixedString()

	me := s.player
	inviter, _ := s.srv.findOnlineByName(me.world, inviterName)
	if inviter == nil {
		return nil
	}
	hub := s.srv.social()
	hub.mu.Lock()
	inv, ok := hub.allianceInvites[me.Char.ID]
	matched := ok && inv.fromID == inviter.id
	if matched {
		delete(hub.allianceInvites, me.Char.ID)
	}
	hub.mu.Unlock()

	if matched {
		inviter.send(chat.ServerNotice(chat.NoticePinkText, "["+guildName+"] guild has denied your guild alliance invitation."))
	}
	return nil
}

// Alliance packets — ported from net/server/guild/GuildPackets.java:385-512.

func writeAllianceHeader(w *packet.Writer, a *socialAlliance) {
	w.WriteInt(a.id)
	w.WriteMapleString(a.name)
	for _, t := range a.rankTitles {
		w.WriteMapleString(t)
	}
	w.WriteByteInt(len(a.guilds))
	for _, gid := range a.guilds {
		w.WriteInt(gid)
	}
	w.WriteInt(a.capacity)
	w.WriteMapleString(a.notice)
}

func updateAllianceInfoPacket(a *socialAlliance, guilds []*socialGuild) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ALLIANCE_OPERATION)
	w.WriteByteInt(0x0F)
	writeAllianceHeader(w, a)
	for _, g := range guilds {
		writeGuildInfoBody(w, g)
	}
	return w
}

func getGuildAlliancesPacket(guilds []*socialGuild) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ALLIANCE_OPERATION)
	w.WriteByteInt(0x0D)
	w.WriteInt(int32(len(guilds)))
	for _, g := range guilds {
		writeGuildInfoBody(w, g)
	}
	return w
}

func addGuildToAlliancePacket(a *socialAlliance, newGuild *socialGuild) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ALLIANCE_OPERATION)
	w.WriteByteInt(0x12)
	writeAllianceHeader(w, a)
	w.WriteInt(newGuild.id)
	writeGuildInfoBody(w, newGuild)
	return w
}

func removeGuildFromAlliancePacket(a *socialAlliance, removed *socialGuild, expelled bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ALLIANCE_OPERATION)
	w.WriteByteInt(0x10)
	writeAllianceHeader(w, a)
	w.WriteInt(removed.id)
	writeGuildInfoBody(w, removed)
	w.WriteBool(expelled)
	return w
}

func disbandAlliancePacket(allianceID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ALLIANCE_OPERATION)
	w.WriteByteInt(0x1D)
	w.WriteInt(allianceID)
	return w
}

func allianceInvitePacket(allianceID int32, inviterName string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ALLIANCE_OPERATION)
	w.WriteByteInt(0x03)
	w.WriteInt(allianceID)
	w.WriteMapleString(inviterName)
	w.WriteShort(0)
	return w
}

func allianceNoticePacket(allianceID int32, notice string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ALLIANCE_OPERATION)
	w.WriteByteInt(0x1C)
	w.WriteInt(allianceID)
	w.WriteMapleString(notice)
	return w
}

func changeAllianceRankTitlePacket(allianceID int32, titles [5]string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ALLIANCE_OPERATION)
	w.WriteByteInt(0x1A)
	w.WriteInt(allianceID)
	for _, t := range titles {
		w.WriteMapleString(t)
	}
	return w
}
