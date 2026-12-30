package channel

import (
	"encoding/hex"
	"slices"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// The refusals of case 0x02 of GuildOperationHandler.java, with their texts.
func TestGuildCreationRefused(t *testing.T) {
	t.Parallel()
	p := inGuildHQ(t, func(p *Player) {
		if p.Char.ID == 210 {
			p.Char.Meso = 10
		}
	})
	found := func(c *testClient, name string) string {
		return ask3(c, req(opcodes.Recv_GUILD_OPERATION, int8(2), name))
	}
	contains(t, found(p.spouse, "Poor"), mapleString("You do not have 1,500,000 mesos to create a Guild."), "Spouse")
	contains(t, found(p.evan, "a"), mapleString("The Guild name you have chosen is not accepted."), "a short name")
	ask3(p.spouse, req(opcodes.Recv_PARTY_OPERATION, int8(1)))
	contains(t, found(p.evan, "Founders"),
		mapleString("Please make sure everyone you are trying to invite is neither on a guild nor on a party."), "Spouse has a party")
	_ = p.spouse.conn.Close()
	waitFor(t, func() bool { m, _ := p.findOnlineByID(0, 210); return m == nil })
	p.evan.receiveAll(quietPeriod)
	contains(t, found(p.evan, "Founders"),
		mapleString("Your Guild doesn't have enough cofounders present here and therefore cannot be created at this time."), "alone")
}

// A founding is off when its master leaves the founding party, and when someone asked has
// a party by the time it answers. Port of MatchCheckerGuildCreation.java.
func TestGuildCreationDismissed(t *testing.T) {
	t.Parallel()
	p := inGuildHQ(t, nil)
	ask3(p.evan, req(opcodes.Recv_GUILD_OPERATION, int8(2), "Founders"))
	p.spouse.receiveAll(quietPeriod)
	p.evan.send(req(opcodes.Recv_PARTY_OPERATION, int8(2))) // the master leaves
	contains(t, received(p.spouse),
		mapleString("The Guild creation has been dismissed since the leader left the founding party."), "Spouse")

	ask3(p.evan, req(opcodes.Recv_GUILD_OPERATION, int8(2), "Founders"))
	p.spouse.receiveAll(quietPeriod)
	ask3(p.spouse, req(opcodes.Recv_PARTY_OPERATION, int8(1)))
	contains(t, ask3(p.spouse, req(opcodes.Recv_GUILD_OPERATION, int8(0x1E), 200, int8(1))),
		mapleString("The Guild creation has been dismissed since a member was already in a party when they answered."), "Spouse")
	if gid, _ := duoGuild(p, 200); gid != 0 {
		t.Error("founded anyway")
	}
}

// The checks of onMatchAccepted that the master can fail after asking.
func TestGuildCreationFailsAtTheEnd(t *testing.T) {
	t.Parallel()
	p := inGuildHQ(t, nil)
	ask3(p.evan, req(opcodes.Recv_GUILD_OPERATION, int8(2), "Founders"))
	onSession(t, p.testServer, 200, func(s *session) bool { s.player.Char.Meso = 0; return true })
	p.spouse.receiveAll(quietPeriod)
	p.spouse.send(req(opcodes.Recv_GUILD_OPERATION, int8(0x1E), 200, int8(1)))
	contains(t, received(p.evan), mapleString("You do not have 1,500,000 mesos to create a Guild."), "Evan")
	if gid, _ := duoGuild(p, 200); gid != 0 {
		t.Error("founded without the fee")
	}
}

// Those whose party search found nobody rest and come back, and a full party ends it.
// Port of runPartySearch of PartySearchCoordinator.java.
func TestPartySearchRestsAndEnds(t *testing.T) {
	t.Parallel()
	p := inGuildHQ(t, nil)
	ask3(p.evan, req(opcodes.Recv_PARTY_OPERATION, int8(1)))
	hub := misc2Of(p.Server)
	hub.mu.Lock()
	hub.seekers[200] = &partySeeker{id: 200, ran: true, tries: partySearchRetries, invited: map[int32]bool{}}
	hub.runs = partySearchRecall - 2
	hub.mu.Unlock()
	count := func() (seeking, resting int) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.seekers), len(hub.resting)
	}
	p.runPartySearch()
	if s, r := count(); s != 0 || r != 1 {
		t.Fatalf("%d searching and %d resting after the last try", s, r)
	}
	p.runPartySearch()
	if s, r := count(); s != 1 || r != 0 {
		t.Fatalf("%d searching and %d resting at the recall", s, r)
	}
	social := p.social()
	social.mu.Lock()
	party := social.parties[social.partyByChar[200]]
	for len(party.members) < 6 {
		party.members = append(party.members, &partyMember{id: int32(900 + len(party.members))})
	}
	social.mu.Unlock()
	p.runPartySearch()
	contains(t, received(p.evan),
		mapleString("Your Party Search token session has finished as your party reached full capacity."), "Evan")
}

