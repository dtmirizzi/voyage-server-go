package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// OwlWarpHandler.java: it goes into a merchant without asking its blacklist, and answers a
// full shop, a banned player and a shop with nothing left with codes of its own.
func TestOwlWarpInto(t *testing.T) {
	t.Parallel()
	const fm = 910000001
	p := &duo{store: storeOn(1, nil)}
	p.testServer = startServer(t, p.store, mobMaps{1: newMobMap(1), fm: newMobMap(fm)}, fakeData{}, nil)
	p.evan, _ = p.enter(t, 20, 200)
	p.spouse, _ = p.enter(t, 21, 210)
	p.evan.receiveAll(quietPeriod)
	hub := economyOf(p.Server)
	var at channelKey
	p.change(t, 200, func(p *Player) { p.misc2.owlSearch = 4000000; at = channelKey{p.world, p.channel} })
	stock := []*shopItem{{item: item(4000000, 0, 1), bundles: 1, perBundle: 1, price: 1}}
	shop := &playerShop{objID: 9, mapID: fm, at: at, ownerID: 300, ownerName: "Away", open: true,
		items: stock, banned: map[string]bool{"Evan": true}}
	p.change(t, 210, func(*Player) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hub.playerShops[9], hub.playerShopByChar[300] = shop, shop
	})
	warp := func() string { return ask2(p, req(opcodes.Recv_OWL_WARP, int32(300), int32(fm))) }
	wantIn(t, "banned", warp(), pkt(opcodes.Send_SHOP_LINK_RESULT, "11"))
	p.change(t, 210, func(*Player) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		shop.banned = map[string]bool{}
		for i := range shop.visitors {
			shop.visitors[i] = &shopVisitor{charID: int32(400 + i)}
		}
	})
	wantIn(t, "full", warp(), pkt(opcodes.Send_SHOP_LINK_RESULT, "02"))
	p.change(t, 210, func(*Player) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		stock[0].bundles = 0
	})
	wantIn(t, "sold out", warp(), pkt(opcodes.Send_SHOP_LINK_RESULT, "03"))

	// a merchant of the same owner, with the item
	hm := &hiredMerchant{objID: 12, mapID: fm, at: at, itemID: 5030000, ownerID: 300, ownerName: "Away", open: true,
		items:     []*shopItem{{item: item(4000000, 0, 1), bundles: 1, perBundle: 1, price: 1}},
		blacklist: map[string]bool{"Evan": true}}
	p.change(t, 210, func(*Player) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hub.hiredMerchants[12], hub.merchantByOwner[300] = hm, hm
		for i := range hm.visitors {
			hm.visitors[i] = &shopVisitor{charID: int32(500 + i)}
		}
	})
	wantIn(t, "full merchant", warp(), pkt(opcodes.Send_SHOP_LINK_RESULT, "02"))
	p.change(t, 210, func(*Player) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hm.visitors = [3]*shopVisitor{}
	})
	warp() // the blacklist is not asked
	if !read(t, p.testServer, 200, func(*Player) bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return hub.merchantByChar[200] == hm
	}) {
		t.Error("not let into the merchant")
	}
}
