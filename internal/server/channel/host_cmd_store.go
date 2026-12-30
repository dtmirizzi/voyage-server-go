package channel

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// What commands ask of the database. A store that lacks a part cannot do what needs it.

// rewardStore keeps the reward and vote points of accounts.
type rewardStore interface {
	voteStore
	RewardPoints(ctx context.Context, accountID int32) (int32, error)
	SetRewardPoints(ctx context.Context, accountID, points int32) error
}

// rankStore is the query of the ranking of a world.
type rankStore interface {
	WorldRanking(ctx context.Context, world int32) ([]rankEntry, error)
}

var (
	_ rewardStore = (*DB)(nil)
	_ rankStore   = (*DB)(nil)
)

// RewardPoints is accounts.rewardpoints, -1 where there is no such account.
func (d *DB) RewardPoints(ctx context.Context, accountID int32) (int32, error) {
	var points int32
	err := d.sql.QueryRowContext(ctx, "SELECT rewardpoints FROM accounts WHERE id = ?", accountID).Scan(&points)
	if errors.Is(err, sql.ErrNoRows) {
		return -1, nil
	}
	return points, err
}

// SetRewardPoints saves them. Port of client/Character.java setRewardPoints.
func (d *DB) SetRewardPoints(ctx context.Context, accountID, points int32) error {
	_, err := d.sql.ExecContext(ctx, "UPDATE accounts SET rewardpoints = ? WHERE id = ?", points, accountID)
	return err
}

// WorldRanking is net/server/Server.java loadPlayerRankingFromDB.
func (d *DB) WorldRanking(ctx context.Context, world int32) (list []rankEntry, err error) {
	err = d.each(ctx, func(row character.Row) error {
		var e rankEntry
		err := row.Scan(&e.name, &e.level)
		list = append(list, e)
		return err
	}, "SELECT `characters`.`name`, `characters`.`level` FROM `characters` LEFT JOIN accounts ON accounts.id = characters.accountid"+
		" WHERE `characters`.`gm` < 2 AND `accounts`.`banned` = '0' AND `characters`.`world` = ?"+
		" ORDER BY level DESC, exp DESC, lastExpGainTime ASC LIMIT 50", world)
	return list, err
}

// banStore is what !ban and !unban change.
type banStore interface {
	Ban(ctx context.Context, name, reason string) (bool, error)
	BanAccount(ctx context.Context, accountID int32, reason string) error
	Unban(ctx context.Context, name string) error
}

var _ banStore = (*DB)(nil)

// BanAccount bans a player that is here: the addresses of its network cards that no
// filter lets through, and then the account.
// Port of client/Client.java banMacs and client/Character.java ban(String).
func (d *DB) BanAccount(ctx context.Context, accountID int32, reason string) error {
	var macs sql.NullString
	err := d.sql.QueryRowContext(ctx, "SELECT macs FROM accounts WHERE id = ?", accountID).Scan(&macs)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var filters []*regexp.Regexp
	err = d.each(ctx, func(row character.Row) error {
		var filter string
		if err := row.Scan(&filter); err != nil {
			return err
		}
		re, err := regexp.Compile("^(?:" + filter + ")$") // String.matches
		filters = append(filters, re)
		return err
	}, "SELECT filter FROM macfilters")
	if err != nil {
		return err
	}
	for _, mac := range strings.Split(macs.String, ", ") {
		if mac == "" || slices.ContainsFunc(filters, func(re *regexp.Regexp) bool { return re.MatchString(mac) }) {
			continue
		}
		// Java stops at the first one that is banned already; here the others are banned too.
		if _, err := d.sql.ExecContext(ctx, "INSERT IGNORE INTO macbans (mac, aid) VALUES (?, ?)",
			mac, strconv.Itoa(int(accountID))); err != nil {
			return err
		}
	}
	_, err = d.sql.ExecContext(ctx, "UPDATE accounts SET banned = 1, banreason = ? WHERE id = ?", reason, accountID)
	return err
}

// Unban is the port of client/command/commands/gm3/UnBanCommand.java, which changes
// nothing for a name that nobody has.
func (d *DB) Unban(ctx context.Context, name string) error {
	account := int32(-1)
	err := d.sql.QueryRowContext(ctx, "SELECT accountid FROM characters WHERE name = ?", name).Scan(&account)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	for _, query := range []string{
		"UPDATE accounts SET banned = -1 WHERE id = ?",
		"DELETE FROM ipbans WHERE aid = ?",
		"DELETE FROM macbans WHERE aid = ?",
	} {
		if _, err := d.sql.ExecContext(ctx, query, account); err != nil {
			return err
		}
	}
	return nil
}

// plife is a row of the table of that name: life that game masters have placed on a map.
type plife struct {
	Life, CY, F, FH, RX0, RX1, X, Y, Hide, MobTime, Team int32
	Type                                                 string // "m" for a monster, "n" for an NPC
}

// plifeStore keeps what !pnpc and !pmob place.
type plifeStore interface {
	MapLife(ctx context.Context, world, mapID int32) ([]plife, error)
	AddMapLife(ctx context.Context, world, mapID int32, life plife) error
	// RemoveMapLife takes out and returns those of a type that have the id, or without
	// one, -1, those within 50 of a place.
	RemoveMapLife(ctx context.Context, world, mapID int32, kind string, id int32, at packet.Point) ([]plife, error)
}

// playerNPCRemover takes out the player NPCs of a name.
type playerNPCRemover interface {
	DeletePlayerNPCs(ctx context.Context, name string) error
}

