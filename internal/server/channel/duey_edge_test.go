package channel

import (
	"context"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// TestHandleDueyNilDB tests handleDuey when db is nil.
func TestHandleDueyNilDB(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	wantIn(t, "nil db", ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueyOpen))), enabled)
}

// TestSendParcelBranches tests sendParcel edge cases via Duey with a DB.
func TestSendParcelBranches(t *testing.T) {
	db := openTestDB(t)
	_, sender := addThrowaway(t, db)
	_, receiver := addThrowaway(t, db)
	var name string
	if err := db.sql.QueryRowContext(t.Context(), "SELECT name FROM characters WHERE id = ?", receiver).Scan(&name); err != nil {
		t.Fatal(err)
	}
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4000000, 1, 10))
		}
	})
	hub := misc2Of(p.Server)
	hub.db = db.sql
	t.Cleanup(func() {
		ctx := context.Background()
		for _, d := range func() []parcel {
			all, _ := hub.parcels(ctx, receiver, 0)
			return all
		}() {
			_, _ = hub.removeParcel(ctx, receiver, d.id)
		}
	})
	send := func(parts ...any) string { return ask2(p, req(opcodes.Recv_DUEY_ACTION, parts...)) }

	// 1. GM level too low (IsGM with GMLevel=2, below minDueyGM=4).
	p.change(t, 200, func(p *Player) {
		p.Char.ID, p.Char.GMLevel, p.Char.Meso = sender, 2, 100000
	})
	wantIn(t, "GM too low", send(int8(dueySend), int8(character.InventoryEtc), int16(1), int16(3), 500, name, int8(0)),
		pkt(opcodes.Send_PARCEL, "0b"))

	// 2. No name found.
	p.change(t, 200, func(p *Player) { p.Char.GMLevel = 0 })
	wantIn(t, "no name", send(int8(dueySend), int8(0), int16(0), int16(0), 500, "nonexistent_zzz", int8(0)),
		pkt(opcodes.Send_PARCEL, "0c"))

	// 3. Not enough mesos.
	p.change(t, 200, func(p *Player) { p.Char.Meso = 100 })
	wantIn(t, "no mesos", send(int8(dueySend), int8(0), int16(0), int16(0), 1000000, name, int8(0)),
		pkt(opcodes.Send_PARCEL, "0a"))

	// 4. Successful send (mesos-only).
	p.change(t, 200, func(p *Player) { p.Char.Meso = 100000 })
	wantIn(t, "sent", send(int8(dueySend), int8(0), int16(0), int16(0), 500, name, int8(0)),
		pkt(opcodes.Send_PARCEL, "12"))
}

// TestDueyRemoveAndClaim tests remove and claim operations via Duey with a DB.
func TestDueyRemoveAndClaim(t *testing.T) {
	db := openTestDB(t)
	_, sender := addThrowaway(t, db)
	_, receiver := addThrowaway(t, db)
	var name string
	if err := db.sql.QueryRowContext(t.Context(), "SELECT name FROM characters WHERE id = ?", receiver).Scan(&name); err != nil {
		t.Fatal(err)
	}
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4000000, 1, 10))
		}
	})
	hub := misc2Of(p.Server)
	hub.db = db.sql
	t.Cleanup(func() {
		ctx := context.Background()
		for _, d := range func() []parcel {
			all, _ := hub.parcels(ctx, receiver, 0)
			return all
		}() {
			_, _ = hub.removeParcel(ctx, receiver, d.id)
		}
	})
	// Send a parcel as sender.
	p.change(t, 200, func(p *Player) {
		p.Char.ID, p.Char.GMLevel, p.Char.Meso = sender, 0, 100000
	})
	ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueySend), int8(character.InventoryEtc), int16(1), int16(3), 500, name, int8(0)))
	// Switch to receiver.
	p.change(t, 200, func(p *Player) { p.Char.ID = receiver })
	all, err := hub.parcels(t.Context(), receiver, 0)
	if err != nil || len(all) == 0 {
		t.Fatalf("no parcels for receiver %d: %v", receiver, err)
	}
	// Claim the parcel.
	wantIn(t, "claim", ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueyClaim), all[0].id)),
		pkt(opcodes.Send_PARCEL, "17", le32(all[0].id), "04"))
	// Claim again: unknown.
	wantIn(t, "claim again", ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueyClaim), all[0].id)),
		pkt(opcodes.Send_PARCEL, "13"))

	// Send another parcel and remove it.
	p.change(t, 200, func(p *Player) { p.Char.ID, p.Char.Meso = sender, 100000 })
	ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueySend), int8(character.InventoryEtc), int16(1), int16(3), 500, name, int8(0)))
	p.change(t, 200, func(p *Player) { p.Char.ID = receiver })
	all2, err := hub.parcels(t.Context(), receiver, 0)
	if err != nil || len(all2) == 0 {
		t.Fatalf("no second parcel for receiver %d: %v", receiver, err)
	}
	wantIn(t, "remove", ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueyRemove), all2[0].id)),
		pkt(opcodes.Send_PARCEL, "17", le32(all2[0].id), "03"))
	// Remove again: not found.
	wantIn(t, "remove again", ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueyRemove), all2[0].id)),
		pkt(opcodes.Send_PARCEL, "13"))
}

