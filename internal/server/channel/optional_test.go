package channel

// What config.yaml ships switched off, switched on. The numbers are Java's.

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// optStore is a fake store that keeps what the optional features write.
type optStore struct {
	*fakeStore
	mu      sync.Mutex
	banned  map[int32]string
	entries map[string]int
	resets  []time.Time
	exp     []expLogRecord
}

func newOptStore(mapID int32, change func(*Player)) *optStore {
	return &optStore{fakeStore: storeOn(mapID, change), banned: map[int32]string{}, entries: map[string]int{}}
}

func (s *optStore) SetBanned(_ context.Context, account int32, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.banned[account] = reason
	return nil
}

func (s *optStore) ban(account int32) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.banned[account]
}

func (s *optStore) BossEntries(_ context.Context, _ int32, boss string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entries[boss], nil
}

func (s *optStore) AddBossEntry(_ context.Context, _ int32, boss string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[boss]++
	return nil
}

func (s *optStore) ResetBossEntries(_ context.Context, before time.Time, boss string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resets = append(s.resets, before)
	delete(s.entries, boss)
	return nil
}

func (s *optStore) SaveExpLog(_ context.Context, records []expLogRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.exp = append(s.exp, records...)
	return nil
}

// optServer is a server with options of config.yaml changed, with Evan and Spouse on it.
func optServer(t *testing.T, store *optStore, maps Maps, data GameData, tune func(*config.ServerConfig)) (
	ts *testServer, evan, spouse *testClient,
) {
	t.Helper()
	ts = startServer(t, store, maps, data, func(srv *Server) { setGame(srv, tune) })
	evan, _ = ts.enter(t, 20, 200)
	spouse, _ = ts.enter(t, 21, 210)
	evan.receiveAll(quietPeriod)
	return ts, evan, spouse
}

func lawnMaps() mobMaps {
	m := newMobMap(1, snail(10, 0))
	m.m.Recovery = 1
	return mobMaps{1: m, 2: newMobMap(2)}
}

// disarm takes everything a character wears, so that its limits are those of its stats.
func disarm(p *Player) {
	worn := p.Char.Inventory(character.InventoryEquipped)
	for _, it := range slices.Clone(worn.Items()) {
		_ = worn.RemoveItem(it.Position, it.Quantity, false)
	}
}

func mustHear(t *testing.T, who string, c *testClient, want ...string) {
	t.Helper()
	all := received(c)
	for _, w := range want {
		if !strings.Contains(all, w) {
			t.Errorf("%s: got %s, want %s", who, all, w)
		}
	}
}

func TestLevelRates(t *testing.T) {
	ts, _, _ := optServer(t, newOptStore(1, nil), lawnMaps(), fakeData{}, func(g *config.ServerConfig) { g.UseAddRatesByLevel = true })
	for _, c := range []struct {
		level            int32
		exp, meso, drops int32
	}{{1, 1, 1, 1}, {45, 3, 6, 3}, {200, 144, 66, 11}, {999, 610, 105, 14}} {
		got := onSession(t, ts, 200, func(s *session) [3]int32 {
			s.player.Char.Level = c.level
			exp, meso, drops := s.levelRates()
			return [3]int32{exp, meso, drops}
		})
		if got != [3]int32{c.exp, c.meso, c.drops} {
			t.Errorf("level %d: %v", c.level, got)
		}
	}
}

func TestScrollOptions(t *testing.T) {
	ts, _, _ := optServer(t, newOptStore(1, nil), lawnMaps(), fakeData{}, func(g *config.ServerConfig) {
		g.ScrollChanceRolls, g.ChaosStatRange, g.ChaosStatRolls, g.UseEnhancedChaos = 2, 3, 4, true
	})
	// Two rolls at 50% succeed 3 times in 4.
	passed := onSession(t, ts, 200, func(s *session) (n int) {
		for range 4000 {
			if s.scrollSucceeds(50) {
				n++
			}
		}
		return n
	})
	if passed < 2850 || passed > 3150 {
		t.Errorf("%d of 4000 passed", passed)
	}
	onSession(t, ts, 200, func(s *session) bool {
		for range 200 {
			e := &character.Equip{Str: 10, WAtk: 20}
			s.chaosStats(e)
			if e.Str < 10 || e.WAtk < 20 || e.Str > 10+4*3 || e.Dex != 0 {
				t.Errorf("enhanced chaos gave %+v", *e)
				break
			}
		}
		return true
	})
}

