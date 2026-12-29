package channel

import (
	"context"
	"encoding/binary"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

// pipe runs a session on a connection in memory and returns the client's end.
func pipe(t *testing.T, change func(*Server)) (client net.Conn, ended chan struct{}) {
	t.Helper()
	srv := New(DefaultConfig(), newFakeStore(), testMaps, fakeData{}, &Handoff{}, discard)
	if change != nil {
		change(srv)
	}
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close() })
	ended = make(chan struct{})
	go func() {
		defer close(ended)
		newSession(srv, world.FromConfig(config.Default())[0].Channel(1), server).run(context.Background())
	}()
	return client, ended
}

func waitEnd(t *testing.T, ended <-chan struct{}) {
	t.Helper()
	select {
	case <-ended:
	case <-time.After(answerWait):
		t.Fatal("the session goes on")
	}
}

// A packet that comes in single bytes is put together, and two at once are taken apart.
func TestFraming(t *testing.T) {
	conn, ended := pipe(t, func(srv *Server) { srv.handoff.Put("null", testHWID) })
	c := handshake(t, conn)
	unknown := request(opcodes.RecvOpcode(0x7FFF))
	unknown.WriteZeroBytes(300)
	for _, b := range c.ciphers.Send.EncodePacket(unknown.Bytes()) {
		if _, err := conn.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	two := c.ciphers.Send.EncodePacket(request(opcodes.Recv_PONG).Bytes())
	two = append(two, c.ciphers.Send.EncodePacket(loggedInRequest(200).Bytes())...)
	if _, err := conn.Write(two); err != nil {
		t.Fatal(err)
	}
	// the account is not on its way here; the pets come while the character is loaded
	c.expect("ad00c8000000001e000000000000000280841e0000093d00")
	c.expect("09000700")
	_ = conn.Close()
	waitEnd(t, ended)
}

func TestBadHeaderEndsTheSession(t *testing.T) {
	conn, ended := pipe(t, nil)
	handshake(t, conn)
	if _, err := conn.Write([]byte{1, 2, 3, 4}); err != nil {
		t.Fatal(err)
	}
	waitEnd(t, ended)
}

func TestShortPacketIsDropped(t *testing.T) {
	conn, _ := pipe(t, nil)
	c := handshake(t, conn)
	for _, b := range [][]byte{{}, {0x14}, {0x14, 0, 1}} {
		if _, err := conn.Write(c.ciphers.Send.EncodePacket(b)); err != nil {
			t.Fatal(err)
		}
	}
	c.expectSilence()
}

func TestClientKey(t *testing.T) {
	key := func(k string) []byte {
		return append(binary.LittleEndian.AppendUint16([]byte(clientKeyMagic), uint16(len(k))), k...)
	}
	required := func(srv *Server) {
		srv.cfg.AuthenticatedClient, srv.cfg.ClientKey = true, "secret"
		srv.timing.keyWait = 100 * time.Millisecond
	}
	t.Run("right", func(t *testing.T) {
		conn, _ := pipe(t, required)
		if _, err := conn.Write(key("secret")); err != nil {
			t.Fatal(err)
		}
		handshake(t, conn)
	})
	t.Run("wrong", func(t *testing.T) {
		conn, ended := pipe(t, required)
		_, _ = conn.Write(key("guess"))
		waitEnd(t, ended)
	})
	t.Run("none", func(t *testing.T) {
		_, ended := pipe(t, required)
		waitEnd(t, ended)
	})
	t.Run("not asked for", func(t *testing.T) {
		conn, _ := pipe(t, nil)
		c := handshake(t, conn)
		if _, err := conn.Write(append(key("any"), c.ciphers.Send.EncodePacket(loggedInRequest(1).Bytes())...)); err != nil {
			t.Fatal(err)
		}
		c.expectSilence()
	})
}

func TestIdleClient(t *testing.T) {
	quick := func(srv *Server) { srv.timing.idle, srv.timing.pongWait = 60*time.Millisecond, 40*time.Millisecond }
	conn, ended := pipe(t, quick)
	c := handshake(t, conn)
	for range 3 {
		c.expect("1100")
		c.send(request(opcodes.Recv_PONG))
	}
	c.expect("1100")
	waitEnd(t, ended)
}

// A client that does not read is dropped once its queue is full, and nobody waits for it.
func TestSlowClientIsDropped(t *testing.T) {
	conn, server := net.Pipe()
	defer func() { _ = conn.Close() }()
	srv := New(DefaultConfig(), newFakeStore(), testMaps, fakeData{}, &Handoff{}, discard)
	s := newSession(srv, world.FromConfig(config.Default())[0].Channel(1), server)
	for range sendQueue + 1 {
		s.send(ping())
	}
	if _, err := conn.Read(make([]byte, 1)); err == nil {
		t.Error("the connection is still open")
	}
}

func TestLeaving(t *testing.T) {
	store := newFakeStore()
	ts := startServer(t, store, testMaps, fakeData{}, nil)
	c, _ := ts.enter(t, 20, 200)
	if ts.ch.PlayerCount() != 1 || store.state(20) != database.LoggedIn {
		t.Fatalf("%d players, state %d", ts.ch.PlayerCount(), store.state(20))
	}
	c.send(loggedInRequest(210)) // in the world the packet is not looked at
	c.expectSilence()
	_ = c.conn.Close()
	waitFor(t, func() bool { return store.state(20) == database.NotLoggedIn })
	if ts.ch.PlayerCount() != 0 || ts.playerCount() != 0 || !store.logouts[200].Equal(testNow) {
		t.Errorf("%d and %d players, logout at %v", ts.ch.PlayerCount(), ts.playerCount(), store.logouts[200])
	}
	if _, packets := ts.enter(t, 20, 200); opcodeOf(packets[1]) != opcodes.Send_SERVERMESSAGE {
		t.Error("coming back failed")
	}
}

func TestShutdownLogsOut(t *testing.T) {
	store := newFakeStore()
	ts := startServer(t, store, testMaps, fakeData{}, nil)
	c, _ := ts.enter(t, 20, 200)
	ts.enter(t, 21, 210)
	ts.stop()
	if store.state(20) != database.NotLoggedIn || store.state(21) != database.NotLoggedIn || len(store.logouts) != 2 {
		t.Errorf("states %v, logouts %v", store.states, store.logouts)
	}
	if _, closed := c.receiveAll(answerWait); !closed {
		t.Error("the client is still connected")
	}
}

func TestMigration(t *testing.T) {
	const arrived, refused, silence = "in", "09000700", ""
	for _, tt := range []struct {
		name    string
		prepare func(*testing.T, *testServer, *fakeStore)
		id      int32
		want    string
		state   database.LoginState // of account 1 afterwards
	}{
		{"arrives", func(t *testing.T, ts *testServer, _ *fakeStore) { ts.arrive(t, 1) }, 1, arrived, database.LoggedIn},
		{"no login", func(*testing.T, *testServer, *fakeStore) {}, 1, silence, database.NotLoggedIn},
		{"no login from there", func(t *testing.T, ts *testServer, _ *fakeStore) {
			ts.arrive(t, 1)
			ts.handoff.Take("127.0.0.1")
			ts.handoff.Put("127.0.0.2", testHWID)
		}, 1, silence, database.ServerTransition},
		{"no such character", func(t *testing.T, ts *testServer, _ *fakeStore) { ts.arrive(t, 1) }, 999, silence, database.ServerTransition},
		{"not on its way", func(_ *testing.T, ts *testServer, _ *fakeStore) { ts.handoff.Put("127.0.0.1", testHWID) }, 1, refused, database.NotLoggedIn},
		{"logged in elsewhere", func(t *testing.T, ts *testServer, f *fakeStore) {
			ts.arrive(t, 1)
			f.states[1] = database.LoggedIn
		}, 1, silence, database.LoggedIn},
		{"just in time", func(t *testing.T, ts *testServer, f *fakeStore) {
			ts.arrive(t, 1)
			f.since[1] = testNow.Add(-transitionTimeout)
		}, 1, arrived, database.LoggedIn},
		{"too late", func(t *testing.T, ts *testServer, f *fakeStore) {
			ts.arrive(t, 1)
			f.since[1] = testNow.Add(-transitionTimeout - time.Millisecond)
		}, 1, refused, database.NotLoggedIn},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := newFakeStore()
			ts := startServer(t, store, testMaps, fakeData{}, nil)
			tt.prepare(t, ts, store)
			c := dial(t, ts.addr)
			c.send(loggedInRequest(tt.id))
			if tt.want == silence {
				c.expectSilence() // and the connection stays open
			} else if got := c.receive(); tt.want == arrived && opcodeOf(got) != opcodes.Send_SERVERMESSAGE ||
				tt.want == refused && !slices.Equal(got, []byte{9, 0, 7, 0}) {
				t.Errorf("got %x", got)
			}
			waitFor(t, func() bool { return store.state(1) == tt.state })
		})
	}
}

