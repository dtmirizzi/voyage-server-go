package database

import (
	"context"
	"os"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// A character created through CreateCharacter must get its default keymap rows, as
// client/Character.java insertNewChar does. Without them the server sends an empty
// keymap and the client has no keys: the player cannot jump or attack.
func TestCreateCharacterSeedsDefaultKeymap(t *testing.T) {
	dsn := os.Getenv("VOYAGE_DB")
	if dsn == "" {
		dsn = "root@tcp(127.0.0.1:3307)/voyage"
	}
	ctx := context.Background()
	db, err := Open(ctx, dsn)
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	// registered first so it runs LAST (t.Cleanup is LIFO), after the row cleanup
	t.Cleanup(func() { _ = db.Close() })

	res, err := db.sql.ExecContext(ctx,
		"INSERT INTO accounts (name, password, gender, tos, birthday, tempban) VALUES (?, 'x', 0, 1, '2005-05-11', '2005-05-11 00:00:00')",
		"kmtacc")
	if err != nil {
		t.Fatalf("insert account: %v", err)
	}
	id64, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	accID := int32(id64)
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(ctx, "DELETE k FROM keymap k JOIN characters c ON c.id = k.characterid WHERE c.accountid = ?", accID)
		_, _ = db.sql.ExecContext(ctx, "DELETE FROM characters WHERE accountid = ?", accID)
		_, _ = db.sql.ExecContext(ctx, "DELETE FROM accounts WHERE id = ?", accID)
	})

	c := character.NewDefault(accID)
	c.Name = "kmtchar"
	c.MapID = 10000
	cid, err := db.CreateCharacter(ctx, c, nil)
	if err != nil {
		t.Fatalf("create character: %v", err)
	}

	var n int
	if err := db.sql.QueryRowContext(ctx, "SELECT COUNT(*) FROM keymap WHERE characterid = ?", cid).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != len(character.DefaultKeymap()) {
		t.Fatalf("character %d has %d keymap rows, want %d", cid, n, len(character.DefaultKeymap()))
	}
	var action int32
	if err := db.sql.QueryRowContext(ctx, "SELECT action FROM keymap WHERE characterid = ? AND `key` = 56", cid).Scan(&action); err != nil {
		t.Fatalf("no Alt binding: %v", err)
	}
	if action != 53 {
		t.Fatalf("Alt action = %d, want 53 (JUMP)", action)
	}
}
