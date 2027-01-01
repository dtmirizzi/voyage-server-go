package channel

import (
	"context"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The cash shop, the MTS and trades, on the live server.

func (f *fakeStore) LoadPet(_ context.Context, it *character.Item) (*Pet, error) {
	return &Pet{ID: it.PetID, ItemID: it.ItemID, Name: "Kitty", Level: 1, Fullness: 100}, nil
}

func do[T any](s *shop, f func(*Player) T) T { return inspectPlayer(s.t, s.ts, shopper, f) }

func (s *shop) offer(e cashCatalogEntry) {
	economyOf(s.ts.Server).getCatalog(s.ts.Server).items[e.SN] = e
}

func (s *shop) lockerItems() []*character.Item {
	s.mem.mu.Lock()
	defer s.mem.mu.Unlock()
	return slices.Clone(s.mem.lockers[lockerKey(character.StoreCashExplorer, shopperAccount)])
}

func (s *shop) open() {
	do(s, func(p *Player) bool {
		srv := p.session.srv
		srv.cfg.ChannelAddr = func(string, int, int) (net.IP, int, error) { return net.IPv4(127, 0, 0, 1), 7575, nil }
		srv.mu.Lock()
		defer srv.mu.Unlock()
		srv.open[channelKey{p.session.world, p.session.channel}] = true
		return true
	})
}

func changesChannel(got [][]byte) bool { return findPacket(got, opcodes.Send_CHANGE_CHANNEL) != nil }

// Leaving the shop brings the client back to its channel with its buffs and diseases, which
// used to be a disconnect.
func TestLeavingTheShopComesBack(t *testing.T) {
	t.Parallel()
	for _, enter := range []opcodes.RecvOpcode{opcodes.Recv_ENTER_CASHSHOP, opcodes.Recv_ENTER_MTS} {
		ts, fs, mem := setupEconServer(t)
		mem.mu.Lock()
		mem.accounts[shopperAccount] = &accountEconomyInfo{Name: "buyer", CharSlots: 3}
		mem.mu.Unlock()
		mine := newEconPlayer(shopper, shopperAccount, "Buyer", 100000000, packet.Point{})
		c, _ := loginEconPlayer(t, ts, fs, mem, mine)
		other, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1502, 15002, "Watcher", 100000000, packet.Point{}))
		said(c)
		s := &shop{t, ts, mem, c}
		s.open()
		do(s, func(p *Player) bool {
			p.session.applyBuff(1001003, time.Hour, []statup{{buffWDef, 10}})
			p.session.giveDebuff(diseaseSlow, &MobSkill{ID: 126, Level: 1, Duration: time.Hour})
			return true
		})
		said(c)
		said(other)
		c.send(request(enter))
		c.receiveAll(quietPeriod)
		if got := said(other); !slices.Contains(got, wire(removePlayer(shopper))) {
			t.Errorf("%v: the others are not told: %v", enter, got)
		}
		onMap := func() (n int) {
			ts.mu.Lock()
			defer ts.mu.Unlock()
			ts.onField(fieldKey{0, 1, 100000000, 0}, func(*member, *view) { n++ })
			return n
		}
		if n := onMap(); n != 1 {
			t.Errorf("%v: %d on the map", enter, n)
		}
		if n := do(s, func(p *Player) int { return len(p.buffs) }); n != 0 {
			t.Errorf("%v: %d buffs in the shop", enter, n)
		}
		c.send(request(opcodes.Recv_CHANGE_MAP))
		got, _ := c.receiveAll(quietPeriod)
		if !changesChannel(got) {
			t.Fatalf("%v: no way back: %v", enter, hexes(got))
		}
		waitFor(t, func() bool { return ts.playerCount() == 1 })
		ts.handoff.Put("127.0.0.1", testHWID)
		back := dial(t, ts.addr)
		back.send(loggedInRequest(shopper))
		back.receiveAll(quietPeriod)
		waitFor(t, func() bool { return ts.playerCount() == 2 })
		type state struct{ buffs, diseases int }
		have := do(s, func(p *Player) state { return state{len(p.buffs), len(p.diseases)} })
		// the fake store keeps no diseases
		if have.buffs != 1 {
			t.Errorf("%v: came back with %+v", enter, have)
		}
	}
}

