package channel

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// sqlDo runs statements on the test database.
func sqlDo(t *testing.T, db *sql.DB, query string, args ...any) int32 {
	t.Helper()
	res, err := db.ExecContext(context.Background(), query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	id, _ := res.LastInsertId()
	return int32(id)
}

// sqlOne reads one value of the test database.
func sqlOne(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	var v sql.NullString
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&v); err != nil {
		return err.Error()
	}
	return v.String
}

// The guilds, alliances and families of the database are there once the server runs, a
// member who logs in is told of them, and what changes is kept.
func TestSocialFromDatabase(t *testing.T) {
	db := openTestDB(t)
	accountA, a := addThrowaway(t, db)
	accountB, b := addThrowaway(t, db)
	guild := sqlDo(t, db.sql, "INSERT INTO guilds (leader, name, notice) VALUES (?, ?, 'hello')", a, "zzg"+strconv.Itoa(int(a)))
	alliance := sqlDo(t, db.sql, "INSERT INTO alliance (name, notice) VALUES (?, 'allied')", "zza"+strconv.Itoa(int(a)))
	sqlDo(t, db.sql, "UPDATE guilds SET allianceId = ? WHERE guildid = ?", alliance, guild)
	sqlDo(t, db.sql, "INSERT INTO allianceguilds (allianceid, guildid) VALUES (?, ?)", alliance, guild)
	sqlDo(t, db.sql, "UPDATE characters SET guildid = ?, guildrank = 1, allianceRank = 1, familyid = ? WHERE id = ?", guild, a, a)
	sqlDo(t, db.sql, "UPDATE characters SET guildid = ?, guildrank = 5, allianceRank = 5, familyid = ? WHERE id = ?", guild, a, b)
	sqlDo(t, db.sql, "INSERT INTO family_character (cid, familyid, seniorid, precepts) VALUES (?, ?, 0, 'old')", a, a)
	sqlDo(t, db.sql, "INSERT INTO family_character (cid, familyid, seniorid, reputation) VALUES (?, ?, ?, 7)", b, a, a)
	sqlDo(t, db.sql, "INSERT INTO family_entitlement (charid, entitlementid, timestamp) VALUES (?, 2, ?)", b, time.Now().Add(time.Hour).UnixMilli())
	t.Cleanup(func() {
		sqlDo(t, db.sql, "DELETE FROM allianceguilds WHERE allianceid = ?", alliance)
		sqlDo(t, db.sql, "DELETE FROM alliance WHERE id = ?", alliance)
		sqlDo(t, db.sql, "DELETE FROM guilds WHERE guildid = ?", guild)
		sqlDo(t, db.sql, "DELETE FROM family_character WHERE cid IN (?, ?)", a, b)
		sqlDo(t, db.sql, "DELETE FROM family_entitlement WHERE charid IN (?, ?)", a, b)
	})

	ts := startServer(t, db, testMaps, fakeData{}, func(srv *Server) { srv.now, srv.log = time.Now, slog.Default() })
	leader, got := ts.enter(t, accountA, a)
	if findPacket(got, opcodes.Send_GUILD_OPERATION) == nil || findPacket(got, opcodes.Send_ALLIANCE_OPERATION) == nil ||
		findPacket(got, opcodes.Send_FAMILY_INFO_RESULT) == nil {
		t.Fatalf("the leader is not told of guild, alliance and family: %v", hexes(got))
	}
	_, got = ts.enter(t, accountB, b)
	if findPacket(got, opcodes.Send_GUILD_OPERATION) == nil {
		t.Fatal("the member is not told of the guild")
	}
	if heard := said(leader); len(heard) == 0 {
		t.Error("the leader hears nothing of the member's login")
	}
	hub := ts.social()
	hub.mu.Lock()
	g, e := hub.guilds[guild], hub.familyByChar[b]
	if g == nil || len(g.members) != 2 || hub.alliances[alliance] == nil || e == nil || e.reputation != 7 || !e.used[2] ||
		hub.familyByChar[a].juniorCount() != 1 {
		t.Errorf("held: guild %+v, entry %+v", g, e)
	}
	hub.mu.Unlock()

	// the leader of the family changes its precepts
	w := request(opcodes.Recv_CHANGE_FAMILY_MESSAGE)
	w.WriteMapleString("be kind")
	sends(leader, w)
	waitFor(t, func() bool {
		return sqlOne(t, db.sql, "SELECT precepts FROM family_character WHERE cid = ?", a) == "be kind"
	})

	// the junior leaves
	sends(leader, req(opcodes.Recv_SEPARATE_FAMILY_BY_SENIOR, b))
	waitFor(t, func() bool {
		return sqlOne(t, db.sql, "SELECT COUNT(*) FROM family_character WHERE cid = ? AND familyid = ?", b, a) == "0"
	})
}

