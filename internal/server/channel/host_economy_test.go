package channel

import (
	"context"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// newTestNPCTalk returns an npcTalk for a fake player on a test server.
func newTestNPCTalk(t *testing.T) (*npcTalk, *fakeStore, *memEconomyStore) {
	t.Helper()
	fs := newFakeStore()
	ts := startServer(t, fs, fakeMaps{100000000: {0: {X: 0, Y: 0}}}, fakeData{}, nil)
	hub := economyOf(ts.Server)
	mem := hub.store.(*memEconomyStore)

	c := character.New()
	c.ID, c.AccountID, c.Name = 1, 1001, "Test"
	c.Level = 50
	c.MapID, c.SpawnPoint = 100000000, 0
	c.JailExpiration = testNow.UnixMilli() + 60000 // jailed for 60 seconds

	p := NewPlayer(c)
	p.Map = fakeMap{id: 100000000}
	p.Position = packet.Point{}

	s := &session{srv: ts.Server, player: p, out: make(chan []byte, 100), log: discard}
	p.session = s
	p.member = newMember(p)
	ts.publish(p)

	talk := s.npcTalk()
	t.Cleanup(s.endNPCTalk)
	return talk, fs, mem
}

func TestHasMerchantItems(t *testing.T) {
	talk, _, mem := newTestNPCTalk(t)

	// No merchant items or mesos.
	if talk.HasMerchantItems() {
		t.Error("HasMerchantItems() = true, want false (no items, no mesos)")
	}

	// Add merchant mesos.
	talk.p.Char.MerchantMesos = 1000
	if !talk.HasMerchantItems() {
		t.Error("HasMerchantItems() = false, want true (has mesos)")
	}
	talk.p.Char.MerchantMesos = 0

	// Add merchant items via the economy store.
	ctx := context.Background()
	it := character.NewItem(2000000, 0, 1)
	if err := mem.SaveMerchantItems(ctx, talk.p.Char.ID, []merchantItemRow{{Item: it, Bundles: 1}}); err != nil {
		t.Fatal(err)
	}
	if !talk.HasMerchantItems() {
		t.Error("HasMerchantItems() = false, want true (has items)")
	}
}

func TestShowFredrick(t *testing.T) {
	talk, _, mem := newTestNPCTalk(t)

	talk.p.Char.MerchantMesos = 5000
	ctx := context.Background()
	it := character.NewItem(2000000, 0, 1)
	if err := mem.SaveMerchantItems(ctx, talk.p.Char.ID, []merchantItemRow{{Item: it, Bundles: 1}}); err != nil {
		t.Fatal(err)
	}

	// ShowFredrick sends a packet; verify it doesn't panic.
	talk.ShowFredrick()

	// Check that a packet was sent.
	select {
	case <-talk.s.out:
		// Packet was sent.
	default:
		t.Error("ShowFredrick did not send a packet")
	}
}

func TestCashAndGainCash(t *testing.T) {
	talk, _, mem := newTestNPCTalk(t)

	// Set up account economy data in the memory store.
	ctx := context.Background()
	if err := mem.ModifyCash(ctx, talk.p.Char.AccountID, cashNXCredit, 1000); err != nil {
		t.Fatal(err)
	}
	if err := mem.ModifyCash(ctx, talk.p.Char.AccountID, cashMaplePoint, 500); err != nil {
		t.Fatal(err)
	}
	if err := mem.ModifyCash(ctx, talk.p.Char.AccountID, cashNXPrepaid, 200); err != nil {
		t.Fatal(err)
	}

	// Cash should return the correct balances.
	if got := talk.Cash(cashNXCredit); got != 1000 {
		t.Errorf("Cash(NXCredit) = %d, want 1000", got)
	}
	if got := talk.Cash(cashMaplePoint); got != 500 {
		t.Errorf("Cash(MaplePoint) = %d, want 500", got)
	}
	if got := talk.Cash(cashNXPrepaid); got != 200 {
		t.Errorf("Cash(NXPrepaid) = %d, want 200", got)
	}
	if got := talk.Cash(999); got != 0 {
		t.Errorf("Cash(unknown) = %d, want 0", got)
	}

	// GainCash should add to the balance.
	talk.GainCash(cashNXCredit, 100)
	if got := talk.Cash(cashNXCredit); got != 1100 {
		t.Errorf("Cash(NXCredit) after GainCash = %d, want 1100", got)
	}

	// Verify the store was updated.
	acct, err := mem.AccountEconomy(ctx, talk.p.Char.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	if acct.NXCredit != 1100 {
		t.Errorf("store NXCredit = %d, want 1100", acct.NXCredit)
	}
}

func TestJailTimeLeft(t *testing.T) {
	talk, _, _ := newTestNPCTalk(t)

	// JailExpiration is 60 seconds from testNow.
	left := talk.JailTimeLeft()
	if left <= 0 || left > 60000 {
		t.Errorf("JailTimeLeft() = %d, want between 1 and 60000", left)
	}

	// Set jail in the past (free).
	talk.p.Char.JailExpiration = testNow.UnixMilli() - 1000
	if left := talk.JailTimeLeft(); left >= 0 {
		t.Errorf("JailTimeLeft() = %d, want negative (free)", left)
	}
}

func TestNPCCooldown(t *testing.T) {
	talk, _, _ := newTestNPCTalk(t)

	// Set a cooldown and verify it's returned.
	now := testNow
	talk.cooldown = now
	if got := talk.NPCCooldown(); got != now.UnixMilli() {
		t.Errorf("NPCCooldown() = %d, want %d", got, now.UnixMilli())
	}
}

func TestMarketPortalID(t *testing.T) {
	talk, _, _ := newTestNPCTalk(t)

	// Non-existent map returns 0.
	if id := talk.MarketPortalID(999999999); id != 0 {
		t.Errorf("MarketPortalID(999999999) = %d, want 0", id)
	}
}

// TestHostInterfaceAssertions verifies that npcTalk satisfies all the economy interfaces.
func TestHostInterfaceAssertions(t *testing.T) {
	var talk *npcTalk

	// These should compile; if they don't, the interface is not satisfied.
	var _ script.Shopper = talk
	var _ script.Merchant = talk
	var _ script.MerchantOwner = talk
	var _ script.CashHolder = talk
	var _ script.StorageHost = talk
	var _ script.LeafLogger = talk
}
