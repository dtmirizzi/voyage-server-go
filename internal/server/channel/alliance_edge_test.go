package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

func TestMultiChatAlliance(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_MULTI_CHAT)
	w.WriteByteInt(int(chat.MultiChatAlliance))
	w.WriteMapleString("Hello alliance!")
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// =============================================================================
// 20. SOCIAL: Alliance change rank titles
// =============================================================================

func TestSocialAllianceChangeRankTitles(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[911] = charN(911, 311, "Alice", 50, 20_000_000, 20, 130020000)
	h.store.players[912] = charN(912, 312, "Bob", 30, 20_000_000, 20, 130020000)
	alice := h.join(311, 911)
	bob := h.join(312, 912)
	h.drain(alice, bob)

	w := request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Voyagers")
	alice.client.send(w)
	r := waitPacketMatch(t, alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	_ = r.ReadUnsignedByte()
	_ = r.ReadUnsignedByte()
	g1 := r.ReadInt()
	h.drain(alice)
	h.drain(bob)

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x02)
	w.WriteMapleString("Beta")
	bob.client.send(w)
	_ = waitPacketMatch(t, bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	h.drain(bob)
	h.drain(alice)

	alliance := h.srv.createAlliance("Union", g1)
	roomFor(h.srv, alliance.id, 5) // as after upgrades

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x03)
	w.WriteMapleString("Beta")
	alice.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x03
	})
	h.drain(bob)

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x04)
	w.WriteInt(alliance.id)
	bob.client.send(w)
	for _, c := range []*joinedClient{alice, bob} {
		waitPacketMatch(t, c, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
			return p.Available() >= 1 && p.ReadUnsignedByte() == 0x12
		})
	}
	h.drain(alice, bob)

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x08)
	for _, title := range []string{"Chief", "Vice", "Lead", "Vet", "New"} {
		w.WriteMapleString(title)
	}
	alice.client.send(w)

	waitPacketMatch(t, alice, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x1A
	})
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
	roomFor(ss.Server, alliance.id, 5) // as after upgrades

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
