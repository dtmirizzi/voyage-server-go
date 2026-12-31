package channel

import (
	"sync"
	"time"
)

// partyQuests is what the server keeps of the Mu Lung Dojo, the Monster Carnival, the
// Ariant Coliseum and Nett's pyramid. Its mutex is taken on its own: never while holding
// Server.mu or socialHub.mu, nor are those taken while holding it.
type partyQuests struct {
	mu    sync.Mutex
	dojos map[channelKey]*dojoChannel

	// Nett's Pyramid, see host_pyramid.go: the runs, by the first map of their room,
	// and a lock of its own for taking a tomb.
	pyramids map[fieldKey]*pyramid
	tombMu   sync.Mutex

	// The Monster Carnival, see host_carnival.go.
	rooms      map[cpqRoom]bool
	matches    map[int32]*cpqChallenge // by both leaders
	challenged map[int32]bool
	lobby      map[int32]*time.Timer
	lobbyTurn  map[int32]int // tells a stale timer from the one that counts
	turns      int
}

// partyOf returns the id of the party of a character, or 0.
func (srv *Server) partyOf(character int32) int32 {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return hub.partyByChar[character]
}

// membersOn returns the players on a map of a channel.
func (srv *Server) membersOn(key fieldKey) (on []*member) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.onField(key, func(m *member, _ *view) { on = append(on, m) })
	return on
}

// change has the session of another player, or one's own, change it, as a script may.
func (srv *Server) changeMember(m *member, do func(*npcTalk)) {
	m.session.post(func(p *Player) {
		if err := allowed(p, do); err != nil {
			srv.log.Error("party quest", "character", p.Char.ID, "error", err)
		}
	})
}