var (
	_ plifeStore       = (*DB)(nil)
	_ playerNPCRemover = (*DB)(nil)
)

const plifeColumns = "life, f, fh, cy, rx0, rx1, type, x, y, mobtime, hide, team"

func (d *DB) plifeWhere(ctx context.Context, where string, args ...any) (list []plife, err error) {
	err = d.each(ctx, func(row character.Row) error {
		var l plife
		err := row.Scan(&l.Life, &l.F, &l.FH, &l.CY, &l.RX0, &l.RX1, &l.Type, &l.X, &l.Y, &l.MobTime, &l.Hide, &l.Team)
		list = append(list, l)
		return err
	}, "SELECT "+plifeColumns+" FROM plife WHERE "+where, args...)
	return list, err
}

// MapLife is server/maps/MapFactory.java loadLifeFromDb.
func (d *DB) MapLife(ctx context.Context, world, mapID int32) ([]plife, error) {
	return d.plifeWhere(ctx, "map = ? AND world = ?", mapID, world)
}

// AddMapLife is the insert of PmobCommand.java and PnpcCommand.java, which leave team out.
func (d *DB) AddMapLife(ctx context.Context, world, mapID int32, l plife) error {
	_, err := d.sql.ExecContext(ctx, "INSERT INTO plife (life, f, fh, cy, rx0, rx1, type, x, y, world, map, mobtime, hide)"+
		" VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		l.Life, l.F, l.FH, l.CY, l.RX0, l.RX1, l.Type, l.X, l.Y, world, mapID, l.MobTime, l.Hide)
	return err
}

// RemoveMapLife is the delete of PmobRemoveCommand.java and PnpcRemoveCommand.java.
func (d *DB) RemoveMapLife(ctx context.Context, world, mapID int32, kind string, id int32, at packet.Point) ([]plife, error) {
	where, args := "world = ? AND map = ? AND type LIKE ? AND life = ?", []any{world, mapID, kind, id}
	if id <= -1 {
		where = "world = ? AND map = ? AND type LIKE ? AND x >= ? AND x <= ? AND y >= ? AND y <= ?"
		args = []any{world, mapID, kind, at.X - 50, at.X + 50, at.Y - 50, at.Y + 50}
	}
	list, err := d.plifeWhere(ctx, where, args...)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	if _, err := d.sql.ExecContext(ctx, "DELETE FROM plife WHERE "+where, args...); err != nil {
		return nil, err
	}
	return list, nil
}

// DeletePlayerNPCs is server/life/PlayerNPC.java removePlayerNPCInternal for all maps.
func (d *DB) DeletePlayerNPCs(ctx context.Context, name string) error {
	for _, query := range []string{
		"DELETE FROM playernpcs_equip WHERE npcid IN (SELECT id FROM playernpcs WHERE name LIKE ?)",
		"DELETE FROM playernpcs WHERE name LIKE ?",
	} {
		if _, err := d.sql.ExecContext(ctx, query, name); err != nil {
			return err
		}
	}
	return nil
}

// playerNPCBulk is what !spawnallpnpcs and !eraseallpnpcs ask.
type playerNPCBulk interface {
	PlayerNPCSeeds(ctx context.Context, world int32) ([]playerNPCSeed, error)
	EraseAllPlayerNPCs(ctx context.Context) error
}

// accountNamer knows the name an account logs in with.
type accountNamer interface {
	AccountName(ctx context.Context, accountID int32) (string, error)
}

var (
	_ playerNPCBulk = (*DB)(nil)
	_ accountNamer  = (*DB)(nil)
)

// AccountName is accounts.name.
func (d *DB) AccountName(ctx context.Context, accountID int32) (name string, err error) {
	err = d.sql.QueryRowContext(ctx, "SELECT name FROM accounts WHERE id = ?", accountID).Scan(&name)
	return name, err
}

// PlayerNPCSeeds is what every character of a world would look like as a player NPC, by
// account and character id. Port of net/server/world/World.java
// loadAndGetAllCharactersView, and of what server/life/PlayerNPC.java takes of a character.
func (d *DB) PlayerNPCSeeds(ctx context.Context, world int32) (seeds []playerNPCSeed, err error) {
	var ids []int32
	err = d.each(ctx, func(row character.Row) error {
		var id, job int32
		s := playerNPCSeed{world: world, equips: map[int16]int32{}}
		err := row.Scan(&id, &s.name, &s.hair, &s.face, &s.skin, &s.gender, &job)
		s.job = character.Job(job)
		ids, seeds = append(ids, id), append(seeds, s)
		return err
	}, "SELECT id, name, hair, face, skincolor, gender, job FROM characters WHERE world = ? ORDER BY accountid, id", world)
	if err != nil {
		return nil, err
	}
	for i, id := range ids {
		err = d.each(ctx, func(row character.Row) error {
			var position int16
			var item int32
			if err := row.Scan(&position, &item); err != nil {
				return err
			}
			if wornInLook(position) {
				seeds[i].equips[position] = item
			}
			return nil
		}, "SELECT position, itemid FROM inventoryitems WHERE type = 1 AND characterid = ? AND inventorytype = -1", id)
		if err != nil {
			return nil, err
		}
	}
	return seeds, nil
}

// EraseAllPlayerNPCs is the database's part of PlayerNPC.java removeAllPlayerNPC.
func (d *DB) EraseAllPlayerNPCs(ctx context.Context) error {
	for _, table := range []string{"playernpcs", "playernpcs_equip", "playernpcs_field"} {
		if _, err := d.sql.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return err
		}
	}
	return nil
}
