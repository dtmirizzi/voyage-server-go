package channel

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// stopTasks ends the scheduled tasks, so that a test alone runs them.
func stopTasks(t *testing.T, srv *Server) {
	t.Helper()
	// they start when the channel is served, which may not have happened yet
	waitFor(t, func() bool {
		srv.tasks.mu.Lock()
		defer srv.tasks.mu.Unlock()
		return srv.tasks.channels > 0
	})
	srv.tasks.mu.Lock()
	defer srv.tasks.mu.Unlock()
	srv.tasks.stop()
	srv.tasks.done.Wait()
}

// The delays and intervals of Server.java initializeTimelyTasks, World.java's constructor,
// Character.java expirationTask and NewYearCardRecord.java.
func TestTaskSchedule(t *testing.T) {
	now := time.Date(2026, 3, 14, 21, 45, 30, 0, time.UTC)
	want := map[string][2]time.Duration{
		"mts":               {time.Minute, time.Minute},
		"ranking list":      {0, 5 * time.Minute},
		"ranking columns":   {14*time.Minute + 30*time.Second, time.Hour},
		"duey and fredrick": {14*time.Minute + 30*time.Second, time.Hour},
		"invitations":       {30 * time.Second, 30 * time.Second},
		"server message":    {10 * time.Second, 10 * time.Second},
		"hired merchants":   {10 * time.Minute, 10 * time.Minute},
		"map damage":        {2500 * time.Millisecond, 2500 * time.Millisecond},
		"item expiry":       {time.Minute, time.Minute},
		"family reset":      {2*time.Hour + 14*time.Minute + 30*time.Second, 24 * time.Hour},
		"new year cards":    {0, time.Hour},
		"boss log at start": {0, 24 * time.Hour},
		"boss log":          {2*time.Hour + 14*time.Minute + 30*time.Second, 24 * time.Hour},
		"coupons":           {14*time.Minute + 30*time.Second, time.Hour},
		"mount tiredness":   {time.Minute, time.Minute},
		"pet hunger":        {time.Minute, time.Minute},
	}
	srv := New(DefaultConfig(), newFakeStore(), testMaps, fakeData{}, &Handoff{}, discard)
	tasks := srv.timedTasks(now)
	if len(tasks) != len(want) {
		t.Errorf("%d tasks", len(tasks))
	}
	for _, task := range tasks {
		if got := [2]time.Duration{task.delay, task.every}; got != want[task.name] {
			t.Errorf("%s: %v, want %v", task.name, got, want[task.name])
		}
	}
}

// The tasks run while any channel is open, once however many there are.
func TestTasksStartOnce(t *testing.T) {
	t.Parallel()
	ts := startServer(t, newFakeStore(), testMaps, fakeData{}, nil)
	waitFor(t, func() bool { ts.tasks.mu.Lock(); defer ts.tasks.mu.Unlock(); return ts.tasks.channels == 1 })
	channels := func() int {
		ts.tasks.mu.Lock()
		defer ts.tasks.mu.Unlock()
		return ts.tasks.channels
	}
	second := ts.startTasks()
	if channels() != 2 {
		t.Errorf("%d channels", channels())
	}
	second()
	ts.stop()
	if channels() != 0 {
		t.Errorf("%d channels after the end", channels())
	}
}

// InvitationTask drops an invitation on its seventh run over it.
func TestInvitationsExpire(t *testing.T) {
	t.Parallel()
	ts := startServer(t, newFakeStore(), testMaps, fakeData{}, nil)
	stopTasks(t, ts.Server)
	trades, hub := economyOf(ts.Server), ts.social()
	trades.mu.Lock()
	trades.pendingTradeInvite[1] = &tradeInvite{}
	trades.mu.Unlock()
	hub.mu.Lock()
	for _, m := range []map[int32]socialInvite{hub.partyInvites, hub.guildInvites, hub.allianceInvites, hub.messengerInvites, hub.familyInvites} {
		m[1] = socialInvite{fromID: 2}
	}
	hub.summonInvites[1] = socialSummonInvite{fromID: 2}
	hub.mu.Unlock()
	left := func() int {
		trades.mu.Lock()
		defer trades.mu.Unlock()
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(trades.pendingTradeInvite) + len(hub.partyInvites) + len(hub.guildInvites) + len(hub.allianceInvites) +
			len(hub.messengerInvites) + len(hub.familyInvites) + len(hub.summonInvites)
	}
	for range 6 {
		ts.expireInvitations()
	}
	if left() != 7 {
		t.Fatalf("%d left after six runs", left())
	}
	ts.expireInvitations()
	if left() != 0 {
		t.Errorf("%d left after seven runs", left())
	}
}

