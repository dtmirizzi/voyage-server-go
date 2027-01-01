package channel

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

func (s *transferStore) NameChangeHistory(_ context.Context, _ int32, _ time.Duration) (bool, bool, error) {
	return s.namePending, s.nameRecent, nil
}

func (s *transferStore) WorldTransferHistory(_ context.Context, _ int32, _ time.Duration) (bool, bool, error) {
	return s.worldPending, s.worldRecent, nil
}

// transferDuo is a duo whose server uses a *transferStore.
func transferDuo(t *testing.T, level int32, pending, recent bool) *duo {
	t.Helper()
	store := &transferStore{fakeStore: newFakeStore(), namePending: pending, nameRecent: recent}
	for id, load := range store.players {
		store.players[id] = func() *Player {
			p := load()
			p.Char.MapID, p.Char.SpawnPoint = 1, 0
			if p.Char.ID == 200 {
				p.Char.Level = level
			}
			return p
		}
	}
	p := &duo{store: store.fakeStore}
	p.testServer = startServer(t, store, mobMaps{1: newMobMap(1), 2: newMobMap(2)}, fakeData{}, nil)
	p.evan, _ = p.enter(t, 20, 200)
	p.spouse, _ = p.enter(t, 21, 210)
	p.evan.receiveAll(quietPeriod)
	return p
}

func TestNameTransfer(t *testing.T) {
	t.Parallel()
	ts := []struct {
		name     string
		level    int32
		birthday int32
		pending  bool
		recent   bool
		want     string
	}{
		{"level too low", 9, 20050511, false, false, pkt(opcodes.Send_CASHSHOP_CHECK_NAME_CHANGE_POSSIBLE_RESULT, "00000000", "04", "00000000")},
		{"bad birthday", 10, 20000101, false, false, pkt(opcodes.Send_CASHSHOP_OPERATION, "5c", "c4")},
		{"pending request", 10, 20050511, true, false, pkt(opcodes.Send_CASHSHOP_CHECK_NAME_CHANGE_POSSIBLE_RESULT, "00000000", "01", "00000000")},
		{"cooldown", 10, 20050511, false, true, pkt(opcodes.Send_CASHSHOP_CHECK_NAME_CHANGE_POSSIBLE_RESULT, "00000000", "03", "00000000")},
		{"success", 10, 20050511, false, false, pkt(opcodes.Send_CASHSHOP_CHECK_NAME_CHANGE_POSSIBLE_RESULT, "00000000", "00", "00000000")},
	}
	for _, tt := range ts {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := transferDuo(t, tt.level, tt.pending, tt.recent)
			got := ask2(p, req(opcodes.Recv_NAME_TRANSFER, int32(0), tt.birthday))
			wantIn(t, tt.name, got, tt.want)
		})
	}
}

func TestWorldTransfer(t *testing.T) {
	t.Parallel()
	// with one world there is nowhere to go
	p := transferDuo(t, 10, false, false)
	got := ask2(p, req(opcodes.Recv_WORLD_TRANSFER, int32(0), 20050511))
	wantIn(t, "world transfer config off", got,
		pkt(opcodes.Send_CASHSHOP_CHECK_TRANSFER_WORLD_POSSIBLE_RESULT, "00000000", "09", "00000000", "00"))
}

// TestRemoteStore tests handleRemoteStore branches.
func TestRemoteStore(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	hub := economyOf(p.Server)

	// No merchant.
	wantIn(t, "no merchant", ask2(p, req(opcodes.Recv_REMOTE_STORE)),
		wire(chat.ServerNotice(chat.NoticePopup, "You don't have a Merchant open.")))

	// Own merchant: open it (was in maintenance, now opened).
	p.change(t, 200, func(p *Player) {
		p.Char.HasMerchant = true
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hm := &hiredMerchant{
			objID: 9, at: channelKey{0, 1}, mapID: 1, ownerID: 200, ownerName: "Evan",
			ownerMember: p.member, open: false, inMaintenance: true,
		}
		hub.hiredMerchants[9], hub.merchantByOwner[200] = hm, hm
	})
	got := ask2(p, req(opcodes.Recv_REMOTE_STORE))
	wantIn(t, "own merchant", got, pkt(opcodes.Send_PLAYER_INTERACTION, "05", "05", "04"))

	// Spouse opens their own merchant (open: false, inMaintenance: false -> gets opened).
	p.change(t, 210, func(p *Player) {
		p.Char.HasMerchant = true
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hm := &hiredMerchant{
			objID: 10, at: channelKey{0, 1}, mapID: 1, ownerID: 210, ownerName: "Spouse",
			ownerMember: p.member, open: false, inMaintenance: false,
		}
		hub.hiredMerchants[10], hub.merchantByOwner[210] = hm, hm
	})
	p.spouse.send(req(opcodes.Recv_REMOTE_STORE))
	spouseGot, _ := p.spouse.receiveAll(quietPeriod)
	if len(spouseGot) == 0 {
		t.Error("spouse got nothing from remote store")
	}
	wantIn(t, "spouse opens merchant", strings.Join(hexes(spouseGot), " "),
		pkt(opcodes.Send_PLAYER_INTERACTION, "05", "05", "04"))
}

