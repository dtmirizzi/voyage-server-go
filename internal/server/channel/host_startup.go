package channel

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Startup maintenance
//
// Port of the one-time database operations in Server.java init():
//   setAllLoggedOut, setAllMerchantsInactive, cleanNxcodeCoupons,
//   applyAllNameChanges, applyAllWorldTransfers.
// ---------------------------------------------------------------------------

// startupTasks runs once when the first channel starts up.
var startupOnce sync.Once

// runStartupTasks executes the one-time database maintenance tasks.
// It runs once across all channels.  Port of Server.java init.
func (srv *Server) runStartupTasks(ctx context.Context) {
	startupOnce.Do(func() {
		srv.log.Info("running startup maintenance tasks")
		db, ok := srv.store.(*DB)
		if !ok || db == nil || db.sql == nil {
			srv.log.Warn("no database for startup tasks")
			return
		}
		if err := setAllLoggedOut(ctx, db.sql); err != nil {
			srv.log.Error("startup: setAllLoggedOut failed", "err", err)
		}
		if err := setAllMerchantsInactive(ctx, db.sql); err != nil {
			srv.log.Error("startup: setAllMerchantsInactive failed", "err", err)
		}
		if err := cleanNxcodeCoupons(ctx, db.sql); err != nil {
			srv.log.Error("startup: cleanNxcodeCoupons failed", "err", err)
		}
		if err := applyAllNameChanges(ctx, db.sql); err != nil {
			srv.log.Error("startup: applyAllNameChanges failed", "err", err)
		}
		if err := applyAllWorldTransfers(ctx, db.sql); err != nil {
			srv.log.Error("startup: applyAllWorldTransfers failed", "err", err)
		}
		srv.log.Info("startup maintenance done")
	})
}

// setAllLoggedOut resets every account's loggedin state.  Port of
// Server.java setAllLoggedOut: "UPDATE accounts SET loggedin = 0".
func setAllLoggedOut(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, "UPDATE accounts SET loggedin = 0")
	return err
}

// setAllMerchantsInactive clears HasMerchant for every character.  Port of
// Server.java setAllMerchantsInactive: "UPDATE characters SET HasMerchant = 0".
func setAllMerchantsInactive(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, "UPDATE characters SET HasMerchant = 0")
	return err
}

// cleanNxcodeCoupons deletes nxcode rows and their items whose expiration has
// passed (14 days).  Port of Server.java cleanNxcodeCoupons.
func cleanNxcodeCoupons(ctx context.Context, db *sql.DB) error {
	cutoff := time.Now().AddDate(0, 0, -14)

	rows, err := db.QueryContext(ctx, "SELECT id FROM nxcode WHERE expiration <= ?", cutoff.UnixMilli())
	if err != nil {
		// Table may not exist; that is fine.
		if isTableNotFound(err) {
			return nil
		}
		return err
	}
	defer func() { _ = rows.Close() }()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	_ = rows.Close()

	if len(ids) == 0 {
		return nil
	}

	// Delete nxcode_items rows for expired codes.
	_, err = db.ExecContext(ctx,
		"DELETE FROM nxcode_items WHERE codeid IN ("+placeholders(len(ids))+")",
		int64sToAny(ids)...)
	if err != nil {
		return err
	}

	// Delete nxcode rows themselves.
	_, err = db.ExecContext(ctx, "DELETE FROM nxcode WHERE expiration <= ?", cutoff.UnixMilli())
	return err
}

// applyAllNameChanges executes pending name changes whose completion time has
// passed.  Port of Server.java applyAllNameChanges (the pending name-changes
// query in TransferNameHandler.java / Server.java init).
func applyAllNameChanges(ctx context.Context, db *sql.DB) error {
	now := time.Now()
	rows, err := db.QueryContext(ctx,
		"SELECT id, characterid, old, new FROM namechanges WHERE completionTime <= ? AND status = 'pending'",
		now)
	if err != nil {
		if isTableNotFound(err) {
			return nil
		}
		return err
	}
	defer func() { _ = rows.Close() }()

	type nameChange struct {
		id          int64
		characterID int32
		oldName     string
		newName     string
	}
	var changes []nameChange
	for rows.Next() {
		var nc nameChange
		if err := rows.Scan(&nc.id, &nc.characterID, &nc.oldName, &nc.newName); err != nil {
			return err
		}
		changes = append(changes, nc)
	}
	_ = rows.Close()

	for _, nc := range changes {
		// Apply the name change to the character.
		if _, err := db.ExecContext(ctx,
			"UPDATE characters SET name = ? WHERE id = ?", nc.newName, nc.characterID); err != nil {
			slog.Error("startup: name change failed", "id", nc.id, "character", nc.characterID, "newName", nc.newName, "err", err)
			continue
		}
		// Mark the name change as completed.
		if _, err := db.ExecContext(ctx,
			"UPDATE namechanges SET status = 'completed' WHERE id = ?", nc.id); err != nil {
			slog.Error("startup: mark name change failed", "id", nc.id, "err", err)
		}
	}
	return nil
}

// applyAllWorldTransfers executes pending world transfers whose completion time
// has passed.  Port of Server.java applyAllWorldTransfers.
func applyAllWorldTransfers(ctx context.Context, db *sql.DB) error {
	now := time.Now()
	rows, err := db.QueryContext(ctx,
		"SELECT id, characterid, fromWorld, toWorld FROM worldtransfers WHERE completionTime <= ? AND status = 'pending'",
		now)
	if err != nil {
		if isTableNotFound(err) {
			return nil
		}
		return err
	}
	defer func() { _ = rows.Close() }()

	type worldTransfer struct {
		id          int64
		characterID int32
		fromWorld   int
		toWorld     int
	}
	var transfers []worldTransfer
	for rows.Next() {
		var wt worldTransfer
		if err := rows.Scan(&wt.id, &wt.characterID, &wt.fromWorld, &wt.toWorld); err != nil {
			return err
		}
		transfers = append(transfers, wt)
	}
	_ = rows.Close()

	for _, wt := range transfers {
		// Update the character's world.
		if _, err := db.ExecContext(ctx,
			"UPDATE characters SET world = ? WHERE id = ?", wt.toWorld, wt.characterID); err != nil {
			slog.Error("startup: world transfer failed", "id", wt.id, "character", wt.characterID, "err", err)
			continue
		}
		// Mark the transfer as completed.
		if _, err := db.ExecContext(ctx,
			"UPDATE worldtransfers SET status = 'completed' WHERE id = ?", wt.id); err != nil {
			slog.Error("startup: mark world transfer failed", "id", wt.id, "err", err)
		}
	}
	return nil
}

// isTableNotFound returns true when err means the table does not exist.
// Port of the way Java's try/catch handles missing tables silently.
func isTableNotFound(err error) bool {
	if err == nil {
		return false
	}
	// MySQL error 1146: "Table doesn't exist"
	msg := err.Error()
	return containsString(msg, "1146") || containsString(msg, "doesn't exist") || containsString(msg, "Table")
}

func containsString(s, sub string) bool {
	return len(s) >= len(sub) && searchString(s, sub)
}

func searchString(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// int64sToAny converts []int64 to []any for sql.ExecContext.
func int64sToAny(ids []int64) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}
