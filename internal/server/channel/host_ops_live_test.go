package channel

import (
	"context"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

func (s *fakeStore) WorldCharacters(context.Context, int32, int) (int, int, error) { return 0, 1, nil }

func (s *fakeStore) RegisterWorldTransfer(_ context.Context, chr int32, from, to int, _ time.Duration) (bool, error) {
	s.note('w', chr, int32(from), int32(to))
	return true, nil
}

func (s *fakeStore) LoadRing(_ context.Context, id int32) (Ring, bool, error) {
	return Ring{ID: id, PartnerRingID: id + 1, PartnerName: "Friend"}, true, nil
}

// The quest item is bought with mesos, only when it is one.
func TestCashShopQuestItem(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) { p.Char.Meso = 1000 })
	p.change(t, 200, func(pl *Player) {
		hub := economyOf(pl.session.srv)
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hub.store = newMemEconomyStore()
	})
	cat := economyOf(p.Server).getCatalog(p.Server)
	cat.items[80000001] = cashCatalogEntry{SN: 80000001, ItemID: 4000000, Count: 1, Price: 70, OnSale: true}
	ask2(p, req(opcodes.Recv_ENTER_CASHSHOP))
	held := func() (n int, meso int32) {
		n = read(t, p.testServer, 200, func(pl *Player) int { return count(pl, 4000000) })
		return n, read(t, p.testServer, 200, func(pl *Player) int32 { return pl.Char.Meso })
	}
	buy := func(sn int32) string {
		return ask2(p, req(opcodes.Recv_CASHSHOP_OPERATION, int8(csOpBuyQuestItem), sn))
	}
	wantIn(t, "not a quest item", buy(1), wire(showCashShopMessagePacket(0xC0)))
	wantIn(t, "bought", buy(80000001), wire(showBoughtQuestItemPacket(4000000)))
	if n, meso := held(); n != 1 || meso != 930 {
		t.Errorf("%d held, %d mesos", n, meso)
	}
}

// A friendship ring goes to another player who is on and not in the cash shop.
func TestCashShopFriendshipRing(t *testing.T) {
	t.Parallel()
	s := shopping(t)
	cat := economyOf(s.ts.Server).getCatalog(s.ts.Server)
	cat.items[10] = cashCatalogEntry{SN: 10, ItemID: 1112800, Count: 1, Price: 200, OnSale: true}
	buy := func(birthday, sn int32, to string) []string {
		return s.do(csOpBuyFriendRing, birthday, int8(cashNXCredit), int8(0), int8(0), int8(0), sn, to, "friends")
	}
	s.refused("birthday", buy(19990101, 10, "Pal"), showCashShopMessagePacket(0xC4))
	s.refused("unknown", buy(19980315, 99, "Pal"), showCashShopMessagePacket(0xA5))
	s.refused("nobody", buy(19980315, 10, "Pal"), showCashShopMessagePacket(0xBE))

	fs := s.ts.store.(*fakeStore)
	pal, _ := loginEconPlayer(t, s.ts, fs, s.mem, newEconPlayer(777, 7770, "Pal", 100000000, packet.Point{}))
	got := buy(19980315, 10, "Pal")
	if s.cash() != [3]int32{9800, 10000, 10000} || !slices.Equal(s.locker(shopperAccount), []int32{1112800}) {
		t.Fatalf("cash %v, locker %v, %v", s.cash(), s.locker(shopperAccount), got)
	}
	s.mem.mu.Lock()
	gifts := len(s.mem.gifts[777])
	s.mem.mu.Unlock()
	rings := read(t, s.ts, shopper, func(p *Player) int { return len(p.FriendshipRings) + len(p.CrushRings) })
	if gifts != 1 || rings == 0 {
		t.Errorf("gifts %d, rings %d", gifts, rings)
	}
	said(pal)
}

