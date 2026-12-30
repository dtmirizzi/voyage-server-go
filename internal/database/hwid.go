package database

import (
	"context"
	"fmt"
	"time"
)

// The hwidaccounts table: the machines an account has logged in from. Port of
// net/server/coordinator/session/SessionDAO.java.

// HWIDRelevance is one machine of an account and how often it was used.
type HWIDRelevance struct {
	HWID      string
	Relevance int
}

// HWIDsOfAccount is SessionDAO.getHwidRelevance.
func (d *DB) HWIDsOfAccount(ctx context.Context, accountID int32) ([]HWIDRelevance, error) {
	rows, err := d.sql.QueryContext(ctx, "SELECT hwid, relevance FROM hwidaccounts WHERE accountid = ?", accountID)
	if err != nil {
		return nil, fmt.Errorf("database: hwids of account %d: %w", accountID, err)
	}
	defer func() { _ = rows.Close() }()
	var all []HWIDRelevance
	for rows.Next() {
		var r HWIDRelevance
		if err := rows.Scan(&r.HWID, &r.Relevance); err != nil {
			return nil, fmt.Errorf("database: hwids of account %d: %w", accountID, err)
		}
		all = append(all, r)
	}
	return all, rows.Err()
}

// RegisterHWID is SessionDAO.registerAccountAccess.
func (d *DB) RegisterHWID(ctx context.Context, accountID int32, hwid string, expiry time.Time) error {
	_, err := d.sql.ExecContext(ctx, "INSERT INTO hwidaccounts (accountid, hwid, expiresat) VALUES (?, ?, ?)",
		accountID, hwid, expiry.UTC())
	if err != nil {
		return fmt.Errorf("database: register hwid of account %d: %w", accountID, err)
	}
	return nil
}

// TouchHWID is SessionDAO.updateAccountAccess.
func (d *DB) TouchHWID(ctx context.Context, accountID int32, hwid string, expiry time.Time, relevance int) error {
	_, err := d.sql.ExecContext(ctx,
		"UPDATE hwidaccounts SET relevance = ?, expiresat = ? WHERE accountid = ? AND hwid LIKE ?",
		relevance, expiry.UTC(), accountID, hwid)
	if err != nil {
		return fmt.Errorf("database: update hwid of account %d: %w", accountID, err)
	}
	return nil
}

// DeleteExpiredHWIDs is SessionDAO.deleteExpiredHwidAccounts.
func (d *DB) DeleteExpiredHWIDs(ctx context.Context) error {
	if _, err := d.sql.ExecContext(ctx, "DELETE FROM hwidaccounts WHERE expiresat < CURRENT_TIMESTAMP"); err != nil {
		return fmt.Errorf("database: delete expired hwids: %w", err)
	}
	return nil
}
