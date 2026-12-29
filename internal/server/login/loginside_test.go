package login

import (
	"bytes"
	"encoding/hex"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const viewWait = 30 * time.Millisecond

// loggedIn serves a fake connection and logs admin in on it.
func loggedIn(t *testing.T, cfg Config, store Store) *testClient {
	t.Helper()
	srv := testServer(t, cfg, store)
	srv.timing.viewAllWait = viewWait
	conn, _ := startSession(t, srv, tcpAddr("127.0.0.1"))
	c := handshake(t, conn)
	c.send(passwordRequest("admin", "parity-test"))
	answer(t, c, opcodes.Send_LOGIN_STATUS)
	return c
}

// listServers asks for the server list, which "view all characters" needs, and waits
// until the client may ask for that.
func listServers(t *testing.T, c *testClient, worlds int) {
	t.Helper()
	c.send(request(opcodes.Recv_SERVERLIST_REQUEST))
	for range worlds + 3 {
		c.receive()
	}
	time.Sleep(2 * viewWait)
}

func picConfig() Config {
	cfg := DefaultConfig()
	cfg.EnablePIC = true
	return cfg
}

func picStore(pic string) *fakeStore {
	store := seededStore()
	store.accounts[1].PIC = pic
	return store
}

func packetHex(w *packet.Writer) string { return hex.EncodeToString(w.Bytes()) }

// pickRequest is what the three ways to choose from "view all characters" send, after
// what differs between them.
func pickRequest(w *packet.Writer, id int32, host string) *packet.Writer {
	w.WriteInt(id)
	w.WriteInt(7) // a world, which is ignored
	writeMachine(w, host)
	return w
}

func pickAll(id int32, host string) *packet.Writer {
	return pickRequest(request(opcodes.Recv_PICK_ALL_CHAR), id, host)
}

func pickWithPIC(pic string, id int32) *packet.Writer {
	w := request(opcodes.Recv_VIEW_ALL_WITH_PIC)
	w.WriteMapleString(pic)
	return pickRequest(w, id, testHost)
}

func pickRegisterPIC(id int32, pic string) *packet.Writer {
	w := pickRequest(requestBytes(opcodes.Recv_VIEW_ALL_PIC_REGISTER, 1), id, testHost)
	w.WriteMapleString(pic)
	return w
}

func deleteRequest(pic string, id int32) *packet.Writer {
	w := request(opcodes.Recv_DELETE_CHAR)
	w.WriteMapleString(pic)
	w.WriteInt(id)
	return w
}

// wantChannel reads the answer that sends the client to a channel for a character.
func wantChannel(t *testing.T, c *testClient, id int32) {
	t.Helper()
	p := answer(t, c, opcodes.Send_SERVER_IP)
	p.ReadShort()
	p.ReadBytes(4)
	if port, channels := int(p.ReadShort()), DefaultConfig().Worlds[0].Channels; port < basePort || port >= basePort+channels {
		t.Errorf("channel port %d", port)
	}
	if got := p.ReadInt(); got != id {
		t.Errorf("character %d, want %d", got, id)
	}
}

func TestViewAllChar(t *testing.T) {
	c := loggedIn(t, DefaultConfig(), seededStore())
	c.send(request(opcodes.Recv_VIEW_ALL_CHAR)) // without a server list there are no worlds
	c.expect("0800" + "05" + "00000000" + "00000000")

	listServers(t, c, 1)
	c.send(request(opcodes.Recv_VIEW_ALL_CHAR))
	c.expect("0800" + "01" + "01000000" + "03000000")
	want := []byte{8, 0, 0, 0, 3}
	for _, char := range seededStore().chars[1] {
		list, all := packet.NewWriter(), packet.NewWriter()
		addCharEntry(list, &char, false)
		addCharEntry(all, &char, true)
		// an entry here lacks the character list's family byte
		if len(list.Bytes()) != len(all.Bytes())+1 {
			t.Errorf("character %d: %d bytes in the list, %d here", char.ID, len(list.Bytes()), len(all.Bytes()))
		}
		want = append(want, all.Bytes()...)
	}
	c.expect(hex.EncodeToString(append(want, 2)))
}

func TestViewAllCharTooSoon(t *testing.T) {
	srv := testServer(t, DefaultConfig(), seededStore())
	srv.timing.viewAllWait = time.Hour
	conn, _ := startSession(t, srv, tcpAddr("127.0.0.1"))
	c := handshake(t, conn)
	c.send(passwordRequest("admin", "parity-test"))
	c.receive()
	c.send(request(opcodes.Recv_SERVERLIST_REQUEST))
	for range 4 {
		c.receive()
	}
	c.send(request(opcodes.Recv_VIEW_ALL_CHAR))
	c.expect("0800" + "05" + "00000000" + "00000000")
	c.expectSilence()
}

// manyCharacters gives admin that many characters, ids from 100, last first.
func manyCharacters(n int) *fakeStore {
	store := seededStore()
	chars := make([]database.Character, n)
	for i := range chars {
		chars[i] = store.chars[1][2]
		chars[i].ID = int32(100 + n - 1 - i)
	}
	store.chars[1] = chars
	return store
}

// The last row is filled once the list scrolls, and no more than 60 are shown.
func TestViewAllCharRows(t *testing.T) {
	for _, tc := range []struct{ have, shown, last int }{
		{8, 8, 107}, {10, 12, 109}, {12, 12, 111}, {61, 60, 159},
	} {
		c := loggedIn(t, DefaultConfig(), manyCharacters(tc.have))
		listServers(t, c, 1)
		c.send(request(opcodes.Recv_VIEW_ALL_CHAR))
		count := answer(t, c, opcodes.Send_VIEW_ALL_CHAR)
		count.ReadSignedByte()
		if worlds, n := count.ReadInt(), int(count.ReadInt()); worlds != 1 || n != tc.shown {
			t.Errorf("%d characters: %d worlds, %d shown, want %d", tc.have, worlds, n, tc.shown)
		}
		p := answer(t, c, opcodes.Send_VIEW_ALL_CHAR)
		p.ReadShort()
		if n := int(p.ReadSignedByte()); n != tc.shown {
			t.Errorf("%d characters: %d listed, want %d", tc.have, n, tc.shown)
		}
		rest := p.ReadBytes(p.Available() - 1)
		entry := len(rest) / tc.shown
		id := func(i int) int { return int(packet.NewReader(rest[i*entry:]).ReadInt()) }
		if first, last := id(0), id(tc.shown-1); first != 100 || last != tc.last {
			t.Errorf("%d characters: from %d to %d, want 100 to %d", tc.have, first, last, tc.last)
		}
	}
}

func TestPickAllChar(t *testing.T) {
	store := seededStore()
	c := loggedIn(t, DefaultConfig(), store)
	c.send(pickAll(50, testHost))
	wantChannel(t, c, 50)
	if a, _ := store.get(1); a.state != database.ServerTransition || a.hwid != "ABCDEF12" || a.macs != testMACs {
		t.Errorf("state %d, hwid %q, macs %q", a.state, a.hwid, a.macs)
	}

	c = loggedIn(t, DefaultConfig(), seededStore())
	c.send(pickAll(50, "nonsense"))
	c.expect(packetHex(afterLoginError(17)))
	c.send(pickAll(999, testHost)) // not the account's
	c.expectClosed()

	full := DefaultConfig()
	full.ChannelLoad = 0
	c = loggedIn(t, full, seededStore())
	c.send(pickAll(50, testHost))
	c.expect(packetHex(afterLoginError(10)))
}

func TestViewAllWithPIC(t *testing.T) {
	c := loggedIn(t, picConfig(), picStore("secret1"))
	c.send(pickWithPIC("wrong", 1))
	c.expect(packetHex(wrongPIC()))
	c.send(pickWithPIC("secret1", 1))
	wantChannel(t, c, 1)
}

// As in Java, registering from this screen replaces a PIC the account already has.
func TestViewAllPICRegister(t *testing.T) {
	store := picStore("old123")
	c := loggedIn(t, picConfig(), store)
	c.send(pickRegisterPIC(1, "new456"))
	wantChannel(t, c, 1)
	if a, _ := store.get(1); a.PIC != "new456" {
		t.Errorf("PIC %q", a.PIC)
	}
}

func TestDeleteChar(t *testing.T) {
	store := picStore("secret1")
	store.deletion = map[int32]database.DeletionChecks{
		2: {GuildID: 3, GuildRank: 1, FamilyID: -1},
		3: {FamilyID: 4, FamilyMembers: 2},
		4: {FamilyID: -1, PendingWorldTransfer: true},
		5: {FamilyID: -1},                                            // somebody else's
		1: {GuildID: 3, GuildRank: 2, FamilyID: 4, FamilyMembers: 1}, // a plain member, alone in the family
	}
	c := loggedIn(t, picConfig(), store)
	for _, tc := range []struct {
		pic    string
		id     int32
		result int
	}{
		{"wrong", 1, deleteWrongPIC},
		{"secret1", 2, deleteGuildLeader},
		{"secret1", 3, deleteHasFamily},
		{"secret1", 4, deletePendingTransfer},
		{"secret1", 5, deleteFailed},
		{"secret1", 999, deleteFailed},
		{"secret1", 1, deleteOK},
		{"secret1", 1, deleteFailed}, // it is gone
	} {
		c.send(deleteRequest(tc.pic, tc.id))
		if got, want := c.receive(), packetHex(deleteCharResponse(tc.id, tc.result)); got != want {
			t.Errorf("delete %d with %q: %s, want %s", tc.id, tc.pic, got, want)
		}
	}
	if !slices.Equal(store.deleted, []int32{1}) {
		t.Errorf("deleted %v", store.deleted)
	}

	failing := seededStore()
	failing.deleteErr = errors.New("no")
	c = loggedIn(t, DefaultConfig(), failing)
	c.send(deleteRequest("", 1))
	c.expect(packetHex(deleteCharResponse(1, deleteFailed)))
}

func TestGuestLogin(t *testing.T) {
	store := seededStore()
	c := loggedIn(t, DefaultConfig(), store)
	login := passwordRequest("admin", "parity-test").Bytes()[2:]
	w := request(opcodes.Recv_GUEST_LOGIN)
	w.WriteBytes(login)
	c.send(w)
	p := answer(t, c, opcodes.Send_GUEST_ID_LOGIN)
	if n := p.ReadShort(); n != 0x100 {
		t.Errorf("starts with %#x", n)
	}
	p.ReadInt()
	if rest := p.ReadBytes(p.Available()); len(rest) != 52 || !bytes.HasSuffix(rest, []byte("http://maplesolaxia.com")) {
		t.Errorf("rest %x", rest)
	}
	// the login that follows finds the account already in
	c.expect(packetHex(loginFailed(loginAlreadyIn)))
}

// Guest login is not handled before a password login, as in Java.
func TestGuestLoginBeforeLogin(t *testing.T) {
	conn, _ := startSession(t, testServer(t, DefaultConfig(), seededStore()), tcpAddr("127.0.0.1"))
	c := handshake(t, conn)
	c.send(request(opcodes.Recv_GUEST_LOGIN))
	c.expectSilence()
}
