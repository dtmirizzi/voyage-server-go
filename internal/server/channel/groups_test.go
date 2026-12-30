package channel

import (
	"context"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

// The packets, spelled out from tools/PacketCreator.java and net/server/guild/GuildPackets.java.

func chatSaid(mode int, name, text string) string {
	return pkt(opcodes.Send_MULTICHAT, le8(mode), mapleString(name), mapleString(text))
}

func hpBarOf(id, hp, most int32) string {
	return pkt(opcodes.Send_UPDATE_PARTYMEMBER_HP, le32(id), le32(hp), le32(most))
}

func guildOnline(guild, id int32, online int) string {
	return pkt(opcodes.Send_GUILD_OPERATION, "3d", le32(guild), le32(id), le8(online))
}

func multi(mode int8, text string) *packet.Writer {
	return req(opcodes.Recv_MULTI_CHAT, mode, int8(0), text)
}

// groups is a server with two channels, where Alice and Bob are in party 7 and guild 11, and
// Carol is in guild 12 of the same alliance, 5. Bob is Alice's junior in a family.
type groups struct {
	*testServer
	second *testServer // channel 2 of the same server
	store  *fakeStore
}

func newGroups(t *testing.T) *groups {
	t.Helper()
	store := newFakeStore()
	for id, c := range map[int32]struct {
		name  string
		guild int32
	}{alice: {"Alice", 11}, bob: {"Bob", 11}, carol: {"Carol", 12}} {
		load := newSocialChar(id, id-500, c.name, 30, 0, 130020000)
		store.players[id] = func() *Player {
			p := load()
			p.Char.GuildID, p.Char.HP, p.Char.MaxHP = c.guild, 40, 50
			return p
		}
	}
	g := &groups{testServer: startServer(t, store, testMaps, fakeData{}, func(srv *Server) {
		srv.cfg.ChannelAddr = func(string, int, int) (net.IP, int, error) { return net.IPv4(127, 0, 0, 1), 7576, nil }
	}), store: store}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ch := world.FromConfig(config.Default())[0].Channel(2)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- g.Serve(ctx, ch, ln) }()
	stop := sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	t.Cleanup(stop)
	g.second = &testServer{g.Server, ch, ln.Addr().String(), stop}

	member := func(id int32, name string, rank int8) *guildMember {
		return &guildMember{id: id, name: name, level: 30, guildRank: rank, allianceRank: 5}
	}
	hub := g.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	hub.parties[7] = &socialParty{id: 7, leaderID: alice, members: []*partyMember{{id: alice, name: "Alice"}, {id: bob, name: "Bob"}}}
	hub.partyByChar[alice], hub.partyByChar[bob] = 7, 7
	hub.guilds[11] = &socialGuild{id: 11, name: "Alpha", allianceID: 5, members: []*guildMember{member(alice, "Alice", 1), member(bob, "Bob", 2)}}
	hub.guilds[12] = &socialGuild{id: 12, name: "Beta", allianceID: 5, members: []*guildMember{member(carol, "Carol", 1)}}
	hub.guildByChar[alice], hub.guildByChar[bob], hub.guildByChar[carol] = 11, 11, 12
	hub.alliances[5] = &socialAlliance{id: 5, name: "Union", notice: "hi", capacity: 2, guilds: []int32{11, 12}}
	senior := &socialFamilyEntry{familyID: 3, charID: alice, name: "Alice", juniors: [familyMaxJuniors]int32{bob}}
	junior := &socialFamilyEntry{familyID: 3, charID: bob, name: "Bob", seniorID: alice}
	hub.families[3] = &socialFamily{id: 3, name: "Fam", leaderID: alice, entries: map[int32]*socialFamilyEntry{alice: senior, bob: junior}}
	hub.familyByChar[alice], hub.familyByChar[bob] = senior, junior
	return g
}

// contain fails unless all of want are among what was received, in that order.
func contain(t *testing.T, who string, got []string, want ...string) {
	t.Helper()
	rest := got
	for _, w := range want {
		i := slices.IndexFunc(rest, func(p string) bool { return strings.HasPrefix(p, w) })
		if i < 0 {
			t.Fatalf("%s: no %s (in order) among %v", who, w, got)
		}
		rest = rest[i+1:]
	}
}

func holdsNone(t *testing.T, who string, got []string, prefix string) {
	t.Helper()
	for _, p := range got {
		if strings.HasPrefix(p, prefix) {
			t.Fatalf("%s: got %s", who, p)
		}
	}
}