// A boss's HP bar takes the scrolling message away until ServerMessageTask's fifth run
// after it, or until the player leaves the map.
func TestBossBarHidesServerMessage(t *testing.T) {
	t.Parallel()
	p := newPQServer(t, 1, map[int32]string{1: pqMap("", ""), 2: pqMap("", "")}, nil, nil)
	stopTasks(t, p.Server)
	p.ch.SetServerMessage("hello")
	boss := &mob{id: 9300000, hp: 10, info: MobInfo{HP: 10, Boss: true, TagColor: 1, TagBackground: 5}}
	show := func() {
		onSession(t, p.testServer, 200, func(s *session) bool {
			s.srv.mu.Lock()
			defer s.srv.mu.Unlock()
			s.srv.showBossHP(&field{key: s.player.field()}, boss)
			return true
		})
	}
	hidden, shown := wire(serverMessage("")), wire(serverMessage("hello"))
	show()
	if got := p.got(200); !strings.Contains(got, hidden) || strings.Index(got, hidden) > strings.Index(got, wire(bossHP(boss))) {
		t.Errorf("the message is not hidden before the bar:%s", got)
	}
	show()
	if got := p.got(200); strings.Contains(got, hidden) {
		t.Errorf("hidden again:%s", got)
	}
	for range 4 {
		p.restoreServerMessages()
	}
	if got := p.got(200); strings.Contains(got, shown) {
		t.Errorf("back too early:%s", got)
	}
	p.restoreServerMessages()
	wantPacket(t, p.got(200), shown, "back")

	show()
	p.got(200)
	p.do(t, 200, func(tk *npcTalk) {
		if err := tk.s.changeMap(2, randomSpawnPoint); err != nil {
			t.Error(err)
		}
	})
	wantPacket(t, p.got(200), shown, "back after leaving")
}

// A map with decHP takes it from every player on every second run, unless protected.
func TestMapDamage(t *testing.T) {
	t.Parallel()
	// in El Nath, where the cold can be kept off
	cold := strings.Replace(pqMap(`"decHP": 10, "protectItem": 1432000`, ""), `"returnMap": 999999999`, `"returnMap": 211000000`, 1)
	p := newPQServer(t, 1, map[int32]string{1: cold}, nil, func(pl *Player) { pl.Char.MaxHP, pl.Char.HP = 100, 100 })
	stopTasks(t, p.Server)
	hp := func() int32 {
		return onSession(t, p.testServer, 200, func(s *session) int32 { return s.player.Char.HP })
	}
	run := func(times int) {
		for range times {
			p.damageByMaps()
		}
	}
	run(1)
	if got := hp(); got != 100 {
		t.Fatalf("hurt on the first run: %d", got)
	}
	run(1)
	if got := hp(); got != 90 {
		t.Fatalf("after two runs: %d", got)
	}
	wantPacket(t, p.got(200), le16(int(opcodes.Send_STAT_CHANGED)), "told")
	run(2)
	if got := hp(); got != 80 {
		t.Errorf("after four runs: %d", got)
	}

	worn := func(p *Player) *character.Inventory { return p.Char.Inventory(character.InventoryEquipped) }
	for name, protect := range map[string]struct{ on, off func(*session) }{
		"the map's item": {
			func(s *session) { worn(s.player).AddItemFromDB(character.NewEquip(1432000, -11, 0)) },
			func(s *session) { worn(s.player).RemoveSlot(-11) },
		},
		"a thawing potion": {
			func(s *session) { s.applyBuff(-2022040, time.Hour, []statup{{buffMapProtection, 1}}) },
			func(s *session) { s.cancelAllBuffs() },
		},
		"spiked shoes": {
			func(s *session) {
				shoes := character.NewEquip(1072000, -7, 0)
				shoes.Flag = character.FlagCold
				worn(s.player).AddItemFromDB(shoes)
			},
			func(s *session) { worn(s.player).RemoveSlot(-7) },
		},
	} {
		before := hp()
		onSession(t, p.testServer, 200, func(s *session) bool { protect.on(s); return true })
		run(4)
		if got := hp(); got != before {
			t.Errorf("%s: %d, was %d", name, got, before)
		}
		onSession(t, p.testServer, 200, func(s *session) bool { protect.off(s); return true })
	}
	// a potion against drowning does nothing against the cold
	before := hp()
	onSession(t, p.testServer, 200, func(s *session) bool {
		s.applyBuff(-2022041, time.Hour, []statup{{buffMapProtection, 2}})
		return true
	})
	run(2)
	if got := hp(); got != before-10 {
		t.Errorf("with the wrong potion: %d, was %d", got, before)
	}
}

