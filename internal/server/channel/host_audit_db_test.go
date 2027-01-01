package channel

import (
	"context"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// TestScriptHostsInDatabase runs the statements of the script hosts, for throwaway
// characters, and deletes what they make.
func TestScriptHostsInDatabase(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, id := addThrowaway(t, db)
	_, other := addThrowaway(t, db)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.sql.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	later := func(query string, args ...any) {
		t.Cleanup(func() {
			if _, err := db.sql.ExecContext(context.Background(), query, args...); err != nil {
				t.Errorf("%s: %v", query, err)
			}
		})
	}
	number := func(query string, args ...any) (n int64) {
		t.Helper()
		if err := db.sql.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(query, err)
		}
		return n
	}

	// A skill that is forgotten is gone.
	later("DELETE FROM skills WHERE characterid = ?", id)
	query, args := character.ReplaceSkillSQL(id, 1001, character.Skill{Level: 1, Expiration: -1})
	exec(query, args...)
	if err := db.ForgetSkill(ctx, id, 1001); err != nil {
		t.Fatal(err)
	}
	if n := number("SELECT COUNT(*) FROM skills WHERE characterid = ?", id); n != 0 {
		t.Errorf("%d skills are left", n)
	}

	pet, err := db.CreatePet(ctx, "zzpet")
	if err != nil {
		t.Fatal(err)
	}
	later("DELETE FROM pets WHERE petid = ?", pet)
	a, b, err := db.CreateRings(ctx, 1112803, id, "zzone", other, "zztwo")
	if err != nil {
		t.Fatal(err)
	}
	later("DELETE FROM rings WHERE id IN (?, ?)", a, b)
	if a == b || a == pet || b == pet {
		t.Errorf("ids %d %d %d", pet, a, b)
	}
	if n := number("SELECT partnerChrId FROM rings WHERE id = ?", b); n != int64(id) {
		t.Errorf("partner %d", n)
	}
	if err := db.RemoveRings(ctx, a, b); err != nil {
		t.Fatal(err)
	}
	if n := number("SELECT COUNT(*) FROM rings WHERE id IN (?, ?)", a, b); n != 0 {
		t.Errorf("%d rings are left", n)
	}

	// An engagement ends for one who is away: the item expires.
	later("DELETE FROM marriages WHERE husbandid = ?", id)
	exec("INSERT INTO marriages (husbandid, wifeid) VALUES (?, ?)", id, other)
	marriage := number("SELECT marriageid FROM marriages WHERE husbandid = ?", id)
	if err := db.EndRelationship(ctx, int32(marriage)); err != nil {
		t.Fatal(err)
	}
	if n := number("SELECT COUNT(*) FROM marriages WHERE husbandid = ?", id); n != 0 {
		t.Error("still married")
	}
	later("DELETE FROM inventoryitems WHERE characterid = ?", other)
	query, args = character.InsertItemSQL(character.StoreInventory, other, character.InventoryEtc, character.NewItem(4031360, 1, 1))
	exec(query, args...)
	exec("UPDATE characters SET partnerId = ?, marriageItemId = 4031360 WHERE id = ?", id, other)
	if err := db.PartOffline(ctx, other, true); err != nil {
		t.Fatal(err)
	}
	if n := number("SELECT expiration FROM inventoryitems WHERE characterid = ?", other); n != 0 {
		t.Errorf("expiration %d", n)
	}
	if n := number("SELECT partnerId + marriageItemId FROM characters WHERE id = ?", other); n != -2 {
		t.Errorf("partner and item %d", n)
	}
	name, err := db.CharacterName(ctx, id)
	if err != nil || name == "" {
		t.Errorf("name %q %v", name, err)
	}
	if name, err := db.CharacterName(ctx, -5); err != nil || name != "" {
		t.Errorf("name of nobody %q %v", name, err)
	}

	if gifts, err := db.MarriageGifts(ctx, id); err != nil || len(gifts) != 0 {
		t.Errorf("gifts %v %v", gifts, err)
	}
	if _, err := db.guildRanking(ctx); err != nil {
		t.Error(err)
	}

	economy := &mysqlEconomyStore{db: db.sql}
	if _, kept, err := economy.FredrickSince(ctx, id); err != nil || kept {
		t.Error("Fredrick keeps nothing", err)
	}
	later("DELETE FROM fredstorage WHERE cid = ?", id)
	exec("INSERT INTO fredstorage (cid, daynotes) VALUES (?, 0)", id)
	if since, kept, err := economy.FredrickSince(ctx, id); err != nil || !kept || since.IsZero() {
		t.Error("Fredrick's time", since, err)
	}
}
