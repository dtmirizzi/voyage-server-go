package channel

import (
	"slices"
	"strconv"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	trader, traderAccount = 1601, 16001
	other, otherAccount   = 1602, 16002

	ore, star, questThing, bound, sword = 4000000, 2070000, 4000001, 4000002, 1302000
)

type market struct {
	t    *testing.T
	ts   *testServer
	mem  *memEconomyStore
	a, b *testClient
}

func mtsBook(t *testing.T) *questBook {
	t.Helper()
	items, err := data.Parse([]byte(`{
		"4000000": {"info": {}}, "2070000": {"info": {}}, "4000001": {"info": {"quest": 1}},
		"4000002": {"info": {"accountSharable": 1}}, "4000003": {"info": {"only": 1}}, "1302000": {"info": {"slotMax": 1}}
	}`), "items")
	if err != nil {
		t.Fatal(err)
	}
	b := emptyBook()
	b.item = func(id int32) *data.Node { return items.ChildByPath(strconv.Itoa(int(id))) }
	names, err := data.Parse([]byte(`{"Etc": {"4000000": {"name": "Blue Snail Shell"}, "4000001": {"name": "Quest Cap"}}}`), "Etc.img")
	if err != nil {
		t.Fatal(err)
	}
	b.text = func(file string) *data.Node {
		if file == "Etc.img" {
			return names
		}
		return nil
	}
	return b
}

// trading has two characters with 100000 prepaid cash each and a few things to sell, both in
// the MTS.
func trading(t *testing.T) *market {
	t.Helper()
	fs := newFakeStore()
	ts := startServer(t, fs, fakeMaps{100000000: {0: {}}}, cashData{book: mtsBook(t)}, nil)
	mem := economyOf(ts.Server).store.(*memEconomyStore)
	login := func(id, account int32, name string) *testClient {
		mem.mu.Lock()
		mem.accounts[account] = &accountEconomyInfo{Name: name, NXPrepaid: 100_000}
		mem.mu.Unlock()
		make_ := newEconPlayer(id, account, name, 100000000, packet.Point{})
		c, _ := loginEconPlayer(t, ts, fs, mem, func() *Player {
			p := make_()
			etc := p.Char.Inventory(character.InventoryEtc)
			etc.AddItemFromDB(character.NewItem(ore, 1, 100))
			etc.AddItemFromDB(character.NewItem(questThing, 2, 1))
			etc.AddItemFromDB(character.NewItem(bound, 3, 1))
			expiring := character.NewItem(ore, 4, 1)
			expiring.SetExpiration(testNow.UnixMilli() + 1000)
			etc.AddItemFromDB(expiring)
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(star, 1, 500))
			p.Char.Inventory(character.InventoryEquip).AddItemFromDB(character.NewEquip(sword, 1, 7))
			return p
		})
		sends(c, request(opcodes.Recv_ENTER_MTS))
		return c
	}
	return &market{t, ts, mem, login(trader, traderAccount, "Trader"), login(other, otherAccount, "Other")}
}

func (m *market) do(c *testClient, op int8, parts ...any) []string {
	m.t.Helper()
	return sends(c, req(opcodes.Recv_MTS_OPERATION, append([]any{op}, parts...)...))
}

func (m *market) cash() [2]int32 {
	m.mem.mu.Lock()
	defer m.mem.mu.Unlock()
	return [2]int32{m.mem.accounts[traderAccount].NXPrepaid, m.mem.accounts[otherAccount].NXPrepaid}
}

func (m *market) listing(id int32) (it mtsItem, ok bool) {
	m.mem.mu.Lock()
	defer m.mem.mu.Unlock()
	if p := m.mem.mtsItems[id]; p != nil {
		return *p, true
	}
	return it, false
}

func (m *market) history(who int32) (statuses []int32) {
	m.mem.mu.Lock()
	defer m.mem.mu.Unlock()
	for _, h := range m.mem.mtsHistory {
		if h.CharID == who {
			statuses = append(statuses, h.Status)
		}
	}
	return statuses
}

func (m *market) ores(id int32) int {
	m.t.Helper()
	return inspectPlayer(m.t, m.ts, id, func(p *Player) int { return p.Char.Inventory(character.InventoryEtc).CountByID(ore) })
}

func (m *market) meso(id int32) int32 {
	m.t.Helper()
	return inspectPlayer(m.t, m.ts, id, func(p *Player) int32 { return p.Char.Meso })
}

