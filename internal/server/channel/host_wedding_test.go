package channel

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The fake store keeps the vote points of accounts.
func (s *fakeStore) VotePoints(_ context.Context, account int32) (int32, error) {
	a := auditOf(s)
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.votes[account], nil
}

func (s *fakeStore) SetVotePoints(_ context.Context, account, points int32) error {
	a := auditOf(s)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.votes = map[int32]int32{account: points}
	return nil
}

// host does something on a player's session with what scripts get of the player.
func host[T any](t *testing.T, ts *testServer, id int32, do func(*npcTalk) T) T {
	t.Helper()
	return onSession(t, ts, id, func(s *session) T { return do(s.npcTalk()) })
}

func said200(t *testing.T, c *testClient, text string) {
	t.Helper()
	if got := seen(c); !strings.Contains(got, text) {
		t.Errorf("want %q in %q", text, got)
	}
}

func TestPlayerHostsForScripts(t *testing.T) {
	t.Parallel()
	d := newDuo(t, miscGame(t, "testdata", engageItems), newMobMap(1), func(p *Player) {
		p.Char.Level, p.Char.Exp, p.Char.PartnerID = 30, 10, 0
		for _, kind := range []character.InventoryType{character.InventoryEtc, character.InventoryUse} {
			inv := p.Char.Inventory(kind)
			for _, it := range inv.Items() {
				inv.RemoveSlot(it.Position)
			}
		}
		p.Char.Inventory(character.InventoryEtc).AddItemFromDB(character.NewItem(4000000, 1, 3))
	})
	auditOf(d.store).votes = map[int32]int32{}
	level := func(p *Player) int32 { return int32(p.Char.Level) }
	host(t, d.testServer, 200, func(n *npcTalk) bool {
		n.LevelUp(true)
		n.SetName("Renamed")
		n.SetChalkboard("for sale")
		n.ClearPartyQuest()
		n.SetMarriageItemID(1112803)
		return true
	})
	got := read(t, d.testServer, 200, func(p *Player) []any {
		return []any{level(p), p.Char.Name, p.chat.chalkboard, p.Char.MarriageItemID}
	})
	if want := []any{int32(31), "Renamed", "for sale", int32(1112803)}; !slices.Equal(got, want) {
		t.Errorf("changed: %v", got)
	}

	if host(t, d.testServer, 200, func(n *npcTalk) bool { return n.IsMarried() }) {
		t.Error("married without a ring")
	}
	if _, _, ok := marriageRingOf(t, d.testServer, 200); ok {
		t.Error("a ring without a partner")
	}
	d.change(t, 200, func(p *Player) {
		p.Char.PartnerID = 210
		p.MarriageRing = &Ring{ItemID: 1112803, PartnerID: 210, Worn: true}
	})
	if id, worn, ok := marriageRingOf(t, d.testServer, 200); !ok || !worn || id != 1112803 {
		t.Errorf("ring %d %t %t", id, worn, ok)
	}

	// the other one, from here
	partner := onSession(t, d.testServer, 200, func(s *session) *script.Client { return s.npcTalk().WorldPlayer(210) })
	if partner == nil || host(t, d.testServer, 200, func(n *npcTalk) bool { return n.ChannelPlayer(999) != nil || n.WorldPlayer(999) != nil }) {
		t.Fatal("players")
	}
	host(t, d.testServer, 200, func(*npcTalk) bool {
		wed := partner.Player.(script.Newlywed)
		wed.SetMarriageItemID(1112806)
		_, _, ok := wed.MarriageRing()
		return !wed.IsMarried() && !ok && partner.Player.(script.InventoryHost).NextFreeSlot(character.InventoryEtc) == 2
	})
	if id := read(t, d.testServer, 210, func(p *Player) int32 { return p.Char.MarriageItemID }); id != 1112806 {
		t.Errorf("the partner's marriage item %d", id)
	}

	slots := host(t, d.testServer, 200, func(n *npcTalk) []int16 {
		it := n.ItemInSlot(character.InventoryEtc, 1)
		n.ForceUpdateItem(it)
		return []int16{n.NextFreeSlot(character.InventoryEtc), it.Quantity, n.NextFreeSlot(99)}
	})
	if !slices.Equal(slots, []int16{2, 3, -1}) || host(t, d.testServer, 200, func(n *npcTalk) bool { return n.ItemInSlot(99, 1) != nil }) {
		t.Errorf("slots %v", slots)
	}

	// vote points are spent only once they have been read
	auditOf(d.store).mu.Lock()
	account := read(t, d.testServer, 200, func(p *Player) int32 { return p.Char.AccountID })
	auditOf(d.store).votes[account] = 5
	auditOf(d.store).mu.Unlock()
	left := host(t, d.testServer, 200, func(n *npcTalk) []int32 {
		n.UseVotePoints(1)
		first := n.VotePoints()
		n.UseVotePoints(6)
		n.UseVotePoints(2)
		return []int32{first, n.VotePoints()}
	})
	if !slices.Equal(left, []int32{5, 3}) {
		t.Errorf("vote points %v", left)
	}
}

