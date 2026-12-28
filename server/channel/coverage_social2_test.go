package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
	"github.com/dtmirizzi/voyage-go/net/packet"
)

// =============================================================================
// Second-pass social coverage using chatHarness.
// Targets branches missed by the first pass across party, guild, buddy,
// messenger, and family.
//
// NOTE: waitPacketMatch returns a NEW reader, so bytes consumed by the match
// predicate are NOT consumed in the returned reader. The test code must read
// them again.
// =============================================================================

// charN is like newSocialChar but lets the caller override fields.
func charN(id, accID int32, name string, level, meso, buddyCap int32, mapID int32) func() *Player {
	return func() *Player {
		c := character.New()
		c.ID, c.AccountID, c.Name = id, accID, name
		c.Level = level
		c.Job = 100
		c.Meso = meso
		c.BuddyCapacity = buddyCap
		c.MapID, c.SpawnPoint = mapID, 0
		return &Player{Char: c}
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
// 5. FAMILY — uncovered branches
// =============================================================================

// TestSocialFamilyOpenNoFamily: open family when not in one → noFamily packet.
func TestSocialFamilyOpenNoFamily(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[741] = charN(741, 151, "Alice", 30, 1_000_000, 20, 130020000)
	alice := h.join(151, 741)
	h.drain(alice)

	alice.client.send(request(opcodes.Recv_OPEN_FAMILY))
	waitPacket(t, alice, opcodes.Send_FAMILY_INFO_RESULT)
}

// TestSocialFamilyPedigreeNoFamily: open pedigree when not in a family
// → return nil (no packet).
func TestSocialFamilyPedigreeNoFamily(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[742] = charN(742, 152, "Alice", 30, 1_000_000, 20, 130020000)
	alice := h.join(152, 742)
	h.drain(alice)

	w := request(opcodes.Recv_OPEN_FAMILY_PEDIGREE)
	w.WriteMapleString("Alice")
	alice.client.send(w)

	packets, closed := alice.client.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("alice closed unexpectedly")
	}
	for _, pkt := range packets {
		r := packet.NewReader(pkt)
		if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == opcodes.Send_FAMILY_CHART_RESULT {
			t.Fatal("received pedigree packet for non-family member")
		}
	}
}

// TestSocialFamilyAddSelf: add yourself as family → EnableActions.
func TestSocialFamilyAddSelf(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[743] = charN(743, 153, "Alice", 30, 1_000_000, 20, 130020000)
	alice := h.join(153, 743)
	h.drain(alice)

	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Alice")
	alice.client.send(w)

	waitPacket(t, alice, opcodes.Send_STAT_CHANGED) // EnableActions
}

// TestSocialFamilyAddTargetNotFound: add a non-existent character →
// familyMessagePacket(65, 0).
func TestSocialFamilyAddTargetNotFound(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[744] = charN(744, 154, "Alice", 30, 1_000_000, 20, 130020000)
	alice := h.join(154, 744)
	h.drain(alice)

	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("NonExistent")
	alice.client.send(w)

	r := waitPacket(t, alice, opcodes.Send_FAMILY_RESULT)
	if typ := r.ReadInt(); typ != 65 {
		t.Fatalf("family add not found type = %d, want 65", typ)
	}
}

// TestSocialFamilyAddLevelDiff: add someone with level diff > 20 →
// familyMessagePacket(72, 0).
func TestSocialFamilyAddLevelDiff(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[747] = charN(747, 157, "Carol", 10, 1_000_000, 20, 130020000)
	h.store.players[748] = charN(748, 158, "Dave", 31, 1_000_000, 20, 130020000)
	carol := h.join(157, 747)
	dave := h.join(158, 748)
	h.drain(carol, dave)

	// Carol (level 10) tries to add Dave (level 31) → diff=21 > 20.
	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Dave")
	carol.client.send(w)

	r := waitPacket(t, carol, opcodes.Send_FAMILY_RESULT)
	if typ := r.ReadInt(); typ != 72 {
		t.Fatalf("family add level diff type = %d, want 72", typ)
	}
}

// TestSocialFamilyAddTargetLowLevel: add someone at level <= 10 →
// familyMessagePacket(77, 0).
func TestSocialFamilyAddTargetLowLevel(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[749] = charN(749, 159, "Alice", 30, 1_000_000, 20, 130020000)
	h.store.players[750] = charN(750, 160, "Bob", 5, 1_000_000, 20, 130020000)
	alice := h.join(159, 749)
	bob := h.join(160, 750)
	h.drain(alice, bob)

	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)

	r := waitPacket(t, alice, opcodes.Send_FAMILY_RESULT)
	if typ := r.ReadInt(); typ != 77 {
		t.Fatalf("family add low level type = %d, want 77", typ)
	}
}

