package channel

import (
	"context"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// ============================================================================
// 6. FAMILY (Recv 0x91..0x99: Open/Pedigree/Add/Accept/Separate/Use/Message/Summon)
// ============================================================================

// familyOnChannel finds a player by name on the session's channel, which is all that
// Java's channel PlayerStorage has.
func (s *session) familyOnChannel(name string) (*member, *view) {
	m, v := s.srv.findOnlineByName(s.player.world, name)
	if m == nil || m.channel != s.player.channel {
		return nil, nil
	}
	return m, v
}

// familyInfo is the player's FAMILY_INFO_RESULT. The hub must not be locked.
func (srv *Server) familyInfo(charID int32) *packet.Writer {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return hub.familyInfoOf(charID)
}

func (h *socialHub) familyInfoOf(charID int32) *packet.Writer {
	e := h.familyByChar[charID]
	if e == nil {
		return noFamily()
	}
	return familyInfoPacket(h.families[e.familyID], e)
}

// handleOpenFamily ports net/server/channel/handlers/OpenFamilyHandler.java.
func (s *session) handleOpenFamily() {
	s.send(s.srv.familyInfo(s.player.Char.ID))
}

// handleOpenFamilyPedigree ports net/server/channel/handlers/OpenFamilyPedigreeHandler.java.
func (s *session) handleOpenFamilyPedigree(p *packet.Reader) {
	target, _ := s.familyOnChannel(p.ReadLengthPrefixedString())
	if target == nil {
		return
	}
	if w := s.srv.pedigree(target.id); w != nil {
		s.send(w)
	}
}

// handleAddFamily ports net/server/channel/handlers/FamilyAddHandler.java.
func (s *session) handleAddFamily(ctx context.Context, p *packet.Reader) {
	targetName := p.ReadLengthPrefixedString()
	me := s.player
	target, targetView := s.familyOnChannel(targetName)
	if target == nil {
		s.send(familyMessagePacket(65, 0))
		return
	}
	if target.id == me.Char.ID {
		s.send(chat.EnableActions())
		return
	}
	if targetView == nil || targetView.mapID != me.Map.ID() || targetView.instance != me.instance ||
		(targetView.hidden && me.Char.GMLevel < target.gmLevel.Load()) {
		s.send(familyMessagePacket(69, 0))
		return
	}
	targetLevel, err := ask(ctx, target.session, func(tp *Player) int32 { return tp.Char.Level })
	if err != nil {
		s.send(familyMessagePacket(65, 0))
		return
	}
	if targetLevel <= 10 {
		s.send(familyMessagePacket(77, 0))
		return
	}
	if diff := targetLevel - me.Char.Level; max(diff, -diff) > 20 {
		s.send(familyMessagePacket(72, 0))
		return
	}

	hub := s.srv.social()
	hub.mu.Lock()
	refusal := func() *packet.Writer {
		mine, theirs := hub.familyByChar[me.Char.ID], hub.familyByChar[target.id]
		if mine != nil && theirs != nil && mine.familyID == theirs.familyID {
			return chat.EnableActions()
		}
		if _, busy := hub.familyInvites[target.id]; busy {
			return familyMessagePacket(73, 0)
		}
		if mine != nil && theirs != nil && hub.families[mine.familyID].generations+hub.families[theirs.familyID].generations > s.srv.cfg.game().FamilyMaxGenerations {
			return familyMessagePacket(76, 0)
		}
		hub.familyInvites[target.id] = socialInvite{fromID: me.Char.ID, fromName: me.Char.Name}
		return nil
	}()
	hub.mu.Unlock()
	if refusal != nil {
		s.send(refusal)
		return
	}

	target.send(familyInvitePacket(me.Char.ID, me.Char.Name))
	s.send(chat.ServerNotice(chat.NoticeBlue, "The invite has been sent."))
	s.send(chat.EnableActions())
}

// handleAcceptFamily ports net/server/channel/handlers/AcceptFamilyHandler.java.
func (s *session) handleAcceptFamily(ctx context.Context, p *packet.Reader) {
	inviterID := p.ReadInt()
	_ = p.ReadLengthPrefixedString()
	accept := p.ReadUnsignedByte() != 0
	me := s.player

	inviter, _ := s.srv.findOnlineByID(me.world, inviterID)
	if inviter == nil {
		s.send(familyMessagePacket(0, 0))
		return
	}
	hub := s.srv.social()
	hub.mu.Lock()
	inv, ok := hub.familyInvites[me.Char.ID]
	if !ok || inv.fromID != inviterID {
		hub.mu.Unlock()
		return
	}
	delete(hub.familyInvites, me.Char.ID)
	hub.mu.Unlock()
	if !accept {
		inviter.send(familyJoinResponsePacket(false, me.Char.Name))
		s.send(familyMessagePacket(0, 0))
		return
	}

	// what the inviter's entry shows, asked of its owner
	them, err := ask(ctx, inviter.session, func(ip *Player) socialFamilyEntry {
		var e socialFamilyEntry
		e.seen(ip.Char)
		return e
	})
	if err != nil {
		s.send(familyMessagePacket(0, 0))
		return
	}
	newEntry := func(familyID int32) *socialFamilyEntry {
		return newFamilyEntry(familyID, me.Char.ID, me.Char.Name, me.Char.Level, int16(me.Char.Job))
	}

	hub.mu.Lock()
	var writes []statement
	theirs, mine := hub.familyByChar[inviterID], hub.familyByChar[me.Char.ID]
	switch {
	case theirs != nil && mine == nil:
		fam := hub.families[theirs.familyID]
		e := newEntry(fam.id)
		e.seniorID = 0
		// Java leaves a half made entry with the player when the senior is full; it is
		// dropped here.
		if theirs.juniorCount() >= familyMaxJuniors {
			hub.mu.Unlock()
			inviter.send(familyMessagePacket(1, 0))
			return
		}
		hub.setSenior(e, theirs)
		writes = append(familyMove(e.charID, fam.id, inviterID), familyInsert(e.charID, fam.id, inviterID))
	case theirs != nil: // the inviter's family takes in the player's
		if hub.families[mine.familyID].leaderID != me.Char.ID || mine.familyID == theirs.familyID {
			// Java would tie a family to itself if the inviter is in it by now.
			hub.mu.Unlock()
			return
		}
		if hub.families[theirs.familyID].generations+hub.families[mine.familyID].generations > s.srv.cfg.game().FamilyMaxGenerations {
			hub.mu.Unlock()
			inviter.send(familyMessagePacket(76, 0))
			s.send(familyMessagePacket(76, 0))
			return
		}
		writes = hub.joinFamily(mine, theirs)
	default: // a new family
		fam := hub.newFamily(me.world)
		theirs = newFamilyEntry(fam.id, inviterID, them.name, them.level, them.job)
		hub.addFamilyEntry(fam, theirs)
		fam.setLeader(theirs)
		leader := []statement{familyInsert(inviterID, fam.id, 0), characterFamily(inviterID, fam.id)}
		if mine == nil {
			e := newEntry(fam.id)
			hub.setSenior(e, theirs)
			writes = append(familyMove(e.charID, fam.id, inviterID), leader...)
			writes = append(writes, familyInsert(e.charID, fam.id, inviterID), familyPrecepts(inviterID, ""))
		} else {
			writes = append(leader, familyPrecepts(inviterID, ""))
			writes = append(writes, hub.joinFamily(mine, theirs)...)
		}
	}
	mine = hub.familyByChar[me.Char.ID]
	fam := hub.families[mine.familyID]
	memberIDs := fam.memberIDs()
	info := hub.familyInfoOf(me.Char.ID)
	var seniors []familyNote // FamilyEntry.java updateSeniorFamilyInfo
	for _, id := range hub.seniorsOf(mine) {
		seniors = append(seniors, familyNote{me.world, id, hub.familyInfoOf(id)})
	}
	hub.mu.Unlock()
	s.srv.familyWrite(writes...)

	s.srv.broadcastToIDs(me.world, memberIDs, me.Char.ID, familyJoinResponsePacket(true, me.Char.Name))
	s.send(familySeniorMessagePacket(them.name))
	s.send(info)
	s.srv.sendFamilyNotes(seniors)
	s.send(familyMessagePacket(0, 0))
}

// seniorsOf are the senior and the senior's senior of an entry.
func (h *socialHub) seniorsOf(e *socialFamilyEntry) (ids []int32) {
	if senior := h.familyByChar[e.seniorID]; senior != nil {
		ids = append(ids, senior.charID)
		if up := h.familyByChar[senior.seniorID]; up != nil {
			ids = append(ids, up.charID)
		}
	}
	return ids
}

// joinFamily puts the leader of a family, with everyone below, under a senior of another.
// It returns what to write. Port of client/FamilyEntry.java join.
func (h *socialHub) joinFamily(e, senior *socialFamilyEntry) []statement {
	if e.seniorID != 0 {
		return nil
	}
	old, fam := h.families[e.familyID], h.families[senior.familyID]
	h.setSenior(e, senior)
	h.addSeniorCount(e, fam.generations, fam) // doFullCount counts them again
	h.doFullCount(h.familyByChar[fam.leaderID])
	writes := []statement{familyPrecepts(old.leaderID, nil)}
	h.branch(e, func(x *socialFamilyEntry) {
		x.familyID = fam.id // a senior without room has not moved them
		fam.entries[x.charID] = x
		if x == e {
			writes = append(writes, familyMove(x.charID, fam.id, senior.charID)...)
		} else {
			writes = append(writes, statement{"UPDATE family_character SET familyid = ? WHERE cid = ?", []any{fam.id, x.charID}},
				characterFamily(x.charID, fam.id))
		}
	})
	delete(h.families, old.id)
	return writes
}

// fork makes an entry, with everyone below it, a family of its own.
// Port of client/FamilyEntry.java fork.
func (h *socialHub) fork(e *socialFamilyEntry) []statement {
	old := h.families[e.familyID]
	senior := h.familyByChar[e.seniorID]
	fam := h.newFamily(old.world)
	h.setSenior(e, nil) // takes it from the senior's juniors
	fam.setLeader(e)
	h.addSeniorCount(e, -e.totalSeniors, fam)
	e.totalSeniors = 0
	if senior != nil {
		h.addJuniorCount(senior, -e.totalJuniors)
		h.doFullCount(h.familyByChar[old.leaderID])
	}
	e.repsToSenior = 0
	e.repChanged = true
	writes := []statement{familyPrecepts(e.charID, "")}
	h.branch(e, func(x *socialFamilyEntry) {
		delete(old.entries, x.charID)
		fam.entries[x.charID] = x
		if x == e {
			writes = append(writes, familyMove(x.charID, fam.id, 0)...)
		} else {
			writes = append(writes, statement{"UPDATE family_character SET familyid = ? WHERE cid = ?", []any{fam.id, x.charID}},
				characterFamily(x.charID, fam.id))
		}
	})
	h.doFullCount(e)
	return writes
}

// handleSeparateFamily ports net/server/channel/handlers/FamilySeparateHandler.java
// (both Recv_SEPARATE_FAMILY_BY_SENIOR 0x94 and Recv_SEPARATE_FAMILY_BY_JUNIOR 0x95).
func (s *session) handleSeparateFamily(p *packet.Reader) {
	me := s.player
	var juniorID int32
	isSenior := p.Available() > 0 // 0x95 sends no id, as there is only one senior
	if isSenior {
		juniorID = p.ReadInt()
	}

	hub := s.srv.social()
	hub.mu.Lock()
	forkOn := hub.familyByChar[me.Char.ID]
	if forkOn != nil && isSenior {
		if juniorID > 0 && (forkOn.juniors[0] == juniorID || forkOn.juniors[1] == juniorID) {
			forkOn = hub.familyByChar[juniorID]
		} else {
			forkOn = nil
		}
	}
	if forkOn == nil || hub.familyByChar[forkOn.seniorID] == nil {
		hub.mu.Unlock()
		return
	}
	senior := hub.familyByChar[forkOn.seniorID]
	diff := me.Char.Level - senior.level
	diff = max(diff, -diff)
	cost := 2500*diff + diff*diff
	if me.Char.Meso < cost {
		hub.mu.Unlock()
		code := int32(80)
		if isSenior {
			code = 81
		}
		s.send(familyMessagePacket(code, cost))
		return
	}

	repCost := (forkOn.level/20 + 10) * forkOn.level * 2
	notes := []familyNote{hub.gainReputation(senior, -repCost, false, senior.name)}
	if up := hub.familyByChar[senior.seniorID]; up != nil {
		notes = append(notes, hub.gainReputation(up, -(repCost/2), false, up.name))
	}
	left := chat.ServerNotice(chat.NoticePinkText, forkOn.name+" has left the family.")
	for _, id := range hub.seniorsOf(forkOn) {
		notes = append(notes, familyNote{me.world, id, left})
	}
	writes := hub.fork(forkOn)
	info := hub.familyInfoOf(forkOn.charID) // Java shows the one who leaves, to the one who asked
	hub.mu.Unlock()

	s.npcTalk().gainMeso(-cost)
	s.srv.familyWrite(writes...)
	s.srv.sendFamilyNotes(notes)
	s.send(info)
	// Java's updateSeniorFamilyInfo comes after the fork, when there is no senior left.
	s.send(familyMessagePacket(1, 0))
}

// handleUseFamily ports net/server/channel/handlers/FamilyUseHandler.java.
func (s *session) handleUseFamily(p *packet.Reader) error {
	idx := int(p.ReadInt())
	if idx < 0 || idx >= len(familyEntitlements) {
		return nil
	}
	cost := familyEntitlements[idx].cost
	me := s.player

	hub := s.srv.social()
	hub.mu.Lock()
	entry := hub.familyByChar[me.Char.ID]
	if entry == nil || entry.reputation < cost || entry.used[idx] {
		hub.mu.Unlock()
		return nil
	}
	info := hub.familyInfoOf(me.Char.ID)
	familyName := hub.families[entry.familyID].name
	hub.mu.Unlock()
	s.send(info)

	// Family Reunion and Summon Family. Java does nothing for Family Bonding and the rate
	// buffs, and takes nothing for them.
	if idx > entitlementSummon {
		return nil
	}
	victim, victimView := s.familyOnChannel(p.ReadLengthPrefixedString())
	if victim == nil || victim.id == me.Char.ID || victimView == nil {
		return nil
	}
	hub.mu.Lock()
	theirs := hub.familyByChar[victim.id]
	kin := theirs != nil && theirs.familyID == entry.familyID
	hub.mu.Unlock()
	if !kin {
		s.send(familyMessagePacket(67, 0))
		return nil
	}
	to, err := s.srv.maps.Map(victimView.mapID)
	if err != nil {
		return nil
	}
	own, target := mapData(me.Map), mapData(to)
	ownInstance := me.instance != 0 || s.eventInstance() != nil
	if idx == entitlementReunion {
		if !familyMayTravel(own, target, victimView.instance != 0) {
			s.send(familyMessagePacket(75, 0)) // the wrong message, but close enough
			return nil
		}
		if err := s.changeMap(victimView.mapID, func(m *gamemap.Map) *gamemap.Portal { return m.PortalByID(0) }); err != nil {
			return err
		}
		s.useEntitlement(idx)
		return nil
	}
	if !familyMayTravel(target, own, ownInstance) {
		s.send(familyMessagePacket(75, 0))
		return nil
	}
	hub.mu.Lock()
	if _, busy := hub.summonInvites[victim.id]; busy {
		hub.mu.Unlock()
		s.send(familyMessagePacket(74, 0))
		return nil
	}
	hub.summonInvites[victim.id] = socialSummonInvite{
		fromID: me.Char.ID, fromName: me.Char.Name, familyName: familyName,
		mapID: me.Map.ID(), channel: me.channel, instance: me.instance,
	}
	hub.mu.Unlock()
	victim.send(familySummonRequestPacket(familyName, me.Char.Name))
	s.useEntitlement(idx)
	return nil
}

// The entitlements that do something, as FamilyEntitlement.java numbers them.
const (
	entitlementReunion = 0
	entitlementSummon  = 1
)

// familyMayTravel is the test of FamilyUseHandler.java for going from one map to another:
// leaving is the map that is left and arriving where one goes, whose event counts.
func familyMayTravel(leaving, arriving *gamemap.Map, event bool) bool {
	if leaving != nil && leaving.HasFieldLimit(gamemap.FieldLimitCannotMigrate) {
		return false
	}
	if arriving == nil {
		return !event
	}
	return !arriving.HasFieldLimit(gamemap.FieldLimitCannotVIPRock) &&
		(arriving.ForcedReturnMap == gamemap.MapIDNone || isMapleIsland(int32(arriving.ID))) && !event
}

// useEntitlement marks an entitlement as used and takes its reputation.
// Port of FamilyUseHandler.java useEntitlement and FamilyEntry.java useEntitlement.
func (s *session) useEntitlement(idx int) {
	me := s.player
	hub := s.srv.social()
	hub.mu.Lock()
	e := hub.familyByChar[me.Char.ID]
	if e == nil || e.used[idx] {
		hub.mu.Unlock()
		return
	}
	e.used[idx] = true
	note := hub.gainReputation(e, -familyEntitlements[idx].cost, false, e.name)
	info := hub.familyInfoOf(me.Char.ID)
	hub.mu.Unlock()
	s.srv.familyWrite(statement{"INSERT INTO family_entitlement (entitlementid, charid, `timestamp`) VALUES (?, ?, ?)",
		[]any{idx, me.Char.ID, s.srv.now().UnixMilli()}})
	s.send(note.w)
	s.send(info)
}

// handleChangeFamilyMessage ports net/server/channel/handlers/FamilyPreceptsHandler.java.
func (s *session) handleChangeFamilyMessage(p *packet.Reader) {
	msg := p.ReadLengthPrefixedString()
	if len(msg) > 200 {
		return
	}
	me := s.player
	hub := s.srv.social()
	hub.mu.Lock()
	entry := hub.familyByChar[me.Char.ID]
	if entry == nil || hub.families[entry.familyID].leaderID != me.Char.ID {
		hub.mu.Unlock()
		return
	}
	hub.families[entry.familyID].message = msg
	info := hub.familyInfoOf(me.Char.ID)
	hub.mu.Unlock()
	s.srv.familyWrite(familyPrecepts(me.Char.ID, msg))
	s.send(info)
}

// handleFamilySummonResponse ports net/server/channel/handlers/FamilySummonResponseHandler.java.
func (s *session) handleFamilySummonResponse(p *packet.Reader) error {
	_ = p.ReadLengthPrefixedString() // family name
	accept := p.ReadUnsignedByte() != 0
	me := s.player

	hub := s.srv.social()
	hub.mu.Lock()
	inv, ok := hub.summonInvites[me.Char.ID]
	delete(hub.summonInvites, me.Char.ID)
	hub.mu.Unlock()
	if !ok {
		return nil
	}

	inviter, v := s.srv.findOnlineByID(me.world, inv.fromID)
	if inviter == nil {
		return nil
	}
	// not if the inviter has changed maps
	if accept && inviter.channel == inv.channel && me.channel == inv.channel && v.mapID == inv.mapID && v.instance == inv.instance {
		return s.changeMap(inv.mapID, func(m *gamemap.Map) *gamemap.Portal { return m.PortalByID(0) })
	}

	hub.mu.Lock()
	entry := hub.familyByChar[inv.fromID]
	if entry == nil {
		hub.mu.Unlock()
		return nil
	}
	entry.used[entitlementSummon] = false
	note := hub.gainReputation(entry, familyEntitlements[entitlementSummon].cost, false, entry.name)
	info := hub.familyInfoOf(inv.fromID)
	hub.mu.Unlock()
	s.srv.familyWrite(statement{"DELETE FROM family_entitlement WHERE entitlementid = ? AND charid = ?", []any{entitlementSummon, inv.fromID}})
	inviter.send(note.w)
	inviter.send(info)
	inviter.send(chat.ServerNotice(chat.NoticePinkText, me.Char.Name+" has denied the summon request."))
	return nil
}

func (f *socialFamily) memberIDs() []int32 {
	ids := make([]int32, 0, len(f.entries))
	for id := range f.entries {
		ids = append(ids, id)
	}
	return ids
}

// Family packets — ported from tools/PacketCreator.java:6247-6388, 6800-6834.

func familyMessagePacket(typ, mesos int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FAMILY_RESULT)
	w.WriteInt(typ)
	w.WriteInt(mesos)
	return w
}