func TestGroupsAcrossChannels(t *testing.T) {
	t.Parallel()
	g := newGroups(t)
	a, _ := g.enter(t, alice-500, alice)
	c, _ := g.enter(t, carol-500, carol)
	said(a)
	said(c)

	b, raw := g.second.enter(t, bob-500, bob)
	got := hexes(raw)
	bobGot := append(got, said(b)...)
	silent := pkt(opcodes.Send_PARTY_OPERATION, "07", le32(7))
	contain(t, "Bob", bobGot,
		pkt(opcodes.Send_FAMILY_INFO_RESULT),
		pkt(opcodes.Send_GUILD_OPERATION, "1a01", le32(11)),
		pkt(opcodes.Send_ALLIANCE_OPERATION, "0f", le32(5)),
		pkt(opcodes.Send_ALLIANCE_OPERATION, "1c", le32(5), mapleString("hi")),
		silent, hpBarOf(bob, 40, 50))
	aliceGot := said(a)
	contain(t, "Alice", aliceGot,
		guildOnline(11, bob, 1),
		pkt(opcodes.Send_ALLIANCE_OPERATION, "0e", le32(5), le32(11), le32(bob), "01"),
		pkt(opcodes.Send_FAMILY_NOTIFY_LOGIN_OR_LOGOUT, "01", mapleString("Bob")),
		silent)
	holdsNone(t, "Alice, with Bob on another channel", aliceGot, pkt(opcodes.Send_UPDATE_PARTYMEMBER_HP))
	contain(t, "Carol", said(c), pkt(opcodes.Send_ALLIANCE_OPERATION, "0e", le32(5), le32(11), le32(bob), "01"))
	if id := read(t, g.testServer, alice, func(p *Player) int32 { return p.Char.PartyID }); id != 7 {
		t.Errorf("Alice is in party %d", id)
	}

	// Chat goes to the others of the group, on every channel.
	for _, x := range []struct {
		mode  int8
		carol bool
	}{{1, false}, {2, false}, {3, true}} {
		g.change(t, alice, func(p *Player) { p.chat.lastSpam = testNow.Add(-1e9) })
		a.send(multi(x.mode, "yo"))
		want := chatSaid(int(x.mode), "Alice", "yo")
		if got := said(b); !slices.Equal(got, []string{want}) {
			t.Errorf("mode %d: Bob got %v", x.mode, got)
		}
		if got := said(c); slices.Contains(got, want) != x.carol {
			t.Errorf("mode %d: Carol got %v", x.mode, got)
		}
		if got := said(a); slices.Contains(got, want) {
			t.Errorf("mode %d: Alice heard herself: %v", x.mode, got)
		}
	}

	// Logging off.
	_ = b.conn.Close()
	contain(t, "Alice at Bob's logoff", said(a), silent, guildOnline(11, bob, 0))
	contain(t, "Carol at Bob's logoff", said(c))
}

func TestPartyHPAndLeader(t *testing.T) {
	t.Parallel()
	g := newGroups(t)
	a, _ := g.enter(t, alice-500, alice)
	said(a)
	b, raw := g.enter(t, bob-500, bob)
	contain(t, "Bob", append(hexes(raw), said(b)...), hpBarOf(bob, 40, 50), hpBarOf(alice, 40, 50))
	contain(t, "Alice", said(a), hpBarOf(bob, 40, 50))

	g.change(t, bob, func(p *Player) { p.session.applyDamageHPMP(-15, 0) })
	for who, c := range map[string]*testClient{"Alice": a, "Bob": b} {
		contain(t, who, said(c), hpBarOf(bob, 25, 50))
	}
	g.change(t, bob, func(p *Player) { p.Char.MaxHP = 80 })
	contain(t, "Alice, of the most HP", said(a), hpBarOf(bob, 25, 80))

	// The leader that logs off hands on to the one on its map.
	_ = a.conn.Close()
	contain(t, "Bob", said(b),
		pkt(opcodes.Send_PARTY_OPERATION, "07", le32(7)), pkt(opcodes.Send_PARTY_OPERATION, "1b", le32(bob), "00"))
}

func TestChannelChangeKeepsGroupsOnline(t *testing.T) {
	t.Parallel()
	g := newGroups(t)
	a, _ := g.enter(t, alice-500, alice)
	b, _ := g.enter(t, bob-500, bob)
	said(a)
	b.send(req(opcodes.Recv_CHANGE_CHANNEL, int8(1), 0))
	waitFor(t, func() bool { return g.playerCount() == 1 })
	got := said(a)
	holdsNone(t, "Alice", got, pkt(opcodes.Send_GUILD_OPERATION))
	holdsNone(t, "Alice", got, pkt(opcodes.Send_PARTY_OPERATION))
}

