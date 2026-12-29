package channel

import (
	"context"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// TestMiscInDatabase stores what the handlers of the long tail change, for throwaway
// characters, and reads it back.
func TestMiscInDatabase(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	account, id := addThrowaway(t, db)
	_, other := addThrowaway(t, db)
	forget := func(table, column string, key int32) {
		t.Cleanup(func() {
			if _, err := db.sql.ExecContext(context.Background(), "DELETE FROM "+table+" WHERE "+column+" = ?", key); err != nil {
				t.Errorf("rows of %d are left in %s: %v", key, table, err)
			}
		})
	}
	for _, table := range []string{"keymap", "skillmacros", "trocklocations"} {
		forget(table, "characterid", id)
	}
	forget("quickslotkeymapped", "accountid", account)
	forget("famelog", "characterid", id)
	forget("reports", "reporterid", id)
	forget("newyear", "senderid", id)
	res, err := db.sql.ExecContext(ctx, "INSERT INTO pets (name, level, closeness, fullness, summoned, flag) VALUES ('zz', 1, 0, 100, 0, 0)")
	if err != nil {
		t.Fatal(err)
	}
	row, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	pet := int32(row)
	forget("pets", "petid", pet)
	forget("petignores", "petid", pet)

	c := character.New()
	c.ID, c.AccountID = id, account
	c.Macros[2] = &character.SkillMacro{Name: "three", Position: 2, Shout: 1, Skill1: 7}
	p := NewPlayer(c)
	p.Keys = map[int32]KeyBinding{2: {4, 10}, autoHPKey: {7, 2000000}}
	p.TeleportMaps[0], p.VIPTeleportMaps[0] = 100000000, 101000000
	p.Quickslots = [8]byte{1, 2, 3, 4, 5, 6, 7, 0x80}
	p.Exclusions = []PetExclusion{{PetID: pet, Items: []int32{2000000, 4000000}}}
	settings := copySettings(p)
	for range 2 { // the second time replaces the first
		if err := settings.save(ctx, db.sql, id); err != nil {
			t.Fatal(err)
		}
	}
	got, err := db.Player(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Keys) != 2 || got.Keys[2] != p.Keys[2] || got.Keys[autoHPKey] != p.Keys[autoHPKey] {
		t.Errorf("keys %v", got.Keys)
	}
	if m := got.Char.Macros[2]; m == nil || *m != *c.Macros[2] {
		t.Errorf("macro %+v", m)
	}
	if got.TeleportMaps != p.TeleportMaps || got.VIPTeleportMaps != p.VIPTeleportMaps || got.Quickslots != p.Quickslots {
		t.Errorf("maps %v and %v, quickslots %v", got.TeleportMaps, got.VIPTeleportMaps, got.Quickslots)
	}
	var ignored int
	if ok, err := db.one(ctx, []any{&ignored}, "SELECT COUNT(*) FROM petignores WHERE petid = ?", pet); !ok || err != nil || ignored != 2 {
		t.Errorf("the pet ignores %d, %v", ignored, err)
	}

	// The rest of MiscStore.
	now := time.Now().Truncate(time.Second)
	if err := db.AddFame(ctx, id, other, now); err != nil {
		t.Fatal(err)
	}
	if given, err := db.FameGiven(ctx, id, now.Add(-time.Hour)); err != nil || len(given) != 1 || given[0].To != other || !given[0].At.Equal(now) {
		t.Errorf("fame %+v (now %v), %v", given, now, err)
	}
	if given, err := db.FameGiven(ctx, id, now.Add(time.Hour)); err != nil || len(given) != 0 {
		t.Errorf("fame later %+v, %v", given, err)
	}
	if err := db.AddReport(ctx, Report{At: now, Reporter: id, Victim: other, Reason: 1, Chatlog: "a", Description: "b"}); err != nil {
		t.Error(err)
	}
	card := NewYearCard{SenderID: id, SenderName: "zz", ReceiverID: other, ReceiverName: "yy", Message: "Hi", SentAt: now.UnixMilli()}
	if card.ID, err = db.AddNewYearCard(ctx, card); err != nil {
		t.Fatal(err)
	}
	if err := db.AcceptNewYearCard(ctx, card.ID, now); err != nil {
		t.Fatal(err)
	}
	card.Received, card.ReceivedAt = true, now.UnixMilli()
	if c, err := db.NewYearCard(ctx, card.ID); err != nil || c == nil || *c != card {
		t.Errorf("card %+v, %v", c, err)
	}
	if c, err := db.NewYearCard(ctx, -1); c != nil || err != nil {
		t.Errorf("no card: %+v, %v", c, err)
	}

	var login string
	if _, err := db.one(ctx, []any{&login}, "SELECT name FROM characters WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	if found, world, err := db.CharacterID(ctx, login); found != id || world != 0 || err != nil {
		t.Errorf("found %d in world %d, %v", found, world, err)
	}
	if found, _, err := db.CharacterID(ctx, "zz no such name"); found != -1 || err != nil {
		t.Errorf("found %d, %v", found, err)
	}
	if err := db.Block(ctx, account, 2, "rude", now.Add(time.Hour)); err != nil {
		t.Error(err)
	}
	if ok, err := db.Ban(ctx, login, "bot"); !ok || err != nil {
		t.Errorf("ban: %v, %v", ok, err)
	}
	if ok, err := db.Ban(ctx, "zz no such name", "bot"); ok || err != nil {
		t.Errorf("ban of nobody: %v, %v", ok, err)
	}
	var banned bool
	var why string
	var greason int
	if _, err := db.one(ctx, []any{&banned, &why, &greason}, "SELECT banned, banreason, greason FROM accounts WHERE id = ?", account); err != nil || !banned || why != "bot" || greason != 2 {
		t.Errorf("banned %v for %q, %d, %v", banned, why, greason, err)
	}
}