func TestQuestPoints(t *testing.T) {
	ts, _, _ := optServer(t, newOptStore(1, nil), lawnMaps(), fakeData{}, func(g *config.ServerConfig) {
		g.QuestPointRequirement, g.QuestPointPerQuest, g.QuestPointPerEventClear = 3, 1, 7
	})
	got := onSession(t, ts, 200, func(s *session) [2]int32 {
		fame := s.player.Char.Fame
		talk := s.npcTalk()
		talk.EventCleared()       // 7 points: 2 fame and 1 over
		talk.questPointsFor(2338) // exploitable: nothing
		return [2]int32{s.player.Char.Fame - fame, s.player.Char.QuestFame}
	})
	if got != [2]int32{2, 1} {
		t.Errorf("fame and points %v, want [2 1]", got)
	}
}

func TestChairInterval(t *testing.T) {
	// As client/Character.java getChairTaskIntervalRate works them out, multiplier 10, 21 s.
	for _, c := range []struct{ maxHP, maxMP, every, hp, mp int32 }{
		{50, 5, 3780, 9, 1}, {1000, 500, 3906, 186, 93}, {500, 3000, 4052, 97, 579}, {30000, 30000, 1684, 2406, 2406},
	} {
		every, hp, mp := chairInterval(c.maxHP, c.maxMP, 10, 21)
		if every != time.Duration(c.every)*time.Millisecond || hp != c.hp || mp != c.mp {
			t.Errorf("%d/%d: %v %d %d", c.maxHP, c.maxMP, every, hp, mp)
		}
	}
}

func TestExpLog(t *testing.T) {
	for _, on := range []bool{false, true} {
		store := newOptStore(1, nil)
		ts, _, _ := optServer(t, store, lawnMaps(), fakeData{}, func(g *config.ServerConfig) { g.UseExpGainLog = on })
		onSession(t, ts, 200, func(s *session) bool { s.npcTalk().gainExp(5); return true })
		ts.flushExpLog(context.Background())
		store.mu.Lock()
		records := slices.Clone(store.exp)
		store.mu.Unlock()
		switch {
		case !on && len(records) != 0:
			t.Errorf("logged while off: %v", records)
		case on && (len(records) != 1 || records[0].gained != 5 || records[0].character != 200 || records[0].coupon != 1):
			t.Errorf("records %+v", records)
		}
	}
}

func TestBossEntries(t *testing.T) {
	store := newOptStore(1, nil)
	ts, _, _ := optServer(t, store, lawnMaps(), fakeData{}, func(g *config.ServerConfig) { g.UseDailyExpeditions = true })
	// Two a day for Zakum, one for Pink Bean, and no limit for who is not listed.
	for i, want := range []bool{true, true, false} {
		if got := ts.attemptBoss(200, "ZAKUM", true); got != want {
			t.Errorf("Zakum attempt %d: %v", i+1, got)
		}
	}
	if !ts.attemptBoss(200, "PINKBEAN", false) || !ts.attemptBoss(200, "PINKBEAN", true) || ts.attemptBoss(200, "PINKBEAN", false) {
		t.Error("Pink Bean is fought once a day")
	}
	if !ts.attemptBoss(200, "BALROG_NORMAL", true) {
		t.Error("Balrog has no limit")
	}
	ts.resetBossLog(context.Background())
	store.mu.Lock()
	resets := slices.Clone(store.resets)
	store.mu.Unlock()
	now := ts.gameTime()
	from := time.Date(now.Year(), now.Month(), now.Day(), now.Hour()/12*12, 0, 0, 0, now.Location())
	// once as the server started, and once now
	if len(resets) != 2*len(bossEntries) || !resets[len(resets)-1].Equal(from) {
		t.Errorf("reset until %v, want %v", resets, from)
	}
	if !ts.attemptBoss(200, "ZAKUM", false) {
		t.Error("still no attempt after the reset")
	}
	setGame(ts.Server, func(g *config.ServerConfig) { g.UseDailyExpeditions = false })
	store.mu.Lock()
	store.entries["ZAKUM"] = 9
	store.mu.Unlock()
	if !ts.attemptBoss(200, "ZAKUM", true) {
		t.Error("limited while off")
	}
}

