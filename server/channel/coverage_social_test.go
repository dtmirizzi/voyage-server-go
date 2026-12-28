package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/net/opcodes"
	"github.com/dtmirizzi/voyage-go/net/packet"
)

// =============================================================================
// Multi-session social tests using testServer + arrive + dial.
// Covers uncovered branches in party, guild, alliance, buddy, messenger.
// =============================================================================

type socialServer struct {
	*testServer
	store  *fakeStore
	alice  *testClient
	bob    *testClient
	carol  *testClient
	aliceA int32
	bobA   int32
	carolA int32
}

func newSocialServer(t *testing.T) *socialServer {
	t.Helper()
	store := newFakeStore()
	store.players[601] = newSocialChar(601, 101, "Alice", 30, 20_000_000, 130020000)
	store.players[602] = newSocialChar(602, 102, "Bob", 25, 20_000_000, 130020000)
	store.players[603] = newSocialChar(603, 103, "Carol", 30, 20_000_000, 130020000)

	s := &socialServer{
		store:  store,
		aliceA: 101,
		bobA:   102,
		carolA: 103,
	}
	s.testServer = startServer(t, store, testMaps, fakeData{}, nil)
	s.alice, _ = s.enter(t, 101, 601)
	s.bob, _ = s.enter(t, 102, 602)
	s.carol, _ = s.enter(t, 103, 603)
	_, closed := s.alice.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("alice closed during enter-world")
	}
	_, closed = s.bob.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("bob closed during enter-world")
	}
	_, closed = s.carol.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("carol closed during enter-world")
	}
	return s
}

func (s *socialServer) recvOp(t *testing.T, c *testClient, want opcodes.SendOpcode) *packet.Reader {
	t.Helper()
	for range 64 {
		raw := c.receive()
		r := packet.NewReader(raw)
		if r.Available() < 2 || opcodes.SendOpcode(r.ReadShort()) != want {
			continue
		}
		return packet.NewReader(raw[2:])
	}
	t.Fatalf("did not receive opcode %v within 64 packets", want)
	return nil
}

func (s *socialServer) recvOpMatch(t *testing.T, c *testClient, want opcodes.SendOpcode, match func(*packet.Reader) bool) *packet.Reader {
	t.Helper()
	for range 64 {
		raw := c.receive()
		r := packet.NewReader(raw)
		if r.Available() < 2 || opcodes.SendOpcode(r.ReadShort()) != want {
			continue
		}
		body := packet.NewReader(raw[2:])
		if match(body) {
			return body
		}
	}
	t.Fatalf("client did not receive matching opcode %v within 64 packets", want)
	return nil
}

func (s *socialServer) drain(c *testClient) {
	// Read and discard whatever the client received.
	_, _ = c.receiveAll(50 * time.Millisecond)
}

// =============================================================================
// 1. PARTY — uncovered branches
// =============================================================================

func TestSocialPartyJoinNoInvite(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	ss.drain(ss.alice)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(3)
	w.WriteInt(99999)
	ss.bob.send(w)

	r := ss.recvOp(t, ss.bob, opcodes.Send_SERVERMESSAGE)
	_ = r.ReadUnsignedByte()
	if msg := r.ReadLengthPrefixedString(); msg != "You couldn't join the party due to an expired invitation request." {
		t.Fatalf("join no invite msg = %q", msg)
	}
}

func TestSocialPartyJoinAlreadyInParty(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	partyID := r.ReadInt()
	ss.drain(ss.alice)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 4
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(3)
	w.WriteInt(partyID)
	ss.bob.send(w)
	for _, c := range []*testClient{ss.alice, ss.bob} {
		ss.recvOpMatch(t, c, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
			return p.Available() >= 1 && p.ReadUnsignedByte() == 15
		})
	}
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(3)
	w.WriteInt(partyID)
	ss.bob.send(w)

	r = ss.recvOp(t, ss.bob, opcodes.Send_SERVERMESSAGE)
	_ = r.ReadUnsignedByte()
	if msg := r.ReadLengthPrefixedString(); msg != "You couldn't join the party due to an expired invitation request." {
		t.Fatalf("join no invite msg = %q", msg)
	}
}