func marriageRingOf(t *testing.T, ts *testServer, id int32) (item int32, worn, ok bool) {
	t.Helper()
	type ring struct {
		item     int32
		worn, ok bool
	}
	r := host(t, ts, id, func(n *npcTalk) (r ring) {
		r.item, r.worn, r.ok = n.MarriageRing()
		return r
	})
	return r.item, r.worn, r.ok
}

// talkOf does something with what scripts get of a player of any server.
func talkOf[T any](t *testing.T, srv *Server, id int32, do func(*npcTalk) T) T {
	t.Helper()
	srv.mu.Lock()
	m := srv.player(0, id)
	srv.mu.Unlock()
	if m == nil {
		t.Fatalf("character %d is not there", id)
	}
	got, err := ask(t.Context(), m.session, func(*Player) T { return do(m.session.npcTalk()) })
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TestScriptsRunAGuild has the guild NPCs' calls: the rank in an alliance, more room, and
// the end of a guild.
func TestScriptsRunAGuild(t *testing.T) {
	t.Parallel()
	h := newChatHarness(t)
	game := miscGame(t, "testdata", engageItems)
	game.scripts.Settings.GuildExpandBase = 500000
	h.srv.data = game
	clients := map[int32]*joinedClient{}
	for i, name := range []string{"Alice", "Bob", "Carol"} {
		id := int32(521 + i)
		h.store.players[id] = newSocialChar(id, 71+int32(i), name, 30, 20_000_000, 130020000)
		clients[id] = h.join(71+int32(i), id)
	}
	alice, bob, carol := clients[521], clients[522], clients[523]
	h.drain(alice, bob, carol)
	guilds := map[int32]int32{}
	for id, name := range map[int32]string{521: "Alpha", 522: "Beta", 523: "Gamma"} {
		w := request(opcodes.Recv_GUILD_OPERATION)
		w.WriteByteInt(0x02)
		w.WriteMapleString(name)
		clients[id].client.send(w)
		r := waitPacketMatch(t, clients[id], opcodes.Send_GUILD_OPERATION, func(p *packet.Reader) bool {
			return p.Available() >= 2 && p.ReadUnsignedByte() == 0x1A && p.ReadUnsignedByte() == 1
		})
		_, _ = r.ReadUnsignedByte(), r.ReadUnsignedByte()
		guilds[id] = r.ReadInt()
		h.drain(alice, bob, carol)
	}
	alliance := h.srv.createAlliance("Union", guilds[521], guilds[522], guilds[523])
	h.drain(alice, bob, carol)

	rank := func(id int32) (rank int32, in bool) {
		r := talkOf(t, h.srv, id, func(n *npcTalk) [2]int32 {
			rank, in := n.AllianceRank()
			if !in {
				return [2]int32{}
			}
			return [2]int32{rank, 1}
		})
		return r[0], r[1] == 1
	}
	if r, in := rank(521); !in || r != 1 {
		t.Errorf("the leader's rank %d %t", r, in)
	}

	grow := func() {
		talkOf(t, h.srv, 521, func(n *npcTalk) bool { n.IncreaseGuildCapacity(); return true })
	}
	room := func() (capacity, meso int32) {
		hub := h.srv.social()
		meso = talkOf(t, h.srv, 521, func(n *npcTalk) int32 { return n.p.Char.Meso })
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return hub.guilds[guilds[521]].capacity, meso
	}
	before, money := room()
	grow()
	after, rest := room()
	if after != before+5 || rest >= money {
		t.Errorf("capacity %d then %d, %d mesos then %d", before, after, money, rest)
	}
	talkOf(t, h.srv, 521, func(n *npcTalk) bool { n.p.Char.Meso = 0; return true })
	h.drain(alice)
	grow()
	waitPacket(t, alice, opcodes.Send_SERVERMESSAGE)
	talkOf(t, h.srv, 521, func(n *npcTalk) bool { n.p.Char.Meso = 100_000_000; return true })
	hub := h.srv.social()
	hub.mu.Lock()
	hub.guilds[guilds[521]].capacity = 100
	hub.mu.Unlock()
	h.drain(alice)
	grow()
	waitPacket(t, alice, opcodes.Send_SERVERMESSAGE)
	if c, meso := room(); c != 100 || meso != 100_000_000 {
		t.Errorf("a full guild: %d, %d mesos", c, meso)
	}

	disband := func(id int32) {
		talkOf(t, h.srv, id, func(n *npcTalk) bool { n.DisbandGuild(); return true })
	}
	gone := func(id int32) bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return hub.guilds[guilds[id]] == nil
	}
	// the guild of another leaves the alliance, the leader's takes it along
	disband(522)
	if _, in := rank(522); in || !gone(522) {
		t.Error("Beta is still there")
	}
	hub.mu.Lock()
	left := hub.alliances[alliance.id]
	stays := left != nil && len(left.guilds) == 2
	hub.mu.Unlock()
	if !stays {
		t.Errorf("the alliance after Beta left: %+v", left)
	}
	disband(522) // there is nothing to disband
	disband(521)
	hub.mu.Lock()
	ended := hub.alliances[alliance.id] == nil
	hub.mu.Unlock()
	if !ended || !gone(521) {
		t.Error("Alpha or its alliance is still there")
	}
	if id := talkOf(t, h.srv, 521, func(n *npcTalk) int32 { return n.p.Char.GuildID }); id != 0 {
		t.Errorf("Alice is in guild %d", id)
	}
}