// scratchDB makes a database of its own with the schema, for what writes to every row.
func scratchDB(t *testing.T) *DB {
	t.Helper()
	db := openTestDB(t)
	cfg, err := mysql.ParseDSN(database.TestDSN())
	if err != nil {
		t.Fatal(err)
	}
	cfg.DBName = "zz_ops_" + strconv.FormatInt(time.Now().UnixNano()%1_000_000_000, 36)
	cfg.MultiStatements = true
	sqlDo(t, db.sql, "CREATE DATABASE "+cfg.DBName)
	t.Cleanup(func() { sqlDo(t, db.sql, "DROP DATABASE "+cfg.DBName) })
	own, err := OpenDB(t.Context(), cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = own.Close() })
	files, err := filepath.Glob("../../database/testdata/schema/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("no schema: %v", err)
	}
	for _, f := range files {
		text, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(string(text)) != "" {
			// a file that only changes what an earlier one made may be refused
			if _, err := own.sql.ExecContext(t.Context(), string(text)); err != nil {
				t.Logf("%s: %v", f, err)
			}
		}
	}
	return own
}

// USE_CLEAR_OUTDATED_COUPONS and ALLOW_CASHSHOP_WORLD_TRANSFER govern what starting does.
func TestStartupSwitches(t *testing.T) {
	db := scratchDB(t)
	q := func(query string, args ...any) int32 { return sqlDo(t, db.sql, query, args...) }
	one := func(query string) string { return sqlOne(t, db.sql, query) }
	q("INSERT INTO nxcode (code, expiration) VALUES ('OLD', 1000)")
	q("INSERT INTO worldtransfers (characterid, `from`, `to`) VALUES (1, 0, 1)")
	off := config.Default().Server
	off.UseClearOutdatedCoupons, off.AllowCashShopWorldTransfer = false, false
	if err := db.Maintain(t.Context(), time.Now(), discard, &off); err != nil {
		t.Fatal(err)
	}
	if codes, waiting := one("SELECT COUNT(*) FROM nxcode"), one("SELECT COUNT(*) FROM worldtransfers"); codes != "1" || waiting != "0" {
		t.Errorf("%s codes, %s transfers", codes, waiting)
	}
}

// What the login server remembers of an account's machines, on the database.
func TestHWIDRows(t *testing.T) {
	scratch := scratchDB(t)
	cfg, err := mysql.ParseDSN(database.TestDSN())
	if err != nil {
		t.Fatal(err)
	}
	cfg.DBName = sqlOne(t, scratch.sql, "SELECT DATABASE()")
	db, err := database.Open(t.Context(), cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	ctx := t.Context()
	later := time.Now().Add(48 * time.Hour)
	if err := db.RegisterHWID(ctx, 5, "AABBCCDD", later); err != nil {
		t.Fatal(err)
	}
	if err := db.RegisterHWID(ctx, 5, "11223344", time.Now().Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := db.TouchHWID(ctx, 5, "AABBCCDD", later, 3); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteExpiredHWIDs(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := db.HWIDsOfAccount(ctx, 5)
	if err != nil || len(got) != 1 || got[0] != (database.HWIDRelevance{HWID: "AABBCCDD", Relevance: 3}) {
		t.Errorf("machines %+v, %v", got, err)
	}
}
