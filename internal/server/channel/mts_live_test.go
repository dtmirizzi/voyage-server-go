package channel

import (
	"slices"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	trader, traderAccount = 1601, 16001
	other, otherAccount   = 1602, 16002
)

type market struct {
	t    *testing.T
	ts   *testServer
	mem  *memEconomyStore
	a, b *testClient
}

// trading has two characters with 100000 prepaid cash each and a few things to sell.
func trading(t *testing.T) *market {
	t.Helper()
	ts, fs, mem := setupEconServer(t)
	login := func(id, account int32, name string) *testClient {
		mem.mu.Lock()
		mem.accounts[account] = &accountEconomyInfo{Name: name, NXPrepaid: 100_000}
		mem.mu.Unlock()
		make_ := newEconPlayer(id, account, name, 100000000, packet.Point{})
		c, _ := loginEconPlayer(t, ts, fs, mem, func() *Player {
			p := make_()
			etc := p.Char.Inventory(character.InventoryEtc)
			etc.AddItemFromDB(character.NewItem(4000000, 1, 100))
			return p
		})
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

func (m *market) etc(id int32) int {
	m.t.Helper()
	return inspectPlayer(m.t, m.ts, id, func(p *Player) int { return p.Char.Inventory(character.InventoryEtc).CountByID(4000000) })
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

// sell has a character list 10 of its items at a price.
func (m *market) sell(c *testClient, price int32) []string {
	return m.do(c, 2, int32(4), int32(4000000), int16(1), int16(10), price)
}

func TestMTSSellingAndBuying(t *testing.T) {
	t.Parallel()
	m := trading(t)
	no := mtsResultCodePacket(0x1E, 0x4F)
	m.says("no such inventory", m.do(m.a, 2, int32(9)), no)
	m.says("too cheap", m.sell(m.a, 109), no)
	m.says("another item", m.do(m.a, 2, int32(4), int32(4000001), int16(1), int16(1), int32(500)), no)
	m.says("more than there is", m.do(m.a, 2, int32(4), int32(4000000), int16(1), int16(101), int32(500)), no)
	if m.etc(trader) != 100 || m.meso(trader) != 5_000_000 {
		t.Fatal("a refused sale took something")
	}

	m.sell(m.a, 1000)
	if m.etc(trader) != 90 || m.meso(trader) != 5_000_000-mtsListingFee {
		t.Errorf("listing left %d items, %d mesos", m.etc(trader), m.meso(trader))
	}
	if it, ok := m.listing(1); !ok || it.Price != 1000 || it.Seller != trader || it.Item.Quantity != 10 {
		t.Fatalf("listing %+v", it)
	}
	// into the other's cart and out
	m.says("own cart", m.do(m.a, 9, int32(1)), mtsResultPacket(0x2A))
	m.says("cart", m.do(m.b, 9, int32(1)), mtsResultPacket(0x29))
	m.says("cart twice", m.do(m.b, 9, int32(1)), mtsResultPacket(0x2A))
	m.says("cart removal", m.do(m.b, 10, int32(1)), mtsResultPacket(0x2B))
	if got := m.do(m.b, 5, int32(mtsTabForSale), int32(0), int32(0)); len(got) != 1 {
		t.Error("browsing", got)
	}
	if got := m.do(m.b, 6, int32(mtsTabForSale), int32(0), int32(0), "Trader"); len(got) != 1 {
		t.Error("searching", got)
	}

	m.says("buying one's own", m.do(m.a, 16, int32(1)), mtsFailBuyPacket())
	m.says("buying", m.do(m.b, 16, int32(1)), mtsResultPacket(0x33))
	if got := m.cash(); got != [2]int32{101_000, 100_000 - 1000 - mtsFee(1000)} {
		t.Errorf("cash %v", got)
	}
	m.says("take another's", m.do(m.a, 8, int32(1)), mtsResultPacket(0x28))
	m.do(m.b, 8, int32(1))
	if _, ok := m.listing(1); ok || m.etc(other) != 110 {
		t.Errorf("not taken home: %d", m.etc(other))
	}

	// cancelling returns the item to the transfer inventory
	m.sell(m.a, 2000)
	m.says("cancel another's", m.do(m.b, 7, int32(2)), mtsResultPacket(0x26))
	m.says("cancel", m.do(m.a, 7, int32(2)), mtsResultPacket(0x25))
	m.do(m.a, 8, int32(2))
	if m.etc(trader) != 90 {
		t.Errorf("after cancelling %d", m.etc(trader))
	}
}

func TestMTSAuction(t *testing.T) {
	t.Parallel()
	m := trading(t)
	// auction: price, buy now, increment, hours
	m.do(m.a, 18, int32(4), int32(4000000), int16(1), int16(5), int32(1000), int32(9000), int32(0), int32(30))
	it, ok := m.listing(1)
	if !ok || it.Tab != mtsTabAuction || it.BidIncre != 100 || it.Ends != testNow.UnixMilli()+30*60*60*1000 {
		t.Fatalf("auction %+v", it)
	}
	m.says("under the price", m.do(m.b, 19, int32(1), int32(999)), mtsFailBuyPacket())
	m.says("more than there is", m.do(m.b, 19, int32(1), int32(200_000)), mtsFailBuyPacket())
	m.says("own auction", m.do(m.a, 19, int32(1), int32(2000)), mtsFailBuyPacket())
	m.says("bid", m.do(m.b, 19, int32(1), int32(2000)), mtsResultPacket(0x33))
	m.says("twice running", m.do(m.b, 19, int32(1), int32(3000)), mtsResultPacket(0x3C))
	m.says("cancel with bids", m.do(m.a, 7, int32(1)), mtsResultPacket(0x26))
	if got := m.cash(); got != [2]int32{100_000, 100_000 - 2000 - mtsFee(2000)} {
		t.Errorf("cash after the bid %v", got)
	}
	// buying at once gives the bidder's money back
	m.says("buy now", m.do(m.b, 20, int32(1)), mtsResultPacket(0x33))
	if got := m.cash(); got != [2]int32{109_000, 100_000 - 9000 - mtsFee(9000)} {
		t.Errorf("cash after buying %v", got)
	}
	m.says("sold already", m.do(m.b, 20, int32(1)), mtsFailBuyPacket())
}

func TestMTSWanted(t *testing.T) {
	t.Parallel()
	m := trading(t)
	ask := func(price int32) []string { return m.do(m.a, 4, int32(4000000), price, int16(10), "please") }
	m.says("too cheap", ask(5), mtsResultPacket(0x38))
	m.says("too dear", ask(500_000), mtsResultPacket(0x38))
	m.says("asking", ask(3000), mtsResultPacket(0x37))
	hold := 3000 + mtsFee(3000)
	if got := m.cash(); got[0] != 100_000-hold {
		t.Fatalf("held: %v", got)
	}
	offer := func(c *testClient, quantity int16) []string {
		return m.do(c, 3, int32(1), int32(4), int16(1), quantity)
	}
	m.says("own request", offer(m.a, 10), mtsResultPacket(0x20))
	m.says("too few", offer(m.b, 9), mtsResultPacket(0x20))
	m.says("offer", offer(m.b, 10), mtsResultPacket(0x1F))
	offer(m.b, 10)
	if m.etc(other) != 80 {
		t.Errorf("offered: %d left", m.etc(other))
	}
	m.says("another's offers", m.do(m.b, 11, int32(1)), mtsResultPacket(0x2E))
	if got := m.do(m.a, 11, int32(1)); len(got) != 1 {
		t.Error("offers", got)
	}
	m.says("accept another's", m.do(m.b, 12, int32(2)), mtsResultPacket(0x36))
	m.says("accept", m.do(m.a, 12, int32(2)), mtsResultPacket(0x35))
	// the offerer is paid, the other offer goes back, and the request is gone
	if got := m.cash(); got != [2]int32{100_000 - hold, 103_000} {
		t.Errorf("cash %v", got)
	}
	bought, _ := m.listing(2)
	returned, _ := m.listing(3)
	if _, ok := m.listing(1); ok || bought.Seller != trader || bought.Transfer != 1 || returned.Seller != other || returned.Transfer != 1 {
		t.Errorf("bought %+v returned %+v", bought, returned)
	}
	m.says("accept twice", m.do(m.a, 12, int32(2)), mtsResultPacket(0x36))

	// cancelling a request gives back what was held
	ask(1000)
	m.says("cancel another's", m.do(m.b, 13, int32(4)), mtsResultPacket(0x32))
	m.says("cancel", m.do(m.a, 13, int32(4)), mtsResultPacket(0x31))
	if got := m.cash(); got[0] != 100_000-hold {
		t.Errorf("after cancelling %v", got)
	}
}
