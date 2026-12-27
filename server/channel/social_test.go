package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
	"github.com/dtmirizzi/voyage-go/net/packet"
)

func newSocialChar(id, accID int32, name string, level, meso, mapID int32) func() *Player {
	return func() *Player {
		c := character.New()
		c.ID, c.AccountID, c.Name = id, accID, name
		c.Level = level
		c.Job = 100
		c.Meso = meso
		c.BuddyCapacity = 20
		c.MapID, c.SpawnPoint = mapID, 0
		return &Player{Char: c}
	}
}

func waitPacket(t *testing.T, jc *joinedClient, want opcodes.SendOpcode) *packet.Reader {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pkts, closed := jc.client.receiveAll(150 * time.Millisecond)
		for _, raw := range pkts {
			r := packet.NewReader(raw)
			if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == want {
				return r
			}
		}
		if closed {
			t.Fatalf("client %d closed while waiting for %v", jc.charID, want)
		}
	}
	t.Fatalf("client %d timed out waiting for opcode %v", jc.charID, want)
	return nil
}

func waitPacketMatch(t *testing.T, jc *joinedClient, want opcodes.SendOpcode, match func(*packet.Reader) bool) *packet.Reader {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pkts, closed := jc.client.receiveAll(150 * time.Millisecond)
		for _, raw := range pkts {
			r := packet.NewReader(raw)
			if r.Available() < 2 || opcodes.SendOpcode(r.ReadShort()) != want {
				continue
			}
			probe := packet.NewReader(raw[2:])
			if match(probe) {
				return packet.NewReader(raw[2:])
			}
		}
		if closed {
			t.Fatalf("client %d closed while waiting for %v", jc.charID, want)
		}
	}
	t.Fatalf("client %d timed out waiting for matching %v", jc.charID, want)
	return nil
}

func TestSocialPartyLifecycle(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[501] = newSocialChar(501, 51, "Alice", 30, 10_000_000, 130020000)
	h.store.players[502] = newSocialChar(502, 52, "Bob", 25, 10_000_000, 130020000)

	alice := h.join(51, 501)
	bob := h.join(52, 502)
	h.drain(alice, bob)

	// 1. Alice creates party (op=1).
	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(1)
	alice.client.send(w)

	r := waitPacketMatch(t, alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 8
	})
	_ = r.ReadUnsignedByte() // 8
	partyID := r.ReadInt()
	if partyID <= 0 {
		t.Fatalf("expected positive partyID, got %d", partyID)
	}

	// 2. Alice invites Bob (op=4).
	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	alice.client.send(w)

	r = waitPacketMatch(t, bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 4
	})
	_ = r.ReadUnsignedByte()
	if got := r.ReadInt(); got != partyID {
		t.Fatalf("invite partyID = %d, want %d", got, partyID)
	}
	if from := r.ReadLengthPrefixedString(); from != "Alice" {
		t.Fatalf("invite from = %q, want Alice", from)
	}

	// 3. Bob denies invite.
	w = request(opcodes.Recv_DENY_PARTY_REQUEST)
	w.WriteByteInt(0x16)
	w.WriteMapleString("Alice")
	bob.client.send(w)

	r = waitPacketMatch(t, alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x16
	})
	_ = r.ReadUnsignedByte()
	if who := r.ReadLengthPrefixedString(); who != "Bob" {
		t.Fatalf("deny name = %q, want Bob", who)
	}

	// 4. Alice re-invites Bob, Bob joins (op=3).
	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(4)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 4
	})

	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(3)
	w.WriteInt(partyID)
	bob.client.send(w)

	for _, jc := range []*joinedClient{alice, bob} {
		r = waitPacketMatch(t, jc, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
			return p.Available() >= 1 && p.ReadUnsignedByte() == 15
		})
		_ = r.ReadUnsignedByte() // 15 (join)
		if got := r.ReadInt(); got != partyID {
			t.Fatalf("join partyID = %d, want %d", got, partyID)
		}
		if name := r.ReadLengthPrefixedString(); name != "Bob" {
			t.Fatalf("join target name = %q, want Bob", name)
		}
		// Verify 6-slot status block: 6 IDs, 6*13 names, 6 jobs, 6 levels, 6 channels, leaderID, 6 maps.
		var ids [6]int32
		for i := range 6 {
			ids[i] = r.ReadInt()
		}
		if ids[0] != 501 || ids[1] != 502 || ids[2] != 0 {
			t.Fatalf("unexpected party member IDs: %v", ids)
		}
		for range 6 {
			_ = r.ReadBytes(13)
		}
		for range 6 {
			_ = r.ReadInt() // job
		}
		for range 6 {
			_ = r.ReadInt() // level
		}
		for range 6 {
			_ = r.ReadInt() // channel
		}
		if leader := r.ReadInt(); leader != 501 {
			t.Fatalf("leaderID = %d, want 501", leader)
		}
	}

	// 5. Alice hands leadership to Bob (op=6).
	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(6)
	w.WriteInt(502)
	alice.client.send(w)

	r = waitPacketMatch(t, bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 26
	})
	_ = r.ReadUnsignedByte()
	if nl := r.ReadInt(); nl != 502 {
		t.Fatalf("new leader = %d, want 502", nl)
	}
	waitPacketMatch(t, alice, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 26
	})

	// 6. Bob expels Alice (op=5).
	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(5)
	w.WriteInt(501)
	bob.client.send(w)

	for _, jc := range []*joinedClient{alice, bob} {
		r = waitPacketMatch(t, jc, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
			return p.Available() >= 1 && p.ReadUnsignedByte() == 12
		})
		_ = r.ReadUnsignedByte() // 12
		_ = r.ReadInt()          // partyID
		if cid := r.ReadInt(); cid != 501 {
			t.Fatalf("expel cid = %d, want 501", cid)
		}
		if notDisband := r.ReadUnsignedByte(); notDisband != 1 {
			t.Fatalf("expel flag = %d, want 1", notDisband)
		}
		if expelled := r.ReadUnsignedByte(); expelled != 1 {
			t.Fatalf("expelled = %d, want 1", expelled)
		}
	}

	// 7. Bob (leader) leaves -> disband (op=2).
	w = request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(2)
	bob.client.send(w)

	r = waitPacketMatch(t, bob, opcodes.Send_PARTY_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 12
	})
	_ = r.ReadUnsignedByte()
	_ = r.ReadInt()
	_ = r.ReadInt()
	if disbandByte := r.ReadUnsignedByte(); disbandByte != 0 {
		t.Fatalf("disband flag = %d, want 0", disbandByte)
	}
}