func TestSocialPartyInviteTargetInParty(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	partyID := r.ReadInt()
	ss.drain(ss.alice)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 4
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(3)
	w.WriteInt(partyID)
	ss.bob.send(w)
	for _, c := range []*testClient{ss.alice, ss.bob} {
		ss.recvOpMatch(t, c, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
			return p.Available() >= 1 && p.ReadUnsignedByte() == 15
		})
	}
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	ss.carol.send(w)
	ss.recvOpMatch(t, ss.carol, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	ss.drain(ss.carol)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	ss.carol.send(w)

	ss.recvOpMatch(t, ss.carol, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 16
	})
}

func TestSocialPartyInviteBusy(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	ss.drain(ss.alice)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	ss.carol.send(w)
	ss.recvOpMatch(t, ss.carol, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	ss.drain(ss.carol)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 4
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	ss.carol.send(w)

	r := ss.recvOpMatch(t, ss.carol, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 22
	})
	if name := r.ReadLengthPrefixedString(); name != "Bob" {
		t.Fatalf("busy invite name = %q, want Bob", name)
	}
}

func TestSocialPartyExpelNonLeader(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	partyID := r.ReadInt()
	ss.drain(ss.alice)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 4
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(3)
	w.WriteInt(partyID)
	ss.bob.send(w)
	for _, c := range []*testClient{ss.alice, ss.bob} {
		ss.recvOpMatch(t, c, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
			return p.Available() >= 1 && p.ReadUnsignedByte() == 15
		})
	}
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(5)
	w.WriteInt(601)
	ss.bob.send(w)
	ss.drain(ss.bob)
}

func TestSocialPartyExpelNonexistent(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	partyID := r.ReadInt()
	ss.drain(ss.alice)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 4
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(3)
	w.WriteInt(partyID)
	ss.bob.send(w)
	for _, c := range []*testClient{ss.alice, ss.bob} {
		ss.recvOpMatch(t, c, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
			return p.Available() >= 1 && p.ReadUnsignedByte() == 15
		})
	}
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(5)
	w.WriteInt(99999)
	ss.alice.send(w)
	ss.drain(ss.alice)
}

func TestSocialPartyDenyNotFound(t *testing.T) {
	ss := newSocialServer(t)
	w := request(opcodes.Recv_DENY_PARTY_REQUEST)
	w.WriteByteInt(0x16)
	w.WriteMapleString("NonExistent")
	ss.bob.send(w)
	ss.drain(ss.bob)
}

func TestSocialPartyLeaveNonMember(t *testing.T) {
	ss := newSocialServer(t)
	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(2)
	ss.bob.send(w)
	ss.drain(ss.bob)
}

func TestSocialPartyUnknownOp(t *testing.T) {
	ss := newSocialServer(t)
	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(0)
	ss.alice.send(w)
	ss.drain(ss.alice)
}

func TestSocialPartyCreateViaInvite(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	ss.alice.send(w)

	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	partyID := r.ReadInt()
	if partyID <= 0 {
		t.Fatalf("expected positive partyID, got %d", partyID)
	}
	ss.drain(ss.alice)

	ss.recvOpMatch(t, ss.bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 4
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(3)
	w.WriteInt(partyID)
	ss.bob.send(w)

	for _, c := range []*testClient{ss.alice, ss.bob} {
		ss.recvOpMatch(t, c, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
			return p.Available() >= 1 && p.ReadUnsignedByte() == 15
		})
	}
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(2)
	ss.bob.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 12
	})
	ss.drain(ss.bob)
	ss.drain(ss.alice)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(2)
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 12
	})
}

