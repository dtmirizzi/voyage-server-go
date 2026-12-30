package channel

import (
	"runtime"
	"strings"
	"sync"
	"weak"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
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
	messengerMaxMembers = 3
	familyMaxJuniors    = 2
	familyMaxGen        = 1000 // config.yaml FAMILY_MAX_GENERATIONS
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
	familiesLoaded  bool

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

	load   sync.Mutex // held while the records are read
	loaded bool
}

type socialInvite struct {
	groupID   int32
	fromID    int32
	fromName  string
	guildName string
	ticks     int // runs of the invitation task it has seen
}

type socialSummonInvite struct {
	fromID     int32
	fromName   string
	familyName string
	mapID      int32
	channel    int   // of the one who summons
	instance   int32 // of its map
	ticks      int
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
