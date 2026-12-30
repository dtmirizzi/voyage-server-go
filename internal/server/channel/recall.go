package channel

// Event recall, of USE_ENABLE_RECALL_EVENT: who logs out in an event is put back into it
// while it lasts and is not won. Port of
// net/server/coordinator/world/EventRecallCoordinator.java.
//
// Java puts a player back that enters another channel too. Here an event's maps are its
// channel's own, so only that channel does.

import (
	"sync"

	"github.com/dtmirizzi/voyage-go/internal/script"
)

type recalled struct {
	in      *script.EventInstance
	channel channelKey
}

// recalls are by character.
type recalls struct {
	mu  sync.Mutex
	all map[int32]recalled
}

func recallable(in *script.EventInstance) bool { return !in.IsEventDisposed() && !in.Cleared() }

// storeRecall remembers the event a player disconnects from. It also forgets those whose
// events are over, as EventRecallCoordinatorTask does.
func (s *session) storeRecall(in *script.EventInstance) {
	if !s.srv.cfg.game().UseRecallEvent {
		return
	}
	r := &s.srv.recalls
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, old := range r.all {
		if !recallable(old.in) {
			delete(r.all, id)
		}
	}
	if recallable(in) {
		if r.all == nil {
			r.all = map[int32]recalled{}
		}
		r.all[s.player.Char.ID] = recalled{in, channelKey{s.world, s.channel}}
	}
}

// recallEvent registers a player that has entered with the event it left.
func (s *session) recallEvent() {
	id := s.player.Char.ID
	r := &s.srv.recalls
	r.mu.Lock()
	old, ok := r.all[id]
	delete(r.all, id)
	r.mu.Unlock()
	if ok && recallable(old.in) && old.channel == (channelKey{s.world, s.channel}) {
		c := s.npcTalk().client
		s.eventHook(func() { old.in.Register(c) })
	}
}
