package channel

// What the monsters of an event instance's maps tell their event.
// Port of the calls of EventInstanceManager.java in server/maps/MapleMap.java and
// server/life/Monster.java.

import (
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/script"
)

// attachInstance makes the monsters of an instance's field the event's. It does nothing
// for the channel's own fields, or a second time.
func (srv *Server) attachInstance(key fieldKey) {
	if key.instance == 0 {
		return
	}
	in, ce := srv.instance(key.instance), srv.eventsOf(key.world, key.channel)
	if in == nil || ce == nil {
		return
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f := srv.fields[key]
	if f == nil || f.event != nil {
		return
	}
	f.event, f.events = in, ce
	for _, m := range f.mobs {
		if !m.info.Friendly {
			in.RegisterMonster(m)
		}
	}
}

// addMob puts a new monster on a map and shows it, if the map is not full. srv.mu must be
// held.
func (srv *Server) addMob(f *field, m *mob) {
	if f.add(m) {
		srv.showNewMob(f, m)
	}
}

// eventHears returns a function that has the event of a field hear of one of its monsters,
// to be called without srv.mu, or nil if the field is of no event. srv.mu must be held.
func (srv *Server) eventHears(f *field, m *mob, hear func(*script.Manager, *script.EventInstance, script.EventMob)) func() {
	game, ok := srv.data.(*NPCs)
	if f.event == nil || !ok {
		return nil
	}
	in := f.event
	// the map may have to be loaded, which takes srv.mu, so it is added afterwards
	mob := script.EventMob{Key: m, OID: m.oid, ID: m.id, Level: m.info.Level, Position: script.Point{X: m.at.X, Y: m.at.Y}}
	ce, key := f.events, f.key
	return func() {
		mob.Map = ce.liveMap(key)
		hear(game.scripts, in, mob)
	}
}

// eventMonsterGone is what an event hears of a monster that has died, p having killed it
// or nil for no one. srv.mu must be held.
// Port of the monsterKilled of server/life/Monster.java distributeExperience, and of the
// listener in EventInstanceManager.java registerMonster.
func (srv *Server) eventMonsterGone(f *field, m *mob, p *Player) func() {
	var killer *script.Client
	if p != nil && f.events != nil {
		killer = p.member.session.eventClient(p.member)
	}
	friendly, id := m.info.Friendly, m.id
	return srv.eventHears(f, m, func(scripts *script.Manager, in *script.EventInstance, mob script.EventMob) {
		if killer != nil {
			scripts.KilledBy(in, killer, id)
		}
		if friendly {
			scripts.FriendlyKilled(in, mob, killer != nil)
		} else {
			scripts.MonsterKilled(in, mob, killer != nil)
		}
	})
}

// takeMob is removeMob without telling the event, which is left to the returned function,
// nil if there is none to tell. srv.mu must be held.
func (srv *Server) takeMob(f *field, m *mob) (hear func()) {
	hear = srv.eventMonsterGone(f, m, nil)
	f.take(m, srv.now())
	w := killMob(m.oid, 1)
	srv.onField(f.key, func(o *member, _ *view) { o.send(w) })
	m.release()
	return hear
}

// The monsters that players protect drop things for them every so often.

// Port of constants/id/MobId.java.
const (
	watchHog        = 9300102
	moonBunny       = 9300061
	tylus           = 9300093
	snowmanEasy     = 9400322
	snowmanMedium   = 9400327
	snowmanHard     = 9400332
	leftAloneEvery  = 250 * time.Millisecond
	leftAloneFactor = 10 // the Moon Bunny's period is this many times too long
)

// dropsForFriends has a monster start to drop things, if it is one that does.
// srv.mu must be held. Port of the drop periods in server/maps/MapleMap.java spawnMonster
// and of dropFromFriendlyMonster and dropWhileLeftAlone in server/life/Monster.java.
func (srv *Server) dropsForFriends(f *field, m *mob) {
	period := m.info.DropPeriod
	if period <= 0 || !slices.Contains([]int32{watchHog, moonBunny, tylus, snowmanEasy, snowmanMedium, snowmanHard}, m.id) {
		return
	}
	every := period
	if m.id == moonBunny {
		period, every = period/leftAloneFactor, leftAloneEvery
		m.dropEvery, m.nextDrop = period, srv.now().Add(period)
	}
	var tick func()
	tick = func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if !slices.Contains(f.mobs, m) || srv.fields[f.key] != f {
			return
		}
		if now := srv.now(); m.dropEvery == 0 || !now.Before(m.nextDrop) {
			m.nextDrop = now.Add(m.dropEvery)
			srv.dropForFriends(f, m)
		}
		srv.after(every, tick)
	}
	srv.after(every, tick)
}

// dropForFriends has the first player on the map find something by the monster.
// Port of Monster.java dropFriendlyItem. srv.mu must be held.
func (srv *Server) dropForFriends(f *field, m *mob) {
	var first *member
	srv.onField(f.key, func(o *member, _ *view) {
		if first == nil {
			first = o
		}
	})
	if first == nil {
		return
	}
	hear := srv.eventHears(f, m, func(scripts *script.Manager, in *script.EventInstance, mob script.EventMob) {
		scripts.FriendlyItemDrop(in, mob)
	})
	first.session.post(func(p *Player) {
		if hear != nil {
			p.session.eventHook(hear)
		}
		srv.mu.Lock()
		l := srv.lootOf(f, m, p, 0)
		srv.mu.Unlock()
		l.drop(p)
	})
}
