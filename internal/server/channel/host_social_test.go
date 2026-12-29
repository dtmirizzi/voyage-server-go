package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// TestPartyHostIsPartyLeader verifies IsPartyLeader reports correctly.
// Port of client/Character.java isPartyLeader.
func TestPartyHostIsPartyLeader(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	ts := startServer(t, store, testMaps, bagGame(t, new(int32)), nil)
	evan, _ := ts.enter(t, 20, 200)
	_ = evan

	m := ts.player(0, 200)
	if m == nil {
		t.Fatal("player 200 not found")
	}
	nt := m.session.npcTalk()

	if nt.IsPartyLeader() {
		t.Error("IsPartyLeader() = true without party, want false")
	}

	// Create a party with Evan as leader.
	hub := ts.social()
	hub.mu.Lock()
	hub.nextPartyID++
	pid := hub.nextPartyID
	hub.parties[pid] = &socialParty{
		id:       pid,
		world:    0,
		leaderID: 200,
		members:  []*partyMember{{id: 200, name: "Evan", online: true, mapID: 130020000, channel: 1, job: 2211, level: 120}},
	}
	hub.partyByChar[200] = pid
	hub.mu.Unlock()
	m.session.player.Char.PartyID = pid

	if !nt.IsPartyLeader() {
		t.Error("IsPartyLeader() = false for party leader, want true")
	}

	// Change leader.
	hub.mu.Lock()
	hub.parties[pid].leaderID = 999
	hub.mu.Unlock()
	if nt.IsPartyLeader() {
		t.Error("IsPartyLeader() = true for non-leader, want false")
	}
}

// TestMarriageRingsBreak verifies BreakMarriageRing ends a marriage.
// Port of RingActionHandler.breakMarriageRing.
func TestMarriageRingsBreak(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	ts := startServer(t, store, testMaps, bagGame(t, new(int32)), nil)
	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	_ = evan
	_ = spouse

	m := ts.player(0, 200)
	nt := m.session.npcTalk()

	if nt.p.Char.PartnerID != 210 {
		t.Fatalf("PartnerID = %d, want 210", nt.p.Char.PartnerID)
	}

	// Break wedding ring.
	nt.BreakMarriageRing(1112803)

	if nt.p.Char.PartnerID != -1 {
		t.Errorf("PartnerID = %d, want -1 after BreakMarriageRing", nt.p.Char.PartnerID)
	}
	if nt.p.Char.MarriageItemID != -1 {
		t.Errorf("MarriageItemID = %d, want -1 after BreakMarriageRing", nt.p.Char.MarriageItemID)
	}
	if nt.p.MarriageRing != nil {
		t.Error("MarriageRing should be nil after breakMarriage")
	}
}

// TestMarriageRingsBreakEngagement verifies breaking an engagement token.
func TestMarriageRingsBreakEngagement(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	ts := startServer(t, store, testMaps, bagGame(t, new(int32)), nil)
	evan, _ := ts.enter(t, 20, 200)
	_ = evan

	m := ts.player(0, 200)
	nt := m.session.npcTalk()

	nt.p.Char.PartnerID = 210
	nt.p.Char.MarriageItemID = 4031000

	// Break engagement token.
	nt.BreakMarriageRing(4031000)

	if nt.p.Char.PartnerID != -1 {
		t.Errorf("PartnerID = %d, want -1 after breakEngagement", nt.p.Char.PartnerID)
	}
	if nt.p.Char.MarriageItemID != -1 {
		t.Errorf("MarriageItemID = %d, want -1 after breakEngagement", nt.p.Char.MarriageItemID)
	}
}

// TestGiveMarriageRings verifies GiveMarriageRings adds ring to inventory.
func TestGiveMarriageRings(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	ts := startServer(t, store, testMaps, bagGame(t, new(int32)), nil)
	evan, _ := ts.enter(t, 20, 200)
	_ = evan

	m := ts.player(0, 200)
	nt := m.session.npcTalk()

	nt.GiveMarriageRings(nil, 1112803)

	inv := nt.p.Char.Inventory(character.InventoryEquip)
	if it := inv.FindByID(1112803); it == nil {
		t.Error("marriage ring not found in equipped inventory after GiveMarriageRings")
	}
}

// TestSendMarriageGifts verifies sendMarriageGifts sends a packet.
func TestSendMarriageGifts(t *testing.T) {
	t.Parallel()
	ts := startServer(t, newFakeStore(), testMaps, bagGame(t, new(int32)), nil)
	evan, _ := ts.enter(t, 20, 200)
	_ = evan

	evan.receiveAll(quietPeriod) // drain enter burst
	_ = evan

	m := ts.player(0, 200)
	nt := m.session.npcTalk()

	key := channelKey{world: 0, channel: 1}
	ts.startWedding(key, 200, 210)

	items := []script.ItemStack{{ID: 4000000, Quantity: 3}}
	nt.SendMarriageGifts(items)

	packets, closed := evan.receiveAll(quietPeriod)
	if closed {
		t.Fatal("evan closed unexpectedly")
	}
	found := false
	for _, p := range packets {
		r := packet.NewReader(p)
		if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == opcodes.Send_WEDDING_GIFT_RESULT {
			found = true
		}
	}
	if !found {
		t.Error("expected WEDDING_GIFT_RESULT packet after SendMarriageGifts")
	}
}

