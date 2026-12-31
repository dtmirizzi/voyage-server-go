package database

//nolint:errcheck // test cleanup calls ignore errors

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// openTestDB connects to the writable test database. The caller must clean up any rows
// it creates. Skips if VOYAGE_TEST_DB is not set.
func openTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(t.Context(), TestDSN())
	if err != nil {
		if os.Getenv("VOYAGE_TEST_DB") == "" {
			t.Skipf("no test database: %v", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// testAccountName returns a unique short account name (max 13 chars).
var testNameCounter int32

func testAccountName(t *testing.T) string {
	t.Helper()
	testNameCounter++
	return fmt.Sprintf("t%d", testNameCounter)
}

func TestCreateAccount(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := testAccountName(t)
	defer func() { _ = db.exec(ctx, "DELETE FROM accounts WHERE name = ?", name) }()

	id, err := db.CreateAccount(ctx, name, "hashed_password")
	if err != nil {
		t.Fatal(err)
	}
	if id <= 0 {
		t.Errorf("account id %d", id)
	}

	a, err := db.AccountByName(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != id {
		t.Errorf("id %d, want %d", a.ID, id)
	}
	if a.Password != "hashed_password" {
		t.Errorf("password %q", a.Password)
	}
	if a.Banned {
		t.Error("new account should not be banned")
	}
}

func TestSetPasswordByName(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := testAccountName(t)
	defer func() { _ = db.exec(ctx, "DELETE FROM accounts WHERE name = ?", name) }()

	_, err := db.CreateAccount(ctx, name, "old_hash")
	if err != nil {
		t.Fatal(err)
	}

	if err := db.SetPasswordByName(ctx, name, "new_hash"); err != nil {
		t.Fatal(err)
	}

	a, err := db.AccountByName(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if a.Password != "new_hash" {
		t.Errorf("password %q, want new_hash", a.Password)
	}
}

func TestLoginState(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := testAccountName(t)
	defer func() { _ = db.exec(ctx, "DELETE FROM accounts WHERE name = ?", name) }()

	id, err := db.CreateAccount(ctx, name, "hash")
	if err != nil {
		t.Fatal(err)
	}

	// Check initial state
	state, last, err := db.AccountLoginState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if state != NotLoggedIn {
		t.Errorf("initial state %d, want NotLoggedIn", state)
	}
	if last.Valid {
		t.Error("lastlogin should be NULL")
	}

	// Set to logged in
	now := time.Now().Truncate(time.Second)
	if err := db.SetLoginState(ctx, id, LoggedIn, now); err != nil {
		t.Fatal(err)
	}
	state, last, err = db.AccountLoginState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if state != LoggedIn {
		t.Errorf("state %d, want LoggedIn", state)
	}
	if !last.Valid || !last.Time.Equal(now) {
		t.Errorf("lastlogin %v, want %v", last, now)
	}

	// Set to server transition
	if err := db.SetLoginState(ctx, id, ServerTransition, now); err != nil {
		t.Fatal(err)
	}
	state, _, err = db.AccountLoginState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if state != ServerTransition {
		t.Errorf("state %d, want ServerTransition", state)
	}

	// Clear login state
	if err := db.ClearLoginState(ctx, id); err != nil {
		t.Fatal(err)
	}
	state, _, err = db.AccountLoginState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if state != NotLoggedIn {
		t.Errorf("state %d, want NotLoggedIn after clear", state)
	}
}

func TestSetPINandPIC(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := testAccountName(t)
	defer func() { _ = db.exec(ctx, "DELETE FROM accounts WHERE name = ?", name) }()

	id, err := db.CreateAccount(ctx, name, "hash")
	if err != nil {
		t.Fatal(err)
	}

	if err := db.SetPIN(ctx, id, "1234"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetPIC(ctx, id, "5678"); err != nil {
		t.Fatal(err)
	}

	a, err := db.AccountByName(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if a.PIN != "1234" {
		t.Errorf("PIN %q, want 1234", a.PIN)
	}
	if a.PIC != "5678" {
		t.Errorf("PIC %q, want 5678", a.PIC)
	}
}

func TestSetGender(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := testAccountName(t)
	defer func() { _ = db.exec(ctx, "DELETE FROM accounts WHERE name = ?", name) }()

	id, err := db.CreateAccount(ctx, name, "hash")
	if err != nil {
		t.Fatal(err)
	}

	if err := db.SetGender(ctx, id, 1); err != nil {
		t.Fatal(err)
	}

	a, err := db.AccountByName(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if a.Gender != 1 {
		t.Errorf("gender %d, want 1", a.Gender)
	}
}

func TestSetHWIDandMACs(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := testAccountName(t)
	defer func() { _ = db.exec(ctx, "DELETE FROM accounts WHERE name = ?", name) }()

	id, err := db.CreateAccount(ctx, name, "hash")
	if err != nil {
		t.Fatal(err)
	}

	if err := db.SetHWID(ctx, id, "abc123"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetMACs(ctx, id, "00-11-22-33-44-55"); err != nil {
		t.Fatal(err)
	}
	// Read-backs are not in the API, so we just verify no error
}

func TestAcceptTOS(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := testAccountName(t)
	defer func() { _ = db.exec(ctx, "DELETE FROM accounts WHERE name = ?", name) }()

	id, err := db.CreateAccount(ctx, name, "hash")
	if err != nil {
		t.Fatal(err)
	}

	// First call: TOS not yet accepted
	already, err := db.AcceptTOS(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if already {
		t.Error("TOS should not have been accepted yet")
	}

	a, err := db.AccountByName(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if !a.AcceptedTOS {
		t.Error("TOS should be accepted after AcceptTOS")
	}

	// Second call: TOS already accepted
	already, err = db.AcceptTOS(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !already {
		t.Error("TOS should have been accepted already")
	}
}

func TestTempBan(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := testAccountName(t)
	defer func() { _ = db.exec(ctx, "DELETE FROM accounts WHERE name = ?", name) }()

	id, err := db.CreateAccount(ctx, name, "hash")
	if err != nil {
		t.Fatal(err)
	}

	// New account has default tempban (zero time)
	until, err := db.TempBan(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !until.IsZero() {
		t.Errorf("tempban %v, want zero time", until)
	}

	// Set a temp ban in the future
	future := time.Now().Add(24 * time.Hour).Truncate(time.Second)
	if err := db.exec(ctx, "UPDATE accounts SET tempban = ? WHERE id = ?", future, id); err != nil {
		t.Fatal(err)
	}

	until, err = db.TempBan(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !until.Equal(future) {
		t.Errorf("tempban %v, want %v", until, future)
	}
}

func TestBanReason(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := testAccountName(t)
	defer func() { _ = db.exec(ctx, "DELETE FROM accounts WHERE name = ?", name) }()

	id, err := db.CreateAccount(ctx, name, "hash")
	if err != nil {
		t.Fatal(err)
	}

	reason, err := db.BanReason(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if reason != 0 {
		t.Errorf("ban reason %d, want 0", reason)
	}

	if err := db.exec(ctx, "UPDATE accounts SET greason = 5 WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}

	reason, err = db.BanReason(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if reason != 5 {
		t.Errorf("ban reason %d, want 5", reason)
	}
}

func TestAccountByNameNotFound(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, err := db.AccountByName(ctx, "no_such_account_xyz123")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
}

func TestCreateCharacterAndNameCheck(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := testAccountName(t)
	cname := "tcn" + name
	defer func() { _ = db.exec(ctx, "DELETE FROM accounts WHERE name = ?", name) }()
	defer func() {
		_ = db.exec(ctx, "DELETE FROM keymap WHERE characterid IN (SELECT id FROM characters WHERE name = ?)", cname)
	}()
	defer func() {
		_ = db.exec(ctx, "DELETE FROM inventoryitems WHERE characterid IN (SELECT id FROM characters WHERE name = ?)", cname)
	}()
	defer func() { _ = db.exec(ctx, "DELETE FROM characters WHERE name = ?", cname) }()

	id, err := db.CreateAccount(ctx, name, "hash")
	if err != nil {
		t.Fatal(err)
	}

	inUse, err := db.CharNameInUse(ctx, cname)
	if err != nil {
		t.Fatal(err)
	}
	if inUse {
		t.Error("name should not be in use")
	}

	c := character.NewDefault(id)
	c.Name = cname
	c.MapID = 100000000
	c.World = 0
	sword := &character.Equip{UpgradeSlots: 7, WAtk: 17, ItemLevel: 1, RingID: -1}
	startingItems := []StartingItem{
		{ItemID: 1302000, InventoryType: -1, Position: -11, Quantity: 1, Flag: 8, Equip: sword},
		{ItemID: 4161001, InventoryType: 4, Position: 1, Quantity: 1},
	}

	cid, err := db.CreateCharacter(ctx, c, startingItems)
	if err != nil {
		t.Fatal(err)
	}
	if cid <= 0 {
		t.Errorf("character id %d", cid)
	}

	inUse, err = db.CharNameInUse(ctx, cname)
	if err != nil {
		t.Fatal(err)
	}
	if !inUse {
		t.Error("name should be in use after creation")
	}
	var slots, watk, level, ring, flag int
	row := db.sql.QueryRowContext(ctx, `SELECT e.upgradeslots, e.watk, e.itemlevel, e.ringid, i.flag FROM inventoryequipment e
		JOIN inventoryitems i ON i.inventoryitemid = e.inventoryitemid WHERE i.characterid = ?`, cid)
	if err := row.Scan(&slots, &watk, &level, &ring, &flag); err != nil || slots != 7 || watk != 17 || level != 1 || ring != -1 || flag != 8 {
		t.Errorf("the sword: %d %d %d %d %d %v", slots, watk, level, ring, flag, err)
	}
}

func TestCharacterSlots(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := testAccountName(t)
	defer func() { _ = db.exec(ctx, "DELETE FROM accounts WHERE name = ?", name) }()

	id, err := db.CreateAccount(ctx, name, "hash")
	if err != nil {
		t.Fatal(err)
	}

	slots, err := db.CharacterSlots(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if slots < 3 {
		t.Errorf("slots %d, want at least 3", slots)
	}
}

func TestCharacters(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := testAccountName(t)
	cname := "tchars" + name
	defer func() { _ = db.exec(ctx, "DELETE FROM accounts WHERE name = ?", name) }()
	defer func() {
		_ = db.exec(ctx, "DELETE FROM keymap WHERE characterid IN (SELECT id FROM characters WHERE name = ?)", cname)
	}()
	defer func() {
		_ = db.exec(ctx, "DELETE FROM inventoryitems WHERE characterid IN (SELECT id FROM characters WHERE name = ?)", cname)
	}()
	defer func() { _ = db.exec(ctx, "DELETE FROM characters WHERE name = ?", cname) }()

	id, err := db.CreateAccount(ctx, name, "hash")
	if err != nil {
		t.Fatal(err)
	}

	c := character.NewDefault(id)
	c.Name = cname
	c.MapID = 400000000
	c.World = 0
	c.Level = 30
	items := []StartingItem{
		{ItemID: 1302000, InventoryType: -1, Position: -11, Quantity: 1},
	}

	cid, err := db.CreateCharacter(ctx, c, items)
	if err != nil {
		t.Fatal(err)
	}

	chars, err := db.Characters(ctx, id, 0)
	if err != nil {
		t.Fatal(err)
	}

	found := false
	for _, ch := range chars {
		if ch.ID == cid {
			found = true
			if ch.Name != cname {
				t.Errorf("name %q", ch.Name)
			}
			if ch.Level != 30 {
				t.Errorf("level %d", ch.Level)
			}
			if ch.Map != 400000000 {
				t.Errorf("map %d", ch.Map)
			}
			if len(ch.Equips) == 0 {
				t.Error("no equips found")
			}
		}
	}
	if !found {
		t.Error("created character not found in list")
	}
}

func TestDeleteCharacter(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := testAccountName(t)
	cname := "tdelc" + name
	defer func() { _ = db.exec(ctx, "DELETE FROM accounts WHERE name = ?", name) }()
	defer func() {
		_ = db.exec(ctx, "DELETE FROM keymap WHERE characterid IN (SELECT id FROM characters WHERE name = ?)", cname)
	}()
	defer func() {
		_ = db.exec(ctx, "DELETE FROM inventoryitems WHERE characterid IN (SELECT id FROM characters WHERE name = ?)", cname)
	}()
	defer func() { _ = db.exec(ctx, "DELETE FROM characters WHERE name = ?", cname) }()

	id, err := db.CreateAccount(ctx, name, "hash")
	if err != nil {
		t.Fatal(err)
	}

	c := character.NewDefault(id)
	c.Name = cname
	c.MapID = 100000000
	c.World = 0

	cid, err := db.CreateCharacter(ctx, c, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Deletion checks
	checks, err := db.CharacterDeletionChecks(ctx, cid)
	if err != nil {
		t.Fatal(err)
	}
	if checks.GuildID != 0 || checks.FamilyID > 0 {
		t.Errorf("deletion checks: guild %d, family %d, want both 0", checks.GuildID, checks.FamilyID)
	}

	// Delete the character
	if err := db.DeleteCharacter(ctx, cid); err != nil {
		t.Fatal(err)
	}

	// Verify it's gone
	inUse, err := db.CharNameInUse(ctx, cname)
	if err != nil {
		t.Fatal(err)
	}
	if inUse {
		t.Error("character name should be available after deletion")
	}
}

func TestCharacterDeletionChecks(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := testAccountName(t)
	cname := "tdelck" + name
	defer func() { _ = db.exec(ctx, "DELETE FROM accounts WHERE name = ?", name) }()
	defer func() {
		_ = db.exec(ctx, "DELETE FROM keymap WHERE characterid IN (SELECT id FROM characters WHERE name = ?)", cname)
	}()
	defer func() {
		_ = db.exec(ctx, "DELETE FROM inventoryitems WHERE characterid IN (SELECT id FROM characters WHERE name = ?)", cname)
	}()
	defer func() { _ = db.exec(ctx, "DELETE FROM characters WHERE name = ?", cname) }()

	id, err := db.CreateAccount(ctx, name, "hash")
	if err != nil {
		t.Fatal(err)
	}

	c := character.NewDefault(id)
	c.Name = cname
	c.MapID = 100000000
	c.World = 0

	cid, err := db.CreateCharacter(ctx, c, nil)
	if err != nil {
		t.Fatal(err)
	}

	checks, err := db.CharacterDeletionChecks(ctx, cid)
	if err != nil {
		t.Fatal(err)
	}
	if checks.GuildID != 0 {
		t.Errorf("guild %d, want 0", checks.GuildID)
	}

	// Non-existent character
	_, err = db.CharacterDeletionChecks(ctx, -1)
	if err == nil {
		t.Error("expected error for non-existent character")
	}
}
