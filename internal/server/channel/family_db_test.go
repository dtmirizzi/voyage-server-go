package channel

import (
	"slices"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

type familyWorld struct {
	tables
	ts  *testServer
	ids map[string]int32
	in  map[string]*testClient
}

// member adds a character of a level.
func (w *familyWorld) member(name string, level int32) int32 {
	id := w.character(name, "map = 130020000, level = ?, meso = 1000000", level)
	w.ids[name] = id
	return id
}

// serve starts a server on the database and brings the named characters in.
func (w *familyWorld) serve(names ...string) {
	w.ts = startServer(w.t, w.db, testMaps, fakeData{}, func(srv *Server) { srv.now = time.Now })
	stopTasks(w.t, w.ts.Server)
	w.in = map[string]*testClient{}
	for _, name := range names {
		account := int32(w.values(1, "SELECT accountid FROM characters WHERE id = ?", w.ids[name])[0])
		w.in[name], _ = w.ts.enter(w.t, account, w.ids[name])
	}
	for _, c := range w.in {
		said(c)
	}
}

func (w *familyWorld) entry(name string) socialFamilyEntry {
	e, _ := familyEntry(&socialServer{testServer: w.ts}, w.ids[name])
	return e
}

func (w *familyWorld) adopt(senior, junior string) []string {
	w.t.Helper()
	got := adopt(w.t, nil, w.in[senior], w.in[junior], w.ids[senior], junior, 1)
	for _, c := range w.in {
		said(c)
	}
	return got
}

func (w *familyWorld) row(name string) []int64 {
	return w.values(6, "SELECT familyid, seniorid, reputation, todaysrep, totalreputation, reptosenior FROM family_character WHERE cid = ?", w.ids[name])
}

func newFamilyWorld(t *testing.T) *familyWorld {
	return &familyWorld{tables: tables{t, freshDB(t)}, ids: map[string]int32{}}
}

// client/Family.java loadAllFamilies, and the reputation of kills and levels, which is
// saved with the character (client/Character.java writeToDB).
func TestFamilyLoadReputationAndSave(t *testing.T) {
	t.Parallel()
	w := newFamilyWorld(t)
	leader, senior, junior := w.member("Leader", 20), w.member("Senior", 20), w.member("Junior", 30)
	// Java's rows of a family of three, the junior's before its senior's
	insert := "INSERT INTO family_character (cid, familyid, seniorid, reputation, todaysrep, totalreputation, reptosenior, precepts, lastresettime) VALUES (?, 7, ?, ?, 0, ?, ?, ?, ?)"
	future := time.Now().Add(48 * time.Hour).UnixMilli() // not reset by the start
	w.add(insert, junior, senior, 5, 6, 8, nil, future)
	w.add(insert, senior, leader, 1000, 2000, 3, nil, future)
	w.add(insert, leader, 0, 10, 20, 0, "Be kind", future)
	w.add("INSERT INTO family_entitlement (charid, entitlementid, `timestamp`) VALUES (?, 1, ?)", senior, future)
	w.serve("Senior", "Junior")

	if e := w.entry("Junior"); e.familyID != 7 || e.seniorID != senior || e.totalSeniors != 2 || e.reputation != 5 || e.totalRep != 6 {
		t.Errorf("junior: %+v", e)
	}
	// Java's doFullCount never counts a junior
	if e := w.entry("Senior"); !e.used[1] || e.juniors[0] != junior || e.totalJuniors != 0 {
		t.Errorf("senior: %+v", e)
	}
	hub := w.ts.social()
	hub.mu.Lock()
	f := hub.families[7]
	if f.name != "Leader" || f.message != "Be kind" || f.generations != 3 || f.leaderID != leader {
		t.Errorf("family: %+v", f)
	}
	hub.mu.Unlock()
	said(w.in["Senior"])

	// a kill: 4, halved for a senior of a lower level; the leader gets the same
	w.ts.familyRepReward(w.ts.member(t, junior), 30, int(shippedGame.FamilyRepPerKill)).after()
	if got, want := said(w.in["Senior"]), wire(familyRepGainPacket(2, "Junior")); !slices.Contains(got, want) {
		t.Errorf("senior heard %v, want %v", got, want)
	}
	if s, l := w.entry("Senior"), w.entry("Leader"); s.reputation != 1002 || s.totalRep != 2002 || s.todayRep != 2 || l.reputation != 12 {
		t.Errorf("after a kill: %+v %+v", s, l)
	}
	// a level: 200, halved
	onSession(t, w.ts, junior, func(s *session) bool { s.npcTalk().levelUp(); return true })
	got := said(w.in["Senior"])
	if want := wire(familyLevelUpPacket(31, "Junior")); !slices.Contains(got, want) || !slices.Contains(got, wire(familyRepGainPacket(100, "Junior"))) {
		t.Errorf("senior heard %v", got)
	}

	// the junior's save writes its own row, and those of seniors who are away
	if err := w.ts.saveNow(t.Context(), w.ts.member(t, junior)); err != nil {
		t.Fatal(err)
	}
	if got := w.row("Junior"); !slices.Equal(got[2:], []int64{5, 0, 6, 8 + 2 + 100}) {
		t.Errorf("junior's row %v", got)
	}
	if got := w.row("Senior"); got[2] != 1000 {
		t.Errorf("an online senior is saved by itself: %v", got)
	}
	if err := w.ts.saveNow(t.Context(), w.ts.member(t, senior)); err != nil {
		t.Fatal(err)
	}
	if got := w.row("Senior"); !slices.Equal(got[2:], []int64{1102, 102, 2102, 3}) {
		t.Errorf("senior's row %v", got)
	}
	if got := w.row("Leader"); !slices.Equal(got[2:], []int64{112, 102, 122, 0}) {
		t.Errorf("the offline leader's row %v", got)
	}
}

// AcceptFamilyHandler.java, FamilyUseHandler.java, FamilySeparateHandler.java and what
// client/FamilyEntry.java writes of them.
func TestFamilyIsSaved(t *testing.T) {
	t.Parallel()
	w := newFamilyWorld(t)
	alice, bob, carol, _ := w.member("Alice", 30), w.member("Bob", 30), w.member("Carol", 30), w.member("Dave", 30)
	w.serve("Alice", "Bob", "Carol", "Dave")

	w.adopt("Alice", "Bob")
	a := int64(w.entry("Alice").familyID)
	if got := w.row("Alice"); !slices.Equal(got[:2], []int64{a, 0}) {
		t.Errorf("alice %v", got)
	}
	if got := w.row("Bob"); !slices.Equal(got[:2], []int64{a, int64(alice)}) {
		t.Errorf("bob %v", got)
	}
	w.want("SELECT COUNT(*) FROM characters WHERE familyid > 0", 2)

	// Carol heads Dave; Bob takes Carol's family in
	w.adopt("Carol", "Dave")
	w.adopt("Bob", "Carol")
	if got := w.row("Carol"); !slices.Equal(got[:2], []int64{a, int64(bob)}) {
		t.Errorf("carol %v", got)
	}
	if got := w.row("Dave"); !slices.Equal(got[:2], []int64{a, int64(carol)}) {
		t.Errorf("dave %v", got)
	}
	if e := w.entry("Dave"); int64(e.familyID) != a || e.totalSeniors != 3 {
		t.Errorf("dave %+v", e)
	}
	hub := w.ts.social()
	hub.mu.Lock()
	families, generations := len(hub.families), hub.families[int32(a)].generations
	hub.mu.Unlock()
	if families != 1 || generations != 4 {
		t.Errorf("%d families of %d generations", families, generations)
	}

	// the precepts of the leader
	sends(w.in["Alice"], req(opcodes.Recv_CHANGE_FAMILY_MESSAGE, "be kind"))
	var precepts string
	if err := w.db.sql.QueryRowContext(t.Context(), "SELECT precepts FROM family_character WHERE cid = ?", alice).Scan(&precepts); err != nil || precepts != "be kind" {
		t.Errorf("precepts %q %v", precepts, err)
	}

	// a summons is written down, and struck again when it is declined
	hub.mu.Lock()
	hub.familyByChar[alice].reputation = 1000
	hub.mu.Unlock()
	got := sends(w.in["Alice"], req(opcodes.Recv_USE_FAMILY, int32(entitlementSummon), "Dave"))
	if want := wire(familyRepGainPacket(-500, "Alice")); !slices.Contains(got, want) {
		t.Errorf("using: %v", got)
	}
	w.want("SELECT charid, entitlementid FROM family_entitlement", int64(alice), entitlementSummon)
	said(w.in["Dave"])
	sends(w.in["Dave"], req(opcodes.Recv_FAMILY_SUMMON_RESPONSE, "Alice", int8(0)))
	w.want("SELECT COUNT(*) FROM family_entitlement", 0)
	said(w.in["Alice"])

	// the reunion takes its owner to the other, for 300
	got = sends(w.in["Alice"], req(opcodes.Recv_USE_FAMILY, int32(entitlementReunion), "Dave"))
	if !slices.Contains(got, wire(familyRepGainPacket(-300, "Alice"))) {
		t.Errorf("reunion: %v", got)
	}
	if e := w.entry("Alice"); !e.used[0] || e.reputation != 700 {
		t.Errorf("after the reunion: %+v", e)
	}

	// Bob leaves with those below him
	w.in["Bob"].send(request(opcodes.Recv_SEPARATE_FAMILY_BY_JUNIOR))
	said(w.in["Bob"])
	b := int64(w.entry("Bob").familyID)
	if b == a {
		t.Fatal("Bob stayed")
	}
	for name, want := range map[string][]int64{"Bob": {b, 0}, "Carol": {b, int64(bob)}, "Dave": {b, int64(carol)}} {
		if got := w.row(name); !slices.Equal(got[:2], want) {
			t.Errorf("%s %v want %v", name, got, want)
		}
	}
	w.want("SELECT COUNT(*) FROM characters WHERE familyid = (SELECT familyid FROM family_character WHERE seniorid = 0 AND cid <> (SELECT MIN(cid) FROM family_character))", 3)
	w.want("SELECT COUNT(*) FROM family_character", 4)

	// and a new server finds it all again
	w.ts.stop()
	w.serve("Bob")
	if e := w.entry("Dave"); int64(e.familyID) != b || e.seniorID != carol || e.totalSeniors != 2 {
		t.Errorf("after a restart: %+v", e)
	}
}

// PacketCreator.java showPedigree, and the refusals of FamilyAddHandler.java.
func TestFamilyPedigreeAndLimits(t *testing.T) {
	t.Parallel()
	s := newSocialServer(t)
	adopt(t, s, s.alice, s.bob, alice, "Bob", 1)
	said(s.alice)
	// the leader's chart: itself twice, as leader and as the one looked at, and the junior
	chart := func(name string, id, lines int32) {
		t.Helper()
		got := sends(s.alice, req(opcodes.Recv_OPEN_FAMILY_PEDIGREE, name))
		if len(got) != 1 || got[0][4:12] != le32(id) || got[0][12:20] != le32(lines) {
			t.Errorf("chart of %s: %v", name, got)
		}
	}
	chart("Alice", alice, 3)
	chart("Bob", bob, 3)

	// each heads a family now, and one alone still has the three lines the client wants
	sends(s.bob, request(opcodes.Recv_SEPARATE_FAMILY_BY_JUNIOR))
	said(s.alice)
	chart("Bob", bob, 3)

	hub := s.social()
	hub.mu.Lock()
	for _, f := range hub.families {
		f.generations = shippedGame.FamilyMaxGenerations
	}
	hub.mu.Unlock()
	if got := sends(s.alice, req(opcodes.Recv_ADD_FAMILY, "Bob")); !slices.Equal(got, []string{familyMsg(76, 0)}) {
		t.Errorf("too deep: %v", got)
	}
}

func TestFamilyMayTravel(t *testing.T) {
	t.Parallel()
	free := &gamemap.Map{ID: 100000000, ForcedReturnMap: gamemap.MapIDNone}
	locked := &gamemap.Map{ID: 100000000, ForcedReturnMap: gamemap.MapIDNone,
		FieldLimit: gamemap.FieldLimitCannotMigrate | gamemap.FieldLimitCannotVIPRock}
	returns := &gamemap.Map{ID: 100000000, ForcedReturnMap: 100000001}
	island := &gamemap.Map{ID: 40000, ForcedReturnMap: 100000001}
	for _, c := range []struct {
		from, to *gamemap.Map
		event    bool
		want     bool
	}{
		{free, free, false, true}, {locked, free, false, false}, {free, locked, false, false},
		{free, returns, false, false}, {free, island, false, true}, {free, free, true, false}, {nil, nil, false, true},
	} {
		if got := familyMayTravel(c.from, c.to, c.event); got != c.want {
			t.Errorf("%+v %+v %v: %v", c.from, c.to, c.event, got)
		}
	}
}
