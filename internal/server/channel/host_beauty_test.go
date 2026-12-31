package channel

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

const testParlours = `{
	"salons": {"9000000": {"says": "Welcome", "styles": {
		"0": {"ids": {"0": 35000, "1": 35001, "2": 1}, "meso": 100},
		"1": {"ids": {"0": 22050}, "gender": 1}}}},
	"coupons": {"5150999": {"styles": {"0": {"ids": {"0": 35010}}}, "use": "bag"},
		"5150998": {"styles": {"0": {"ids": {"0": 25}}}, "use": "salon", "at": {"0": 9000000}}}}`

// BeautyParlour.java: what is offered to whom, and what it takes.
func TestBeautyParlour(t *testing.T) {
	t.Parallel()
	c := newCouple(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "server"), 0o755); err != nil {
		t.Fatal(err)
	}
	c.act(t, 200, func(n *npcTalk) {
		book := n.s.srv.book()
		book.customs = dir
		if n.beautyAt(9000000) || n.BeautyVisit() != nil || n.s.useBeautyCoupon(5150999) {
			t.Error("a parlour without a file")
		}
		if err := os.WriteFile(filepath.Join(dir, "server", "player.json"), []byte(testParlours), 0o644); err != nil {
			t.Error(err)
		}
		n.p.Char.Gender = 0
		if !n.beautyAt(9000000) || n.beautyAt(9000001) {
			t.Error("where the parlour is")
		}
		v := &beautyVisit{t: n, npc: 9000000}
		offers := v.Offers(0)
		if len(offers) != 1 || !slices.Equal(offers[0].IDs, []int32{35000, 35001}) || v.Says() != "Welcome" || v.HasUsual() {
			t.Fatalf("offers %+v", offers)
		}
		v.TheUsual() // nothing
		n.p.Char.Meso = 50
		if got := v.Give(0, offers[0], 35000); got != 2 {
			t.Errorf("without the mesos: %d", got)
		}
		if got := v.Give(0, offers[0], 35999); got != 3 {
			t.Errorf("not offered: %d", got)
		}
		n.p.Char.Meso = 150
		if got := v.Give(0, offers[0], 35001); got != 0 || n.p.Char.Hair != 35001 || n.p.Char.Meso != 50 || !v.IsWearing(35001) {
			t.Errorf("given: %d, hair %d, %d mesos", got, n.p.Char.Hair, n.p.Char.Meso)
		}
		// The coupon of the salon is there only with the coupon.
		if len(v.Coupons()) != 0 {
			t.Error("a coupon that the player lacks")
		}
		skin := v.Offers(5150998)
		if len(skin) != 1 || v.Give(5150998, skin[0], 25) != 1 {
			t.Errorf("skin without the coupon: %+v", skin)
		}
		n.p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5150998, 0, 1))
		if !slices.Equal(v.Coupons(), []int32{5150998}) || v.Give(5150998, skin[0], 25) != 0 || !v.IsWearing(25) || v.IsWearing(35000) {
			t.Error("the skin was not given")
		}
		if v.Offers(5150999) != nil {
			t.Error("a bag coupon at a salon")
		}
		bag := &beautyVisit{t: n, coupon: 5150999}
		if len(bag.Offers(5150999)) != 1 || bag.Coupon() != 5150999 || bag.Coupons() != nil {
			t.Error("the coupon from the bag")
		}
		if !n.s.useBeautyCoupon(5150999) || !n.s.useBeautyCoupon(5150998) {
			t.Error("a coupon was not taken")
		}
	})
}