func TestShopRefusals(t *testing.T) {
	t.Parallel()
	ts, fs, mem := setupEconServer(t, 105050101)
	c, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(shopper, shopperAccount, "Buyer", 105050101, packet.Point{}))
	said(c)
	notice := wire(chat.ServerNotice(chat.NoticePinkText, dungeonForbids))
	if got := sends(c, request(opcodes.Recv_ENTER_CASHSHOP)); !slices.Contains(got, notice) {
		t.Errorf("cash shop from a mini-dungeon: %v", got)
	}
	if got := sends(c, request(opcodes.Recv_ENTER_MTS)); !slices.Contains(got, wire(blockedServer(3))) {
		t.Errorf("MTS from a mini-dungeon: %v", got)
	}
	if got := sends(c, req(opcodes.Recv_CHANGE_CHANNEL, int8(1))); !slices.Contains(got, notice) {
		t.Errorf("channel change from a mini-dungeon: %v", got)
	}
	// outside of the shop its operations only get the cash
	if got := sends(c, req(opcodes.Recv_CASHSHOP_OPERATION, int8(csOpBuy), int8(0), int32(1), int32(1))); len(got) != 1 {
		t.Errorf("buying outside of the shop: %v", got)
	}
}

// A pet bought in the shop can be taken out of the locker and let out.
func TestBoughtPetCanBeSummoned(t *testing.T) {
	t.Parallel()
	s := shopping(t)
	s.offer(cashCatalogEntry{SN: 40, ItemID: 5000000, Count: 1, Price: 100, Period: 90, OnSale: true})
	s.do(csOpBuy, int8(0), int32(cashNXCredit), int32(40))
	bought := s.lockerItems()
	if len(bought) != 1 || bought[0].PetID != 77 { // fakeStore.CreatePet
		t.Fatalf("bought %+v", bought)
	}
	if bought[0].Flag&character.FlagKarmaUse != 0 {
		t.Error("a pet may be traded")
	}
	s.do(csOpTakeFromCS, int64(77))
	slot := do(s, func(p *Player) int16 { return p.Char.Inventory(character.InventoryCash).FindByID(5000000).Position })
	got := sends(s.c, req(opcodes.Recv_SPAWN_PET, int32(0), int8(slot), int8(0), int8(0)))
	if out := do(s, func(p *Player) bool { return p.Pets[0] != nil && p.Pets[0].ID == 77 }); !out {
		t.Fatalf("the pet stays in: %v", got)
	}
	// and not go back into the shop while it is out
	s.do(csOpPutIntoCS, int64(77), int8(5))
	if len(s.lockerItems()) != 0 {
		t.Error("put a summoned pet into the locker")
	}
}

func TestCashItemLifeAndRules(t *testing.T) {
	t.Parallel()
	s := shopping(t)
	s.offer(cashCatalogEntry{SN: 41, ItemID: expCoupon2x4h, Count: 1, Price: 1, Period: 1, OnSale: true})
	s.offer(cashCatalogEntry{SN: 42, ItemID: expCoupon3x2h, Count: 1, Price: 1, Period: 1, OnSale: true})
	s.offer(cashCatalogEntry{SN: 43, ItemID: 5000000 + 100000, Count: 1, Price: 1, OnSale: true})
	s.offer(cashCatalogEntry{SN: 44, ItemID: 5430001, Count: 1, Price: 1, OnSale: true})
	for _, sn := range []int32{41, 42, 43} {
		s.do(csOpBuy, int8(0), int32(cashNXCredit), sn)
	}
	got := s.lockerItems()
	if len(got) != 3 {
		t.Fatalf("locker %v", got)
	}
	for i, life := range []time.Duration{4 * time.Hour, 2 * time.Hour, 90 * 24 * time.Hour} {
		if want := testNow.Add(life).UnixMilli(); got[i].Expiration != want {
			t.Errorf("item %d runs out at %d, want %d", got[i].ItemID, got[i].Expiration, want)
		}
		if got[i].Flag&character.FlagKarmaUse == 0 {
			t.Errorf("item %d has no karma", got[i].ItemID)
		}
	}
	// a Maple Life needs level 30
	do(s, func(p *Player) bool { p.Char.Level = 29; return true })
	s.do(csOpBuy, int8(0), int32(cashNXCredit), int32(44))
	// a gift needs words, of at most 73 bytes
	s.do(csOpGift, int32(19980315), int32(1), "Friend", "")
	s.do(csOpGift, int32(19980315), int32(1), "Friend", string(make([]byte, 74)))
	if len(s.lockerItems()) != 3 || s.cash() != [3]int32{9997, 10000, 10000} {
		t.Errorf("bought %d, cash %v", len(s.lockerItems()), s.cash())
	}
}

