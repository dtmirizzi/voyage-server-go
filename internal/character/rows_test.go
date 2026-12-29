package character

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// ---- a database/sql driver that serves one row, so scans go through the real thing

type fakeRow struct {
	names  []string
	values []driver.Value
	done   bool
}

func (r *fakeRow) Connect(context.Context) (driver.Conn, error) { return r, nil }
func (r *fakeRow) Driver() driver.Driver                        { return nil }
func (r *fakeRow) Prepare(string) (driver.Stmt, error)          { return nil, errors.New("unused") }
func (r *fakeRow) Begin() (driver.Tx, error)                    { return nil, errors.New("unused") }
func (r *fakeRow) Close() error                                 { return nil }
func (r *fakeRow) Columns() []string                            { return r.names }
func (r *fakeRow) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return r, nil
}
func (r *fakeRow) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	copy(dest, r.values)
	return nil
}

// rowOf returns the named columns of a table row as a *sql.Row.
func rowOf(t *testing.T, names []string, values map[string]any) *sql.Row {
	t.Helper()
	fake := &fakeRow{names: names}
	for _, name := range names {
		v, ok := values[name]
		if !ok {
			t.Fatalf("no value for column %s", name)
		}
		dv, err := driver.DefaultParameterConverter.ConvertValue(v)
		if err != nil {
			t.Fatalf("column %s: %v", name, err)
		}
		fake.values = append(fake.values, dv)
	}
	db := sql.OpenDB(fake)
	t.Cleanup(func() { _ = db.Close() })
	return db.QueryRow("")
}

// ---- the schema

type schemaColumn struct{ name, typ string }

var (
	tableRE  = regexp.MustCompile(`(?s)CREATE TABLE (\w+)\s*\((.*?)\n\)`)
	columnRE = regexp.MustCompile("(?m)^\\s+`?(\\w+)`?\\s+((?:INT|TINYINT|BIGINT|VARCHAR|TINYTEXT|TIMESTAMP)\\b.*)$")
)

// schema returns the columns of a table from the Java server's SQL, copied to testdata.
func schema(t *testing.T, file, table string) []schemaColumn {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range tableRE.FindAllStringSubmatch(string(src), -1) {
		if m[1] != table {
			continue
		}
		var cols []schemaColumn
		for _, c := range columnRE.FindAllStringSubmatch(m[2], -1) {
			cols = append(cols, schemaColumn{c[1], c[2]})
		}
		return cols
	}
	t.Fatalf("no table %s in %s", table, file)
	return nil
}

func schemaNames(cols []schemaColumn) []string {
	var names []string
	for _, c := range cols {
		names = append(names, c.name)
	}
	return names
}

var defaultRE = regexp.MustCompile(`DEFAULT '([^']*)'`)

// defaults returns a row with every column at its default.
func defaults(t *testing.T, cols []schemaColumn) map[string]any {
	t.Helper()
	row := make(map[string]any)
	for _, c := range cols {
		def := ""
		if m := defaultRE.FindStringSubmatch(c.typ); m != nil {
			def = m[1]
		}
		switch {
		case strings.HasPrefix(c.typ, "TIMESTAMP"):
			row[c.name] = time.Date(2015, 1, 1, 5, 0, 0, 0, time.UTC)
		case strings.Contains(c.typ, "INT") && def == "":
			row[c.name] = int64(0)
		default:
			row[c.name] = def // numbers too: Scan parses them
		}
	}
	return row
}

// TestSchemaCopies checks testdata against the Java server's files, where they exist.
func TestSchemaCopies(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	dir := filepath.Join(home, "voyage-monorepo/apps/Voyage-Server/src/main/resources/db/tables")
	if _, err := os.Stat(dir); err != nil {
		t.Skip("no Java server checkout")
	}
	for _, f := range []string{"002-character.sql", "003-inventory.sql", "004-skill.sql"} {
		want, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(filepath.Join("testdata", f)); err != nil || string(got) != string(want) {
			t.Errorf("testdata/%s is out of date (%v)", f, err)
		}
	}
}