func TestSocialPartyNonLeaderLeave(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	partyID := r.ReadInt()
	ss.drain(ss.alice)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 4
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(3)
	w.WriteInt(partyID)
	ss.bob.send(w)
	for _, c := range []*testClient{ss.alice, ss.bob} {
		ss.recvOpMatch(t, c, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
			return p.Available() >= 1 && p.ReadUnsignedByte() == 15
		})
	}
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(2)
	ss.bob.send(w)

	r = ss.recvOpMatch(t, ss.bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 12
	})
	_ = r.ReadInt()
	_ = r.ReadInt()
	if notDisband := r.ReadUnsignedByte(); notDisband != 1 {
		t.Fatalf("leave flag = %d, want 1", notDisband)
	}
	if expelled := r.ReadUnsignedByte(); expelled != 0 {
		t.Fatalf("expelled = %d, want 0", expelled)
	}
}

func TestSocialPartyExpelOfflineVictim(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	partyID := r.ReadInt()
	ss.drain(ss.alice)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 4
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(3)
	w.WriteInt(partyID)
	ss.bob.send(w)
	for _, c := range []*testClient{ss.alice, ss.bob} {
		ss.recvOpMatch(t, c, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
			return p.Available() >= 1 && p.ReadUnsignedByte() == 15
		})
	}
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	ss.bob.conn.Close()

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(5)
	w.WriteInt(602)
	ss.alice.send(w)

	ss.recvOpMatch(t, ss.alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 12
	})
}

func TestSocialPartyDenyClampReason(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	ss.drain(ss.alice)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 4
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_DENY_PARTY_REQUEST)
	w.WriteByteInt(0x01)
	w.WriteMapleString("Alice")
	ss.bob.send(w)

	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x17
	})
	if who := r.ReadLengthPrefixedString(); who != "Bob" {
		t.Fatalf("deny clamped name = %q, want Bob", who)
	}
}

func TestSocialPartyInviteBusyTwoLeaders(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	ss.drain(ss.alice)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	ss.carol.send(w)
	ss.recvOpMatch(t, ss.carol, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	ss.drain(ss.carol)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 4
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	ss.carol.send(w)

	r := ss.recvOpMatch(t, ss.carol, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 22
	})
	if name := r.ReadLengthPrefixedString(); name != "Bob" {
		t.Fatalf("busy invite name = %q, want Bob", name)
	}
}

// =============================================================================
// 2. GUILD — uncovered branches
// =============================================================================

func TestSocialGuildCreateAlreadyInGuild(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	ss.drain(ss.alice)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Explorers")
	ss.alice.send(w)

	r := ss.recvOp(t, ss.alice, opcodes.Send_SERVERMESSAGE)
	_ = r.ReadUnsignedByte()
	if msg := r.ReadLengthPrefixedString(); msg != "You cannot create a new Guild while in one." {
		t.Fatalf("already in guild msg = %q", msg)
	}
}

func TestSocialGuildCreateNameExists(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	ss.drain(ss.alice)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("voyagers")
	ss.bob.send(w)

	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 28
	})
}

func TestSocialGuildCreateInvalidName(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("AB")
	ss.alice.send(w)

	r := ss.recvOp(t, ss.alice, opcodes.Send_SERVERMESSAGE)
	_ = r.ReadUnsignedByte()
	if msg := r.ReadLengthPrefixedString(); msg != "The Guild name you have chosen is not accepted." {
		t.Fatalf("invalid name msg = %q", msg)
	}
}

func TestSocialGuildCreateInvalidNameChars(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyager1")
	ss.alice.send(w)

	r := ss.recvOp(t, ss.alice, opcodes.Send_SERVERMESSAGE)
	_ = r.ReadUnsignedByte()
	if msg := r.ReadLengthPrefixedString(); msg != "The Guild name you have chosen is not accepted." {
		t.Fatalf("invalid name chars msg = %q", msg)
	}
}

func TestSocialGuildCreateTooLongName(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("ABCDEFGHIJKLM")
	ss.alice.send(w)

	r := ss.recvOp(t, ss.alice, opcodes.Send_SERVERMESSAGE)
	_ = r.ReadUnsignedByte()
	if msg := r.ReadLengthPrefixedString(); msg != "The Guild name you have chosen is not accepted." {
		t.Fatalf("too long name msg = %q", msg)
	}
}

func TestSocialGuildInviteNotFound(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	ss.drain(ss.alice)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Nobody")
	ss.alice.send(w)

	ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 42
	})
}

