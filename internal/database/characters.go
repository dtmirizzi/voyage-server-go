package database

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// inventoryEquipped is the inventorytype of worn items.
// Port of client/inventory/InventoryType.java EQUIPPED.
const inventoryEquipped = -1

// Equip is a worn item. Position is negative; below -100 are cash items.
type Equip struct {
	ItemID   int32
	Position int16
}

// Character is what the character list shows of a character.
type Character struct {
	ID                                   int32
	Name                                 string
	World                                int8
	Gender, SkinColor                    int
	Face, Hair                           int32
	Level, Job                           int
	Str, Dex, Int, Luk                   int
	HP, MaxHP, MP, MaxMP                 int
	AP                                   int
	SP                                   []int // one per skill book
	Exp, GachaExp                        int32
	Fame                                 int
	Map                                  int32
	SpawnPoint                           int
	GM                                   int
	FamilyID                             int
	Rank, RankMove, JobRank, JobRankMove int32
	Equips                               []Equip // in the order the database gives them
}

// CharacterWorlds returns the world of every character of an account, by character id.
// Port of net/server/Server.java loadAccountCharactersViewFromDb, less what only the
// "view all characters" screen needs.
func (d *DB) CharacterWorlds(ctx context.Context, accountID int32) (map[int32]int8, error) {
	rows, err := d.sql.QueryContext(ctx, "SELECT id, world FROM characters WHERE accountid = ? ORDER BY world, id", accountID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	worlds := make(map[int32]int8)
	for rows.Next() {
		var id int32
		var world int8
		if err := rows.Scan(&id, &world); err != nil {
			return nil, err
		}
		worlds[id] = world
	}
	return worlds, rows.Err()
}

// CharacterSlots returns how many characters an account may have.
// Port of the account query in client/Character.java loadCharFromDB.
func (d *DB) CharacterSlots(ctx context.Context, accountID int32) (int8, error) {
	var slots int8
	err := d.scanOne(ctx, "SELECT characterslots FROM accounts WHERE id = ?", []any{accountID}, &slots)
	return slots, err
}

// Characters returns an account's characters in one world, with what they wear.
// Port of client/Client.java loadCharacters and the parts of client/Character.java
// loadCharFromDB (channelserver false) that the character list uses.
func (d *DB) Characters(ctx context.Context, accountID int32, world int) ([]Character, error) {
	rows, err := d.sql.QueryContext(ctx, "SELECT id, name, world, gender, skincolor, face, hair, level, job, "+
		"str, dex, `int`, luk, hp, maxhp, mp, maxmp, ap, sp, exp, gachaexp, fame, map, spawnpoint, gm, familyId, "+
		"`rank`, rankMove, jobRank, jobRankMove FROM characters WHERE accountid = ? AND world = ?", accountID, world)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var chars []Character
	for rows.Next() {
		var c Character
		var sp string
		if err := rows.Scan(&c.ID, &c.Name, &c.World, &c.Gender, &c.SkinColor, &c.Face, &c.Hair, &c.Level, &c.Job,
			&c.Str, &c.Dex, &c.Int, &c.Luk, &c.HP, &c.MaxHP, &c.MP, &c.MaxMP, &c.AP, &sp, &c.Exp, &c.GachaExp,
			&c.Fame, &c.Map, &c.SpawnPoint, &c.GM, &c.FamilyID,
			&c.Rank, &c.RankMove, &c.JobRank, &c.JobRankMove); err != nil {
			return nil, err
		}
		for _, s := range strings.Split(sp, ",") {
			n, err := strconv.Atoi(s)
			if err != nil {
				return nil, fmt.Errorf("database: character %d: bad sp %q: %w", c.ID, sp, err)
			}
			c.SP = append(c.SP, n)
		}
		chars = append(chars, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range chars {
		if chars[i].Equips, err = d.equips(ctx, chars[i].ID); err != nil {
			return nil, err
		}
	}
	return chars, nil
}

// equips returns a character's worn items. Like the Java query it has no ORDER BY,
// and the order shows in the character list packet.
// Port of client/inventory/ItemFactory.java loadItemsCommon (INVENTORY, login true).
func (d *DB) equips(ctx context.Context, characterID int32) ([]Equip, error) {
	rows, err := d.sql.QueryContext(ctx, "SELECT itemid, position FROM inventoryitems "+
		"LEFT JOIN inventoryequipment USING(inventoryitemid) "+
		"WHERE type = 1 AND characterid = ? AND inventorytype = ?", characterID, inventoryEquipped)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var equips []Equip
	for rows.Next() {
		var e Equip
		if err := rows.Scan(&e.ItemID, &e.Position); err != nil {
			return nil, err
		}
		equips = append(equips, e)
	}
	return equips, rows.Err()
}
