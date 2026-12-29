package channel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// column returns what a save writes into a column.
func (u characterUpdate) column(t *testing.T, name string) any {
	t.Helper()
	set, _, _ := strings.Cut(strings.TrimPrefix(u.query, "UPDATE characters SET "), " WHERE")
	i := slices.Index(strings.Split(set, ", "), "`"+name+"` = ?")
	if i < 0 {
		t.Fatalf("%s is not in %s", name, u.query)
	}
	return u.args[i]
}

func (f *fakeStore) saved() []characterUpdate {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.saves)
}

// member returns a player in the world as other sessions know it.
func (srv *Server) member(t *testing.T, id int32) *member {
	t.Helper()
	srv.mu.Lock()
	defer srv.mu.Unlock()
	m := srv.player(0, id)
	if m == nil {
		t.Fatalf("character %d is not in the world", id)
	}
	return m
}

// change changes a player in the world as a packet handler does: in its own goroutine.
func (srv *Server) change(t *testing.T, id int32, f func(*Player)) {
	t.Helper()
	_, err := ask(t.Context(), srv.member(t, id).session, func(p *Player) struct{} {
		f(p)
		srv.publish(p)
		return struct{}{}
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSaveWhenTheConnectionEnds(t *testing.T) {
	for name, end := range map[string]func(*testing.T, *testServer, *testClient){
		"hangs up": func(_ *testing.T, _ *testServer, c *testClient) { _ = c.conn.Close() },
		"reset": func(_ *testing.T, _ *testServer, c *testClient) {
			_ = c.conn.(*net.TCPConn).SetLinger(0)
			_ = c.conn.Close()
		},
		"bad packet": func(t *testing.T, _ *testServer, c *testClient) {
			if _, err := c.conn.Write([]byte{1, 2, 3, 4}); err != nil {
				t.Fatal(err)
			}
		},
		"shutdown": func(_ *testing.T, ts *testServer, _ *testClient) { ts.stop() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := newFakeStore()
			states := make(chan database.LoginState, 1)
			store.saving = func(characterUpdate) { states <- store.state(20) }
			ts := startServer(t, store, testMaps, fakeData{}, nil)
			c, _ := ts.enter(t, 20, 200)
			ts.change(t, 200, func(p *Player) { p.Char.Meso = 5 })
			end(t, ts, c)
			waitFor(t, func() bool { return store.state(20) == database.NotLoggedIn })
			saves := store.saved()
			if len(saves) != 1 || saves[0].id != 200 || saves[0].column(t, "meso") != int32(5) {
				t.Errorf("saved %v", saves)
			}
			if state := <-states; state != database.LoggedIn {
				t.Errorf("saved in state %d: the account could log in before", state)
			}
		})
	}
}

// A client that is turned away, or whose character fails to load, saves nothing.
func TestNoSaveWithoutAPlayer(t *testing.T) {
	store := newFakeStore()
	ts := startServer(t, store, fakeMaps{}, fakeData{}, nil) // no maps: loading fails
	for _, id := range []int32{1, 999} {
		ts.arrive(t, 1)
		c := dial(t, ts.addr)
		c.send(loggedInRequest(id))
		c.expectSilence()
		_ = c.conn.Close()
	}
	ts.stop()
	if saves := store.saved(); len(saves) != 0 {
		t.Errorf("saved %v", saves)
	}
}

func TestHalfLoadedPlayerIsRefused(t *testing.T) {
	store := newFakeStore()
	srv := New(DefaultConfig(), store, testMaps, fakeData{}, &Handoff{}, discard)
	m, _ := testMaps.Map(130020000)
	for name, p := range map[string]*Player{
		"empty":      {},
		"no id":      {Char: character.New(), Map: m, session: &session{}},
		"no map":     {Char: seedEvan().Char, session: &session{}},
		"no session": {Char: seedEvan().Char, Map: m},
	} {
		if err := srv.saveLast(t.Context(), p); err == nil {
			t.Errorf("%s: saved", name)
		}
	}
	if len(store.saved()) != 0 {
		t.Error("something was stored")
	}
}

func TestAutosave(t *testing.T) {
	store := newFakeStore()
	ts := startServer(t, store, testMaps, fakeData{}, func(srv *Server) { srv.cfg.Autosave = 5 * time.Millisecond })
	ts.enter(t, 20, 200)
	ts.enter(t, 21, 210)
	ts.change(t, 210, func(p *Player) { p.Char.Exp = 77 })
	waitFor(t, func() bool {
		ids := map[int32]bool{}
		for _, u := range store.saved() {
			ids[u.id] = ids[u.id] || u.id == 200 || u.column(t, "exp") == int32(77)
		}
		return ids[200] && ids[210]
	})
}

func TestAutosaveOff(t *testing.T) {
	store := newFakeStore()
	ts := startServer(t, store, testMaps, fakeData{}, func(srv *Server) { srv.cfg.Autosave = 0 })
	ts.enter(t, 20, 200)
	if n := len(store.saved()); n != 0 {
		t.Errorf("%d saves", n)
	}
}

// An autosave that is under way when the player leaves is stored before the last save, and
// one that comes later is not stored at all.
func TestLastSaveIsLast(t *testing.T) {
	store := newFakeStore()
	ts := startServer(t, store, testMaps, fakeData{}, nil)
	c, _ := ts.enter(t, 20, 200)
	evan := ts.member(t, 200)

	began, goOn := make(chan struct{}, 2), make(chan struct{})
	store.saving = func(characterUpdate) {
		began <- struct{}{}
		<-goOn
	}
	autosaved := make(chan error, 1)
	go func() { autosaved <- ts.saveNow(context.Background(), evan) }()
	<-began
	ts.change(t, 200, func(p *Player) { p.Char.Meso = 5 })
	_ = c.conn.Close()
	waitFor(t, func() bool { return ts.playerCount() == 0 })
	if store.state(20) != database.LoggedIn {
		t.Error("logged out before the last save")
	}
	close(goOn)
	if err := <-autosaved; err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return store.state(20) == database.NotLoggedIn })

	if err := ts.saveNow(t.Context(), evan); err != nil {
		t.Fatal(err)
	}
	saves := store.saved()
	if len(saves) != 2 || saves[0].column(t, "meso") != int32(987654321) || saves[1].column(t, "meso") != int32(5) {
		t.Errorf("saved %v", saves)
	}
}

