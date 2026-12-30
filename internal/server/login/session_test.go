package login

import (
	"encoding/hex"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// What the Java server answers, from tools/PacketCreator.java by way of testdata.
const (
	adminAuthSuccess = "00000000000000000100000000000000050061646d696e000000000000000000000000000000000000010000000102"
	pingPacket       = "1100"
)

// pipeConn is one end of an in-memory connection with an address of our choosing.
type pipeConn struct {
	net.Conn
	addr net.Addr
}

func (c pipeConn) RemoteAddr() net.Addr { return c.addr }

// startSession serves one in-memory connection and returns the client's end of it. The
// returned channel closes when the session has ended.
func startSession(t *testing.T, srv *Server, addr net.Addr) (net.Conn, <-chan struct{}) {
	t.Helper()
	client, server := net.Pipe()
	s := newSession(srv, pipeConn{server, addr})
	go s.run(t.Context())
	t.Cleanup(func() { _ = client.Close(); <-s.done })
	return client, s.done
}

func testServer(t *testing.T, cfg Config, store Store) *Server {
	t.Helper()
	srv, err := New(cfg, store, slogTo(t))
	if err != nil {
		t.Fatal(err)
	}
	srv.bcryptCost = bcrypt.MinCost
	return srv
}

func tcpAddr(ip string) net.Addr { return &net.TCPAddr{IP: net.ParseIP(ip), Port: 1234} }

func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(answerWait):
		t.Fatal("the session did not end")
	}
}

func wantState(t *testing.T, store *fakeStore, id int32, want database.LoginState) {
	t.Helper()
	if a, _ := store.get(id); a.state != want {
		t.Errorf("account %d has login state %d, want %d", id, a.state, want)
	}
}

