package channel

import (
	"maps"
	"slices"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// ============================================================================
// 1. PARTY (Recv_PARTY_OPERATION 0x7C, Recv_DENY_PARTY_REQUEST 0x7D)
// ============================================================================

type partyOp uint8

const (
	partyOpDisband partyOp = iota
	partyOpExpel
	partyOpLeave
	partyOpJoin
	partyOpSilentUpdate
	partyOpChangeLeader
)

type partyMember struct {
	id      int32
	name    string
	job     int32
	level   int32
	channel int
	mapID   int32
	online  bool
}

type socialParty struct {
	id       int32
	world    int
	leaderID int32
	members  []*partyMember
	doors    map[int32]partyDoorInfo // by owner, see groups_doors.go
}

func (p *socialParty) memberByID(id int32) *partyMember {
	for _, m := range p.members {
		if m.id == id {
			return m
		}
	}
	return nil
}

func (p *socialParty) memberIDs() []int32 {
	ids := make([]int32, len(p.members))
	for i, m := range p.members {
		ids[i] = m.id
	}
	return ids
}

func (p *socialParty) clone() *socialParty {
	cp := &socialParty{
		id:       p.id,
		world:    p.world,
		leaderID: p.leaderID,
		members:  make([]*partyMember, len(p.members)),
		doors:    maps.Clone(p.doors),
	}
	for i, m := range p.members {
		mc := *m
		cp.members[i] = &mc
	}
	return cp
}

func partyMemberFromPlayer(p *Player) *partyMember {
	return &partyMember{
		id:      p.Char.ID,
		name:    p.Char.Name,
		job:     int32(p.Char.Job),
		level:   p.Char.Level,
		channel: p.channel,
		mapID:   p.Map.ID(),
		online:  true,
	}
}

// handlePartyOperation ports net/server/channel/handlers/PartyOperationHandler.java.
func (s *session) handlePartyOperation(p *packet.Reader) error {
	op := p.ReadUnsignedByte()
	me := s.player
	hub := s.srv.social()

	switch op {
	case 1: // create
		s.createParty(hub, false)

	case 2: // leave / disband
		s.partyLeave(hub)

	case 3: // join
		partyID := p.ReadInt()
		hub.mu.Lock()
		inv, hasInv := hub.partyInvites[me.Char.ID]
		if !hasInv || inv.groupID != partyID {
			hub.mu.Unlock()
			s.send(chat.ServerNotice(chat.NoticePinkText, "You couldn't join the party due to an expired invitation request."))
			return nil
		}
		delete(hub.partyInvites, me.Char.ID)
		hub.mu.Unlock()
		s.joinParty(hub, partyID, false)

	case 4: // invite
		name := p.ReadLengthPrefixedString()
		target, v := s.srv.findOnlineByName(me.world, name)
		if target == nil {
			s.send(partyStatusMessage(19, ""))
			return nil
		}
		// those under level 10 party only with each other, and only if the server lets them
		if starters := s.srv.cfg.game().PartyForStarters; v.level < 10 && (!starters || me.Char.Level >= 10) ||
			starters && v.level >= 10 && me.Char.Level < 10 {
			s.tell(chat.NoticePinkText, "The player you have invited does not meet the requirements.")
			return nil
		}
		hub.mu.Lock()
		if hub.partyByChar[target.id] > 0 {
			hub.mu.Unlock()
			s.send(partyStatusMessage(16, ""))
			return nil
		}
		pid := hub.partyByChar[me.Char.ID]
		party := hub.parties[pid]
		created := false
		if party == nil {
			if status := s.partyRefusal(); status != nil {
				hub.mu.Unlock()
				s.send(status)
				return nil
			}
			hub.nextPartyID++
			party = &socialParty{
				id:       hub.nextPartyID,
				world:    me.world,
				leaderID: me.Char.ID,
				members:  []*partyMember{partyMemberFromPlayer(me)},
			}
			hub.parties[party.id] = party
			hub.partyByChar[me.Char.ID] = party.id
			created = true
		}
		if len(party.members) >= partyMaxMembers {
			hub.mu.Unlock()
			s.send(partyStatusMessage(17, ""))
			return nil
		}
		if _, busy := hub.partyInvites[target.id]; busy {
			hub.mu.Unlock()
			s.send(partyStatusMessage(22, target.name))
			return nil
		}
		hub.partyInvites[target.id] = socialInvite{
			groupID:  party.id,
			fromID:   me.Char.ID,
			fromName: me.Char.Name,
		}
		partyID := party.id
		hub.mu.Unlock()

		if created {
			me.Char.PartyID = partyID
			s.send(partyCreatedPacket(partyID))
			s.srv.partyDoorsChanged(me.world, []int32{me.Char.ID}, 0, false)
		}
		target.send(partyInvitePacket(partyID, me.Char.Name))

	case 5: // expel
		cid := p.ReadInt()
		hub.mu.Lock()
		pid := hub.partyByChar[me.Char.ID]
		party := hub.parties[pid]
		if party == nil || party.leaderID != me.Char.ID || cid == me.Char.ID {
			hub.mu.Unlock()
			return nil
		}
		victim := party.memberByID(cid)
		if victim == nil {
			hub.mu.Unlock()
			return nil
		}
		victimCopy := *victim
		party.members = slices.DeleteFunc(party.members, func(pm *partyMember) bool { return pm.id == cid })
		delete(hub.partyByChar, cid)
		remainingIDs := party.memberIDs()
		snap := party.clone()
		hub.mu.Unlock()

		if vm, _ := s.srv.findOnlineByID(me.world, cid); vm != nil {
			vm.session.post(func(pl *Player) {
				pl.session.eventPartyLeft(false)
				pl.Char.PartyID = -1
			})
			vm.send(updatePartyPacket(vm.channel, snap, partyOpExpel, victimCopy))
		}
		for _, m := range s.srv.onlineMembersByIDs(me.world, remainingIDs) {
			m.send(updatePartyPacket(m.channel, snap, partyOpExpel, victimCopy))
		}
		s.srv.partyDoorsChanged(me.world, remainingIDs, cid, false)

	case 6: // change leader
		s.partyPassLeader(hub, p.ReadInt())
	}
	return nil
}

// partyLeave has the player leave its party, or disband the one it leads.
func (s *session) partyLeave(hub *socialHub) {
	me := s.player
	hub.mu.Lock()
	pid := hub.partyByChar[me.Char.ID]
	party := hub.parties[pid]
	if party == nil {
		hub.mu.Unlock()
		return
	}
	target := party.memberByID(me.Char.ID)
	if target == nil {
		hub.mu.Unlock()
		return
	}
	targetCopy := *target
	if party.leaderID == me.Char.ID {
		ids := party.memberIDs()
		for _, id := range ids {
			delete(hub.partyByChar, id)
		}
		delete(hub.parties, pid)
		snap := party.clone()
		hub.mu.Unlock()

		s.eventPartyLeft(true)
		me.Char.PartyID = -1
		for _, m := range s.srv.onlineMembersByIDs(me.world, ids) {
			if m.id != me.Char.ID {
				m.session.post(func(pl *Player) { pl.Char.PartyID = -1 })
			}
			m.send(updatePartyPacket(m.channel, snap, partyOpDisband, targetCopy))
		}
		others := slices.DeleteFunc(ids, func(id int32) bool { return id == me.Char.ID })
		s.srv.partyDoorsChanged(me.world, others, me.Char.ID, true)
		hub.mu.Lock()
		founding := hub.guildMatches[me.Char.ID]
		hub.mu.Unlock()
		if founding != nil && founding.leader == me.Char.ID {
			s.srv.dismissGuildCreation(me.Char.ID)
		}
	} else {
		party.members = slices.DeleteFunc(party.members, func(pm *partyMember) bool { return pm.id == me.Char.ID })
		delete(hub.partyByChar, me.Char.ID)
		remainingIDs := party.memberIDs()
		snap := party.clone()
		hub.mu.Unlock()

		s.eventPartyLeft(false)
		me.Char.PartyID = -1
		s.send(updatePartyPacket(me.channel, snap, partyOpLeave, targetCopy))
		for _, m := range s.srv.onlineMembersByIDs(me.world, remainingIDs) {
			m.send(updatePartyPacket(m.channel, snap, partyOpLeave, targetCopy))
		}
		s.srv.partyDoorsChanged(me.world, remainingIDs, me.Char.ID, false)
	}
}

// partyPassLeader makes another member the leader of the player's party.
func (s *session) partyPassLeader(hub *socialHub, newLeaderID int32) {
	me := s.player
	hub.mu.Lock()
	pid := hub.partyByChar[me.Char.ID]
	party := hub.parties[pid]
	if party == nil || party.leaderID != me.Char.ID {
		hub.mu.Unlock()
		return
	}
	nl := party.memberByID(newLeaderID)
	if nl == nil {
		hub.mu.Unlock()
		return
	}
	party.leaderID = newLeaderID
	nlCopy := *nl
	ids := party.memberIDs()
	snap := party.clone()
	hub.mu.Unlock()

	for _, m := range s.srv.onlineMembersByIDs(me.world, ids) {
		m.send(updatePartyPacket(m.channel, snap, partyOpChangeLeader, nlCopy))
	}
	s.leaderPassedOn(nlCopy)
}

// leaveOwnParty leaves the player's party, and hands it on first if it leads it, so that it
// stays. It reports whether the player was in one.
// Port of client/Character.java leaveParty and Party.java assignNewLeader.
func (s *session) leaveOwnParty() bool {
	me, hub := s.player, s.srv.social()
	hub.mu.Lock()
	party := hub.parties[hub.partyByChar[me.Char.ID]]
	if party == nil {
		hub.mu.Unlock()
		return false
	}
	var next *partyMember
	if party.leaderID == me.Char.ID {
		for _, m := range party.members {
			if m.id != me.Char.ID && (next == nil || next.level < m.level) {
				next = m
			}
		}
	}
	nextID := int32(0)
	if next != nil {
		nextID = next.id
	}
	hub.mu.Unlock()
	if nextID != 0 {
		s.partyPassLeader(hub, nextID)
	}
	s.partyLeave(hub)
	return true
}

// partyRefusal is why the player may not found a party, or nil.
// Port of the refusals of net/server/world/Party.java createParty.
func (s *session) partyRefusal() *packet.Writer {
	if s.player.Char.Level < 10 && !s.srv.cfg.game().PartyForStarters {
		return partyStatusMessage(10, "")
	}
	if s.npc != nil && s.npc.arena != nil {
		return chat.ServerNotice(5, "You cannot request a party creation while participating the Ariant Battle Arena.")
	}
	return nil
}

// createParty is net/server/world/Party.java createParty. silent keeps quiet about being
// in a party already.
func (s *session) createParty(hub *socialHub, silent bool) bool {
	me := s.player
	hub.mu.Lock()
	in := hub.partyByChar[me.Char.ID] > 0
	hub.mu.Unlock()
	if in {
		if !silent {
			s.send(partyStatusMessage(16, ""))
		}
		return false
	}
	if status := s.partyRefusal(); status != nil {
		s.send(status)
		return false
	}
	hub.mu.Lock()
	hub.nextPartyID++
	party := &socialParty{
		id:       hub.nextPartyID,
		world:    me.world,
		leaderID: me.Char.ID,
		members:  []*partyMember{partyMemberFromPlayer(me)},
	}
	hub.parties[party.id] = party
	hub.partyByChar[me.Char.ID] = party.id
	pid := party.id
	hub.mu.Unlock()

	me.Char.PartyID = pid
	s.send(partyCreatedPacket(pid))
	s.srv.partyDoorsChanged(me.world, []int32{me.Char.ID}, 0, false)
	return true
}

// joinParty is net/server/world/Party.java joinParty.
func (s *session) joinParty(hub *socialHub, partyID int32, silent bool) bool {
	me := s.player
	hub.mu.Lock()
	refuse := func(w *packet.Writer) bool {
		hub.mu.Unlock()
		if w != nil {
			s.send(w)
		}
		return false
	}
	if hub.partyByChar[me.Char.ID] > 0 {
		if silent {
			return refuse(nil)
		}
		return refuse(partyStatusMessage(16, ""))
	}
	party := hub.parties[partyID]
	if party == nil {
		return refuse(partyStatusMessage(19, ""))
	}
	if len(party.members) >= partyMaxMembers {
		if silent {
			return refuse(nil)
		}
		return refuse(partyStatusMessage(17, ""))
	}
	pm := partyMemberFromPlayer(me)
	party.members = append(party.members, pm)
	hub.partyByChar[me.Char.ID] = party.id
	ids := party.memberIDs()
	snap := party.clone()
	hub.mu.Unlock()

	me.Char.PartyID = party.id
	for _, m := range s.srv.onlineMembersByIDs(me.world, ids) {
		m.send(updatePartyPacket(m.channel, snap, partyOpJoin, *pm))
	}
	s.exchangePartyHP()
	s.srv.partyDoorsChanged(me.world, ids, 0, false)
	return true
}

// handleDenyPartyRequest ports net/server/channel/handlers/DenyPartyRequestHandler.java.
func (s *session) handleDenyPartyRequest(p *packet.Reader) error {
	reason := int(p.ReadUnsignedByte())
	if reason < 0x15 || reason > 0x17 {
		reason = 0x17
	}
	rawName := p.ReadLengthPrefixedString()
	parts := strings.Split(rawName, "PS: ")
	inviterName := parts[len(parts)-1]

	me := s.player
	inviter, _ := s.srv.findOnlineByName(me.world, inviterName)
	if inviter == nil {
		return nil
	}

	hub := s.srv.social()
	hub.mu.Lock()
	inv, ok := hub.partyInvites[me.Char.ID]
	matched := ok && inv.fromID == inviter.id
	if matched {
		delete(hub.partyInvites, me.Char.ID)
	}
	hub.mu.Unlock()

	if matched {
		inviter.send(partyStatusMessage(reason, me.Char.Name))
	}
	return nil
}

// Party packets — ported from tools/PacketCreator.java:3959-4148.

func partyCreatedPacket(partyID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PARTY_OPERATION)
	w.WriteByteInt(8)
	w.WriteInt(partyID)
	w.WriteInt(noMap)
	w.WriteInt(noMap)
	w.WriteShort(0)
	w.WriteShort(0)
	return w
}

