package loadgen

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

// ExternalSeed seeds throwaway accounts and characters straight into an existing
// MySQL so the synthetic clients can log in to a server that runs in another
// process — the Java server, or a separately started Go server. Close removes
// every row it made.
//
// It is the same seeding the in-process stack uses, so a run against either
// server works from identical data.
type ExternalSeed struct {
	rawDB *sql.DB
	creds []Credentials
}

// SeedExternal creates count throwaway accounts (each with one character on
// mapID) in the database at dsn. Call Close when the run is over.
func SeedExternal(ctx context.Context, dsn string, count int, mapID int32) (*ExternalSeed, error) {
	if dsn == "" {
		return nil, fmt.Errorf("loadgen: SeedExternal needs a DSN")
	}
	if mapID == 0 {
		mapID = DefaultMapID
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("loadgen: open db: %w", err)
	}
	db.SetConnMaxLifetime(30 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("loadgen: ping db: %w", err)
	}
	creds, err := seedThrowawayPlayers(ctx, db, count, mapID)
	if err != nil {
		cleanupSeed(db, creds)
		_ = db.Close()
		return nil, err
	}
	return &ExternalSeed{rawDB: db, creds: creds}, nil
}

// Credentials returns the seeded accounts, in order.
func (s *ExternalSeed) Credentials() []Credentials { return s.creds }

// Close removes the seeded accounts, their characters and skills, and closes the
// connection.
func (s *ExternalSeed) Close() error {
	cleanupSeed(s.rawDB, s.creds)
	return s.rawDB.Close()
}

func cleanupSeed(db *sql.DB, creds []Credentials) {
	if db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, c := range creds {
		if c.CharID > 0 {
			_, _ = db.ExecContext(ctx, "DELETE FROM skills WHERE characterid = ?", c.CharID)
			_, _ = db.ExecContext(ctx, "DELETE FROM characters WHERE id = ? AND name = ?", c.CharID, c.Username)
		}
		if c.AccountID > 0 {
			_, _ = db.ExecContext(ctx, "DELETE FROM accounts WHERE id = ? AND name = ?", c.AccountID, c.Username)
		}
	}
}
