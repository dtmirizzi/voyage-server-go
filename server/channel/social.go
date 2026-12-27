package channel

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"sync"
	"weak"

	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/chat"
	"github.com/dtmirizzi/voyage-go/gamemap"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
	"github.com/dtmirizzi/voyage-go/net/packet"
)

// Social systems: Party, Guild, Alliance, Buddy, Messenger, and Family.
//
// Concurrency & actor invariant:
//   - Per-Server social tables live in socialHub guarded by hub.mu.
//   - hub.mu and Server.mu are NEVER nested: online member lookups briefly lock
//     Server.mu and return immutable (*member, *view) snapshots before hub.mu is
//     acquired; outgoing packets (m.send) and cross-player Player mutations
//     (m.session.post) and optional DB writes run after hub.mu is released.
//
// Ported from:
//   - net/server/channel/handlers/PartyOperationHandler.java & DenyPartyRequestHandler.java
//   - net/server/channel/handlers/GuildOperationHandler.java & DenyGuildRequestHandler.java
//   - net/server/channel/handlers/AllianceOperationHandler.java & DenyAllianceRequestHandler.java
//   - net/server/channel/handlers/BuddylistModifyHandler.java
//   - net/server/channel/handlers/MessengerHandler.java
//   - net/server/channel/handlers/{OpenFamily,OpenFamilyPedigree,FamilyAdd,AcceptFamily,
//     FamilySeparate,FamilyUse,FamilyPrecepts,FamilySummonResponse}Handler.java
//   - net/server/guild/GuildPackets.java & tools/PacketCreator.java

const (
	partyMaxMembers     = 6
	guildDefaultCap     = 10
	guildCreateCost     = 1500000 // config.yaml CREATE_GUILD_COST
	guildEmblemCost     = 5000000 // config.yaml CHANGE_EMBLEM_COST
	allianceDefaultCap  = 5
	messengerMaxMembers = 3
	familyMaxJuniors    = 2
	familyMaxGen        = 100
)

var (
	defaultGuildRanks    = [5]string{"Master", "Jr. Master", "Member", "Member", "Member"}
	defaultAllianceRanks = [5]string{"Master", "Jr. Master", "Member", "Member", "Member"}
)

// --- Per-Server social registry (weak-keyed so Server struct needs no edits) ---

var (
	socialHubsMu sync.Mutex
	socialHubs   = make(map[weak.Pointer[Server]]*socialHub)
)

type socialHub struct {
	mu sync.Mutex

	nextPartyID     int32
	nextGuildID     int32
	nextAllianceID  int32
	nextMessengerID int32
	nextFamilyID    int32

	parties      map[int32]*socialParty
	partyByChar  map[int32]int32
	partyInvites map[int32]socialInvite // target charID -> invite

	guilds       map[int32]*socialGuild
	guildByChar  map[int32]int32
	guildByName  map[string]int32 // lowercase guild name -> guildID
	guildInvites map[int32]socialInvite

	alliances       map[int32]*socialAlliance
	allianceInvites map[int32]socialInvite // target guild leader charID -> invite

	messengers       map[int32]*socialMessenger
	messengerByChar  map[int32]int32
	messengerInvites map[int32]socialInvite

	families      map[int32]*socialFamily
	familyByChar  map[int32]*socialFamilyEntry
	familyInvites map[int32]socialInvite
	summonInvites map[int32]socialSummonInvite
}

type socialInvite struct {
	groupID   int32
	fromID    int32
	fromName  string
	guildName string
}

type socialSummonInvite struct {
	fromID     int32
	fromName   string
	familyName string
	mapID      int32
}