func (m *market) says(what string, got []string, want *packet.Writer) {
	m.t.Helper()
	if !slices.Contains(got, wire(want)) {
		m.t.Errorf("%s: %v", what, got)
	}
}

// listed is an item as the listing forms send it.
func listed(itemID int32) []byte {
	w := packet.NewWriter()
	equip := itemID/1000000 == 1
	if equip {
		w.WriteByteInt(1)
	} else {
		w.WriteByteInt(2)
	}
	w.WriteInt(itemID)
	w.WriteByteInt(0) // not cash
	w.WriteZeroBytes(8)
	if equip {
		w.WriteZeroBytes(32)
		w.WriteMapleString("")
		w.WriteZeroBytes(32)
		return w.Bytes()
	}
	w.WriteShort(1)
	w.WriteMapleString("")
	w.WriteShort(0)
	if itemID/10000 == 207 {
		w.WriteZeroBytes(8)
	}
	return w.Bytes()
}

// sell has a character list 10 of its ores at a price.
func (m *market) sell(c *testClient, price int32) []string {
	return m.do(c, 2, listed(ore), int32(1), int32(10), price)
}

func (m *market) auction(c *testClient, price, buyNow, hours, step int32) []string {
	return m.do(c, 18, listed(ore), int32(1), int32(5), price, buyNow, int8(hours), int8(0), step)
}

func TestMTSSellingRefusals(t *testing.T) {
	t.Parallel()
	m := trading(t)
	no := func(code byte) *packet.Writer { return mtsResultCodePacket(0x1E, code) }
	try := func(itemID, slot, quantity, price int32) []string {
		return m.do(m.a, 2, listed(itemID), slot, quantity, price)
	}
	m.says("too cheap", m.sell(m.a, 109), no(0x4F))
	m.says("too dear", m.sell(m.a, 10_000_000), no(0x4F))
	m.says("another item", try(ore+9, 1, 1, 500), no(0x4F))
	m.says("more than there is", try(ore, 1, 101, 500), no(0x4F))
	m.says("a quest item", try(questThing, 2, 1, 500), no(0x4F))
	m.says("an account item", try(bound, 3, 1, 500), no(0x4F))
	m.says("one that expires", try(ore, 4, 1, 500), no(0x4F))
	m.says("throwing stars", m.do(m.a, 2, listed(star), int32(1), int32(1), int32(500)), no(0x52))
	m.says("a pet", m.do(m.a, 2, int8(3), int32(5000000), int8(0), int64(0)), no(0x4F))
	m.says("auction too short", m.auction(m.a, 1000, 9000, 23, 100), no(0x4F))
	m.says("auction too long", m.auction(m.a, 1000, 9000, 169, 100), no(0x4F))
	m.says("no step", m.auction(m.a, 1000, 9000, 24, 0), no(0x4F))
	m.says("step past buy now", m.auction(m.a, 1000, 1050, 24, 100), no(0x4F))
	if m.ores(trader) != 101 || m.meso(trader) != 5_000_000 || len(m.mem.mtsItems) != 0 {
		t.Fatal("a refused sale took something")
	}
	inspectPlayer(t, m.ts, trader, func(p *Player) bool { p.Char.Meso = 4999; return true })
	m.says("no listing fee", m.sell(m.a, 500), no(0x43))
	inspectPlayer(t, m.ts, trader, func(p *Player) bool { p.Char.Meso, p.Char.Level = 1_000_000, 9; return true })
	m.says("under level 10", m.sell(m.a, 500), no(0x53))
	inspectPlayer(t, m.ts, trader, func(p *Player) bool { p.Char.Level = 10; return true })
	for range mtsMaxListings {
		m.do(m.a, 2, listed(ore), int32(1), int32(1), int32(500))
	}
	m.says("an eleventh", m.do(m.a, 2, listed(ore), int32(1), int32(1), int32(500)), no(0))
	if m.ores(trader) != 91 || m.meso(trader) != 1_000_000-10*mtsListingFee {
		t.Error("ten listings", m.ores(trader), m.meso(trader))
	}
}

