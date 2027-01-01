package channel

// Tests of the admin page against a live server: its handler, a channel server with
// its store faked, and clients that are really connected.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/admin"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

type adminPage struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
}

// openAdminPage signs in to an admin server that is connected to ts.
func openAdminPage(t *testing.T, ts *testServer, db *sql.DB, stop func(bool)) *adminPage {
	t.Helper()
	s := admin.New(admin.Config{Password: "pw-for-test"}, db, nil, nil, discard)
	places := func(id int32) string { return map[int32]string{200082200: "The Sky"}[id] }
	s.SetPlaceNames(places)
	s.SetRuntime(ts.AdminRuntime(stop, places))
	a := &adminPage{t: t, h: s.Handler()}
	w := a.do("POST", "/api/login", `{"password":"pw-for-test"}`)
	if w.Code != 200 {
		t.Fatalf("sign in: %d %s", w.Code, w.Body)
	}
	a.cookie = w.Result().Cookies()[0]
	return a
}

func (a *adminPage) do(method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Voyage-Admin", "1")
	if a.cookie != nil {
		r.AddCookie(a.cookie)
	}
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	return w
}

// call answers with the status and the JSON, as text with its keys sorted.
func (a *adminPage) call(method, path, body string) (int, map[string]any) {
	a.t.Helper()
	w := a.do(method, path, body)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		a.t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	return w.Code, out
}

func (a *adminPage) ok(method, path, body string) map[string]any {
	a.t.Helper()
	code, out := a.call(method, path, body)
	if code != 200 {
		a.t.Fatalf("%s %s %s: %d %v", method, path, body, code, out)
	}
	return out
}

func adminJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// text is a packet of an opcode, the bytes before a string, the string and the rest.
func adminPacket(op opcodes.SendOpcode, before []byte, s string, after ...byte) []byte {
	b := binary.LittleEndian.AppendUint16(nil, uint16(op))
	b = append(b, before...)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(s)))
	return append(append(b, s...), after...)
}

func adminGot(packets [][]byte, want []byte) bool {
	for _, p := range packets {
		if bytes.Equal(p, want) {
			return true
		}
	}
	return false
}

func TestAdminPageReachesTheGame(t *testing.T) {
	store := newFakeStore()
	ts := startServer(t, store, testMaps, fakeData{}, nil)
	var stopped atomic.Int32
	restarted := make(chan bool, 1)
	a := openAdminPage(t, ts, nil, func(restart bool) { stopped.Add(1); restarted <- restart })
	first, _ := ts.enter(t, 1, 1)
	second, _ := ts.enter(t, 20, 200)
	first.receiveAll(quietPeriod)

	st := a.ok("GET", "/api/status", "")
	if got, want := adminJSON(t, st["worlds"]), `[{"channels":[{"id":1,"players":2}],"id":0,"name":"Scania","players":2}]`; got != want {
		t.Errorf("worlds:\n got %s\nwant %s", got, want)
	}
	memory, _ := st["memory"].(map[string]any)
	if st["online"] != true || st["players"] != 2.0 || memory["used"].(float64) <= 0 || memory["max"].(float64) <= 0 {
		t.Errorf("status %v", st)
	}

	a.ok("POST", "/api/notice", `{"text":"soon"}`)
	notice := adminPacket(opcodes.Send_SERVERMESSAGE, []byte{6}, "soon", 0, 0, 0, 0)
	for _, c := range []*testClient{first, second} {
		if packets, _ := c.receiveAll(quietPeriod); !adminGot(packets, notice) {
			t.Errorf("no notice in %x", packets)
		}
	}

	// The kicked client gets why before its connection closes, and it has left when
	// the page is answered.
	a.ok("POST", "/api/players/kick", `{"name":"admin"}`)
	if n := ts.playerCount(); n != 1 {
		t.Errorf("%d players after the kick", n)
	}
	if got := store.state(1); got != database.NotLoggedIn {
		t.Errorf("account state %d after the kick", got)
	}
	packets, closed := first.receiveAll(answerWait)
	police := adminPacket(opcodes.Send_DATA_CRC_CHECK_FAILED, nil, "You have been kicked from the server.")
	if !closed || !adminGot(packets, police) {
		t.Errorf("closed %v after %x", closed, packets)
	}
	if code, out := a.call("POST", "/api/players/kick", `{"name":"Admin"}`); code != 400 || out["error"] != "Admin is not in the game." {
		t.Errorf("second kick: %d %v", code, out)
	}

	a.ok("POST", "/api/control", `{"action":"restart"}`)
	if !<-restarted || stopped.Load() != 1 {
		t.Error("the server was not told to restart")
	}

	ts.stop()
	if st := a.ok("GET", "/api/status", ""); st["online"] != false || st["players"] != 0.0 {
		t.Errorf("status of a stopped server: %v", st)
	}
}

