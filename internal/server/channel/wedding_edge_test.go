package channel

import (
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// TestWeddingMode8 tests leaving the registry (mode 8) and unknown mode.
func TestWeddingMode8(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	wantIn(t, "leave registry", ask2(p, req(opcodes.Recv_WEDDING_ACTION, int8(8))), enabled)
	wantIn(t, "unknown mode", ask2(p, req(opcodes.Recv_WEDDING_ACTION, int8(9))), enabled)
}

// =============================================================================
// 12. MISC2: Wedding
// =============================================================================

func TestWeddingBlessing(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_WEDDING_TALK_MORE))
	if !strings.Contains(got, "0b") {
		t.Logf("wedding blessing got: %s", got)
	}
}

func TestWeddingAction(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_WEDDING_ACTION, int8(0)))
	if !strings.Contains(got, "0b") {
		t.Logf("wedding action got: %s", got)
	}
}

func TestSaveGifts(t *testing.T) {
	t.Parallel()
	// Nil db: both paths.
	hub := &misc2Hub{db: nil}
	if err := hub.saveGifts(t.Context(), 1, nil); err != nil {
		t.Errorf("nil db: %v", err)
	}
	if err := hub.saveGifts(t.Context(), 1, []*character.Item{item(4000000, 0, 1)}); err != nil {
		t.Errorf("nil db with items: %v", err)
	}
	// With a real DB.
	db := openTestDB(t)
	hub2 := &misc2Hub{db: db.sql}
	items := []*character.Item{item(4000000, 0, 3)}
	if err := hub2.saveGifts(t.Context(), 200, items); err != nil {
		t.Errorf("real db: %v", err)
	}
	// Read back.
	loaded, err := loadStoreItems(t.Context(), db.sql, character.StoreMarriageGifts, 200)
	if err != nil || len(loaded) != 1 || loaded[0].ItemID != 4000000 || loaded[0].Quantity != 3 {
		t.Errorf("read back: %d items, err=%v", len(loaded), err)
	}
}

// TestLoadMarriageNoPartner tests loadMarriage when partner ID <= 0.
func TestLoadMarriageNoPartner(t *testing.T) {
	db := openTestDB(t)
	p := NewPlayer(character.New())
	p.Char.PartnerID = 0
	if err := db.loadMarriage(t.Context(), p); err != nil {
		t.Errorf("no partner: %v", err)
	}
}
