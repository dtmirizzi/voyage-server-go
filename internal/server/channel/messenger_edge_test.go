package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// =============================================================================
// 3. BUDDY — remaining uncovered branches
// =============================================================================

// TestSocialBuddyAddFull: add a buddy when the buddy list is full → NoticePopup.

// TestSocialBuddyMutualAdd: Alice adds Bob, Bob accepts, then Bob adds Alice
// (mutual) → should get buddyChannel, not buddyRequest.

// TestSocialBuddyAcceptFull: Bob tries to accept a buddy request when his list
// is full → should silently do nothing (no buddy list update).

// TestSocialBuddyAddExisting: add a buddy that is already in the list →
// changes group and saves.

// =============================================================================
// 4. MESSENGER — remaining uncovered branches
// =============================================================================

// TestSocialMessengerInviteAlreadyInMessenger: invite someone already in a
// messenger → messengerChatPacket saying "already using Maple Messenger".
func TestSocialMessengerInviteAlreadyInMessenger(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[731] = charN(731, 141, "Alice", 30, 1000, 20, 130020000)
	h.store.players[732] = charN(732, 142, "Bob", 25, 1000, 20, 130020000)
	h.store.players[733] = charN(733, 143, "Carol", 30, 1000, 20, 130020000)
	alice := h.join(141, 731)
	bob := h.join(142, 732)
	carol := h.join(143, 733)
	h.drain(alice, bob, carol)

	// Alice opens messenger.
	w := request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(0)
	alice.client.send(w)
	waitPacketMatch(t, alice, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
	h.drain(alice)

	// Alice invites Bob, Bob joins.
	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(3)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	r := waitPacketMatch(t, bob, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x03
	})
	_ = r.ReadUnsignedByte()         // 0x03 (match consumed but reader is fresh)
	_ = r.ReadLengthPrefixedString() // "Alice"
	_ = r.ReadUnsignedByte()         // 0
	mid := r.ReadInt()
	_ = r.ReadUnsignedByte() // 0
	h.drain(bob)

	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(mid)
	bob.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
	h.drain(bob)
	h.drain(alice)

	// Carol opens messenger.
	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(0)
	carol.client.send(w)
	waitPacketMatch(t, carol, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
	h.drain(carol)

	// Carol invites Bob (Bob is already in Alice's messenger).
	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(3)
	w.WriteMapleString("Bob")
	carol.client.send(w)

	// Carol should get a chat packet saying Bob is already using Maple Messenger.
	r = waitPacketMatch(t, carol, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x06
	})
	_ = r.ReadUnsignedByte() // 0x06
	if msg := r.ReadLengthPrefixedString(); msg != "Carol : Bob is already using Maple Messenger" {
		t.Fatalf("already in messenger msg = %q", msg)
	}
}

// TestSocialMessengerInviteBusy: invite someone who already has a pending
// messenger invite → busy message.
func TestSocialMessengerInviteBusy(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[734] = charN(734, 144, "Alice", 30, 1000, 20, 130020000)
	h.store.players[735] = charN(735, 145, "Bob", 25, 1000, 20, 130020000)
	h.store.players[736] = charN(736, 146, "Carol", 30, 1000, 20, 130020000)
	alice := h.join(144, 734)
	bob := h.join(145, 735)
	carol := h.join(146, 736)
	h.drain(alice, bob, carol)

	// Alice opens messenger.
	w := request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(0)
	alice.client.send(w)
	waitPacketMatch(t, alice, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
	h.drain(alice)

	// Carol opens messenger.
	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(0)
	carol.client.send(w)
	waitPacketMatch(t, carol, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
	h.drain(carol)

	// Alice invites Bob.
	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(3)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x03
	})
	h.drain(bob)

	// Carol also invites Bob (already has pending invite from Alice).
	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(3)
	w.WriteMapleString("Bob")
	carol.client.send(w)

	r := waitPacketMatch(t, carol, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x06
	})
	_ = r.ReadUnsignedByte() // 0x06
	if msg := r.ReadLengthPrefixedString(); msg != "Carol : Bob is already managing a Maple Messenger invitation" {
		t.Fatalf("busy invite msg = %q", msg)
	}
}

// TestSocialMessengerChatNotInMessenger: try to chat when not in a messenger
// → silent.
func TestSocialMessengerChatNotInMessenger(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[737] = charN(737, 147, "Alice", 30, 1000, 20, 130020000)
	alice := h.join(147, 737)
	h.drain(alice)

	w := request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(6)
	w.WriteMapleString("hello")
	alice.client.send(w)

	packets, closed := alice.client.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("alice closed unexpectedly")
	}
	for _, pkt := range packets {
		r := packet.NewReader(pkt)
		if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == opcodes.Send_MESSENGER {
			t.Fatal("received messenger packet after chatting without being in one")
		}
	}
}

// TestSocialMessengerInviteMessengerNil: invite when Alice's messenger was
// destroyed (hub.messengers[mid] is nil) → chat message about
// messenger being unavailable.
func TestSocialMessengerInviteMessengerNil(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[738] = charN(738, 148, "Alice", 30, 1000, 20, 130020000)
	h.store.players[739] = charN(739, 149, "Bob", 25, 1000, 20, 130020000)
	alice := h.join(148, 738)
	bob := h.join(149, 739)
	h.drain(alice, bob)

	// Alice opens messenger, then leaves (destroying it).
	w := request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(0)
	alice.client.send(w)
	waitPacketMatch(t, alice, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
	h.drain(alice)

	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(2) // leave
	alice.client.send(w)
	h.drain(alice)

	// Alice tries to invite Bob (messenger is gone).
	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(3)
	w.WriteMapleString("Bob")
	alice.client.send(w)

	r := waitPacketMatch(t, alice, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x06
	})
	_ = r.ReadUnsignedByte() // 0x06
	if msg := r.ReadLengthPrefixedString(); msg != "Alice : This Maple Messenger is currently unavailable. Please quit this chat." {
		t.Fatalf("messenger nil msg = %q", msg)
	}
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
