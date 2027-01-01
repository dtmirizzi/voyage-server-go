package channel

import (
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Pink Bean's guardians: five waves of them, from one to all five. Each wave has a monster
// of its own that stands for all of it: out of sight, with the HP bar, it loses what they
// lose. With the last wave gone the thunder strikes, an item for the reactor in the middle.
//
// Port of server/life/PinkBeanFight.java.

var _ script.PinkBeanHost = (*liveMap)(nil)

const (
	pinkBeanShell   = 8820000
	pinkBeanThunder = 4001193
	thunderReactor  = 2708000
	statueTime      = 500 * time.Millisecond // the last one down has turned to stone by then
)

var pinkBeanWaves = []struct {
	whole              int32
	guardians, statues []int32
}{
	{8820010, []int32{8820003}, []int32{8820019, 8820021, 8820022, 8820023}},
	{8820011, []int32{8820003, 8820004}, []int32{8820019, 8820026, 8820027}},
	{8820012, []int32{8820003, 8820004, 8820005}, []int32{8820019, 8820027}},
	{8820013, []int32{8820003, 8820004, 8820005, 8820006}, []int32{8820019}},
	{8820014, []int32{8820002, 8820015, 8820016, 8820017, 8820018}, nil},
}

// pinkBeanFight is guarded by Server.mu.
type pinkBeanFight struct {
	l              *liveMap
	at             packet.Point
	whole          *mob
	wave, standing int
	over           bool
	timer          *time.Timer
}

// NewPinkBeanFight is the constructor of PinkBeanFight.java.
func (l *liveMap) NewPinkBeanFight(at script.Point) script.PinkBeanFight {
	return &pinkBeanFight{l: l, at: packet.Point{X: at.X, Y: at.Y}, wave: -1}
}

func (b *pinkBeanFight) spawn(srv *Server, f *field, id int32, set func(*mob)) *mob {
	m := srv.scriptMob(f, id, b.at)
	if set != nil {
		set(m)
	}
	if f.add(m) {
		srv.showNewMob(f, m)
	}
	return m
}

// Start is start.
func (b *pinkBeanFight) Start() {
	b.l.locked(func(srv *Server, f *field) {
		if b.wave >= 0 {
			return
		}
		b.spawn(srv, f, pinkBeanShell, func(m *mob) { m.noDrops, m.hpHeld = true, true }) // hits do nothing to him
		b.next(srv, f)
	})
}

// Stop is stop: no more waves.
func (b *pinkBeanFight) Stop() {
	b.l.locked(func(*Server, *field) {
		b.over = true
		if b.timer != nil {
			b.timer.Stop()
		}
	})
}

// next is nextWave.
func (b *pinkBeanFight) next(srv *Server, f *field) {
	if b.over {
		return
	}
	// the statues of the wave go, and what stood for it
	for _, m := range slices.Clone(f.mobs) {
		if m.id >= 8820019 && m.id <= 8820027 || m == b.whole {
			m.hurtBy = nil
			srv.removeMob(f, m)
		}
	}
	b.whole = nil
	if b.wave++; b.wave >= len(pinkBeanWaves) {
		b.strike(srv, f)
		return
	}
	now := pinkBeanWaves[b.wave]
	b.whole = b.spawn(srv, f, now.whole, func(m *mob) { m.hpHeld = true })
	for _, id := range now.statues {
		b.spawn(srv, f, id, nil)
	}
	b.standing = len(now.guardians)
	for _, id := range now.guardians {
		b.spawn(srv, f, id, func(m *mob) { m.guard = b })
	}
}

// damaged is monsterDamaged of a guardian: the wave's monster takes it too, and stays
// alive. srv.mu must be held.
func (b *pinkBeanFight) damaged(srv *Server, f *field, from *Player, damage int32) {
	if b.whole != nil && b.whole.hp > 1 {
		b.whole.hp -= min(damage, b.whole.hp-1)
		b.whole.addHurt(from.Char.ID, int64(damage))
		srv.showBossHP(f, b.whole)
	}
}

// healed is monsterHealed. srv.mu must be held.
func (b *pinkBeanFight) healed(healed int32) {
	if b.whole != nil && b.whole.hp > 0 {
		b.whole.hp += healed
	}
}

// down is monsterKilled of a guardian. srv.mu must be held.
func (b *pinkBeanFight) down(srv *Server, dies time.Duration) {
	if b.standing--; b.standing == 0 && !b.over {
		b.timer = srv.after(dies+statueTime, func() { b.l.locked(b.next) })
	}
}

func (b *pinkBeanFight) strike(srv *Server, f *field) {
	i := slices.IndexFunc(f.reactors, func(r *reactor) bool { return r.id == thunderReactor })
	var dropper *member
	srv.onField(f.key, func(o *member, _ *view) {
		if dropper == nil {
			dropper = o
		}
	})
	if i < 0 || dropper == nil {
		return
	}
	at := f.reactors[i].at
	d := newDrop(character.NewItem(pinkBeanThunder, 0, 1), 0, dropper.id, srv.now())
	srv.addDrop(f, d, at, 0)
	srv.feedReactors(f, d)
}
