package channel

import (
	"slices"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	keeper, keeperAccount   = 1701, 17001
	visitor, visitorAccount = 1702, 17002
	shopPermit, hirePermit  = 5140000, 5030000
)

type room struct {
	t    *testing.T
	ts   *testServer
	hub  *economyHub
	a, b *testClient
}

// freeMarket has two characters in a room of the Free Market, the first with the permits
// for both kinds of shop.
func freeMarket(t *testing.T) *room {
	t.Helper()
	ts, fs, mem := setupEconServer(t)
	login := func(id, account int32, name string) *testClient {
		make_ := newEconPlayer(id, account, name, 910000001, packet.Point{})
		c, _ := loginEconPlayer(t, ts, fs, mem, func() *Player {
			p := make_()
			cash := p.Char.Inventory(character.InventoryCash)
			cash.SetSlotLimit(24)
			cash.AddItemFromDB(character.NewItem(shopPermit, 1, 1))
			cash.AddItemFromDB(character.NewItem(hirePermit, 2, 1))
			etc := p.Char.Inventory(character.InventoryEtc)
			etc.AddItemFromDB(character.NewItem(4000000, 1, 100))
			return p
		})
		return c
	}
	r := &room{t: t, ts: ts, hub: economyOf(ts.Server)}
	r.a = login(keeper, keeperAccount, "Keeper")
	r.b = login(visitor, visitorAccount, "Visitor")
	said(r.a)
	return r
}

func (r *room) do(c *testClient, action byte, parts ...any) []string {
	r.t.Helper()
	return sends(c, req(opcodes.Recv_PLAYER_INTERACTION, append([]any{int8(action)}, parts...)...))
}

func (r *room) says(what string, got []string, want *packet.Writer) {
	r.t.Helper()
	if !slices.Contains(got, wire(want)) {
		r.t.Errorf("%s: %v", what, got)
	}
}

func (r *room) etc(id int32) int {
	r.t.Helper()
	return inspectPlayer(r.t, r.ts, id, func(p *Player) int { return p.Char.Inventory(character.InventoryEtc).CountByID(4000000) })
}

func (r *room) meso(id int32) int32 {
	r.t.Helper()
	return inspectPlayer(r.t, r.ts, id, func(p *Player) int32 { return p.Char.Meso })
}

func locked[T any](r *room, f func() T) T {
	r.hub.mu.Lock()
	defer r.hub.mu.Unlock()
	return f()
}

func TestTradeExchangesAndCancels(t *testing.T) {
	t.Parallel()
	r := freeMarket(t)
	start := func() {
		r.do(r.a, piCreate, int8(3))
		r.do(r.a, piInvite, int32(visitor))
		said(r.b)
		r.do(r.b, piVisit, int32(0))
		said(r.a)
	}
	r.says("invite of nobody", r.do(r.a, piInvite, int32(1)), tradeResultPacket(0, 1))
	start()
	offer := func(c *testClient, quantity int16, seat int8) {
		r.do(c, piSetItems, int8(4), int16(1), quantity, seat)
	}
	offer(r.a, 101, 1) // more than he has
	offer(r.a, 10, 0)  // no such seat
	if r.etc(keeper) != 100 {
		t.Fatal("put in what he may not")
	}
	offer(r.a, 10, 1)
	r.do(r.a, piSetMeso, int32(1_000_000))
	r.do(r.a, piSetMeso, int32(-5))
	r.do(r.b, piChat, "deal?")
	r.do(r.b, piSetMeso, int32(200_000))
	// leaving gives everything back
	r.do(r.b, piExit)
	said(r.a)
	if r.etc(keeper) != 100 || r.meso(keeper) != 5_000_000 || r.meso(visitor) != 5_000_000 {
		t.Errorf("after canceling: %d items, %d and %d mesos", r.etc(keeper), r.meso(keeper), r.meso(visitor))
	}

	start()
	offer(r.a, 10, 1)
	r.do(r.a, piSetMeso, int32(1_000_000))
	r.do(r.a, piConfirm)
	said(r.b)
	r.do(r.b, piConfirm)
	said(r.a)
	if r.etc(keeper) != 90 || r.etc(visitor) != 110 {
		t.Errorf("items %d and %d", r.etc(keeper), r.etc(visitor))
	}
	if r.meso(keeper) != 4_000_000 || r.meso(visitor) != 5_000_000+1_000_000-tradeFee(1_000_000) {
		t.Errorf("mesos %d and %d", r.meso(keeper), r.meso(visitor))
	}
	// a declined invitation ends the trade
	r.do(r.a, piCreate, int8(3))
	r.do(r.a, piInvite, int32(visitor))
	said(r.b)
	r.do(r.b, piDecline, int32(0), int8(3))
	r.says("declined", said(r.a), tradeDeclinePacket("Visitor", 3))
	if locked(r, func() int { return len(r.hub.trades) + len(r.hub.pendingTradeInvite) }) != 0 {
		t.Error("the trade stays")
	}
}

