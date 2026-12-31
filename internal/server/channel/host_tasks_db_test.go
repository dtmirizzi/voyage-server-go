package channel

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/database"
)

// freshDB makes a database of the test's own, and drops it afterwards. The scheduled tasks
// and the startup work on every row of their tables, so other tests' rows must not be there.
func freshDB(t *testing.T) *DB {
	t.Helper()
	admin := openTestDB(t).sql
	var b [6]byte
	_, _ = rand.Read(b[:])
	name := "zz_tasks_" + hex.EncodeToString(b[:])
	if _, err := admin.ExecContext(t.Context(), "CREATE DATABASE "+name); err != nil {
		t.Skipf("cannot create a database: %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.ExecContext(context.Background(), "DROP DATABASE "+name); err != nil {
			t.Error(err)
		}
	})
	cfg, err := mysql.ParseDSN(database.TestDSN())
	if err != nil {
		t.Fatal(err)
	}
	cfg.DBName, cfg.MultiStatements = name, true
	schema, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = schema.Close() }()
	files, err := filepath.Glob("../../database/testdata/schema/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatal("no schema", err)
	}
	for _, f := range files {
		script, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := schema.ExecContext(t.Context(), string(script)); err != nil {
			t.Fatal(f, err)
		}
	}
	cfg.MultiStatements = false
	db, err := OpenDB(t.Context(), cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type tables struct {
	t  *testing.T
	db *DB
}

func (d tables) add(query string, args ...any) int32 {
	d.t.Helper()
	res, err := d.db.sql.ExecContext(d.t.Context(), query, args...)
	if err != nil {
		d.t.Fatal(query, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		d.t.Fatal(err)
	}
	return int32(id)
}

// values reads the first row of a query as numbers.
func (d tables) values(n int, query string, args ...any) []int64 {
	d.t.Helper()
	got, into := make([]int64, n), make([]any, n)
	for i := range got {
		into[i] = &got[i]
	}
	if err := d.db.sql.QueryRowContext(d.t.Context(), query, args...).Scan(into...); err != nil {
		d.t.Fatal(query, err)
	}
	return got
}

func (d tables) want(query string, want ...int64) {
	d.t.Helper()
	if got := d.values(len(want), query); !slices.Equal(got, want) {
		d.t.Errorf("%s: %v, want %v", query, got, want)
	}
}

// character adds one with an account of its own.
func (d tables) character(name string, set string, args ...any) int32 {
	d.t.Helper()
	account := d.add("INSERT INTO accounts (name, password) VALUES (?, '*')", name)
	c := character.NewDefault(account)
	c.Name = name
	query, values := character.InsertCharacterSQL(c)
	id := d.add(query, values...)
	if set != "" {
		d.add("UPDATE characters SET "+set+" WHERE id = ?", append(args, id)...)
	}
	return id
}

func (d tables) server() *Server {
	return New(DefaultConfig(), d.db, testMaps, fakeData{}, &Handoff{}, discard)
}

// Server.java init and the constructor of World.java.
func TestStartupMaintenance(t *testing.T) {
	t.Parallel()
	d := tables{t, freshDB(t)}
	now := time.Now().UTC().Truncate(time.Second)

	renamed := d.character("Before", "HasMerchant = 1")
	d.add("UPDATE accounts SET loggedin = 2")
	d.add("INSERT INTO rings (partnername) VALUES ('Before'), ('Other')")
	d.add("INSERT INTO namechanges (characterid, `old`, `new`) VALUES (?, 'Before', 'After')", renamed)

	old := d.add("INSERT INTO nxcode (code, expiration) VALUES ('old', ?)", now.Add(-15*day).UnixMilli())
	recent := d.add("INSERT INTO nxcode (code, expiration) VALUES ('recent', ?)", now.Add(-13*day).UnixMilli())
	d.add("INSERT INTO nxcode_items (codeid) VALUES (?), (?)", old, recent)

	transfer := func(cid int32) int32 {
		return d.add("INSERT INTO worldtransfers (characterid, `from`, `to`) VALUES (?, 0, 1)", cid)
	}
	mover := d.character("Mover", "level = 20, meso = 5000000, guildid = 7, guildrank = 3, familyId = -1")
	d.add("INSERT INTO buddies (characterid, buddyid) VALUES (?, 999), (999, ?), (998, 999)", mover, mover)
	moved := transfer(mover)
	// each of these may not go
	var refused []int32
	for name, set := range map[string]string{
		"Young":   "level = 19, familyId = -1",
		"Family":  "level = 20, familyId = 3",
		"Married": "level = 20, familyId = -1, partnerId = 4",
		"Leader":  "level = 20, familyId = -1, guildid = 7, guildrank = 1",
		"Banned":  "level = 20, familyId = -1",
		"Crowded": "level = 20, familyId = -1",
	} {
		id := d.character(name, set)
		switch name {
		case "Banned":
			d.add("UPDATE accounts SET tempban = '2020-01-01' WHERE name = 'Banned'")
		case "Crowded":
			account := d.values(1, "SELECT accountid FROM characters WHERE id = ?", id)[0]
			for i, other := range []string{"One", "Two", "Three"} {
				c := d.character(other, "world = 1")
				d.add("UPDATE characters SET accountid = ? WHERE id = ?", account, c)
				_ = i
			}
		}
		refused = append(refused, transfer(id))
	}
	refused = append(refused, transfer(123456)) // nobody

	d.add("INSERT INTO family_character (cid, familyid, seniorid, todaysrep, reptosenior, lastresettime) VALUES (?, 1, 0, 50, 60, 0)", renamed)
	d.add("INSERT INTO family_entitlement (charid, entitlementid, `timestamp`) VALUES (1, 1, 0), (1, 2, ?)", now.Add(48*time.Hour).UnixMilli())

	if err := d.db.Maintain(t.Context(), now, discard); err != nil {
		t.Fatal(err)
	}
	d.want("SELECT CAST(SUM(loggedin) AS SIGNED) FROM accounts", 0)
	d.want("SELECT CAST(SUM(HasMerchant) AS SIGNED) FROM characters", 0)
	d.want("SELECT COUNT(*) FROM characters WHERE name = 'After'", 1)
	d.want("SELECT COUNT(*) FROM rings WHERE partnername = 'After'", 1)
	d.want("SELECT COUNT(*) FROM namechanges WHERE completionTime IS NOT NULL", 1)
	d.want("SELECT COUNT(*), CAST(MIN(id) AS SIGNED) FROM nxcode", 1, int64(recent))
	d.want("SELECT COUNT(*), CAST(MIN(codeid) AS SIGNED) FROM nxcode_items", 1, int64(recent))

	d.want("SELECT world, meso, guildid, guildrank FROM characters WHERE name = 'Mover'", 1, 1000000, 0, 5)
	d.want("SELECT COUNT(*) FROM buddies", 1)
	if got := d.values(1, "SELECT COUNT(*) FROM worldtransfers WHERE id = ? AND completionTime IS NOT NULL", moved); got[0] != 1 {
		t.Error("the transfer is not done")
	}
	for _, id := range refused {
		if got := d.values(1, "SELECT COUNT(*) FROM worldtransfers WHERE id = ?", id); got[0] != 0 {
			t.Errorf("transfer %d is not canceled", id)
		}
	}
	d.want("SELECT todaysrep, reptosenior FROM family_character", 0, 0)
	d.want("SELECT COUNT(*), CAST(MIN(entitlementid) AS SIGNED) FROM family_entitlement", 1, 2)
}

// DueyProcessor.java keeps a parcel 30 days.
func TestParcelsExpire(t *testing.T) {
	t.Parallel()
	d := tables{t, freshDB(t)}
	srv := d.server()
	parcel := func(age time.Duration) int32 {
		return d.add("INSERT INTO dueypackages (ReceiverId, SenderName, `TimeStamp`) VALUES (5, 'x', ?)", time.Now().UTC().Add(-age))
	}
	parcel(31 * day)
	kept := parcel(29 * day)
	srv.expireParcels(t.Context())
	d.want("SELECT COUNT(*), CAST(MIN(PackageId) AS SIGNED) FROM dueypackages", 1, int64(kept))
}

// FredrickProcessor.java runFredrickSchedule.
func TestFredrickSchedule(t *testing.T) {
	t.Parallel()
	d := tables{t, freshDB(t)}
	srv := d.server()
	now := time.Now().UTC()
	stored := func(name string, days, notes int, awayDays int) int32 {
		id := d.character(name, "MerchantMesos = 1000, lastLogoutTime = ?", now.Add(-time.Duration(awayDays)*day))
		d.add("INSERT INTO fredstorage (cid, daynotes, `timestamp`) VALUES (?, ?, ?)", id, notes, now.Add(-time.Duration(days)*day-time.Hour))
		d.add("INSERT INTO inventoryitems (type, characterid, itemid, owner, flag, giftFrom) VALUES (?, ?, 4000000, '', 0, '')", int(character.StoreMerchant), id)
		return id
	}
	gone := stored("Gone", 101, 7, 101)
	stored("Fresh", 1, 0, 1)    // too soon
	stored("Two", 2, 0, 2)      // first reminder
	stored("Sixteen", 16, 0, 1) // past four reminders: only the latest is sent
	stored("Away", 6, 0, 8)     // away a week: not worth a reminder yet
	stored("Ninety", 91, 6, 90) // the last one is sent however long away
	srv.expireFredrick(t.Context())

	d.want("SELECT COUNT(*) FROM fredstorage", 5)
	if got := d.values(3, "SELECT (SELECT COUNT(*) FROM fredstorage WHERE cid = c.id), "+
		"(SELECT COUNT(*) FROM inventoryitems WHERE characterid = c.id), MerchantMesos FROM characters c WHERE id = ?", gone); !slices.Equal(got, []int64{0, 0, 0}) {
		t.Errorf("what was kept too long: %v", got)
	}
	for name, notes := range map[string]int64{"Fresh": 0, "Two": 1, "Sixteen": 4, "Away": 0, "Ninety": 7} {
		got := d.values(1, "SELECT f.daynotes FROM fredstorage f JOIN characters c ON c.id = f.cid WHERE c.name = ?", name)
		if got[0] != notes {
			t.Errorf("%s: %d notes, want %d", name, got[0], notes)
		}
	}
	for name, want := range map[string]string{
		"Two":     "Hi customer! I am Fredrick, the Union Chief of the Hired Merchant Union. A reminder that 2 days have passed since you used our service. Please reclaim your stored goods at FM Entrance.",
		"Sixteen": "Hi customer! I am Fredrick, the Union Chief of the Hired Merchant Union. A reminder that 15 days have passed since you used our service. Please reclaim your stored goods at FM Entrance.",
		"Ninety":  "Hi customer! I am Fredrick, the Union Chief of the Hired Merchant Union. 90 days have passed since you used our service. Consider claiming back the items before we move them away for refund.",
	} {
		var message, from string
		if err := d.db.sql.QueryRowContext(t.Context(), "SELECT message, `from` FROM notes WHERE `to` = ?", name).Scan(&message, &from); err != nil {
			t.Fatal(name, err)
		}
		if message != want || from != "FREDRICK" {
			t.Errorf("%s: %q from %s", name, message, from)
		}
	}
	d.want("SELECT COUNT(*) FROM notes", 3)
}

// RankingLoginTask.java and Server.java loadPlayerRankingFromDB.
func TestRankings(t *testing.T) {
	t.Parallel()
	d := tables{t, freshDB(t)}
	srv := d.server()
	d.character("Third", "level = 30, job = 100, `rank` = 2, jobRank = 1")
	d.character("First", "level = 50, job = 110, `rank` = 3, jobRank = 2")
	d.character("Second", "level = 40, job = 200, `rank` = 1, jobRank = 1")
	d.character("Master", "level = 200, gm = 2")
	d.character("Elsewhere", "level = 10, world = 1")

	srv.rankColumns()(t.Context())
	for name, want := range map[string][]int64{ // rank, its move, job rank, its move
		"First": {1, 2, 1, 1}, "Second": {2, -1, 1, 0}, "Third": {3, -1, 2, -1},
		"Master": {1, 0, 1, 0}, "Elsewhere": {1, 0, 1, 0},
	} {
		got := d.values(4, "SELECT `rank`, rankMove, jobRank, jobRankMove FROM characters WHERE name = ?", name)
		if name == "Master" { // a game master is not ranked, and keeps what it had
			got, want = got[1:], want[1:]
		}
		if name == "Elsewhere" { // ranked in its own world, from the default of 1
			got, want = got[:1], want[:1]
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}

	srv.loadRankingList(t.Context())
	want := "4100" + "49" + le32(npcMapleAdministrator) + le32(3)
	for _, r := range []struct {
		name  string
		level int32
	}{{"First", 50}, {"Second", 40}, {"Third", 30}} {
		want += le16(len(r.name)) + hexOf(r.name) + le32(r.level) + le32(0) + le32(0) + le32(0) + le32(0)
	}
	if got := wire(srv.playerRanks(0)); got != want {
		t.Errorf("ranks:\n got %s\nwant %s", got, want)
	}

	// USE_WHOLE_SERVER_RANKING makes one list of every world, for all of them
	setGame(srv, func(g *config.ServerConfig) { g.UseWholeServerRanking = true })
	srv.loadRankingList(t.Context())
	if got := wire(srv.playerRanks(0)); got != wire(srv.playerRanks(1)) || !strings.Contains(got, hexOf("Elsewhere")) {
		t.Errorf("one ranking of all: %s", got)
	}
}

// FamilyDailyResetTask.java.
func TestFamilyDayReset(t *testing.T) {
	t.Parallel()
	d := tables{t, freshDB(t)}
	srv := d.server()
	id := d.character("Member", "")
	d.add("INSERT INTO family_character (cid, familyid, seniorid, todaysrep, reptosenior, lastresettime) VALUES (?, 1, 0, 50, 60, 0)", id)
	hub := srv.social()
	entry := &socialFamilyEntry{todayRep: 50, repsToSenior: 60}
	entry.used[2] = true
	hub.mu.Lock()
	hub.familyByChar[id] = entry
	hub.mu.Unlock()
	srv.resetFamiliesDaily(t.Context())
	d.want("SELECT todaysrep, reptosenior FROM family_character", 0, 0)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if entry.todayRep != 0 || entry.repsToSenior != 0 || entry.used[2] {
		t.Errorf("%+v", entry)
	}
}

// NewYearCardRecord.java startNewYearCardTask: whoever has a card to accept is reminded.
func TestNewYearReminders(t *testing.T) {
	t.Parallel()
	d := tables{t, freshDB(t)}
	id := d.character("Reader", "map = 130020000")
	account := int32(d.values(1, "SELECT accountid FROM characters WHERE id = ?", id)[0])
	waiting := d.add("INSERT INTO newyear (sendername, receiverid, timesent, timereceived) VALUES ('Writer', ?, 1, 0)", id)
	d.add("INSERT INTO newyear (sendername, receiverid, timesent, timereceived) VALUES ('Accepted', ?, 1, 2)", id)
	d.add("INSERT INTO newyear (sendername, receiverid, senderdiscard, timesent, timereceived) VALUES ('Discarded', ?, 1, 1, 0)", id)
	d.add("INSERT INTO newyear (sendername, receiverid, timesent, timereceived) VALUES ('Writer', ?, 1, 0)", id+1000)
	ts := startServer(t, d.db, testMaps, fakeData{}, func(srv *Server) { srv.now = time.Now })
	stopTasks(t, ts.Server)
	c, _ := ts.enter(t, account, id)
	c.receiveAll(quietPeriod)
	ts.remindNewYearCards(t.Context())
	got := said(c)
	if want := []string{wire(newYearArrived(waiting, "Writer"))}; !slices.Equal(got, want) {
		t.Errorf("reminded with %v, want %v", got, want)
	}
}