func (srv *Server) social() *socialHub {
	wp := weak.Make(srv)
	socialHubsMu.Lock()
	defer socialHubsMu.Unlock()
	if h, ok := socialHubs[wp]; ok {
		return h
	}
	h := &socialHub{
		parties:          make(map[int32]*socialParty),
		partyByChar:      make(map[int32]int32),
		partyInvites:     make(map[int32]socialInvite),
		guilds:           make(map[int32]*socialGuild),
		guildByChar:      make(map[int32]int32),
		guildByName:      make(map[string]int32),
		guildInvites:     make(map[int32]socialInvite),
		alliances:        make(map[int32]*socialAlliance),
		allianceInvites:  make(map[int32]socialInvite),
		messengers:       make(map[int32]*socialMessenger),
		messengerByChar:  make(map[int32]int32),
		messengerInvites: make(map[int32]socialInvite),
		families:         make(map[int32]*socialFamily),
		familyByChar:     make(map[int32]*socialFamilyEntry),
		familyInvites:    make(map[int32]socialInvite),
		summonInvites:    make(map[int32]socialSummonInvite),
	}
	socialHubs[wp] = h
	runtime.AddCleanup(srv, func(k weak.Pointer[Server]) {
		socialHubsMu.Lock()
		delete(socialHubs, k)
		socialHubsMu.Unlock()
	}, wp)
	return h
}

// Lookup helpers that acquire Server.mu briefly and return immutable snapshots.

func (srv *Server) findOnlineByName(world int, name string) (*member, *view) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, m := range srv.players {
		if m.world == world && strings.EqualFold(m.name, name) {
			return m, m.now.Load()
		}
	}
	return nil, nil
}

func (srv *Server) findOnlineByID(world int, id int32) (*member, *view) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	m := srv.player(world, id)
	if m == nil {
		return nil, nil
	}
	return m, m.now.Load()
}

func (srv *Server) onlineMembersByIDs(world int, ids []int32) []*member {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	out := make([]*member, 0, len(ids))
	for _, id := range ids {
		if m := srv.player(world, id); m != nil {
			out = append(out, m)
		}
	}
	return out
}

func (srv *Server) broadcastToIDs(world int, ids []int32, exclude int32, w *packet.Writer) {
	for _, m := range srv.onlineMembersByIDs(world, ids) {
		if m.id != exclude {
			m.send(w)
		}
	}
}

func (srv *Server) broadcastToMap(p *Player, w *packet.Writer) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.onMap(p, func(m *member, _ *view) { m.send(w) })
}

func (srv *Server) socialDB() *DB {
	if db, ok := srv.store.(*DB); ok && db != nil && db.sql != nil {
		return db
	}
	return nil
}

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
		s.partyCreate(hub)

	case 2: // leave / disband
		hub.mu.Lock()
		pid := hub.partyByChar[me.Char.ID]
		party := hub.parties[pid]
		if party == nil {
			hub.mu.Unlock()
			return nil
		}
		target := party.memberByID(me.Char.ID)
		if target == nil {
			hub.mu.Unlock()
			return nil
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

			me.Char.PartyID = -1
			for _, m := range s.srv.onlineMembersByIDs(me.world, ids) {
				if m.id != me.Char.ID {
					m.session.post(func(pl *Player) { pl.Char.PartyID = -1 })
				}
				m.send(updatePartyPacket(m.channel, snap, partyOpDisband, targetCopy))
			}
		} else {
			party.members = slices.DeleteFunc(party.members, func(pm *partyMember) bool { return pm.id == me.Char.ID })
			delete(hub.partyByChar, me.Char.ID)
			remainingIDs := party.memberIDs()
			snap := party.clone()
			hub.mu.Unlock()

			me.Char.PartyID = -1
			s.send(updatePartyPacket(me.channel, snap, partyOpLeave, targetCopy))
			for _, m := range s.srv.onlineMembersByIDs(me.world, remainingIDs) {
				m.send(updatePartyPacket(m.channel, snap, partyOpLeave, targetCopy))
			}
		}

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
		if hub.partyByChar[me.Char.ID] > 0 {
			hub.mu.Unlock()
			s.send(partyStatusMessage(16, ""))
			return nil
		}
		party := hub.parties[partyID]
		if party == nil {
			hub.mu.Unlock()
			s.send(partyStatusMessage(19, ""))
			return nil
		}
		if len(party.members) >= partyMaxMembers {
			hub.mu.Unlock()
			s.send(partyStatusMessage(17, ""))
			return nil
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

	case 4: // invite
		name := p.ReadLengthPrefixedString()
		target, _ := s.srv.findOnlineByName(me.world, name)
		if target == nil {
			s.send(partyStatusMessage(19, ""))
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
			vm.session.post(func(pl *Player) { pl.Char.PartyID = -1 })
			vm.send(updatePartyPacket(vm.channel, snap, partyOpExpel, victimCopy))
		}
		for _, m := range s.srv.onlineMembersByIDs(me.world, remainingIDs) {
			m.send(updatePartyPacket(m.channel, snap, partyOpExpel, victimCopy))
		}

	case 6: // change leader
		newLeaderID := p.ReadInt()
		hub.mu.Lock()
		pid := hub.partyByChar[me.Char.ID]
		party := hub.parties[pid]
		if party == nil || party.leaderID != me.Char.ID {
			hub.mu.Unlock()
			return nil
		}
		nl := party.memberByID(newLeaderID)
		if nl == nil {
			hub.mu.Unlock()
			return nil
		}
		party.leaderID = newLeaderID
		nlCopy := *nl
		ids := party.memberIDs()
		snap := party.clone()
		hub.mu.Unlock()

		for _, m := range s.srv.onlineMembersByIDs(me.world, ids) {
			m.send(updatePartyPacket(m.channel, snap, partyOpChangeLeader, nlCopy))
		}
	}
	return nil
}

