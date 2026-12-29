package channel

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
)

const goldenFile = "testdata/enterworld.golden"

// playScript connects the characters of testdata/seed.sql one after the other and
// returns what each client got, as "step/client: packet". choose takes a character as
// far as the login server does: its account is then on its way to the channel.
func playScript(t *testing.T, addr string, quiet time.Duration, choose func(account, password string, characterID int32)) []string {
	t.Helper()
	var got []string
	clients := map[string]*testClient{}
	order := []string{"evan", "spouse", "admin", "stranger"}
	collect := func(step string) {
		t.Helper()
		for _, name := range order {
			c := clients[name]
			if c == nil {
				continue
			}
			packets, closed := c.receiveAll(quiet)
			for _, p := range packets {
				got = append(got, fmt.Sprintf("%s/%s: %s", step, name, hex.EncodeToString(p)))
			}
			if closed {
				got = append(got, fmt.Sprintf("%s/%s: closed", step, name))
				delete(clients, name)
			}
		}
		got = append(got, step+": end")
	}
	hangUp := func(step, name string) {
		_ = clients[name].conn.Close()
		delete(clients, name)
		collect(step)
	}

	clients["stranger"] = dial(t, addr)
	clients["stranger"].send(loggedInRequest(200))
	collect("no login")
	hangUp("stranger leaves", "stranger")

	choose("evan", "pw", 200)
	clients["evan"] = dial(t, addr)
	clients["evan"].send(loggedInRequest(200))
	collect("evan enters")

	choose("spouse", "pw", 210)
	clients["spouse"] = dial(t, addr)
	clients["spouse"].send(loggedInRequest(210))
	collect("spouse enters")

	clients["stranger"] = dial(t, addr)
	clients["stranger"].send(loggedInRequest(200)) // online: needs no login of its own to be looked at
	collect("already online")
	hangUp("stranger leaves again", "stranger")
	hangUp("spouse leaves", "spouse")

	choose("admin", "parity-test", 1)
	clients["stranger"] = dial(t, addr)
	clients["stranger"].send(loggedInRequest(210)) // another account's, and it isn't on its way
	collect("another character")
	hangUp("stranger leaves a third time", "stranger")
	clients["admin"] = dial(t, addr)
	clients["admin"].send(loggedInRequest(1)) // the login was used up by the stranger
	collect("login used up")
	hangUp("admin leaves", "admin")

	return got
}

// playAdmin is on its own, as the account is left on its way to the channel by playScript.
func playAdmin(t *testing.T, addr string, quiet time.Duration, choose func(account, password string, characterID int32)) []string {
	t.Helper()
	choose("admin", "parity-test", 1)
	c := dial(t, addr)
	c.send(loggedInRequest(1))
	packets, closed := c.receiveAll(quiet)
	var got []string
	for _, p := range packets {
		got = append(got, "gm enters/admin: "+hex.EncodeToString(p))
	}
	_ = c.conn.Close()
	return append(got, fmt.Sprintf("gm enters: closed %v", closed))
}