func TestMapOwnership(t *testing.T) {
	ts, evan, spouse := optServer(t, newOptStore(1, nil), lawnMaps(), fakeData{}, func(g *config.ServerConfig) {
		g.UseMapOwnership = true
	})
	say := func(c *testClient) { c.send(generalChatRequest("@mylawn", 0)) }
	say(evan)
	mustHear(t, "claim", evan, pinkText("You have leased this lawn for a while, until you leave here or after 1 minute of inactivity."))
	say(spouse)
	mustHear(t, "second claim", spouse, pinkText("This lawn has already been leased by a player."))
	evan.receiveAll(quietPeriod)

	spouse.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob, []int32{3}}))
	mustHear(t, "warning", spouse, typed("Get off my lawn!!"))
	ts.fieldOf(t, 1, func(f *field) {
		if f.mobs[0].hp != f.mobs[0].info.HP {
			t.Errorf("another's monster was hurt: %d", f.mobs[0].hp)
		}
		f.lawnSeen = testNow.Add(-61 * time.Second)
	})
	evan.receiveAll(quietPeriod)
	ts.expireLawns(context.Background())
	mustHear(t, "idle", evan, pinkText("This lawn is now free real estate."))
	spouse.receiveAll(quietPeriod)

	say(evan)
	evan.receiveAll(quietPeriod)
	say(evan)
	mustHear(t, "give up", evan, pinkText("This lawn is now free real estate."))
}

func TestFishing(t *testing.T) {
	const pier = 120010000
	for _, on := range []bool{false, true} {
		store := newOptStore(pier, func(p *Player) { p.Char.Level, p.Char.Meso = 30, 100000 })
		maps := mobMaps{pier: newMobMap(pier)}
		ts, evan, _ := optServer(t, store, maps, questGame(t, t.TempDir()), func(g *config.ServerConfig) { g.UseFishing = on })
		onSession(t, ts, 200, func(s *session) bool {
			s.player.Position.Y, s.player.misc.chair = 100, fishingChair
			return true
		})
		evan.send(req(opcodes.Recv_MESO_DROP, 0, int32(50000)))
		evan.receiveAll(quietPeriod)
		ts.fishers.mu.Lock()
		bait := ts.fishers.bait[0][200]
		ts.fishers.mu.Unlock()
		if on != (bait == 50000) {
			t.Fatalf("on %v: bait %d", on, bait)
		}
		if !on {
			continue
		}
		ts.fieldOf(t, pier, func(f *field) {
			if len(f.drops) != 0 {
				t.Errorf("the bait lies there: %d drops", len(f.drops))
			}
		})
		rate := ts.ch.World().Rates().Meso
		fish := func(year, clock float64) int32 {
			return onSession(t, ts, 200, func(s *session) int32 {
				before := s.player.Char.Meso
				s.doFishing(100, year, clock)
				return s.player.Char.Meso - before
			})
		}
		if got := fish(0, 0); got != 0 {
			t.Errorf("caught %d mesos on a bad day", got)
		}
		mustHear(t, "fail", evan, typed(fishingFailed))
		// int(1400*random+1201)*rate + 15*level/5
		if got := fish(100, 100); got < 1201*int32(rate)+90 || got > 2600*int32(rate)+90 {
			t.Errorf("caught %d mesos", got)
		}
		mustHear(t, "catch", evan, typed(fishingCaught), typed(" mesos."))
		onSession(t, ts, 200, func(s *session) bool { s.player.Char.Level = 29; s.doFishing(100, 100, 100); return true })
		mustHear(t, "too low", evan, pinkText("You must be above level 30 to fish!"))
	}
}