// A player in the cash shop counts for its world but not for a channel, and gets no
// notice. A session that is busy is still listed, and nobody is told that a GM level
// was set for it.
func TestAdminRuntimeWithPlayersAway(t *testing.T) {
	ts := startServer(t, newFakeStore(), testMaps, fakeData{}, nil)
	rt := ts.AdminRuntime(func(bool) {}, nil)
	c, _ := ts.enter(t, 1, 1)
	ts.mu.Lock()
	m := ts.players[0]
	ts.mu.Unlock()

	inShop := *m.now.Load()
	inShop.inCashShop = true
	m.now.Store(&inShop)
	info := rt.StatusInfo()
	if len(info.Worlds) != 1 || info.Worlds[0].Players != 1 || info.Worlds[0].Channels[0].Players != 0 {
		t.Errorf("worlds %+v", info.Worlds)
	}
	if len(info.Accounts) != 1 || info.Accounts[0] != 1 {
		t.Errorf("accounts %v", info.Accounts)
	}
	if n := rt.Notice("hello"); n != 0 {
		t.Errorf("%d got the notice", n)
	}
	c.expectSilence()

	block := make(chan struct{})
	defer close(block)
	if !m.session.post(func(*Player) { <-block }) {
		t.Fatal("could not post")
	}
	list := rt.OnlineCharacters()
	want := admin.LiveCharacter{ID: 1, Name: "Admin", MapID: 200082200, Channel: 1, GM: 6, Busy: true}
	if len(list) != 1 || list[0] != want {
		t.Errorf("characters %+v", list)
	}
	if online, err := rt.SetGMLevel("Admin", 1); online || err == nil {
		t.Errorf("GM level of a busy player: %v %v", online, err)
	}
	if online, err := rt.SetGMLevel("Nobody", 1); online || err != nil {
		t.Errorf("GM level of nobody: %v %v", online, err)
	}
	if rt.IsOnline("Nobody") || rt.Kick("Nobody", "x") {
		t.Error("Nobody is in the game")
	}
}

// adminGame has a character of the test database enter a live server.
func adminGame(t *testing.T) (db *DB, ts *testServer, a *adminPage, c *testClient, account, id int32, name string) {
	t.Helper()
	db = openTestDB(t)
	account, id = addThrowaway(t, db)
	name = storedName(t, db, id)
	store := newFakeStore()
	store.players[id] = func() *Player {
		p := seedAdmin()
		p.Char.ID, p.Char.AccountID, p.Char.Name = id, account, name
		p.Char.SetGMLevel(0)
		p.Char.Level = 77
		return p
	}
	ts = startServer(t, store, testMaps, fakeData{}, nil)
	a = openAdminPage(t, ts, db.sql, func(bool) {})
	c, _ = ts.enter(t, account, id)
	return db, ts, a, c, account, id, name
}

func adminCount(t *testing.T, db *DB, query string, args ...any) (n int) {
	t.Helper()
	if err := db.sql.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(query, err)
	}
	return n
}

func TestAdminPageSetsGMLevelInGame(t *testing.T) {
	db, ts, a, c, account, id, name := adminGame(t)
	if _, err := db.sql.ExecContext(t.Context(), "UPDATE accounts SET bot = 1 WHERE id = ?", account); err != nil {
		t.Fatal(err)
	}
	if st := a.ok("GET", "/api/status", ""); st["bots"] != 1.0 {
		t.Errorf("bots %v", st["bots"])
	}
	listed := func() map[string]any {
		out := a.ok("GET", "/api/players?status=online&q="+name, "")
		players, _ := out["players"].([]any)
		if len(players) != 1 {
			t.Fatalf("players %v", out)
		}
		return players[0].(map[string]any)
	}
	// what the game knows, not the database's level 1
	if p := listed(); p["level"] != 77.0 || p["mapName"] != "The Sky" || p["channel"] != 1.0 || p["gm"] != 0.0 {
		t.Errorf("listed %v", p)
	}

	a.ok("POST", "/api/players/gm", `{"name":"`+name+`","level":3}`)
	told := adminPacket(opcodes.Send_SERVERMESSAGE, []byte{0}, "You are now a level 3 GM. See @commands for a list of available commands.")
	if packets, _ := c.receiveAll(quietPeriod); !adminGot(packets, told) {
		t.Errorf("not told: %x", packets)
	}
	if p := listed(); p["gm"] != 3.0 {
		t.Errorf("GM level listed %v", p["gm"])
	}
	ts.mu.Lock()
	m := ts.players[0]
	ts.mu.Unlock()
	saved, err := ask(t.Context(), m.session, func(p *Player) int32 { return p.Char.GMLevel })
	if err != nil || saved != 3 || m.gmLevel.Load() != 3 {
		t.Errorf("GM level %d and %d, %v", saved, m.gmLevel.Load(), err)
	}
	if n := adminCount(t, db, "SELECT gm FROM characters WHERE id = ?", id); n != 3 {
		t.Errorf("stored GM level %d", n)
	}

	a.ok("POST", "/api/players/gm", `{"name":"`+name+`","level":0}`)
	told = adminPacket(opcodes.Send_SERVERMESSAGE, []byte{0}, "You are no longer a GM.")
	if packets, _ := c.receiveAll(quietPeriod); !adminGot(packets, told) {
		t.Errorf("not told: %x", packets)
	}
}