// Two clients cannot use the same login at the same time.
func TestSimultaneousMigration(t *testing.T) {
	store := newFakeStore()
	store.checking = make(chan struct{})
	ts := startServer(t, store, testMaps, fakeData{}, nil)
	ts.arrive(t, 1)
	first := dial(t, ts.addr)
	first.send(loggedInRequest(1))
	<-store.checking
	ts.handoff.Put("127.0.0.1", testHWID)
	second := dial(t, ts.addr)
	second.send(loggedInRequest(1))
	second.expect("09000a00")
	store.checking <- struct{}{}
	if got := first.receive(); opcodeOf(got) != opcodes.Send_SERVERMESSAGE {
		t.Errorf("first got %x", got)
	}
}

func TestHandoff(t *testing.T) {
	var h Handoff
	h.Put("a", "1")
	h.Put("a", "2")
	h.Put("b", "3")
	if hwid, ok := h.Take("a"); hwid != "2" || !ok {
		t.Errorf("got %q, %v", hwid, ok)
	}
	if _, ok := h.Take("a"); ok {
		t.Error("taken twice")
	}
	h.hosts["b"] = machine{"3", time.Now()}
	if _, ok := h.Take("b"); ok {
		t.Error("expired, but there")
	}
}

func TestRemoteIP(t *testing.T) {
	for ip, want := range map[string]string{"127.0.0.1": "127.0.0.1", "::1": "0:0:0:0:0:0:0:1", "::ffff:1.2.3.4": "1.2.3.4"} {
		if got := RemoteIP(&net.TCPAddr{IP: net.ParseIP(ip)}); got != want {
			t.Errorf("%s: got %s", ip, got)
		}
	}
	if got := RemoteIP(&net.UnixAddr{}); !strings.EqualFold(got, "null") {
		t.Errorf("got %s", got)
	}
}
