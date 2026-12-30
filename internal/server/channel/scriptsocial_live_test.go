package channel

import (
	"slices"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// party puts characters in a party, led by the first, on one map.
func partyOf(s *socialServer, ids ...int32) {
	hub := s.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	party := &socialParty{id: 1, leaderID: ids[0]}
	for _, id := range ids {
		party.members = append(party.members, &partyMember{id: id, mapID: 130020000, online: true})
		hub.partyByChar[id] = 1
	}
	hub.parties[1] = party
}

func TestScriptAlliances(t *testing.T) {
	t.Parallel()
	s := threeGuilds(t, 0)
	create := func(who int32, name string) *script.Alliance {
		return onSession(t, s.testServer, who, func(se *session) *script.Alliance { return se.npcTalk().CreateAlliance(name) })
	}
	mine := func(who int32) *script.Alliance {
		return onSession(t, s.testServer, who, func(se *session) *script.Alliance { return se.npcTalk().Alliance() })
	}
	if create(alice, "Union") != nil {
		t.Fatal("an alliance without a party")
	}
	partyOf(s, alice)
	if create(alice, "Union") != nil {
		t.Fatal("an alliance of one guild")
	}
	// the second to join leads, so it comes first
	partyOf(s, bob, alice)
	for _, name := range []string{"Two Words", "ThirteenChars"} {
		if create(alice, name) != nil {
			t.Error("made an alliance named", name)
		}
	}
	if mine(alice) != nil {
		t.Error("Alice has an alliance already")
	}
	made := create(alice, "Union")
	if made == nil || made.Name != "Union" {
		t.Fatalf("made %+v", made)
	}
	hub := s.social()
	hub.mu.Lock()
	guilds := slices.Clone(hub.alliances[made.ID].guilds)
	hub.mu.Unlock()
	if !slices.Equal(guilds, []int32{12, 11}) {
		t.Errorf("the leader's guild does not lead: %v", guilds)
	}
	if got := mine(alice); got == nil || got.ID != made.ID {
		t.Errorf("Alice's alliance %+v", got)
	}
	if create(alice, "Other") != nil {
		t.Error("guilds in an alliance made another")
	}
	if onSession(t, s.testServer, carol, func(se *session) bool { return se.npcTalk().CanBeUsedAllianceName("union") }) {
		t.Error("a taken name is free")
	}
	said(s.alice)
	onSession(t, s.testServer, alice, func(se *session) bool { se.npcTalk().UpgradeAlliance(); return true })
	if got := mine(alice); got.Capacity != made.Capacity+1 {
		t.Errorf("capacity %d after %d", got.Capacity, made.Capacity)
	}
	if got := said(s.alice); len(got) != 3 {
		t.Errorf("upgrade told Alice %v", got)
	}
}

func TestScriptWishlists(t *testing.T) {
	t.Parallel()
	d := newDuo(t, withWeddingEvent(t, miscGame(t, "testdata", engageItems)), newMobMap(1), nil)
	open := func(who int32) bool {
		return onSession(t, d.testServer, who, func(se *session) bool { return se.npcTalk().CreateMarriageWishlist() })
	}
	show := func(who int32, c *testClient, groom bool) []string {
		onSession(t, d.testServer, who, func(se *session) bool { se.npcTalk().SendMarriageWishlist(groom); return true })
		return said(c)
	}
	if open(200) || len(show(200, d.evan, true)) != 0 {
		t.Fatal("a wishlist without a wedding")
	}
	in := d.startWedding(t, 200, 999, 200, 210)
	d.evan.receiveAll(quietPeriod)
	d.spouse.receiveAll(quietPeriod)
	ask := wire(packet.NewOpcodeWriter(opcodes.Send_MARRIAGE_REQUEST)) + "09"
	if !open(200) {
		t.Error("the groom gets no window")
	}
	if got := said(d.evan); !slices.Equal(got, []string{ask}) {
		t.Errorf("window: %v", got)
	}
	if open(210) {
		t.Error("a guest may wish")
	}
	in.SetProperty("groomWishlist", "cake\r\n")
	in.SetProperty("brideWishlist", "a horse\r\n")
	in.SetObjectProperty("groomGiftlist", []*character.Item{item(4000000, 0, 3)})
	if open(200) {
		t.Error("wishes are made once")
	}
	result := wire(packet.NewOpcodeWriter(opcodes.Send_WEDDING_GIFT_RESULT))
	// a guest sees the wishes of one side, if that one is there
	if got := show(210, d.spouse, true); !slices.Equal(got, []string{result + "0901" + mapleString("cake")}) {
		t.Errorf("the groom's wishes: %v", got)
	}
	if got := show(210, d.spouse, false); len(got) != 0 {
		t.Errorf("wishes of an absent bride: %v", got)
	}
	// the groom sees his own presents
	got := show(200, d.evan, true)
	if len(got) != 1 || got[0][:len(result)+20] != result+"0a"+"200000000000000001" {
		t.Errorf("presents: %v", got)
	}
}

func TestRemoteStoreOfAnEarlierVisit(t *testing.T) {
	t.Parallel()
	d := newDuo(t, fakeData{}, newMobMap(1), nil)
	hub := economyOf(d.Server)
	// The merchant was opened in an earlier session, so Evan is a visitor of it.
	hm := &hiredMerchant{objID: 9, at: channelKey{0, 1}, mapID: 1, ownerID: 200, ownerName: "Evan"}
	hub.mu.Lock()
	hub.hiredMerchants[9], hub.merchantByOwner[200] = hm, hm
	hub.mu.Unlock()
	got := sends(d.evan, req(opcodes.Recv_REMOTE_STORE))
	if !slices.Equal(got, []string{wire(miniRoomErrorPacket(18)), enabled}) {
		t.Errorf("a closed shop: %v", got)
	}
	hub.mu.Lock()
	hm.open = true
	hub.mu.Unlock()
	sends(d.evan, req(opcodes.Recv_REMOTE_STORE))
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if v := hm.visitors[0]; v == nil || v.charID != 200 || hub.merchantByChar[200] != hm {
		t.Error("Evan is not in the shop")
	}
}