// inTrade is two characters in a trade.
func inTrade(t *testing.T) *room {
	t.Helper()
	r := freeMarket(t)
	r.start()
	return r
}

func (r *room) start() {
	r.t.Helper()
	r.do(r.a, piCreate, int8(3))
	r.do(r.a, piInvite, int32(visitor))
	said(r.b)
	r.do(r.b, piVisit, int32(0))
	said(r.a)
}

func (r *room) set(id int32, f func(*Player)) {
	r.t.Helper()
	inspectPlayer(r.t, r.ts, id, func(p *Player) bool { f(p); return true })
}

// trade has both confirm, and returns what each then hears.
func (r *room) trade() (a, b []string) {
	r.t.Helper()
	r.do(r.a, piConfirm)
	said(r.b)
	b = r.do(r.b, piConfirm)
	return said(r.a), b
}

func (r *room) offerEtc(quantity int16) {
	r.t.Helper()
	r.do(r.a, piSetItems, int8(4), int16(1), quantity, int8(1))
	said(r.b)
}

func pink(text string) *packet.Writer { return chat.ServerNotice(chat.NoticePinkText, text) }

// Nothing is lost to a full inventory.
func TestTradeWithoutRoom(t *testing.T) {
	t.Parallel()
	r := inTrade(t)
	r.set(visitor, func(p *Player) {
		etc := p.Char.Inventory(character.InventoryEtc)
		etc.SetSlotLimit(1) // full of its 100 of the same, which stack no higher
	})
	r.offerEtc(10)
	a, b := r.trade()
	r.says("mine", a, tradeResultPacket(0, tradeUnsuccessful))
	r.says("mine", a, pink("Partner does not have enough inventory space to complete the trade."))
	r.says("theirs", b, tradeResultPacket(1, tradeUnsuccessful))
	r.says("theirs", b, pink("There is not enough inventory space to complete the trade."))
	if r.etc(keeper) != 100 || r.etc(visitor) != 100 {
		t.Errorf("items %d and %d", r.etc(keeper), r.etc(visitor))
	}

	r.start()
	r.set(visitor, func(p *Player) { p.Char.Meso = 1<<31 - 10 })
	r.do(r.a, piSetMeso, int32(1000))
	a, _ = r.trade()
	r.says("meso", a, pink("Partner does not have enough meso inventory space to complete the trade."))
	if r.meso(keeper) != 5_000_000 || r.meso(visitor) != 1<<31-10 {
		t.Errorf("mesos %d and %d", r.meso(keeper), r.meso(visitor))
	}
}

func TestTradeUnderLevelFifteen(t *testing.T) {
	t.Parallel()
	r := freeMarket(t)
	r.set(visitor, func(p *Player) { p.Char.Level = 14 })
	give := func(mesos int32) []string {
		r.start()
		r.do(r.a, piSetMeso, mesos)
		_, b := r.trade()
		return b
	}
	r.says("within", give(900_000), tradeResultPacket(1, tradeSuccessful))
	got := give(200_000)
	r.says("over", got, tradeResultPacket(1, tradeNoResponse))
	r.says("told", got, chat.ServerNotice(chat.NoticePopup, "Characters under level 15 may not trade more than 1 million mesos per day."))
	if r.meso(keeper) != 4_100_000 || r.meso(visitor) != 5_000_000+900_000-tradeFee(900_000) {
		t.Errorf("mesos %d and %d", r.meso(keeper), r.meso(visitor))
	}
}

