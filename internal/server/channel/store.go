package channel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/database"
)

// Store is what a channel server needs of the database. *DB implements it.
type Store interface {
	AccountLoginState(ctx context.Context, id int32) (database.LoginState, sql.NullTime, error)
	SetLoginState(ctx context.Context, id int32, state database.LoginState, at time.Time) error
	ClearLoginState(ctx context.Context, id int32) error

	// Player loads a character. It returns database.ErrNotFound if there is none.
	Player(ctx context.Context, id int32) (*Player, error)
	Notes(ctx context.Context, name string) ([]Note, error)
	// DeleteNote marks a note as deleted and returns its fame, or 0 if already gone.
	// Port of database/note/NoteDao.java delete.
	DeleteNote(ctx context.Context, id int32) (int32, error)
	// SendNote stores a new note. Port of database/note/NoteDao.java save.
	SendNote(ctx context.Context, message, from, to string, sentAt int64, fame int32) error
	// TakeParcelNotice returns whether a parcel arrived that the character was not told
	// of yet, and whether one of those is by quick delivery. It is then told.
	TakeParcelNotice(ctx context.Context, characterID int32) (arrived, quick bool, err error)
	SetLastLogout(ctx context.Context, characterID int32, at time.Time) error
	// SaveCharacter runs u's statement. It fails if there is no such character.
	SaveCharacter(ctx context.Context, u CharacterUpdate) error
	// SaveProgress is SaveCharacter for a character whose items, skills, quests or areas
	// have changed too. It saves all of it or nothing.
	SaveProgress(ctx context.Context, u CharacterUpdate) error

	MiscStore
}

// CharacterUpdate is a save of a character. It is exported so that other packages can
// implement Store; they read it with its CharacterID and Statement methods.
type CharacterUpdate = characterUpdate

// CharacterID returns the id of the character that is saved.
func (u characterUpdate) CharacterID() int32 { return u.id }

// Statement returns the SQL statement that saves the character, and its arguments. They
// are copies of the character's values, and must not be changed.
func (u characterUpdate) Statement() (query string, args []any) { return u.query, u.args }

// Note is a message left for a character. Port of model/Note.java.
type Note struct {
	ID            int32
	From, Message string
	SentAt        int64 // Unix milliseconds
	Fame          int32
}

// DB is the Store in MySQL.
type DB struct {
	*database.DB // the account queries
	sql          *sql.DB
}

// OpenDB connects to dsn. The characters get a pool of their own, as package database
// has no queries for them and keeps its pool to itself.
func OpenDB(ctx context.Context, dsn string) (*DB, error) {
	accounts, err := database.Open(ctx, dsn)
	if err != nil {
		return nil, err
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		_ = accounts.Close()
		return nil, fmt.Errorf("channel: parse DSN: %w", err)
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.ClientFoundRows = true // an update that changes nothing still found its row, as in Java
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		_ = accounts.Close()
		return nil, fmt.Errorf("channel: %w", err)
	}
	pool := sql.OpenDB(connector)
	pool.SetMaxOpenConns(database.PoolSize())
	pool.SetMaxIdleConns(database.PoolSize())
	pool.SetConnMaxLifetime(30 * time.Minute)
	return &DB{DB: accounts, sql: pool}, nil
}

// Close closes both pools.
func (d *DB) Close() error {
	return errors.Join(d.sql.Close(), d.DB.Close())
}