func TestMTSSellingAndBuying(t *testing.T) {
	t.Parallel()
	m := trading(t)
	m.says("listed", m.sell(m.a, 1000), mtsResultPacket(0x1D))
	if m.ores(trader) != 91 || m.meso(trader) != 5_000_000-mtsListingFee {
		t.Errorf("listing left %d ores, %d mesos", m.ores(trader), m.meso(trader))
	}
	it, ok := m.listing(1)
	if !ok || it.Tab != mtsTabForSale || it.Price != 1000 || it.Seller != trader || it.Item.Quantity != 10 ||
		it.Ends != testNow.UnixMilli()+7*mtsDay {
		t.Fatalf("listing %+v", it)
	}
	m.says("own cart", m.do(m.a, 9, int32(1)), mtsResultPacket(0x2A))
	m.says("cart", m.do(m.b, 9, int32(1)), mtsResultPacket(0x29))
	m.says("cart twice", m.do(m.b, 9, int32(1)), mtsResultPacket(0x2A))
	m.says("cart removal", m.do(m.b, 10, int32(1)), mtsResultPacket(0x2B))

	shown := it
	shown.Fee = 570
	one := func() *packet.Writer {
		p := &Player{Char: character.New()}
		return m.ts.sendMTSPacket(p, []*mtsItem{&shown}, mtsTabForSale, 0, 0, 1)
	}
	m.says("browsing", m.do(m.b, 5, int32(mtsTabForSale), int32(0), int32(0)), one())
	m.says("by seller", m.do(m.b, 6, int32(mtsTabForSale), int32(0), int32(0), int32(0), "trad"), one())
	m.says("by item", m.do(m.b, 6, int32(mtsTabForSale), int32(0), int32(0), int32(1), "cap"), m.ts.sendMTSPacket(nil, nil, mtsTabForSale, 0, 0, 0))
	m.says("by item name", m.do(m.b, 6, int32(mtsTabForSale), int32(0), int32(0), int32(1), "snail"), one())

	m.says("buying one's own", m.do(m.a, 16, int32(1)), mtsFailBuyPacket())
	m.says("buying", m.do(m.b, 16, int32(1)), mtsResultPacket(0x33))
	if got := m.cash(); got != [2]int32{101_000, 100_000 - 1570} {
		t.Errorf("cash %v", got)
	}
	m.says("take another's", m.do(m.a, 8, int32(1)), mtsResultCodePacket(0x28, 0))
	m.says("taken home", m.do(m.b, 8, int32(1)), mtsConfirmTransferPacket(int(character.InventoryEtc), 5))
	if _, ok := m.listing(1); ok || m.ores(other) != 111 {
		t.Errorf("not taken home: %d", m.ores(other))
	}

	// canceling returns the item to the transfer inventory
	m.sell(m.a, 2000)
	m.says("cancel another's", m.do(m.b, 7, int32(2)), mtsResultCodePacket(0x26, 0))
	m.says("cancel", m.do(m.a, 7, int32(2)), mtsResultPacket(0x25))
	m.says("cancel twice", m.do(m.a, 7, int32(2)), mtsResultCodePacket(0x26, 0x51))
	m.do(m.a, 8, int32(2))
	if m.ores(trader) != 91 {
		t.Errorf("after canceling %d", m.ores(trader))
	}

	// a listing whose time is up goes back, and a full bag keeps it waiting
	m.sell(m.a, 3000)
	m.mem.mu.Lock()
	m.mem.mtsItems[3].Ends = testNow.UnixMilli()
	m.mem.mu.Unlock()
	m.says("sold out", m.do(m.b, 16, int32(3)), mtsFailBuyPacket())
	if it, _ := m.listing(3); it.Transfer != 1 || it.Seller != trader {
		t.Errorf("not returned %+v", it)
	}
	inspectPlayer(t, m.ts, trader, func(p *Player) bool {
		etc := p.Char.Inventory(character.InventoryEtc)
		etc.SetSlotLimit(4)
		for _, it := range etc.ListByID(ore) {
			it.Quantity = 100
		}
		return true
	})
	m.says("no room", m.do(m.a, 8, int32(3)), mtsResultCodePacket(0x28, 0x47))
	if _, ok := m.listing(3); !ok {
		t.Error("lost")
	}
	if got := m.history(trader); !slices.Equal(got, []int32{mtsHistSold, mtsHistCancelled}) {
		t.Error("history", got)
	}
}

