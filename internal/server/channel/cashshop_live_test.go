package channel

import (
	"database/sql"
	"slices"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const shopper, shopperAccount = 1501, 15001

type shop struct {
	t   *testing.T
	ts  *testServer
	mem *memEconomyStore
	c   *testClient
}

// shopping has a level 50 character in the cash shop, with 10000 of each kind of cash, and a
// catalog of its own.
func shopping(t *testing.T) *shop {
	t.Helper()
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[shopperAccount] = &accountEconomyInfo{Name: "buyer", Birthday: "1998-03-15", NXCredit: 10000, MaplePoint: 10000, NXPrepaid: 10000, CharSlots: 3}
	mem.charsByName["friend"] = memCharRec{charID: 9001, accountID: 90001, name: "Friend"}
	mem.charsByName["myself"] = memCharRec{charID: 9002, accountID: shopperAccount, name: "Myself"}
	mem.mu.Unlock()
	cat := economyOf(ts.Server).getCatalog(ts.Server)
	for _, e := range []cashCatalogEntry{
		{SN: 1, ItemID: 2000000, Count: 3, Price: 100, OnSale: true},
		{SN: 2, ItemID: 2000000, Count: 1, Price: 100},
		{SN: 3, ItemID: 9100000, Price: 500, OnSale: true},
		{SN: 4, ItemID: 4000000, Count: 1, Price: 20000, OnSale: true},
		{SN: 5, ItemID: 9100001, Price: 500, OnSale: true},
		{SN: 9, ItemID: 9110003, Price: 6000, OnSale: true},
	} {
		cat.items[e.SN] = e
	}
	cat.packages[9100000] = []int32{1, 1, 77}
	c, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(shopper, shopperAccount, "Buyer", 100000000, packet.Point{}))
	s := &shop{t, ts, mem, c}
	sends(c, request(opcodes.Recv_ENTER_CASHSHOP))
	return s
}

func (s *shop) do(op byte, parts ...any) []string {
	s.t.Helper()
	return sends(s.c, req(opcodes.Recv_CASHSHOP_OPERATION, append([]any{int8(op)}, parts...)...))
}

func (s *shop) cash() [3]int32 {
	s.mem.mu.Lock()
	defer s.mem.mu.Unlock()
	a := s.mem.accounts[shopperAccount]
	return [3]int32{a.NXCredit, a.MaplePoint, a.NXPrepaid}
}

func (s *shop) locker(account int32) (ids []int32) {
	s.mem.mu.Lock()
	defer s.mem.mu.Unlock()
	for _, it := range s.mem.lockers[lockerKey(character.StoreCashExplorer, account)] {
		ids = append(ids, it.ItemID)
	}
	return ids
}

// refused checks that what was asked got this message and took no cash.
func (s *shop) refused(what string, got []string, want *packet.Writer) {
	s.t.Helper()
	if !slices.Contains(got, wire(want)) || s.cash() != [3]int32{10000, 10000, 10000} {
		s.t.Errorf("%s: %v, cash %v", what, got, s.cash())
	}
}

func TestCashShopBuying(t *testing.T) {
	t.Parallel()
	s := shopping(t)
	buy := func(sn int32) []string { return s.do(csOpBuy, int8(0), int32(cashNXCredit), sn) }
	pack := func(sn int32) []string { return s.do(csOpBuyPackage, int8(0), int32(cashNXCredit), sn) }
	no := showCashShopMessagePacket(0x00)
	s.refused("unknown", buy(100), no)
	s.refused("not on sale", buy(2), no)
	s.refused("too dear", buy(4), showCashShopMessagePacket(csErrNoCash))
	s.refused("unknown package", pack(100), no)
	s.refused("a package with nothing in it", pack(5), no)
	if len(s.locker(shopperAccount)) != 0 {
		t.Fatal("bought", s.locker(shopperAccount))
	}
	buy(1)
	pack(3) // the two parts that the catalog knows
	if got := s.locker(shopperAccount); !slices.Equal(got, []int32{2000000, 2000000, 2000000}) {
		t.Errorf("locker %v", got)
	}
	if s.cash() != [3]int32{9400, 10000, 10000} {
		t.Errorf("cash %v", s.cash())
	}
}

func TestCashShopGifts(t *testing.T) {
	t.Parallel()
	s := shopping(t)
	gift := func(birthday, sn int32, to string) []string {
		return s.do(csOpGift, birthday, sn, to, "for you")
	}
	s.refused("birthday", gift(19990101, 1, "Friend"), showGiftFailedPacket(csErrBadBirthday))
	s.refused("nobody", gift(19980315, 1, "Stranger"), showGiftFailedPacket(csErrBadRecipient))
	s.refused("own account", gift(19980315, 1, "Myself"), showGiftFailedPacket(csErrSelfGift))
	s.refused("not on sale", gift(19980315, 2, "Friend"), showGiftFailedPacket(0))
	s.refused("too dear", gift(19980315, 4, "Friend"), showCashShopMessagePacket(csErrNoCash))
	gift(19980315, 1, "Friend")
	// gifts are paid with prepaid cash
	if got := s.locker(90001); !slices.Equal(got, []int32{2000000}) || s.cash() != [3]int32{10000, 10000, 9900} {
		t.Errorf("friend has %v; cash %v", got, s.cash())
	}
	s.mem.mu.Lock()
	defer s.mem.mu.Unlock()
	if g := s.mem.gifts[9001]; len(g) != 1 || g[0].FromName != "Buyer" || g[0].Message != "for you" {
		t.Errorf("gift %+v", g)
	}
}

