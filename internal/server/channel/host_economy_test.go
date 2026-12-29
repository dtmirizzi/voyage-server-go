package channel

import (
	"context"
	"encoding/hex"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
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

	// A merchant that sells writes its mesos to the store, not to the character.
	if err := mem.SetMerchantMesos(context.Background(), talk.p.Char.ID, 1000); err != nil {
		t.Fatal(err)
	}
	if !talk.HasMerchantItems() {
		t.Error("HasMerchantItems() = false, want true (has mesos)")
	}
	if err := mem.SetMerchantMesos(context.Background(), talk.p.Char.ID, 0); err != nil {
		t.Fatal(err)
	}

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

// keptSince is a store where Fredrick has had the things of everyone since a time.
type keptSince struct {
	economyStore
	since time.Time
}

func (k keptSince) FredrickSince(context.Context, int32) (time.Time, bool, error) {
	return k.since, true, nil
}

// Fredrick takes a percent of the mesos for each day, as getMerchantNetMeso does.
func TestShowFredrick(t *testing.T) {
	talk, _, mem := newTestNPCTalk(t)
	if err := mem.SetMerchantMesos(context.Background(), talk.p.Char.ID, 5000); err != nil {
		t.Fatal(err)
	}
	for days, want := range map[int]int32{0: 5000, 10: 4500, 200: 0} {
		economyOf(talk.s.srv).store = keptSince{mem, talk.s.srv.now().Add(-time.Duration(days) * 24 * time.Hour)}
		talk.ShowFredrick()
		// FREDRICK 0x23, Fredrick, 32272, 5 zeroes, mesos, no mesos byte, no items, 3 zeroes
		wantPacket := "23" + le32(9030000) + le32(32272) + "0000000000" + le32(want) + "0000" + "000000"
		if got := hex.EncodeToString(<-talk.s.out); got[4:] != wantPacket {
			t.Errorf("after %d days: %s, want ..%s", days, got, wantPacket)
		}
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
	talk.reacting = true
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
	if got := talk.NPCCooldown(); got != 0 { // never talked to one
		t.Errorf("NPCCooldown() = %d, want 0", got)
	}
	talk.cooldown = now
	if got := talk.NPCCooldown(); got != now.UnixMilli() {
		t.Errorf("NPCCooldown() = %d, want %d", got, now.UnixMilli())
	}
}