func TestSocialGuildLifecycle(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[511] = newSocialChar(511, 61, "Alice", 30, 20_000_000, 130020000)
	h.store.players[512] = newSocialChar(512, 62, "Bob", 25, 20_000_000, 130020000)

	alice := h.join(61, 511)
	bob := h.join(62, 512)
	h.drain(alice, bob)

	// 1. Alice creates guild "Voyagers" (0x02).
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
	if name := r.ReadLengthPrefixedString(); name != "Voyagers" {
		t.Fatalf("guild name = %q, want Voyagers", name)
	}
	// Map broadcast: Bob sees Alice's guild name change.
	r = waitPacket(t, bob, opcodes.Send_GUILD_NAME_CHANGED)
	if cid := r.ReadInt(); cid != 511 {
		t.Fatalf("guild name broadcast cid = %d, want 511", cid)
	}
	if gname := r.ReadLengthPrefixedString(); gname != "Voyagers" {
		t.Fatalf("guild name broadcast = %q, want Voyagers", gname)
	}
	h.drain(alice, bob)

	// 2. Alice invites Bob (0x05), Bob denies, Alice re-invites, Bob accepts (0x06).
	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Bob")
	alice.client.send(w)

	r = waitPacketMatch(t, bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x05
	})
	_ = r.ReadUnsignedByte()
	if got := r.ReadInt(); got != gid {
		t.Fatalf("guild invite gid = %d, want %d", got, gid)
	}

	w = request(opcodes.Recv_DENY_GUILD_REQUEST)
	w.WriteByteInt(0x37)
	w.WriteMapleString("Alice")
	bob.client.send(w)

	r = waitPacketMatch(t, alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x37
	})
	_ = r.ReadUnsignedByte()
	if who := r.ReadLengthPrefixedString(); who != "Bob" {
		t.Fatalf("guild deny who = %q, want Bob", who)
	}

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x05)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x05
	})

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x06)
	w.WriteInt(gid)
	w.WriteInt(512)
	bob.client.send(w)

	waitPacketMatch(t, bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
	})
	r = waitPacketMatch(t, alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x27
	})
	_ = r.ReadUnsignedByte()
	if gotGID, gotCID := r.ReadInt(), r.ReadInt(); gotGID != gid || gotCID != 512 {
		t.Fatalf("newGuildMember got (%d, %d), want (%d, 512)", gotGID, gotCID, gid)
	}

	// 3. Change rank titles (0x0D), member rank (0x0E), notice (0x10), emblem (0x0F).
	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x0D)
	for _, title := range []string{"Captain", "FirstMate", "Officer", "Crew", "Rookie"} {
		w.WriteMapleString(title)
	}
	alice.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x3E
	})

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x0E)
	w.WriteInt(512)
	w.WriteByteInt(2)
	alice.client.send(w)
	r = waitPacketMatch(t, bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x40
	})
	_ = r.ReadUnsignedByte()
	if gotGID, gotCID, gotRank := r.ReadInt(), r.ReadInt(), r.ReadSignedByte(); gotGID != gid || gotCID != 512 || gotRank != 2 {
		t.Fatalf("changeRank got (%d, %d, %d), want (%d, 512, 2)", gotGID, gotCID, gotRank, gid)
	}

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x10)
	w.WriteMapleString("Welcome aboard!")
	alice.client.send(w)
	r = waitPacketMatch(t, bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x44
	})
	_ = r.ReadUnsignedByte()
	_ = r.ReadInt()
	if notice := r.ReadLengthPrefixedString(); notice != "Welcome aboard!" {
		t.Fatalf("guild notice = %q, want Welcome aboard!", notice)
	}

	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x0F)
	w.WriteShort(1001)
	w.WriteByteInt(3)
	w.WriteShort(2002)
	w.WriteByteInt(5)
	alice.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x42
	})

	// 4. Expel Bob (0x08).
	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x08)
	w.WriteInt(512)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x2F
	})

	// 5. Alice (leader) leaves -> guild disbands (0x07 -> 0x32).
	w = request(opcodes.Recv_GUILD_OPERATION)
	w.WriteByteInt(0x07)
	w.WriteInt(511)
	w.WriteMapleString("Alice")
	alice.client.send(w)
	waitPacketMatch(t, alice, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x32
	})
}

