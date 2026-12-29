package login

import (
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// The scripts below ran against the Java server, on a database seeded with
// testdata/seed.sql, and its answers are kept in testdata/*.golden. TestJavaParity runs
// them against this server with an in-memory store of the same content.
//
// Two more modes need a throwaway copy of the Java server, never the live one (they
// write): VOYAGE_PARITY_RECORD_<SCRIPT>=host:port records the answers again, and
// VOYAGE_PARITY_DB_<SCRIPT>=dsn runs this server on a real database seeded alike.
var parityScripts = map[string]struct {
	config func(*Config)
	steps  []step
}{
	"plain": {func(*Config) {}, []step{
		connect("new account"),
		{"relog", request(opcodes.Recv_RELOG), 1},
		{"server list before login", request(opcodes.Recv_SERVERLIST_REQUEST), 0},
		{"unknown account registers and needs the terms", passwordRequest("parity", "secret"), 1},
		{"accept the terms", requestBytes(opcodes.Recv_ACCEPT_TOS, 1), 1},
		{"set gender", requestBytes(opcodes.Recv_SET_GENDER, 1, 1), 1},
		{"set gender again", requestBytes(opcodes.Recv_SET_GENDER, 1, 0), 0},
		{"relog while in", request(opcodes.Recv_RELOG), 0},
		{"server list", request(opcodes.Recv_SERVERLIST_REQUEST), 4},
		{"server list again", request(opcodes.Recv_SERVERLIST_REREQUEST), 4},
		{"status of world 0", serverStatusRequest(0), 1},
		{"status of world 5", serverStatusRequest(5), 1},
		{"status of world -1", serverStatusRequest(-1), 1},
		{"characters, none", requestBytes(opcodes.Recv_CHARLIST_REQUEST, 2, 0, 0), 1},
		{"characters, bad channel", requestBytes(opcodes.Recv_CHARLIST_REQUEST, 2, 0, 9), 1},
		{"characters, bad world", requestBytes(opcodes.Recv_CHARLIST_REQUEST, 2, 7, 0), 1},
		{"after login", requestBytes(opcodes.Recv_AFTER_LOGIN, 1, 1), 1},
		{"after login, any PIN", afterLoginRequest(1, 0, "0000"), 1},
		{"truncated packet", requestBytes(opcodes.Recv_CHARLIST_REQUEST, 2), 0},
		{"bad host string", charSelectRequest(1, "nonsense"), 1},
		{"someone else's character", charSelectRequest(1, testHost), closes},

		connect("admin"),
		{"wrong password", passwordRequest("admin", "wrong"), 1},
		{"right password, other case", passwordRequest("ADMIN", "parity-test"), 1},
		{"admin's characters", requestBytes(opcodes.Recv_CHARLIST_REQUEST, 2, 0, 1), 1},
		{"select a character", charSelectRequest(1, testHost), 1},
		connect("admin again, still moving to a channel"),
		{"first try", passwordRequest("admin", "parity-test"), 1},
		{"second try", passwordRequest("admin", "parity-test"), 1},
		{"back out", requestBytes(opcodes.Recv_AFTER_LOGIN, 0), 0},
		{"in again", passwordRequest("admin", "parity-test"), 1},
		connect("admin after hanging up"),
		{"login", passwordRequest("admin", "parity-test"), 1},

		connect("odd accounts"),
		{"banned", passwordRequest("banned", "pw"), 1},
		{"banned for a time", passwordRequest("tempban", "pw"), 1},
		{"plain text password, terms not accepted", passwordRequest("oldplain", "pw"), 1},
		{"sha1 password", passwordRequest("oldsha1", "pw"), 1},
		connect("migrated"),
		{"sha1 password, now bcrypt", passwordRequest("oldsha1", "pw"), 1},
		connect("terms already accepted"),
		{"wrong password", passwordRequest("oldsha1", "x"), 1},
		{"accept the terms", requestBytes(opcodes.Recv_ACCEPT_TOS, 1), 0},
		{"wrong password 2", passwordRequest("oldsha1", "x"), 1},
		{"wrong password 3", passwordRequest("oldsha1", "x"), 1},
		{"wrong password 4", passwordRequest("oldsha1", "x"), 1},
		{"one too many", passwordRequest("oldsha1", "pw"), 1},
	}},
	"pin": {func(c *Config) { c.EnablePIN, c.EnablePIC = true, true }, []step{
		connect("first login"),
		{"login", passwordRequest("admin", "parity-test"), 1},
		{"after login, no PIN yet", requestBytes(opcodes.Recv_AFTER_LOGIN, 1, 1), 1},
		{"register a PIN", registerPINRequest("1234"), 1},
		{"login again", passwordRequest("admin", "parity-test"), 1},
		{"after login", requestBytes(opcodes.Recv_AFTER_LOGIN, 1, 1), 1},
		{"wrong PIN", afterLoginRequest(1, 0, "0000"), 1},
		{"change with a wrong PIN", afterLoginRequest(2, 0, "0000"), 1},
		{"right PIN", afterLoginRequest(1, 0, "1234"), 1},
		{"change with the PIN", afterLoginRequest(2, 0, "1234"), 1},
		{"characters, no PIC yet", requestBytes(opcodes.Recv_CHARLIST_REQUEST, 2, 0, 2), 1},
		{"register a PIC", registerPICRequest(1, "123456"), 1},
		connect("PIN given lately"),
		{"still moving", passwordRequest("admin", "parity-test"), 1},
		{"login", passwordRequest("admin", "parity-test"), 1},
		{"characters, PIC set", requestBytes(opcodes.Recv_CHARLIST_REQUEST, 2, 0, 2), 1},
		{"wrong PIC", charSelectWithPICRequest("000000", 1), 1},
		{"right PIC", charSelectWithPICRequest("123456", 1), 1},
		connect("PIC given lately"),
		{"still moving", passwordRequest("admin", "parity-test"), 1},
		{"login", passwordRequest("admin", "parity-test"), 1},
		{"characters", requestBytes(opcodes.Recv_CHARLIST_REQUEST, 2, 0, 0), 1},
		{"registering another PIC", registerPICRequest(1, "999999"), closes},
	}},
}

func goldenFile(name string) string {
	return filepath.Join("testdata", name+".golden")
}

func readGolden(t *testing.T, name string) []string {
	t.Helper()
	want, err := os.ReadFile(goldenFile(name))
	if err != nil {
		t.Fatal(err)
	}
	return lines(string(want))
}

// startServer runs a server on a free port until the test ends.
func startServer(t *testing.T, cfg Config, store Store, tune func(*Server)) (addr string) {
	t.Helper()
	srv, err := New(cfg, store, slogTo(t))
	if err != nil {
		t.Fatal(err)
	}
	if tune != nil {
		tune(srv)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- srv.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		if err := <-ended; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return ln.Addr().String()
}

func cheapHashes(srv *Server) { srv.bcryptCost = bcrypt.MinCost }

func slogTo(t *testing.T) *slog.Logger {
	return slog.New(slog.NewTextHandler(testWriter{t}, nil))
}

// testWriter sends the server's log to the test's.
type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

func TestJavaParity(t *testing.T) {
	for name, script := range parityScripts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cfg := DefaultConfig()
			script.config(&cfg)
			compareLines(t, play(t, startServer(t, cfg, seededStore(), cheapHashes), script.steps), readGolden(t, name))
		})
	}
}

func TestJavaParityOnRealDatabase(t *testing.T) {
	for name, script := range parityScripts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dsn := os.Getenv("VOYAGE_PARITY_DB_" + strings.ToUpper(name))
			if dsn == "" {
				t.Skip("needs a throwaway database: this test writes")
			}
			db, err := database.Open(t.Context(), dsn)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			cfg := DefaultConfig()
			script.config(&cfg)
			compareLines(t, play(t, startServer(t, cfg, db, nil), script.steps), readGolden(t, name))
		})
	}
}

func TestRecordJava(t *testing.T) {
	for name, script := range parityScripts {
		t.Run(name, func(t *testing.T) {
			addr := os.Getenv("VOYAGE_PARITY_RECORD_" + strings.ToUpper(name))
			if addr == "" {
				t.Skip("needs a throwaway Java server: this test writes")
			}
			got := strings.Join(play(t, addr, script.steps), "\n") + "\n"
			if err := os.WriteFile(goldenFile(name), []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		})
	}
}