func TestAutobanHealing(t *testing.T) {
	for _, on := range []bool{false, true} {
		store := newOptStore(1, nil)
		_, evan, _ := optServer(t, store, lawnMaps(), fakeData{}, func(g *config.ServerConfig) { g.UseAutoban = on })
		evan.send(req(opcodes.Recv_HEAL_OVER_TIME, 0, 0, int16(500), int16(0), int8(0)))
		got := received(evan)
		police := typed("You have been blocked by the#b Voyage-Server Police for HACK reason.#k")
		switch reason := store.ban(20); {
		case !on && (reason != "" || strings.Contains(got, police)):
			t.Errorf("banned while off: %q", reason)
		case on && (reason != "Autobanned for (HIGH_HP_HEALING: Healing: 500; Max is 115.)" || !strings.Contains(got, police)):
			t.Errorf("reason %q, got %s", reason, got)
		}
	}
}

func TestAutobanPointsAndSpam(t *testing.T) {
	store := newOptStore(1, nil)
	ts, evan, _ := optServer(t, store, lawnMaps(), fakeData{}, func(g *config.ServerConfig) { g.UseAutoban = true })
	// FAST_HP_HEALING bans at 15 points.
	banned := onSession(t, ts, 200, func(s *session) [2]bool {
		for range 14 {
			s.autobanPoint(abFastHPHealing, "Fast hp healing")
		}
		before := s.player.autoban.banned
		s.autobanPoint(abFastHPHealing, "Fast hp healing")
		return [2]bool{before, s.player.autoban.banned}
	})
	if banned != [2]bool{false, true} || store.ban(20) != "Fast hp healing" {
		t.Errorf("banned %v: %q", banned, store.ban(20))
	}
	evan.receiveAll(quietPeriod)
	// The fifth sort that says the same time hangs up.
	closed := onSession(t, ts, 210, func(s *session) (n int) {
		for n = 1; !s.setTimestamp(stampSort, 4); n++ {
		}
		return n
	})
	if closed != 5 {
		t.Errorf("hung up after %d", closed)
	}
}

func TestDamageAlerts(t *testing.T) {
	for _, on := range []bool{false, true} {
		store := newOptStore(1, nil)
		ts, evan, spouse := optServer(t, store, lawnMaps(), fakeData{}, func(g *config.ServerConfig) { g.UseAutoban = on })
		onSession(t, ts, 200, func(s *session) bool { disarm(s.player); return true })
		onSession(t, ts, 210, func(s *session) bool {
			s.player.Char.GMLevel = 3
			s.player.member.gmLevel.Store(3)
			return true
		})
		// Evan has no weapon and is no pirate, so calculateMaxBaseDamage is 1.
		evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob, []int32{99}}))
		got := received(spouse)
		want := typed(" caused DAMAGE_HACK DMG: 99 MaxDMG: 1 SID: 0 MobID: 100100 Map: ")
		if on != strings.Contains(got, want) {
			t.Errorf("on %v: the game master got %s", on, got)
		}
	}
}

func TestDamageLimits(t *testing.T) {
	ts, _, _ := optServer(t, newOptStore(1, nil), lawnMaps(), fakeData{}, func(*config.ServerConfig) {})
	got := onSession(t, ts, 200, func(s *session) [2]int64 {
		c := s.player.Char
		disarm(s.player)
		c.Job, c.Int = 200, 100
		effect := SkillEffect{MAtk: 10, Damage: 100, FixDamage: -1}
		// ceil((100*ceil(0.1)+100)/30) + ceil(100/200) = 8, times matk
		magic := s.newDamageCheck(&attack{kind: attackMagic, skill: 2001004, effect: &effect})
		fixed := SkillEffect{FixDamage: 40, Damage: 100}
		set := s.newDamageCheck(&attack{skill: 1000, effect: &fixed})
		return [2]int64{magic.most, set.most}
	})
	if got != [2]int64{80, 40} {
		t.Errorf("limits %v, want [80 40]", got)
	}
	marked := onSession(t, ts, 200, func(s *session) int32 {
		s.player.Char.Job = 410
		check := s.newDamageCheck(&attack{lines: 1})
		return check.blow(0, 50, mobSight{})
	})
	if marked != 50|math.MinInt32 {
		t.Errorf("a blow over the limit of a thief is critical: %d", marked)
	}
}