func TestPersonalShop(t *testing.T) {
	t.Parallel()
	r := freeMarket(t)
	create := func(permit int32, slot int16) []string {
		return r.do(r.a, piCreate, int8(4), "wares", int8(0), slot, permit)
	}
	shop := func() *playerShop { return locked(r, func() *playerShop { return r.hub.playerShopByChar[keeper] }) }
	create(shopPermit+1, 1) // one they do not have
	if shop() != nil {
		t.Fatal("opened without a permit")
	}
	create(shopPermit, 1)
	id := shop().objID
	r.says("not open yet", r.do(r.b, piVisit, id), chat.ServerNotice(chat.NoticePopup, "This store is not yet open."))
	r.do(r.a, piAddItem, int8(4), int16(1), int16(5), int16(2), int32(1000))
	r.do(r.a, piAddItem, int8(4), int16(1), int16(500), int16(100), int32(1000)) // too many
	r.do(r.a, piAddItem, int8(4), int16(9), int16(1), int16(1), int32(1000))     // empty slot
	if r.etc(keeper) != 90 {
		t.Fatalf("keeper has %d", r.etc(keeper))
	}
	r.do(r.a, piOpenStore)
	said(r.b)
	r.do(r.b, piVisit, id)
	said(r.a)
	r.do(r.b, piChat, "nice")
	r.says("chat reaches the keeper", said(r.a), playerShopChatPacket("Visitor", "nice", 1))
	r.do(r.b, piBuy, int8(0), int16(9)) // more than there is
	r.do(r.b, piBuy, int8(0), int16(2))
	said(r.a)
	if r.etc(visitor) != 104 || r.meso(visitor) != 4_998_000 || r.meso(keeper) != 5_000_000+2000-tradeFee(2000) {
		t.Errorf("bought: %d items, %d mesos; keeper %d", r.etc(visitor), r.meso(visitor), r.meso(keeper))
	}
	r.do(r.b, piExit)
	if locked(r, func() *shopVisitor { return r.hub.playerShops[id].visitors[0] }) != nil {
		t.Error("the visitor stays")
	}
	r.says("open", r.do(r.a, piRemoveItem, int16(0)), chat.ServerNotice(chat.NoticePopup, "You can't take it with the store open."))
	if r.etc(keeper) != 90 {
		t.Errorf("taken back from an open store: %d", r.etc(keeper))
	}
	// banning a visitor keeps them out
	r.do(r.b, piVisit, id)
	said(r.a)
	r.do(r.a, piBanPlayer, int8(1), "Visitor")
	said(r.b)
	r.says("banned", r.do(r.b, piVisit, id), chat.ServerNotice(chat.NoticePopup, "You have been banned from this store."))
	r.do(r.a, piExit)
	if shop() != nil || r.etc(keeper) != 96 {
		t.Errorf("the shop stays, or what was left in it: %d", r.etc(keeper))
	}
}

