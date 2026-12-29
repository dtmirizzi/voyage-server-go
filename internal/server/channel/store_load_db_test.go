package channel

import (
	"context"
	"errors"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/database"
)

// Everything that belongs to a character is there when it is loaded.
func TestLoadWholeCharacterFromDatabase(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	account, id := addThrowaway(t, db)
	_, friend := addThrowaway(t, db)
	_, asker := addThrowaway(t, db)
	// A second character of the account, for Blessing of the Fairy.
	second := character.NewDefault(account)
	second.Name, second.Level = "zz"+storedName(t, db, id)[2:8]+"2", 33
	query, args := character.InsertCharacterSQL(second)
	cleanRows(t, db, "DELETE FROM characters WHERE id = ?", execRow(t, db, query, args...))

	insert := func(table, column string, key int32, query string, args ...any) int32 {
		t.Helper()
		cleanRows(t, db, "DELETE FROM "+table+" WHERE "+column+" = ?", key)
		return execRow(t, db, query, args...)
	}
	item := func(it *character.Item, kind character.InventoryType) {
		t.Helper()
		query, args := character.InsertItemSQL(character.StoreInventory, id, kind, it)
		row := insert("inventoryitems", "characterid", id, query, args...)
		if it.Equip != nil {
			query, args = character.InsertEquipSQL(row, it.Equip)
			insert("inventoryequipment", "inventoryitemid", row, query, args...)
		}
	}

	pet := int32(execRow(t, db, "INSERT INTO pets (name, level, closeness, fullness, summoned, flag) VALUES ('Puff', 90, 40000, 200, 1, 2)"))
	cleanRows(t, db, "DELETE FROM pets WHERE petid = ?", pet)
	insert("petignores", "petid", pet, "INSERT INTO petignores (petid, itemid) VALUES (?, 4000000), (?, 4000000), (?, 2000000)", pet, pet, pet)
	petItem := character.NewItem(5000000, 1, 1)
	petItem.PetID = pet
	item(petItem, character.InventoryCash)
	gone := character.NewItem(5000001, 2, 1)
	gone.PetID = math.MaxInt32 - 1 // no such pet
	item(gone, character.InventoryCash)

	ring := int32(execRow(t, db, "INSERT INTO rings (partnerRingId, partnerChrId, itemid, partnername) VALUES (5, ?, 1112803, 'Partner')", friend))
	cleanRows(t, db, "DELETE FROM rings WHERE id = ?", ring)
	ringItem := character.NewEquip(1112803, -112, 0)
	ringItem.Equip.RingID = ring
	item(ringItem, character.InventoryEquipped)

	marriage := insert("marriages", "husbandid", id, "INSERT INTO marriages (husbandid, wifeid) VALUES (?, ?)", id, friend)
	if _, err := db.sql.ExecContext(ctx, "UPDATE characters SET partnerId = ?, marriageItemId = 4031360 WHERE id = ?", friend, id); err != nil {
		t.Fatal(err)
	}

	quest := insert("queststatus", "characterid", id,
		"INSERT INTO queststatus (characterid, quest, status, time, expires, forfeited, completed) VALUES (?, 1000, 1, -1, -5, 0, 0)", id)
	last := execRow(t, db, "INSERT INTO queststatus (characterid, quest, status, time, expires, forfeited, completed) VALUES (?, 1000, 2, 50, 0, 1, 2)", id)
	_ = quest
	insert("medalmaps", "characterid", id, "INSERT INTO medalmaps (characterid, queststatusid, mapid) VALUES (?, ?, 100), (?, ?, 100)", id, last, id, last)
	insert("questprogress", "characterid", id, "INSERT INTO questprogress (characterid, queststatusid, progressid, progress) VALUES (?, ?, 100100, '007')", id, last)

	insert("buddies", "characterid", id, "INSERT INTO buddies (characterid, buddyid, pending, `group`) VALUES (?, ?, 0, 'Old'), (?, ?, 0, 'Guild'), (?, ?, 1, NULL)",
		id, friend, id, friend, id, asker)

	query, args = character.ReplaceSkillSQL(id, 1001, character.Skill{Level: 3, MasterLevel: 10, Expiration: -1})
	insert("skills", "characterid", id, query, args...)
	insert("skillmacros", "characterid", id, "INSERT INTO skillmacros (characterid, position, skill1, skill2, skill3, name, shout) VALUES (?, 1, 1001, 0, 0, 'go', 1)", id)
	now := time.Now().UnixMilli()
	insert("cooldowns", "charid", id, "INSERT INTO cooldowns (charid, SkillID, StartTime, length) VALUES (?, 2001, ?, 3600000), (?, 2002, 1, 1), (?, 5221999, 7, 1234)",
		id, now, id, id)

	insert("trocklocations", "characterid", id, "INSERT INTO trocklocations (characterid, mapid, vip) VALUES (?, 100000000, 0), (?, 101000000, 1)", id, id)
	insert("area_info", "charid", id, "INSERT INTO area_info (charid, area, info) VALUES (?, 3, 'a'), (?, 3, 'b'), (?, 4, 'c')", id, id, id)
	insert("monsterbook", "charid", id, "INSERT INTO monsterbook (charid, cardid, level) VALUES (?, 2380001, 2), (?, 2380000, 5)", id, id)
	insert("newyear", "senderid", id, "INSERT INTO newyear (senderid, sendername, receiverid, receivername, message, timesent, timereceived) VALUES (?, 'me', ?, 'you', 'Hi', 9, 0)", id, friend)
	insert("keymap", "characterid", id, "INSERT INTO keymap (characterid, `key`, type, action) VALUES (?, 18, 4, 0)", id)
	insert("quickslotkeymapped", "accountid", account, "INSERT INTO quickslotkeymapped (accountid, keymap) VALUES (?, ?)", account, int64(0x0102030405060708))
	insert("savedlocations", "characterid", id, "INSERT INTO savedlocations (characterid, locationtype, map, portal) VALUES (?, 'FREE_MARKET', 100000000, 2)", id)

	p, err := db.Player(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if d := p.PetData[pet]; d == nil || d.Name != "Puff" || d.Level != 30 || d.Tameness != 30000 || d.Fullness != 100 || !d.Summoned || d.Attribute != 2 {
		t.Errorf("pet %+v", d)
	}
	for _, it := range p.Char.Inventory(character.InventoryCash).Items() {
		if it.ItemID == 5000001 && it.PetID != -1 {
			t.Error("an item keeps a pet that is gone", it.PetID)
		}
	}
	if want := []PetExclusion{{PetID: pet, Items: []int32{4000000, 2000000}}}; !slices.ContainsFunc(p.Exclusions, func(e PetExclusion) bool {
		return e.PetID == pet && len(e.Items) == len(want[0].Items)
	}) {
		t.Errorf("exclusions %+v", p.Exclusions)
	}
	if p.MarriageRing == nil || *p.MarriageRing != (Ring{ID: ring, PartnerRingID: 5, PartnerID: friend, ItemID: 1112803, PartnerName: "Partner", Worn: true}) {
		t.Errorf("ring %+v", p.MarriageRing)
	}
	if p.RelationshipID != marriage || p.PartnerName != storedName(t, db, friend) {
		t.Errorf("married %d to %q", p.RelationshipID, p.PartnerName)
	}
	q := p.quest(1000)
	if len(p.Quests) != 1 || q == nil || q.Status != 2 || q.CompletedAt != 50000 || q.ExpiresAt != 0 || q.Forfeited != 1 || q.Completed != 2 ||
		!reflect.DeepEqual(q.MedalMaps, []int32{100}) || q.ProgressData() != "007" {
		t.Errorf("quest %+v", q)
	}
	if len(p.Buddies) != 1 || p.Buddies[0].Group != "Guild" || p.Buddies[0].Channel != -1 {
		t.Errorf("buddies %+v", p.Buddies)
	}
	if len(p.BuddyRequests) != 1 || p.BuddyRequests[0].ID != asker {
		t.Errorf("requests %+v", p.BuddyRequests)
	}
	if m := p.Char.Macros[1]; m == nil || m.Name != "go" || m.Skill1 != 1001 {
		t.Errorf("macro %+v", m)
	}
	cooldowns := map[int32]Cooldown{}
	for _, c := range p.Cooldowns {
		cooldowns[c.SkillID] = c
	}
	if len(cooldowns) != 2 || cooldowns[2001].Length <= 3500000 || cooldowns[2001].Length > 3600000 || cooldowns[5221999] != (Cooldown{SkillID: 5221999, Length: 1234}) {
		t.Errorf("cooldowns %+v", p.Cooldowns)
	}
	if p.TeleportMaps[0] != 100000000 || p.VIPTeleportMaps[0] != 101000000 {
		t.Error("teleport maps", p.TeleportMaps, p.VIPTeleportMaps)
	}
	if !reflect.DeepEqual(p.Areas, []AreaInfo{{3, "b"}, {4, "c"}}) {
		t.Errorf("areas %+v", p.Areas)
	}
	if p.LinkedName != second.Name || p.LinkedLevel != 33 {
		t.Error("linked", p.LinkedName, p.LinkedLevel)
	}
	if !reflect.DeepEqual(p.Cards, []MonsterCard{{2380000, 5}, {2380001, 2}}) {
		t.Errorf("cards %+v", p.Cards)
	}
	if len(p.NewYearCards) != 1 || p.NewYearCards[0].Message != "Hi" || p.NewYearCards[0].ReceiverName != "you" {
		t.Errorf("new year %+v", p.NewYearCards)
	}
	if p.Keys[18] != (KeyBinding{4, 0}) || p.Quickslots != [8]byte{1, 2, 3, 4, 5, 6, 7, 8} {
		t.Error("keys", p.Keys, p.Quickslots)
	}
	if at := p.savedLocations["FREE_MARKET"]; at.mapID != 100000000 || at.portal != 2 {
		t.Error("saved location", p.savedLocations)
	}

	// A marriage whose row is gone is over.
	if _, err := db.sql.ExecContext(ctx, "DELETE FROM marriages WHERE marriageid = ?", marriage); err != nil {
		t.Fatal(err)
	}
	if p, err := db.Player(ctx, id); err != nil || p.Char.PartnerID != -1 || p.Char.MarriageItemID != -1 {
		t.Error("still married", err)
	}
}

func TestNotesAndParcelNoticeInDatabase(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, id := addThrowaway(t, db)
	name := storedName(t, db, id)
	cleanRows(t, db, "DELETE FROM notes WHERE `to` = ?", name)
	if err := db.SendNote(ctx, "Hello", "Friend", name, 77, 1); err != nil {
		t.Fatal(err)
	}
	notes, err := db.Notes(ctx, name)
	if err != nil || len(notes) != 1 || notes[0].From != "Friend" || notes[0].SentAt != 77 {
		t.Fatal(notes, err)
	}
	for _, want := range []int32{1, 0} { // the fame counts once
		if fame, err := db.DeleteNote(ctx, notes[0].ID); err != nil || fame != want {
			t.Error("fame", fame, want, err)
		}
	}
	if notes, err := db.Notes(ctx, name); err != nil || len(notes) != 0 {
		t.Error("deleted notes are shown", notes, err)
	}

	cleanRows(t, db, "DELETE FROM dueypackages WHERE ReceiverId = ?", id)
	execRow(t, db, "INSERT INTO dueypackages (ReceiverId, SenderName, Type) VALUES (?, 'x', 0), (?, 'y', 1)", id, id)
	if arrived, quick, err := db.TakeParcelNotice(ctx, id); !arrived || !quick || err != nil {
		t.Error("parcel", arrived, quick, err)
	}
	if arrived, _, err := db.TakeParcelNotice(ctx, id); arrived || err != nil {
		t.Error("told again", err)
	}

	if _, err := db.Player(ctx, -1); !errors.Is(err, database.ErrNotFound) {
		t.Error("nobody", err)
	}
	done, cancel := context.WithCancel(ctx)
	cancel()
	p := NewPlayer(character.New())
	p.Char.PartnerID = 1
	for i, call := range []func() error{
		func() error { _, err := db.Player(done, id); return err },
		func() error { return db.loadItems(done, p) },
		func() error { return db.loadMarriage(done, p) },
		func() error { return db.loadExclusions(done, p) },
		func() error { return db.loadQuests(done, p) },
		func() error { return db.loadBuddies(done, p) },
		func() error { return db.loadSkills(done, p) },
		func() error { return db.loadRest(done, p) },
		func() error { return db.loadLocations(done, p) },
		func() error { _, err := db.Notes(done, name); return err },
		func() error { _, err := db.DeleteNote(done, 1); return err },
		func() error { return db.SendNote(done, "", "", "", 0, 0) },
		func() error { _, _, err := db.TakeParcelNotice(done, id); return err },
		func() error { return db.SetLastLogout(done, id, time.Now()) },
	} {
		if !errors.Is(call(), context.Canceled) {
			t.Error("call", i, "does not report the failure")
		}
	}
	if _, err := OpenDB(done, database.TestDSN()); err == nil {
		t.Error("opened without time")
	}
}