func TestSocialAllianceLifecycle(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[521] = newSocialChar(521, 71, "Alice", 30, 20_000_000, 130020000)
	h.store.players[522] = newSocialChar(522, 72, "Bob", 30, 20_000_000, 130020000)
	h.store.players[523] = newSocialChar(523, 73, "Carol", 30, 20_000_000, 130020000)

	alice := h.join(71, 521)
	bob := h.join(72, 522)
	carol := h.join(73, 523)
	h.drain(alice, bob, carol)

	createGuild := func(jc *joinedClient, name string) int32 {
		w := request(opcodes.Recv_GUILD_OPERATION)
		w.WriteByteInt(0x02)
		w.WriteMapleString(name)
		jc.client.send(w)
		r := waitPacketMatch(t, jc, opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
			return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
		})
		_ = r.ReadUnsignedByte()
		_ = r.ReadUnsignedByte()
		return r.ReadInt()
	}

	g1 := createGuild(alice, "Alpha")
	g2 := createGuild(bob, "Beta")
	g3 := createGuild(carol, "Gamma")
	h.drain(alice, bob, carol)

	alliance := h.srv.createAlliance("Union", g1, g2)
	if alliance.id <= 0 {
		t.Fatalf("expected positive alliance id, got %d", alliance.id)
	}

	// 1. Alice requests alliance info (0x01).
	w := request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x01)
	alice.client.send(w)
	waitPacketMatch(t, alice, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x0F
	})

	// 2. Alice invites Gamma (0x03), Carol declines, Alice re-invites, Carol accepts (0x04).
	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x03)
	w.WriteMapleString("Gamma")
	alice.client.send(w)
	r := waitPacketMatch(t, carol, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x03
	})
	_ = r.ReadUnsignedByte()
	if gotAID := r.ReadInt(); gotAID != alliance.id {
		t.Fatalf("alliance invite aid = %d, want %d", gotAID, alliance.id)
	}

	w = request(opcodes.Recv_DENY_ALLIANCE_REQUEST)
	w.WriteByteInt(0)
	w.WriteMapleString("Alice")
	w.WriteMapleString("Gamma")
	carol.client.send(w)
	waitPacket(t, alice, opcodes.Send_SERVERMESSAGE)

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x03)
	w.WriteMapleString("Gamma")
	alice.client.send(w)
	waitPacketMatch(t, carol, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x03
	})

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x04)
	w.WriteInt(alliance.id)
	carol.client.send(w)
	for _, jc := range []*joinedClient{alice, bob, carol} {
		waitPacketMatch(t, jc, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
			return p.Available() >= 1 && p.ReadUnsignedByte() == 0x12
		})
	}

	// 3. Notice (0x0A), rank titles (0x08), transfer leader (0x07), expel Gamma (0x06), leave/disband (0x02).
	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x0A)
	w.WriteMapleString("Raid at 8pm")
	alice.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x1C
	})

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x08)
	for _, title := range []string{"Chief", "Vice", "Lead", "Vet", "New"} {
		w.WriteMapleString(title)
	}
	alice.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x1A
	})

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x07)
	w.WriteInt(522) // Bob
	alice.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x0D
	})

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x06)
	w.WriteInt(g3)
	w.WriteInt(alliance.id)
	bob.client.send(w)
	waitPacketMatch(t, alice, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x10
	})
	waitPacketMatch(t, carol, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x1D
	})

	w = request(opcodes.Recv_ALLIANCE_OPERATION)
	w.WriteByteInt(0x02)
	bob.client.send(w)
	for _, jc := range []*joinedClient{alice, bob} {
		waitPacketMatch(t, jc, opcodes.Send_ALLIANCE_OPERATION, func(p *packet.Reader) bool {
			return p.Available() >= 1 && p.ReadUnsignedByte() == 0x1D
		})
	}
}

