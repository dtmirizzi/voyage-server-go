// Package database is the MySQL access layer. It uses the Java server's schema
// (made by its Liquibase changelog) and the Java server's queries.
package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/go-sql-driver/mysql"
)

// DefaultDSN is the dockerized Java server's database.
const DefaultDSN = "root@tcp(127.0.0.1:3307)/voyage"

// maxConns is config.yaml's DB_POOL_SIZE as it ships, for those that read no config.
const maxConns = 30

// ErrNotFound means a query that should give one row gave none.
var ErrNotFound = errors.New("database: no such row")

// DB is the connection pool. It is safe for concurrent use.
// Port of tools/DatabaseConnection.java.
type DB struct {
	sql *sql.DB
}

// DSNFromEnv returns VOYAGE_DB, or DefaultDSN when it is unset.
func DSNFromEnv() string {
	if dsn := os.Getenv("VOYAGE_DB"); dsn != "" {
		return dsn
	}
	return DefaultDSN
}

// Open connects to dsn and pings it. Timestamps are read and written as UTC, which
// is the time zone of both the Java server and MySQL in the container.
// Port of tools/DatabaseConnection.java initializeConnectionPool.
func Open(ctx context.Context, dsn string) (*DB, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("database: parse DSN: %w", err)
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	pool := sql.OpenDB(connector)
	pool.SetMaxOpenConns(PoolSize())
	pool.SetMaxIdleConns(PoolSize())
	pool.SetConnMaxLifetime(30 * time.Minute)
	if err := pool.PingContext(ctx); err != nil {
		_ = pool.Close()
		return nil, fmt.Errorf("database: connect: %w", err)
	}
	return &DB{sql: pool}, nil
}

// Close closes the pool.
func (d *DB) Close() error {
	return d.sql.Close()
}

// scanOne runs a one-row query and maps "no row" to ErrNotFound.
func (d *DB) scanOne(ctx context.Context, query string, args []any, dest ...any) error {
	err := d.sql.QueryRowContext(ctx, query, args...).Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (d *DB) exec(ctx context.Context, query string, args ...any) error {
	_, err := d.sql.ExecContext(ctx, query, args...)
	return err
}