// TestRecordJava records what the Java server answers. Its database must have
// testdata/seed.sql, and is written to.
func TestRecordJava(t *testing.T) {
	login, channel := os.Getenv("VOYAGE_PARITY_RECORD_LOGIN"), os.Getenv("VOYAGE_PARITY_RECORD_CHANNEL")
	if login == "" || channel == "" {
		t.Skip("needs a throwaway Java server: this test writes")
	}
	choose := func(account, password string, id int32) {
		t.Helper()
		logInAndChoose(t, login, account, password, id)
		time.Sleep(300 * time.Millisecond)
	}
	got := playAdmin(t, channel, time.Second, choose)
	time.Sleep(time.Second)
	got = append(got, playScript(t, channel, time.Second, choose)...)
	if err := os.WriteFile(filepath.FromSlash(goldenFile), []byte(strings.Join(got, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

var (
	cashID = regexp.MustCompile(`..14502e00000000`)
	header = regexp.MustCompile(`^(.*: 7d00000000000101)0000.{24}(.*).{16}$`)
)

// normalize takes out of a recording what differs from run to run: the random seeds and
// the time of SET_FIELD, and cash ids, which count up from 777000000. It also drops the
// COOLDOWN that Java's timer sends for the seed's endless cooldown, as there are no
// timers yet.
func normalize(lines []string) []string {
	var out []string
	for _, l := range lines {
		if strings.Contains(l, ": ea00") {
			continue
		}
		l = header.ReplaceAllString(l, "$1 $2")
		out = append(out, cashID.ReplaceAllString(l, "<cash id>"))
	}
	return out
}

func compareWithJava(t *testing.T, got []string) {
	t.Helper()
	b, err := os.ReadFile(filepath.FromSlash(goldenFile))
	if err != nil {
		t.Fatal(err)
	}
	want := normalize(strings.Split(strings.TrimSpace(string(b)), "\n"))
	got = normalize(got)
	for i := range max(len(got), len(want)) {
		g, w := "nothing", "nothing"
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			at := 0
			for at < min(len(g), len(w)) && g[at] == w[at] {
				at++
			}
			from := max(at-80, 0)
			t.Fatalf("line %d (%.30s) differs from Java's at character %d\n got ...%.200s\nwant ...%.200s", i+1, w, at,
				g[min(from, len(g)):], w[min(from, len(w)):])
		}
	}
}

func playAll(t *testing.T, ts *testServer) []string {
	// The recording is of a freshly started server, so cash ids begin at their
	// first value whatever earlier tests did with the shared counter.
	character.ResetRunningCashID()
	accounts := map[string]int32{"admin": 1, "evan": 20, "spouse": 21}
	choose := func(account, _ string, _ int32) { ts.arrive(t, accounts[account]) }
	got := playAdmin(t, ts.addr, quietPeriod, choose)
	waitFor(t, func() bool { return ts.playerCount() == 0 })
	return append(got, playScript(t, ts.addr, quietPeriod, choose)...)
}

// TestLikeJava checks every byte the recorded clients got.
func TestLikeJava(t *testing.T) {
	compareWithJava(t, playAll(t, startServer(t, newFakeStore(), testMaps, fakeData{}, nil)))
}

// steadyCooldowns replaces what is left of the seed's cooldown, which changes with time.
type steadyCooldowns struct{ *DB }

func (s steadyCooldowns) Player(ctx context.Context, id int32) (*Player, error) {
	p, err := s.DB.Player(ctx, id)
	if err == nil && len(p.Cooldowns) > 0 {
		p.Cooldowns = seedCooldowns(time.Now())
	}
	return p, err
}

// TestLikeJavaWithDatabase is TestLikeJava with the real database code, on a fresh
// throwaway database with testdata/seed.sql, and the real game data in ASSETS_PATH.
func TestLikeJavaWithDatabase(t *testing.T) {
	dsn, dir := os.Getenv("VOYAGE_PARITY_DB"), os.Getenv("ASSETS_PATH")
	if dsn == "" || dir == "" {
		t.Skip("needs a throwaway database in VOYAGE_PARITY_DB: this test writes")
	}
	db, err := OpenDB(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg, err := gamemap.NewRegistryFromAssets(dir)
	if err != nil {
		t.Fatal(err)
	}
	data, err := OpenAssets(dir, discard)
	if err != nil {
		t.Fatal(err)
	}
	ts := startServer(t, steadyCooldowns{db}, GameMaps{reg}, data, func(srv *Server) { srv.now = time.Now })
	started := time.Now().Truncate(time.Second)
	compareWithJava(t, playAll(t, ts))
	ts.stop()

	var logouts, unread int
	if _, err := db.one(t.Context(), []any{&logouts},
		"SELECT COUNT(*) FROM characters WHERE id IN (1, 200, 210) AND lastLogoutTime >= ?", started); err != nil {
		t.Fatal(err)
	}
	if _, err := db.one(t.Context(), []any{&unread}, "SELECT COUNT(*) FROM dueypackages WHERE Checked = 1"); err != nil {
		t.Fatal(err)
	}
	if logouts != 3 || unread != 0 {
		t.Errorf("%d last logouts stored, %d parcels not told about", logouts, unread)
	}
	// the script leaves the admin's account on its way to the channel
	for account, want := range map[int32]database.LoginState{1: database.ServerTransition, 20: database.NotLoggedIn, 21: database.NotLoggedIn} {
		if state, _, err := db.AccountLoginState(t.Context(), account); err != nil || state != want {
			t.Errorf("account %d ends in state %d, %v, want %d", account, state, err, want)
		}
	}
}