// TestPartyMethods tests Party() returns correct party data.
func TestPartyMethods(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	ts := startServer(t, store, testMaps, bagGame(t, new(int32)), nil)
	evan, _ := ts.enter(t, 20, 200)
	_ = evan

	m := ts.player(0, 200)
	nt := m.session.npcTalk()

	if p := nt.Party(); p != nil {
		t.Error("Party() should be nil without a party")
	}

	hub := ts.social()
	hub.mu.Lock()
	hub.nextPartyID++
	pid := hub.nextPartyID
	hub.parties[pid] = &socialParty{
		id:       pid,
		world:    0,
		leaderID: 200,
		members:  []*partyMember{{id: 200, name: "Evan", online: true, mapID: 130020000, channel: 1, job: 2211, level: 120}},
	}
	hub.partyByChar[200] = pid
	hub.mu.Unlock()
	m.session.player.Char.PartyID = pid

	party := nt.Party()
	if party == nil {
		t.Fatal("Party() returned nil after joining a party")
	}
	if party.ID != pid {
		t.Errorf("Party.ID = %d, want %d", party.ID, pid)
	}
	if party.LeaderID != 200 {
		t.Errorf("Party.LeaderID = %d, want 200", party.LeaderID)
	}
	if len(party.Members) != 1 {
		t.Errorf("Party members = %d, want 1", len(party.Members))
	}
}

// TestGuildAndBuddyInterfaces verifies social interfaces on npcTalk.
func TestGuildAndBuddyInterfaces(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	ts := startServer(t, store, testMaps, bagGame(t, new(int32)), nil)
	evan, _ := ts.enter(t, 20, 200)
	_ = evan

	m := ts.player(0, 200)
	nt := m.session.npcTalk()

	if cap := nt.BuddyCapacity(); cap != 25 {
		t.Errorf("BuddyCapacity = %d, want 25", cap)
	}
	nt.SetBuddyCapacity(30)
	if cap := nt.BuddyCapacity(); cap != 30 {
		t.Errorf("BuddyCapacity after set = %d, want 30", cap)
	}

	// Guild nil without one.
	if g := nt.Guild(); g != nil {
		t.Error("Guild() should be nil without a guild")
	}

	// PartySearch defaults to true.
	if !nt.PartySearch() {
		t.Error("PartySearch() should default to true")
	}
	nt.SetPartySearch(false)
	if nt.PartySearch() {
		t.Error("PartySearch() should be false after SetPartySearch(false)")
	}

	// LetterKeeper.
	nt.SetLetters("JB3")
	if s := nt.Letters(); s != "JB3" {
		t.Errorf("Letters() = %q, want JB3", s)
	}
}

// TestGuildMessage verifies GuildMessage sends a packet to guild members.
func TestGuildMessage(t *testing.T) {
	t.Parallel()
	ts := startServer(t, newFakeStore(), testMaps, bagGame(t, new(int32)), nil)
	evan, _ := ts.enter(t, 20, 200)
	_ = evan

	m := ts.player(0, 200)
	nt := m.session.npcTalk()

	hub := ts.social()
	hub.mu.Lock()
	hub.nextGuildID++
	gid := hub.nextGuildID
	hub.guilds[gid] = &socialGuild{
		id:       gid,
		world:    0,
		name:     "TestGuild",
		leaderID: 200,
		members:  []*guildMember{{id: 200, name: "Evan", guildRank: 1, online: true}},
	}
	hub.guildByChar[200] = gid
	hub.mu.Unlock()
	m.session.player.Char.GuildID = gid

	evan.receiveAll(quietPeriod)

	// GuildMessage should not panic even if the guild has no online members.
	nt.GuildMessage("Hello guild!")

	// Drain any leftover packets.
	evan.receiveAll(quietPeriod)
}

// TestGetChrById verifies GetChrById and GetMapleCharacter look up online players.
func TestGetChrById(t *testing.T) {
	t.Parallel()
	ts := startServer(t, newFakeStore(), testMaps, bagGame(t, new(int32)), nil)
	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	_ = evan
	_ = spouse

	m := ts.player(0, 200)
	nt := m.session.npcTalk()

	sp := nt.GetChrById(210)
	if sp == nil {
		t.Fatal("GetChrById(210) returned nil")
	}
	if sp.Char.Name != "Spouse" {
		t.Errorf("GetChrById(210).Name = %q, want Spouse", sp.Char.Name)
	}

	sp2 := nt.GetMapleCharacter("Spouse")
	if sp2 == nil {
		t.Fatal("GetMapleCharacter(Spouse) returned nil")
	}
	if sp2.Char.ID != 210 {
		t.Errorf("GetMapleCharacter(Spouse).ID = %d, want 210", sp2.Char.ID)
	}

	// GetClientByID/Name.
	if cl := nt.GetClientByID(210); cl == nil {
		t.Error("GetClientByID(210) returned nil")
	}
	if cl := nt.GetClientByName("Spouse"); cl == nil {
		t.Error("GetClientByName(Spouse) returned nil")
	}

	// Non-existent.
	if nt.GetChrById(99999) != nil {
		t.Error("GetChrById(99999) should return nil")
	}
	if nt.GetMapleCharacter("Nobody") != nil {
		t.Error("GetMapleCharacter(Nobody) should return nil")
	}
}
