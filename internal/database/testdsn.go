package database

import "os"

// TestDSN is the database that tests may write to: VOYAGE_TEST_DB, which is never set by
// default. Without it the address is one that refuses the connection, so that database
// tests skip instead of writing to whatever server happens to run on this machine.
func TestDSN() string {
	if dsn := os.Getenv("VOYAGE_TEST_DB"); dsn != "" {
		return dsn
	}
	return "nobody@tcp(127.0.0.1:1)/none?parseTime=true"
}
