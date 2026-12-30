package channel

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// progress is a copy of what changes in the world and the character's row does not hold.
type progress struct {
	diseases []savedDisease
	items    []savedItem
	skills   map[int32]character.Skill
	areas    []AreaInfo
	quests   []Quest
	cards    []MonsterCard

	cooldowns []Cooldown

	storage *script.Storage // nil if it was never opened

	locations map[string]savedLocation

	settings
}

type savedItem struct {
	in   character.InventoryType
	item character.Item
}

// copyProgress is called by the owner.
func copyProgress(p *Player) *progress {
	c := &progress{skills: make(map[int32]character.Skill), areas: slices.Clone(p.Areas), cards: slices.Clone(p.Cards), cooldowns: slices.Clone(p.Cooldowns), settings: copySettings(p), storage: p.misc2.storage,
		locations: maps.Clone(p.savedLocations), diseases: copyDiseases(p)}
	for _, t := range []character.InventoryType{
		character.InventoryEquip, character.InventoryUse, character.InventorySetup,
		character.InventoryEtc, character.InventoryCash, character.InventoryEquipped,
	} {
		for _, it := range p.Char.Inventory(t).Items() {
			saved := savedItem{t, *it} // not Copy, which leaves out rings and gifts
			if it.Equip != nil {
				e := *it.Equip
				saved.item.Equip = &e
			}
			c.items = append(c.items, saved)
		}
	}
	for _, id := range p.Char.Skills.IDs() {
		c.skills[id], _ = p.Char.Skills.Get(id)
	}
	for _, q := range p.Quests {
		saved := *q
		saved.progress, saved.MedalMaps = slices.Clone(q.progress), slices.Clone(q.MedalMaps)
		c.quests = append(c.quests, saved)
	}
	return c
}

// SaveProgress saves the row of a character with its items, skills, areas, quests and
// settings, in
// one transaction: with only some of it, a reward could be had twice.
//
// Port of those parts of client/Character.java saveCharToDB, and of
// client/inventory/ItemFactory.java saveItems.
func (d *DB) SaveProgress(ctx context.Context, u characterUpdate) error {
	if u.progress == nil {
		return d.SaveCharacter(ctx, u)
	}
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("channel: save character %d: %w", u.id, err)
	}
	defer func() { _ = tx.Rollback() }() // does nothing after Commit
	if err := saveRow(ctx, tx, u); err != nil {
		return err
	}
	if err := u.progress.save(ctx, tx, u.id); err != nil {
		return fmt.Errorf("channel: save character %d: %w", u.id, err)
	}
	if err := writeFamilyRep(ctx, tx, u.family); err != nil {
		return fmt.Errorf("channel: save character %d: %w", u.id, err)
	}
	if st := u.progress.storage; st != nil {
		if err := st.Save(ctx, tx); err != nil {
			return fmt.Errorf("channel: save character %d: %w", u.id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("channel: save character %d: %w", u.id, err)
	}
	return nil
}

func (c *progress) save(ctx context.Context, tx execer, id int32) error {
	insert := func(query string, args ...any) (int64, error) {
		res, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	if _, err := tx.ExecContext(ctx, character.DeleteItemsSQL(character.StoreInventory), character.StoreInventory, id); err != nil {
		return fmt.Errorf("items: %w", err)
	}
	for _, it := range c.items {
		query, args := character.InsertItemSQL(character.StoreInventory, id, it.in, &it.item)
		row, err := insert(query, args...)
		if err == nil && it.item.Equip != nil {
			query, args = character.InsertEquipSQL(int32(row), it.item.Equip)
			_, err = insert(query, args...)
		}
		if err != nil {
			return fmt.Errorf("item %d: %w", it.item.ItemID, err)
		}
	}
	for skill, s := range c.skills {
		query, args := character.ReplaceSkillSQL(id, skill, s)
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("skill %d: %w", skill, err)
		}
	}
	for _, card := range c.cards {
		if _, err := tx.ExecContext(ctx, "INSERT INTO monsterbook (charid, cardid, level) VALUES (?, ?, ?) ON DUPLICATE KEY UPDATE level = ?",
			id, card.ID, card.Level, card.Level); err != nil {
			return fmt.Errorf("card %d: %w", card.ID, err)
		}
	}
	for _, query := range []string{
		"DELETE FROM area_info WHERE charid = ?",
		"DELETE FROM medalmaps WHERE characterid = ?",
		"DELETE FROM questprogress WHERE characterid = ?",
		"DELETE FROM queststatus WHERE characterid = ?",
	} {
		if _, err := tx.ExecContext(ctx, query, id); err != nil {
			return err
		}
	}
	for _, a := range c.areas {
		if _, err := insert("INSERT INTO area_info (charid, area, info) VALUES (?, ?, ?)", id, a.Area, a.Info); err != nil {
			return fmt.Errorf("area %d: %w", a.Area, err)
		}
	}
	for _, q := range c.quests {
		if err := q.save(insert, id); err != nil {
			return fmt.Errorf("quest %d: %w", q.ID, err)
		}
	}
	if err := c.saveLocations(ctx, tx, id); err != nil {
		return err
	}
	if err := saveCooldowns(ctx, tx, id, c.cooldowns); err != nil {
		return err
	}
	if err := saveDiseases(ctx, tx, id, c.diseases); err != nil {
		return err
	}
	return c.settings.save(ctx, tx, id)
}

func (q *Quest) save(insert func(string, ...any) (int64, error), id int32) error {
	row, err := insert("INSERT INTO queststatus (characterid, quest, status, time, expires, forfeited, completed) VALUES (?, ?, ?, ?, ?, ?, ?)",
		id, q.ID, q.Status, int32(q.CompletedAt/1000), q.ExpiresAt, q.Forfeited, q.Completed)
	if err != nil {
		return err
	}
	for _, p := range q.progress {
		if _, err := insert("INSERT INTO questprogress (characterid, queststatusid, progressid, progress) VALUES (?, ?, ?, ?)", id, row, p.id, p.text); err != nil {
			return err
		}
	}
	for _, m := range q.MedalMaps {
		if _, err := insert("INSERT INTO medalmaps (characterid, queststatusid, mapid) VALUES (?, ?, ?)", id, row, m); err != nil {
			return err
		}
	}
	return nil
}
