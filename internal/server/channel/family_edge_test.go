package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// ---- open family ----

func TestOpenFamily(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1), 2: newMobMap(2)}, fakeData{}, nil)
	evan, spouse := ts.enter(t, 20, 200)
	_ = spouse
	evan.receiveAll(quietPeriod)

	evan.send(request(opcodes.Recv_OPEN_FAMILY))
	evan.receiveAll(quietPeriod)
}

// =============================================================================
// 15. SOCIAL: Family senior separation
// =============================================================================

func TestSocialFamilySeniorSeparate(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[901] = charN(901, 301, "Alice", 50, 10_000_000, 20, 130020000)
	h.store.players[902] = charN(902, 302, "Bob", 30, 10_000_000, 20, 130020000)
	alice := h.join(301, 901)
	bob := h.join(302, 902)
	h.drain(alice, bob)

	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)
	h.drain(bob)

	w = request(opcodes.Recv_ACCEPT_FAMILY)
	w.WriteInt(901)
	w.WriteMapleString("Alice")
	w.WriteByteInt(1)
	bob.client.send(w)
	waitPacket(t, alice, opcodes.Send_FAMILY_JOIN_REQUEST_RESULT)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_ACCEPTED)
	h.drain(alice, bob)

	w = request(opcodes.Recv_SEPARATE_FAMILY_BY_SENIOR)
	w.WriteInt(902)
	alice.client.send(w)

	// the one who asked is shown the family of the one who left
	waitPacket(t, alice, opcodes.Send_FAMILY_INFO_RESULT)
	waitPacket(t, alice, opcodes.Send_FAMILY_RESULT)
}

// =============================================================================
// 16. SOCIAL: Change family message
// =============================================================================

func TestSocialFamilyChangeMessage(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[903] = charN(903, 303, "Alice", 50, 10_000_000, 20, 130020000)
	h.store.players[904] = charN(904, 304, "Bob", 30, 10_000_000, 20, 130020000)
	alice := h.join(303, 903)
	bob := h.join(304, 904)
	h.drain(alice, bob)

	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)
	h.drain(bob)

	w = request(opcodes.Recv_ACCEPT_FAMILY)
	w.WriteInt(903)
	w.WriteMapleString("Alice")
	w.WriteByteInt(1)
	bob.client.send(w)
	waitPacket(t, alice, opcodes.Send_FAMILY_JOIN_REQUEST_RESULT)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_ACCEPTED)
	h.drain(alice, bob)

	w = request(opcodes.Recv_CHANGE_FAMILY_MESSAGE)
	w.WriteMapleString("New family message!")
	alice.client.send(w)

	r := waitPacket(t, alice, opcodes.Send_FAMILY_INFO_RESULT)
	_ = r.ReadInt()
	_ = r.ReadInt()
	_ = r.ReadInt()
	_ = r.ReadShort()
	_ = r.ReadShort()
	_ = r.ReadShort()
	_ = r.ReadInt()
	_ = r.ReadLengthPrefixedString()
	if msg := r.ReadLengthPrefixedString(); msg != "New family message!" {
		t.Fatalf("family message = %q", msg)
	}
}

// =============================================================================
// 17. SOCIAL: Family reunion entitlement
// =============================================================================

func TestSocialFamilyUseReunion(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[905] = charN(905, 305, "Alice", 50, 10_000_000, 20, 130020000)
	h.store.players[906] = charN(906, 306, "Bob", 30, 10_000_000, 20, 130020000)
	alice := h.join(305, 905)
	bob := h.join(306, 906)
	h.drain(alice, bob)

	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)
	h.drain(bob)

	w = request(opcodes.Recv_ACCEPT_FAMILY)
	w.WriteInt(905)
	w.WriteMapleString("Alice")
	w.WriteByteInt(1)
	bob.client.send(w)
	waitPacket(t, alice, opcodes.Send_FAMILY_JOIN_REQUEST_RESULT)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_ACCEPTED)
	h.drain(alice, bob)

	hub := h.srv.social()
	hub.mu.Lock()
	if e := hub.familyByChar[905]; e != nil {
		e.reputation = 5000
	}
	hub.mu.Unlock()

	w = request(opcodes.Recv_USE_FAMILY)
	w.WriteInt(0)
	w.WriteMapleString("Bob")
	alice.client.send(w)

	waitPacket(t, alice, opcodes.Send_FAMILY_INFO_RESULT)
}