func TestSocialBuddyLifecycle(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[531] = newSocialChar(531, 81, "Alice", 30, 1000, 130020000)
	h.store.players[532] = newSocialChar(532, 82, "Bob", 25, 1000, 130020000)

	alice := h.join(81, 531)
	bob := h.join(82, 532)
	h.drain(alice, bob)

	// 1. Refresh (mode=0).
	w := request(opcodes.Recv_BUDDYLIST_MODIFY)
	w.WriteByteInt(0)
	alice.client.send(w)
	r := waitPacketMatch(t, alice, opcodes.Send_BUDDYLIST, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x07
	})
	_ = r.ReadUnsignedByte()
	if n := r.ReadUnsignedByte(); n != 0 {
		t.Fatalf("initial buddy count = %d, want 0", n)
	}

	// 2. Alice adds Bob (mode=1) -> Alice gets list (1 buddy), Bob gets buddy request (0x09).
	w = request(opcodes.Recv_BUDDYLIST_MODIFY)
	w.WriteByteInt(1)
	w.WriteMapleString("Bob")
	w.WriteMapleString("Friends")
	alice.client.send(w)

	r = waitPacketMatch(t, alice, opcodes.Send_BUDDYLIST, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x07 && p.ReadUnsignedByte() == 1
	})
	_ = r.ReadUnsignedByte()
	if n := r.ReadUnsignedByte(); n != 1 {
		t.Fatalf("alice buddy count = %d, want 1", n)
	}
	r = waitPacketMatch(t, bob, opcodes.Send_BUDDYLIST, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x09
	})
	_ = r.ReadUnsignedByte()
	if fromID := r.ReadInt(); fromID != 531 {
		t.Fatalf("buddy request fromID = %d, want 531", fromID)
	}

	// 3. Bob accepts (mode=2) -> Bob gets list with Alice online, Alice gets buddyChannel (0x14, ch=0).
	w = request(opcodes.Recv_BUDDYLIST_MODIFY)
	w.WriteByteInt(2)
	w.WriteInt(531)
	bob.client.send(w)

	waitPacketMatch(t, bob, opcodes.Send_BUDDYLIST, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x07 && p.ReadUnsignedByte() == 1
	})
	r = waitPacketMatch(t, alice, opcodes.Send_BUDDYLIST, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x14
	})
	_ = r.ReadUnsignedByte()
	if cid, _, ch := r.ReadInt(), r.ReadUnsignedByte(), r.ReadInt(); cid != 532 || ch != 0 {
		t.Fatalf("buddy online got (cid=%d, ch=%d), want (532, 0)", cid, ch)
	}

	// 4. Alice deletes Bob (mode=3) -> Bob gets offline notification (0x14, ch=-1).
	w = request(opcodes.Recv_BUDDYLIST_MODIFY)
	w.WriteByteInt(3)
	w.WriteInt(532)
	alice.client.send(w)

	waitPacketMatch(t, alice, opcodes.Send_BUDDYLIST, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x07 && p.ReadUnsignedByte() == 0
	})
	r = waitPacketMatch(t, bob, opcodes.Send_BUDDYLIST, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x14
	})
	_ = r.ReadUnsignedByte()
	if cid, _, ch := r.ReadInt(), r.ReadUnsignedByte(), r.ReadInt(); cid != 531 || ch != -1 {
		t.Fatalf("buddy offline got (cid=%d, ch=%d), want (531, -1)", cid, ch)
	}
}