func familyInfoPacket(fam *socialFamily, e *socialFamilyEntry) *packet.Writer {
	if fam == nil || e == nil {
		return noFamily()
	}
	w := packet.NewOpcodeWriter(opcodes.Send_FAMILY_INFO_RESULT)
	w.WriteInt(e.reputation)
	w.WriteInt(e.totalRep)
	w.WriteInt(e.todayRep)
	w.WriteShort(e.juniorCount())
	w.WriteShort(familyMaxJuniors)
	w.WriteShort(0)
	w.WriteInt(fam.leaderID)
	w.WriteMapleString(fam.name)
	w.WriteMapleString(fam.message)
	w.WriteInt(int32(len(familyEntitlements)))
	for i := range familyEntitlements {
		w.WriteInt(int32(i))
		if e.used[i] {
			w.WriteInt(1)
		} else {
			w.WriteInt(0)
		}
	}
	return w
}

// pedigree is the family chart of a character, or nil if it has no family.
// Port of tools/PacketCreator.java showPedigree and addPedigreeEntry.
func (srv *Server) pedigree(charID int32) *packet.Writer {
	type line struct {
		socialFamilyEntry
		senior int32
	}
	hub := srv.social()
	hub.mu.Lock()
	e := hub.familyByChar[charID]
	if e == nil {
		hub.mu.Unlock()
		return nil
	}
	fam := hub.families[e.familyID]
	var list []line // copies, to look for who is online without the hub locked
	add := func(x *socialFamilyEntry) {
		if x != nil {
			l := line{socialFamilyEntry: *x}
			if up := hub.familyByChar[x.seniorID]; up != nil {
				l.senior = up.charID
			}
			list = append(list, l)
		}
	}
	add(hub.familyByChar[fam.leaderID])
	senior := hub.familyByChar[e.seniorID]
	if senior != nil {
		add(hub.familyByChar[senior.seniorID])
		add(senior)
	}
	add(e)
	if senior != nil && senior.juniorCount() == 2 { // after the own entry
		for _, id := range senior.juniors {
			if id != e.charID {
				add(hub.familyByChar[id])
			}
		}
	}
	if len(list) == 2 && senior == nil && e.juniorCount() == 0 { // the client wants three
		add(e)
	}
	var superJuniors []socialFamilyEntry
	for _, id := range e.juniors {
		if j := hub.familyByChar[id]; j != nil {
			add(j)
			for _, sid := range j.juniors {
				if sj := hub.familyByChar[sid]; sj != nil {
					add(sj)
					superJuniors = append(superJuniors, *sj)
				}
			}
		}
	}
	world, members := fam.world, len(fam.entries)
	seniors, juniors := e.totalSeniors, e.juniorCount()
	hub.mu.Unlock()

	w := packet.NewOpcodeWriter(opcodes.Send_FAMILY_CHART_RESULT)
	w.WriteInt(charID)
	w.WriteInt(int32(len(list)))
	for _, item := range list {
		om, v := srv.findOnlineByID(world, item.charID)
		w.WriteInt(item.charID)
		w.WriteInt(item.senior)
		w.WriteShort(int(item.job))
		w.WriteByteInt(int(item.level))
		w.WriteBool(om != nil)
		w.WriteInt(item.reputation)
		w.WriteInt(item.totalRep)
		w.WriteInt(item.repsToSenior)
		w.WriteInt(item.todayRep)
		if om == nil {
			w.WriteInt(0)
			w.WriteInt(0)
		} else {
			if v.inCashShop {
				w.WriteInt(-1)
			} else {
				w.WriteInt(int32(om.channel - 1))
			}
			w.WriteInt(int32(time.Since(om.since).Minutes())) // time online
		}
		w.WriteMapleString(item.name)
	}
	w.WriteInt(int32(2 + len(superJuniors)))
	w.WriteInt(-1)
	w.WriteInt(int32(members))
	w.WriteInt(0)
	w.WriteInt(seniors)
	for _, sj := range superJuniors {
		w.WriteInt(sj.charID)
		w.WriteInt(sj.totalJuniors)
	}
	w.WriteInt(0) // entitlements used
	if juniors >= familyMaxJuniors {
		w.WriteShort(0) // disables the add button
	} else {
		w.WriteShort(familyMaxJuniors)
	}
	return w
}

func familyInvitePacket(playerID int32, inviterName string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FAMILY_JOIN_REQUEST)
	w.WriteInt(playerID)
	w.WriteMapleString(inviterName)
	return w
}

func familyJoinResponsePacket(accepted bool, addedName string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FAMILY_JOIN_REQUEST_RESULT)
	w.WriteBool(accepted)
	w.WriteMapleString(addedName)
	return w
}

func familySeniorMessagePacket(seniorName string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FAMILY_JOIN_ACCEPTED)
	w.WriteMapleString(seniorName)
	w.WriteInt(0)
	return w
}

func familySummonRequestPacket(familyName, fromName string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FAMILY_SUMMON_REQUEST)
	w.WriteMapleString(fromName)
	w.WriteMapleString(familyName)
	return w
}

// Port of tools/PacketCreator.java sendGainRep.
func familyRepGainPacket(gain int32, from string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FAMILY_REP_GAIN)
	w.WriteInt(gain)
	w.WriteMapleString(from)
	return w
}

// Port of tools/PacketCreator.java levelUpMessage for a family.
func familyLevelUpPacket(level int32, name string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_NOTIFY_LEVELUP)
	w.WriteByteInt(1)
	w.WriteInt(level)
	w.WriteMapleString(name)
	return w
}