func TestHelloBytes(t *testing.T) {
	// The Java class gave these bytes for the same IVs (net/packet's TestGoldenPackets).
	got := hex.EncodeToString(hello([4]byte{1, 2, 3, 4}, [4]byte{5, 6, 7, 8}).Bytes())
	if want := "0e005300010031050607080102030408"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestPipeLogin(t *testing.T) {
	store := seededStore()
	conn, done := startSession(t, testServer(t, DefaultConfig(), store), tcpAddr("127.0.0.1"))
	c := handshake(t, conn)
	c.send(passwordRequest("admin", "nope"))
	c.expect("0000040000000000")
	c.send(passwordRequest("admin", "parity-test"))
	c.expect(adminAuthSuccess)
	wantState(t, store, 1, database.LoggedIn)
	_ = conn.Close()
	waitDone(t, done)
	wantState(t, store, 1, database.NotLoggedIn)
}

func TestLeavingForAChannelKeepsTheState(t *testing.T) {
	store := seededStore()
	conn, done := startSession(t, testServer(t, DefaultConfig(), store), tcpAddr("127.0.0.1"))
	c := handshake(t, conn)
	c.send(passwordRequest("admin", "parity-test"))
	c.receive()
	c.send(requestBytes(opcodes.Recv_CHARLIST_REQUEST, 2, 0, 0))
	c.receive()
	c.send(charSelectRequest(1, testHost))
	c.receive()
	_ = conn.Close()
	waitDone(t, done)
	wantState(t, store, 1, database.ServerTransition)
	if a, _ := store.get(1); a.hwid != "ABCDEF12" || a.macs != testMACs {
		t.Errorf("stored hwid %q, macs %q", a.hwid, a.macs)
	}
}

func TestStaleTransitionLogsIn(t *testing.T) {
	store := seededStore()
	_ = store.SetLoginState(t.Context(), 1, database.ServerTransition, time.Now().Add(-31*time.Second))
	conn, _ := startSession(t, testServer(t, DefaultConfig(), store), tcpAddr("127.0.0.1"))
	c := handshake(t, conn)
	c.send(passwordRequest("admin", "parity-test"))
	c.expect(adminAuthSuccess)
}

func TestUnknownAddressIsRefused(t *testing.T) {
	conn, _ := startSession(t, testServer(t, DefaultConfig(), seededStore()), &net.UnixAddr{})
	c := handshake(t, conn)
	c.send(passwordRequest("admin", "parity-test"))
	c.expect("00000e0000000000")
}

func TestInvalidHeaderCloses(t *testing.T) {
	store := seededStore()
	conn, done := startSession(t, testServer(t, DefaultConfig(), store), tcpAddr("127.0.0.1"))
	c := handshake(t, conn)
	c.send(passwordRequest("admin", "parity-test"))
	c.receive()
	if _, err := conn.Write([]byte{1, 2, 3, 4}); err != nil {
		t.Fatal(err)
	}
	waitDone(t, done)
	wantState(t, store, 1, database.NotLoggedIn)
}

func TestIdlePing(t *testing.T) {
	store := seededStore()
	srv := testServer(t, DefaultConfig(), store)
	srv.timing.idle, srv.timing.pongWait = 60*time.Millisecond, 40*time.Millisecond
	conn, done := startSession(t, srv, tcpAddr("127.0.0.1"))
	c := handshake(t, conn)
	c.send(passwordRequest("admin", "parity-test"))
	c.expect(adminAuthSuccess)
	for range 3 {
		c.expect(pingPacket)
		c.send(request(opcodes.Recv_PONG))
	}
	c.expect(pingPacket)
	c.expectClosed()
	waitDone(t, done)
	wantState(t, store, 1, database.NotLoggedIn)
}

func TestLoginIdleLogsOut(t *testing.T) {
	store := seededStore()
	srv := testServer(t, DefaultConfig(), store)
	srv.timing.loginIdle, srv.timing.idleCheck = time.Millisecond, 100*time.Millisecond
	conn, _ := startSession(t, srv, tcpAddr("127.0.0.1"))
	c := handshake(t, conn)
	c.send(passwordRequest("admin", "parity-test"))
	c.expect(adminAuthSuccess)
	time.Sleep(200 * time.Millisecond)
	c.send(request(opcodes.Recv_RELOG)) // only answered when logged out, on a connection still open
	c.expect("160001")
	wantState(t, store, 1, database.NotLoggedIn)
	c.send(passwordRequest("admin", "parity-test")) // Java throws here
	c.expectSilence()
}

// An account whose stored state was reset can log in while its old session still is on.
func TestSecondLoginLogsTheFirstOut(t *testing.T) {
	store := seededStore()
	srv := testServer(t, DefaultConfig(), store)
	conn1, done1 := startSession(t, srv, tcpAddr("127.0.0.1"))
	first := handshake(t, conn1)
	first.send(passwordRequest("admin", "parity-test"))
	first.expect(adminAuthSuccess)
	_ = store.ClearLoginState(t.Context(), 1)

	conn2, _ := startSession(t, srv, tcpAddr("127.0.0.1"))
	second := handshake(t, conn2)
	second.send(passwordRequest("admin", "parity-test"))
	second.expect(adminAuthSuccess)
	wantState(t, store, 1, database.LoggedIn)
	first.send(request(opcodes.Recv_RELOG))
	first.expect("160001")
	_ = conn1.Close()
	waitDone(t, done1)
	wantState(t, store, 1, database.LoggedIn)
}

func TestBans(t *testing.T) {
	const refused = "0000030000000000"
	t.Run("ip", func(t *testing.T) {
		store := seededStore()
		store.ipBans = []string{"203.0."}
		conn, _ := startSession(t, testServer(t, DefaultConfig(), store), tcpAddr("203.0.113.9"))
		c := handshake(t, conn)
		c.send(passwordRequest("admin", "parity-test"))
		c.expect(refused)
		wantState(t, store, 1, database.NotLoggedIn)
	})
	for name, ban := range map[string]func(*fakeStore){
		"mac":  func(s *fakeStore) { s.macBans = []string{"66-77-88-99-AA-BB"} },
		"hwid": func(s *fakeStore) { s.hwidBans = []string{"ABCDEF12"} },
	} {
		t.Run(name, func(t *testing.T) {
			store := seededStore()
			ban(store)
			conn, _ := startSession(t, testServer(t, DefaultConfig(), store), tcpAddr("127.0.0.1"))
			c := handshake(t, conn)
			c.send(passwordRequest("admin", "parity-test"))
			c.receive()
			c.send(charSelectRequest(1, testHost))
			c.expectClosed()
		})
	}
}

func TestFailingStore(t *testing.T) {
	t.Run("lookup", func(t *testing.T) { // must not register the account anew
		store := seededStore()
		store.lookupErr = errors.New("busy")
		conn, _ := startSession(t, testServer(t, DefaultConfig(), store), tcpAddr("127.0.0.1"))
		c := handshake(t, conn)
		c.send(passwordRequest("admin", "parity-test"))
		c.expect("0000050000000000")
		if len(store.accounts) != 5 {
			t.Errorf("%d accounts, want 5", len(store.accounts))
		}
	})
	t.Run("login state", func(t *testing.T) { // Java prints the error and goes on
		store := seededStore()
		store.stateErr = errors.New("read only")
		conn, _ := startSession(t, testServer(t, DefaultConfig(), store), tcpAddr("127.0.0.1"))
		c := handshake(t, conn)
		c.send(passwordRequest("admin", "parity-test"))
		c.expect(adminAuthSuccess)
	})
}

func TestRegistrationOff(t *testing.T) {
	cfg := DefaultConfig()
	cfg.AutomaticRegister = false
	conn, _ := startSession(t, testServer(t, cfg, seededStore()), tcpAddr("127.0.0.1"))
	c := handshake(t, conn)
	c.send(passwordRequest("nobody", "x"))
	c.expect("0000050000000000")
}

func clientKey(key string) []byte {
	return append([]byte{'V', 'O', 'Y', 'A', 'G', 'E', 'K', 'E', 'Y', byte(len(key)), byte(len(key) >> 8)}, key...)
}

func TestClientKeyRequired(t *testing.T) {
	cfg := DefaultConfig()
	cfg.AuthenticatedClient, cfg.ClientKey = true, "the key"

	t.Run("right, in two parts", func(t *testing.T) {
		conn, _ := startSession(t, testServer(t, cfg, seededStore()), tcpAddr("127.0.0.1"))
		key := clientKey("the key")
		for _, part := range [][]byte{key[:4], key[4:]} {
			if _, err := conn.Write(part); err != nil {
				t.Fatal(err)
			}
		}
		c := handshake(t, conn)
		c.send(request(opcodes.Recv_RELOG))
		c.expect("160001")
	})
	noKeySet := cfg
	noKeySet.ClientKey = ""
	for name, tt := range map[string]struct {
		cfg  Config
		sent []byte
	}{
		"wrong":            {cfg, clientKey("the kex")},
		"no key":           {cfg, []byte("VOX")},
		"nothing in time":  {cfg, nil},
		"none configured":  {noKeySet, clientKey("")},
		"incomplete, late": {cfg, clientKey("the key")[:12]},
	} {
		t.Run(name, func(t *testing.T) {
			srv := testServer(t, tt.cfg, seededStore())
			srv.timing.keyWait = 100 * time.Millisecond
			conn, done := startSession(t, srv, tcpAddr("127.0.0.1"))
			go func() { _, _ = conn.Write(tt.sent) }()
			b := make([]byte, 1)
			if n, err := conn.Read(b); n != 0 || err == nil {
				t.Errorf("got an answer: %d bytes, err %v", n, err)
			}
			waitDone(t, done)
		})
	}
}

func TestClientKeyNotRequiredIsTakenOff(t *testing.T) {
	conn, _ := startSession(t, testServer(t, DefaultConfig(), seededStore()), tcpAddr("127.0.0.1"))
	c := handshake(t, conn)
	if _, err := conn.Write(clientKey("whatever")); err != nil {
		t.Fatal(err)
	}
	c.send(request(opcodes.Recv_RELOG))
	c.expect("160001")
}

// One write may hold several packets, and one packet several writes.
func TestFraming(t *testing.T) {
	conn, _ := startSession(t, testServer(t, DefaultConfig(), seededStore()), tcpAddr("127.0.0.1"))
	c := handshake(t, conn)
	relog := request(opcodes.Recv_RELOG).Bytes()
	both := append(c.ciphers.Send.EncodePacket(relog), c.ciphers.Send.EncodePacket(relog)...)
	go func() {
		for _, part := range [][]byte{both[:3], both[3:8], both[8:]} {
			_, _ = conn.Write(part)
		}
	}()
	c.expect("160001")
	c.expect("160001")
	c.send(request(0x7FFF)) // no such opcode
	c.send(requestBytes(opcodes.Recv_CREATE_CHAR))
	c.expectSilence()
}

func TestShutdownLogsOut(t *testing.T) {
	store := seededStore()
	t.Run("server", func(t *testing.T) { // its cleanup stops the server and waits
		conn, err := net.Dial("tcp", startServer(t, DefaultConfig(), store, nil))
		if err != nil {
			t.Fatal(err)
		}
		c := handshake(t, conn)
		c.send(passwordRequest("admin", "parity-test"))
		c.expect(adminAuthSuccess)
		wantState(t, store, 1, database.LoggedIn)
	})
	wantState(t, store, 1, database.NotLoggedIn)
}

func TestCheckPassword(t *testing.T) {
	const (
		// precomputed for "secret"
		sha1Hash   = "e5e9fa1ba31ecd1ae84f75caaa474f3a663f05f4"
		sha512Hash = "bd2b1aaf7ef4f09be9f52ce2d8d599674d81aa9d6a4421696dc4d93dd0619d682ce56b4d64a9ef097761ced99e0f67265b5f76085e5b0ee7ca4696b2ad6fe2b2"
	)
	goHash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, stored, password string
		want                   passwordMatch
		fails                  bool
	}{
		{"bcrypt", string(goHash), "secret", passwordRight, false},
		{"bcrypt, Java's prefix", strings.Replace(string(goHash), "$2a", "$2y", 1), "secret", passwordRight, false},
		// a published bcrypt test vector, so not made by this code
		{"bcrypt, known", "$2a$05$CCCCCCCCCCCCCCCCCCCCC.E5YPO9kmyuRGyh0XouQYb4YMJKvyOeW", "U*U", passwordRight, false},
		{"bcrypt, wrong", string(goHash), "Secret", passwordWrong, false},
		{"bcrypt, broken", "$2y$1", "secret", passwordWrong, true},
		{"sha1", sha1Hash, "secret", passwordRightOld, false},
		{"sha512", sha512Hash, "secret", passwordRightOld, false},
		{"plain", "secret", "secret", passwordRightOld, false},
		{"wrong", "secret", "other", passwordWrong, false},
		{"empty stored", "", "", passwordWrong, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := checkPassword(tt.stored, tt.password)
			if got != tt.want || (err != nil) != tt.fails {
				t.Errorf("got %v, err %v", got, err)
			}
		})
	}
}

