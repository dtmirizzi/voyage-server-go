package channel

import (
	"context"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The statements of the commands, against the tables that they were written for.
func TestCommandStatements(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	account, id := addThrowaway(t, db)
	var name, login string
	if err := db.sql.QueryRowContext(ctx, "SELECT c.name, a.name FROM characters c JOIN accounts a ON a.id = c.accountid WHERE c.id = ?",
		id).Scan(&name, &login); err != nil {
		t.Fatal(err)
	}
	// The map is one that no other test places life on: the account's number is not taken.
	mapID := 900000000 + account
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.sql.ExecContext(context.Background(), query, args...); err != nil {
			t.Error(err)
		}
	}
	mac := name[:8] + "-MAC"
	t.Cleanup(func() {
		exec("DELETE FROM plife WHERE map = ?", mapID)
		exec("DELETE FROM macbans WHERE aid = ?", account)
		exec("DELETE FROM playernpcs_equip WHERE npcid IN (SELECT id FROM playernpcs WHERE name = ?)", name)
		exec("DELETE FROM playernpcs WHERE name = ?", name)
		exec("DELETE FROM inventoryitems WHERE characterid = ?", id)
	})

	if got, err := db.AccountName(ctx, account); err != nil || got != login {
		t.Errorf("account %q, %v", got, err)
	}
	if err := db.SetRewardPoints(ctx, account, 42); err != nil {
		t.Fatal(err)
	}
	if got, err := db.RewardPoints(ctx, account); err != nil || got != 42 {
		t.Errorf("reward points %d, %v", got, err)
	}

	banned := func() (flag int, reason string) {
		if err := db.sql.QueryRowContext(ctx, "SELECT banned, COALESCE(banreason, '') FROM accounts WHERE id = ?",
			account).Scan(&flag, &reason); err != nil {
			t.Fatal(err)
		}
		return flag, reason
	}
	macs := func() (n int) {
		if err := db.sql.QueryRowContext(ctx, "SELECT COUNT(*) FROM macbans WHERE aid = ?", account).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	exec("UPDATE accounts SET macs = ? WHERE id = ?", mac, account)
	if err := db.BanAccount(ctx, account, "botting"); err != nil {
		t.Fatal(err)
	}
	if flag, reason := banned(); flag != 1 || reason != "botting" || macs() != 1 {
		t.Errorf("banned %d %q, %d addresses", flag, reason, macs())
	}
	if err := db.Unban(ctx, name); err != nil {
		t.Fatal(err)
	}
	if flag, _ := banned(); flag != -1 || macs() != 0 {
		t.Errorf("after unban: %d, %d addresses", flag, macs())
	}
	if err := db.Unban(ctx, "nobody at all"); err != nil {
		t.Error(err)
	}

	placed := plife{Life: 100100, Type: "m", X: 10, Y: 99, CY: 99, RX0: 60, RX1: -40, FH: 7, MobTime: 30}
	if err := db.AddMapLife(ctx, 0, mapID, placed); err != nil {
		t.Fatal(err)
	}
	if list, err := db.MapLife(ctx, 0, mapID); err != nil || len(list) != 1 || list[0] != placed {
		t.Fatalf("life %+v, %v", list, err)
	}
	for _, miss := range []struct {
		kind string
		id   int32
		x    int32
	}{{"n", 100100, 10}, {"m", 100101, 10}, {"m", -1, 61}} {
		gone, err := db.RemoveMapLife(ctx, 0, mapID, miss.kind, miss.id, packet.Point{X: miss.x, Y: 99})
		if err != nil || len(gone) != 0 {
			t.Errorf("removed %+v for %+v, %v", gone, miss, err)
		}
	}
	if gone, err := db.RemoveMapLife(ctx, 0, mapID, "m", -1, packet.Point{X: 60, Y: 149}); err != nil || len(gone) != 1 {
		t.Errorf("removed %+v, %v", gone, err)
	}

	// A hat shows; what is worn in slot 0 or 50 does not.
	for _, at := range []int{-1, -50} {
		exec("INSERT INTO inventoryitems (type, characterid, itemid, inventorytype, position, quantity, owner, petid, flag, expiration,"+
			" giftFrom) VALUES (1, ?, 1002000, -1, ?, 1, '', -1, 0, -1, '')", id, at)
	}
	var world int32
	if err := db.sql.QueryRowContext(ctx, "SELECT world FROM characters WHERE id = ?", id).Scan(&world); err != nil {
		t.Fatal(err)
	}
	seeds, err := db.PlayerNPCSeeds(ctx, world)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range seeds {
		if s.name == name {
			found = true
			if len(s.equips) != 1 || s.equips[-1] != 1002000 {
				t.Errorf("equips %v", s.equips)
			}
		}
	}
	if !found {
		t.Error("the character is not among them")
	}
	n := playerNPC{Name: name, Equips: map[int16]int32{-1: 1002000}, ScriptID: 9900000 + account%90000, Map: mapID}
	if _, err := db.CreatePlayerNPC(ctx, n); err != nil {
		t.Fatal(err)
	}
	if err := db.DeletePlayerNPCs(ctx, name); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := db.sql.QueryRowContext(ctx, "SELECT COUNT(*) FROM playernpcs WHERE name = ?", name).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d player NPCs left, %v", left, err)
	}

	if _, err := db.WorldRanking(ctx, world); err != nil {
		t.Error(err)
	}
}
