package admin

// Tests of the admin page's routes through the real handler. The settings and
// validation tests need no database; the others make their own rows.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/dtmirizzi/voyage-go/internal/database"
)

// liveGame stands for the running game servers behind the Runtime interface.
type liveGame struct {
	mu        sync.Mutex
	online    []LiveCharacter
	status    StatusInfo
	kicks     []string // "name: reason"
	notices   []string
	shutdowns chan bool
}

func (g *liveGame) OnlineCharacters() []LiveCharacter { return g.online }
func (g *liveGame) StatusInfo() StatusInfo            { return g.status }
func (g *liveGame) Kick(name, reason string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, c := range g.online {
		if c.Name == name {
			g.kicks = append(g.kicks, name+": "+reason)
			return true
		}
	}
	return false
}
func (g *liveGame) Notice(text string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.notices = append(g.notices, text)
	return len(g.online)
}
func (g *liveGame) Shutdown(restart bool) { g.shutdowns <- restart }
func (g *liveGame) IsOnline(name string) bool {
	return slices.ContainsFunc(g.online, func(c LiveCharacter) bool { return c.Name == name })
}
func (g *liveGame) SetGMLevel(name string, _ int) (bool, error) { return g.IsOnline(name), nil }

type adminAPI struct {
	t      *testing.T
	s      *Server
	cookie *http.Cookie
}

// signedInAPI builds a server and signs in to it.
func signedInAPI(t *testing.T, cfg Config, db *sql.DB, rt Runtime) *adminAPI {
	t.Helper()
	cfg.Password = "pw-for-test"
	a := &adminAPI{t: t, s: New(cfg, db, nil, rt, nil)}
	w := a.raw("POST", "/api/login", `{"password":"pw-for-test"}`)
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatalf("sign in: %d %s", w.Code, w.Body)
	}
	a.cookie = w.Result().Cookies()[0]
	return a
}

func (a *adminAPI) raw(method, path, body string) *httptest.ResponseRecorder {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("X-Voyage-Admin", "1")
	if a.cookie != nil {
		req.AddCookie(a.cookie)
	}
	w := httptest.NewRecorder()
	a.s.Handler().ServeHTTP(w, req)
	return w
}

// call makes a request and decodes the JSON answer. A body that is not a string is marshaled.
func (a *adminAPI) call(method, path string, body any) (int, map[string]any) {
	a.t.Helper()
	text, ok := body.(string)
	if !ok && body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			a.t.Fatal(err)
		}
		text = string(b)
	}
	w := a.raw(method, path, text)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		a.t.Fatalf("%s %s: %d, not JSON: %q", method, path, w.Code, w.Body)
	}
	return w.Code, out
}

// refuse asserts that a request is refused with the given status and words.
func (a *adminAPI) refuse(method, path string, body any, code int, msg string) {
	a.t.Helper()
	got, out := a.call(method, path, body)
	if got != code || out["error"] != msg {
		a.t.Errorf("%s %s %v: got %d %q, want %d %q", method, path, body, got, out["error"], code, msg)
	}
}

func (a *adminAPI) ok(method, path string, body any) map[string]any {
	a.t.Helper()
	code, out := a.call(method, path, body)
	if code != 200 {
		a.t.Fatalf("%s %s %v: %d %v", method, path, body, code, out)
	}
	return out
}