func TestMTSAuction(t *testing.T) {
	t.Parallel()
	m := trading(t)
	m.auction(m.a, 1000, 9000, 30, 100)
	it, ok := m.listing(1)
	if !ok || it.Tab != mtsTabAuction || it.BidIncre != 100 || it.Ends != testNow.UnixMilli()+30*mtsHour {
		t.Fatalf("auction %+v", it)
	}
	bid := func(c *testClient, base, added int32) []string { return m.do(c, 19, int32(1), base, added) }
	no := mtsResultCodePacket(0x18, 0)
	m.says("own auction", bid(m.a, 1000, 100), no)
	m.says("less than the step", bid(m.b, 1000, 99), no)
	m.says("another bid seen", bid(m.b, 1100, 100), no)
	m.says("as much as buy now", bid(m.b, 1000, 8000), no)
	bid(m.b, 1000, 1000)
	if got := m.cash(); got != [2]int32{100_000, 100_000 - 2000 - 640} {
		t.Errorf("cash after the bid %v", got)
	}
	m.says("twice running", bid(m.b, 2000, 100), mtsResultPacket(0x3C))
	m.says("cancel with bids", m.do(m.a, 7, int32(1)), mtsResultCodePacket(0x26, 0x4E))

	// buying at once gives the bidder's money back first, without a lost bid
	m.says("buy now", m.do(m.b, 20, int32(1)), mtsResultPacket(0x33))
	if got := m.cash(); got != [2]int32{109_000, 100_000 - 9000 - 1130} {
		t.Errorf("cash after buying %v", got)
	}
	m.says("sold already", m.do(m.b, 20, int32(1)), mtsResultPacket(0x36))
	if got := m.history(other); !slices.Equal(got, []int32{mtsHistBought}) {
		t.Error("buyer's history", got)
	}

	// an auction that ends: the top bidder gets the item, the seller the whole bid
	m.auction(m.a, 1000, 9000, 24, 100)
	m.do(m.b, 19, int32(2), int32(1000), int32(500))
	before := m.cash()
	m.mem.mu.Lock()
	m.mem.mtsItems[2].Ends = testNow.UnixMilli()
	m.mem.mu.Unlock()
	m.ts.settleMTS(t.Context())
	if it, _ := m.listing(2); it.Seller != other || it.Transfer != 1 || it.Held != 0 {
		t.Errorf("the winner's %+v", it)
	}
	if got := m.cash(); got != [2]int32{before[0] + 1500, before[1]} {
		t.Errorf("cash after the end %v", got)
	}

	// the outbid get their NX back and a lost bid
	m.auction(m.b, 1000, 9000, 24, 100)
	m.do(m.a, 19, int32(3), int32(1000), int32(100))
	held := m.cash()[0]
	m.mem.mu.Lock()
	m.mem.mtsItems[3].Seller = 9999
	m.mem.charsByID[9999] = memCharRec{charID: 9999, accountID: 99990}
	m.mem.mu.Unlock()
	m.do(m.b, 20, int32(3))
	if got := m.cash()[0]; got != held+1100+mtsFee(1100) {
		t.Errorf("not given back: %d from %d", got, held)
	}
	if got := m.history(trader); !slices.Contains(got, int32(mtsHistBidLost)) {
		t.Error("no lost bid", got)
	}
}

func TestMTSWanted(t *testing.T) {
	t.Parallel()
	m := trading(t)
	ask := func(itemID, price, quantity int32) []string {
		return m.do(m.a, 4, itemID, price, quantity, int16(0), "please")
	}
	m.says("too cheap", ask(ore, 5, 10), mtsResultPacket(0x38))
	m.says("none", ask(ore, 500, 0), mtsResultPacket(0x38))
	m.says("a quest item", ask(questThing, 500, 1), mtsResultPacket(0x38))
	m.says("stars", ask(star, 500, 1), mtsResultPacket(0x38))
	m.says("too dear", ask(ore, 200_000, 10), mtsResultCodePacket(0x18, 0x42))
	m.says("asking", ask(ore, 3000, 10), mtsResultPacket(0x37))
	// the price holds the fee
	if got := m.cash(); got[0] != 97_000 {
		t.Fatalf("held: %v", got)
	}
	offer := func(c *testClient, id int32) []string {
		return m.do(c, 3, int8(4), int32(1), listed(ore), id)
	}
	m.says("own request", offer(m.a, 1), mtsResultCodePacket(0x20, 0))
	m.says("no request", offer(m.b, 77), mtsResultCodePacket(0x20, 0x50))
	m.says("offer", offer(m.b, 1), mtsResultPacket(0x1F))
	offer(m.b, 1)
	if m.ores(other) != 81 {
		t.Errorf("offered: %d left", m.ores(other))
	}
	m.says("another's offers", m.do(m.b, 11, int32(1)), mtsResultPacket(0x2E))
	if got := m.do(m.a, 11, int32(1)); len(got) != 1 {
		t.Error("offers", got)
	}
	m.says("accept another's", m.do(m.b, 12, int32(2)), mtsResultPacket(0x36))
	m.says("accept", m.do(m.a, 12, int32(2)), mtsResultPacket(0x35))
	// the offerer is paid the price less the fee, the other offer goes back, the request is gone
	if got := m.cash(); got != [2]int32{97_000, 100_000 + mtsAfterFee(3000)} {
		t.Errorf("cash %v", got)
	}
	bought, _ := m.listing(2)
	returned, _ := m.listing(3)
	if _, ok := m.listing(1); ok || bought.Seller != trader || bought.Transfer != 1 || returned.Seller != other || returned.Transfer != 1 {
		t.Errorf("bought %+v returned %+v", bought, returned)
	}
	m.says("accept twice", m.do(m.a, 12, int32(2)), mtsResultPacket(0x36))

	// canceling a request gives back what was held
	ask(ore, 1000, 1)
	m.says("cancel another's", m.do(m.b, 13, int32(4)), mtsResultPacket(0x32))
	m.says("cancel", m.do(m.a, 13, int32(4)), mtsResultPacket(0x31))
	if got := m.cash(); got[0] != 97_000 {
		t.Errorf("after canceling %v", got)
	}

	// one that runs out: the NX returns, and its owner is told on the next visit
	ask(ore, 1000, 1)
	offer(m.b, 5)
	m.mem.mu.Lock()
	m.mem.mtsItems[5].Ends = testNow.UnixMilli()
	m.mem.mu.Unlock()
	m.ts.settleMTS(t.Context())
	if got := m.cash(); got[0] != 97_000 {
		t.Errorf("after running out %v", got)
	}
	if _, ok := m.listing(5); ok {
		t.Error("the request is still there")
	}
	m.says("told", sends(m.a, request(opcodes.Recv_ENTER_MTS)), mtsWantedListingOverPacket(1000, 1))
}

