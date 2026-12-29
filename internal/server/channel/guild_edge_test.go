package channel

import (
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

func TestMultiChatGuild(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_MULTI_CHAT)
	w.WriteByteInt(int(chat.MultiChatGuild))
	w.WriteMapleString("Hello guild!")
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// =============================================================================
// 4. MISC2: BBS thread operations
// =============================================================================

func TestBBSListNoGuild(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_BBS_OPERATION, int8(0)))
	if !strings.Contains(got, "0b") {
		t.Logf("bbs list no guild got: %s", got)
	}
}

// =============================================================================
// 2. GUILD — remaining uncovered branches
// =============================================================================

// TestSocialGuildChangeRankTitlesNonLeader: non-leader tries to change rank
// titles (0x0D) → silent.
func TestSocialGuildChangeRankTitlesNonLeader(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[711] = charN(711, 121, "Alice", 30, 20_000_000, 20, 130020000)
	h.store.players[712] = charN(712, 122, "Bob", 25, 20_000_000, 20, 130020000)
	alice := h.join(121, 711)
	bob := h.join(122, 712)
	h.drain(alice, bob)

	// Alice creates guild.
	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	alice.client.send(w)
	r := waitPacketMatch(t, alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	_ = r.ReadUnsignedByte() // 0x1A
	_ = r.ReadUnsignedByte() // 1
	gid := r.ReadInt()
	h.drain(alice)
	h.drain(bob)

	// Alice invites Bob, Bob accepts.
	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x05
	})
	h.drain(bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x06)
	w.WriteInt(gid)
	w.WriteInt(712)
	bob.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	h.drain(alice)
	h.drain(bob)

	// Bob (non-leader) tries to change rank titles → silent.
	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x0D)
	for _, title := range []string{"One", "Two", "Three", "Four", "Five"} {
		w.WriteMapleString(title)
	}
	bob.client.send(w)
	packets, closed := bob.client.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("bob closed unexpectedly")
	}
	for _, pkt := range packets {
		r := packet.NewReader(pkt)
		if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == opcodes.Send_GUILD_OPERATION {
			t.Fatal("non-leader got guild packet after rank title change attempt")
		}
	}
}

// =============================================================================
// 6. GUILD — more uncovered branches
// =============================================================================

// TestSocialGuildChangeEmblemNonLeader: non-leader tries to change emblem
// → silent.
func TestSocialGuildChangeEmblemNonLeader(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[761] = charN(761, 171, "Alice", 30, 20_000_000, 20, 130020000)
	h.store.players[762] = charN(762, 172, "Bob", 25, 20_000_000, 20, 130020000)
	alice := h.join(171, 761)
	bob := h.join(172, 762)
	h.drain(alice, bob)

	// Alice creates guild.
	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	alice.client.send(w)
	r := waitPacketMatch(t, alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	_ = r.ReadUnsignedByte() // 0x1A
	_ = r.ReadUnsignedByte() // 1
	gid := r.ReadInt()
	h.drain(alice)
	h.drain(bob)

	// Alice invites Bob, Bob accepts.
	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x05
	})
	h.drain(bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x06)
	w.WriteInt(gid)
	w.WriteInt(762)
	bob.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	h.drain(alice)
	h.drain(bob)

	// Bob (non-leader) tries to change emblem → silent.
	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x0F)
	w.WriteShort(1001)
	w.WriteByteInt(3)
	w.WriteShort(2002)
	w.WriteByteInt(5)
	bob.client.send(w)

	packets, closed := bob.client.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("bob closed unexpectedly")
	}
	for _, pkt := range packets {
		r := packet.NewReader(pkt)
		if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == opcodes.Send_GUILD_OPERATION {
			t.Fatal("non-leader got guild packet after emblem change attempt")
		}
	}
}

// TestSocialGuildChangeNoticeNil: change notice when not in a guild → silent.
func TestSocialGuildChangeNoticeNil(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[763] = charN(763, 173, "Alice", 30, 20_000_000, 20, 130020000)
	alice := h.join(173, 763)
	h.drain(alice)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x10)
	w.WriteMapleString("Notice")
	alice.client.send(w)

	packets, closed := alice.client.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("alice closed unexpectedly")
	}
	for _, pkt := range packets {
		r := packet.NewReader(pkt)
		if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == opcodes.Send_GUILD_OPERATION {
			t.Fatal("received guild packet after changing notice when not in a guild")
		}
	}
}

// =============================================================================
// 10. GUILD — change member rank when not in guild
// =============================================================================

// TestSocialGuildChangeMemberRankNotInGuild: try to change member rank when
// not in a guild → silent.
func TestSocialGuildChangeMemberRankNotInGuild(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[801] = charN(801, 211, "Alice", 30, 20_000_000, 20, 130020000)
	alice := h.join(211, 801)
	h.drain(alice)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x0E)
	w.WriteInt(802)
	w.WriteByteInt(2)
	alice.client.send(w)

	packets, closed := alice.client.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("alice closed unexpectedly")
	}
	for _, pkt := range packets {
		r := packet.NewReader(pkt)
		if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == opcodes.Send_GUILD_OPERATION {
			t.Fatal("received guild packet after rank change when not in guild")
		}
	}
}

// =============================================================================
// 11. GUILD — invite when guild is full
// =============================================================================

// TestSocialGuildInviteFull: invite when guild is at capacity →
// genericGuildMessage(41).
func TestSocialGuildInviteFull(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[811] = charN(811, 221, "Alice", 30, 20_000_000, 20, 130020000)
	h.store.players[812] = charN(812, 222, "Bob", 25, 20_000_000, 20, 130020000)
	alice := h.join(221, 811)
	bob := h.join(222, 812)
	h.drain(alice, bob)

	// Alice creates guild.
	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	alice.client.send(w)
	_ = waitPacketMatch(t, alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	h.drain(alice)
	h.drain(bob)

	// Reduce guild capacity to 1 (Alice already in it).
	hub := h.srv.social()
	hub.mu.Lock()
	for _, g := range hub.guilds {
		g.capacity = 1 // only Alice fits
	}
	hub.mu.Unlock()

	// Alice invites Bob → should get genericGuildMessage(41) = guild full.
	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Bob")
	alice.client.send(w)

	r := waitPacketMatch(t, alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 41
	})
	_ = r.ReadUnsignedByte() // 41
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

// ---- cashitem.go ----

// TestMemberNamed tests memberNamed.
func TestMemberNamed(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	srv := p.Server
	m := srv.memberNamed(0, 1, "Evan")
	if m == nil || m.name != "Evan" {
		t.Errorf("found: %+v", m)
	}
	m = srv.memberNamed(0, 1, "Nobody")
	if m != nil {
		t.Errorf("not found: %+v", m)
	}
	m = srv.memberNamed(0, 99, "Evan")
	if m != nil {
		t.Errorf("wrong channel: %+v", m)
	}
}