func TestSocialGuildInviteAlreadyInGuild(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	gid := r.ReadInt()
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x05
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x06)
	w.WriteInt(gid)
	w.WriteInt(602)
	ss.bob.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Bob")
	ss.alice.send(w)

	ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 40
	})
}

func TestSocialGuildInviteBusy(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	ss.drain(ss.alice)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Gamma")
	ss.carol.send(w)
	ss.recvOpMatch(t, ss.carol, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	ss.drain(ss.carol)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x05
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Bob")
	ss.carol.send(w)

	r := ss.recvOpMatch(t, ss.carol, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 54
	})
	if name := r.ReadLengthPrefixedString(); name != "Bob" {
		t.Fatalf("busy guild invite name = %q, want Bob", name)
	}
}

func TestSocialGuildAcceptNoInvite(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x06)
	w.WriteInt(999)
	w.WriteInt(602)
	ss.bob.send(w)
	ss.drain(ss.bob)
}

func TestSocialGuildAcceptWrongCID(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	gid := r.ReadInt()
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x05
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x06)
	w.WriteInt(gid)
	w.WriteInt(99999)
	ss.bob.send(w)
	ss.drain(ss.bob)
}

func TestSocialGuildExpelNonOfficer(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	gid := r.ReadInt()
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x05
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x06)
	w.WriteInt(gid)
	w.WriteInt(602)
	ss.bob.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x08)
	w.WriteInt(601)
	w.WriteMapleString("Alice")
	ss.bob.send(w)
	ss.drain(ss.bob)
}

func TestSocialGuildExpelNonexistent(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	ss.drain(ss.alice)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x08)
	w.WriteInt(99999)
	w.WriteMapleString("Nobody")
	ss.alice.send(w)
	ss.drain(ss.alice)
}

func TestSocialGuildLeaveNonMember(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x07)
	w.WriteInt(602)
	w.WriteMapleString("Bob")
	ss.bob.send(w)
	ss.drain(ss.bob)
}

func TestSocialGuildChangeRankInvalid(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	gid := r.ReadInt()
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x05
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x06)
	w.WriteInt(gid)
	w.WriteInt(602)
	ss.bob.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x0E)
	w.WriteInt(602)
	w.WriteByteInt(0)
	ss.alice.send(w)
	ss.drain(ss.alice)
}

func TestSocialGuildChangeNoticeNonOfficer(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	gid := r.ReadInt()
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x05
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x06)
	w.WriteInt(gid)
	w.WriteInt(602)
	ss.bob.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x10)
	w.WriteMapleString("Hacked notice")
	ss.bob.send(w)
	ss.drain(ss.bob)
}

func TestSocialGuildMemberLeave(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	gid := r.ReadInt()
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x05
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x06)
	w.WriteInt(gid)
	w.WriteInt(602)
	ss.bob.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x07)
	w.WriteInt(602)
	w.WriteMapleString("Bob")
	ss.bob.send(w)

	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x48
	})
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 0
	})
	ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x2C
	})
}

func TestSocialGuildShowInfoNoGuild(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x00)
	ss.bob.send(w)

	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 0
	})
}

func TestSocialGuildDenyNotFound(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_DENY_GUILD_REQUEST)
	w.WriteByteInt(0x37)
	w.WriteMapleString("Nobody")
	ss.bob.send(w)
	ss.drain(ss.bob)
}

func TestSocialGuildMatchChecker(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x1E)
	w.WriteInt(0)
	ss.alice.send(w)
	ss.drain(ss.alice)
}

func TestSocialGuildDenyClampReason(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x05
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_DENY_GUILD_REQUEST)
	w.WriteByteInt(0x01)
	w.WriteMapleString("Alice")
	ss.bob.send(w)

	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x37
	})
	if who := r.ReadLengthPrefixedString(); who != "Bob" {
		t.Fatalf("guild deny clamped name = %q, want Bob", who)
	}
}

// =============================================================================
// 3. ALLIANCE — uncovered branches
// =============================================================================