// A move to another world is offered when there is one, and paid for with prepaid cash.
func TestCashShopWorldTransfer(t *testing.T) {
	t.Parallel()
	s := shopping(t)
	cat := economyOf(s.ts.Server).getCatalog(s.ts.Server)
	cat.items[worldTransferSN] = cashCatalogEntry{SN: worldTransferSN, ItemID: 5401000, Count: 1, Price: 1000, OnSale: true}
	two := config.Default()
	two.Server.Worlds = 2
	two.Worlds = append(two.Worlds, two.Worlds[0])
	worlds := world.FromConfig(two)
	if len(worlds) < 2 {
		t.Fatal("the shipped settings describe one world")
	}
	check := func() []string {
		return sends(s.c, req(opcodes.Recv_WORLD_TRANSFER, int32(0), int32(19980315)))
	}
	answer := func(code int) string { return wire(worldTransferRules(code, s.ts.Server)) }
	if got := check(); !slices.Contains(got, answer(9)) {
		t.Errorf("one world: %v", got)
	}
	s.ts.change(t, shopper, func(p *Player) {
		p.session.srv.cfg.Worlds = worlds
		p.Char.Level = 10
	})
	if got := check(); !slices.Contains(got, answer(2)) {
		t.Errorf("too young: %v", got)
	}
	s.ts.change(t, shopper, func(p *Player) { p.Char.Level, p.Char.GuildRank, p.Char.FamilyID = 30, 5, -1 })
	if got := check(); !slices.Contains(got, answer(0)) {
		t.Errorf("may move: %v", got)
	}
	move := func(to int32) []string { return s.do(csOpWorldTransfer, int32(worldTransferSN), to) }
	s.refused("this world", move(0), showCashShopMessagePacket(0xDC))
	s.refused("no such world", move(9), showCashShopMessagePacket(0))
	move(1)
	if s.cash() != [3]int32{10000, 10000, 9000} || !slices.Equal(s.locker(shopperAccount), []int32{5401000}) {
		t.Errorf("cash %v, locker %v", s.cash(), s.locker(shopperAccount))
	}
}

// What config.yaml turns off is not done.
func TestSwitchedOff(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	off := config.Default().Server
	off.UseDuey, off.UseItemSort, off.UseMTS, off.UseFamilySystem, off.UseStorageItemSort = false, false, false, false, false
	off.UseQuestRate = true
	p.change(t, 200, func(pl *Player) {
		pl.session.srv.cfg.Game = &off
		pl.Char.Level = 15
	})
	enable := wire(packet.NewOpcodeWriter(opcodes.Send_STAT_CHANGED))[:4]
	for name, op := range map[string]opcodes.RecvOpcode{
		"duey": opcodes.Recv_DUEY_ACTION, "sort": opcodes.Recv_ITEM_SORT, "merge": opcodes.Recv_ITEM_SORT2,
	} {
		if got := ask2(p, req(op, int8(0), int8(0), int8(0))); !strings.HasPrefix(got, enable) {
			t.Errorf("%s: %s", name, got)
		}
	}
	wantIn(t, "mts", ask2(p, req(opcodes.Recv_ENTER_MTS)), pkt(opcodes.Send_BLOCKED_SERVER, "03"))
	if got := ask2(p, req(opcodes.Recv_OPEN_FAMILY_PEDIGREE, "Evan")); got != "" {
		t.Errorf("family: %s", got)
	}
	p.change(t, 200, func(pl *Player) { pl.session.storage() })
	p.evan.receiveAll(quietPeriod)
	wantIn(t, "storage", ask2(p, req(opcodes.Recv_STORAGE, int8(6))), pkt(opcodes.Send_STORAGE, "12"))
}

// The stored items are stacked together and put in order.
func TestArrangeStored(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := make(chan []string, 1)
	p.change(t, 200, func(pl *Player) {
		var held []string
		for _, it := range pl.session.arrangeStored([]*character.Item{
			character.NewItem(4000000, 1, 3), character.NewItem(2000000, 2, 1), character.NewItem(4000000, 3, 4),
		}) {
			held = append(held, itoa(it.ItemID)+"x"+itoa(int32(it.Quantity)))
		}
		got <- held
	})
	if held := <-got; !slices.Equal(held, []string{"2000000x1", "4000000x7"}) {
		t.Errorf("arranged %v", held)
	}
}