// each runs a query and calls scan for every row.
func (d *DB) each(ctx context.Context, scan func(row character.Row) error, query string, args ...any) error {
	rows, err := d.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// one runs a query for at most one row and reports whether there was one.
func (d *DB) one(ctx context.Context, dest []any, query string, args ...any) (bool, error) {
	err := d.sql.QueryRowContext(ctx, query, args...).Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// Player loads a character and what belongs to it.
//
// Java also deletes the cooldowns, the diseases and the pending buddy requests it loads,
// and writes back what is left of them when the character is saved. Here they stay in the
// database: the cooldowns and diseases until a save of the progress replaces them, the
// requests for good.
//
// Port of client/Character.java loadCharFromDB, with channelserver true, without the
// parts that need the map or the game data.
func (d *DB) Player(ctx context.Context, id int32) (*Player, error) {
	c, err := character.ScanCharacterRow(d.sql.QueryRowContext(ctx, character.SelectCharacterSQL(), id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, database.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p := NewPlayer(c)
	for _, part := range []struct {
		name string
		load func(context.Context, *Player) error
	}{
		{"items", d.loadItems},
		{"marriage", d.loadMarriage},
		{"pet exclusions", d.loadExclusions},
		{"quests", d.loadQuests},
		{"buddies", d.loadBuddies},
		{"skills", d.loadSkills},
		{"rest", d.loadRest},
		{"saved locations", d.loadLocations},
		{"diseases", d.loadDiseases},
	} {
		if err := part.load(ctx, p); err != nil {
			return nil, fmt.Errorf("channel: load character %d: %s: %w", id, part.name, err)
		}
	}
	return p, nil
}

// Port of the item part of loadCharFromDB, of client/inventory/Pet.java loadFromDb and of
// client/Ring.java loadFromDb.
func (d *DB) loadItems(ctx context.Context, p *Player) error {
	var items []character.ItemRow
	err := d.each(ctx, func(row character.Row) error {
		it, err := character.ScanItemRow(row)
		items = append(items, it)
		return err
	}, character.SelectItemsSQL(character.StoreInventory, false), character.StoreInventory, p.Char.ID)
	if err != nil {
		return err
	}
	for _, row := range items {
		it := row.Item
		if it.PetID > -1 {
			pet, err := d.pet(ctx, it)
			if err != nil {
				return err
			}
			if pet == nil {
				it.PetID = -1
			} else {
				p.PetData[pet.ID] = pet
				if pet.Summoned {
					p.addPet(pet)
				}
			}
		}
		inv := p.Char.Inventory(row.InventoryType)
		if inv == nil {
			return fmt.Errorf("item %d is in no inventory", row.ID)
		}
		inv.AddItemFromDB(it)
		if it.Equip == nil || it.Equip.RingID < 0 {
			continue
		}
		r := Ring{ID: it.Equip.RingID, Worn: row.InventoryType == character.InventoryEquipped}
		ok, err := d.one(ctx, []any{&r.PartnerRingID, &r.PartnerID, &r.ItemID, &r.PartnerName},
			"SELECT partnerRingId, partnerChrId, itemid, partnername FROM rings WHERE id = ?", r.ID)
		if err != nil {
			return err
		}
		if ok { // Java fails to load a character without it
			p.addRing(r)
		}
	}
	return nil
}

func (d *DB) pet(ctx context.Context, it *character.Item) (*Pet, error) {
	pet := &Pet{ID: it.PetID, ItemID: it.ItemID}
	var name sql.NullString
	var level int32
	ok, err := d.one(ctx, []any{&name, &level, &pet.Tameness, &pet.Fullness, &pet.Summoned, &pet.Attribute},
		"SELECT name, level, closeness, fullness, summoned, flag FROM pets WHERE petid = ?", it.PetID)
	if err != nil || !ok {
		return nil, err
	}
	pet.Name = name.String
	pet.Level = int8(min(level, 30))
	pet.Tameness = min(pet.Tameness, 30000)
	pet.Fullness = min(pet.Fullness, 100)
	return pet, nil
}

// Port of the marriage part of loadCharFromDB; of net/server/world/World.java
// getRelationshipId; and of client/Character.java getNameById.
func (d *DB) loadMarriage(ctx context.Context, p *Player) error {
	c := p.Char
	if c.PartnerID <= 0 {
		return nil
	}
	ok, err := d.one(ctx, []any{&p.RelationshipID},
		"SELECT marriageid FROM marriages WHERE husbandid = ? OR wifeid = ?", c.ID, c.ID)
	if err != nil {
		return err
	}
	if !ok || p.RelationshipID <= 0 {
		c.MarriageItemID = -1
		c.PartnerID = -1
		return nil
	}
	_, err = d.one(ctx, []any{&p.PartnerName}, "SELECT name FROM characters WHERE id = ?", c.PartnerID)
	return err
}

func (d *DB) loadExclusions(ctx context.Context, p *Player) error {
	err := d.each(ctx, func(row character.Row) error {
		var e PetExclusion
		err := row.Scan(&e.PetID)
		p.Exclusions = append(p.Exclusions, e)
		return err
	}, "SELECT petid FROM inventoryitems WHERE characterid = ? AND petid > -1", p.Char.ID)
	if err != nil {
		return err
	}
	for i := range p.Exclusions {
		e := &p.Exclusions[i]
		err := d.each(ctx, func(row character.Row) error {
			var item int32
			if err := row.Scan(&item); err != nil {
				return err
			}
			if !slices.Contains(e.Items, item) {
				e.Items = append(e.Items, item)
			}
			return nil
		}, "SELECT itemid FROM petignores WHERE petid = ?", e.PetID)
		if err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) loadQuests(ctx context.Context, p *Player) error {
	byRow := make(map[int64]*Quest)
	err := d.each(ctx, func(row character.Row) error {
		var rowID, finished int64
		var id int32
		q := &Quest{CompletedAt: time.Now().UnixMilli()}
		if err := row.Scan(&rowID, &id, &q.Status, &finished, &q.ExpiresAt, &q.Forfeited, &q.Completed); err != nil {
			return err
		}
		q.ID = int16(id)
		if finished > -1 {
			q.CompletedAt = finished * 1000
		}
		q.ExpiresAt = max(q.ExpiresAt, 0)
		if old := p.quest(q.ID); old != nil { // the last one counts, in the first one's place
			*old = *q
			q = old
		} else {
			p.Quests = append(p.Quests, q)
		}
		byRow[rowID] = q
		return nil
	}, "SELECT queststatusid, quest, status, time, expires, forfeited, completed FROM queststatus WHERE characterid = ?", p.Char.ID)
	if err != nil {
		return err
	}
	err = d.each(ctx, func(row character.Row) error {
		var rowID int64
		var mapID int32
		if err := row.Scan(&rowID, &mapID); err != nil {
			return err
		}
		if q := byRow[rowID]; q != nil && !slices.Contains(q.MedalMaps, mapID) {
			q.MedalMaps = append(q.MedalMaps, mapID)
		}
		return nil
	}, "SELECT queststatusid, mapid FROM medalmaps WHERE characterid = ?", p.Char.ID)
	if err != nil {
		return err
	}
	return d.each(ctx, func(row character.Row) error {
		var rowID int64
		var id int32
		var text string
		if err := row.Scan(&rowID, &id, &text); err != nil {
			return err
		}
		if q := byRow[rowID]; q != nil {
			q.SetProgress(id, text)
		}
		return nil
	}, "SELECT queststatusid, progressid, progress FROM questprogress WHERE characterid = ?", p.Char.ID)
}

// Port of client/BuddyList.java loadFromDb.
func (d *DB) loadBuddies(ctx context.Context, p *Player) error {
	return d.each(ctx, func(row character.Row) error {
		var id, pending int32
		var group sql.NullString
		var name string
		if err := row.Scan(&id, &pending, &group, &name); err != nil {
			return err
		}
		if pending == 1 {
			p.BuddyRequests = append(p.BuddyRequests, BuddyRequest{ID: id, Name: name})
			return nil
		}
		b := Buddy{ID: id, Name: name, Group: group.String, Channel: -1}
		if old := p.buddy(id); old != nil {
			*old = b
		} else {
			p.Buddies = append(p.Buddies, &b)
		}
		return nil
	}, "SELECT b.buddyid, b.pending, b.group, c.name FROM buddies AS b, characters AS c "+
		"WHERE c.id = b.buddyid AND b.characterid = ?", p.Char.ID)
}

func (d *DB) loadSkills(ctx context.Context, p *Player) error {
	err := d.each(ctx, func(row character.Row) error {
		id, skill, err := character.ScanSkillRow(row)
		if err != nil {
			return err
		}
		p.Char.Skills.Change(id, skill)
		return nil
	}, character.SelectSkillsSQL, p.Char.ID)
	if err != nil {
		return err
	}
	err = d.each(ctx, func(row character.Row) error {
		m, err := character.ScanSkillMacroRow(row)
		if err != nil {
			return err
		}
		p.Char.Macros[m.Position] = m
		return nil
	}, character.SelectSkillMacrosSQL, p.Char.ID)
	if err != nil {
		return err
	}
	const battleshipCooldown = 5221999 // holds the ship's HP, so it does not end
	now := time.Now().UnixMilli()
	return d.each(ctx, func(row character.Row) error {
		var c Cooldown
		if err := row.Scan(&c.SkillID, &c.Start, &c.Length); err != nil {
			return err
		}
		if c.SkillID == battleshipCooldown {
			c.Start = 0
		} else if c.Start+c.Length < now {
			return nil
		} else { // Java counts from now on, and keeps the rest as an int
			c = Cooldown{SkillID: c.SkillID, Start: now, Length: int64(int32(c.Start + c.Length - now))}
		}
		p.Cooldowns = append(p.Cooldowns, c)
		return nil
	}, "SELECT SkillID, StartTime, length FROM cooldowns WHERE charid = ?", p.Char.ID)
}

// Port of the remaining queries of loadCharFromDB, of client/MonsterBook.java loadCards and
// of client/newyear/NewYearCardRecord.java loadPlayerNewYearCards.
func (d *DB) loadRest(ctx context.Context, p *Player) error {
	id, account := p.Char.ID, p.Char.AccountID

	regular, vip := 0, 0
	err := d.each(ctx, func(row character.Row) error {
		var mapID, isVIP int32
		if err := row.Scan(&mapID, &isVIP); err != nil {
			return err
		}
		switch { // Java keeps more than fit, but only these are ever sent
		case isVIP == 1 && vip < len(p.VIPTeleportMaps):
			p.VIPTeleportMaps[vip] = mapID
			vip++
		case isVIP != 1 && regular < len(p.TeleportMaps):
			p.TeleportMaps[regular] = mapID
			regular++
		}
		return nil
	}, "SELECT mapid, vip FROM trocklocations WHERE characterid = ? LIMIT 15", id)
	if err != nil {
		return err
	}

	err = d.each(ctx, func(row character.Row) error {
		var area int32
		var info string
		if err := row.Scan(&area, &info); err != nil {
			return err
		}
		a := AreaInfo{Area: int16(area), Info: info}
		if i := slices.IndexFunc(p.Areas, func(b AreaInfo) bool { return a.Area == b.Area }); i >= 0 {
			p.Areas[i] = a
		} else {
			p.Areas = append(p.Areas, a)
		}
		return nil
	}, "SELECT area, info FROM area_info WHERE charid = ?", id)
	if err != nil {
		return err
	}

	// Blessing of the Fairy
	if _, err := d.one(ctx, []any{&p.LinkedName, &p.LinkedLevel},
		"SELECT name, level FROM characters WHERE accountid = ? AND id != ? ORDER BY level DESC LIMIT 1", account, id); err != nil {
		return err
	}

	err = d.each(ctx, func(row character.Row) error {
		var c MonsterCard
		err := row.Scan(&c.ID, &c.Level)
		p.Cards = append(p.Cards, c)
		return err
	}, "SELECT cardid, level FROM monsterbook WHERE charid = ? ORDER BY cardid ASC", id)
	if err != nil {
		return err
	}

	err = d.each(ctx, func(row character.Row) error {
		var c NewYearCard
		var sender, receiver, message sql.NullString
		err := row.Scan(&c.ID, &c.SenderID, &sender, &c.ReceiverID, &receiver, &message,
			&c.SenderDiscarded, &c.ReceiverDiscarded, &c.Received, &c.SentAt, &c.ReceivedAt)
		c.SenderName, c.ReceiverName, c.Message = sender.String, receiver.String, message.String
		p.NewYearCards = append(p.NewYearCards, c)
		return err
	}, "SELECT id, senderid, sendername, receiverid, receivername, message, senderdiscard, receiverdiscard, received, "+
		"timesent, timereceived FROM newyear WHERE senderid = ? OR receiverid = ?", id, id)
	if err != nil {
		return err
	}

	err = d.each(ctx, func(row character.Row) error {
		var key int32
		var b KeyBinding
		if err := row.Scan(&key, &b.Type, &b.Action); err != nil {
			return err
		}
		p.Keys[key] = b
		return nil
	}, "SELECT `key`, type, action FROM keymap WHERE characterid = ?", id)
	if err != nil {
		return err
	}

	var slots int64
	ok, err := d.one(ctx, []any{&slots}, "SELECT keymap FROM quickslotkeymapped WHERE accountid = ?", account)
	if ok {
		p.Quickslots = longToBytes(slots)
	}
	return err
}

// Port of tools/LongTool.java LongToBytes.
func longToBytes(n int64) (b [8]byte) {
	for i := len(b) - 1; i >= 0; i-- {
		b[i] = byte(n)
		n >>= 8
	}
	return b
}

// Notes returns the notes left for a character.
// Port of database/note/NoteDao.java findAllByTo.
func (d *DB) Notes(ctx context.Context, name string) ([]Note, error) {
	var notes []Note
	err := d.each(ctx, func(row character.Row) error {
		var n Note
		err := row.Scan(&n.ID, &n.From, &n.Message, &n.SentAt, &n.Fame)
		notes = append(notes, n)
		return err
	}, "SELECT id, `from`, message, timestamp, fame FROM notes WHERE deleted = 0 AND `to` = ?", name)
	return notes, err
}

// DeleteNote marks a note as deleted and returns its fame, or 0 if already gone.
// Port of database/note/NoteDao.java delete.
func (d *DB) DeleteNote(ctx context.Context, id int32) (int32, error) {
	var fame int32
	ok, err := d.one(ctx, []any{&fame}, "SELECT fame FROM notes WHERE deleted = 0 AND id = ?", id)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, nil
	}
	_, err = d.sql.ExecContext(ctx, "UPDATE notes SET deleted = 1 WHERE id = ?", id)
	if err != nil {
		return 0, err
	}
	return fame, nil
}

// SendNote stores a new note. Port of database/note/NoteDao.java save.
func (d *DB) SendNote(ctx context.Context, message, from, to string, sentAt int64, fame int32) error {
	_, err := d.sql.ExecContext(ctx,
		"INSERT INTO notes (`message`, `from`, `to`, `timestamp`, `fame`, `deleted`) VALUES (?, ?, ?, ?, ?, 0)",
		message, from, to, sentAt, fame)
	return err
}

// TakeParcelNotice looks for new parcels and marks them as told about.
// Port of the database part of PlayerLoggedinHandler.java showDueyNotification.
func (d *DB) TakeParcelNotice(ctx context.Context, characterID int32) (arrived, quick bool, err error) {
	var kind sql.Null[int32]
	arrived, err = d.one(ctx, []any{&kind},
		"SELECT Type FROM dueypackages WHERE ReceiverId = ? AND Checked = 1 ORDER BY Type DESC", characterID)
	if err != nil || !arrived {
		return false, false, err
	}
	if _, err := d.sql.ExecContext(ctx, "UPDATE dueypackages SET Checked = 0 WHERE ReceiverId = ?", characterID); err != nil {
		return false, false, err
	}
	return true, kind.V == 1, nil
}

// SetLastLogout stores when a character left. Port of client/Character.java logOff.
func (d *DB) SetLastLogout(ctx context.Context, characterID int32, at time.Time) error {
	_, err := d.sql.ExecContext(ctx, "UPDATE characters SET lastLogoutTime = ? WHERE id = ?", at, characterID)
	return err
}