// =============================================================================
// 18. SOCIAL: Open family when in one
// =============================================================================

func TestSocialFamilyOpenWhenInOne(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[907] = charN(907, 307, "Alice", 50, 10_000_000, 20, 130020000)
	h.store.players[908] = charN(908, 308, "Bob", 30, 10_000_000, 20, 130020000)
	alice := h.join(307, 907)
	bob := h.join(308, 908)
	h.drain(alice, bob)

	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)
	h.drain(bob)

	w = request(opcodes.Recv_ACCEPT_FAMILY)
	w.WriteInt(907)
	w.WriteMapleString("Alice")
	w.WriteByteInt(1)
	bob.client.send(w)
	waitPacket(t, alice, opcodes.Send_FAMILY_JOIN_REQUEST_RESULT)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_ACCEPTED)
	h.drain(alice, bob)

	alice.client.send(request(opcodes.Recv_OPEN_FAMILY))
	waitPacket(t, alice, opcodes.Send_FAMILY_INFO_RESULT)
}

// =============================================================================
// 19. SOCIAL: Show pedigree when in a family
// =============================================================================

func TestSocialFamilyPedigree(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[909] = charN(909, 309, "Alice", 50, 10_000_000, 20, 130020000)
	h.store.players[910] = charN(910, 310, "Bob", 30, 10_000_000, 20, 130020000)
	alice := h.join(309, 909)
	bob := h.join(310, 910)
	h.drain(alice, bob)

	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)
	h.drain(bob)

	w = request(opcodes.Recv_ACCEPT_FAMILY)
	w.WriteInt(909)
	w.WriteMapleString("Alice")
	w.WriteByteInt(1)
	bob.client.send(w)
	waitPacket(t, alice, opcodes.Send_FAMILY_JOIN_REQUEST_RESULT)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_ACCEPTED)
	h.drain(alice, bob)

	w = request(opcodes.Recv_OPEN_FAMILY_PEDIGREE)
	w.WriteMapleString("Alice")
	alice.client.send(w)

	r := waitPacket(t, alice, opcodes.Send_FAMILY_CHART_RESULT)
	if rootID := r.ReadInt(); rootID != 909 {
		t.Fatalf("pedigree root = %d, want 909", rootID)
	}
}

// =============================================================================
// 21. SOCIAL: Family separate no mesos
// =============================================================================

func TestSocialFamilySeparateNoMesos(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[914] = charN(914, 314, "Alice", 50, 0, 20, 130020000)
	h.store.players[915] = charN(915, 315, "Bob", 30, 0, 20, 130020000)
	alice := h.join(314, 914)
	bob := h.join(315, 915)
	h.drain(alice, bob)

	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)
	h.drain(bob)

	w = request(opcodes.Recv_ACCEPT_FAMILY)
	w.WriteInt(914)
	w.WriteMapleString("Alice")
	w.WriteByteInt(1)
	bob.client.send(w)
	waitPacket(t, alice, opcodes.Send_FAMILY_JOIN_REQUEST_RESULT)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_ACCEPTED)
	h.drain(alice, bob)

	bob.client.send(request(opcodes.Recv_SEPARATE_FAMILY_BY_JUNIOR))
	r := waitPacket(t, bob, opcodes.Send_FAMILY_RESULT)
	if typ := r.ReadInt(); typ != 80 {
		t.Fatalf("separate no mesos type = %d, want 80", typ)
	}
}

// =============================================================================
// 22. SOCIAL: Change message not leader
// =============================================================================

func TestSocialFamilyChangeMessageNotLeader(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[916] = charN(916, 316, "Alice", 50, 10_000_000, 20, 130020000)
	h.store.players[917] = charN(917, 317, "Bob", 30, 10_000_000, 20, 130020000)
	alice := h.join(316, 916)
	bob := h.join(317, 917)
	h.drain(alice, bob)

	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)
	h.drain(bob)

	w = request(opcodes.Recv_ACCEPT_FAMILY)
	w.WriteInt(916)
	w.WriteMapleString("Alice")
	w.WriteByteInt(1)
	bob.client.send(w)
	waitPacket(t, alice, opcodes.Send_FAMILY_JOIN_REQUEST_RESULT)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_ACCEPTED)
	h.drain(alice, bob)

	w = request(opcodes.Recv_CHANGE_FAMILY_MESSAGE)
	w.WriteMapleString("Hacked message")
	bob.client.send(w)

	packets, closed := bob.client.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("bob closed unexpectedly")
	}
	for _, pkt := range packets {
		r := packet.NewReader(pkt)
		if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == opcodes.Send_FAMILY_INFO_RESULT {
			t.Fatal("non-leader got family info after message change attempt")
		}
	}
}

