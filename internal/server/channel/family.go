package channel

import (
	"context"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// ============================================================================
// 6. FAMILY (Recv 0x91..0x99: Open/Pedigree/Add/Accept/Separate/Use/Message/Summon)
// ============================================================================

type socialFamilyEntry struct {
	familyID     int32
	charID       int32
	name         string
	job          int16
	level        int32
	seniorID     int32
	juniors      [familyMaxJuniors]int32
	reputation   int32
	totalRep     int32
	todayRep     int32
	repsToSenior int32
	used         [11]bool
}

func (e *socialFamilyEntry) juniorCount() int {
	n := 0
	for _, id := range e.juniors {
		if id > 0 {
			n++
		}
	}
	return n
}

func (e *socialFamilyEntry) addJunior(id int32) bool {
	for i := range e.juniors {
		if e.juniors[i] == 0 {
			e.juniors[i] = id
			return true
		}
	}
	return false
}

func (e *socialFamilyEntry) removeJunior(id int32) bool {
	for i := range e.juniors {
		if e.juniors[i] == id {
			e.juniors[i] = 0
			return true
		}
	}
	return false
}

type socialFamily struct {
	id       int32
	world    int
	name     string
	message  string
	leaderID int32
	entries  map[int32]*socialFamilyEntry
}

func (f *socialFamily) totalSeniors(e *socialFamilyEntry) int32 {
	var n int32
	cur := e
	for cur != nil && cur.seniorID > 0 && n < familyMaxGen {
		n++
		cur = f.entries[cur.seniorID]
	}
	return n
}

func (f *socialFamily) totalJuniors(e *socialFamilyEntry) int32 {
	if e == nil {
		return 0
	}
	var n int32
	for _, jid := range e.juniors {
		if jid > 0 {
			n++
			if je := f.entries[jid]; je != nil {
				n += f.totalJuniors(je)
			}
		}
	}
	return n
}

func (f *socialFamily) memberIDs() []int32 {
	ids := make([]int32, 0, len(f.entries))
	for id := range f.entries {
		ids = append(ids, id)
	}
	return ids
}

func (f *socialFamily) clone() *socialFamily {
	cp := &socialFamily{
		id:       f.id,
		world:    f.world,
		name:     f.name,
		message:  f.message,
		leaderID: f.leaderID,
		entries:  make(map[int32]*socialFamilyEntry, len(f.entries)),
	}
	for id, e := range f.entries {
		ec := *e
		cp.entries[id] = &ec
	}
	return cp
}

// handleOpenFamily ports net/server/channel/handlers/OpenFamilyHandler.java.
func (s *session) handleOpenFamily() {
	me := s.player
	hub := s.srv.social()
	hub.mu.Lock()
	e := hub.familyByChar[me.Char.ID]
	var fsnap *socialFamily
	var esnap *socialFamilyEntry
	if e != nil {
		if f := hub.families[e.familyID]; f != nil {
			fsnap = f.clone()
			esnap = fsnap.entries[e.charID]
		}
	}
	hub.mu.Unlock()
	s.send(familyInfoPacket(fsnap, esnap))
}

// handleOpenFamilyPedigree ports net/server/channel/handlers/OpenFamilyPedigreeHandler.java.
func (s *session) handleOpenFamilyPedigree(p *packet.Reader) {
	targetName := p.ReadLengthPrefixedString()
	me := s.player
	target, _ := s.srv.findOnlineByName(me.world, targetName)
	if target == nil {
		return
	}
	hub := s.srv.social()
	hub.mu.Lock()
	e := hub.familyByChar[target.id]
	var fsnap *socialFamily
	var esnap *socialFamilyEntry
	if e != nil {
		if f := hub.families[e.familyID]; f != nil {
			fsnap = f.clone()
			esnap = fsnap.entries[e.charID]
		}
	}
	hub.mu.Unlock()
	if fsnap == nil || esnap == nil {
		return
	}
	s.send(s.srv.showPedigreePacket(fsnap, esnap))
}

// handleAddFamily ports net/server/channel/handlers/FamilyAddHandler.java.
func (s *session) handleAddFamily(ctx context.Context, p *packet.Reader) {
	targetName := p.ReadLengthPrefixedString()
	me := s.player
	target, targetView := s.srv.findOnlineByName(me.world, targetName)
	if target == nil {
		s.send(familyMessagePacket(65, 0))
		return
	}
	if target.id == me.Char.ID {
		s.send(chat.EnableActions())
		return
	}
	if targetView == nil || targetView.mapID != me.Map.ID() || (targetView.hidden && me.Char.GMLevel < target.gmLevel.Load()) {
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
	diff := targetLevel - me.Char.Level
	if diff < 0 {
		diff = -diff
	}
	if diff > 20 {
		s.send(familyMessagePacket(72, 0))
		return
	}

	hub := s.srv.social()
	hub.mu.Lock()
	myEntry := hub.familyByChar[me.Char.ID]
	targetEntry := hub.familyByChar[target.id]
	if myEntry != nil && targetEntry != nil && myEntry.familyID == targetEntry.familyID {
		hub.mu.Unlock()
		s.send(chat.EnableActions())
		return
	}
	if _, busy := hub.familyInvites[target.id]; busy {
		hub.mu.Unlock()
		s.send(familyMessagePacket(73, 0))
		return
	}
	hub.familyInvites[target.id] = socialInvite{
		fromID:   me.Char.ID,
		fromName: me.Char.Name,
	}
	hub.mu.Unlock()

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
	if !accept {
		hub.mu.Unlock()
		inviter.send(familyJoinResponsePacket(false, me.Char.Name))
		s.send(familyMessagePacket(0, 0))
		return
	}
	hub.mu.Unlock()

	type inviterSnapshot struct {
		name  string
		job   int16
		level int32
	}
	isnap, err := ask(ctx, inviter.session, func(ip *Player) inviterSnapshot {
		return inviterSnapshot{name: ip.Char.Name, job: int16(ip.Char.Job), level: ip.Char.Level}
	})
	if err != nil {
		s.send(familyMessagePacket(0, 0))
		return
	}

	hub.mu.Lock()
	// AcceptFamilyHandler.java: one with a family joins with it, and only as its leader.
	var absorbed *socialFamily
	if mine := hub.familyByChar[me.Char.ID]; mine != nil {
		if absorbed = hub.families[mine.familyID]; absorbed == nil || absorbed.leaderID != me.Char.ID {
			hub.mu.Unlock()
			s.send(familyMessagePacket(0, 0))
			return
		}
	}
	invEntry := hub.familyByChar[inviterID]
	var fam *socialFamily
	if invEntry == nil {
		hub.nextFamilyID++
		fam = &socialFamily{
			id:       hub.nextFamilyID,
			world:    me.world,
			name:     isnap.name,
			leaderID: inviterID,
			entries:  make(map[int32]*socialFamilyEntry),
		}
		invEntry = &socialFamilyEntry{
			familyID: fam.id,
			charID:   inviterID,
			name:     isnap.name,
			job:      isnap.job,
			level:    isnap.level,
		}
		fam.entries[inviterID] = invEntry
		hub.families[fam.id] = fam
		hub.familyByChar[inviterID] = invEntry
	} else {
		fam = hub.families[invEntry.familyID]
	}
	if fam == nil || !invEntry.addJunior(me.Char.ID) {
		hub.mu.Unlock()
		inviter.send(familyMessagePacket(1, 0))
		s.send(familyMessagePacket(0, 0))
		return
	}
	juniorEntry := &socialFamilyEntry{
		familyID: fam.id,
		charID:   me.Char.ID,
		name:     me.Char.Name,
		job:      int16(me.Char.Job),
		level:    me.Char.Level,
		seniorID: inviterID,
	}
	changed := []int32{inviterID, me.Char.ID}
	if absorbed != nil { // FamilyEntry.java join: the whole family comes over
		kept := absorbed.entries[me.Char.ID]
		kept.seniorID, kept.repsToSenior = inviterID, 0
		juniorEntry = kept
		for id, e := range absorbed.entries {
			e.familyID = fam.id
			fam.entries[id] = e
			if id != me.Char.ID {
				changed = append(changed, id)
			}
		}
		delete(hub.families, absorbed.id)
	}
	fam.entries[me.Char.ID] = juniorEntry
	hub.familyByChar[me.Char.ID] = juniorEntry
	fsnap := fam.clone()
	memberIDs := fam.memberIDs()
	hub.mu.Unlock()

	s.srv.broadcastToIDs(me.world, memberIDs, me.Char.ID, familyJoinResponsePacket(true, me.Char.Name))
	s.send(familySeniorMessagePacket(isnap.name))
	s.send(familyInfoPacket(fsnap, fsnap.entries[me.Char.ID]))
	inviter.send(familyInfoPacket(fsnap, fsnap.entries[inviterID]))
	s.send(familyMessagePacket(0, 0))

	me.Char.FamilyID = fsnap.id
	s.srv.saveFamily(changed...)
}

// handleSeparateFamily ports net/server/channel/handlers/FamilySeparateHandler.java
// (both Recv_SEPARATE_FAMILY_BY_SENIOR 0x94 and Recv_SEPARATE_FAMILY_BY_JUNIOR 0x95).
func (s *session) handleSeparateFamily(p *packet.Reader) {
	me := s.player
	var juniorID int32
	isSenior := p.Available() >= 4
	if isSenior {
		juniorID = p.ReadInt()
	}

	hub := s.srv.social()
	hub.mu.Lock()
	myEntry := hub.familyByChar[me.Char.ID]
	if myEntry == nil {
		hub.mu.Unlock()
		return
	}
	fam := hub.families[myEntry.familyID]
	if fam == nil {
		hub.mu.Unlock()
		return
	}
	var forkOn *socialFamilyEntry
	if isSenior {
		if !slices.Contains(myEntry.juniors[:], juniorID) {
			hub.mu.Unlock()
			return
		}
		forkOn = fam.entries[juniorID]
	} else {
		forkOn = myEntry
	}
	if forkOn == nil || forkOn.seniorID == 0 {
		hub.mu.Unlock()
		return
	}
	senior := fam.entries[forkOn.seniorID]
	if senior == nil {
		hub.mu.Unlock()
		return
	}
	levelDiff := me.Char.Level - senior.level
	if levelDiff < 0 {
		levelDiff = -levelDiff
	}
	cost := 2500*levelDiff + levelDiff*levelDiff
	if me.Char.Meso < cost {
		hub.mu.Unlock()
		code := int32(80)
		if isSenior {
			code = 81
		}
		s.send(familyMessagePacket(code, cost))
		return
	}

	repCost := ((forkOn.level / 20) + 10) * forkOn.level * 2
	senior.reputation = max(0, senior.reputation-repCost)
	if senior.seniorID > 0 {
		if grand := fam.entries[senior.seniorID]; grand != nil {
			grand.reputation = max(0, grand.reputation-repCost/2)
		}
	}
	senior.removeJunior(forkOn.charID)
	changed := forkFamilyLocked(hub, fam, forkOn)
	changed = append(changed, senior.charID)
	if senior.seniorID > 0 {
		changed = append(changed, senior.seniorID)
	}

	oldSnap := fam.clone()
	seniorID := senior.charID
	forkName := forkOn.name
	forkCharID := forkOn.charID
	var forkPkt *packet.Writer
	if e := hub.familyByChar[forkCharID]; e != nil {
		forkPkt = familyInfoPacket(hub.families[e.familyID], e)
	}
	hub.mu.Unlock()
	s.srv.saveFamily(changed...)

	if cost > 0 {
		me.Char.Meso -= cost
		s.send(statChanged(me, true, statValue{character.StatMeso, me.Char.Meso}))
	}
	if sm, _ := s.srv.findOnlineByID(me.world, seniorID); sm != nil {
		sm.send(chat.ServerNotice(chat.NoticePinkText, forkName+" has left the family."))
		sm.send(familyInfoPacket(oldSnap, oldSnap.entries[seniorID]))
	}
	if fm, _ := s.srv.findOnlineByID(me.world, forkCharID); fm != nil {
		if forkPkt == nil {
			forkPkt = noFamily()
		}
		fm.send(forkPkt)
	}
	s.send(familyMessagePacket(1, 0))
}

// forkFamilyLocked takes a member out of its family. One with juniors leads them as a
// family of their own; one without is left in none. It returns whose places changed.
// hub.mu must be held. Port of client/FamilyEntry.java fork.
func forkFamilyLocked(hub *socialHub, old *socialFamily, leaving *socialFamilyEntry) []int32 {
	branch := []*socialFamilyEntry{leaving}
	for i := 0; i < len(branch); i++ {
		for _, id := range branch[i].juniors {
			if e := old.entries[id]; id > 0 && e != nil {
				branch = append(branch, e)
			}
		}
	}
	var fork *socialFamily
	if len(branch) > 1 {
		hub.nextFamilyID++
		fork = &socialFamily{id: hub.nextFamilyID, world: old.world, name: leaving.name,
			leaderID: leaving.charID, entries: make(map[int32]*socialFamilyEntry)}
		hub.families[fork.id] = fork
		leaving.seniorID, leaving.repsToSenior = 0, 0
	}
	changed := make([]int32, 0, len(branch))
	for _, e := range branch {
		changed = append(changed, e.charID)
		delete(old.entries, e.charID)
		if fork == nil {
			delete(hub.familyByChar, e.charID)
			continue
		}
		e.familyID = fork.id
		fork.entries[e.charID] = e
	}
	return changed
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
	fam := hub.families[entry.familyID]
	if fam == nil {
		hub.mu.Unlock()
		return nil
	}
	fsnap := fam.clone()
	esnap := fsnap.entries[me.Char.ID]
	hub.mu.Unlock()

	s.send(familyInfoPacket(fsnap, esnap))

	switch idx {
	case 0, 1: // 0: Family Reunion (warp to member), 1: Summon Family (summon member)
		victimName := p.ReadLengthPrefixedString()
		victim, victimView := s.srv.findOnlineByName(me.world, victimName)
		if victim == nil || victim.id == me.Char.ID || victimView == nil {
			return nil
		}
		hub.mu.Lock()
		vEntry := hub.familyByChar[victim.id]
		if vEntry == nil || vEntry.familyID != entry.familyID {
			hub.mu.Unlock()
			s.send(familyMessagePacket(67, 0))
			return nil
		}
		if idx == 1 {
			if _, busy := hub.summonInvites[victim.id]; busy {
				hub.mu.Unlock()
				s.send(familyMessagePacket(74, 0))
				return nil
			}
			hub.summonInvites[victim.id] = socialSummonInvite{
				fromID:     me.Char.ID,
				fromName:   me.Char.Name,
				familyName: fam.name,
				mapID:      me.Map.ID(),
			}
		}
		entry.used[idx] = true
		entry.reputation -= cost
		afterSnap := fam.clone()
		hub.mu.Unlock()
		s.srv.saveFamily(me.Char.ID)

		if idx == 0 {
			if err := s.changeMap(victimView.mapID, func(m *gamemap.Map) *gamemap.Portal { return m.PortalByID(0) }); err != nil {
				s.send(familyMessagePacket(75, 0))
				return err
			}
		} else {
			victim.send(familySummonRequestPacket(afterSnap.name, me.Char.Name))
		}
		s.send(familyInfoPacket(afterSnap, afterSnap.entries[me.Char.ID]))

	default:
		// Rate entitlements (2..10): deduct rep and mark used; rate buff effect stub.
		hub.mu.Lock()
		entry.used[idx] = true
		entry.reputation -= cost
		afterSnap := fam.clone()
		hub.mu.Unlock()
		s.srv.saveFamily(me.Char.ID)
		s.send(familyInfoPacket(afterSnap, afterSnap.entries[me.Char.ID]))
	}
	return nil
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
	if entry == nil {
		hub.mu.Unlock()
		return
	}
	fam := hub.families[entry.familyID]
	if fam == nil || fam.leaderID != me.Char.ID {
		hub.mu.Unlock()
		return
	}
	fam.message = msg
	fsnap := fam.clone()
	hub.mu.Unlock()
	s.srv.saveFamily(me.Char.ID)

	s.send(familyInfoPacket(fsnap, fsnap.entries[me.Char.ID]))
}

// handleFamilySummonResponse ports net/server/channel/handlers/FamilySummonResponseHandler.java.
func (s *session) handleFamilySummonResponse(p *packet.Reader) error {
	_ = p.ReadLengthPrefixedString() // family name
	accept := p.ReadUnsignedByte() != 0
	me := s.player

	hub := s.srv.social()
	hub.mu.Lock()
	inv, ok := hub.summonInvites[me.Char.ID]
	if !ok {
		hub.mu.Unlock()
		return nil
	}
	delete(hub.summonInvites, me.Char.ID)
	hub.mu.Unlock()

	inviter, inviterView := s.srv.findOnlineByID(me.world, inv.fromID)
	if accept && inviter != nil && inviterView != nil && inviterView.mapID == inv.mapID {
		return s.changeMap(inv.mapID, func(m *gamemap.Map) *gamemap.Portal { return m.PortalByID(0) })
	}

	// Declined or inviter moved maps: refund summon entitlement and rep cost.
	hub.mu.Lock()
	var afterSnap *socialFamily
	if ie := hub.familyByChar[inv.fromID]; ie != nil {
		ie.used[1] = false
		ie.reputation += familyEntitlements[1].cost
		if fam := hub.families[ie.familyID]; fam != nil {
			afterSnap = fam.clone()
		}
	}
	hub.mu.Unlock()
	s.srv.saveFamily(inv.fromID)

	if inviter != nil && afterSnap != nil {
		inviter.send(familyInfoPacket(afterSnap, afterSnap.entries[inv.fromID]))
		inviter.send(chat.ServerNotice(chat.NoticePinkText, me.Char.Name+" has denied the summon request."))
	}
	return nil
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

func (srv *Server) showPedigreePacket(fam *socialFamily, e *socialFamilyEntry) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FAMILY_CHART_RESULT)
	w.WriteInt(e.charID)

	var list []*socialFamilyEntry
	add := func(x *socialFamilyEntry) {
		if x != nil {
			list = append(list, x)
		}
	}
	add(fam.entries[fam.leaderID])
	if senior := fam.entries[e.seniorID]; senior != nil {
		if grand := fam.entries[senior.seniorID]; grand != nil {
			add(grand)
		}
		add(senior)
	}
	add(e)
	if senior := fam.entries[e.seniorID]; senior != nil && senior.juniorCount() == 2 {
		for _, jid := range senior.juniors {
			if jid > 0 && jid != e.charID {
				add(fam.entries[jid])
			}
		}
	}
	if len(list) == 2 {
		add(e)
	}
	var superJuniors []*socialFamilyEntry
	for _, jid := range e.juniors {
		if j := fam.entries[jid]; j != nil {
			add(j)
			for _, sjid := range j.juniors {
				if sj := fam.entries[sjid]; sj != nil {
					add(sj)
					superJuniors = append(superJuniors, sj)
				}
			}
		}
	}

	w.WriteInt(int32(len(list)))
	for _, item := range list {
		om, _ := srv.findOnlineByID(fam.world, item.charID)
		online := om != nil
		w.WriteInt(item.charID)
		w.WriteInt(item.seniorID)
		w.WriteShort(int(item.job))
		w.WriteByteInt(int(item.level))
		w.WriteBool(online)
		w.WriteInt(item.reputation)
		w.WriteInt(item.totalRep)
		w.WriteInt(item.repsToSenior)
		w.WriteInt(item.todayRep)
		if online {
			w.WriteInt(int32(om.channel - 1))
		} else {
			w.WriteInt(0)
		}
		w.WriteInt(0) // time online in minutes
		w.WriteMapleString(item.name)
	}
	w.WriteInt(int32(2 + len(superJuniors)))
	w.WriteInt(-1)
	w.WriteInt(int32(len(fam.entries)))
	w.WriteInt(0)
	w.WriteInt(fam.totalSeniors(e))
	for _, sj := range superJuniors {
		w.WriteInt(sj.charID)
		w.WriteInt(fam.totalJuniors(sj))
	}
	w.WriteInt(0)
	if e.juniorCount() >= familyMaxJuniors {
		w.WriteShort(0)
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
