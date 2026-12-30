package channel

import (
	"maps"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
)

// Pets getting hungry and mounts getting tired. Port of the hunger schedules of
// net/server/world/World.java, whose tasks are PetFullnessTask and MountTirednessTask.

// hungerEvery is how often both tasks run.
const hungerEvery = time.Minute

// A schedule that ran longer ago than this counts a new one's first run as one more.
const (
	petFresh   = 55 * time.Second
	mountFresh = 45 * time.Second
)

type hungerKey struct {
	world int
	id    int32
	slot  int // of a pet, 0 for a mount
}

// hunger is one that is counted. Its session is the one that registered it: the count of
// one that has left goes with the next run.
type hunger struct {
	s     *session
	procs int
}

type hungers struct {
	mu   sync.Mutex
	all  map[hungerKey]*hunger
	last time.Time // when the schedule ran
}

// register counts from now on, unless it never gets hungry.
// Port of registerPetHunger and registerMountHunger.
func (h *hungers) register(s *session, slot, every int, fresh time.Duration) {
	game := s.srv.cfg.game()
	if s.player.Char.IsGM() && game.GMPetsNeverHungry || game.PetsNeverHungry {
		return
	}
	now := s.srv.now()
	h.mu.Lock()
	defer h.mu.Unlock()
	procs := every - 1
	if now.Sub(h.last) > fresh {
		procs = every - 2
	}
	if h.all == nil {
		h.all = map[hungerKey]*hunger{}
	}
	h.all[hungerKey{s.world, s.player.Char.ID, slot}] = &hunger{s, procs}
}

func (h *hungers) unregister(s *session, slot int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.all, hungerKey{s.world, s.player.Char.ID, slot})
}

// run counts once, and has do done in the session of those whose count is full.
// Port of runPetSchedule and runMountSchedule.
func (h *hungers) run(srv *Server, every int, do func(*session, int)) {
	h.mu.Lock()
	h.last = srv.now()
	all := maps.Clone(h.all)
	h.mu.Unlock()
	for key, one := range all {
		srv.mu.Lock()
		m := srv.player(key.world, key.id)
		gone := m == nil || m.session != one.s
		away := !gone && m.now.Load().inCashShop
		srv.mu.Unlock()
		if away {
			continue
		}
		h.mu.Lock()
		current := h.all[key] == one
		full := false
		switch {
		case !current:
		case gone:
			delete(h.all, key)
		default:
			one.procs++
			if full = one.procs == every; full {
				one.procs = 0
			}
		}
		h.mu.Unlock()
		if full {
			one.s.later(func(p *Player) { do(p.session, key.slot) })
		}
	}
}

func (s *session) startTiring() {
	s.srv.upkeep.mounts.register(s, 0, s.srv.cfg.game().MountExhaustCount, mountFresh)
}

func (s *session) stopTiring() { s.srv.upkeep.mounts.unregister(s, 0) }

func (s *session) startHunger(slot int) {
	s.srv.upkeep.pets.register(s, slot, s.srv.cfg.game().PetExhaustCount, petFresh)
}

func (s *session) stopHunger(slot int) { s.srv.upkeep.pets.unregister(s, slot) }

func (srv *Server) tireMounts() {
	srv.upkeep.mounts.run(srv, srv.cfg.game().MountExhaustCount, func(s *session, _ int) { s.tire() })
}

func (srv *Server) starvePets() {
	srv.upkeep.pets.run(srv, srv.cfg.game().PetExhaustCount, (*session).hungrier)
}

// petHunger is how much fuller a kind of pet's stomach is emptied at a time.
// Port of client/inventory/PetDataFactory.java getHunger.
func (b *questBook) petHunger(itemID int32) int32 {
	if n := b.item(itemID); n != nil {
		return int32(data.GetIntConvertPath("info/hungry", n, 1))
	}
	return 1
}

// hungrier empties a pet's stomach a little. A starving one goes home.
// Port of client/Character.java runFullnessSchedule.
func (s *session) hungrier(slot int) {
	me := s.player
	pet, book := me.Pets[slot], s.srv.book()
	if pet == nil || book == nil {
		return
	}
	me.unsaved = true
	if full := pet.Fullness - book.petHunger(pet.ItemID); full > 5 {
		pet.Fullness = full
		s.savePet(pet)
		if it := s.petItem(pet); it != nil {
			s.refresh(it)
		}
		return
	}
	pet.Fullness = 15
	s.putPetAway(slot, true)
	s.tell(chat.NoticeLightBlue, "Your pet grew hungry! Treat it some pet food to keep it healthy!")
}
