package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/script"
)

// PinkBeanFight.java: the wave's monster takes what the guardians do, and the next wave
// comes when they are down.
func TestPinkBeanFight(t *testing.T) {
	const where = 270050100
	ts, _, _, later := eventWorld(t, where)
	var l *liveMap
	ts.change(t, 200, func(p *Player) { l = p.session.liveMap(p.field()) })
	host, ok := any(l).(script.PinkBeanHost)
	if !ok {
		t.Fatal("no fight on this map")
	}
	fight := host.NewPinkBeanFight(script.Point{X: 5, Y: -42})
	fight.Start()
	fight.Start() // it is on already
	count := func(id int32) (n int, one *mob) {
		l.locked(func(_ *Server, f *field) {
			for _, mob := range f.mobs {
				if mob.id == id {
					n, one = n+1, mob
				}
			}
		})
		return n, one
	}
	for _, id := range []int32{pinkBeanShell, 8820010, 8820003, 8820019, 8820023} {
		if n, _ := count(id); n != 1 {
			t.Fatalf("%d of %d", n, id)
		}
	}
	_, whole := count(8820010)
	_, guardian := count(8820003)
	ts.change(t, 200, func(p *Player) {
		var full, after int32
		l.locked(func(srv *Server, f *field) {
			full = whole.hp
			srv.hurtMob(f, guardian, p, 10, 0)
			after = whole.hp
			guardian.hp -= 5
			srv.healMob(f, guardian, 5, 0)
		})
		if full-after != 10 || whole.hp != after+5 {
			t.Errorf("the wave's monster has %d, then %d, then %d", full, after, whole.hp)
		}
		l.locked(func(srv *Server, f *field) { srv.hurtMob(f, guardian, p, guardian.hp, 0) })
	})
	later.ring(guardian.info.DeathTime + statueTime)
	if n, _ := count(8820011); n != 1 {
		t.Error("no second wave")
	}
	if n, _ := count(8820010); n != 0 {
		t.Error("the first wave's monster stayed")
	}
	fight.Stop()
}