func (s *session) partyCreate(hub *socialHub) {
	me := s.player
	hub.mu.Lock()
	if hub.partyByChar[me.Char.ID] > 0 {
		hub.mu.Unlock()
		return
	}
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
	for range slots {
		w.WriteInt(noMap)
		w.WriteInt(noMap)
		w.WriteInt(0)
		w.WriteInt(0)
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

// createAlliance forms an alliance from one or more guilds (used by NPC scripts & tests).
func (srv *Server) createAlliance(name string, guildIDs ...int32) *socialAlliance {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	hub.nextAllianceID++
	a := &socialAlliance{
		id:         hub.nextAllianceID,
		name:       name,
		capacity:   allianceDefaultCap,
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
		tgid := hub.guildByName[strings.ToLower(guildName)]
		tg := hub.guilds[tgid]
		if tg == nil || tg.allianceID != 0 {
			hub.mu.Unlock()
			return nil
		}
		targetLeaderID := tg.leaderID
		aid := alliance.id
		hub.allianceInvites[targetLeaderID] = socialInvite{
			groupID:   aid,
			fromID:    me.Char.ID,
			fromName:  me.Char.Name,
			guildName: tg.name,
		}
		hub.mu.Unlock()

		if tm, _ := s.srv.findOnlineByID(me.world, targetLeaderID); tm != nil {
			tm.send(allianceInvitePacket(aid, me.Char.Name))
		}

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
		_, gsnaps, allIDs := hub.allianceSnapshotLocked(alliance)
		hub.mu.Unlock()

		s.srv.broadcastToIDs(me.world, allIDs, 0, getGuildAlliancesPacket(gsnaps))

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
		_, gsnaps, allIDs := hub.allianceSnapshotLocked(alliance)
		hub.mu.Unlock()

		s.srv.broadcastToIDs(me.world, allIDs, 0, getGuildAlliancesPacket(gsnaps))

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
	}
	return nil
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
		inviter.send(chat.ServerNotice(chat.NoticePinkText, "["+guildName+"] has declined the Alliance invitation."))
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

// ============================================================================
// 4. BUDDYLIST (Recv_BUDDYLIST_MODIFY 0x82)
// ============================================================================

// handleBuddylistModify ports net/server/channel/handlers/BuddylistModifyHandler.java.
func (s *session) handleBuddylistModify(ctx context.Context, p *packet.Reader) error {
	mode := p.ReadUnsignedByte()
	me := s.player

	switch mode {
	case 0: // refresh
		s.send(buddyList(me.Buddies))

	case 1: // add buddy or change group
		addName := p.ReadLengthPrefixedString()
		group := p.ReadLengthPrefixedString()
		if len(group) > 16 || len(addName) < 4 || len(addName) > 13 {
			return nil
		}
		var existing *Buddy
		for _, b := range me.Buddies {
			if strings.EqualFold(b.Name, addName) {
				existing = b
				break
			}
		}
		if existing != nil {
			existing.Group = group
			s.send(buddyList(me.Buddies))
			s.saveBuddiesDB(ctx, me)
			return nil
		}
		if len(me.Buddies) >= int(me.Char.BuddyCapacity) {
			s.send(chat.ServerNotice(chat.NoticePopup, "Your buddylist is already full"))
			return nil
		}

		other, otherView := s.srv.findOnlineByName(me.world, addName)
		if other == nil {
			// Offline lookup via MySQL if backed by *DB.
			var otherID int32
			var resolvedName string
			if db := s.srv.socialDB(); db != nil {
				ok, err := db.one(ctx, []any{&otherID, &resolvedName},
					"SELECT id, name FROM characters WHERE name LIKE ?", addName)
				if err != nil || !ok {
					s.send(chat.ServerNotice(chat.NoticePopup, "A character called \""+addName+"\" does not exist"))
					return nil
				}
				_, _ = db.sql.ExecContext(ctx,
					"INSERT INTO buddies (characterid, `buddyid`, `pending`) VALUES (?, ?, 1)",
					otherID, me.Char.ID)
				me.Buddies = append(me.Buddies, &Buddy{ID: otherID, Name: resolvedName, Group: group, Channel: -1})
				s.srv.publish(me)
				s.send(buddyList(me.Buddies))
				s.saveBuddiesDB(ctx, me)
				return nil
			}
			s.send(chat.ServerNotice(chat.NoticePopup, "A character called \""+addName+"\" does not exist"))
			return nil
		}

		if other.id == me.Char.ID {
			return nil
		}
		mutual := otherView != nil && otherView.buddies[me.Char.ID]
		displayChannel := -1
		if mutual {
			displayChannel = other.channel
		}
		me.Buddies = append(me.Buddies, &Buddy{
			ID:      other.id,
			Name:    other.name,
			Group:   group,
			Channel: displayChannel,
		})
		s.srv.publish(me)
		s.send(buddyList(me.Buddies))
		s.saveBuddiesDB(ctx, me)

		if mutual {
			myID, myCh := me.Char.ID, me.channel
			other.session.post(func(op *Player) {
				if b := op.buddy(myID); b != nil {
					b.Channel = myCh
				}
			})
			other.send(buddyChannel(myID, myCh-1))
		} else {
			req := BuddyRequest{ID: me.Char.ID, Name: me.Char.Name}
			myCh := me.channel
			other.session.post(func(op *Player) {
				op.BuddyRequests = append(op.BuddyRequests, req)
			})
			other.send(buddyRequest(req, myCh))
		}

	case 2: // accept pending buddy request
		otherCID := p.ReadInt()
		// Remove matching pending request from BuddyRequests.
		me.BuddyRequests = slices.DeleteFunc(me.BuddyRequests, func(r BuddyRequest) bool { return r.ID == otherCID })

		if len(me.Buddies) < int(me.Char.BuddyCapacity) {
			other, _ := s.srv.findOnlineByID(me.world, otherCID)
			otherName := ""
			otherCh := -1
			if other != nil {
				otherName = other.name
				otherCh = other.channel
			} else if db := s.srv.socialDB(); db != nil {
				_, _ = db.one(ctx, []any{&otherName}, "SELECT name FROM characters WHERE id = ?", otherCID)
			}
			if otherName != "" {
				if b := me.buddy(otherCID); b != nil {
					b.Channel = otherCh
				} else {
					me.Buddies = append(me.Buddies, &Buddy{
						ID:      otherCID,
						Name:    otherName,
						Group:   "Default Group",
						Channel: otherCh,
					})
				}
				s.srv.publish(me)
				s.send(buddyList(me.Buddies))
				s.saveBuddiesDB(ctx, me)
				if other != nil {
					myID, myCh := me.Char.ID, me.channel
					other.session.post(func(op *Player) {
						if b := op.buddy(myID); b != nil {
							b.Channel = myCh
						}
					})
					other.send(buddyChannel(myID, myCh-1))
				}
			}
		}
		if n := len(me.BuddyRequests); n > 0 {
			next := me.BuddyRequests[n-1]
			me.BuddyRequests = me.BuddyRequests[:n-1]
			ch := -1
			if om, _ := s.srv.findOnlineByID(me.world, next.ID); om != nil {
				ch = om.channel
			}
			s.send(buddyRequest(next, ch))
		}

	case 3: // delete buddy
		otherCID := p.ReadInt()
		me.Buddies = slices.DeleteFunc(me.Buddies, func(b *Buddy) bool { return b.ID == otherCID })
		s.srv.publish(me)
		s.send(buddyList(me.Buddies))
		s.saveBuddiesDB(ctx, me)

		if other, otherView := s.srv.findOnlineByID(me.world, otherCID); other != nil && otherView != nil && otherView.buddies[me.Char.ID] {
			myID := me.Char.ID
			other.session.post(func(op *Player) {
				if b := op.buddy(myID); b != nil {
					b.Channel = -1
				}
			})
			other.send(buddyChannel(myID, -1))
		}
	}
	return nil
}

func (s *session) saveBuddiesDB(ctx context.Context, p *Player) {
	db := s.srv.socialDB()
	if db == nil {
		return
	}
	_, _ = db.sql.ExecContext(ctx, "DELETE FROM buddies WHERE characterid = ? AND pending = 0", p.Char.ID)
	for _, b := range p.Buddies {
		_, _ = db.sql.ExecContext(ctx,
			"INSERT INTO buddies (characterid, `buddyid`, `pending`, `group`) VALUES (?, ?, 0, ?)",
			p.Char.ID, b.ID, b.Group)
	}
}

// ============================================================================
// 5. MESSENGER (Recv_MESSENGER 0x7A)
// ============================================================================

type messengerMember struct {
	id      int32
	name    string
	channel int
	pos     int
	look    []byte
}

type socialMessenger struct {
	id    int32
	world int
	slots [messengerMaxMembers]*messengerMember
}

func (m *socialMessenger) count() int {
	n := 0
	for _, s := range m.slots {
		if s != nil {
			n++
		}
	}
	return n
}

func (m *socialMessenger) lowestFreeSlot() int {
	for i, s := range m.slots {
		if s == nil {
			return i
		}
	}
	return -1
}

func (m *socialMessenger) memberIDs() []int32 {
	var ids []int32
	for _, s := range m.slots {
		if s != nil {
			ids = append(ids, s.id)
		}
	}
	return ids
}

func (srv *Server) messengerCharLook(p *Player) []byte {
	w := packet.NewWriter()
	c := p.Char
	w.WriteByteInt(int(c.Gender))
	w.WriteByteInt(int(c.Skin))
	w.WriteInt(c.Face)
	w.WriteBool(false) // mega=true in PacketCreator.addCharLook(p, chr, true)
	w.WriteInt(c.Hair)
	_, all := srv.wornEquips(p)
	addCharEquips(w, p, all)
	return w.Bytes()
}

// handleMessenger ports net/server/channel/handlers/MessengerHandler.java.
func (s *session) handleMessenger(p *packet.Reader) error {
	mode := p.ReadUnsignedByte()
	me := s.player
	hub := s.srv.social()

	switch mode {
	case 0x00: // open or join
		messengerID := p.ReadInt()
		look := s.srv.messengerCharLook(me)

		hub.mu.Lock()
		if curID := hub.messengerByChar[me.Char.ID]; curID > 0 {
			delete(hub.messengerInvites, me.Char.ID)
			hub.mu.Unlock()
			return nil
		}
		if messengerID == 0 {
			delete(hub.messengerInvites, me.Char.ID)
			hub.nextMessengerID++
			m := &socialMessenger{id: hub.nextMessengerID, world: me.world}
			m.slots[0] = &messengerMember{id: me.Char.ID, name: me.Char.Name, channel: me.channel, pos: 0, look: look}
			hub.messengers[m.id] = m
			hub.messengerByChar[me.Char.ID] = m.id
			mid := m.id
			hub.mu.Unlock()

			me.Char.MessengerID = mid
			me.Char.MessengerPosition = 0
			s.send(messengerJoinPacket(0))
			return nil
		}

		m := hub.messengers[messengerID]
		if m == nil {
			hub.mu.Unlock()
			s.send(messengerJoinPacket(-1))
			return nil
		}
		inv, ok := hub.messengerInvites[me.Char.ID]
		if !ok || inv.groupID != messengerID {
			hub.mu.Unlock()
			s.send(chat.ServerNotice(chat.NoticePinkText, "Could not verify your Maple Messenger accept since the invitation rescinded."))
			s.send(messengerJoinPacket(-1))
			return nil
		}
		delete(hub.messengerInvites, me.Char.ID)
		pos := m.lowestFreeSlot()
		if pos < 0 {
			hub.mu.Unlock()
			s.send(messengerJoinPacket(-1))
			return nil
		}
		var existing []messengerMember
		for _, em := range m.slots {
			if em != nil {
				existing = append(existing, *em)
			}
		}
		joined := &messengerMember{id: me.Char.ID, name: me.Char.Name, channel: me.channel, pos: pos, look: look}
		m.slots[pos] = joined
		hub.messengerByChar[me.Char.ID] = m.id
		joinedCopy := *joined
		hub.mu.Unlock()

		me.Char.MessengerID = messengerID
		me.Char.MessengerPosition = int32(pos)
		s.send(messengerJoinPacket(pos))
		for _, em := range existing {
			s.send(addMessengerPlayerPacket(em))
			if om, _ := s.srv.findOnlineByID(me.world, em.id); om != nil {
				om.send(addMessengerPlayerPacket(joinedCopy))
			}
		}

	case 0x02: // leave
		hub.mu.Lock()
		mid := hub.messengerByChar[me.Char.ID]
		m := hub.messengers[mid]
		if m == nil {
			hub.mu.Unlock()
			return nil
		}
		pos := -1
		for i, slot := range m.slots {
			if slot != nil && slot.id == me.Char.ID {
				pos = i
				m.slots[i] = nil
				break
			}
		}
		delete(hub.messengerByChar, me.Char.ID)
		remIDs := m.memberIDs()
		if len(remIDs) == 0 {
			delete(hub.messengers, mid)
		}
		hub.mu.Unlock()

		me.Char.MessengerID = 0
		me.Char.MessengerPosition = 4
		if pos >= 0 {
			s.srv.broadcastToIDs(me.world, remIDs, me.Char.ID, removeMessengerPlayerPacket(pos))
		}

	case 0x03: // invite
		targetName := p.ReadLengthPrefixedString()
		hub.mu.Lock()
		mid := hub.messengerByChar[me.Char.ID]
		m := hub.messengers[mid]
		if m == nil {
			hub.mu.Unlock()
			s.send(messengerChatPacket(me.Char.Name + " : This Maple Messenger is currently unavailable. Please quit this chat."))
			return nil
		}
		if m.count() >= messengerMaxMembers {
			hub.mu.Unlock()
			s.send(messengerChatPacket(me.Char.Name + " : You cannot have more than 3 people in the Maple Messenger"))
			return nil
		}
		hub.mu.Unlock()

		target, _ := s.srv.findOnlineByName(me.world, targetName)
		if target == nil {
			s.send(messengerNotePacket(targetName, 4, 0))
			return nil
		}
		hub.mu.Lock()
		if hub.messengerByChar[target.id] > 0 {
			hub.mu.Unlock()
			s.send(messengerChatPacket(me.Char.Name + " : " + targetName + " is already using Maple Messenger"))
			return nil
		}
		if _, busy := hub.messengerInvites[target.id]; busy {
			hub.mu.Unlock()
			s.send(messengerChatPacket(me.Char.Name + " : " + targetName + " is already managing a Maple Messenger invitation"))
			return nil
		}
		hub.messengerInvites[target.id] = socialInvite{
			groupID:  mid,
			fromID:   me.Char.ID,
			fromName: me.Char.Name,
		}
		hub.mu.Unlock()

		target.send(messengerInvitePacket(me.Char.Name, mid))
		s.send(messengerNotePacket(targetName, 4, 1))

	case 0x05: // decline invite
		inviterName := p.ReadLengthPrefixedString()
		_ = p.ReadLengthPrefixedString() // decliner's own name
		auto := 0
		if p.Available() > 0 && p.ReadUnsignedByte() != 0 {
			auto = 1
		}
		inviter, _ := s.srv.findOnlineByName(me.world, inviterName)
		hub.mu.Lock()
		delete(hub.messengerInvites, me.Char.ID)
		hub.mu.Unlock()
		if inviter != nil {
			inviter.send(messengerNotePacket(me.Char.Name, 5, auto))
		}

	case 0x06: // chat
		text := p.ReadLengthPrefixedString()
		hub.mu.Lock()
		mid := hub.messengerByChar[me.Char.ID]
		m := hub.messengers[mid]
		if m == nil {
			hub.mu.Unlock()
			return nil
		}
		ids := m.memberIDs()
		hub.mu.Unlock()

		s.srv.broadcastToIDs(me.world, ids, me.Char.ID, messengerChatPacket(text))
	}
	return nil
}

// Messenger packets — ported from tools/PacketCreator.java:4588-4668.

func messengerJoinPacket(pos int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MESSENGER)
	w.WriteByteInt(0x01)
	w.WriteByteInt(pos)
	return w
}

func addMessengerPlayerPacket(m messengerMember) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MESSENGER)
	w.WriteByteInt(0x00)
	w.WriteByteInt(m.pos)
	w.WriteBytes(m.look)
	w.WriteMapleString(m.name)
	w.WriteByteInt(m.channel - 1)
	w.WriteByteInt(0)
	return w
}