func TestSavePoint(t *testing.T) {
	const none = gamemap.MapIDNone
	portals := []*gamemap.Portal{
		{ID: 0, Type: gamemap.PortalTypeSpawn, TargetMap: none, Pos: data.Point{X: 0}},
		{ID: 1, Type: gamemap.PortalTypeTeleport, TargetMap: none, Pos: data.Point{X: 100}},
		{ID: 2, Type: gamemap.PortalTypeMap, TargetMap: none, Pos: data.Point{X: 200}},
		{ID: 3, Type: gamemap.PortalTypeSpawn, TargetMap: 5, Pos: data.Point{X: 200}},
		{ID: 4, Type: gamemap.PortalTypeSpawn, TargetMap: none, Pos: data.Point{X: 100}},
	}
	for _, tt := range []struct {
		name               string
		id, forced         int
		at                 packet.Point
		dead               bool
		wantMap, wantSpawn int32
	}{
		{"closest", 10, none, packet.Point{X: 190}, false, 10, 1},
		{"first", 10, none, packet.Point{X: -5, Y: 9}, false, 10, 0},
		{"dead", 10, none, packet.Point{X: 190}, true, 20, 1},
		{"forced", 10, 30, packet.Point{X: 190}, false, 30, 1},
		{"forced and dead", 10, 30, packet.Point{X: 190}, true, 30, 1},
		{"Crimsonwood", crimsonwoodValley1, none, packet.Point{X: 190}, false, crimsonwoodValley1, 0},
	} {
		m := gameMap{&gamemap.Map{ID: tt.id, ForcedReturnMap: tt.forced, ReturnMap: 20, Portals: portals}}
		if id, spawn := m.SavePoint(tt.at, tt.dead); id != tt.wantMap || spawn != tt.wantSpawn {
			t.Errorf("%s: map %d, spawn point %d", tt.name, id, spawn)
		}
	}
	if _, spawn := (gameMap{&gamemap.Map{}}).SavePoint(packet.Point{}, false); spawn != 0 {
		t.Errorf("without portals: %d", spawn)
	}
}

func TestAutosaveFromEnv(t *testing.T) {
	for v, want := range map[string]time.Duration{"": time.Hour, "50ms": 50 * time.Millisecond, "0": 0, "-1s": -1, "soon": -1} {
		t.Setenv("VOYAGE_AUTOSAVE_INTERVAL", v)
		if got, err := AutosaveFromEnv(); (err != nil) != (want < 0) || err == nil && got != want {
			t.Errorf("%q: %v, %v", v, got, err)
		}
	}
}

// openTestDB connects to the database of VOYAGE_TEST_DB, and skips without one.
func openTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := OpenDB(t.Context(), database.TestDSN())
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// addThrowaway creates an account and a character of its own for a test, and deletes them
// afterwards. No other row of the database may be written to: people play on it.
func addThrowaway(t *testing.T, db *DB) (account, id int32) {
	t.Helper()
	var b [4]byte
	_, _ = rand.Read(b[:])
	name := "zz" + hex.EncodeToString(b[:])
	insert := func(table, query string, args ...any) int32 {
		res, err := db.sql.ExecContext(t.Context(), query, args...)
		if err != nil {
			t.Fatal(err)
		}
		row, err := res.LastInsertId()
		if err != nil || row <= 0 {
			t.Fatalf("id of the new row in %s: %d, %v", table, row, err)
		}
		t.Cleanup(func() {
			query := fmt.Sprintf("DELETE FROM %s WHERE id = ? AND name = ?", table)
			res, err := db.sql.ExecContext(context.Background(), query, row, name)
			if err != nil {
				t.Errorf("%s %d (%s) is left behind: %v", table, row, name, err)
				return
			}
			if n, err := res.RowsAffected(); n != 1 || err != nil {
				t.Errorf("deleted %d rows of %s, %v", n, table, err)
			}
		})
		return int32(row)
	}
	account = insert("accounts", "INSERT INTO accounts (name, password, tempban) VALUES (?, '*', '2005-05-11')", name)
	c := character.NewDefault(account)
	c.Name, c.MapID = name, 130020000
	query, args := character.InsertCharacterSQL(c)
	return account, insert("characters", query, args...)
}