// A shop is of the channel it was opened on, and a hired merchant of a channel that shuts
// down is closed: its owner gets back what was in it.
func TestShopsAndTheirChannel(t *testing.T) {
	t.Parallel()
	d := newDuo(t, fakeData{}, newMobMap(1), nil)
	hub := economyOf(d.Server)
	mem := newMemEconomyStore()
	d.change(t, 200, func(*Player) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hub.store = mem
		for _, m := range []*hiredMerchant{
			{objID: 9, at: channelKey{0, 1}, mapID: 1, ownerID: 200, ownerName: "Evan", open: true},
			{objID: 10, at: channelKey{0, 1}, mapID: 1, ownerID: 5555, ownerName: "Gone", open: true,
				items: []*shopItem{{item: character.NewItem(4000000, 1, 2), bundles: 3, price: 5}}},
			{objID: 11, at: channelKey{0, 2}, mapID: 1, ownerID: 6666, ownerName: "Other", open: true},
		} {
			hub.hiredMerchants[m.objID], hub.merchantByOwner[m.ownerID] = m, m
		}
	})
	d.closeMerchants(channelKey{0, 1})
	hub.mu.Lock()
	left := len(hub.hiredMerchants)
	_, other := hub.hiredMerchants[11]
	hub.mu.Unlock()
	if left != 1 || !other {
		t.Errorf("%d merchants are left", left)
	}
	rows, err := mem.LoadMerchantItems(t.Context(), 5555)
	if err != nil || len(rows) != 1 || rows[0].Bundles != 3 {
		t.Errorf("kept for the owner who is away: %+v, %v", rows, err)
	}
}

// New year cards nobody took are announced to their receivers.
func TestRemindOfNewYearCards(t *testing.T) {
	t.Parallel()
	d := newDuo(t, fakeData{}, newMobMap(1), nil)
	cards := fixedCards{{ID: 4, SenderName: "Spouse", ReceiverID: 200}, {ID: 5, SenderName: "Spouse", ReceiverID: 9999}}
	d.remindOfCards(t.Context(), cards, channelKey{0, 1})
	want := wire(newYearArrivedPacket(cards[0]))
	if got := said(d.evan); !slices.Equal(got, []string{want}) {
		t.Errorf("%v, want %s", got, want)
	}
}

type fixedCards []NewYearCard

func (c fixedCards) PendingNewYearCards(context.Context) ([]NewYearCard, error) { return c, nil }

// A player changes to another channel that the same server serves, and arrives there.
func TestChangeChannelBetweenServedChannels(t *testing.T) {
	t.Parallel()
	ts := startServer(t, newFakeStore(), testMaps, fakeData{}, func(srv *Server) {
		srv.cfg.ChannelAddr = func(string, int, int) (net.IP, int, error) { return net.IPv4(127, 0, 0, 1), 7576, nil }
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	second := world.FromConfig(config.Default())[0].Channel(2)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ts.Serve(ctx, second, ln) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	waitFor(t, func() bool {
		ts.mu.Lock()
		defer ts.mu.Unlock()
		return ts.open[channelKey{0, 2}]
	})

	c, _ := ts.enter(t, 20, 200)
	c.send(req(opcodes.Recv_CHANGE_CHANNEL, int8(1), int32(0)))
	got, _ := c.receiveAll(quietPeriod)
	if findPacket(got, opcodes.Send_CHANGE_CHANNEL) == nil {
		t.Fatalf("not told where channel 2 is: %v", hexes(got))
	}
	_ = c.conn.Close()
	waitFor(t, func() bool { return ts.playerCount() == 0 })

	there := dial(t, ln.Addr().String())
	there.send(loggedInRequest(200))
	got, closed := there.receiveAll(quietPeriod)
	if closed || findPacket(got, opcodes.Send_SET_FIELD) == nil {
		t.Fatalf("not in the world on channel 2: closed %v, %v", closed, hexes(got))
	}
	if m := ts.memberOf(t, 200); m.channel != 2 || second.PlayerCount() != 1 {
		t.Errorf("on channel %d, %d counted", m.channel, second.PlayerCount())
	}
}