func removeMessengerPlayerPacket(pos int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MESSENGER)
	w.WriteByteInt(0x02)
	w.WriteByteInt(pos)
	return w
}

func messengerInvitePacket(from string, messengerID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MESSENGER)
	w.WriteByteInt(0x03)
	w.WriteMapleString(from)
	w.WriteByteInt(0)
	w.WriteInt(messengerID)
	w.WriteByteInt(0)
	return w
}

func messengerNotePacket(text string, mode, mode2 int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MESSENGER)
	w.WriteByteInt(mode)
	w.WriteMapleString(text)
	w.WriteByteInt(mode2)
	return w
}

func messengerChatPacket(text string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MESSENGER)
	w.WriteByteInt(0x06)
	w.WriteMapleString(text)
	return w
}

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
	if targetView == nil || targetView.mapID != me.Map.ID() || (targetView.hidden && me.Char.GMLevel < target.gmLevel) {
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

	if db := s.srv.socialDB(); db != nil {
		_, _ = db.sql.ExecContext(ctx,
			"INSERT INTO family_character (cid, familyid, seniorid) VALUES (?, ?, ?)",
			me.Char.ID, fsnap.id, inviterID)
	}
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
	delete(fam.entries, forkOn.charID)
	delete(hub.familyByChar, forkOn.charID)

	oldSnap := fam.clone()
	seniorID := senior.charID
	forkName := forkOn.name
	forkCharID := forkOn.charID
	hub.mu.Unlock()

	if cost > 0 {
		me.Char.Meso -= cost
		s.send(statChanged(me, true, statValue{character.StatMeso, me.Char.Meso}))
	}
	if sm, _ := s.srv.findOnlineByID(me.world, seniorID); sm != nil {
		sm.send(chat.ServerNotice(chat.NoticePinkText, forkName+" has left the family."))
		sm.send(familyInfoPacket(oldSnap, oldSnap.entries[seniorID]))
	}
	if fm, _ := s.srv.findOnlineByID(me.world, forkCharID); fm != nil {
		fm.send(noFamily())
	}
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