// characterRow returns all columns of a character as text.
func characterRow(t *testing.T, db *DB, id int32) map[string]string {
	t.Helper()
	rows, err := db.sql.QueryContext(t.Context(), "SELECT * FROM characters WHERE id = ?", id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	names, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	if !rows.Next() {
		t.Fatalf("character %d is gone: %v", id, rows.Err())
	}
	values, dest := make([]any, len(names)), make([]any, len(names))
	for i := range values {
		dest[i] = &values[i]
	}
	if err := rows.Scan(dest...); err != nil {
		t.Fatal(err)
	}
	row := make(map[string]string)
	for i, n := range names {
		if b, ok := values[i].([]byte); ok {
			values[i] = string(b)
		}
		row[n] = fmt.Sprint(values[i])
	}
	return row
}

// changed returns the columns whose value differs, with the new one.
func changed(before, after map[string]string) map[string]string {
	diff := map[string]string{}
	for n, v := range after {
		if before[n] != v {
			diff[n] = v
		}
	}
	return diff
}

// TestSaveToDatabase plays a throwaway character on a real server and database.
func TestSaveToDatabase(t *testing.T) {
	db := openTestDB(t)
	account, id := addThrowaway(t, db)
	fresh := characterRow(t, db, id)
	ts := startServer(t, db, testMaps, fakeData{}, func(srv *Server) {
		srv.cfg.Autosave = 20 * time.Millisecond
		srv.now = time.Now
	})
	c, _ := ts.enter(t, account, id)

	// Of a character that did nothing only the spawn point is new (fakeMap's is 1), and
	// what Java, too, writes for no party.
	waitFor(t, func() bool { return characterRow(t, db, id)["spawnpoint"] == "1" })
	idle := changed(fresh, characterRow(t, db, id))
	delete(idle, "party")
	if want := map[string]string{"spawnpoint": "1"}; !maps.Equal(idle, want) {
		t.Errorf("an idle character changed: %v", idle)
	}

	// the autosave stores what changes
	before := characterRow(t, db, id)
	ts.change(t, id, func(p *Player) {
		p.Char.Level, p.Char.Exp, p.Char.Meso = 12, 345, 6789
		p.Char.HP, p.Char.MP = 7, 3
	})
	want := map[string]string{"level": "12", "exp": "345", "meso": "6789", "hp": "7", "mp": "3"}
	waitFor(t, func() bool { return characterRow(t, db, id)["level"] == "12" })
	if got := changed(before, characterRow(t, db, id)); !maps.Equal(got, want) {
		t.Errorf("autosaved %v, want %v", got, want)
	}

	// and leaving what changed last
	ts.change(t, id, func(p *Player) {
		p.Char.Meso = 1
		p.Map = fakeMap{200082200, nil}
	})
	_ = c.conn.Close()
	waitFor(t, func() bool {
		state, _, err := db.AccountLoginState(t.Context(), account)
		return err == nil && state == database.NotLoggedIn
	})
	want["meso"], want["map"] = "1", "200082200"
	got := changed(before, characterRow(t, db, id))
	if _, ok := got["lastLogoutTime"]; !ok {
		t.Error("the last logout was not stored")
	}
	delete(got, "lastLogoutTime")
	if !maps.Equal(got, want) {
		t.Errorf("saved %v, want %v", got, want)
	}

	// it is all there when it comes back
	p, err := db.Player(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if p.Char.Level != 12 || p.Char.Exp != 345 || p.Char.Meso != 1 || p.Char.HP != 7 || p.Char.MapID != 200082200 {
		t.Errorf("loaded %+v", p.Char)
	}
}

func TestSaveOfAMissingRow(t *testing.T) {
	db := openTestDB(t)
	c := seedEvan().Char
	c.ID = -1
	query, args := character.UpdateCharacterSQL(c)
	if err := db.SaveCharacter(t.Context(), characterUpdate{id: c.ID, query: query, args: args}); err == nil {
		t.Error("no error")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := db.SaveCharacter(ctx, characterUpdate{id: c.ID, query: query, args: args}); !errors.Is(err, context.Canceled) {
		t.Errorf("after the timeout: %v", err)
	}
}