func TestSocialMessengerLifecycle(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[541] = newSocialChar(541, 91, "Alice", 30, 1000, 130020000)
	h.store.players[542] = newSocialChar(542, 92, "Bob", 25, 1000, 130020000)

	alice := h.join(91, 541)
	bob := h.join(92, 542)
	h.drain(alice, bob)

	// 1. Alice opens messenger (mode=0, id=0) -> receives join pos=0.
	w := request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(0)
	alice.client.send(w)

	r := waitPacketMatch(t, alice, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
	_ = r.ReadUnsignedByte()
	if pos := r.ReadUnsignedByte(); pos != 0 {
		t.Fatalf("messenger open pos = %d, want 0", pos)
	}

	// 2. Alice invites Bob (mode=3), Bob declines (mode=5), Alice re-invites, Bob joins.
	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(3)
	w.WriteMapleString("Bob")
	alice.client.send(w)

	r = waitPacketMatch(t, bob, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x03
	})
	_ = r.ReadUnsignedByte()
	if from := r.ReadLengthPrefixedString(); from != "Alice" {
		t.Fatalf("messenger invite from = %q, want Alice", from)
	}
	_ = r.ReadUnsignedByte()
	mid := r.ReadInt()
	if mid <= 0 {
		t.Fatalf("expected positive messengerID, got %d", mid)
	}

	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(5)
	w.WriteMapleString("Alice")
	w.WriteMapleString("Bob")
	w.WriteByteInt(0)
	bob.client.send(w)

	waitPacketMatch(t, alice, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x05
	})

	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(3)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacketMatch(t, bob, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x03
	})

	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(0)
	w.WriteInt(mid)
	bob.client.send(w)

	r = waitPacketMatch(t, bob, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x01
	})
	_ = r.ReadUnsignedByte()
	if pos := r.ReadUnsignedByte(); pos != 1 {
		t.Fatalf("bob messenger pos = %d, want 1", pos)
	}
	// Both receive addMessengerPlayer (0x00).
	waitPacketMatch(t, bob, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x00
	})
	waitPacketMatch(t, alice, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x00
	})

	// 3. Alice chats (mode=6) -> Bob receives 0x06.
	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(6)
	w.WriteMapleString("Alice : hello")
	alice.client.send(w)
	r = waitPacketMatch(t, bob, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 1 && p.ReadUnsignedByte() == 0x06
	})
	_ = r.ReadUnsignedByte()
	if msg := r.ReadLengthPrefixedString(); msg != "Alice : hello" {
		t.Fatalf("messenger chat = %q, want 'Alice : hello'", msg)
	}

	// 4. Bob leaves (mode=2) -> Alice receives 0x02 (pos=1).
	w = request(opcodes.Recv_MESSENGER)
	w.WriteByteInt(2)
	bob.client.send(w)
	r = waitPacketMatch(t, alice, opcodes.Send_MESSENGER, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x02
	})
	_ = r.ReadUnsignedByte()
	if pos := r.ReadUnsignedByte(); pos != 1 {
		t.Fatalf("messenger leave pos = %d, want 1", pos)
	}
}