func TestColumnCoverage(t *testing.T) {
	chars := schemaNames(schema(t, "002-character.sql", "characters"))
	if len(chars) != 74 {
		t.Errorf("parsed %d characters columns, want 74", len(chars))
	}
	if got := CharacterColumns(); !slices.Equal(got, chars) {
		t.Errorf("CharacterColumns\n got %v\nwant %v", got, chars)
	}

	items := schemaNames(schema(t, "003-inventory.sql", "inventoryitems"))
	equips := schemaNames(schema(t, "003-inventory.sql", "inventoryequipment"))
	joined := slices.Clone(items)
	for _, name := range equips {
		if name != "inventoryitemid" {
			joined = append(joined, name)
		}
	}
	if got := ItemColumns(); !slices.Equal(got, joined) {
		t.Errorf("ItemColumns\n got %v\nwant %v", got, joined)
	}

	// The inserts cover each table but for its generated id.
	query, args := InsertItemSQL(StoreInventory, 1, InventoryUse, NewItem(potion, 1, 1))
	if got := columnsOf(t, query, args); !slices.Equal(got, items[1:]) {
		t.Errorf("InsertItemSQL columns %v", got)
	}
	query, args = InsertEquipSQL(1, &Equip{})
	if got := columnsOf(t, query, args); !slices.Equal(got, equips[1:]) {
		t.Errorf("InsertEquipSQL columns %v", got)
	}
	query, args = ReplaceSkillSQL(1, 2, Skill{})
	wantSame(t, "skills", columnsOf(t, query, args), schemaNames(schema(t, "004-skill.sql", "skills"))[1:])
	query, args = InsertSkillMacroSQL(1, 2, &SkillMacro{})
	wantSame(t, "skillmacros", columnsOf(t, query, args), schemaNames(schema(t, "004-skill.sql", "skillmacros"))[1:])
}

func wantSame(t *testing.T, what string, got, want []string) {
	t.Helper()
	got, want = slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))
	if !slices.Equal(got, want) {
		t.Errorf("%s columns %v, want %v", what, got, want)
	}
}

var (
	insertRE = regexp.MustCompile(`^(?:INSERT|REPLACE) INTO \w+ \((.*)\) VALUES \(([?, ]*)\)$`)
	setRE    = regexp.MustCompile("`(\\w+)` = \\?")
)

// columnsOf returns the columns a statement writes, checking that there is a
// placeholder and an argument for each.
func columnsOf(t *testing.T, query string, args []any) []string {
	t.Helper()
	var names []string
	placeholders := strings.Count(query, "?")
	if m := insertRE.FindStringSubmatch(query); m != nil {
		names = strings.Split(strings.ReplaceAll(m[1], "`", ""), ", ")
	} else if strings.HasPrefix(query, "UPDATE characters SET ") && strings.HasSuffix(query, " WHERE id = ?") {
		for _, m := range setRE.FindAllStringSubmatch(query, -1) {
			names = append(names, m[1])
		}
		placeholders--
		args = args[:len(args)-1]
	} else {
		t.Fatalf("unexpected statement %s", query)
	}
	if len(names) != placeholders || len(names) != len(args) {
		t.Fatalf("%d columns, %d placeholders, %d arguments in %s", len(names), placeholders, len(args), query)
	}
	return names
}

// apply writes a statement's values over a row.
func apply(t *testing.T, row map[string]any, query string, args []any) {
	t.Helper()
	for i, name := range columnsOf(t, query, args) {
		row[name] = args[i]
	}
}

// ---- characters

// TestUpdateColumns compares with the statement in client/Character.java saveCharToDB.
func TestUpdateColumns(t *testing.T) {
	const java = "UPDATE characters SET level = ?, fame = ?, str = ?, dex = ?, luk = ?, `int` = ?, exp = ?, gachaexp = ?, hp = ?, mp = ?, maxhp = ?, maxmp = ?, sp = ?, ap = ?, gm = ?, skincolor = ?, gender = ?, job = ?, hair = ?, face = ?, map = ?, meso = ?, hpMpUsed = ?, spawnpoint = ?, party = ?, buddyCapacity = ?, messengerid = ?, messengerposition = ?, mountlevel = ?, mountexp = ?, mounttiredness= ?, equipslots = ?, useslots = ?, setupslots = ?, etcslots = ?,  monsterbookcover = ?, vanquisherStage = ?, dojoPoints = ?, lastDojoStage = ?, finishedDojoTutorial = ?, vanquisherKills = ?, matchcardwins = ?, matchcardlosses = ?, matchcardties = ?, omokwins = ?, omoklosses = ?, omokties = ?, dataString = ?, fquest = ?, jailexpire = ?, partnerId = ?, marriageItemId = ?, lastExpGainTime = ?, ariantPoints = ?, partySearch = ? WHERE id = ?"
	query, args := UpdateCharacterSQL(New())
	normal := strings.NewReplacer("`", "", " ", "")
	if got, want := normal.Replace(query), normal.Replace(java); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	columnsOf(t, query, args)

	const insert = "INSERT INTO characters (str, dex, luk, `int`, gm, skincolor, gender, job, hair, face, map, meso, spawnpoint, accountid, name, world, hp, mp, maxhp, maxmp, level, ap, sp) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)"
	query, args = InsertCharacterSQL(New())
	if got, want := normal.Replace(query), normal.Replace(insert); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	columnsOf(t, query, args)
}

