package channel

import (
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Party search.

const (
	partySearchEvery   = 10 * time.Second // the schedule of PartySearchTask in World.java
	partySearchRetries = 10               // PARTY_SEARCH_REENTRY_LIMIT
	partySearchRecall  = 77               // every so many runs those who expired search again
)

// partySeeker is a party leader looking for members.
type partySeeker struct {
	id          int32
	name        string
	world       int
	mapID       int32
	low, high   int32
	jobs        []int32
	tries       int  // rounds that found nobody
	ran         bool // it took part in the last round
	invited     map[int32]bool
	thisRoundID int32 // who got this round's invitation, 0 for nobody yet
}

// searchJobs are the jobs of the client's check boxes, in order.
// Port of instantiateJobTable in PartySearchCoordinator.java.
var searchJobs = []int32{
	900, 0, 2100, 100, 110, 120, 130, 1100, 200, 210, 220, 230, 1200, 500, 510, 520, 1500,
	400, 410, 420, 1400, 300, 310, 320, 1300, 2200,
}

// searchJob is the port of getPartySearchJob.
func searchJob(job int32) int32 {
	switch {
	case job%1000 == 0: // beginners of all kinds
		return 0
	case job < 600:
		return job / 10 * 10
	case job >= 1000:
		return job / 100 * 100
	}
	return 900
}

// handlePartySearchStart has a leader look for members.
// Port of net/server/channel/handlers/PartySearchStartHandler.java.
func (s *session) handlePartySearchStart(p *packet.Reader) {
	me := s.player
	low, high := p.ReadInt(), p.ReadInt()
	refuse := func(why string) {
		s.popup(why)
		s.enableActions()
	}
	switch {
	case low > high:
		refuse("The min. value is higher than the max!")
		return
	case int64(high)-int64(low) > 30:
		refuse("You can only search for party members within a range of 30 levels.")
		return
	case me.Char.Level < low || me.Char.Level > high:
		refuse("The range of level for search has to include your own level.")
		return
	}
	p.Skip(4) // members
	mask := p.ReadInt()
	social := s.srv.social()
	social.mu.Lock()
	party := social.parties[social.partyByChar[me.Char.ID]]
	leads := party != nil && party.leaderID == me.Char.ID
	social.mu.Unlock()
	if !leads {
		return
	}
	seeker := &partySeeker{
		id: me.Char.ID, name: me.Char.Name, world: me.world, mapID: me.Map.ID(),
		low: low, high: high, invited: map[int32]bool{},
	}
	for i, job := range searchJobs {
		if mask&(1<<i) != 0 {
			seeker.jobs = append(seeker.jobs, job)
		}
	}
	hub := misc2Of(s.srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	delete(hub.resting, seeker.id)
	if hub.seekers[seeker.id] == nil {
		hub.seekers[seeker.id] = seeker
	}
	s.srv.schedulePartySearch(hub)
}

func (s *session) handlePartySearchStop() {
	hub := misc2Of(s.srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	delete(hub.seekers, s.player.Char.ID)
	delete(hub.resting, s.player.Char.ID)
}

// schedulePartySearch runs the search while someone is looking. hub.mu must be held.
func (srv *Server) schedulePartySearch(hub *misc2Hub) {
	if hub.seeking || len(hub.seekers)+len(hub.resting) == 0 {
		return
	}
	hub.seeking = true
	srv.after(partySearchEvery, func() {
		srv.runPartySearch()
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hub.seeking = false
		srv.schedulePartySearch(hub)
	})
}

// runPartySearch asks everyone in a seeker's world whether it wants to join; the first who
// fits gets the invitation. Who has left stops looking, and so does a leader whose party is
// full. One who found nobody too often rests for a while.
//
// Port of runPartySearch in net/server/coordinator/partysearch/PartySearchCoordinator.java,
// without its queue of 100, and with the fallback of isInVicinity instead of
// Etc/MapNeighbors.img.
func (srv *Server) runPartySearch() {
	hub, social := misc2Of(srv), srv.social()
	online := map[int32]*member{}
	var members, full []*member
	srv.mu.Lock()
	for _, m := range srv.players {
		online[m.id] = m
		members = append(members, m)
	}
	srv.mu.Unlock()

	hub.mu.Lock()
	var round []*partySeeker
	for id, k := range hub.seekers {
		social.mu.Lock()
		party := social.parties[social.partyByChar[id]]
		leads := party != nil && party.leaderID == id
		open := leads && len(party.members) < 6
		social.mu.Unlock()
		failed := k.ran && k.thisRoundID == 0
		k.thisRoundID, k.ran = 0, true
		switch {
		case online[id] == nil || !leads:
			delete(hub.seekers, id)
			continue
		case !open:
			delete(hub.seekers, id)
			full = append(full, online[id])
			continue
		case failed && k.tries >= partySearchRetries:
			delete(hub.seekers, id)
			k.ran = false
			hub.resting[id] = k
			continue
		case failed:
			k.tries++
		}
		round = append(round, k)
	}
	if hub.runs++; hub.runs%partySearchRecall == 0 {
		for id, k := range hub.resting {
			delete(hub.resting, id)
			if online[id] != nil {
				hub.seekers[id] = k
			}
		}
	}
	hub.mu.Unlock()

	for _, m := range full {
		m.session.post(func(p *Player) {
			p.session.tell(chat.NoticePinkText, "Your Party Search token session has finished as your party reached full capacity.")
		})
	}
	for _, k := range round {
		for _, m := range members {
			if m.id != k.id && m.world == k.world {
				m.session.post(func(p *Player) { p.session.offerParty(k) })
			}
		}
	}
}

func inVicinity(a, b int32) bool {
	if a/10000000 >= 90 {
		return a/10000000 == b/1000000
	}
	return a/10000000 == b/10000000
}

// offerParty invites the player to a seeker's party if it fits. Its owner calls it.
func (s *session) offerParty(k *partySeeker) {
	me, hub, social := s.player, misc2Of(s.srv), s.srv.social()
	c := me.Char
	if me.chat.inCashShop || c.Level < k.low || c.Level > k.high || !slices.Contains(k.jobs, searchJob(int32(c.Job))) || !inVicinity(k.mapID, me.Map.ID()) {
		return
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if k.thisRoundID != 0 || k.invited[c.ID] {
		return
	}
	social.mu.Lock()
	defer social.mu.Unlock()
	party := social.parties[social.partyByChar[k.id]]
	if _, busy := social.partyInvites[c.ID]; busy || party == nil || social.partyByChar[c.ID] > 0 {
		return
	}
	social.partyInvites[c.ID] = socialInvite{groupID: party.id, fromID: k.id, fromName: k.name}
	k.thisRoundID, k.invited[c.ID] = c.ID, true
	s.send(partyInvitePacket(party.id, "PS: "+k.name))
}