func TestTradeKarmaRefusalsAndWarp(t *testing.T) {
	t.Parallel()
	r := inTrade(t)
	r.set(keeper, func(p *Player) {
		etc := p.Char.Inventory(character.InventoryEtc)
		karma := character.NewItem(4000001, 2, 1)
		karma.Flag = character.FlagKarmaUse
		etc.AddItemFromDB(karma)
		sealed := character.NewItem(4000002, 3, 1)
		sealed.Flag = character.FlagUntradeable
		etc.AddItemFromDB(sealed)
	})
	popup := func(text string) *packet.Writer { return chat.ServerNotice(chat.NoticePopup, text) }
	r.says("sealed", r.do(r.a, piSetItems, int8(4), int16(3), int16(1), int8(1)), popup("That item is untradeable."))
	r.says("too many", r.do(r.a, piSetItems, int8(4), int16(1), int16(101), int8(1)), popup("You don't have enough quantity of the item."))
	r.says("nothing", r.do(r.a, piSetItems, int8(4), int16(9), int16(1), int8(1)), popup("Invalid item description."))
	r.do(r.a, piSetItems, int8(4), int16(2), int16(1), int8(1))
	said(r.b)
	a, b := r.trade()
	r.says("done", a, tradeResultPacket(0, tradeSuccessful))
	r.says("done", b, tradeResultPacket(1, tradeSuccessful))
	flag := inspectPlayer(t, r.ts, visitor, func(p *Player) int16 { return p.Char.Inventory(character.InventoryEtc).FindByID(4000001).Flag })
	if flag != character.FlagUntradeable {
		t.Errorf("flag %d", flag)
	}

	// a warp ends a trade, which gives everything back
	r.start()
	r.offerEtc(10)
	r.set(keeper, func(p *Player) {
		if err := p.session.changeMap(100000000, randomSpawnPoint); err != nil {
			t.Error(err)
		}
	})
	r.says("warped", said(r.b), tradeResultPacket(1, tradeAnotherMap))
	if r.etc(keeper) != 100 {
		t.Errorf("after the warp %d items", r.etc(keeper))
	}
}

// What one put in comes back though its partner is gone, and so does that of one who goes.
func TestTradePartnerGone(t *testing.T) {
	t.Parallel()
	r := inTrade(t)
	r.offerEtc(10)
	r.do(r.a, piConfirm)
	r.b.conn.Close()
	waitFor(t, func() bool { return r.ts.playerCount() == 1 })
	r.says("told", said(r.a), tradeResultPacket(0, tradePartnerCancel))
	if r.etc(keeper) != 100 {
		t.Errorf("%d items", r.etc(keeper))
	}
}

func TestGameMasterMayNotTrade(t *testing.T) {
	t.Parallel()
	r := freeMarket(t)
	ts := r.ts
	ts.mu.Lock()
	ts.player(0, keeper).gmLevel.Store(3)
	ts.mu.Unlock()
	r.set(keeper, func(p *Player) { p.Char.GMLevel = 3 })
	r.do(r.a, piCreate, int8(3))
	got := r.do(r.a, piInvite, int32(visitor))
	r.says("refused", got, pink("You cannot trade with non-GM characters."))
	if locked(r, func() int { return len(r.hub.trades) }) != 0 {
		t.Error("the trade stays")
	}
}

func TestMasteryRaisesStackSize(t *testing.T) {
	t.Parallel()
	r := freeMarket(t)
	got := inspectPlayer(t, r.ts, keeper, func(p *Player) [3]int16 {
		p.Char.Job = character.Job(410)
		p.Char.Skills.Change(4100000, character.Skill{Level: 20})
		return [3]int16{p.session.slotMax(2070000), p.session.slotMax(2330000), p.session.slotMax(2000000)}
	})
	if got != [3]int16{300, 100, 100} {
		t.Errorf("slot max %v", got)
	}
}

// Nothing brings one who is in the shop onto a map.
func TestNoWarpFromTheShop(t *testing.T) {
	t.Parallel()
	s := shopping(t)
	got := do(s, func(p *Player) int32 {
		if err := p.session.changeMap(910000001, randomSpawnPoint); err != nil {
			t.Error(err)
		}
		return p.Map.ID()
	})
	if got != 100000000 {
		t.Errorf("on map %d", got)
	}
}