// distinctRow returns a characters row with a different value in every number column.
func distinctRow(t *testing.T) map[string]any {
	row := defaults(t, schema(t, "002-character.sql", "characters"))
	for i, name := range CharacterColumns() {
		row[name] = int64(1000 + i)
	}
	for name, v := range map[string]any{
		"name": "Tester", "world": int64(3), "job": int64(Evan5), "skincolor": int64(SkinPink), "gm": int64(3),
		"sp": "1,2,3,4,5,6,7,8,9,10", "dataString": "data", "HasMerchant": int64(1), "partySearch": int64(1), "finishedDojoTutorial": int64(1),
		"equipslots": int64(28), "useslots": int64(32), "setupslots": int64(36), "etcslots": int64(96),
		"createdate":      time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC),
		"lastLogoutTime":  time.Date(2021, 1, 2, 3, 4, 5, 0, time.UTC),
		"lastExpGainTime": time.Date(2022, 1, 2, 3, 4, 5, 0, time.UTC),
		"jailexpire":      int64(math.MaxInt64),
	} {
		row[name] = v
	}
	return row
}

func scanCharacter(t *testing.T, row map[string]any) *Character {
	t.Helper()
	c, err := ScanCharacterRow(rowOf(t, CharacterColumns(), row))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCharacterRoundTrip(t *testing.T) {
	row := distinctRow(t)
	c := scanCharacter(t, row)

	// A few by hand; the write below checks that the rest sit in the right fields.
	if c.ID != 1000 || c.Name != "Tester" || c.World != 3 || c.Job != Evan5 || c.JobSP() != 5 || c.Skin != SkinPink ||
		c.Luk != 1009 || c.Int != 1010 || c.MaxHP != 1013 || c.PQPoints != 1068 || c.JailExpiration != math.MaxInt64 {
		t.Errorf("scanned %+v", c)
	}

	// row -> struct -> row
	query, args := UpdateCharacterSQL(c)
	if args[len(args)-1] != c.ID {
		t.Error("update has the wrong id")
	}
	for i, name := range columnsOf(t, query, args) {
		got, err := driver.DefaultParameterConverter.ConvertValue(args[i])
		if err != nil {
			t.Fatal(err)
		}
		if got != row[name] {
			t.Errorf("column %s: %v, want %v", name, got, row[name])
		}
	}

	// struct -> row -> struct, for a changed character
	c.Level, c.Exp, c.Str, c.Job, c.Skin = 77, 88, 99, Bishop, SkinLight
	c.RemainingSP = [SkillBooks]int32{4}
	c.PartySearch, c.FinishedDojoTutorial = false, false
	c.GainSlots(InventoryEquip, 4)
	query, args = UpdateCharacterSQL(c)
	apply(t, row, query, args)
	if got := scanCharacter(t, row); !reflect.DeepEqual(got, c) {
		t.Errorf("got  %+v\nwant %+v", got, c)
	}
}

func TestCharacterInsertRoundTrip(t *testing.T) {
	c := NewDefault(12)
	c.Name, c.World, c.Hair, c.Face, c.MapID, c.Meso, c.Gender = "New", 1, 30030, 20000, 10000, 5, 1
	row := defaults(t, schema(t, "002-character.sql", "characters"))
	query, args := InsertCharacterSQL(c)
	apply(t, row, query, args)
	got := scanCharacter(t, row)

	// What the table's defaults add.
	c.BuddyCapacity, c.GuildRank, c.AllianceRank, c.FamilyID = 25, 5, 5, -1
	c.Rank, c.JobRank = 1, 1
	c.PartnerID, c.MarriageItemID, c.JailExpiration = 0, 0, 0
	c.CreateDate, c.LastLogoutTime, c.LastExpGainTime = got.CreateDate, got.LastLogoutTime, got.LastExpGainTime
	if !reflect.DeepEqual(got, c) {
		t.Errorf("got  %+v\nwant %+v", got, c)
	}
}

func TestCharacterRowQuirks(t *testing.T) {
	row := distinctRow(t)
	row["MerchantMesos"], row["HasMerchant"] = nil, nil
	row["gm"] = int64(-2)
	row["sp"] = "7,8,"
	row["marriageItemId"], row["partnerId"] = int64(5), int64(0)
	c := scanCharacter(t, row)
	if c.MerchantMesos != 0 || c.HasMerchant || c.GMLevel != 0 || c.RemainingSP != [SkillBooks]int32{7, 8} || c.MarriageItemID != -1 {
		t.Errorf("scanned %+v", c)
	}

	c.PartyID, c.MessengerID, c.MessengerPosition = 0, 0, 2
	c.Exp, c.GachaExp, c.Meso = -5, -6, -7
	saved := make(map[string]any)
	query, args := UpdateCharacterSQL(c)
	apply(t, saved, query, args)
	for name, want := range map[string]int32{"party": -1, "messengerid": 0, "messengerposition": 4, "exp": 5, "gachaexp": 6, "meso": -7} {
		if saved[name] != want {
			t.Errorf("%s saved as %v, want %d", name, saved[name], want)
		}
	}
	query, args = InsertCharacterSQL(c)
	apply(t, saved, query, args)
	if saved["meso"] != int32(7) || saved["spawnpoint"] != int32(0) {
		t.Errorf("inserted meso %v, spawnpoint %v", saved["meso"], saved["spawnpoint"])
	}
}

func TestCharacterRowErrors(t *testing.T) {
	for name, v := range map[string]any{
		"job": int64(113), "skincolor": int64(6), "world": int64(200), "guildid": int64(math.MaxUint32), "sp": "", "level": nil,
	} {
		row := distinctRow(t)
		row[name] = v
		if _, err := ScanCharacterRow(rowOf(t, CharacterColumns(), row)); err == nil {
			t.Errorf("%s = %v scanned", name, v)
		}
	}
	for _, sp := range []string{"1,x", "1, 2", "1,2,3,4,5,6,7,8,9,10,11", "3000000000"} {
		if _, err := parseSP(sp); err == nil {
			t.Errorf("parseSP(%q) worked", sp)
		}
	}
	if sp, err := parseSP(",,"); err != nil || sp != [SkillBooks]int32{} {
		t.Errorf("parseSP of commas: %v, %v", sp, err)
	}
	empty := &fakeRow{names: CharacterColumns(), done: true}
	db := sql.OpenDB(empty)
	defer func() { _ = db.Close() }()
	if _, err := ScanCharacterRow(db.QueryRow("")); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("no row gives %v", err)
	}
}