// A ban for good of a character in the game bans its machines, but for the filtered
// ones, and disconnects it.
func TestAdminPageBansPlayerInGame(t *testing.T) {
	db, ts, a, c, account, _, name := adminGame(t)
	ctx := t.Context()
	// addresses of this test's own
	banned, filtered := "BA-"+name, "FI-"+name
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.sql.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(query, err)
		}
	}
	exec("UPDATE accounts SET macs = ? WHERE id = ?", banned+", "+filtered, account)
	cleanRows(t, db, "DELETE FROM macbans WHERE mac IN (?, ?)", banned, filtered)
	cleanRows(t, db, "DELETE FROM macfilters WHERE filter = ?", "FI-"+name+".*")
	exec("INSERT INTO macfilters (filter) VALUES (?)", "FI-"+name+".*")

	a.ok("POST", "/api/players/ban", `{"name":"`+name+`","reason":"cheats"}`)
	if n := adminCount(t, db, "SELECT COUNT(*) FROM macbans WHERE mac = ? AND aid = ?", banned, account); n != 1 {
		t.Errorf("%d bans of the machine", n)
	}
	if n := adminCount(t, db, "SELECT COUNT(*) FROM macbans WHERE mac = ?", filtered); n != 0 {
		t.Error("banned a filtered address")
	}
	if n := adminCount(t, db, "SELECT banned FROM accounts WHERE id = ?", account); n != 1 {
		t.Errorf("banned %d", n)
	}
	if n := ts.playerCount(); n != 0 {
		t.Errorf("%d players after the ban", n)
	}
	packets, closed := c.receiveAll(answerWait)
	police := adminPacket(opcodes.Send_DATA_CRC_CHECK_FAILED, nil, "You have been banned permanently.\r\nReason: cheats")
	if !closed || !adminGot(packets, police) {
		t.Errorf("closed %v after %x", closed, packets)
	}
}

// The page reads the game while the player changes it; run it with -race.
func TestAdminPageWhileThePlayerPlays(t *testing.T) {
	ts := startServer(t, newFakeStore(), testMaps, fakeData{}, nil)
	a := openAdminPage(t, ts, nil, func(bool) {})
	c, _ := ts.enter(t, 1, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(io.Discard, c.conn)
	}()
	rt := ts.AdminRuntime(func(bool) {}, nil)
	for i := range 50 {
		c.send(generalChatRequest("hello", 0))
		if len(rt.OnlineCharacters()) != 1 {
			t.Fatal("the player is gone")
		}
		if _, err := rt.SetGMLevel("Admin", i%7); err != nil {
			t.Fatal(err)
		}
		a.ok("GET", "/api/status", "")
		a.ok("POST", "/api/notice", `{"text":"x"}`)
	}
	a.ok("POST", "/api/players/kick", `{"name":"Admin"}`)
	<-done
}

func TestPlaceNames(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "String"), 0o755); err != nil {
		t.Fatal(err)
	}
	const names = `{"maple":{"10000":{"mapName":"Mushroom Town"}},"victoria":{"100000000":{"mapName":"Henesys"}}}`
	if err := os.WriteFile(filepath.Join(dir, "String", "Map.img.json"), []byte(names), 0o600); err != nil {
		t.Fatal(err)
	}
	name := PlaceNames(dir, discard)
	for id, want := range map[int32]string{10000: "Mushroom Town", 100000000: "Henesys", 100000001: ""} {
		if got := name(id); got != want {
			t.Errorf("map %d is %q, want %q", id, got, want)
		}
	}
	if got := PlaceNames(t.TempDir(), discard)(10000); got != "" {
		t.Errorf("without names: %q", got)
	}
	for id, want := range map[int32]string{
		200000000: "ossyria", 300000000: "elin", 540000000: "singapore", 600000000: "MasteriaGL",
		677000000: "Episode1GL", 670000000: "weddingGL", 680100000: "etc", 682000000: "HalloweenGL",
		683000000: "event", 800000000: "jp", 889100000: "etc", 910000000: "etc", 400000000: "etc",
	} {
		if got := placeRegion(id); got != want {
			t.Errorf("region of %d is %q, want %q", id, got, want)
		}
	}
}
