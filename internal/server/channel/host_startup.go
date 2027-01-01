package channel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/config"
)

// What the server does to the database before it is open. Port of the database part of
// net/server/Server.java init, and of the family reset in the constructor of
// net/server/world/World.java. Coupon rates are in coupons.go, and there are no cash ids to
// load, as the database numbers pets and rings.

// Maintain tidies the database. It is for when the server starts, before anyone can log in.
// game holds config.yaml's switches; without it they are the shipped file's.
func (d *DB) Maintain(ctx context.Context, now time.Time, log *slog.Logger, game ...*config.ServerConfig) error {
	switches := &shippedGame
	if len(game) > 0 {
		switches = game[0]
	}
	var coupons error
	if switches.UseClearOutdatedCoupons {
		coupons = cleanNxcodeCoupons(ctx, d.sql, now)
	}
	return errors.Join(
		execute(ctx, d.sql, "log everyone out", "UPDATE accounts SET loggedin = 0"),
		execute(ctx, d.sql, "close the merchants", "UPDATE characters SET HasMerchant = 0"),
		coupons,
		applyNameChanges(ctx, d.sql, now, log),
		applyWorldTransfers(ctx, d.sql, now, switches.AllowCashShopWorldTransfer, log),
		resetFamilyUse(ctx, d.sql, now),
	)
}

func execute(ctx context.Context, db *sql.DB, what, query string, args ...any) error {
	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("channel: %s: %w", what, err)
	}
	return nil
}

// nxcodeKept is how long after it expired a code is deleted, with what it gave.
const nxcodeKept = 14 * day

// Port of Server.java cleanNxcodeCoupons, for USE_CLEAR_OUTDATED_COUPONS.
func cleanNxcodeCoupons(ctx context.Context, db *sql.DB, now time.Time) error {
	before := now.Add(-nxcodeKept).UnixMilli()
	if err := execute(ctx, db, "delete the items of old codes",
		"DELETE FROM nxcode_items WHERE codeid IN (SELECT id FROM nxcode WHERE expiration <= ?)", before); err != nil {
		return err
	}
	return execute(ctx, db, "delete old codes", "DELETE FROM nxcode WHERE expiration <= ?", before)
}

type statement struct {
	query string
	args  []any
}

func inTurn(ctx context.Context, tx *sql.Tx, all []statement) error {
	for _, s := range all {
		if _, err := tx.ExecContext(ctx, s.query, s.args...); err != nil {
			return err
		}
	}
	return nil
}