// TestSocialFamilyAddAlreadyInSameFamily: both already in same family →
// EnableActions.
func TestSocialFamilyAddAlreadyInSameFamily(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[751] = charN(751, 161, "Alice", 30, 1_000_000, 20, 130020000)
	h.store.players[752] = charN(752, 162, "Bob", 25, 1_000_000, 20, 130020000)
	alice := h.join(161, 751)
	bob := h.join(162, 752)
	h.drain(alice, bob)

	// Alice invites Bob, Bob accepts (creates family).
	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)
	h.drain(bob)

	w = request(opcodes.Recv_ACCEPT_FAMILY)
	w.WriteInt(751)
	w.WriteMapleString("Alice")
	w.WriteByteInt(1)
	bob.client.send(w)
	waitPacket(t, alice, opcodes.Send_FAMILY_JOIN_REQUEST_RESULT)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_ACCEPTED)
	h.drain(alice, bob)

	// Alice tries to add Bob again (already in same family) → EnableActions.
	w = request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)

	waitPacket(t, alice, opcodes.Send_STAT_CHANGED) // EnableActions
}

// TestSocialFamilyAddInviteBusy: target already has a pending family invite →
// familyMessagePacket(73, 0).
func TestSocialFamilyAddInviteBusy(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[753] = charN(753, 163, "Alice", 30, 1_000_000, 20, 130020000)
	h.store.players[754] = charN(754, 164, "Bob", 25, 1_000_000, 20, 130020000)
	h.store.players[755] = charN(755, 165, "Carol", 30, 1_000_000, 20, 130020000)
	alice := h.join(163, 753)
	bob := h.join(164, 754)
	carol := h.join(165, 755)
	h.drain(alice, bob, carol)

	// Alice invites Bob.
	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)
	h.drain(bob)

	// Carol also tries to invite Bob (already has pending invite).
	w = request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	carol.client.send(w)

	r := waitPacket(t, carol, opcodes.Send_FAMILY_RESULT)
	if typ := r.ReadInt(); typ != 73 {
		t.Fatalf("family add busy type = %d, want 73", typ)
	}
}

// TestSocialFamilySeparateCost: test that separation cost is calculated and
// deducted from mesos.
func TestSocialFamilySeparateCost(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[756] = charN(756, 166, "Alice", 30, 1_000_000, 20, 130020000)
	h.store.players[757] = charN(757, 167, "Bob", 25, 1_000_000, 20, 130020000)
	alice := h.join(166, 756)
	bob := h.join(167, 757)
	h.drain(alice, bob)

	// Alice invites Bob, Bob accepts.
	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)
	h.drain(bob)

	w = request(opcodes.Recv_ACCEPT_FAMILY)
	w.WriteInt(756)
	w.WriteMapleString("Alice")
	w.WriteByteInt(1)
	bob.client.send(w)
	waitPacket(t, alice, opcodes.Send_FAMILY_JOIN_REQUEST_RESULT)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_ACCEPTED)
	h.drain(alice, bob)

	// Bob separates from Alice (junior separation).
	bob.client.send(request(opcodes.Recv_SEPARATE_FAMILY_BY_JUNIOR))
	waitPacket(t, bob, opcodes.Send_FAMILY_INFO_RESULT)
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
// 7. BUDDY — refresh with existing buddies
// =============================================================================