func TestRefusalsBeforeTheDatabase(t *testing.T) {
	a := signedInAPI(t, Config{}, nil, nil)
	const who, ban, gm = "Which character?", "A ban lasts from a minute to ten years, in whole minutes (or 0 for good).", "A GM level is 0 (a player) to 6."
	const acct, pass = "An account name is 4 to 12 letters and digits.", "A password is 4 to 12 letters, digits or symbols, with no spaces."
	for _, c := range []struct {
		method, path, body, msg string
	}{
		{"POST", "/api/players/kick", `[1]`, "That is not something to do."},
		{"POST", "/api/players/ban", `null`, "That is not something to do."},
		{"POST", "/api/players/unban", `{`, "That is not something to do."},
		{"POST", "/api/players/gm", `7`, "That is not something to do."},
		{"POST", "/api/accounts", `"x"`, "That is not something to do."},
		{"POST", "/api/notice", `x`, "That is not something to do."},
		{"POST", "/api/control", `x`, "That is not something to do."},
		{"PUT", "/api/settings", `x`, "That is not something to do."},
		{"POST", "/api/players/kick", `{}`, who},
		{"POST", "/api/players/ban", `{"name":"  "}`, who},
		{"POST", "/api/players/unban", `{"name":"fourteenletter"}`, who},
		{"POST", "/api/players/gm", `{"name":3}`, who},
		{"POST", "/api/players/ban", `{"name":"Bo","reason":"a\nb"}`, "A reason is one line of up to 100 characters."},
		{"POST", "/api/players/ban", `{"name":"Bo","reason":"` + strings.Repeat("x", 101) + `"}`, "A reason is one line of up to 100 characters."},
		{"POST", "/api/players/ban", `{"name":"Bo","minutes":"5"}`, ban},
		{"POST", "/api/players/ban", `{"name":"Bo","minutes":1.5}`, ban},
		{"POST", "/api/players/ban", `{"name":"Bo","minutes":-1}`, ban},
		{"POST", "/api/players/ban", `{"name":"Bo","minutes":5270401}`, ban},
		{"POST", "/api/players/gm", `{"name":"Bo"}`, gm},
		{"POST", "/api/players/gm", `{"name":"Bo","level":7}`, gm},
		{"POST", "/api/players/gm", `{"name":"Bo","level":-1}`, gm},
		{"POST", "/api/players/gm", `{"name":"Bo","level":1.5}`, gm},
		{"POST", "/api/accounts", `{"name":"abc","password":"secret","gender":0}`, acct},
		{"POST", "/api/accounts", `{"name":"abcd","password":"sec ret","gender":0}`, pass},
		{"POST", "/api/accounts", `{"name":"abcd","password":"abc","gender":0}`, pass},
		{"POST", "/api/accounts", `{"name":"abcd","password":"secret"}`, "Which gender?"},
		{"POST", "/api/accounts", `{"name":"abcd","password":"secret","gender":2}`, "Which gender?"},
		{"POST", "/api/accounts", `{"name":"abcd","password":"secret","gender":0.5}`, "Which gender?"},
		{"POST", "/api/notice", `{"text":"a\nb"}`, "A notice is one line of up to 200 characters."},
		{"POST", "/api/notice", `{"text":"` + strings.Repeat("x", 201) + `"}`, "A notice is one line of up to 200 characters."},
		{"POST", "/api/control", ``, "Restart or shutdown."},
		{"POST", "/api/players/kick", `{"name":"` + strings.Repeat(" ", bodyMax) + `"}`, "That is too much to send."},
	} {
		a.refuse(c.method, c.path, c.body, 400, c.msg)
	}
	// Without a game there is nothing to kick from, to tell or to stop, and none of
	// them answers that it was done.
	for path, body := range map[string]string{
		"/api/players/kick": `{"name":"Bo"}`,
		"/api/notice":       `{"text":"hello"}`,
		"/api/control":      `{"action":"restart"}`,
	} {
		a.refuse("POST", path, body, 503, noChannel)
	}
	// What would change something needs a database.
	for path, body := range map[string]string{
		"/api/players/ban":   `{"name":"Bo","minutes":null}`,
		"/api/players/unban": `{"name":"Bo"}`,
		"/api/players/gm":    `{"name":"Bo","level":1}`,
		"/api/accounts":      `{"name":"abcd","password":"secret","gender":1}`,
	} {
		a.refuse("POST", path, body, 500, "No database.")
	}
}

