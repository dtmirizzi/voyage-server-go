package database

import (
	"errors"
	"os"
	"testing"

	"github.com/go-sql-driver/mysql"
)

// openLive connects to the running server's database in sessions that MySQL makes
// read-only, so nothing here can change it. Without VOYAGE_DB an unreachable database
// skips the test.
func openLive(t *testing.T) *DB {
	t.Helper()
	cfg, err := mysql.ParseDSN(TestDSN())
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Apply(mysql.AddParam("transaction_read_only", "1")); err != nil {
		t.Fatal(err)
	}
	db, err := Open(t.Context(), cfg.FormatDSN())
	if err != nil {
		if os.Getenv("VOYAGE_TEST_DB") == "" {
			t.Skipf("no database: %v", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestLiveSessionsAreReadOnly(t *testing.T) {
	db := openLive(t)
	err := db.ClearLoginState(t.Context(), -1) // no such account, should the guard fail
	var refused *mysql.MySQLError
	if !errors.As(err, &refused) || refused.Number != 1792 { // ER_CANT_EXECUTE_IN_READ_ONLY_TRANSACTION
		t.Fatalf("a write gave %v, want MySQL error 1792", err)
	}
}

func TestLiveAccount(t *testing.T) {
	db := openLive(t)
	ctx := t.Context()
	a, err := db.AccountByName(ctx, "ADMIN")
	if errors.Is(err, ErrNotFound) {
		t.Skip("no admin account")
	}
	if err != nil {
		t.Fatal(err)
	}
	if a.ID <= 0 || a.Password == "" || a.Banned || a.Bot {
		t.Errorf("admin: id %d, banned %v, bot %v", a.ID, a.Banned, a.Bot)
	}
	if state, _, err := db.AccountLoginState(ctx, a.ID); err != nil || state < NotLoggedIn || state > LoggedIn {
		t.Errorf("login state %d, err %v", state, err)
	}
	if until, err := db.TempBan(ctx, a.ID); err != nil || !until.IsZero() {
		t.Errorf("temporary ban until %v, err %v", until, err)
	}
	if reason, err := db.BanReason(ctx, a.ID); err != nil || reason != 0 {
		t.Errorf("ban reason %d, err %v", reason, err)
	}
	if slots, err := db.CharacterSlots(ctx, a.ID); err != nil || slots != a.CharacterSlots {
		t.Errorf("slots %d, want %d, err %v", slots, a.CharacterSlots, err)
	}
	worlds, err := db.CharacterWorlds(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	chars, err := db.Characters(ctx, a.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chars {
		if w, ok := worlds[c.ID]; !ok || w != 0 || c.Name == "" || len(c.SP) == 0 {
			t.Errorf("character %+v, listed in world %d (%v)", c, w, ok)
		}
	}
}

func TestLiveMissingAccount(t *testing.T) {
	db := openLive(t)
	ctx := t.Context()
	if _, err := db.AccountByName(ctx, "no such one!"); !errors.Is(err, ErrNotFound) {
		t.Errorf("AccountByName: %v", err)
	}
	if _, _, err := db.AccountLoginState(ctx, -1); !errors.Is(err, ErrNotFound) {
		t.Errorf("AccountLoginState: %v", err)
	}
	if until, err := db.TempBan(ctx, -1); err != nil || !until.IsZero() {
		t.Errorf("TempBan: %v, %v", until, err)
	}
	if reason, err := db.BanReason(ctx, -1); err != nil || reason != 0 {
		t.Errorf("BanReason: %d, %v", reason, err)
	}
}

func TestLiveBans(t *testing.T) {
	db := openLive(t)
	ctx := t.Context()
	// documentation address and made-up machine ids, which nothing should ban
	if banned, err := db.IPBanned(ctx, "192.0.2.1"); err != nil || banned {
		t.Errorf("IPBanned: %v, %v", banned, err)
	}
	if banned, err := db.HWIDBanned(ctx, "00000000"); err != nil || banned {
		t.Errorf("HWIDBanned: %v, %v", banned, err)
	}
	if banned, err := db.MACBanned(ctx, []string{"00-00-00-00-00-00", "x"}); err != nil || banned {
		t.Errorf("MACBanned: %v, %v", banned, err)
	}
	if banned, err := db.MACBanned(ctx, nil); err != nil || banned {
		t.Errorf("MACBanned of none: %v, %v", banned, err)
	}
}

func TestDSNFromEnv(t *testing.T) {
	t.Setenv("VOYAGE_DB", "")
	if got := DSNFromEnv(); got != DefaultDSN {
		t.Errorf("got %q", got)
	}
	t.Setenv("VOYAGE_DB", "u@tcp(h)/d")
	if got := DSNFromEnv(); got != "u@tcp(h)/d" {
		t.Errorf("got %q", got)
	}
}

func TestOpenErrors(t *testing.T) {
	for _, dsn := range []string{"not a dsn", "root@tcp(127.0.0.1:1)/voyage"} {
		if db, err := Open(t.Context(), dsn); err == nil {
			_ = db.Close()
			t.Errorf("Open(%q) worked", dsn)
		}
	}
}