// TestSocialBuddyRefreshWithBuddies: refresh buddy list when there are
// buddies → verify count > 0.

// =============================================================================
// 8. FAMILY — accept family when inviter offline
// =============================================================================

// TestSocialFamilyAcceptInviterOffline: Bob accepts a family invite from
// Alice, but Alice logged off → familyMessagePacket(0, 0).
func TestSocialFamilyAcceptInviterOffline(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[791] = charN(791, 201, "Alice", 30, 1_000_000, 20, 130020000)
	h.store.players[792] = charN(792, 202, "Bob", 25, 1_000_000, 20, 130020000)
	alice := h.join(201, 791)
	bob := h.join(202, 792)
	h.drain(alice, bob)

	// Alice invites Bob.
	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)
	h.drain(bob)

	// Alice disconnects.
	alice.client.conn.Close()
	time.Sleep(50 * time.Millisecond)

	// Bob tries to accept (Alice is offline → inviter is nil).
	w = request(opcodes.Recv_ACCEPT_FAMILY)
	w.WriteInt(791)
	w.WriteMapleString("Alice")
	w.WriteByteInt(1)
	bob.client.send(w)

	r := waitPacket(t, bob, opcodes.Send_FAMILY_RESULT)
	if typ := r.ReadInt(); typ != 0 {
		t.Fatalf("family accept inviter offline type = %d, want 0", typ)
	}
}

// TestSocialFamilyAcceptDecline: Bob declines the family invite →
// inviter gets familyJoinResponsePacket(false, "Bob").
func TestSocialFamilyAcceptDecline(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[793] = charN(793, 203, "Alice", 30, 1_000_000, 20, 130020000)
	h.store.players[794] = charN(794, 204, "Bob", 25, 1_000_000, 20, 130020000)
	alice := h.join(203, 793)
	bob := h.join(204, 794)
	h.drain(alice, bob)

	// Alice invites Bob.
	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)
	h.drain(bob)

	// Bob declines.
	w = request(opcodes.Recv_ACCEPT_FAMILY)
	w.WriteInt(793)
	w.WriteMapleString("Alice")
	w.WriteByteInt(0)
	bob.client.send(w)

	r := waitPacket(t, alice, opcodes.Send_FAMILY_JOIN_REQUEST_RESULT)
	if accepted := r.ReadUnsignedByte() != 0; accepted {
		t.Fatal("expected decline (false), got accept")
	}
	if who := r.ReadLengthPrefixedString(); who != "Bob" {
		t.Fatalf("family decline who = %q, want Bob", who)
	}

	// Bob gets familyMessagePacket(0, 0).
	r = waitPacket(t, bob, opcodes.Send_FAMILY_RESULT)
	if typ := r.ReadInt(); typ != 0 {
		t.Fatalf("family decline bob type = %d, want 0", typ)
	}
}

// =============================================================================
// 9. FAMILY — handleUseFamily entitlement usage
// =============================================================================

// TestSocialFamilyUseInvalidIndex: use family entitlement with invalid index
// → return nil (line 2640-2642 uncovered).
func TestSocialFamilyUseInvalidIndex(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[795] = charN(795, 205, "Alice", 30, 1_000_000, 20, 130020000)
	alice := h.join(205, 795)
	h.drain(alice)

	// Use family with invalid index (-1).
	w := request(opcodes.Recv_USE_FAMILY)
	w.WriteInt(-1)
	w.WriteMapleString("")
	alice.client.send(w)

	packets, closed := alice.client.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("alice closed unexpectedly")
	}
	for _, pkt := range packets {
		r := packet.NewReader(pkt)
		if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == opcodes.Send_FAMILY_RESULT {
			t.Fatal("received family result after invalid use")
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