// ---- items

// fullEquip returns an equip with a different value in every field.
func fullEquip() *Item {
	it := NewEquip(sword, -11, 7)
	it.Owner, it.GiftFrom, it.Flag, it.Expiration = "owner", "giver", FlagLock|FlagUntradeable, 123456789012
	*it.Equip = Equip{
		UpgradeSlots: 7, Level: 2, Str: 3, Dex: 4, Int: 5, Luk: 6, HP: 70, MP: 80, WAtk: 9, MAtk: 10, WDef: 11, MDef: 12,
		Acc: 13, Avoid: 14, Hands: 15, Speed: 16, Jump: 17, Locked: 0, Vicious: 2, ItemLevel: 5, ItemExp: 1234, RingID: 99,
	}
	return it
}

// saveItem returns the joined row that saving an item makes.
func saveItem(t *testing.T, s ItemStore, owner int32, typ InventoryType, it *Item) map[string]any {
	t.Helper()
	row := map[string]any{"inventoryitemid": int64(55), "inventoryequipmentid": nil}
	for _, name := range ItemColumns() {
		if _, ok := row[name]; !ok {
			row[name] = nil
		}
	}
	query, args := InsertItemSQL(s, owner, typ, it)
	apply(t, row, query, args)
	if it.Equip != nil {
		query, args = InsertEquipSQL(55, it.Equip)
		apply(t, row, query, args)
		row["inventoryequipmentid"] = int64(66)
	}
	return row
}