func TestSocialAllianceNotInGuild(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x01)
	ss.bob.send(w)

	ss.recvOpMatch(t, ss.bob, opcodes.Send_STAT_CHANGED, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 1
	})
}

func TestSocialAllianceNotInAlliance(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	ss.drain(ss.alice)

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x01)
	ss.alice.send(w)

	ss.recvOpMatch(t, ss.alice, opcodes.Send_STAT_CHANGED, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 1
	})
}

func TestSocialAllianceAlreadyInAlliance(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	g1 := r.ReadInt()
	ss.drain(ss.alice)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Beta")
	ss.bob.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	ss.drain(ss.bob)

	ss.createAlliance("Union", g1)

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x04)
	w.WriteInt(999)
	ss.alice.send(w)

	r = ss.recvOp(t, ss.alice, opcodes.Send_SERVERMESSAGE)
	_ = r.ReadUnsignedByte()
	if msg := r.ReadLengthPrefixedString(); msg != "Your guild is already registered on a guild alliance." {
		t.Fatalf("already in alliance msg = %q", msg)
	}
}

func TestSocialAllianceChangeMemberRank(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	g1 := r.ReadInt()
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Beta")
	ss.bob.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	ss.drain(ss.bob)
	ss.drain(ss.alice)

	alliance := ss.createAlliance("Union", g1)

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x03)
	w.WriteMapleString("Beta")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x03
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x04)
	w.WriteInt(alliance.id)
	ss.bob.send(w)
	for _, c := range []*testClient{ss.alice, ss.bob} {
		ss.recvOpMatch(t, c, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
			return p.Available() >= 1 && p.ReadUnsignedByte() == 0x12
		})
	}
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x09)
	w.WriteInt(602)
	w.WriteByteInt(0)
	ss.alice.send(w)

	ss.recvOpMatch(t, ss.alice, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x0D
	})
}

func TestSocialAllianceChangeNotice(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	g1 := r.ReadInt()
	ss.drain(ss.alice)

	ss.createAlliance("Union", g1)

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x0A)
	w.WriteMapleString("Raid tonight!")
	ss.alice.send(w)

	r = ss.recvOpMatch(t, ss.alice, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x1C
	})
	_ = r.ReadInt()
	if notice := r.ReadLengthPrefixedString(); notice != "Raid tonight!" {
		t.Fatalf("alliance notice = %q, want 'Raid tonight!'", notice)
	}
}

func TestSocialAllianceGuildLeave(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	ss.alice.send(w)
	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	g1 := r.ReadInt()
	ss.drain(ss.alice)

	ss.createAlliance("Union", g1)

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x02)
	ss.alice.send(w)

	ss.recvOpMatch(t, ss.alice, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x1D
	})
}

func TestSocialAllianceDenyNotFound(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_DENY_ALLIANCE_REQUEST)
	w.WriteByteInt(0)
	w.WriteMapleString("Nobody")
	w.WriteMapleString("SomeGuild")
	ss.bob.send(w)
	ss.drain(ss.bob)
}

// =============================================================================
// 4. BUDDY — uncovered branches
// =============================================================================

func TestSocialBuddyAddSelf(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_BUDDYLIST_MODIFY)
	w.WriteByteInt(1)
	w.WriteMapleString("Alice")
	w.WriteMapleString("Friends")
	ss.alice.send(w)

	packets, closed := ss.alice.receiveAll(200 * time.Millisecond)
	if closed {
		t.Fatal("alice closed unexpectedly")
	}
	for _, pkt := range packets {
		r := packet.NewReader(pkt)
		if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == opcodes.Send_BUDDYLIST {
			t.Fatal("received buddy list packet after adding self")
		}
	}
}

func TestSocialBuddyAddInvalidName(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_BUDDYLIST_MODIFY)
	w.WriteByteInt(1)
	w.WriteMapleString("AB")
	w.WriteMapleString("Friends")
	ss.alice.send(w)
	ss.drain(ss.alice)
}