func TestRemoteIP(t *testing.T) {
	for in, want := range map[string]string{
		"192.168.1.5":      "192.168.1.5",
		"::ffff:10.0.0.1":  "10.0.0.1",
		"::1":              "0:0:0:0:0:0:0:1",
		"2001:db8::ab:0:1": "2001:db8:0:0:0:ab:0:1",
	} {
		if got := remoteIP(tcpAddr(in)); got != want {
			t.Errorf("remoteIP(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestChannelAddr(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Worlds = append(cfg.Worlds, World{Channels: 2})
	cfg.Host, cfg.LANHost, cfg.LocalHost = "203.0.113.1", "192.168.0.2", "127.0.0.3"
	for _, tt := range []struct {
		remote         string
		world, channel int
		ip             string
		port           int
	}{
		{"127.0.0.1", 0, 1, "127.0.0.3", 7575},
		{"192.168.9.9", 0, 3, "192.168.0.2", 7577},
		{"172.32.0.1", 1, 2, "203.0.113.1", 7676},
		{"8.8.8.8", 1, 1, "203.0.113.1", 7675},
	} {
		ip, port, err := cfg.ChannelAddr(tt.remote, tt.world, tt.channel)
		if err != nil || len(ip) != net.IPv4len || !ip.Equal(net.ParseIP(tt.ip)) || port != tt.port {
			t.Errorf("%+v: got %v:%d, err %v", tt, ip, port, err)
		}
	}
	if _, _, err := cfg.ChannelAddr("8.8.8.8", 0, -1); err == nil {
		t.Error("no error without a channel")
	}
}

func TestWorldCapacity(t *testing.T) {
	if got := (&World{Channels: 3}).capacityStatus(100, 0); got != 0 {
		t.Errorf("empty world: %d", got)
	}
	if got := (&World{}).capacityStatus(100, 0); got != 2 {
		t.Errorf("world without channels: %d", got)
	}
}

func TestLoginBypassExpires(t *testing.T) {
	var b loginBypass
	b.register("h", 1, true, 0)
	if b.allowed("h", 1, false) {
		t.Error("allowed with bypassing off")
	}
	b.register("h", 1, false, time.Hour)
	if !b.allowed("h", 1, false) || b.allowed("h", 1, true) || b.allowed("other", 1, false) {
		t.Error("a PIN must allow skipping the PIN alone, on that machine")
	}
	b.register("h", 2, true, time.Nanosecond)
	time.Sleep(time.Millisecond)
	if b.allowed("h", 2, true) {
		t.Error("allowed after it expired")
	}
}

func TestConfigFromEnv(t *testing.T) {
	t.Setenv("VOYAGE_LOGIN_PORT", "8485")
	t.Setenv("VOYAGE_CLIENT_KEY", "k")
	cfg, err := ConfigFromEnv()
	if err != nil || cfg.Port != 8485 || !cfg.AuthenticatedClient || cfg.ClientKey != "k" {
		t.Errorf("cfg %+v, err %v", cfg, err)
	}
	t.Setenv("VOYAGE_LOGIN_PORT", "99999")
	if _, err := ConfigFromEnv(); err == nil {
		t.Error("no error for a bad port")
	}
}
