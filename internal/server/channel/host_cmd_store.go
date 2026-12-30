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