func TestMTSMyPage(t *testing.T) {
	t.Parallel()
	m := trading(t)
	m.auction(m.a, 1000, 9000, 24, 100)
	m.sell(m.a, 500)
	m.do(m.b, 19, int32(1), int32(1000), int32(100))
	m.do(m.b, 9, int32(2))
	page := func(c *testClient, kind int32, items ...*mtsItem) {
		t.Helper()
		pages := 0
		if len(items) > 0 {
			pages = 1
		}
		got := m.do(c, 5, int32(mtsTabMyPage), kind, int32(0))
		m.says("page "+strconv.Itoa(int(kind)), got, m.ts.sendMTSPacket(&Player{Char: character.New()}, items, mtsTabMyPage, int(kind), 0, pages))
	}
	auction, _ := m.listing(1)
	auction.Bid, auction.Fee, auction.Status = 1100, mtsFee(1100), mtsBidding
	page(m.b, mtsMyAuctions, &auction)
	exhibit := auction
	exhibit.Status = mtsExhibit
	page(m.a, mtsMyAuctions, &exhibit)
	sale, _ := m.listing(2)
	sale.Fee = mtsFee(500)
	page(m.b, mtsMyCart, &sale)
	page(m.a, mtsMyOffers)
	m.do(m.a, 7, int32(2))
	page(m.a, mtsMyHistory, &mtsItem{ID: 1, Seller: trader, Price: 500, Status: mtsHistCancelled, Ends: testNow.UnixMilli(), Item: character.NewItem(ore, 0, 10)})

	// the Charge and Check buttons, and an empty request
	m.says("charge", sends(m.a, request(opcodes.Recv_MTS_CHARGE)), packet.NewOpcodeWriter(opcodes.Send_MTS_CHARGE_RESULT))
	m.says("check", sends(m.a, request(opcodes.Recv_MTS_CHECK_CASH)), showMTSCashPacket(100_000, 0))
	m.says("empty", sends(m.a, request(opcodes.Recv_MTS_OPERATION)), showMTSCashPacket(100_000, 0))
}

// Nothing of the MTS works from the field.
func TestMTSOnlyInside(t *testing.T) {
	t.Parallel()
	fs := newFakeStore()
	ts := startServer(t, fs, fakeMaps{100000000: {0: {}}}, fakeData{}, nil)
	mem := economyOf(ts.Server).store.(*memEconomyStore)
	c, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(trader, traderAccount, "Trader", 100000000, packet.Point{}))
	for _, w := range []*packet.Writer{
		req(opcodes.Recv_MTS_OPERATION, int8(8), int32(1)), request(opcodes.Recv_MTS_CHARGE), request(opcodes.Recv_MTS_CHECK_CASH),
	} {
		if got := sends(c, w); len(got) != 0 {
			t.Error("answered", got)
		}
	}
}