func TestHiredMerchant(t *testing.T) {
	t.Parallel()
	r := freeMarket(t)
	r.do(r.a, piCreate, int8(5), "gone fishing", int8(0), int16(2), int32(hirePermit))
	hm := locked(r, func() *hiredMerchant { return r.hub.merchantByOwner[keeper] })
	if hm == nil {
		t.Fatal("no merchant")
	}
	id := hm.objID
	r.do(r.a, piPutItem, int8(4), int16(1), int16(5), int16(2), int32(1000))
	r.do(r.a, piPutItem, int8(4), int16(9), int16(1), int16(1), int32(1000))
	r.says("not on the map yet", r.do(r.b, piVisit, id), miniRoomErrorPacket(1))
	r.do(r.a, piOpenCash, int8(0), int8(0), int32(20050511))
	if !locked(r, func() bool { return hm.open }) || r.etc(keeper) != 90 {
		t.Fatalf("not opened; keeper has %d", r.etc(keeper))
	}
	r.do(r.a, piMaintenanceOff)
	said(r.b)
	r.do(r.b, piVisit, id)
	r.do(r.b, piChat, "hello?")
	r.do(r.b, piExit)
	if n := locked(r, func() int { return len(hm.pastVisitors) + len(hm.messages) }); n != 2 {
		t.Errorf("visit and message not noted: %d", n)
	}
	// the owner comes back to look after it
	r.do(r.a, piVisit, id)
	r.do(r.a, piViewVisitors)
	r.do(r.a, piAddToBlacklist, "Visitor")
	r.says("in maintenance", r.do(r.b, piVisit, id), miniRoomErrorPacket(18))
	r.do(r.a, piViewBlacklist)
	r.do(r.a, piMaintenanceOff)
	r.says("blacklisted", r.do(r.b, piVisit, id), miniRoomErrorPacket(17))
	r.do(r.a, piVisit, id)
	r.do(r.a, piRemoveFromBlacklist, "Visitor")
	r.do(r.a, piMaintenanceOff)
	said(r.b)
	r.do(r.b, piVisit, id)
	if locked(r, func() *shopVisitor { return hm.visitors[0] }) == nil {
		t.Error("still kept out")
	}
	r.do(r.a, piVisit, id)
	r.do(r.a, piCloseMerchant)
	said(r.b)
	if locked(r, func() int { return len(r.hub.hiredMerchants) }) != 0 || r.etc(keeper) != 100 {
		t.Errorf("not closed; keeper has %d", r.etc(keeper))
	}
}

func TestMiniGameRooms(t *testing.T) {
	t.Parallel()
	r := freeMarket(t)
	// Omok with a password
	r.do(r.a, piCreate, int8(1), "play", int8(1), "sesame", int8(0))
	game := func() *miniGame { return locked(r, func() *miniGame { return r.hub.miniGameByChar[keeper] }) }
	g := game()
	if g == nil || !g.isOmok || g.password != "sesame" {
		t.Fatalf("game %+v", g)
	}
	r.says("wrong password", r.do(r.b, piVisit, g.objID, int8(1), "open"), miniRoomErrorPacket(22))
	r.says("no password", r.do(r.b, piVisit, g.objID), miniRoomErrorPacket(22))
	r.says("no such room", r.do(r.b, piVisit, int32(12345)), miniRoomErrorPacket(1))
	r.do(r.b, piVisit, g.objID, int8(1), "sesame")
	said(r.a)
	r.do(r.b, piChat, "ready?")
	r.says("chat", said(r.a), playerShopChatPacket("Visitor", "ready?", 1))
	r.do(r.b, piReady)
	said(r.a)
	r.do(r.a, piStart)
	said(r.b)
	// leaving a game under way loses it
	r.do(r.b, piExit)
	said(r.a)
	wins := locked(r, func() [2]int32 { return [2]int32{int32(g.ownerRecord.Wins), int32(g.visitorRecord.Losses)} })
	if wins != [2]int32{1, 1} || locked(r, func() *member { return g.visitorMember }) != nil {
		t.Errorf("records %v", wins)
	}
	r.do(r.b, piVisit, g.objID, int8(1), "sesame")
	said(r.a)
	r.do(r.a, piExit)
	r.says("thrown out", said(r.b), miniGameClosePacket(true, 3))
	if game() != nil {
		t.Error("the game stays")
	}
}