func TestCashShopLockerAndSlots(t *testing.T) {
	t.Parallel()
	s := shopping(t)
	s.do(csOpWishlist, int32(1), int32(0), int32(3))
	s.mem.mu.Lock()
	wishes := slices.Clone(s.mem.wishlists[shopper])
	s.mem.mu.Unlock()
	if !slices.Equal(wishes, []int32{1, 3}) {
		t.Errorf("wishes %v", wishes)
	}

	limit := func(kind character.InventoryType) uint8 {
		return inspectPlayer(t, s.ts, shopper, func(p *Player) uint8 { return uint8(p.Char.Inventory(kind).SlotLimit()) })
	}
	expand := func(parts ...any) []string {
		return s.do(csOpExpandSlots, append([]any{int8(0), int32(cashNXCredit)}, parts...)...)
	}
	expand(int8(0), int8(4)) // etc, by its number
	if limit(character.InventoryEtc) != 28 || s.cash()[0] != 6000 {
		t.Errorf("etc %d, cash %v", limit(character.InventoryEtc), s.cash())
	}
	expand(int8(1), int32(9)) // the eight use slots of the catalog
	if limit(character.InventoryUse) != 32 || s.cash()[0] != 0 {
		t.Errorf("use %d, cash %v", limit(character.InventoryUse), s.cash())
	}
	got := expand(int8(0), int8(4))
	if limit(character.InventoryEtc) != 28 || !slices.Contains(got, wire(showCashShopMessagePacket(csErrNoCash))) {
		t.Error("expanded without cash", got)
	}
	for _, parts := range [][]any{{int8(0), int8(99)}, {int8(1), int32(1234)}} {
		if got := expand(parts...); len(got) != 1 {
			t.Errorf("%v: %v", parts, got)
		}
	}

	// out of the locker into the inventory, and back
	s.do(csOpBuy, int8(0), int32(cashNXPrepaid), int32(1))
	var unique int64
	s.mem.mu.Lock()
	unique = itemUniqueID(s.mem.lockers[lockerKey(character.StoreCashExplorer, shopperAccount)][0])
	s.mem.mu.Unlock()
	held := func() int {
		return inspectPlayer(t, s.ts, shopper, func(p *Player) int { return p.Char.Inventory(character.InventoryUse).CountByID(2000000) })
	}
	if got := s.do(csOpTakeFromCS, unique+1); len(got) != 1 || held() != 0 {
		t.Error("took what is not there", got)
	}
	s.do(csOpTakeFromCS, unique)
	if held() != 3 || len(s.locker(shopperAccount)) != 0 {
		t.Fatalf("holds %d, locker %v", held(), s.locker(shopperAccount))
	}
	for _, parts := range [][]any{{unique, int8(99)}, {unique + 1, int8(2)}} {
		if got := s.do(csOpPutIntoCS, parts...); len(got) != 1 || held() != 3 {
			t.Errorf("put %v: %v", parts, got)
		}
	}
	s.do(csOpPutIntoCS, unique, int8(2))
	if held() != 0 || !slices.Equal(s.locker(shopperAccount), []int32{2000000}) {
		t.Errorf("holds %d, locker %v", held(), s.locker(shopperAccount))
	}
}

func TestCashShopCoupons(t *testing.T) {
	t.Parallel()
	s := shopping(t)
	s.mem.mu.Lock()
	s.mem.coupons["USED"] = &memCoupon{id: 1, retriever: sql.NullString{String: "x", Valid: true}}
	s.mem.coupons["OLD"] = &memCoupon{id: 2, expiration: 1}
	s.mem.coupons["ALL"] = &memCoupon{id: 3, items: []couponReward{
		{Type: 0, Quantity: 500}, {Type: 1, Quantity: 10}, {Type: 2, Quantity: 20},
		{Type: 3, Quantity: 10000}, {Type: 4, Quantity: 30},
		{Type: 5, ItemID: 4000000, Quantity: 7}, {Type: 5, ItemID: 5000000, Quantity: 1},
	}}
	s.mem.mu.Unlock()
	redeem := func(code string) []string {
		return sends(s.c, req(opcodes.Recv_COUPON_CODE, int16(0), code))
	}
	s.refused("used", redeem("used"), showCashShopMessagePacket(csErrUsedCoupon))
	s.refused("expired", redeem("old"), showCashShopMessagePacket(csErrExpiredCoupon))
	s.refused("wrong", redeem("nope"), showCashShopMessagePacket(csErrWrongCoupon))
	redeem(" all ")
	// every fifth thousand of credit comes with one prepaid
	if got := s.cash(); got != [3]int32{10000 + 10000 + 30, 10010, 10000 + 20 + 2} {
		t.Errorf("cash %v", got)
	}
	meso := inspectPlayer(t, s.ts, shopper, func(p *Player) int32 { return p.Char.Meso })
	etc := inspectPlayer(t, s.ts, shopper, func(p *Player) int { return p.Char.Inventory(character.InventoryEtc).CountByID(4000000) })
	if meso != 5_000_500 || etc != 7 || !slices.Equal(s.locker(shopperAccount), []int32{5000000}) {
		t.Errorf("meso %d, etc %d, locker %v", meso, etc, s.locker(shopperAccount))
	}
	// the third wrong code locks the character out
	redeem("nope")
	redeem("nope")
	three := wire(showCashShopMessagePacket(csErrThreeWrongCoupon))
	for _, code := range []string{"nope", "all"} {
		if got := redeem(code); !slices.Contains(got, three) {
			t.Errorf("%s: %v", code, got)
		}
	}
}
