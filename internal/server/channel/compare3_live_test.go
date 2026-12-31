package channel

import (
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Character.java playerDead returns on a carnival's map whether or not a match is on.
func TestCarnivalDeathWithoutMatch(t *testing.T) {
	t.Parallel()
	p := newPQServer(t, cpqField, cpqMaps(), nil, func(pl *Player) { pl.Char.Level, pl.Char.Exp = 40, 1000 })
	onSession(t, p.testServer, 200, func(s *session) bool { s.onPlayerDead(); return true })
	wantPacket(t, p.got(200), le16(int(opcodes.Send_MONSTER_CARNIVAL_DIED))+"00"+mapleString("Evan")+"00", "the death")
	p.change(t, 200, func(p *Player) {
		if p.Char.Exp != 1000 {
			t.Errorf("%d EXP", p.Char.Exp)
		}
	})
}

// MapleMap.java getRandomSP notes the first place only.
func TestCarnivalSpawnPlaces(t *testing.T) {
	c := &carnival{}
	places := pointsAt(1, 2, 3)
	for i, want := range []int{1, 2, 2, 2} {
		if got, ok := c.spawnPlace(places); !ok || got.X != want {
			t.Errorf("summon %d at %v", i, got)
		}
	}
	if _, ok := c.spawnPlace(places[:1]); ok {
		t.Error("Java finds no other place")
	}
}

// Expedition.java ban, removeMember, monsterKilled and finishRegistration.
func TestExpeditionRemovalsAndLog(t *testing.T) {
	t.Parallel()
	p := newPQServer(t, 980010100, map[int32]string{980010100: pqMap("", ""), ariantLobbyMap: pqMap("", "")}, nil, nil)
	var e *script.Expedition
	p.do(t, 200, func(n *npcTalk) {
		if got := n.CreateExpedition("ARIANT", false, 0, 0); got != 0 {
			t.Fatalf("created %d", got)
		}
		e = n.Expedition("ARIANT")
	})
	p.do(t, 210, func(n *npcTalk) { e.Add(n.client) })
	p.clients[200].receiveAll(quietPeriod)
	p.clients[210].receiveAll(quietPeriod)

	if !e.Remove(210) || e.Remove(210) {
		t.Error("removed once")
	}
	wantPacket(t, p.got(200), hexOf("[Expedition] Spouse has left the expedition."), "the others")
	wantPacket(t, p.got(210), hexOf("You have left this expedition."), "who left")

	p.do(t, 210, func(n *npcTalk) { e.Add(n.client) })
	e.Ban(210)
	p.waitMap(t, 210, ariantLobbyMap) // a banned player of an Ariant expedition

	p.clients[200].receiveAll(quietPeriod)
	e.FinishRegistration()
	if got := p.got(200); strings.Contains(got, hexOf("has started")) {
		t.Error("finishing the registration starts nothing")
	}
	e.BossKilled(8800000)
	e.BossKilled(100100)
	all := &p.expeditions
	all.mu.Lock()
	for _, x := range all.all {
		if x.registering || len(x.bossLog) != 1 || !strings.HasPrefix(x.bossLog[0], ">MISSINGNO was killed after ") {
			t.Errorf("registering %v, log %q", x.registering, x.bossLog)
		}
	}
	all.mu.Unlock()
	e.Withdraw()
	p.do(t, 200, func(n *npcTalk) {
		if n.Expedition("ARIANT") != nil {
			t.Error("still on the channel")
		}
	})
}

// ExpeditionBossLog.java: the attempts of a day, and their reset.
func TestExpeditionDailyAttempts(t *testing.T) {
	t.Parallel()
	d := tables{t, freshDB(t)}
	srv := d.server()
	if !srv.attemptBoss(7, "ZAKUM", true) || !srv.attemptBoss(7, "ZAKUM", true) || !srv.attemptBoss(7, "ZAKUM", true) {
		t.Error("limited while switched off")
	}
	d.want("SELECT COUNT(*) FROM bosslog_daily", 0)
	game := *srv.cfg.game()
	game.DailyExpeditions = true
	srv.cfg.Game = &game
	for i, want := range []bool{true, true, false} {
		if got := srv.attemptBoss(7, "ZAKUM", true); got != want {
			t.Errorf("attempt %d: %v", i, got)
		}
	}
	if !srv.attemptBoss(7, "PINKBEAN", false) || !srv.attemptBoss(7, "BALROG_EASY", true) {
		t.Error("one that is not limited was")
	}
	d.want("SELECT COUNT(*) FROM bosslog_daily", 2)

	d.add("UPDATE bosslog_daily SET attempttime = ?", time.Now().Add(-48*time.Hour))
	srv.resetBossLogs(t.Context())
	d.want("SELECT COUNT(*) FROM bosslog_daily", 0)

	afternoon := time.Date(2026, 3, 14, 21, 45, 30, 0, time.UTC)
	if got := bossLogCut(afternoon); got.Hour() != 12 || got.Minute() != 0 {
		t.Errorf("cut at %v", got) // Java's Calendar.HOUR leaves it in the afternoon
	}
}

func pointsAt(xs ...int) (all []data.Point) {
	for _, x := range xs {
		all = append(all, data.Point{X: x})
	}
	return all
}
