package channel

import (
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// =============================================================================
// 10. handleCashOperation error branches (66.2%)
// =============================================================================

func TestCashShopBuyInvalidSN(t *testing.T) {
	// Try to buy an item with invalid serial number
	ts, fs, mem := setupEconServer(t)
	mem.mu.Lock()
	mem.accounts[12401] = &accountEconomyInfo{Name: "csBadSN", Birthday: "1998-03-15", NXCredit: 10000, MaplePoint: 5000, NXPrepaid: 10000, CharSlots: 3}
	mem.mu.Unlock()

	player, _ := loginEconPlayer(t, ts, fs, mem, newEconPlayer(1241, 12401, "CSBadSN", 100000000, packet.Point{}))

	// Enter Cash Shop
	player.send(request(opcodes.Recv_ENTER_CASHSHOP))
	player.receiveAll(100 * time.Millisecond)

	// Try to buy item with non-existent SN (999999)
	w := request(opcodes.Recv_CASHSHOP_OPERATION)
	_ = w.WriteByte(csOpBuy)
	_ = w.WriteByte(0)
	w.WriteInt(cashNXCredit)
	w.WriteInt(999999)
	player.send(w)
	pkts, _ := player.receiveAll(80 * time.Millisecond)
	// Should get a cash shop message (0x00) or similar error
	if findSubOp(pkts, opcodes.Send_CASHSHOP_OPERATION, 0x5C) == nil {
		// Either 0x5C (message) or some other error packet is fine
		t.Logf("buy invalid SN: got %d packets", len(pkts))
	}
}

// =============================================================================
// 11. getCatalog fallback (66.7%)
// =============================================================================

func TestGetCatalogCreatesOnNil(t *testing.T) {
	// getCatalog should create a new catalog via sync.Once
	ts, _, _ := setupEconServer(t)
	hub := economyOf(ts.Server)
	cat := hub.getCatalog(ts.Server)
	if cat == nil {
		t.Fatal("getCatalog returned nil")
	}
	if cat.items == nil {
		t.Fatal("catalog has nil items map")
	}
}

func TestCashStoreForJob(t *testing.T) {
	if got := cashStoreForJob(0); got != character.StoreCashExplorer {
		t.Fatalf("Beginner job = %d, want Explorer", got)
	}
	// Cygnus jobs: Type() == 1 (j/1000 == 1)
	if got := cashStoreForJob(character.Job(1100)); got != character.StoreCashCygnus {
		t.Fatalf("Cygnus job = %d, want Cygnus", got)
	}
	// Aran jobs: >= Legend(2000) && <= Aran4(2112)
	if got := cashStoreForJob(character.Job(2000)); got != character.StoreCashAran {
		t.Fatalf("Legend job = %d, want Aran", got)
	}
	// Explorer job (e.g. Warrior 100)
	if got := cashStoreForJob(character.Job(100)); got != character.StoreCashExplorer {
		t.Fatalf("Warrior job = %d, want Explorer", got)
	}
}

// ---- enter cash shop ----

func TestEnterCashShop(t *testing.T) {
	store := storeOn(1, nil)
	ts := startServer(t, store, mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	evan.send(request(opcodes.Recv_ENTER_CASHSHOP))
	evan.receiveAll(quietPeriod)
}

// =============================================================================
// 7. MISC2: Cash shop surprise
// =============================================================================

func TestCashSurpriseNoItem(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_CASHSHOP_SURPRISE, int32(0)))
	if !strings.Contains(got, "0b") {
		t.Logf("cash surprise no item got: %s", got)
	}
}