// TestWeddingHall books weddings and lets the time pass.
func TestWeddingHall(t *testing.T) {
	t.Parallel()
	later := &alarms{}
	clock := &testClock{now: testNow}
	store := storeOn(1, nil)
	ts := startServer(t, store, mobMaps{1: newMobMap(1)}, miscGame(t, "testdata", engageItems), func(srv *Server) {
		srv.after, srv.now = later.after, clock.Now
	})
	auditOf(store).marriages = map[int32][2]int32{5: {200, 210}, 6: {1, 2}}
	ts.enter(t, 20, 200)

	push := func(id int32, cathedral bool) int32 {
		return host(t, ts, 200, func(n *npcTalk) int32 { return n.PushWeddingReservation(id, cathedral, true, 200, 210) })
	}
	status := func(id int32, cathedral bool) int32 {
		return host(t, ts, 200, func(n *npcTalk) int32 { return n.WeddingReservationStatus(id, cathedral) })
	}
	ongoing := func(cathedral bool) int32 {
		return host(t, ts, 200, func(n *npcTalk) int32 {
			if id := n.OngoingWedding(cathedral); id != nil {
				return *id
			}
			return 0
		})
	}
	left := func(id int32) string {
		return host(t, ts, 200, func(n *npcTalk) string {
			if s := n.WeddingReservationTimeLeft(id); s != nil {
				return *s
			}
			return ""
		})
	}

	if a, b := push(5, true), push(6, false); a != 3 || b != 3 {
		t.Fatalf("places %d %d", a, b)
	}
	if push(5, false) != -1 || status(5, true) != 3 || status(5, false) != -1 || status(9, true) != -1 {
		t.Error("the queue")
	}
	if got := left(6); got != "Chapel - 3 hours, 0 minutes, 10 seconds from now" {
		t.Errorf("chapel in %q", got)
	}
	if left(9) != "" {
		t.Error("time for no wedding")
	}
	reserved := func(id int32) bool {
		return host(t, ts, 200, func(n *npcTalk) bool { return n.IsWeddingReserved(id) })
	}
	if !reserved(5) || reserved(9) {
		t.Error("reserved")
	}
	for range weddingDelay {
		if later.ring(weddingInterval) != 1 {
			t.Fatal("no next round")
		}
	}
	if ongoing(true) != 5 || ongoing(false) != 6 || status(5, true) != 0 || left(5) != "Cathedral - RIGHT NOW" || !reserved(6) {
		t.Errorf("under way: %d %d", ongoing(true), ongoing(false))
	}
	if !host(t, ts, 200, func(n *npcTalk) bool { return n.OngoingWeddingType(true) }) {
		t.Error("premium")
	}
	accept := func(cathedral bool) bool {
		return host(t, ts, 200, func(n *npcTalk) bool { return n.AcceptOngoingWedding(cathedral) })
	}
	if !accept(true) || accept(true) {
		t.Error("only the first accepts")
	}
	// who does not show up loses the place
	later.ring(weddingTimeout)
	if ongoing(true) != 5 || ongoing(false) != 0 {
		t.Errorf("after the timeout: %d %d", ongoing(true), ongoing(false))
	}
	ts.closeOngoingWedding(channelKey{0, 1}, true)
	if ongoing(true) != 0 {
		t.Error("not closed")
	}
	later.ring(weddingInterval) // nothing left: the places stay free
	if ongoing(true) != 0 || ongoing(false) != 0 {
		t.Error("a wedding out of nowhere")
	}
}

