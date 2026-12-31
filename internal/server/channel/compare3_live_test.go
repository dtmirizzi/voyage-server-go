package channel

import (
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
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
	for range 3 {
		if !srv.attemptBoss(7, "ZAKUM", true) {
			t.Error("limited while switched off")
		}
	}
	d.want("SELECT COUNT(*) FROM bosslog_daily", 0)
	game := *srv.cfg.game()
	game.UseDailyExpeditions = true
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

// ExpeditionBossLog.java attemptBoss(cid, bossName): the visits start again 24 hours after
// the first of them, and the daily reset leaves them be.
func TestBossVisits(t *testing.T) {
	t.Parallel()
	d := tables{t, freshDB(t)}
	srv := d.server()
	talk := &npcTalk{s: &session{srv: srv}}
	for i, want := range []bool{true, true, false} {
		if got := talk.AttemptBossByName(7, "PAPULATUS"); got != want {
			t.Errorf("visit %d: %v", i, got)
		}
	}
	if !talk.AttemptBossByName(7, "SHOWA") || talk.AttemptBossByName(7, "SHOWA") || !talk.AttemptBossByName(7, "NOBODY") {
		t.Error("the Showa boss once a day, an unknown one always")
	}
	srv.resetBossLogs(t.Context())
	d.want("SELECT COUNT(*) FROM bosslog_daily", 3)
	d.add("UPDATE bosslog_daily SET attempttime = NOW() - INTERVAL 25 HOUR ORDER BY bosstype LIMIT 1")
	if n := talk.BossAttempts(7, "PAPULATUS"); n != 2 {
		t.Errorf("%d tries", n)
	}
	if !talk.AttemptBossByName(7, "PAPULATUS") || talk.BossAttempts(7, "PAPULATUS") != 1 {
		t.Error("a day after the first visit they start again")
	}
}

// Character.java forceChangeMap: who is taken to a player in an event is in it, on its copy
// of the map, and is not put through playerEntry.
func TestForceChangeMapJoinsTheInstance(t *testing.T) {
	ts, em, logs := eventServer(t)
	ts.enter(t, 20, 200)
	in := startTestEvent(t, ts, em, logs, true)
	number := onSession(t, ts, 200, func(s *session) int32 { return s.player.instance })
	ts.enter(t, 21, 210)

	if err := onSession(t, ts, 210, func(s *session) error { return s.forceChangeMap(2, number, randomSpawnPoint) }); err != nil {
		t.Fatal(err)
	}
	got := onSession(t, ts, 210, func(s *session) *script.EventInstance { return s.eventInstance() })
	if n := onSession(t, ts, 210, func(s *session) int32 { return s.player.instance }); got != in || n != number || number == 0 {
		t.Errorf("instance %v on %d, want %d", got, n, number)
	}
	if property(em, "entry") != "1" || len(in.Players()) != 2 {
		t.Errorf("%s entries, %d players\n%s", property(em, "entry"), len(in.Players()), logs.String())
	}
	// To a map of the channel, the player keeps the event and leaves its maps.
	if err := onSession(t, ts, 210, func(s *session) error { return s.forceChangeMap(3, 0, randomSpawnPoint) }); err != nil {
		t.Fatal(err)
	}
	if got := onSession(t, ts, 210, func(s *session) bool { return s.eventInstance() == in && s.player.instance == 0 }); !got {
		t.Error("not on the channel's map in the event")
	}
}

// Character.java changeMap asks getWarpMap after changedMap: one who the event drops there
// goes to the channel's map.
func TestDroppedByChangedMapGoesToTheChannelMap(t *testing.T) {
	ts, em, logs := eventServerOf(t, strings.Replace(testEvent, `note("changed", mapid);`,
		`note("changed", mapid); if (mapid == 3) { eim.unregisterPlayer(player); }`, 1))
	ts.enter(t, 20, 200)
	startTestEvent(t, ts, em, logs, true)
	if err := onSession(t, ts, 200, func(s *session) error { return s.changeMap(3, randomSpawnPoint) }); err != nil {
		t.Fatal(err)
	}
	if !onSession(t, ts, 200, func(s *session) bool { return s.eventInstance() == nil && s.player.instance == 0 }) {
		t.Error("still in the event or on its map", logs.String())
	}
}

type goneMaps struct {
	mobMaps
	gone int32
}

func (m goneMaps) MapExists(id int32) bool { return id != m.gone }

// ChangeMapHandler.java: a client that can't show its map asks for Henesys.
func TestRescueFromARemovedMap(t *testing.T) {
	maps := goneMaps{mobMaps{3: newMobMap(3), henesys: newMobMap(henesys)}, 3}
	ts := startServer(t, storeOn(3, nil), maps, fakeData{}, nil)
	c, _ := ts.enter(t, 20, 200)
	onPlayer(t, ts, 200, func(p *Player) { p.mapLoaded = true })
	w := request(opcodes.Recv_CHANGE_MAP)
	w.WriteByteInt(0)
	w.WriteInt(henesys)
	w.WriteMapleString("")
	w.WriteZeroBytes(3)
	c.send(w)
	waitFor(t, func() bool { return ts.mapOf(t, 200) == henesys })
}

// UseCashItemHandler.java: the incubator takes the egg and itself and gives nothing, and
// a 530 card goes whatever its effect did.
func TestIncubator(t *testing.T) {
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(itemIncubator, 1, 1))
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(character.NewItem(4170000, 1, 1))
		}
	})
	ask2(p, req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(itemIncubator), int32(character.InventoryEtc), int32(1)))
	left := onSession(t, p.testServer, 200, func(s *session) int {
		return count(s.player, itemIncubator) + count(s.player, 4170000)
	})
	if left != 0 {
		t.Errorf("%d left", left)
	}
}

// RespawnTask.java updates the channel's maps only, not an event's copies.
func TestNoMPRecoveryOnEventMaps(t *testing.T) {
	ts, em, logs := eventServer(t)
	ts.enter(t, 20, 200)
	startTestEvent(t, ts, em, logs, true)
	ch := ts.eventsOf(0, 1).ch
	mp := onSession(t, ts, 200, func(s *session) int32 {
		s.srv.mu.Lock()
		m := s.srv.fields[s.player.field()].mobs[0]
		m.info.Level, m.info.MP, m.mp = 5, 100, 10
		s.srv.mu.Unlock()
		s.srv.updateFields(ch)
		s.srv.mu.Lock()
		defer s.srv.mu.Unlock()
		return m.mp
	})
	if mp != 10 {
		t.Errorf("MP %d", mp)
	}
}
