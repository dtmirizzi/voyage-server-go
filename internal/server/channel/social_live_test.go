package channel

import (
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const alice, bob, carol = 601, 602, 603

func wire(w *packet.Writer) string { return hex.EncodeToString(w.Bytes()) }

// sends has a client send a packet and returns what comes back to it.
func sends(c *testClient, w *packet.Writer) []string {
	c.send(w)
	return said(c)
}

// threeGuilds gives Alice, Bob and Carol a guild each, numbered 11, 12 and 13. The alliance,
// numbered 5, holds the first n of them; Alice leads it.
func threeGuilds(t *testing.T, n int) *socialServer {
	t.Helper()
	s := newSocialServer(t)
	hub := s.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	a := &socialAlliance{id: 5, name: "Union", capacity: 3}
	for i, id := range []int32{alice, bob, carol} {
		name := []string{"Alpha", "Beta", "Gamma"}[i]
		g := &socialGuild{
			id: int32(11 + i), name: name, leaderID: id, capacity: 10, rankTitles: defaultGuildRanks,
			members: []*guildMember{{id: id, name: []string{"Alice", "Bob", "Carol"}[i], guildRank: 1, allianceRank: 5, online: true}},
		}
		if i < n {
			g.allianceID = a.id
			g.members[0].allianceRank = int8(min(i+1, 2))
			a.guilds = append(a.guilds, g.id)
		}
		hub.guilds[g.id] = g
		hub.guildByChar[id] = g.id
		hub.guildByName[strings.ToLower(name)] = g.id
	}
	if n > 0 {
		hub.alliances[a.id] = a
	}
	return s
}

func allianceOp(op int8, parts ...any) *packet.Writer {
	return req(opcodes.Recv_ALLIANCE_OPERATION, append([]any{op}, parts...)...)
}

// allianceState reads the alliance 5: its guilds, and each character's rank in it.
func allianceState(s *socialServer) (guilds []int32, ranks [3]int8, a socialAlliance) {
	hub := s.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if al := hub.alliances[5]; al != nil {
		a = *al.clone()
	}
	for i, id := range []int32{alice, bob, carol} {
		if g := hub.guilds[hub.guildByChar[id]]; g != nil {
			if m := g.memberByID(id); m != nil {
				ranks[i] = m.allianceRank
			}
		}
	}
	return a.guilds, ranks, a
}

func TestAllianceRanksNoticeAndExpulsion(t *testing.T) {
	t.Parallel()
	s := threeGuilds(t, 3)
	// lowering and raising stays between 3 and 5
	sends(s.alice, allianceOp(9, int32(carol), int8(1)))
	if _, ranks, _ := allianceState(s); ranks != [3]int8{1, 2, 2} {
		t.Errorf("a junior master cannot be raised: %v", ranks)
	}
	hub := s.social()
	hub.mu.Lock()
	hub.guilds[13].members[0].allianceRank = 4
	hub.mu.Unlock()
	sends(s.alice, allianceOp(9, int32(carol), int8(1)))
	if _, ranks, _ := allianceState(s); ranks[2] != 3 {
		t.Errorf("raised to %d", ranks[2])
	}
	sends(s.alice, allianceOp(9, int32(carol), int8(0)))
	if _, ranks, _ := allianceState(s); ranks[2] != 4 {
		t.Errorf("lowered to %d", ranks[2])
	}
	if got := sends(s.alice, allianceOp(9, int32(1), int8(1))); len(got) != 0 {
		t.Error("ranking a stranger", got)
	}

	sends(s.alice, allianceOp(10, "raid tonight"))
	if _, _, a := allianceState(s); a.notice != "raid tonight" {
		t.Errorf("notice %q", a.notice)
	}
	if got := said(s.bob); !slices.Contains(got, pinkText("* Alliance Notice : raid tonight")) {
		t.Errorf("bob was not told: %v", got)
	}
	// the info is for members: the alliance itself, then its notice
	got := sends(s.bob, allianceOp(1))
	if len(got) != 2 || got[1] != wire(allianceNoticePacket(5, "raid tonight")) {
		t.Errorf("info %v", got)
	}

	// expelling: not one's own guild, not another alliance's number
	sends(s.alice, allianceOp(6, int32(11), int32(5)))
	sends(s.alice, allianceOp(6, int32(12), int32(6)))
	sends(s.alice, allianceOp(6, int32(99), int32(5)))
	if guilds, _, _ := allianceState(s); len(guilds) != 3 {
		t.Fatal("expelled", guilds)
	}
	said(s.carol)
	sends(s.alice, allianceOp(6, int32(13), int32(5)))
	if guilds, ranks, _ := allianceState(s); !slices.Equal(guilds, []int32{11, 12}) || ranks[2] != 5 {
		t.Errorf("after expelling: %v %v", guilds, ranks)
	}
	// Alliance.java dropMessage, to who is left
	if got := said(s.bob); !slices.Contains(got, pinkText("[Gamma] guild has been expelled from the union.")) {
		t.Errorf("bob was not told of the expelling: %v", got)
	}
	if got := said(s.carol); !slices.Contains(got, wire(disbandAlliancePacket(5))) {
		t.Errorf("carol still sees the alliance: %v", got)
	}

	// leadership passes only to a junior master
	sends(s.alice, allianceOp(7, int32(carol)))
	sends(s.alice, allianceOp(7, int32(bob)))
	if _, ranks, _ := allianceState(s); ranks != [3]int8{2, 1, 5} {
		t.Errorf("after passing the lead: %v", ranks)
	}
	if got := said(s.bob); !slices.Contains(got, pinkText("'Bob' has been appointed as the new head of this Alliance.")) {
		t.Errorf("the new head: %v", got)
	}
}

func TestAllianceLeaving(t *testing.T) {
	t.Parallel()
	s := threeGuilds(t, 3)
	sends(s.carol, allianceOp(2))
	if guilds, ranks, _ := allianceState(s); !slices.Equal(guilds, []int32{11, 12}) || ranks != [3]int8{1, 2, 5} {
		t.Errorf("after carol left: %v %v", guilds, ranks)
	}
	// an alliance of one guild is no alliance
	said(s.alice)
	sends(s.bob, allianceOp(2))
	if guilds, ranks, a := allianceState(s); len(guilds) != 0 || a.id != 0 || ranks != [3]int8{5, 5, 5} {
		t.Errorf("after bob left: %v %v %+v", guilds, ranks, a)
	}
	if got := said(s.alice); !slices.Contains(got, wire(disbandAlliancePacket(5))) {
		t.Errorf("alice was not told that it is over: %v", got)
	}
}

func TestAllianceInviting(t *testing.T) {
	t.Parallel()
	s := threeGuilds(t, 1)
	full := wire(chat.ServerNotice(chat.NoticePinkText, "Your alliance cannot comport any more guilds at the moment."))
	// Alliance.java sendInvitation
	lead := func(id int32) {
		hub := s.social()
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hub.guilds[12].leaderID = id
	}
	lead(999)
	away := []string{pinkText("The master of the guild that you offered an invitation is currently not online.")}
	if got := sends(s.alice, allianceOp(3, "Beta")); !slices.Equal(got, away) {
		t.Errorf("a master who is away: %v", got)
	}
	lead(bob)
	want := []string{pinkText("The entered guild does not exist.")}
	if got := sends(s.alice, allianceOp(3, "Nothing")); !slices.Equal(got, want) {
		t.Errorf("a wrong name: %v", got)
	}
	want = []string{pinkText("The entered guild is already registered on a guild alliance.")}
	if got := sends(s.alice, allianceOp(3, "Alpha")); !slices.Equal(got, want) {
		t.Errorf("a guild that is in one: %v", got)
	}
	if got := said(s.bob); len(got) != 0 {
		t.Error("invited by a wrong name", got)
	}
	sends(s.alice, allianceOp(3, "beta"))
	if got := said(s.bob); !slices.Equal(got, []string{wire(allianceInvitePacket(5, "Alice"))}) {
		t.Fatalf("invitation: %v", got)
	}
	want = []string{pinkText("The master of the guild that you offered an invitation is currently managing another invite.")}
	if got := sends(s.alice, allianceOp(3, "Beta")); !slices.Equal(got, want) {
		t.Errorf("invited twice: %v", got)
	}
	// refusing tells the inviter, once
	deny := req(opcodes.Recv_DENY_ALLIANCE_REQUEST, int8(0), "Alice", "Beta")
	sends(s.bob, deny)
	declined := pinkText("[Beta] guild has denied your guild alliance invitation.")
	if got := said(s.alice); !slices.Equal(got, []string{declined}) {
		t.Errorf("declined: %v", got)
	}
	sends(s.bob, deny)
	sends(s.bob, req(opcodes.Recv_DENY_ALLIANCE_REQUEST, int8(0), "Nobody", "Beta"))
	s.alice.expectSilence()
	sends(s.bob, allianceOp(4, int32(5)))
	if guilds, _, _ := allianceState(s); len(guilds) != 1 {
		t.Fatal("joined without an invitation", guilds)
	}

	sends(s.alice, allianceOp(3, "Beta"))
	said(s.bob)
	sends(s.bob, allianceOp(4, int32(6))) // another alliance
	sends(s.bob, allianceOp(4, int32(5)))
	if guilds, ranks, _ := allianceState(s); !slices.Equal(guilds, []int32{11, 12}) || ranks[1] != 2 {
		t.Errorf("after joining: %v %v", guilds, ranks)
	}
	if got := sends(s.bob, allianceOp(4, int32(5))); !slices.Contains(got, pinkText("Your guild is already registered on a guild alliance.")) {
		t.Errorf("joining twice: %v", got)
	}

	// a full alliance neither invites nor takes
	sends(s.alice, allianceOp(3, "Gamma"))
	said(s.carol)
	hub := s.social()
	hub.mu.Lock()
	hub.alliances[5].capacity = 2
	hub.mu.Unlock()
	said(s.alice)
	if got := sends(s.alice, allianceOp(3, "Gamma")); !slices.Equal(got, []string{full}) {
		t.Errorf("inviting into a full alliance: %v", got)
	}
	if got := sends(s.carol, allianceOp(4, int32(5))); !slices.Equal(got, []string{full}) {
		t.Errorf("joining a full alliance: %v", got)
	}
	// a member of low rank does nothing
	hub.mu.Lock()
	hub.guilds[12].members[0].allianceRank = 4
	hub.mu.Unlock()
	if got := sends(s.bob, allianceOp(10, "mine now")); !slices.Equal(got, []string{enabled}) {
		t.Errorf("low rank: %v", got)
	}
}

func guildOp(op int8, parts ...any) *packet.Writer {
	return req(opcodes.Recv_GUILD_OPERATION, append([]any{op}, parts...)...)
}

func guildOf(s *socialServer, id int32) (gid int32, rank int8, members int) {
	hub := s.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	gid = hub.guildByChar[id]
	if g := hub.guilds[gid]; g != nil {
		members = len(g.members)
		if m := g.memberByID(id); m != nil {
			rank = m.guildRank
		}
	}
	return gid, rank, members
}

func TestGuildMembership(t *testing.T) {
	t.Parallel()
	s := threeGuilds(t, 0)
	hub := s.social()
	hub.mu.Lock()
	// only Alice's guild; the others are free
	for _, id := range []int32{bob, carol} {
		delete(hub.guilds, hub.guildByChar[id])
		delete(hub.guildByChar, id)
	}
	hub.mu.Unlock()
	s.change(t, alice, func(p *Player) { p.Char.GuildID, p.Char.GuildRank = 11, 1 })

	expect := func(what string, got []string, want *packet.Writer) {
		t.Helper()
		if !slices.Contains(got, wire(want)) {
			t.Errorf("%s: %v", what, got)
		}
	}
	expect("unknown", sends(s.alice, guildOp(5, "Nobody")), genericGuildMessage(42))
	sends(s.alice, guildOp(5, "Bob"))
	expect("invitation", said(s.bob), guildInvitePacket(11, "Alice"))
	expect("busy", sends(s.alice, guildOp(5, "Bob")), responseGuildMessage(54, "Bob"))
	sends(s.bob, guildOp(6, int32(12), int32(bob)))   // not the guild that asked
	sends(s.bob, guildOp(6, int32(11), int32(carol))) // not for oneself
	if gid, _, _ := guildOf(s, bob); gid != 0 {
		t.Fatal("joined", gid)
	}
	sends(s.bob, guildOp(6, int32(11), int32(bob)))
	if gid, rank, n := guildOf(s, bob); gid != 11 || rank != 5 || n != 2 {
		t.Fatalf("bob: guild %d rank %d of %d", gid, rank, n)
	}
	said(s.alice)
	expect("taken", sends(s.alice, guildOp(5, "Bob")), genericGuildMessage(40))
	if got := sends(s.bob, guildOp(5, "Carol")); len(got) != 0 {
		t.Error("a plain member invites", got)
	}

	// ranks: only the master makes junior masters, and nobody makes a second master
	sends(s.alice, guildOp(14, int32(bob), int8(1)))
	sends(s.alice, guildOp(14, int32(bob), int8(2)))
	if _, rank, _ := guildOf(s, bob); rank != 2 {
		t.Fatalf("bob's rank %d", rank)
	}
	if got := read(t, s.testServer, bob, func(p *Player) int32 { return p.Char.GuildRank }); got != 2 {
		t.Error("bob does not know his rank", got)
	}
	sends(s.bob, guildOp(14, int32(alice), int8(2)))
	if _, rank, _ := guildOf(s, alice); rank != 1 {
		t.Error("the master was lowered", rank)
	}
	sends(s.alice, guildOp(13, "a", "b", "c", "d", "e"))
	sends(s.bob, guildOp(13, "f", "g", "h", "i", "j"))
	hub.mu.Lock()
	titles := hub.guilds[11].rankTitles
	hub.mu.Unlock()
	if titles != [5]string{"a", "b", "c", "d", "e"} {
		t.Error("titles", titles)
	}

	hub.mu.Lock()
	hub.guilds[11].capacity = 2
	hub.mu.Unlock()
	said(s.alice)
	expect("full", sends(s.alice, guildOp(5, "Carol")), genericGuildMessage(41))

	// expulsion: not oneself
	sends(s.alice, guildOp(8, int32(alice), "Alice"))
	if _, _, n := guildOf(s, alice); n != 2 {
		t.Fatal("alice expelled herself")
	}
	said(s.bob)
	sends(s.alice, guildOp(8, int32(bob), "Bob"))
	if gid, _, _ := guildOf(s, bob); gid != 0 {
		t.Error("bob stays", gid)
	}
	expect("expelled", said(s.bob), showGuildInfoPacket(nil))
	if got := read(t, s.testServer, bob, func(p *Player) int32 { return p.Char.GuildID }); got != 0 {
		t.Error("bob thinks he is in guild", got)
	}

	// an invitation to a guild that has filled up since
	sends(s.alice, guildOp(5, "Carol"))
	said(s.carol)
	hub.mu.Lock()
	hub.guilds[11].capacity = 1
	hub.mu.Unlock()
	expect("full since", sends(s.carol, guildOp(6, int32(11), int32(carol))),
		chat.ServerNotice(chat.NoticePopup, "The guild you are trying to join is already full."))
}

func TestGuildLeaving(t *testing.T) {
	t.Parallel()
	s := threeGuilds(t, 0)
	hub := s.social()
	hub.mu.Lock()
	g := hub.guilds[11]
	g.members = append(g.members, &guildMember{id: bob, name: "Bob", guildRank: 5},
		&guildMember{id: carol, name: "Carol", guildRank: 5})
	hub.guildByChar[bob], hub.guildByChar[carol] = 11, 11
	hub.mu.Unlock()
	for _, id := range []int32{alice, bob, carol} {
		s.change(t, id, func(p *Player) { p.Char.GuildID, p.Char.GuildRank = 11, 5 })
	}
	sends(s.bob, guildOp(7, int32(bob), "Someone"))
	if _, _, n := guildOf(s, bob); n != 3 {
		t.Fatal("left under another name")
	}
	sends(s.bob, guildOp(7, int32(bob), "Bob"))
	if gid, _, _ := guildOf(s, bob); gid != 0 {
		t.Fatal("bob stays")
	}
	if _, _, n := guildOf(s, alice); n != 2 {
		t.Error("members left", n)
	}
	// the master's leaving ends the guild
	said(s.carol)
	sends(s.alice, guildOp(7, int32(alice), "Alice"))
	if gid, _, _ := guildOf(s, carol); gid != 0 {
		t.Error("carol stays in", gid)
	}
	if got := said(s.carol); !slices.Contains(got, wire(guildDisbandPacket(11))) {
		t.Errorf("carol was not told: %v", got)
	}
	if got := read(t, s.testServer, carol, func(p *Player) int32 { return p.Char.GuildID }); got != 0 {
		t.Error("carol thinks she is in guild", got)
	}
}

func buddyOp(mode int8, parts ...any) *packet.Writer {
	return req(opcodes.Recv_BUDDYLIST_MODIFY, append([]any{mode}, parts...)...)
}

type buddied struct {
	Name, Group string
	Channel     int
}

func buddiesOf(t *testing.T, s *socialServer, id int32) []buddied {
	t.Helper()
	return read(t, s.testServer, id, func(p *Player) (all []buddied) {
		for _, b := range p.Buddies {
			all = append(all, buddied{b.Name, b.Group, b.Channel})
		}
		return all
	})
}

func TestBuddies(t *testing.T) {
	t.Parallel()
	s := newSocialServer(t)
	popup := func(text string) string { return popupText(text) }
	// a name too short or a group too long is ignored
	sends(s.alice, buddyOp(1, "Bo", "Friends"))
	sends(s.alice, buddyOp(1, "Bob!", strings.Repeat("g", 17)))
	sends(s.alice, buddyOp(1, "Alice", "Me"))
	if got := buddiesOf(t, s, alice); len(got) != 0 {
		t.Fatal("added", got)
	}
	if got := sends(s.alice, buddyOp(1, "Nobody", "Friends")); !slices.Equal(got, []string{popup(`A character called "Nobody" does not exist`)}) {
		t.Errorf("unknown: %v", got)
	}

	sends(s.alice, buddyOp(1, "Carol", "Friends"))
	if got := buddiesOf(t, s, alice); !slices.Equal(got, []buddied{{"Carol", "Friends", -1}}) {
		t.Fatalf("alice's buddies %v", got)
	}
	// with none waiting it is shown at once and not queued (BuddyList.java addBuddyRequest)
	requests := read(t, s.testServer, carol, func(p *Player) []BuddyRequest { return slices.Clone(p.BuddyRequests) })
	if len(requests) != 0 || len(said(s.carol)) != 1 {
		t.Fatalf("carol's requests %v", requests)
	}
	sends(s.carol, buddyOp(2, int32(alice)))
	if got := buddiesOf(t, s, carol); len(got) != 1 || got[0].Name != "Alice" || got[0].Channel < 0 {
		t.Errorf("carol's buddies %v", got)
	}
	if got := buddiesOf(t, s, alice); got[0].Channel < 0 {
		t.Errorf("alice does not see carol online: %v", got)
	}

	// the same name again only changes the group
	sends(s.alice, buddyOp(1, "carol", "Best"))
	if got := buddiesOf(t, s, alice); len(got) != 1 || got[0].Group != "Best" {
		t.Errorf("regrouped %v", got)
	}
	if got := sends(s.alice, buddyOp(0)); len(got) != 1 {
		t.Error("refresh", got)
	}

	s.change(t, alice, func(p *Player) { p.Char.BuddyCapacity = 1 })
	if got := sends(s.alice, buddyOp(1, "Alice", "x")); !slices.Equal(got, []string{popup("Your buddylist is already full")}) {
		t.Errorf("full: %v", got)
	}

	// deleting shows the other that one is gone
	said(s.carol)
	sends(s.alice, buddyOp(3, int32(carol)))
	if got := buddiesOf(t, s, alice); len(got) != 0 {
		t.Error("still a buddy", got)
	}
	if got := buddiesOf(t, s, carol); got[0].Channel != -1 {
		t.Errorf("carol still sees alice: %v", got)
	}
}

// BuddylistModifyHandler.java: who has only asked is on the list without showing, takes
// a place, and cannot be added again under the same group.
func TestBuddyWhoOnlyAsked(t *testing.T) {
	t.Parallel()
	s := newSocialServer(t)
	sends(s.alice, buddyOp(1, "Carol", "a"))
	said(s.carol)
	want := []string{popupText(`You already have "Alice" on your Buddylist`)}
	if got := sends(s.carol, buddyOp(1, "alice", "Default Group")); !slices.Equal(got, want) {
		t.Errorf("same group: %v", got)
	}
	s.change(t, carol, func(p *Player) { p.Char.BuddyCapacity = 1 })
	want = []string{popupText("Your buddylist is already full")}
	if got := sends(s.carol, buddyOp(1, "Nobody", "b")); !slices.Equal(got, want) {
		t.Errorf("my list: %v", got)
	}
	said(s.bob)
	want = []string{popupText(`"Carol"'s Buddylist is full`)}
	if got := sends(s.bob, buddyOp(1, "Carol", "b")); !slices.Equal(got, want) {
		t.Errorf("their list: %v", got)
	}
}

// Requests that wait are shown one after another, and adding one who has added the player
// makes both see each other at once.
func TestBuddyRequestsInTurn(t *testing.T) {
	t.Parallel()
	s := newSocialServer(t)
	s.change(t, carol, func(p *Player) { p.BuddyRequests = []BuddyRequest{{ID: 1, Name: "Waiting"}} })
	sends(s.alice, buddyOp(1, "Carol", "a"))
	sends(s.bob, buddyOp(1, "Carol", "b"))
	said(s.carol)
	// the one that waited first is shown first
	if got := sends(s.carol, buddyOp(2, int32(alice))); len(got) != 2 {
		t.Errorf("the next request is not shown: %v", got)
	}
	sends(s.carol, buddyOp(2, int32(bob)))
	if list := buddiesOf(t, s, carol); len(list) != 2 || list[1].Name != "Bob" || list[1].Channel < 0 {
		t.Errorf("carol's buddies %v", list)
	}
	if list := buddiesOf(t, s, bob); list[0].Channel < 0 {
		t.Errorf("bob does not see carol: %v", list)
	}
	// Carol adds Alice, who has added her already.
	sends(s.carol, buddyOp(3, int32(alice)))
	said(s.alice)
	sends(s.carol, buddyOp(1, "Alice", "again"))
	if list := buddiesOf(t, s, carol); list[len(list)-1].Name != "Alice" || list[len(list)-1].Channel < 0 {
		t.Errorf("mutual buddy %v", list)
	}
	if list := buddiesOf(t, s, alice); list[0].Channel < 0 {
		t.Errorf("alice does not see carol: %v", list)
	}
}