func partyInvitePacket(partyID int32, fromName string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteInt(partyID)
	w.WriteMapleString(fromName)
	w.WriteByteInt(0)
	return w
}

func partyStatusMessage(code int, name string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PARTY_OPERATION)
	w.WriteByteInt(code)
	if name != "" {
		w.WriteMapleString(name)
	}
	return w
}

func writePartyStatus(w *packet.Writer, forChannel int, party *socialParty) {
	var slots [partyMaxMembers]partyMember
	for i := 0; i < len(party.members) && i < partyMaxMembers; i++ {
		slots[i] = *party.members[i]
	}
	for i := range slots {
		w.WriteInt(slots[i].id)
	}
	for i := range slots {
		writePadded(w, slots[i].name, 13)
	}
	for i := range slots {
		w.WriteInt(slots[i].job)
	}
	for i := range slots {
		w.WriteInt(slots[i].level)
	}
	for i := range slots {
		if slots[i].online {
			w.WriteInt(int32(slots[i].channel - 1))
		} else {
			w.WriteInt(-2)
		}
	}
	w.WriteInt(party.leaderID)
	for i := range slots {
		if slots[i].online && slots[i].channel == forChannel {
			w.WriteInt(slots[i].mapID)
		} else {
			w.WriteInt(0)
		}
	}
	for i := range slots {
		d, ok := party.doors[slots[i].id]
		if !ok || slots[i].channel != forChannel {
			d = partyDoorInfo{town: noMap, area: noMap}
		}
		w.WriteInt(d.town)
		w.WriteInt(d.area)
		w.WriteInt(d.at.X)
		w.WriteInt(d.at.Y)
	}
}

func updatePartyPacket(forChannel int, party *socialParty, op partyOp, target partyMember) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PARTY_OPERATION)
	switch op {
	case partyOpDisband, partyOpExpel, partyOpLeave:
		w.WriteByteInt(0x0C)
		w.WriteInt(party.id)
		w.WriteInt(target.id)
		if op == partyOpDisband {
			w.WriteByteInt(0)
			w.WriteInt(party.id)
		} else {
			w.WriteByteInt(1)
			if op == partyOpExpel {
				w.WriteByteInt(1)
			} else {
				w.WriteByteInt(0)
			}
			w.WriteMapleString(target.name)
			writePartyStatus(w, forChannel, party)
		}
	case partyOpJoin:
		w.WriteByteInt(0x0F)
		w.WriteInt(party.id)
		w.WriteMapleString(target.name)
		writePartyStatus(w, forChannel, party)
	case partyOpSilentUpdate:
		w.WriteByteInt(0x07)
		w.WriteInt(party.id)
		writePartyStatus(w, forChannel, party)
	case partyOpChangeLeader:
		w.WriteByteInt(0x1B)
		w.WriteInt(target.id)
		w.WriteByteInt(0)
	}
	return w
}
