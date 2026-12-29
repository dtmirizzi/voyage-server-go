package channel

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
)

// coverage_store2_test.go — store.go + transfers.go + cashitem.go uncovered branches.

// ---- store.go ----

// TestPetDB tests the pet loading method.
func TestPetDB(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	res, err := db.sql.ExecContext(ctx,
		"INSERT INTO pets (name, level, closeness, fullness, summoned, flag) VALUES ('TestPet', 5, 500, 80, 1, 0)")
	if err != nil {
		t.Fatal(err)
	}
	petID, _ := res.LastInsertId()
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM pets WHERE petid = ?", petID)
	})
	it := character.NewItem(5000000, 1, 1)
	it.PetID = int32(petID)
	pet, err := db.pet(ctx, it)
	if err != nil {
		t.Fatal(err)
	}
	if pet == nil || pet.Name != "TestPet" || pet.Level != 5 || pet.Tameness != 500 || pet.Fullness != 80 || !pet.Summoned {
		t.Errorf("pet: %+v", pet)
	}
	it.PetID = -999
	pet, err = db.pet(ctx, it)
	if err != nil || pet != nil {
		t.Errorf("nonexistent pet: %+v, %v", pet, err)
	}
}

// TestNotesDB tests Notes on the DB.
func TestNotesDB(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := "TestNoteUser"
	_, err := db.sql.ExecContext(ctx,
		"INSERT INTO notes (`to`, `from`, message, timestamp, fame, deleted) VALUES (?, 'Sender', 'Hello', 1700000000000, 1, 0)", name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM notes WHERE `to` = ?", name)
	})
	notes, err := db.Notes(ctx, name)
	if err != nil || len(notes) != 1 || notes[0].From != "Sender" || notes[0].Message != "Hello" || notes[0].Fame != 1 {
		t.Errorf("notes: %+v, %v", notes, err)
	}
	notes, err = db.Notes(ctx, "Nobody")
	if err != nil || len(notes) != 0 {
		t.Errorf("no notes: %+v, %v", notes, err)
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

// TestSetLastLogoutDB tests SetLastLogout on the DB.
func TestSetLastLogoutDB(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, charID := addThrowaway(t, db)
	now := time.Now().Truncate(time.Second)
	if err := db.SetLastLogout(ctx, charID, now); err != nil {
		t.Fatal(err)
	}
	var loggedOut time.Time
	ok, err := db.one(ctx, []any{&loggedOut}, "SELECT lastLogoutTime FROM characters WHERE id = ?", charID)
	if err != nil || !ok {
		t.Fatalf("read back: %v, %v", ok, err)
	}
	if !loggedOut.Equal(now) {
		t.Errorf("lastLogoutTime = %v, want %v", loggedOut, now)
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

// TestLoadExclusionsEmpty tests loadExclusions with no exclusions.
func TestLoadExclusionsEmpty(t *testing.T) {
	db := openTestDB(t)
	p := NewPlayer(character.New())
	p.Char.ID = -1
	if err := db.loadExclusions(t.Context(), p); err != nil {
		t.Errorf("empty exclusions: %v", err)
	}
}

// TestLoadBuddiesEmpty tests loadBuddies with no buddies.
func TestLoadBuddiesEmpty(t *testing.T) {
	db := openTestDB(t)
	p := NewPlayer(character.New())
	p.Char.ID = -1
	if err := db.loadBuddies(t.Context(), p); err != nil {
		t.Errorf("empty buddies: %v", err)
	}
}

// TestLoadQuestsEmpty tests loadQuests with no quests.
func TestLoadQuestsEmpty(t *testing.T) {
	db := openTestDB(t)
	p := NewPlayer(character.New())
	p.Char.ID = -1
	if err := db.loadQuests(t.Context(), p); err != nil {
		t.Errorf("empty quests: %v", err)
	}
}

// TestLoadSkillsEmpty tests loadSkills with no skills.
func TestLoadSkillsEmpty(t *testing.T) {
	db := openTestDB(t)
	p := NewPlayer(character.New())
	p.Char.ID = -1
	if err := db.loadSkills(t.Context(), p); err != nil {
		t.Errorf("empty skills: %v", err)
	}
}

// TestLoadRestEmpty tests loadRest with no data.
func TestLoadRestEmpty(t *testing.T) {
	db := openTestDB(t)
	p := NewPlayer(character.New())
	p.Char.ID, p.Char.AccountID = -1, -1
	if err := db.loadRest(t.Context(), p); err != nil {
		t.Errorf("empty rest: %v", err)
	}
}

// TestLoadItemsEmpty tests loadItems with no items.
func TestLoadItemsEmpty(t *testing.T) {
	db := openTestDB(t)
	p := NewPlayer(character.New())
	p.Char.ID = -1
	if err := db.loadItems(t.Context(), p); err != nil {
		t.Errorf("empty items: %v", err)
	}
}

// ---- cashitem.go ----

// TestMemberNamed tests memberNamed.
func TestMemberNamed(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	srv := p.Server
	m := srv.memberNamed(0, 1, "Evan")
	if m == nil || m.name != "Evan" {
		t.Errorf("found: %+v", m)
	}
	m = srv.memberNamed(0, 1, "Nobody")
	if m != nil {
		t.Errorf("not found: %+v", m)
	}
	m = srv.memberNamed(0, 99, "Evan")
	if m != nil {
		t.Errorf("wrong channel: %+v", m)
	}
}

// TestCashItemJukebox tests the jukebox branch (510) of handleCashItem.
// Uses misc2Duo which has a proper book (srv.book() != nil).
func TestCashItemJukebox(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5100000, 1, 1))
		}
	})
	got := ask2(p, req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5100000)))
	wantIn(t, "jukebox", got, pkt(opcodes.Send_PLAY_JUKEBOX, le32(5100000)+mapleString("Evan")))
}