func TestItemRoundTrip(t *testing.T) {
	pet := NewItem(5000000, 4, 1)
	pet.PetID, pet.Expiration, pet.GiftFrom = 31, 1e12, "giver"
	potions := NewItem(potion, 24, 100)
	potions.Owner, potions.Flag = "me", FlagKarmaUse
	tests := []struct {
		name  string
		store ItemStore
		typ   InventoryType
		item  *Item
	}{
		{"stack", StoreInventory, InventoryUse, potions},
		{"pet", StoreInventory, InventoryCash, pet},
		{"worn equip", StoreInventory, InventoryEquipped, fullEquip()},
		{"stored equip", StoreStorage, InventoryEquip, fullEquip()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row := saveItem(t, tt.store, 8, tt.typ, tt.item)
			got, err := ScanItemRow(rowOf(t, ItemColumns(), row))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Item, tt.item) {
				t.Errorf("got  %+v\nwant %+v", got.Item, tt.item)
			}
			owner := sql.Null[int32]{V: 8, Valid: true}
			want := ItemRow{ID: 55, Store: tt.store, CharacterID: owner, InventoryType: tt.typ, Item: got.Item}
			if tt.store.ByAccount() {
				want.CharacterID, want.AccountID = want.AccountID, owner
			}
			if tt.item.Equip != nil {
				want.EquipID = sql.Null[int32]{V: 66, Valid: true}
			}
			if got != want {
				t.Errorf("got  %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestItemRowQuirks(t *testing.T) {
	scan := func(typ InventoryType, it *Item, change map[string]any) (ItemRow, error) {
		row := saveItem(t, StoreInventory, 1, typ, it)
		for k, v := range change {
			row[k] = v
		}
		return ScanItemRow(rowOf(t, ItemColumns(), row))
	}

	// An equip without its inventoryequipment row is all zeros.
	got, err := scan(InventoryEquip, NewItem(sword, 1, 1), nil)
	if err != nil || got.Item.Equip == nil || *got.Item.Equip != (Equip{}) {
		t.Errorf("bare equip %+v, %v", got.Item, err)
	}
	// Slots are cast to a byte, but only for items that are not equips.
	got, err = scan(InventoryUse, NewItem(potion, 200, 1), nil)
	if err != nil || got.Item.Position != -56 {
		t.Errorf("slot %d, %v", got.Item.Position, err)
	}
	got, err = scan(InventoryEquipped, NewEquip(sword, -111, 0), map[string]any{"locked": int64(1), "vicious": int64(65537)})
	if err != nil || got.Item.Position != -111 || got.Item.Equip.Locked != 1 || got.Item.Equip.Vicious != 1 {
		t.Errorf("equip %+v, %v", got.Item, err)
	}
	got, err = scan(InventoryCash, NewItem(5000060, 1, 1), map[string]any{"petid": nil})
	if err != nil || got.Item.PetID != -1 || got.Item.Expiration != math.MaxInt64 {
		t.Errorf("permanent pet %+v, %v", got.Item, err)
	}

	if _, err = scan(InventoryEquip, NewEquip(sword, 1, 0), map[string]any{"quantity": int64(2)}); err == nil {
		t.Error("two equips in one slot scanned")
	}
	if _, err = scan(InventoryUse, NewItem(potion, 1, 1), map[string]any{"inventorytype": int64(7)}); err == nil {
		t.Error("unknown inventory type scanned")
	}
	if _, err = scan(InventoryEquip, NewEquip(sword, 1, 0), map[string]any{"itemlevel": int64(300)}); err == nil {
		t.Error("item level 300 scanned")
	}
}

func TestItemQueries(t *testing.T) {
	q := SelectItemsSQL(StoreInventory, true)
	if !strings.HasSuffix(q, " WHERE type = ? AND characterid = ? AND inventorytype = -1") {
		t.Error(q)
	}
	if q = SelectItemsSQL(StoreStorage, false); !strings.HasSuffix(q, " WHERE type = ? AND accountid = ?") {
		t.Error(q)
	}
	if q = DeleteItemsSQL(StoreMerchant); !strings.HasSuffix(q, " WHERE type = ? AND characterid = ?") {
		t.Error(q)
	}
	if q = SelectCharacterSQL(); !strings.HasPrefix(q, "SELECT `id`, `accountid`, ") || !strings.HasSuffix(q, "`jailexpire` FROM characters WHERE id = ?") {
		t.Error(q)
	}
}

// ---- skills and macros

var selectRE = regexp.MustCompile(`^SELECT (.*) FROM`)

func selected(query string) []string {
	return strings.Split(selectRE.FindStringSubmatch(query)[1], ", ")
}

func TestSkillRoundTrip(t *testing.T) {
	want := Skill{Level: 20, MasterLevel: 30, Expiration: -1}
	row := make(map[string]any)
	query, args := ReplaceSkillSQL(1, 1121000, want)
	apply(t, row, query, args)
	id, got, err := ScanSkillRow(rowOf(t, selected(SelectSkillsSQL), row))
	if err != nil || id != 1121000 || got != want {
		t.Errorf("skill %d %+v, %v", id, got, err)
	}
	row["skilllevel"] = int64(200)
	if _, _, err := ScanSkillRow(rowOf(t, selected(SelectSkillsSQL), row)); err == nil {
		t.Error("skill level 200 scanned")
	}
}

func TestSkillMacroRoundTrip(t *testing.T) {
	want := SkillMacro{Skill1: 1, Skill2: 2, Skill3: 3, Name: "combo", Shout: 1, Position: 4}
	row := make(map[string]any)
	query, args := InsertSkillMacroSQL(1, 4, &want)
	apply(t, row, query, args)
	got, err := ScanSkillMacroRow(rowOf(t, selected(SelectSkillMacrosSQL), row))
	if err != nil || *got != want {
		t.Errorf("macro %+v, %v", got, err)
	}
	row["name"] = nil
	if got, err = ScanSkillMacroRow(rowOf(t, selected(SelectSkillMacrosSQL), row)); err != nil || got.Name != "" {
		t.Errorf("macro without a name %+v, %v", got, err)
	}
	row["position"] = int64(5)
	if _, err = ScanSkillMacroRow(rowOf(t, selected(SelectSkillMacrosSQL), row)); err == nil {
		t.Error("macro position 5 scanned")
	}
}

// ---- the rest of Character

func TestStats(t *testing.T) {
	if s, ok := StatByValue(0x180008); !ok || s != StatPet || s.String() != "PET" {
		t.Error("StatByValue")
	}
	if _, ok := StatByValue(3); ok || Stat(3).String() != "3" {
		t.Error("unknown stat")
	}
	if s, ok := StatByName("MAXHP"); !ok || s != StatMaxHP {
		t.Error("StatByName")
	}
	if _, ok := StatByName("maxhp"); ok {
		t.Error("StatByName ignores case")
	}
	if s, ok := StatBy5ByteEncoding(256); !ok || s != StatInt {
		t.Error("StatBy5ByteEncoding")
	}
	if _, ok := StatBy5ByteEncoding(1024); ok {
		t.Error("StatBy5ByteEncoding takes HP")
	}
}

func TestCharacterBasics(t *testing.T) {
	c := NewDefault(1)
	c.Job = Pirate
	if c.JobStyle() != Brawler {
		t.Error("STR pirate")
	}
	c.Dex = c.Str
	if c.JobStyle() != Gunslinger {
		t.Error("DEX pirate")
	}
	c.MaxHP, c.MaxMP = 40000, 100
	if c.ClientMaxHP() != 30000 || c.ClientMaxMP() != 100 {
		t.Error("client pools")
	}
	c.SetGMLevel(9)
	if c.GMLevel != 9 || !c.IsGM() {
		t.Error("GM level")
	}
	if c.SetGMLevel(1); c.IsGM() {
		t.Error("level 1 is a GM")
	}
	c.Fame = 29999
	if c.GainFame(5) != 1 || c.Fame != 30000 || c.GainFame(-70000) != -60000 || c.Fame != -30000 || c.GainFame(3) != 3 {
		t.Error("fame")
	}
}