func TestWeddingTimeLeft(t *testing.T) {
	t.Parallel()
	for left, want := range map[time.Duration]string{
		-time.Second:                "null",
		5 * time.Second:             "5 seconds",
		2*time.Minute + time.Second: "2 minutes, 1 seconds",
		time.Hour + 90*time.Second:  "1 hours, 1 minutes, 30 seconds",
	} {
		if got := weddingTimeLeft(left); got != want {
			t.Errorf("%v: %q, want %q", left, got, want)
		}
	}
}

// TestBookedInvitations tries what can go wrong with an invitation.
func TestBookedInvitations(t *testing.T) {
	t.Parallel()
	d := newDuo(t, miscGame(t, "testdata", `{"4031377": {"info": {}}, "4031395": {"info": {}}, "4031406": {"info": {}}, "4000000": {"info": {}}}`),
		newMobMap(1), func(p *Player) {
			inv := p.Char.Inventory(character.InventoryEtc)
			for _, it := range inv.Items() {
				inv.RemoveSlot(it.Position)
			}
			if p.Char.ID == 200 {
				p.Char.PartnerID = 210
				inv.AddItemFromDB(character.NewItem(invitationChapel, 1, 10))
				inv.AddItemFromDB(character.NewItem(4000000, 2, 1))
			}
		})
	auditOf(d.store).marriages = map[int32][2]int32{5: {200, 210}}
	invite := func(name string, slot int) {
		d.evan.send(req(opcodes.Recv_RING_ACTION, int8(5), name, 5, int8(slot)))
	}
	left := func() int {
		return read(t, d.testServer, 200, func(p *Player) int { return count(p, invitationChapel) })
	}
	invite("Spouse", 2) // not an invitation
	d.evan.receiveAll(quietPeriod)
	invite("Nobody", 1)
	said200(t, d.evan, "Unable to find Nobody!")
	invite("Spouse", 1)
	said200(t, d.evan, "Either the time")
	if left() != 8 && left() != 9 {
		t.Errorf("%d invitations", left())
	}

	open := func(c *testClient, slot, item int) []byte {
		c.send(req(opcodes.Recv_RING_ACTION, int8(6), int32(slot), int32(item)))
		return raw(c)
	}
	host(t, d.testServer, 200, func(n *npcTalk) int32 { return n.PushWeddingReservation(5, false, false, 200, 210) })
	d.spouse.receiveAll(quietPeriod)
	invite("Spouse", 1)
	d.evan.receiveAll(quietPeriod)
	said200(t, d.spouse, "You've been invited to")
	invite("Spouse", 1)
	said200(t, d.evan, "already invited")
	at := read(t, d.testServer, 210, func(p *Player) int {
		return int(p.Char.Inventory(character.InventoryEtc).FindByID(receivedInvitationChapel).Position)
	})
	if got := open(d.spouse, at, receivedInvitationChapel); !strings.Contains(string(got), "Gone") {
		t.Errorf("the card: %x", got)
	}
	open(d.spouse, at, receivedInvitationCathedral) // not what is there
	open(d.spouse, at, 4000000)

	// one who is away is told by note
	invite("Linked", 1)
	d.evan.receiveAll(quietPeriod)
	d.store.mu.Lock()
	notes := len(d.store.notes["linked"]) + len(d.store.notes["Linked"])
	d.store.mu.Unlock()
	if notes != 1 {
		t.Errorf("%d notes: %v", notes, d.store.notes)
	}
	// and one with no room by parcel
	d.change(t, 210, func(p *Player) {
		inv := p.Char.Inventory(character.InventoryEtc)
		inv.RemoveSlot(inv.FindByID(receivedInvitationChapel).Position)
		for slot := int16(1); slot <= int16(inv.SlotLimit()); slot++ {
			if inv.Item(slot) == nil {
				inv.AddItemFromDB(character.NewItem(4000000, slot, 1))
			}
		}
	})
	host(t, d.testServer, 200, func(n *npcTalk) bool {
		n.s.srv.addWeddingGuest(n.p.world, 6, 210) // not booked
		return true
	})
	d.spouse.receiveAll(quietPeriod)
	host(t, d.testServer, 200, func(n *npcTalk) bool {
		hub := misc2Of(n.s.srv)
		hub.mu.Lock()
		delete(hub.hallOf(n.p.world).queued[5].guests, 210)
		hub.mu.Unlock()
		return true
	})
	invite("Spouse", 1)
	said200(t, d.spouse, "Receive your invitation from Duey!")
}

func TestMarriageRows(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	account, groom := addThrowaway(t, db)
	_, bride := addThrowaway(t, db)
	if id, err := db.MarriageOf(ctx, groom); err != nil || id != -1 {
		t.Errorf("unmarried: %d %v", id, err)
	}
	row, err := db.CreateRelationship(ctx, groom, bride)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.EndRelationship(context.Background(), row) })
	for _, one := range []int32{groom, bride} {
		if id, err := db.MarriageOf(ctx, one); err != nil || id != row {
			t.Errorf("married: %d %v", id, err)
		}
	}
	if g, b, err := db.Couple(ctx, row); err != nil || g != groom || b != bride {
		t.Errorf("couple %d %d %v", g, b, err)
	}
	if g, b, err := db.Couple(ctx, -5); err != nil || g != 0 || b != 0 {
		t.Errorf("no couple %d %d %v", g, b, err)
	}
	if err := db.SetVotePoints(ctx, account, 12); err != nil {
		t.Fatal(err)
	}
	if n, err := db.VotePoints(ctx, account); err != nil || n != 12 {
		t.Errorf("votes %d %v", n, err)
	}
}
