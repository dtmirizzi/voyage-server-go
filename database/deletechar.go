package database

import "context"

// DeletionChecks is what decides whether a character may be deleted.
type DeletionChecks struct {
	GuildID, GuildRank, FamilyID int
	FamilyMembers                int
	PendingWorldTransfer         bool
}

// CharacterDeletionChecks reads what stands in the way of deleting a character. It gives
// ErrNotFound for a character that does not exist. Java asks its World for the family's
// size; here the members are counted in the database.
// Port of the queries in net/server/handlers/login/DeleteCharHandler.java.
func (d *DB) CharacterDeletionChecks(ctx context.Context, characterID int32) (DeletionChecks, error) {
	var c DeletionChecks
	var transfers int
	err := d.scanOne(ctx, "SELECT guildid, guildrank, familyId, "+
		"(SELECT COUNT(*) FROM family_character f WHERE f.familyid = c.familyId), "+
		"(SELECT COUNT(*) FROM worldtransfers w WHERE w.characterid = c.id AND w.completionTime IS NULL) "+
		"FROM characters c WHERE id = ?", []any{characterID},
		&c.GuildID, &c.GuildRank, &c.FamilyID, &c.FamilyMembers, &transfers)
	c.PendingWorldTransfer = transfers > 0
	return c, err
}

// deletions remove a character and what belongs to it, in the order of the Java code.
// Each takes the character id. family_character, monsterbook, skills and famelog also
// cascade from the characters row.
var deletions = []string{
	"DELETE FROM buddies WHERE characterid = ?",
	"DELETE FROM bbs_replies WHERE threadid IN (SELECT threadid FROM bbs_threads WHERE postercid = ?)",
	"DELETE FROM bbs_threads WHERE postercid = ?",
	"DELETE FROM wishlists WHERE charid = ?",
	"DELETE FROM cooldowns WHERE charid = ?",
	"DELETE FROM playerdiseases WHERE charid = ?",
	"DELETE FROM area_info WHERE charid = ?",
	"DELETE FROM monsterbook WHERE charid = ?",
	"DELETE FROM characters WHERE id = ?",
	"DELETE FROM family_character WHERE cid = ?",
	"DELETE FROM famelog WHERE characterid_to = ?",
	"DELETE FROM rings WHERE id IN (SELECT e.ringid FROM inventoryequipment e " +
		"JOIN inventoryitems i USING(inventoryitemid) WHERE i.characterid = ? AND e.ringid > -1)",
	"DELETE FROM inventoryequipment WHERE inventoryitemid IN " +
		"(SELECT inventoryitemid FROM inventoryitems WHERE characterid = ?)",
	"DELETE FROM pets WHERE petid IN (SELECT petid FROM inventoryitems WHERE characterid = ?)",
	"DELETE FROM medalmaps WHERE characterid = ?",
	"DELETE FROM questprogress WHERE characterid = ?",
	"DELETE FROM queststatus WHERE characterid = ?",
	"DELETE FROM fredstorage WHERE cid = ?",
	// Java's quirk: the ids of the cart's rows are taken for ids of listings.
	"DELETE FROM mts_items WHERE id IN (SELECT id FROM mts_cart WHERE cid = ?)",
	"DELETE FROM mts_cart WHERE cid = ?",
	"DELETE FROM famelog WHERE characterid = ?",
	"DELETE FROM inventoryitems WHERE characterid = ?",
	"DELETE FROM keymap WHERE characterid = ?",
	"DELETE FROM savedlocations WHERE characterid = ?",
	"DELETE FROM trocklocations WHERE characterid = ?",
	"DELETE FROM skillmacros WHERE characterid = ?",
	"DELETE FROM skills WHERE characterid = ?",
	"DELETE FROM eventstats WHERE characterid = ?",
}

// DeleteCharacter removes a character. It does not check whose it is: the caller must.
// Unlike Java it does so in one transaction.
// Port of client/Character.java deleteCharFromDB.
func (d *DB) DeleteCharacter(ctx context.Context, characterID int32) error {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // does nothing once committed
	for _, query := range deletions {
		if _, err := tx.ExecContext(ctx, query, characterID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