func TestKickNoticeStatusAndControlReachTheGame(t *testing.T) {
	since := time.UnixMilli(1700000000000)
	game := &liveGame{
		online: []LiveCharacter{{ID: 1, Name: "Bo"}},
		status: StatusInfo{Online: true, Since: since, Memory: map[string]int64{"used": 5, "max": 9},
			Worlds: []WorldStatus{{ID: 1, Players: 3, Channels: []ChannelStatus{{ID: 0, Players: 1}, {ID: 1, Players: 2}}}, {ID: 40, Players: 4}}},
		shutdowns: make(chan bool, 1),
	}
	a := signedInAPI(t, Config{AssetsDir: "/the/assets"}, nil, game)

	a.ok("POST", "/api/players/kick", `{"name":" Bo "}`)
	a.refuse("POST", "/api/players/kick", `{"name":"Cy"}`, 400, "Cy is not in the game.")
	if len(game.kicks) != 1 || game.kicks[0] != "Bo: You have been kicked from the server." {
		t.Errorf("kicks: %q", game.kicks)
	}
	a.ok("POST", "/api/notice", `{"text":"  maintenance soon  "}`)
	if len(game.notices) != 1 || game.notices[0] != "maintenance soon" {
		t.Errorf("notices: %q", game.notices)
	}

	st := a.ok("GET", "/api/status", nil)
	got, _ := json.Marshal(st)
	want := `{"assets":"/the/assets","bots":0,"customs":"","memory":{"max":9,"used":5},"online":true,"players":7,"since":1700000000000,` +
		`"worlds":[{"channels":[{"id":0,"players":1},{"id":1,"players":2}],"id":1,"name":"Bera","players":3},{"channels":[],"id":40,"name":"40","players":4}]}`
	if string(got) != want {
		t.Errorf("status:\n got %s\nwant %s", got, want)
	}

	for action, restart := range map[string]bool{"restart": true, "shutdown": false} {
		a.ok("POST", "/api/control", map[string]any{"action": action})
		select {
		case got := <-game.shutdowns:
			if got != restart {
				t.Errorf("%s: restart = %v", action, got)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s did not reach the game", action)
		}
	}

	// A game that reports no memory or start time still answers, with the page's own.
	game.status = StatusInfo{}
	st = a.ok("GET", "/api/status", nil)
	if m := st["memory"].(map[string]any); m["used"] != 0.0 || m["max"] != 0.0 {
		t.Errorf("memory: %v", m)
	}
	if st["since"] == 0.0 {
		t.Error("since should fall back to when the page started")
	}
}

func TestLogKeepsTheLastLinesAndCutsLongOnes(t *testing.T) {
	a := signedInAPI(t, Config{}, nil, nil)
	for i := range 2005 {
		a.s.appendLog("log", fmt.Sprint("line ", i))
	}
	long := a.s.appendLog("warn", strings.Repeat("y", 5000))
	if len(long.Text) != 4000 || long.N != 2006 {
		t.Errorf("line: n %d, %d bytes", long.N, len(long.Text))
	}
	var lines []any
	if err := json.Unmarshal(a.raw("GET", "/api/log", "").Body.Bytes(), &lines); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2006 || lines[0].(map[string]any)["n"] != 1.0 {
		t.Errorf("%d lines, first %v", len(lines), lines[0])
	}
}

func TestSessionRunsOut(t *testing.T) {
	a := signedInAPI(t, Config{}, nil, nil)
	a.raw("GET", "/api/log", "")
	a.s.mu.Lock()
	for id := range a.s.sessions {
		a.s.sessions[id] = time.Now().Add(-time.Second)
	}
	a.s.mu.Unlock()
	a.refuse("GET", "/api/log", nil, 401, "Sign in.")
	// A new sign-in clears the dead session away.
	a.ok("POST", "/api/login", `{"password":"pw-for-test"}`)
	if len(a.s.sessions) != 1 {
		t.Errorf("%d sessions kept", len(a.s.sessions))
	}
	a.refuse("POST", "/api/login", `[`, 400, "That is not something to do.")
}

func TestLockoutEndsAfterItsTime(t *testing.T) {
	s := New(Config{}, nil, nil, nil, nil)
	for range 5 {
		s.failNote(s.adminFails, "ip", time.Minute)
	}
	if s.failAllowed(s.adminFails, "ip", 5, time.Minute) {
		t.Error("five failures should lock")
	}
	s.adminFails["ip"] = failRec{count: 5, first: time.Now().Add(-2 * time.Minute)}
	if !s.failAllowed(s.adminFails, "ip", 5, time.Minute) || len(s.adminFails) != 0 {
		t.Error("the lock should be over and forgotten")
	}
	if got := clientIP(&http.Request{RemoteAddr: "no-port"}); got != "no-port" {
		t.Errorf("clientIP = %q", got)
	}
}

func TestConfigAndStart(t *testing.T) {
	t.Setenv("ADMIN_HOST", "127.0.0.1")
	t.Setenv("ADMIN_PORT", "not a number")
	t.Setenv("ADMIN_PASSWORD", "pw")
	t.Setenv("BOT_API_KEY", "key")
	got := ConfigFromEnv(DefaultConfig())
	if want := (Config{Host: "127.0.0.1", Port: 8585, Password: "pw", BotKey: "key"}); got != want {
		t.Errorf("config %+v, want %+v", got, want)
	}
	t.Setenv("ADMIN_PORT", "9000")
	if p := ConfigFromEnv(DefaultConfig()).Port; p != 9000 {
		t.Errorf("port %d", p)
	}

	tokens := NewTokens()
	if s := New(Config{Port: 1}, nil, tokens, nil, nil); s.Tokens() != tokens || s.Addr() != "0.0.0.0:1" {
		t.Errorf("new server: %s", s.Addr())
	}
	if err := New(Config{}, nil, nil, nil, nil).Start(t.Context()); err == nil {
		t.Error("a port of 0 should not start")
	}
	if err := New(Config{Port: 1}, nil, nil, nil, nil).Start(t.Context()); err != nil {
		t.Errorf("without a password the page is just off: %v", err)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	s := New(Config{Host: "127.0.0.1", Port: port, Password: "pw"}, nil, nil, nil, nil)
	if err := s.Start(t.Context()); err == nil {
		t.Error("a taken port should be an error")
	}
	_ = l.Close()

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Start(ctx) }()
	url := "http://" + s.Addr() + "/api/session"
	var res *http.Response
	for range 100 {
		if res, err = http.Get(url); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	cancel()
	if err := <-done; err != nil {
		t.Errorf("stop: %v", err)
	}
}

func TestTokenIsGoodOnceForItsAccount(t *testing.T) {
	tok := NewTokens()
	first, _ := tok.Mint(1)
	second, until := tok.Mint(1)
	if until <= time.Now().UnixMilli() {
		t.Error("already over")
	}
	if tok.Use(1, first) {
		t.Error("a replaced token was taken")
	}
	if tok.Use(1, "") || tok.Use(2, second) || (*Tokens)(nil).Use(1, second) {
		t.Error("taken for the wrong account")
	}
	if !tok.Use(1, second) || tok.Use(1, second) {
		t.Error("should work exactly once")
	}
	third, _ := tok.Mint(3)
	tok.m[3] = tokenEntry{digest: digestHex(third), until: time.Now().Add(-time.Second)}
	if tok.Use(3, third) {
		t.Error("an old token was taken")
	}
	tok.m[4] = tokenEntry{until: time.Now().Add(-time.Second)}
	tok.Mint(5)
	if _, kept := tok.m[4]; kept {
		t.Error("an old token should be swept when another is made")
	}
}

// ---- with a database ----

// adminDB is testDB plus a short random tag that keeps one test's rows apart.
func adminDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	db, err := sql.Open("mysql", database.TestDSN())
	if err != nil {
		t.Skipf("no test database: %v", err)
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		t.Skipf("no test database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, fmt.Sprintf("a%05x", rand.IntN(1<<20))
}

func exec(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	res, err := db.Exec(q, args...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	id, _ := res.LastInsertId()
	return int(id)
}

// account makes an account and removes it, with its characters and their things, afterwards.
func account(t *testing.T, db *sql.DB, name string, bot int) int {
	t.Helper()
	id := exec(t, db, "INSERT INTO accounts (name, password, bot) VALUES (?, 'x', ?)", name, bot)
	t.Cleanup(func() {
		for _, q := range []string{
			"DELETE e FROM inventoryequipment e JOIN inventoryitems i ON i.inventoryitemid = e.inventoryitemid JOIN characters c ON c.id = i.characterid WHERE c.accountid = ?",
			"DELETE i FROM inventoryitems i JOIN characters c ON c.id = i.characterid WHERE c.accountid = ?",
			"DELETE s FROM skills s JOIN characters c ON c.id = s.characterid WHERE c.accountid = ?",
			"DELETE FROM characters WHERE accountid = ?",
			"DELETE FROM accounts WHERE id = ?",
		} {
			exec(t, db, q, id)
		}
	})
	return id
}

func character(t *testing.T, db *sql.DB, aid int, name string) int {
	t.Helper()
	return exec(t, db, "INSERT INTO characters (accountid, name) VALUES (?, ?)", aid, name)
}

func names(out map[string]any) string {
	var s []string
	for _, p := range out["players"].([]any) {
		s = append(s, p.(map[string]any)["name"].(string))
	}
	return strings.Join(s, " ")
}

func TestPlayersListFiltersSortsAndPages(t *testing.T) {
	db, tag := adminDB(t)
	// Ann: offline warrior, seen. Ben: in the game. Cat: banned for good, GM. Dee: banned for a while, a bot.
	aAnn := account(t, db, tag+"zz", 0)
	aBen := account(t, db, tag+"yy", 0)
	aCat := account(t, db, tag+"xx", 0)
	aDee := account(t, db, tag+"ww", 1)
	ann, ben, cat, dee := tag+"Ann", tag+"Ben", tag+"Cat", tag+"Dee"
	character(t, db, aAnn, ann)
	benID := character(t, db, aBen, ben)
	character(t, db, aCat, cat)
	character(t, db, aDee, dee)
	exec(t, db, "UPDATE characters SET level=30, job=100, map=200, lastLogoutTime='2030-01-02 00:00:00' WHERE name=?", ann)
	exec(t, db, "UPDATE characters SET level=1, lastLogoutTime='2001-01-01 00:00:00' WHERE name=?", ben)
	exec(t, db, "UPDATE characters SET level=70, job=200, map=100, world=1, gm=3, lastLogoutTime='2030-01-01 00:00:00' WHERE name=?", cat)
	exec(t, db, "UPDATE characters SET level=50, job=300, map=100, lastLogoutTime='2001-01-01 00:00:00' WHERE name=?", dee)
	exec(t, db, "UPDATE accounts SET banned=1, banreason='cheating' WHERE id=?", aCat)
	exec(t, db, "UPDATE accounts SET tempban='2035-01-01 00:00:00', banreason='spam' WHERE id=?", aDee)

	game := &liveGame{online: []LiveCharacter{{ID: int32(benID), Name: ben, Level: 120, Job: 412, MapID: 300, MapName: "Lith", World: 0, Channel: 2}},
		status: StatusInfo{Worlds: []WorldStatus{{ID: 2}}}}
	a := signedInAPI(t, Config{}, db, game)
	list := func(query string) map[string]any {
		t.Helper()
		return a.ok("GET", "/api/players?q="+tag+"&"+query, nil)
	}
	join := func(s ...string) string { return strings.Join(s, " ") }

	for query, want := range map[string]string{
		"":                         join(ben, ann, cat, dee), // online, offline, banned; ties by name
		"sort=nonsense":            join(ben, ann, cat, dee),
		"sort=status&dir=desc":     join(cat, dee, ann, ben),
		"sort=name":                join(ann, ben, cat, dee),
		"sort=name&dir=desc":       join(dee, cat, ben, ann),
		"sort=account":             join(dee, cat, ben, ann),
		"sort=level":               join(ann, dee, cat, ben),
		"sort=job":                 join(dee, cat, ben, ann), // bowman, magician, thief, warrior
		"sort=map":                 join(cat, dee, ann, ben), // no map names offline, then by id
		"sort=world":               join(ann, ben, dee, cat),
		"sort=channel":             join(ann, cat, dee, ben),
		"sort=seen":                join(dee, cat, ann, ben), // never, then oldest first, in the game last
		"sort=seen&dir=desc":       join(ben, ann, cat, dee),
		"status=online":            ben,
		"status=offline&sort=name": join(ann, cat, dee),
		"status=banned":            join(cat, dee),
		"world=1":                  cat,
		"job=thief":                ben,
		"job=warrior":              ann,
		"gm=yes":                   cat,
		"gm=no&sort=name":          join(ann, ben, dee),
		"min=50&max=70":            join(cat, dee),
		"sort=name&size=3&page=1":  dee,
		"sort=name&size=3&page=9":  dee,
		"sort=name&size=3&page=-4": join(ann, ben, cat),
	} {
		if got := names(list(query)); got != want {
			t.Errorf("%q: %q, want %q", query, got, want)
		}
	}
	// The account name is searched too.
	if got := names(a.ok("GET", "/api/players?q="+strings.ToUpper(tag)+"XX", nil)); got != cat {
		t.Errorf("by account: %q", got)
	}

	out := list("sort=name&size=1000")
	if out["size"] != 200.0 || out["total"] != 4.0 || out["page"] != 0.0 {
		t.Errorf("paging: %v %v %v", out["size"], out["total"], out["page"])
	}
	if out["online"].(float64) < 1 || out["banned"].(float64) < 2 || out["characters"].(float64) < 4 {
		t.Errorf("counts: %v", out)
	}
	worlds := map[float64]string{}
	for _, w := range out["worlds"].([]any) {
		m := w.(map[string]any)
		worlds[m["id"].(float64)] = m["name"].(string)
	}
	if worlds[0] != "Scania" || worlds[1] != "Bera" || worlds[2] != "Broa" {
		t.Errorf("worlds: %v", worlds)
	}

	rows := out["players"].([]any)
	row := func(i int) map[string]any { return rows[i].(map[string]any) }
	if r := row(1); r["online"] != true || r["level"] != 120.0 || r["job"] != "Thief" || r["mapName"] != "Lith" || r["channel"] != 2.0 || r["seen"] != nil {
		t.Errorf("the one in the game should show what the game knows: %v", r)
	}
	if r := row(2); r["banned"] != true || r["reason"] != "cheating" || r["until"] != nil || r["gm"] != 3.0 || r["world"] != "Bera" {
		t.Errorf("banned for good: %v", r)
	}
	if r := row(3); r["banned"] != true || r["reason"] != "spam" || r["until"] == nil || r["bot"] != true || r["seen"] != nil {
		// Dee's logout is older than the character: it never logged out.
		t.Errorf("banned for a while: %v", r)
	}
}

func TestBanUnbanAndGM(t *testing.T) {
	db, tag := adminDB(t)
	aid := account(t, db, tag, 0)
	name := tag + "Zed"
	character(t, db, aid, name)
	game := &liveGame{online: []LiveCharacter{{Name: name}}}
	a := signedInAPI(t, Config{}, db, game)
	state := func() (banned, greason int, reason sql.NullString, until time.Time) {
		t.Helper()
		if err := db.QueryRow("SELECT banned, greason, banreason, tempban FROM accounts WHERE id=?", aid).Scan(&banned, &greason, &reason, &until); err != nil {
			t.Fatal(err)
		}
		return
	}
	gone := "There is no character called " + tag + "No."

	a.refuse("POST", "/api/players/ban", map[string]any{"name": tag + "No", "minutes": 5}, 400, gone)
	a.refuse("POST", "/api/players/ban", map[string]any{"name": tag + "No"}, 400, gone)
	a.refuse("POST", "/api/players/unban", map[string]any{"name": tag + "No"}, 400, gone)
	a.refuse("POST", "/api/players/gm", map[string]any{"name": tag + "No", "level": 2}, 400, gone)
	if len(game.kicks) != 0 {
		t.Fatalf("a refused ban kicked: %q", game.kicks)
	}

	a.ok("POST", "/api/players/ban", map[string]any{"name": name, "minutes": 120, "reason": " rude "})
	banned, greason, reason, until := state()
	if banned != 0 || greason != timedBanReason || reason.String != "Banned from the admin page for 2 hours: rude" || until.Before(time.Now()) {
		t.Errorf("timed: %d %d %q %v", banned, greason, reason.String, until)
	}
	if len(game.kicks) != 1 || game.kicks[0] != name+": You have been banned for 2 hours.\r\nReason: rude" {
		t.Errorf("a timed ban disconnects: %q", game.kicks)
	}

	a.ok("POST", "/api/players/ban", map[string]any{"name": name, "minutes": 0})
	if banned, _, reason, _ := state(); banned != 1 || reason.String != "Banned from the admin page permanently" {
		t.Errorf("for good: %d %q", banned, reason.String)
	}
	if len(game.kicks) != 2 || game.kicks[1] != name+": You have been banned permanently." {
		t.Errorf("kicks: %q", game.kicks)
	}

	exec(t, db, "INSERT INTO ipbans (ip, aid) VALUES (?, ?)", "/"+tag, fmt.Sprint(aid))
	exec(t, db, "INSERT INTO macbans (mac, aid) VALUES (?, ?)", tag, fmt.Sprint(aid))
	a.ok("POST", "/api/players/unban", map[string]any{"name": name})
	banned, _, _, until = state()
	if banned != -1 || until.Year() != 2005 {
		t.Errorf("unbanned: %d %v", banned, until)
	}
	var left int
	if err := db.QueryRow("SELECT (SELECT COUNT(*) FROM ipbans WHERE aid=?) + (SELECT COUNT(*) FROM macbans WHERE aid=?)", fmt.Sprint(aid), fmt.Sprint(aid)).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d address and machine bans left (%v)", left, err)
	}

	// Setting the level a character already has is not "no such character".
	for _, level := range []int{4, 4, 0} {
		a.ok("POST", "/api/players/gm", map[string]any{"name": name, "level": level})
		var gm int
		if err := db.QueryRow("SELECT gm FROM characters WHERE name=?", name).Scan(&gm); err != nil || gm != level {
			t.Errorf("gm %d, want %d (%v)", gm, level, err)
		}
	}
}

func TestNewAccountCanLogIn(t *testing.T) {
	db, tag := adminDB(t)
	a := signedInAPI(t, Config{}, db, nil)
	t.Cleanup(func() { exec(t, db, "DELETE FROM accounts WHERE name=?", tag) })
	body := map[string]any{"name": " " + tag + " ", "password": "s3cret!", "gender": 1}
	a.ok("POST", "/api/accounts", body)
	var hash string
	var gender, tos, bot int
	if err := db.QueryRow("SELECT password, gender, tos, bot FROM accounts WHERE name=?", tag).Scan(&hash, &gender, &tos, &bot); err != nil {
		t.Fatal(err)
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte("s3cret!")) != nil || gender != 1 || tos != 1 || bot != 0 {
		t.Errorf("row: %q %d %d %d", hash, gender, tos, bot)
	}
	a.refuse("POST", "/api/accounts", body, 400, "There is already an account called "+tag+".")
}

func TestAnUnreachableDatabaseIsReported(t *testing.T) {
	db, _ := adminDB(t)
	_ = db.Close()
	a := signedInAPI(t, Config{BotKey: "k"}, db, nil)
	a.refuse("GET", "/api/players", nil, 500, "Could not load players.")
	a.refuse("POST", "/api/players/gm", `{"name":"Bo","level":1}`, 500, "Could not set GM level.")
	a.refuse("POST", "/api/accounts", `{"name":"abcd","password":"secret","gender":1}`, 500, "Could not create account.")
	if st := a.ok("GET", "/api/status", nil); st["players"] != 0.0 || st["bots"] != 0.0 {
		t.Errorf("status: %v", st)
	}
	bots := botCaller(t, a.s)
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/bots", ""},
		{"POST", "/api/bots/accounts", `{"name":"abcd","gender":1}`},
		{"POST", "/api/bots/token", `{"account":"abcd"}`},
		{"DELETE", "/api/bots/accounts", `{"account":1}`},
		{"POST", "/api/bots/setup", `{"character":1}`},
	} {
		code, out := bots(c.method, c.path, c.body)
		if code != 500 || !strings.Contains(out["error"].(string), "database is closed") {
			t.Errorf("%s %s: %d %v", c.method, c.path, code, out)
		}
	}
}