// Port of server/quest/actions PetSpeedAction, PetTamenessAction and PetSkillAction.
func TestQuestPetActions(t *testing.T) {
	t.Parallel()
	act, err := data.Parse([]byte(`{"231": {"1": {"petskill": 1, "pettameness": 10, "petspeed": 1}}}`), "Act.img")
	if err != nil {
		t.Fatal(err)
	}
	check, err := data.Parse([]byte(`{"231": {"0": {"lvmin": 1}}}`), "Check.img")
	if err != nil {
		t.Fatal(err)
	}
	book := testBook(t)
	book.quest = func(name string) *data.Node {
		return map[string]*data.Node{"Act.img": act, "Check.img": check}[name]
	}
	q := newQuester(t, nil)
	actions := book.def(231).actions[atEnd]
	if len(actions) != 3 {
		t.Fatalf("%d actions", len(actions))
	}
	run := func() {
		for _, a := range actions {
			if a.run != nil {
				a.run(q.npcTalk, -1)
			}
		}
	}
	run() // without a pet nothing happens
	may := func() bool {
		for _, a := range actions {
			if a.check != nil && !a.check(q.npcTalk, -1) {
				return false
			}
		}
		return true
	}
	if may() {
		t.Error("petskill without a pet")
	}
	q.p.Pets[0] = &Pet{ID: 9, Level: 1, Fullness: 50}
	q.p.quest(231) // not started
	q.p.Quests = append(q.p.Quests, &Quest{ID: 231, Forfeited: 1})
	if !may() {
		t.Error("petskill for a forfeited quest with a pet")
	}
	run()
	if pet := q.p.Pets[0]; pet.Attribute&petOwnerSpeed == 0 || pet.Tameness != 10 {
		t.Errorf("attribute %d and tameness %d", pet.Attribute, pet.Tameness)
	}
}

// USE_ANNOUNCE_NX_COUPON_LOOT and USE_ENABLE_FULL_RESPAWN.
func TestNXHintAndFullRespawn(t *testing.T) {
	t.Parallel()
	store := storeOn(1, nil)
	ts := startServer(t, store, mobMaps{1: newMobMap(1, snail(0, 0), snail(10, 0), snail(20, 0), snail(30, 0))}, newFightData(),
		func(s *Server) {
			switched(func(c *config.ServerConfig) { c.UseAnnounceNxCouponLoot, c.UseEnableFullRespawn = true, true })(s)
			s.store = &shopStore{fakeStore: store}
		})
	evan, _ := ts.enter(t, 20, 200)
	evan.send(mapLoaded())
	evan.receiveAll(quietPeriod)
	onSession(t, ts, 200, func(s *session) bool { return s.takeNX(itemNXCard250) })
	contains(t, received(evan), hex.EncodeToString([]byte("You have earned #e#b250 NX#k#n.")), "the hint")

	// All four come back for one player, not the three that the spawn rate allows.
	ts.fieldOf(t, 1, func(f *field) {
		f.mobs = nil
		for _, p := range f.points {
			p.taken, p.next = false, time.Time{}
		}
		ts.respawnMobs(f)
		if len(f.mobs) != 4 {
			t.Errorf("%d monsters", len(f.mobs))
		}
	})
}

// !togglecoupon puts a rate coupon in force, or out of it.
func TestToggleCoupon(t *testing.T) {
	t.Parallel()
	p := inGuildHQ(t, nil)
	toggle := func(args ...string) []int32 {
		return onSession(t, p.testServer, 200, func(s *session) []int32 {
			(&cmdCall{srv: s.srv, s: s, args: args}).toggleCoupon()
			held := &s.srv.upkeep.coupons
			held.mu.Lock()
			defer held.mu.Unlock()
			return slices.Clone(held.active)
		})
	}
	if got := toggle("5211000"); !slices.Equal(got, []int32{5211000}) {
		t.Errorf("in force %v", got)
	}
	if got := toggle("4000000"); !slices.Equal(got, []int32{5211000}) {
		t.Errorf("an item that is no coupon: %v", got)
	}
	if got := toggle("5211000"); len(got) != 0 {
		t.Errorf("toggled twice %v", got)
	}
	toggle()
	contains(t, received(p.evan), mapleString("Syntax: !togglecoupon <itemid>"), "Evan")
}