// applyNameChanges renames the characters that asked for it. One that fails is left for
// next time. Port of Server.java applyAllNameChanges and client/Character.java doNameChange.
func applyNameChanges(ctx context.Context, db *sql.DB, now time.Time, log *slog.Logger) error {
	type change struct {
		id, cid  int32
		old, new string
	}
	rows, err := db.QueryContext(ctx, "SELECT id, characterid, `old`, `new` FROM namechanges WHERE completionTime IS NULL")
	if err != nil {
		return fmt.Errorf("channel: pending name changes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var pending []change
	for rows.Next() {
		var c change
		if err := rows.Scan(&c.id, &c.cid, &c.old, &c.new); err != nil {
			return fmt.Errorf("channel: pending name changes: %w", err)
		}
		pending = append(pending, c)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("channel: pending name changes: %w", err)
	}
	for _, c := range pending {
		err := inTx(ctx, db, func(tx *sql.Tx) error {
			return inTurn(ctx, tx, []statement{
				{"UPDATE characters SET name = ? WHERE id = ?", []any{c.new, c.cid}},
				{"UPDATE rings SET partnername = ? WHERE partnername = ?", []any{c.new, c.old}},
				{"UPDATE namechanges SET completionTime = ? WHERE id = ?", []any{now, c.id}},
			})
		})
		if err != nil {
			log.Error("could not apply a name change", "character", c.cid, "err", err)
		} else {
			log.Info("name change applied", "from", c.old, "to", c.new)
		}
	}
	return nil
}

type worldMove struct{ id, cid, from, to int32 }

// applyWorldTransfers moves the characters that asked for it, and drops the requests of those
// who may no longer move.
// Port of Server.java applyAllWorldTransfers and client/Character.java doWorldTransfer.
func applyWorldTransfers(ctx context.Context, db *sql.DB, now time.Time, allowed bool, log *slog.Logger) error {
	rows, err := db.QueryContext(ctx, "SELECT id, characterid, `from`, `to` FROM worldtransfers WHERE completionTime IS NULL")
	if err != nil {
		return fmt.Errorf("channel: pending world transfers: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var pending []worldMove
	for rows.Next() {
		var m worldMove
		if err := rows.Scan(&m.id, &m.cid, &m.from, &m.to); err != nil {
			return fmt.Errorf("channel: pending world transfers: %w", err)
		}
		pending = append(pending, m)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("channel: pending world transfers: %w", err)
	}
	for _, m := range pending {
		why, err := "World transfers disabled.", error(nil) // ALLOW_CASHSHOP_WORLD_TRANSFER
		if allowed {
			why, err = transferRefusal(ctx, db, m)
		}
		switch {
		case err != nil:
			log.Error("could not check a world transfer", "character", m.cid, "err", err)
		case why != "":
			log.Info("world transfer canceled", "character", m.cid, "reason", why)
			if err := execute(ctx, db, "cancel a world transfer", "DELETE FROM worldtransfers WHERE id = ?", m.id); err != nil {
				log.Error("could not cancel a world transfer", "character", m.cid, "err", err)
			}
		default:
			if err := moveWorld(ctx, db, m, now); err != nil {
				log.Error("could not apply a world transfer", "character", m.cid, "err", err)
			} else {
				log.Info("world transfer applied", "character", m.cid, "from", m.from, "to", m.to)
			}
		}
	}
	return nil
}

// transferRefusal is why a character may not move, or "".
// Port of client/Character.java checkWorldTransferEligibility with the connection.
func transferRefusal(ctx context.Context, db *sql.DB, m worldMove) (string, error) {
	var account, level, guild, guildRank, partner, family int32
	err := db.QueryRowContext(ctx, "SELECT accountid, level, guildid, guildrank, partnerId, familyId FROM characters WHERE id = ?", m.cid).
		Scan(&account, &level, &guild, &guildRank, &partner, &family)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "Character does not exist.", nil
	case err != nil:
		return "", err
	case level < 20:
		return "Character is under level 20.", nil
	case family != -1:
		return "Character is in family.", nil
	case partner != 0:
		return "Character is married.", nil
	case guild != 0 && guildRank < 2:
		return "Character is the leader of a guild.", nil
	}
	var banned time.Time
	err = db.QueryRowContext(ctx, "SELECT tempban FROM accounts WHERE id = ?", account).Scan(&banned)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "Account does not exist.", nil
	case err != nil:
		return "", err
	// DefaultDates.java getTempban, the value of one never banned
	case banned.Format(time.DateTime) != "2005-05-11 00:00:00":
		return "Account has been banned.", nil
	}
	var there int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM characters WHERE accountid = ? AND world = ?", account, m.to).Scan(&there); err != nil {
		return "", err
	}
	if there >= 3 {
		return "Too many characters on destination world.", nil
	}
	return "", nil
}

// Port of client/Character.java doWorldTransfer. A transferred character takes at most a
// million mesos, and leaves its guild and buddies.
func moveWorld(ctx context.Context, db *sql.DB, m worldMove, now time.Time) error {
	return inTx(ctx, db, func(tx *sql.Tx) error {
		return inTurn(ctx, tx, []statement{
			{"UPDATE characters SET world = ?, meso = LEAST(meso, 1000000), guildid = 0, guildrank = 5 WHERE id = ?", []any{m.to, m.cid}},
			{"DELETE FROM buddies WHERE characterid = ? OR buddyid = ?", []any{m.cid, m.cid}},
			{"UPDATE worldtransfers SET completionTime = ? WHERE id = ?", []any{now, m.id}},
		})
	})
}
