package database

// The settings of the pools.
// Port of tools/DatabaseConnection.java getConfig and initializeConnectionPool.

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"
)

var poolSize atomic.Int64

// SetPoolSize sets config.yaml's DB_POOL_SIZE, for the pools opened from now on. Zero or
// less leaves Java's fallback, ten.
func SetPoolSize(n int) {
	if n <= 0 {
		n = 10
	}
	poolSize.Store(int64(n))
}

// PoolSize is how many connections a pool may hold.
func PoolSize() int {
	if n := poolSize.Load(); n > 0 {
		return int(n)
	}
	return maxConns
}

// Await tries the database until it answers, for as long as wait, which is config.yaml's
// INIT_CONNECTION_POOL_TIMEOUT: a database that is still starting is waited for.
func Await(ctx context.Context, dsn string, wait time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		db, err := Open(ctx, dsn)
		if err == nil {
			return db.Close()
		}
		slog.Debug("the database does not answer yet", "err", err)
		select {
		case <-ctx.Done():
			return fmt.Errorf("database: gave up after %s: %w", wait, err)
		case <-time.After(min(time.Second, wait/10+time.Millisecond)):
		}
	}
}