func TestSocialBuddyAddNonExistent(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_BUDDYLIST_MODIFY)
	w.WriteByteInt(1)
	w.WriteMapleString("NonExistent")
	w.WriteMapleString("Friends")
	ss.alice.send(w)

	r := ss.recvOp(t, ss.alice, opcodes.Send_SERVERMESSAGE)
	_ = r.ReadUnsignedByte()
	if msg := r.ReadLengthPrefixedString(); msg != "A character called \"NonExistent\" does not exist" {
		t.Fatalf("add non-existent msg = %q", msg)
	}
}

func TestSocialBuddyRefresh(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_BUDDYLIST_MODIFY)
	w.WriteByteInt(0)
	ss.bob.send(w)

	ss.recvOpMatch(t, ss.bob, opcodes.Send_BUDDYLIST, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x07
	})
}

// =============================================================================
// 5. MESSENGER — uncovered branches
// =============================================================================

func TestSocialMessengerAlreadyOpen(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(0)
	ss.alice.send(w)

	ss.recvOpMatch(t, ss.alice, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
	ss.drain(ss.alice)

	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(0)
	ss.alice.send(w)
	ss.drain(ss.alice)
}

func TestSocialMessengerJoinNoInvite(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(0)
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
	ss.drain(ss.alice)

	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(99999)
	ss.bob.send(w)

	ss.recvOpMatch(t, ss.bob, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
}

func TestSocialMessengerInviteNotFound(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(0)
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
	ss.drain(ss.alice)

	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(3)
	w.WriteMapleString("Nobody")
	ss.alice.send(w)

	r := ss.recvOpMatch(t, ss.alice, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 4
	})
	if name := r.ReadLengthPrefixedString(); name != "Nobody" {
		t.Fatalf("messenger invite not found name = %q, want Nobody", name)
	}
}

func TestSocialMessengerDeclineNotFound(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(5)
	w.WriteMapleString("Nobody")
	w.WriteMapleString("Bob")
	w.WriteByteInt(0)
	ss.bob.send(w)
	ss.drain(ss.bob)
}

func TestSocialMessengerLeaveNotInMessenger(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(2)
	ss.bob.send(w)
	ss.drain(ss.bob)
}

func TestSocialMessengerFullLifecycle(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(0)
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
	ss.drain(ss.alice)

	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(3)
	w.WriteMapleString("Bob")
	ss.alice.send(w)

	r := ss.recvOpMatch(t, ss.bob, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x03
	})
	from := r.ReadLengthPrefixedString()
	if from != "Alice" {
		t.Fatalf("messenger invite from = %q, want Alice", from)
	}
	_ = r.ReadUnsignedByte()
	mid := r.ReadInt()
	_ = r.ReadUnsignedByte()
	if mid <= 0 {
		t.Fatalf("expected positive messengerID, got %d", mid)
	}
	ss.drain(ss.bob)

	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(mid)
	ss.bob.send(w)

	ss.recvOpMatch(t, ss.bob, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
	for _, c := range []*testClient{ss.alice, ss.bob} {
		ss.recvOpMatch(t, c, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
			return p.Available() >= 1 && p.ReadUnsignedByte() == 0x00
		})
	}
	ss.drain(ss.alice)
	ss.drain(ss.bob)

	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(6)
	w.WriteMapleString("Alice : hello")
	ss.alice.send(w)

	r = ss.recvOpMatch(t, ss.bob, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x06
	})
	if msg := r.ReadLengthPrefixedString(); msg != "Alice : hello" {
		t.Fatalf("messenger chat = %q, want 'Alice : hello'", msg)
	}
	ss.drain(ss.bob)

	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(2)
	ss.bob.send(w)

	ss.recvOpMatch(t, ss.alice, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x02
	})
}

func TestSocialMessengerJoinWrongID(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(0)
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.alice, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
	ss.drain(ss.alice)

	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(3)
	w.WriteMapleString("Bob")
	ss.alice.send(w)
	ss.recvOpMatch(t, ss.bob, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x03
	})
	ss.drain(ss.bob)

	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(99999)
	ss.bob.send(w)

	ss.recvOpMatch(t, ss.bob, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
}