// TestCashItemDefault tests the default branch of handleCashItem.
func TestCashItemDefault(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5999999, 1, 1))
		}
	})
	got := ask2(p, req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5999999)))
	wantIn(t, "default", got, pinkText("This item can't be used yet."))
}

// TestCashItemMegaphoneType6 tests the item megaphone (type 6) branch.
func TestCashItemMegaphoneType6(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Name = "Evan"
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5076000, 1, 1))
		}
	})
	w := req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5076000))
	w.WriteMapleString("hello")
	w.WriteByteInt(0)
	w.WriteByteInt(0)
	got := ask2(p, w)
	wantIn(t, "type 6", got, "440008"+mapleString("Evan : hello"))
}

// TestCashItemMegaphoneType7 tests the multi-line megaphone (type 7) branch.
func TestCashItemMegaphoneType7(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Name = "Evan"
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5077000, 1, 1))
		}
	})
	w := req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5077000))
	w.WriteByteInt(2)
	w.WriteMapleString("line1")
	w.WriteMapleString("line2")
	w.WriteByteInt(1)
	got := ask2(p, w)
	wantIn(t, "type 7", got, "44000a")
}

// TestCashItemMegaphoneType7Bad tests invalid n for type 7.
func TestCashItemMegaphoneType7Bad(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5077000, 1, 1))
		}
	})
	w := req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5077000))
	w.WriteByteInt(0)
	w.WriteMapleString("line1")
	w.WriteByteInt(1)
	got := ask2(p, w)
	wantIn(t, "bad n", got, enabled)
}

// TestChalkboardInFM tests writeChalkboard in a free market room (error path).
func TestChalkboardInFM(t *testing.T) {
	t.Parallel()
	// The chalkboard is refused in a Free Market room, so the character must be
	// on one: register 910000001 and start it there (storeOn sets the MapID).
	store := storeOn(910000001, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5370000, 1, 1))
		}
	})
	ts := startServer(t, store, mobMaps{910000001: newMobMap(910000001)}, miscGame(t, "testdata", misc2Items), nil)
	evan, _ := ts.enter(t, 20, 200)

	w := req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5370000))
	w.WriteMapleString("shop")
	evan.send(w)
	got, _ := evan.receiveAll(quietPeriod)
	wantIn(t, "FM chalkboard", strings.Join(hexes(got), " "), pinkText("You cannot use the chalkboard here."))
}

// TestCashItemCooldown tests the cooldown path of handleCashItem.
func TestCashItemCooldown(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5100000, 1, 1))
		}
	})
	ask2(p, req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5100000)))
	got := ask2(p, req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5100000)))
	wantIn(t, "cooldown", got, popup("You have used a cash item recently. Wait a moment, then try again."))
}

// ---- transfers.go ----

// TestNameChangeHistoryWithRows tests NameChangeHistory with actual DB rows.
func TestNameChangeHistoryWithRows(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, charID := addThrowaway(t, db)
	pending, recent, err := db.NameChangeHistory(ctx, charID)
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
	pending, _, err = db.NameChangeHistory(ctx, charID)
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
