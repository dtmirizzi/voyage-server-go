package channel

import (
	"encoding/hex"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// GuildBoss.java: the healer sinks, heals the boss from the bottom, and the pulley draws it
// up to the top, from where it sinks again.
func TestGuildBossHealer(t *testing.T) {
	t.Parallel()
	const where = 990000900
	m := newMobMap(where)
	m.m.Healer = &gamemap.Healer{Top: 0, Bottom: 20, Fall: 15, Rise: 25, HealMin: 30, HealMax: 30}
	later := &alarms{}
	ts := startServer(t, storeOn(where, nil), mobMaps{where: m}, newFightData(), func(srv *Server) { srv.after = later.after })
	evan, _ := ts.enter(t, 20, 200)
	boss := &mob{id: 100100, info: MobInfo{HP: 1000}}
	healer := onSession(t, ts, 200, func(s *session) *liveMap {
		l := s.liveMap(s.player.field())
		var host script.GuildBossMap = l
		if !host.HasGuildBoss() {
			t.Error("no healer")
		}
		s.handlePulleyHit() // nothing hangs yet
		l.locked(func(_ *Server, f *field) { f.add(boss) })
		host.StartGuildBoss(boss.oid)
		return l
	})
	height := func() (y int, pulled bool, hp int32) {
		healer.locked(func(_ *Server, f *field) { y, pulled, hp = f.boss.y, f.boss.pulled, boss.hp })
		return
	}
	move := func() { later.ring(guildBossStep) }
	evan.receiveAll(quietPeriod)
	move()
	contains(t, received(evan), hex.EncodeToString(healerMoved(15).Bytes()), "it sinks")
	move()
	if y, _, _ := height(); y != 20 {
		t.Errorf("at %d", y)
	}
	healer.locked(func(_ *Server, f *field) { boss.hp, f.boss.healed = 500, testNow.Add(-guildBossHeal) })
	move()
	move() // too soon for another
	if _, _, hp := height(); hp != 530 {
		t.Errorf("healed to %d", hp)
	}
	onSession(t, ts, 200, func(s *session) bool {
		s.handlePulleyHit()
		s.showGuildBoss()
		return true
	})
	if _, pulled, _ := height(); !pulled {
		t.Fatal("not pulled")
	}
	move()
	if y, _, _ := height(); y != 0 {
		t.Errorf("drawn up to %d", y)
	}
	if _, pulled, _ := height(); pulled {
		t.Error("still pulled at the top")
	}
	healer.locked(func(_ *Server, f *field) { boss.hp = 0 })
	move()
	healer.locked(func(_ *Server, f *field) {
		if f.boss.boss != nil {
			t.Error("still going without a boss")
		}
	})
}
