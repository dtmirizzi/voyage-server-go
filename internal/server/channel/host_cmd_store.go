package channel

import (
	"context"
	"database/sql"
	"errors"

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