func TestSocialFamilyLifecycle(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[551] = newSocialChar(551, 101, "Alice", 30, 1_000_000, 130020000)
	h.store.players[552] = newSocialChar(552, 102, "Bob", 25, 1_000_000, 130020000)

	alice := h.join(101, 551)
	bob := h.join(102, 552)
	h.drain(alice, bob)

	// 1. Open empty family.
	alice.client.send(request(opcodes.Recv_OPEN_FAMILY))
	waitPacket(t, alice, opcodes.Send_FAMILY_INFO_RESULT)

	// 2. Alice invites Bob, Bob declines, Alice re-invites, Bob accepts.
	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)

	r := waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)
	if inviterID, inviterName := r.ReadInt(), r.ReadLengthPrefixedString(); inviterID != 551 || inviterName != "Alice" {
		t.Fatalf("family invite got (%d, %q), want (551, Alice)", inviterID, inviterName)
	}

	w = request(opcodes.Recv_ACCEPT_FAMILY)
	w.WriteInt(551)
	w.WriteMapleString("Alice")
	w.WriteByteInt(0)
	bob.client.send(w)

	r = waitPacket(t, alice, opcodes.Send_FAMILY_JOIN_REQUEST_RESULT)
	if accepted, who := r.ReadUnsignedByte() != 0, r.ReadLengthPrefixedString(); accepted || who != "Bob" {
		t.Fatalf("family decline got (%v, %q), want (false, Bob)", accepted, who)
	}

	w = request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)

	w = request(opcodes.Recv_ACCEPT_FAMILY)
	w.WriteInt(551)
	w.WriteMapleString("Alice")
	w.WriteByteInt(1)
	bob.client.send(w)

	r = waitPacket(t, alice, opcodes.Send_FAMILY_JOIN_REQUEST_RESULT)
	if accepted, who := r.ReadUnsignedByte() != 0, r.ReadLengthPrefixedString(); !accepted || who != "Bob" {
		t.Fatalf("family accept got (%v, %q), want (true, Bob)", accepted, who)
	}
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_ACCEPTED)
	h.drain(alice, bob)

	// 3. Open pedigree & change family message.
	w = request(opcodes.Recv_OPEN_FAMILY_PEDIGREE)
	w.WriteMapleString("Alice")
	alice.client.send(w)
	r = waitPacket(t, alice, opcodes.Send_FAMILY_CHART_RESULT)
	if rootID := r.ReadInt(); rootID != 551 {
		t.Fatalf("pedigree charID = %d, want 551", rootID)
	}

	w = request(opcodes.Recv_CHANGE_FAMILY_MESSAGE)
	w.WriteMapleString("Stay together!")
	alice.client.send(w)
	r = waitPacket(t, alice, opcodes.Send_FAMILY_INFO_RESULT)
	_ = r.ReadInt()   // rep
	_ = r.ReadInt()   // totalRep
	_ = r.ReadInt()   // todayRep
	_ = r.ReadShort() // juniors
	_ = r.ReadShort() // maxJuniors
	_ = r.ReadShort() // 0
	_ = r.ReadInt()   // leaderID
	_ = r.ReadLengthPrefixedString()
	if msg := r.ReadLengthPrefixedString(); msg != "Stay together!" {
		t.Fatalf("family message = %q, want 'Stay together!'", msg)
	}

	// 4. Grant reputation and test Summon Family (idx=1): deny refunds rep, accept warps Bob.
	hub := h.srv.social()
	hub.mu.Lock()
	hub.familyByChar[551].reputation = 5000
	hub.mu.Unlock()

	w = request(opcodes.Recv_USE_FAMILY)
	w.WriteInt(1)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_SUMMON_REQUEST)

	// Bob declines summon -> Alice gets rep refunded.
	w = request(opcodes.Recv_FAMILY_SUMMON_RESPONSE)
	w.WriteMapleString("Alice")
	w.WriteByteInt(0)
	bob.client.send(w)
	waitPacket(t, alice, opcodes.Send_SERVERMESSAGE)

	hub.mu.Lock()
	repAfterDeny := hub.familyByChar[551].reputation
	hub.mu.Unlock()
	if repAfterDeny != 5000 {
		t.Fatalf("rep after summon deny = %d, want 5000", repAfterDeny)
	}

	// Summon again and accept -> Bob receives WARP_TO_MAP.
	w = request(opcodes.Recv_USE_FAMILY)
	w.WriteInt(1)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_SUMMON_REQUEST)

	w = request(opcodes.Recv_FAMILY_SUMMON_RESPONSE)
	w.WriteMapleString("Alice")
	w.WriteByteInt(1)
	bob.client.send(w)
	waitPacket(t, bob, opcodes.Send_SET_FIELD)
	h.drain(alice, bob)

	// 5. Bob separates from Alice (junior separation 0x95).
	bob.client.send(request(opcodes.Recv_SEPARATE_FAMILY_BY_JUNIOR))
	waitPacket(t, bob, opcodes.Send_FAMILY_INFO_RESULT)
	waitPacket(t, alice, opcodes.Send_FAMILY_INFO_RESULT)

	// 6. Re-join and have Alice separate Bob (senior separation 0x94).
	w = request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)

	w = request(opcodes.Recv_ACCEPT_FAMILY)
	w.WriteInt(551)
	w.WriteMapleString("Alice")
	w.WriteByteInt(1)
	bob.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_ACCEPTED)
	h.drain(alice, bob)

	w = request(opcodes.Recv_SEPARATE_FAMILY_BY_SENIOR)
	w.WriteInt(552)
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_INFO_RESULT)
	waitPacket(t, alice, opcodes.Send_FAMILY_RESULT)
}