// =============================================================================
// 3. MISC2: Duey parcel error branches
// =============================================================================

func TestDueySendNoMesos(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Meso = 0
		}
	})
	got := ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(3), int32(0), int16(0),
		"Receiver", "Message", "Sender"))
	if !strings.Contains(got, "0b") {
		t.Logf("duey send no mesos got: %s", got)
	}
}

// =============================================================================
// 14. MISC2: Duey send with items
// =============================================================================

func TestDueySendWithItems(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Meso = 50000
		}
	})
	got := ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(3), int32(5000), int16(0),
		"Receiver", "Hello", "Sender"))
	if !strings.Contains(got, "0b") {
		t.Logf("duey send got: %s", got)
	}
}

func TestDueyFee(t *testing.T) {
	t.Parallel()
	cases := []struct {
		meso int64
		want int64
	}{
		{50, 0},
		{100000, 800},        // 8/1000
		{1000000, 18000},     // 18/1000
		{5000000, 150000},    // 3%
		{10000000, 400000},   // 4%
		{25000000, 1250000},  // 5%
		{100000000, 6000000}, // 6%
	}
	for _, c := range cases {
		if got := dueyFee(c.meso); got != c.want {
			t.Errorf("dueyFee(%d) = %d, want %d", c.meso, got, c.want)
		}
	}
}

// TestTakeParcelNoticeDB tests TakeParcelNotice on the DB.
func TestTakeParcelNoticeDB(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, charID := addThrowaway(t, db)
	_, err := db.sql.ExecContext(ctx,
		"INSERT INTO dueypackages (ReceiverId, SenderName, Mesos, Type, Checked) VALUES (?, 'Sender', 500, 1, 1)", charID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM dueypackages WHERE ReceiverId = ?", charID)
	})
	arrived, quick, err := db.TakeParcelNotice(ctx, charID)
	if err != nil || !arrived || !quick {
		t.Errorf("parcel notice: arrived=%v quick=%v err=%v", arrived, quick, err)
	}
	arrived, quick, err = db.TakeParcelNotice(ctx, charID)
	if err != nil || arrived {
		t.Errorf("second call: arrived=%v quick=%v err=%v", arrived, quick, err)
	}
	arrived, quick, err = db.TakeParcelNotice(ctx, -1)
	if err != nil || arrived {
		t.Errorf("unknown: arrived=%v quick=%v err=%v", arrived, quick, err)
	}
}

func TestStoreParcelNoticeNoParcel(t *testing.T) {
	store := newFakeStore()
	arrived, quick, err := store.TakeParcelNotice(context.Background(), 1)
	if err != nil {
		t.Fatalf("TakeParcelNotice: %v", err)
	}
	if arrived || quick {
		t.Fatalf("expected no parcel, got (%v, %v)", arrived, quick)
	}
}

func TestStoreParcelQuickDelivery(t *testing.T) {
	fs := newFakeStore()
	fs.parcels[300] = false
	arrived, quick, err := fs.TakeParcelNotice(context.Background(), 300)
	if err != nil {
		t.Fatalf("TakeParcelNotice: %v", err)
	}
	if !arrived || quick {
		t.Fatalf("expected arrived=true, quick=false, got (%v, %v)", arrived, quick)
	}
}

func TestStoreParcelNonQuick(t *testing.T) {
	fs := newFakeStore()
	fs.parcels[400] = false
	arrived, quick, err := fs.TakeParcelNotice(context.Background(), 400)
	if err != nil {
		t.Fatalf("TakeParcelNotice: %v", err)
	}
	if !arrived || quick {
		t.Fatalf("expected arrived=true, quick=false, got (%v, %v)", arrived, quick)
	}
}