// A monster of the hour is announced when the one that becomes it dies.
func TestTimeMobAnnounced(t *testing.T) {
	t.Parallel()
	p := newPQServer(t, 1, map[int32]string{1: pqMap(`"timeMob": {"id": 9300001, "message": "It is coming"}`, "")}, nil, nil)
	notice := le16(int(opcodes.Send_SERVERMESSAGE)) + "06" + le16(len("It is coming")) + hexOf("It is coming") + le32(0)
	die := func(becomes int32) string {
		onSession(t, p.testServer, 200, func(s *session) bool {
			s.srv.mu.Lock()
			defer s.srv.mu.Unlock()
			dead := &mob{id: 100, info: MobInfo{Revives: []int32{becomes}, DeathTime: time.Hour}}
			s.srv.reviveLater(s.srv.fields[s.player.field()], dead, s.player)
			return true
		})
		return p.got(200)
	}
	if got := die(9300002); strings.Contains(got, notice) {
		t.Errorf("announced for another:%s", got)
	}
	wantPacket(t, die(9300001), notice, "announced")
}

// What has run out goes, as Character.java expirationTask has it.
func TestItemsAndSkillsExpire(t *testing.T) {
	t.Parallel()
	past := testNow.UnixMilli() - 1
	p := newPQServer(t, 1, map[int32]string{1: pqMap("", "")}, nil, nil)
	stopTasks(t, p.Server)
	items, err := data.Parse([]byte(`{"2000000": {"info": {"replace": {"itemid": 2000001, "msg": "It turned"}}}, "2000001": {"info": {}}}`), "items")
	if err != nil {
		t.Fatal(err)
	}
	add := func(s *session, kind character.InventoryType, slot int16, id int32, expires int64) *character.Item {
		it := character.NewItem(id, slot, 1)
		it.Expiration = expires
		s.player.Char.Inventory(kind).AddItemFromDB(it)
		return it
	}
	onSession(t, p.testServer, 200, func(s *session) bool {
		book := s.srv.book()
		old := book.item
		book.item = func(id int32) *data.Node {
			if n := items.ChildByPath(itoa(id)); n != nil {
				return n
			}
			return old(id)
		}
		add(s, character.InventoryUse, 1, 2000000, past)
		add(s, character.InventoryUse, 2, 2000002, testNow.UnixMilli()) // not yet
		add(s, character.InventoryEtc, 1, 4000000, past).Flag = character.FlagLock
		add(s, character.InventoryCash, 1, 5000000, past) // a pet that stays
		add(s, character.InventoryCash, 2, petSnail, past)
		s.player.Char.Skills.Change(1000, character.Skill{Level: 1, Expiration: past})
		s.player.Char.Skills.Change(1001, character.Skill{Level: 1, Expiration: -1})
		return true
	})
	p.got(200)
	p.expireEveryonesItems()
	type state struct {
		use, cash   []int32
		locked      int16
		etc, pet    int64
		timed, kept bool
	}
	got := onSession(t, p.testServer, 200, func(s *session) state {
		c := s.player.Char
		ids := func(kind character.InventoryType) (all []int32) {
			for _, it := range bySlot(c.Inventory(kind)) {
				all = append(all, it.ItemID)
			}
			return all
		}
		var st state
		st.use, st.cash = ids(character.InventoryUse), ids(character.InventoryCash)
		etc := c.Inventory(character.InventoryEtc).Item(1)
		st.locked, st.etc = etc.Flag, etc.Expiration
		st.pet = c.Inventory(character.InventoryCash).Item(1).Expiration
		_, st.timed = c.Skills.Get(1000)
		_, st.kept = c.Skills.Get(1001)
		return st
	})
	// the replacement takes the free slot
	if want := []int32{2000001, 2000002}; len(got.use) != 2 || got.use[0] != want[0] || got.use[1] != want[1] {
		t.Errorf("use: %v", got.use)
	}
	if !slices.Contains(got.cash, int32(5000000)) || slices.Contains(got.cash, int32(petSnail)) || got.pet != -1 {
		t.Errorf("cash: %v, the pet's time %d", got.cash, got.pet)
	}
	if got.locked != 0 || got.etc != -1 {
		t.Errorf("locked item: flag %d, time %d", got.locked, got.etc)
	}
	if got.timed || !got.kept {
		t.Errorf("skills: %v %v", got.timed, got.kept)
	}
	packets := p.got(200)
	expired := func(id int32) string { return le16(int(opcodes.Send_SHOW_STATUS_INFO)) + "02" + le32(id) }
	wantPacket(t, packets, expired(2000000), "potion")
	wantPacket(t, packets, expired(petSnail), "snail")
	wantPacket(t, packets, hexOf("It turned"), "message")
	for _, id := range []int32{4000000, 5000000, 2000002} {
		if strings.Contains(packets, expired(id)) {
			t.Errorf("%d is said to have expired", id)
		}
	}
}