func TestRecallEvent(t *testing.T) {
	for _, on := range []bool{false, true} {
		ts, em, logs := eventServer(t, func(srv *Server) {
			setGame(srv, func(g *config.ServerConfig) { g.UseRecallEvent = on })
		})
		evan, _ := ts.enter(t, 20, 200)
		spouse, _ := ts.enter(t, 21, 210)
		in := startTestEvent(t, ts, em, logs, true)
		onSession(t, ts, 210, func(s *session) bool {
			in.Register(ts.eventsOf(0, 1).Adopt(s.npcTalk().client))
			return true
		})
		_ = evan.conn.Close()
		waitFor(t, func() bool { return ts.playerCount() == 1 })
		again, _ := ts.enter(t, 20, 200)
		back := onSession(t, ts, 200, (*session).eventInstance)
		if on != (back == in) {
			t.Errorf("on %v: back in the event: %v\n%s", on, back == in, logs.String())
		}
		_, _ = again, spouse
	}
}

func TestDebugOptions(t *testing.T) {
	ts, evan, _ := optServer(t, newOptStore(1, nil), lawnMaps(), fakeData{}, func(g *config.ServerConfig) {
		g.UseDebug, g.UseDebugShowPacket = true, true
	})
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob, []int32{3}}))
	mustHear(t, "a monster hit", evan, pinkText(fmt.Sprintf("Hitted MOB %d, OID %d", snail(10, 0).ID, firstMob)))
	_ = ts
}

// What a combo, a charge and the skill add to the most a blow does. The numbers are those
// of AbstractDealDamageHandler.java parseDamage.
func TestDamageBonuses(t *testing.T) {
	ts, _, _ := optServer(t, newOptStore(1, nil), lawnMaps(), fakeData{}, func(*config.ServerConfig) {})
	onSession(t, ts, 200, func(s *session) bool {
		p, c := s.player, s.player.Char
		orbs := func(n, skill int32) int64 {
			p.buffs = []*buff{{source: 1111002, stats: []statup{{buffCombo, n}}}}
			d := &damageCheck{s: s, a: &attack{skill: skill}, most: 1000}
			d.combo()
			return d.most
		}
		c.Job = 112
		c.Skills.Change(1111002, character.Skill{Level: 30, Expiration: -1})
		// over 6 orbs: floor(most*(damage+50)/100 + 0.20 + (orbs-5)*0.04), here without damage
		if got := orbs(7, 0); got != 500 {
			t.Errorf("7 orbs: %d", got)
		}
		// a finisher counts the orbs it spends
		for _, f := range []struct {
			orbs int32
			most int64
		}{{2, 500}, {3, 600}, {4, 770}, {5, 1000}, {6, 1250}} {
			if got := orbs(f.orbs, 1111003); got != f.most {
				t.Errorf("finisher with %d orbs: %d, want %d", f.orbs, got, f.most)
			}
		}
		p.buffs = []*buff{{source: 1221003, stats: []statup{{buffWkCharge, 20}}}}
		charged := func(seen mobSight, skill int32, element byte) int64 {
			d := &damageCheck{s: s, a: &attack{skill: skill, level: 1}, most: 1000, element: element}
			d.against(seen)
			return d.most
		}
		weak := map[byte]int{elemHoly: effectWeak}
		// 1.2 and 0.015 a level against what holy charge is strong on; unseen, half again
		if got := charged(mobSight{found: true, elements: weak}, 0, elemNeutral); got != 1500 {
			t.Errorf("holy charge: %d", got)
		}
		if got := charged(mobSight{}, 0, elemNeutral); got != 1500 {
			t.Errorf("unseen: %d", got)
		}
		p.buffs = nil
		if got := charged(mobSight{found: true, now: effectWeak}, 1000, elemFire); got != 1500 {
			t.Errorf("weak to the skill: %d", got)
		}
		c.Skills.Change(skillShadowWeb, character.Skill{Level: 10, Expiration: -1})
		if got := charged(mobSight{found: true, hp: 4000}, skillShadowWeb, elemNeutral); got != 100 {
			t.Errorf("shadow web: %d", got)
		}
		return true
	})
	for job, skill := range map[character.Job]int32{
		222: 2210001, 212: 2110001, 1211: 12110001, 2216: 22150000, 100: 0,
	} {
		if got := amplification(job); got != skill {
			t.Errorf("job %d amplifies with %d", job, got)
		}
	}
}

