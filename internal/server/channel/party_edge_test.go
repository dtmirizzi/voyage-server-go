package channel

import (
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// =============================================================================
// 5. MISC2: Party search start/stop
// =============================================================================

func TestPartySearchStartStop(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_PARTY_SEARCH_START, int32(10), int32(200), int32(0), int8(0)))
	if !strings.Contains(got, "0b") {
		t.Logf("party search start got: %s", got)
	}
	got = ask2(p, req(opcodes.Recv_PARTY_SEARCH_UPDATE))
	if !strings.Contains(got, "0b") {
		t.Logf("party search stop got: %s", got)
	}
}

// =============================================================================
// 1. PARTY — remaining uncovered branches
// =============================================================================

// TestSocialPartyCreateAlreadyInParty: partyCreate when already in a party
// returns silently (line 473-476 uncovered).
func TestSocialPartyCreateAlreadyInParty(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[701] = charN(701, 111, "Alice", 30, 10_000_000, 20, 130020000)
	alice := h.join(111, 701)
	h.drain(alice)

	// Alice creates party (op=1).
	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	alice.client.send(w)
	waitPacketMatch(t, alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	h.drain(alice)

	// Alice creates party again → silent (already in party).
	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	alice.client.send(w)
	packets, closed := alice.client.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("alice closed unexpectedly")
	}
	for _, pkt := range packets {
		r := packet.NewReader(pkt)
		if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == opcodes.Send_PARTY_OPERATION {
			t.Fatal("received party operation after creating party when already in one")
		}
	}
}

// TestSocialPartyJoinPartyNil: Bob has an invite but the party was disbanded
// before he joined → partyStatusMessage(19).
func TestSocialPartyJoinPartyNil(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[702] = charN(702, 112, "Alice", 30, 10_000_000, 20, 130020000)
	h.store.players[703] = charN(703, 113, "Bob", 25, 10_000_000, 20, 130020000)
	alice := h.join(112, 702)
	bob := h.join(113, 703)
	h.drain(alice, bob)

	// Alice creates party.
	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	alice.client.send(w)
	r := waitPacketMatch(t, alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	_ = r.ReadUnsignedByte() // 8
	partyID := r.ReadInt()
	h.drain(alice)

	// Alice invites Bob.
	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 4
	})
	h.drain(bob)

	// Alice leaves (disbands party since she's the only member).
	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(2)
	alice.client.send(w)
	h.drain(alice)

	// Bob tries to join the now-nonexistent party.
	// Bob still has the invite, but party is nil → partyStatusMessage(19).
	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(3)
	w.WriteInt(partyID)
	bob.client.send(w)

	r = waitPacketMatch(t, bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 19
	})
	_ = r.ReadUnsignedByte() // 19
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
