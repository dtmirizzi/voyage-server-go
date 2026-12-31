package database

import (
	"context"
	"errors"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// StartingItem is an item a new character begins with.
// Type 1 = worn equip at Position (< 0), Type 4 = ETC bag item at Position (> 0).
type StartingItem struct {
	ItemID        int32
	InventoryType int32
	Position      int16
	Quantity      int16
	Flag          int16
	Equip         *character.Equip // its stats, nil for none
}

// CharNameInUse reports whether any character already uses name.
// Port of client/Character.java getIdByName used by canCreateChar.
func (d *DB) CharNameInUse(ctx context.Context, name string) (bool, error) {
	var n int
	err := d.sql.QueryRowContext(ctx, "SELECT COUNT(*) FROM characters WHERE name = ?", name).Scan(&n)
	return n > 0, err
}

// CreateCharacter inserts a new character row and its starting items (and the
// worn equips' inventoryequipment rows) in one transaction, returning its id.
// Port of client/Character.java insertNewChar.
func (d *DB) CreateCharacter(ctx context.Context, c *character.Character, items []StartingItem) (int32, error) {
	if c == nil {
		return 0, errors.New("database: nil character")
	}
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	q, args := character.InsertCharacterSQL(c)
	res, err := tx.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	cid, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}

	// Equip items go to inventoryequipment too.
	for _, it := range items {
		r, err := tx.ExecContext(ctx,
			"INSERT INTO inventoryitems (type, characterid, itemid, inventorytype, position, quantity, owner, petid, flag, expiration, giftFrom) VALUES (1, ?, ?, ?, ?, ?, '', -1, ?, -1, '')",
			cid, it.ItemID, it.InventoryType, it.Position, it.Quantity, it.Flag)
		if err != nil {
			return 0, err
		}
		if it.InventoryType == 1 || it.InventoryType == -1 {
			iid, err := r.LastInsertId()
			if err != nil {
				return 0, err
			}
			query, values := "INSERT INTO inventoryequipment (inventoryitemid) VALUES (?)", []any{iid}
			if it.Equip != nil {
				query, values = character.InsertEquipSQL(int32(iid), it.Equip)
			}
			if _, err := tx.ExecContext(ctx, query, values...); err != nil {
				return 0, err
			}
		}
	}

	// The default key configuration, as client/Character.java insertNewChar writes
	// it. Without these rows the client is sent an empty keymap and has no keys at
	// all, so a fresh character cannot jump or attack.
	for _, k := range character.DefaultKeymap() {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO keymap (characterid, `key`, `type`, `action`) VALUES (?, ?, ?, ?)",
			cid, k[0], k[1], k[2]); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int32(cid), nil
}