func TestPartyMovesDoors(t *testing.T) {
	t.Parallel()
	g := newDoorGame(t)
	g.stand(t, 200)
	g.open("")
	g.settle()
	first, second := g.townPortal(t, 0), g.townPortal(t, 1)
	linked := func() packet.Point {
		g.mu.Lock()
		defer g.mu.Unlock()
		return g.doorOf(0, 200).linkAt
	}

	// Spouse makes a party and Evan, who has a door, comes into it second.
	g.spouse.send(req(opcodes.Recv_PARTY_OPERATION, int8(1)))
	said(g.spouse)
	g.spouse.send(req(opcodes.Recv_PARTY_OPERATION, int8(4), g.member(t, 200).name))
	said(g.evan)
	id := read(t, g.testServer, 210, func(p *Player) int32 { return p.Char.PartyID })
	g.evan.send(req(opcodes.Recv_PARTY_OPERATION, int8(3), id))
	listed := le32(doorTown) + le32(doorField) + le32(first.X) + le32(first.Y)
	got := said(g.spouse)
	contain(t, "Spouse", got, pkt(opcodes.Send_PARTY_OPERATION, "0f"), pkt(opcodes.Send_PARTY_OPERATION, "07"))
	if !slices.ContainsFunc(got, func(p string) bool { return strings.Contains(p, listed) }) {
		t.Errorf("the party window has no door: %v", got)
	}
	if at := linked(); at != second {
		t.Errorf("the door leads to %v, want the second portal %v", at, second)
	}

	// From town, the door's owner and its party see it.
	g.spouse.send(useDoor(200))
	waitFor(t, func() bool { return g.mapOf(t, 210) == doorTown })
	said(g.spouse)

	// Evan leaves: his door goes back to the first portal, and is gone for Spouse.
	g.evan.send(req(opcodes.Recv_PARTY_OPERATION, int8(2)))
	contain(t, "Spouse in town", said(g.spouse),
		pkt(opcodes.Send_PARTY_OPERATION, "0c"), partyPortal(1, noMap, noMap, 0, 0),
		pkt(opcodes.Send_SPAWN_PORTAL, le32(noMap), le32(noMap)))
	if at := linked(); at != first {
		t.Errorf("the door leads to %v, want the first portal %v", at, first)
	}

	// Disbanding shows each only its own door.
	said(g.evan)
	g.spouse.send(req(opcodes.Recv_PARTY_OPERATION, int8(4), g.member(t, 200).name))
	said(g.evan)
	id = read(t, g.testServer, 210, func(p *Player) int32 { return p.Char.PartyID })
	g.evan.send(req(opcodes.Recv_PARTY_OPERATION, int8(3), id))
	contain(t, "Spouse sees the door again", said(g.spouse), doorPortal(doorTown, doorField, 0, 0)[:20])
	g.spouse.send(req(opcodes.Recv_PARTY_OPERATION, int8(2)))
	contain(t, "Spouse after the disband", said(g.spouse), pkt(opcodes.Send_SPAWN_PORTAL, le32(noMap), le32(noMap)))
	g.spouse.receiveAll(quietPeriod)
}

func TestPartyExpelAndDoorRemoval(t *testing.T) {
	t.Parallel()
	g := newDoorGame(t)
	g.spouse.send(req(opcodes.Recv_PARTY_OPERATION, int8(1)))
	said(g.spouse)
	g.spouse.send(req(opcodes.Recv_PARTY_OPERATION, int8(4), g.member(t, 200).name))
	said(g.evan)
	id := read(t, g.testServer, 210, func(p *Player) int32 { return p.Char.PartyID })
	g.evan.send(req(opcodes.Recv_PARTY_OPERATION, int8(3), id))
	g.settle()
	g.stand(t, 200)
	g.open("")
	contain(t, "Spouse", said(g.spouse), pkt(opcodes.Send_PARTY_OPERATION, "07"), pkt(opcodes.Send_PARTY_OPERATION, "25"))

	g.later.ring(doorOpens)
	g.change(t, 200, func(p *Player) { p.session.srv.closeDoor(p) })
	g.later.ring(doorOpens)
	got := said(g.spouse)
	contain(t, "Spouse, door closed", got, pkt(opcodes.Send_PARTY_OPERATION, "25"), pkt(opcodes.Send_PARTY_OPERATION, "07"))

	g.open("")
	g.settle()
	g.spouse.send(req(opcodes.Recv_PARTY_OPERATION, int8(5), int32(200)))
	contain(t, "Spouse, expel", said(g.spouse), pkt(opcodes.Send_PARTY_OPERATION, "0c"))
	hub := g.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if n := len(hub.parties[id].doors); n != 0 {
		t.Errorf("%d doors are still listed", n)
	}
}