// FishingTask runs for everybody with bait out; a catch is mesos, exp or an item.
func TestFishingCatches(t *testing.T) {
	const pier = 120010000
	store := newOptStore(pier, func(p *Player) { p.Char.Level, p.Char.Meso = 30, 100000 })
	game := questGame(t, t.TempDir())
	var kind int32 // what a catch is: mesos or exp, in turn; the test data has none of the items
	game.random = func(n int32) int32 {
		if n == 3 {
			kind = (kind + 1) % 2
			return kind
		}
		return 0
	}
	ts, evan, _ := optServer(t, store, mobMaps{pier: newMobMap(pier)}, game,
		func(g *config.ServerConfig) { g.UseFishing, g.UseDebug = true, true })
	onSession(t, ts, 200, func(s *session) bool {
		s.player.Position.Y, s.player.misc.chair = 100, fishingChair
		return s.attemptCatchFish(1000)
	})
	ts.runFishing(context.Background())
	mustHear(t, "debug", evan, pinkText("----- FISHING RESULT -----"))
	gained := onSession(t, ts, 200, func(s *session) [2]bool {
		c := s.player.Char
		meso, exp, level := c.Meso, c.Exp, c.Level
		for range 40 {
			s.doFishing(math.MaxInt32, 0, 0) // bait enough to catch every time
		}
		return [2]bool{c.Meso > meso, c.Exp > exp || c.Level > level}
	})
	if gained != [2]bool{true, true} {
		t.Errorf("mesos %v, exp %v", gained[0], gained[1])
	}
}

// The rows that the optional features write.
func TestOptionalRows(t *testing.T) {
	db := openTestDB(t)
	account, id := addThrowaway(t, db)
	ctx := t.Context()
	cleanup := func(query string, arg int32) {
		t.Cleanup(func() { _, _ = db.sql.ExecContext(context.Background(), query, arg) })
	}
	cleanup("DELETE FROM bosslog_daily WHERE characterid = ?", id)
	cleanup("DELETE FROM characterexplogs WHERE charid = ?", id)

	if err := db.SetBanned(ctx, account, "why"); err != nil {
		t.Fatal(err)
	}
	var banned int
	var reason string
	if err := db.sql.QueryRowContext(ctx, "SELECT banned, banreason FROM accounts WHERE id = ?", account).Scan(&banned, &reason); err != nil || banned != 1 || reason != "why" {
		t.Errorf("banned %d, %q, %v", banned, reason, err)
	}
	if err := db.AddBossEntry(ctx, id, "ZAKUM"); err != nil {
		t.Fatal(err)
	}
	if n, err := db.BossEntries(ctx, id, "ZAKUM"); n != 1 || err != nil {
		t.Errorf("%d entries, %v", n, err)
	}
	// only those of the boss that are old enough go
	if err := db.ResetBossEntries(ctx, time.Now().Add(-48*time.Hour), "ZAKUM"); err != nil {
		t.Fatal(err)
	}
	if n, _ := db.BossEntries(ctx, id, "ZAKUM"); n != 1 {
		t.Errorf("a new entry went: %d", n)
	}
	if err := db.SaveExpLog(ctx, []expLogRecord{{1, 2, 3, 4, time.Now().UTC(), id}}); err != nil {
		t.Fatal(err)
	}
	var gained int64
	if err := db.sql.QueryRowContext(ctx, "SELECT gained_exp FROM characterexplogs WHERE charid = ?", id).Scan(&gained); err != nil || gained != 3 {
		t.Errorf("gained %d, %v", gained, err)
	}
}

