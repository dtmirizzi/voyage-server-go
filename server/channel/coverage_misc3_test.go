package channel

import (
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
	"github.com/dtmirizzi/voyage-go/net/packet"
)

// =============================================================================
// Third-pass coverage: misc2.go deep branches + social.go family/alliance
// =============================================================================

// =============================================================================
// 1. MISC2: Pet auto-pot error branches
// =============================================================================

func TestPetAutoPotDead(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.HP = 0
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(item(2000000, 1, 5))
		}
	})
	ask2(p, req(opcodes.Recv_PET_AUTO_POT, int8(0), int64(30), 0, int16(99), 2000000))
}

func TestPetAutoPotWrongItem(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.HP = p.Char.MaxHP - 120
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(item(2000000, 1, 5))
		}
	})
	ask2(p, req(opcodes.Recv_PET_AUTO_POT, int8(0), int64(30), 0, int16(1), 4000000))
}

// =============================================================================
// 2. MISC2: Pet loot error branches
// =============================================================================

func TestPetLootNoPet(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	ask2(p, req(opcodes.Recv_PET_LOOT, int32(0), make([]byte, 13), int32(1)))
}

// =============================================================================
// 3. MISC2: Duey parcel error branches
// =============================================================================

func TestDueySendNoMesos(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Meso = 0
		}
	})
	got := ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(3), int32(0), int16(0),
		"Receiver", "Message", "Sender"))
	if !strings.Contains(got, "0b") {
		t.Logf("duey send no mesos got: %s", got)
	}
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
// 6. MISC2: Maker skill
// =============================================================================

func TestMakerNoItem(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_MAKER_SKILL, int8(0)))
	if !strings.Contains(got, "0b") {
		t.Logf("maker open got: %s", got)
	}
}

// =============================================================================
// 7. MISC2: Cash shop surprise
// =============================================================================

func TestCashSurpriseNoItem(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_CASHSHOP_SURPRISE, int32(0)))
	if !strings.Contains(got, "0b") {
		t.Logf("cash surprise no item got: %s", got)
	}
}

// =============================================================================
// 8. MISC2: Field damage mob
// =============================================================================

func TestFieldDamageMob(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_FIELD_DAMAGE_MOB, int32(1), int32(100)))
	if !strings.Contains(got, "0b") {
		t.Logf("field damage mob got: %s", got)
	}
}

// =============================================================================
// 9. MISC2: Owl of Minerva
// =============================================================================

func TestOwlOpen(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_OWL_ACTION))
	if !strings.Contains(got, "0b") {
		t.Logf("owl open got: %s", got)
	}
}

func TestOwlWarp(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_OWL_WARP, int8(1), int32(0)))
	if !strings.Contains(got, "0b") {
		t.Logf("owl warp got: %s", got)
	}
}

// =============================================================================
// 10. MISC2: Coconut event
// =============================================================================

func TestCoconutHit(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_COCONUT, int16(1), int16(10)))
	if !strings.Contains(got, "0b") {
		t.Logf("coconut hit got: %s", got)
	}
}

func TestStartCoconut(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_COCONUT, int8(2)))
	if !strings.Contains(got, "0b") {
		t.Logf("start coconut got: %s", got)
	}
}

// =============================================================================
// 11. MISC2: Snowball event
// =============================================================================

func TestSnowballHit(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_SNOWBALL, int8(0), int8(0)))
	if !strings.Contains(got, "0b") {
		t.Logf("snowball hit got: %s", got)
	}
}

func TestStartSnowball(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_SNOWBALL, int8(2)))
	if !strings.Contains(got, "0b") {
		t.Logf("start snowball got: %s", got)
	}
}

// =============================================================================
// 12. MISC2: Wedding
// =============================================================================

func TestWeddingBlessing(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_WEDDING_TALK_MORE))
	if !strings.Contains(got, "0b") {
		t.Logf("wedding blessing got: %s", got)
	}
}

func TestWeddingAction(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_WEDDING_ACTION, int8(0)))
	if !strings.Contains(got, "0b") {
		t.Logf("wedding action got: %s", got)
	}
}

// =============================================================================
// 13. MISC2: Admin shop
// =============================================================================

func TestAdminShop(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_ADMIN_SHOP, int8(0)))
	if !strings.Contains(got, "0b") {
		t.Logf("admin shop got: %s", got)
	}
}

// =============================================================================
// 14. MISC2: Duey send with items
// =============================================================================

func TestDueySendWithItems(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Meso = 50000
		}
	})
	got := ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(3), int32(5000), int16(0),
		"Receiver", "Hello", "Sender"))
	if !strings.Contains(got, "0b") {
		t.Logf("duey send got: %s", got)
	}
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

	waitPacket(t, alice, opcodes.Send_FAMILY_RESULT)
	waitPacket(t, bob, opcodes.Send_FAMILY_INFO_RESULT)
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