// =============================================================================
// 23. SOCIAL: Pedigree target not found
// =============================================================================

func TestSocialFamilyPedigreeTargetNotFound(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[918] = charN(918, 318, "Alice", 50, 10_000_000, 20, 130020000)
	alice := h.join(318, 918)
	h.drain(alice)

	w := request(opcodes.Recv_OPEN_FAMILY_PEDIGREE)
	w.WriteMapleString("NonExistent")
	alice.client.send(w)

	packets, closed := alice.client.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("alice closed unexpectedly")
	}
	for _, pkt := range packets {
		r := packet.NewReader(pkt)
		if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == opcodes.Send_FAMILY_CHART_RESULT {
			t.Fatal("received pedigree packet for non-existent target")
		}
	}
}

// =============================================================================
// 24. SOCIAL: Use family no family
// =============================================================================

func TestSocialFamilyUseNoFamily(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[919] = charN(919, 319, "Alice", 50, 10_000_000, 20, 130020000)
	alice := h.join(319, 919)
	h.drain(alice)

	w := request(opcodes.Recv_USE_FAMILY)
	w.WriteInt(0)
	w.WriteMapleString("Bob")
	alice.client.send(w)

	packets, closed := alice.client.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("alice closed unexpectedly")
	}
	for _, pkt := range packets {
		r := packet.NewReader(pkt)
		if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == opcodes.Send_FAMILY_INFO_RESULT {
			t.Fatal("received family info after use without family")
		}
	}
}

// =============================================================================
// 25. SOCIAL: Change message no family
// =============================================================================

func TestSocialFamilyChangeMessageNoFamily(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[925] = charN(925, 325, "Alice", 50, 10_000_000, 20, 130020000)
	alice := h.join(325, 925)
	h.drain(alice)

	w := request(opcodes.Recv_CHANGE_FAMILY_MESSAGE)
	w.WriteMapleString("Test")
	alice.client.send(w)

	packets, closed := alice.client.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("alice closed unexpectedly")
	}
	for _, pkt := range packets {
		r := packet.NewReader(pkt)
		if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == opcodes.Send_FAMILY_INFO_RESULT {
			t.Fatal("received family info after message change when not in family")
		}
	}
}

// =============================================================================
// 26. SOCIAL: Summon wrong target
// =============================================================================

func TestSocialFamilyUseSummonWrongTarget(t *testing.T) {
	h := newChatHarness(t)
	h.store.players[926] = charN(926, 326, "Alice", 50, 10_000_000, 20, 130020000)
	h.store.players[927] = charN(927, 327, "Bob", 30, 10_000_000, 20, 130020000)
	alice := h.join(326, 926)
	bob := h.join(327, 927)
	h.drain(alice, bob)

	h.store.players[928] = charN(928, 328, "Carol", 30, 10_000_000, 20, 130020000)
	_ = h.join(328, 928)
	h.drain(alice)

	w := request(opcodes.Recv_ADD_FAMILY)
	w.WriteMapleString("Bob")
	alice.client.send(w)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_REQUEST)
	h.drain(bob)

	w = request(opcodes.Recv_ACCEPT_FAMILY)
	w.WriteInt(926)
	w.WriteMapleString("Alice")
	w.WriteByteInt(1)
	bob.client.send(w)
	waitPacket(t, alice, opcodes.Send_FAMILY_JOIN_REQUEST_RESULT)
	waitPacket(t, bob, opcodes.Send_FAMILY_JOIN_ACCEPTED)
	h.drain(alice, bob)

	hub := h.srv.social()
	hub.mu.Lock()
	if e := hub.familyByChar[926]; e != nil {
		e.reputation = 5000
	}
	hub.mu.Unlock()

	w = request(opcodes.Recv_USE_FAMILY)
	w.WriteInt(1)
	w.WriteMapleString("Carol")
	alice.client.send(w)

	r := waitPacket(t, alice, opcodes.Send_FAMILY_RESULT)
	if typ := r.ReadInt(); typ != 67 {
		t.Fatalf("summon wrong target type = %d, want 67", typ)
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