// HiredMerchantTask closes a merchant after 144 runs, 24 hours, and one. World.java
// registerHiredMerchant counts one as run already when the last run is over 5 minutes ago.
func TestHiredMerchantExpires(t *testing.T) {
	t.Parallel()
	for name, managing := range map[string]bool{"owner away from it": false, "owner managing it": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := freeMarket(t)
			stopTasks(t, r.ts.Server)
			ran, closesOn := testNow.Add(-6*time.Minute), 145
			if managing {
				ran, closesOn = testNow, 146
			}
			locked(r, func() bool { r.hub.merchantRun = ran; return true })
			r.do(r.a, piCreate, int8(5), "gone fishing", int8(0), int16(2), int32(hirePermit))
			hm := locked(r, func() *hiredMerchant { return r.hub.merchantByOwner[keeper] })
			r.do(r.a, piPutItem, int8(4), int16(1), int16(5), int16(2), int32(1000))
			r.do(r.a, piOpenCash, int8(0), int8(0), int32(20050511))
			r.do(r.a, piMaintenanceOff)
			r.do(r.b, piVisit, hm.objID)
			if managing {
				r.do(r.a, piVisit, hm.objID)
				r.do(r.a, piMaintenanceOff)
				r.do(r.b, piVisit, hm.objID)
				locked(r, func() bool { r.hub.merchantByChar[keeper] = hm; return true })
			}
			for range closesOn - 1 {
				r.ts.runMerchantSchedule(t.Context())
			}
			r.meso(keeper) // whatever was posted to the owner has been done
			if locked(r, func() int { return len(r.hub.hiredMerchants) }) != 1 {
				t.Fatal("closed too soon")
			}
			said(r.a)
			said(r.b)
			r.ts.runMerchantSchedule(t.Context())
			waitFor(t, func() bool {
				return locked(r, func() int { return len(r.hub.hiredMerchants) + len(r.hub.merchantByOwner) }) == 0
			})
			visitor := said(r.b)
			r.says("visitor put out", visitor, leaveHiredMerchantPacket(1, 0x11))
			r.says("visitor told", visitor, miniRoomErrorPacket(0x12))
			r.says("box gone", visitor, removeHiredMerchantBoxPacket(keeper))
			rows, err := r.hub.store.LoadMerchantItems(t.Context(), keeper)
			if err != nil {
				t.Fatal(err)
			}
			owner := said(r.a)
			if managing {
				r.says("owner put out", owner, leaveHiredMerchantPacket(0, 3))
				if r.etc(keeper) != 100 || len(rows) != 0 {
					t.Errorf("owner has %d, %d rows kept", r.etc(keeper), len(rows))
				}
			} else if r.etc(keeper) != 90 || len(rows) != 1 || rows[0].Bundles != 5 {
				t.Errorf("owner has %d, kept %v", r.etc(keeper), rows)
			}
		})
	}
}

// PlayerLoggedinHandler.java starts expirationTask, which first runs at once.
func TestExpiresOnLogin(t *testing.T) {
	t.Parallel()
	store := storeOn(130020000, func(p *Player) {
		it := character.NewItem(2000000, 1, 1)
		it.Expiration = testNow.UnixMilli() - 1
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(it)
	})
	ts := startServer(t, store, testMaps, fakeData{}, nil)
	c, packets := ts.enter(t, 20, 200)
	more, _ := c.receiveAll(quietPeriod)
	want := le16(int(opcodes.Send_SHOW_STATUS_INFO)) + "02" + le32(2000000)
	if got := strings.Join(hexes(append(packets, more...)), " "); !strings.Contains(got, want) {
		t.Errorf("not told that it expired: %s", got)
	}
	if n := onSession(t, ts, 200, func(s *session) int { return s.player.Char.Inventory(character.InventoryUse).CountByID(2000000) }); n != 0 {
		t.Errorf("%d left", n)
	}
}