// Chair Mastery heals on a map's seat, and shows the others, with USE_CHAIR_EXTRAHEAL on.
func TestChairHeal(t *testing.T) {
	maps := lawnMaps()
	maps[1].m.Seats = 2
	store := newOptStore(1, func(p *Player) {
		p.Char.Skills.Change(p.mapChair(), character.Skill{Level: 1, Expiration: -1})
		p.Char.HP, p.Char.MaxHP = 1, 500
	})
	ts, evan, spouse := optServer(t, store, maps, fakeData{}, func(g *config.ServerConfig) {
		g.UseChairExtraHeal, g.ChairExtraHealMaxDelay = true, 1
	})
	evan.send(req(opcodes.Recv_CANCEL_CHAIR, int16(1)))
	mustHear(t, "the seat", spouse, wire(foreignChairShown(200)))
	onSession(t, ts, 200, func(s *session) bool {
		b := &buff{source: s.player.mapChair(), timer: time.NewTimer(time.Hour)}
		s.player.buffs = append(s.player.buffs, b)
		s.healOnChair(b)
		return true
	})
	waitFor(t, func() bool {
		return onSession(t, ts, 200, func(s *session) bool { return s.player.Char.HP > 1 })
	})
	evan.send(req(opcodes.Recv_CANCEL_CHAIR, int16(-1)))
	mustHear(t, "up again", spouse, wire(foreignChairGone(200)))
}

// A catch that does not fit is lost, and standing up takes the bait in.
func TestFishingLost(t *testing.T) {
	const pier = 120010000
	store := newOptStore(pier, func(p *Player) { p.Char.Level = 30 })
	game := questGame(t, t.TempDir())
	ts, _, _ := optServer(t, store, mobMaps{pier: newMobMap(pier)}, game,
		func(g *config.ServerConfig) { g.UseFishing = true })
	onSession(t, ts, 200, func(s *session) bool {
		s.player.Position.Y, s.player.misc.chair = 100, fishingChair
		s.attemptCatchFish(1000)
		s.stopFishing()
		return true
	})
	ts.fishers.mu.Lock()
	left := len(ts.fishers.bait[0])
	ts.fishers.mu.Unlock()
	if left != 0 {
		t.Errorf("%d with bait out", left)
	}
	// a roll from 25 is common, 4 to 7 uncommon, and the others rare
	for roll, of := range map[int32][]int32{25: fishCommons, 4: fishUncommons, 7: fishUncommons, 8: fishRares, 0: fishRares} {
		got := onSession(t, ts, 200, func(s *session) int32 {
			game.random = func(n int32) int32 {
				if n == 100 {
					return roll
				}
				return 0
			}
			return s.fishingItem()
		})
		if got != of[0] {
			t.Errorf("roll %d: %d", roll, got)
		}
	}
	if inventoryName(character.InventoryEtc) != "ETC" {
		t.Error(inventoryName(character.InventoryEtc))
	}
}

// What a skill says of its element and of having an action of its own.
func TestSkillTraits(t *testing.T) {
	dir := os.Getenv("ASSETS_PATH")
	if dir == "" {
		t.Skip("no ASSETS_PATH")
	}
	assets, err := OpenAssets(dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Skip(err)
	}
	// Fire Arrow is of fire, and is cast with an action
	if element, action := assets.skillTraits(2101004); element != elemFire || !action {
		t.Errorf("fire arrow: %c, %v", element, action)
	}
	if element, action := assets.skillTraits(1); element != elemNeutral || !action {
		t.Errorf("no skill: %c, %v", element, action)
	}
}
