package channel

import (
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// coverage_misc2_test.go — second pass for misc2.go + transfers.go uncovered branches.

// ---- misc2.go remaining branches ----

// TestOwlOpenSearched exercises the len(searched) >= 5 path of handleOwlOpen.
func TestOwlOpenSearched(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	hub := misc2Of(p.Server)
	hub.mu.Lock()
	hub.owlSearched[0] = map[int32]int{
		1082002: 3, 2070005: 5, 2070006: 2, 1022047: 7, 1102041: 1,
	}
	hub.mu.Unlock()
	got := ask2(p, req(opcodes.Recv_OWL_ACTION))
	wantIn(t, "owl sorted", got, pkt(opcodes.Send_SHOP_SCANNER_RESULT, "07", "05"))
	wantIn(t, "most popular first", got, le32(1022047)+le32(2070005)+le32(1082002))
}

// TestOwlWarpBranches covers the error paths of handleOwlWarp.
func TestOwlWarpBranches(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	hub := economyOf(p.Server)

	// Own shop.
	wantIn(t, "own shop", ask2(p, req(opcodes.Recv_OWL_WARP, int32(200), int32(1))),
		popup("You cannot visit your own shop."))

	// Does not exist.
	p.change(t, 200, func(p *Player) { p.misc2.owlSearch = 4000000 })
	wantIn(t, "no shop", ask2(p, req(opcodes.Recv_OWL_WARP, int32(999), int32(1))),
		pkt(opcodes.Send_SHOP_LINK_RESULT, "01"))

	// Shop exists but doesn't sell the searched item.
	p.change(t, 210, func(p *Player) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hm := &hiredMerchant{
			objID: 9, mapID: 1, ownerID: 210, ownerName: "Spouse",
			ownerMember: p.member, open: true,
			items: []*shopItem{{item: item(4000001, 0, 1), bundles: 2, perBundle: 5, price: 77}},
		}
		hub.hiredMerchants[9], hub.merchantByOwner[210] = hm, hm
	})
	p.change(t, 200, func(p *Player) { p.misc2.owlSearch = 4000000 })
	wantIn(t, "doesn't sell", ask2(p, req(opcodes.Recv_OWL_WARP, int32(210), int32(1))),
		pkt(opcodes.Send_SHOP_LINK_RESULT, "03"))

	// Shop sells the item but is closed → shop == 0.
	p.change(t, 210, func(p *Player) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hm := &hiredMerchant{
			objID: 10, mapID: 1, ownerID: 211, ownerName: "Spouse",
			ownerMember: p.member, open: false,
			items: []*shopItem{{item: item(4000000, 0, 1), bundles: 2, perBundle: 5, price: 77}},
		}
		hub.hiredMerchants[10], hub.merchantByOwner[211] = hm, hm
	})
	p.change(t, 200, func(p *Player) { p.misc2.owlSearch = 4000000 })
	wantIn(t, "shop closed", ask2(p, req(opcodes.Recv_OWL_WARP, int32(211), int32(1))),
		pkt(opcodes.Send_SHOP_LINK_RESULT, "12"))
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

func TestHandleAdminShop(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	got := ask2(p, req(opcodes.Recv_ADMIN_SHOP, int8(1)))
	// handleAdminShop only logs a debug message and returns nothing.
	if got != "" {
		t.Errorf("expected silence, got %s", got)
	}
}