// TestTransferStore tests NameChangeHistory, WorldTransferHistory, CharNameExists,
// RecordNameChange on a DB store (exercises the SQL paths).
func TestTransferStore(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	// NameChangeHistory with no rows.
	pending, recent, err := db.NameChangeHistory(ctx, -1, 30*24*time.Hour)
	if err != nil || pending || recent {
		t.Errorf("no rows: pending=%v recent=%v err=%v", pending, recent, err)
	}
	// WorldTransferHistory with no rows.
	pending, recent, err = db.WorldTransferHistory(ctx, -1, 30*24*time.Hour)
	if err != nil || pending || recent {
		t.Errorf("no rows: pending=%v recent=%v err=%v", pending, recent, err)
	}
	// CharNameExists: does not exist.
	exists, err := db.CharNameExists(ctx, "nonexistent_name_zz")
	if err != nil || exists {
		t.Errorf("nonexistent: exists=%v err=%v", exists, err)
	}
	// CharNameExists: exists.
	exists, err = db.CharNameExists(ctx, "Admin")
	if err != nil || !exists {
		t.Errorf("Admin: exists=%v err=%v", exists, err)
	}
	// RecordNameChange.
	// Never write namechanges rows for character id 1: the Java server on the
	// same MySQL applies pending name changes and would rename Admin.
	_, cid := addThrowaway(t, db)
	t.Cleanup(func() { _, _ = db.sql.Exec("DELETE FROM namechanges WHERE characterid = ?", cid) })
	if err := db.RecordNameChange(ctx, cid, "OldName", "NewName"); err != nil {
		t.Errorf("record name change: %v", err)
	}
}

func TestTransferHelpers(t *testing.T) {
	t.Parallel()
	srv := &Server{}
	if n := srv.worldsVisible(); n != 1 {
		t.Errorf("worldsVisible = %d", n)
	}
	if names := srv.visibleWorldNames(); !slices.Equal(names, []string{"Scania"}) {
		t.Errorf("visibleWorldNames = %v", names)
	}
	// slicesClone.
	orig := []int{1, 2, 3}
	clone := slicesClone(orig)
	orig[0] = 99
	if clone[0] != 1 || slices.Equal(orig, clone) {
		t.Error("slicesClone did not produce an independent copy")
	}
}

// ---- transfers.go ----

// TestNameChangeHistoryWithRows tests NameChangeHistory with actual DB rows.
func TestNameChangeHistoryWithRows(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, charID := addThrowaway(t, db)
	pending, recent, err := db.NameChangeHistory(ctx, charID, 30*24*time.Hour)
	if err != nil || pending || recent {
		t.Errorf("no rows: pending=%v recent=%v err=%v", pending, recent, err)
	}
	_, err = db.sql.ExecContext(ctx,
		"INSERT INTO namechanges (characterid, old, new, completionTime) VALUES (?, 'Old', 'New', NOW())", charID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM namechanges WHERE characterid = ?", charID)
	})
	pending, _, err = db.NameChangeHistory(ctx, charID, 30*24*time.Hour)
	if err != nil {
		t.Errorf("with rows: %v", err)
	}
	if pending {
		t.Error("completed change should not be pending")
	}
}

// TestCharNameExistsWithName tests CharNameExists with an existing name.
func TestCharNameExistsWithName(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	exists, err := db.CharNameExists(ctx, "Admin")
	if err != nil || !exists {
		t.Errorf("Admin exists: %v, %v", exists, err)
	}
	exists, err = db.CharNameExists(ctx, "Nonexistent_ZZZ_999")
	if err != nil || exists {
		t.Errorf("nonexistent: %v, %v", exists, err)
	}
}

// TestRecordNameChangeInDB tests RecordNameChange with a real DB.
func TestRecordNameChangeInDB(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, charID := addThrowaway(t, db)
	t.Cleanup(func() { _, _ = db.sql.Exec("DELETE FROM namechanges WHERE characterid = ?", charID) })
	if err := db.RecordNameChange(ctx, charID, "OldName", "NewName"); err != nil {
		t.Fatal(err)
	}
	var old, new string
	ok, err := db.one(ctx, []any{&old, &new},
		"SELECT old, new FROM namechanges WHERE characterid = ?", charID)
	if err != nil || !ok || old != "OldName" || new != "NewName" {
		t.Errorf("read back: ok=%v old=%q new=%q err=%v", ok, old, new, err)
	}
}
