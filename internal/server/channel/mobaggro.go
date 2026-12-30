package channel

import (
	"math"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/world"
)

// A monster that is hit goes after a player, which its controller's client sees to. Whoever
// has hurt it the most of late becomes the controller.
//
// Port of net/server/coordinator/world/MonsterAggroCoordinator.java and the aggro methods of
// server/life/Monster.java. See puppets.go.

const (
	angerInterval    = 5 * time.Second // MOB_STATUS_AGGRO_INTERVAL in config.yaml
	angerPersistence = 2               // MOB_STATUS_AGGRO_PERSISTENCE
	angerLasts       = 120 * time.Second
)

// anger is a monster's at one player. Port of PlayerAggroEntry.
type anger struct {
	character     int32
	hits, average int32 // that count still, and their damage
	total         int64
	expired       int // hits in a row that no longer count
	idle          int // intervals since the last hit
	left          int // intervals until a hit no longer counts
}

func (a *anger) wait() {
	a.left = int(math.Ceil(float64(angerLasts/angerInterval) / math.Pow(2, float64(a.expired)+float64(a.hits))))
}

// provoke is for a monster that a player hits, even if it misses.
// Port of aggroMonsterDamage and addAggroDamage.
func (srv *Server) provoke(f *field, m *mob, by *member, damage int32) {
	if m.hp > 0 {
		i := slices.IndexFunc(m.anger, func(a *anger) bool { return a.character == by.id })
		if i < 0 {
			i = len(m.anger)
			m.anger = append(m.anger, &anger{character: by.id})
			m.anger[i].hit(damage)
		} else if damage > 0 {
			m.anger[i].hit(damage)
		}
	}
	if m.controller != by && srv.leads(f, m, by) {
		m.control(by, true)
		srv.showPuppet(f, m)
		return
	}
	m.angry = m.controller != nil
	srv.showPuppet(f, m)
}

func (a *anger) hit(damage int32) {
	total := int64(a.average)*int64(a.hits) + int64(damage)
	a.expired, a.idle = 0, 0
	a.wait() // before the hit counts, as in Java
	a.hits++
	a.average, a.total = int32(total/int64(a.hits)), total
}

// leads reports whether nobody before this player, among the five worst, still fights.
// Port of isLeadingCharacterAggro.
func (srv *Server) leads(f *field, m *mob, by *member) bool {
	if m.controller != nil && nearPuppet(f, m, m.controller) {
		return false
	}
	if nearPuppet(f, m, by) {
		return true
	}
	for _, a := range m.anger[:min(len(m.anger), 5)] {
		if a.character == by.id {
			return true
		}
		fights := false
		srv.onField(f.key, func(o *member, v *view) {
			fights = fights || o.id == a.character && a.idle < angerPersistence && !v.dead
		})
		if fights {
			return false
		}
	}
	return false
}

// calmMobs has the monsters of a channel forget old hits, and sorts whom they are angry at.
// Port of runAggroUpdate and runSortLeadingCharactersAggro.
func (srv *Server) calmMobs(ch *world.Channel) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for key, f := range srv.fields {
		if key.world != ch.WorldID() || key.channel != ch.ID() {
			continue
		}
		for _, m := range f.mobs {
			if len(m.anger) == 0 {
				continue
			}
			m.anger = slices.DeleteFunc(m.anger, (*anger).expire)
			if len(m.anger) == 0 && !m.info.Boss {
				m.angry = false
			}
			slices.SortStableFunc(m.anger, func(a, b *anger) int { return int(max(-1, min(1, b.total-a.total))) })
		}
	}
}

// expire passes an interval, and reports whether nothing is left.
// Port of expiredAfterUpdateEntryDamage.
func (a *anger) expire() bool {
	a.idle++
	if a.left--; a.left > 0 {
		return false
	}
	a.expired++
	a.wait()
	if a.hits--; a.hits < 1 {
		return true
	}
	a.total = int64(a.average) * int64(a.hits)
	return false
}
