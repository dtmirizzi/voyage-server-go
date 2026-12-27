package character

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

// Row is what the scan functions read from: a *sql.Row, or a *sql.Rows after Next.
// Timestamps must come as time.Time, which for MySQL means the parseTime option.
type Row interface {
	Scan(dest ...any) error
}

// column is a column with where its value is read to, or what is written to it.
type column struct {
	name  string
	value any
}

func columnNames(cols []column) []string {
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = c.name
	}
	return names
}

func columnValues(cols []column) []any {
	values := make([]any, len(cols))
	for i, c := range cols {
		values[i] = c.value
	}
	return values
}

func quoteColumns(names []string) string {
	return "`" + strings.Join(names, "`, `") + "`"
}

func insertSQL(verb, table string, cols []column) string {
	return verb + " INTO " + table + " (" + quoteColumns(columnNames(cols)) + ") VALUES (" +
		strings.TrimSuffix(strings.Repeat("?, ", len(cols)), ", ") + ")"
}

// ---- characters

// characterRow is the columns of the characters table that do not go straight into a
// field of Character. NULL reads as 0, as with JDBC's getInt.
type characterRow struct {
	sp                                string
	job, skin, gm                     int32
	merchantMesos, hasMerchant        sql.Null[int32]
	equipSlots, useSlots              int8
	setupSlots, etcSlots              int8
	finishedDojoTutorial, partySearch int32
}

// columns lists the characters table in the order SELECT * gives it, which is that of
// resources/db/tables/002-character.sql.
func (r *characterRow) columns(c *Character) []column {
	return []column{
		{"id", &c.ID},
		{"accountid", &c.AccountID},
		{"world", &c.World},
		{"name", &c.Name},
		{"level", &c.Level},
		{"exp", &c.Exp},
		{"gachaexp", &c.GachaExp},
		{"str", &c.Str},
		{"dex", &c.Dex},
		{"luk", &c.Luk},
		{"int", &c.Int},
		{"hp", &c.HP},
		{"mp", &c.MP},
		{"maxhp", &c.MaxHP},
		{"maxmp", &c.MaxMP},
		{"meso", &c.Meso},
		{"hpMpUsed", &c.HPMPAPUsed},
		{"job", &r.job},
		{"skincolor", &r.skin},
		{"gender", &c.Gender},
		{"fame", &c.Fame},
		{"fquest", &c.QuestFame},
		{"hair", &c.Hair},
		{"face", &c.Face},
		{"ap", &c.RemainingAP},
		{"sp", &r.sp},
		{"map", &c.MapID},
		{"spawnpoint", &c.SpawnPoint},
		{"gm", &r.gm},
		{"party", &c.PartyID},
		{"buddyCapacity", &c.BuddyCapacity},
		{"createdate", &c.CreateDate},
		{"rank", &c.Rank},
		{"rankMove", &c.RankMove},
		{"jobRank", &c.JobRank},
		{"jobRankMove", &c.JobRankMove},
		{"guildid", &c.GuildID},
		{"guildrank", &c.GuildRank},
		{"messengerid", &c.MessengerID},
		{"messengerposition", &c.MessengerPosition},
		{"mountlevel", &c.Mount.Level},
		{"mountexp", &c.Mount.Exp},
		{"mounttiredness", &c.Mount.Tiredness},
		{"omokwins", &c.Omok.Wins},
		{"omoklosses", &c.Omok.Losses},
		{"omokties", &c.Omok.Ties},
		{"matchcardwins", &c.MatchCard.Wins},
		{"matchcardlosses", &c.MatchCard.Losses},
		{"matchcardties", &c.MatchCard.Ties},
		{"MerchantMesos", &r.merchantMesos},
		{"HasMerchant", &r.hasMerchant},
		{"equipslots", &r.equipSlots},
		{"useslots", &r.useSlots},
		{"setupslots", &r.setupSlots},
		{"etcslots", &r.etcSlots},
		{"familyId", &c.FamilyID},
		{"monsterbookcover", &c.MonsterBookCover},
		{"allianceRank", &c.AllianceRank},
		{"vanquisherStage", &c.VanquisherStage},
		{"ariantPoints", &c.AriantPoints},
		{"dojoPoints", &c.DojoPoints},
		{"lastDojoStage", &c.DojoStage},
		{"finishedDojoTutorial", &r.finishedDojoTutorial},
		{"vanquisherKills", &c.VanquisherKills},
		{"summonValue", &c.SummonValue},
		{"partnerId", &c.PartnerID},
		{"marriageItemId", &c.MarriageItemID},
		{"reborns", &c.Reborns},
		{"PQPoints", &c.PQPoints},
		{"dataString", &c.DataString},
		{"lastLogoutTime", &c.LastLogoutTime},
		{"lastExpGainTime", &c.LastExpGainTime},
		{"partySearch", &r.partySearch},
		{"jailexpire", &c.JailExpiration},
	}
}

// CharacterColumns returns the columns ScanCharacterRow reads, in order. They are all
// the columns of the characters table, as SELECT * gives them.
func CharacterColumns() []string {
	return columnNames(new(characterRow).columns(new(Character)))
}

// SelectCharacterSQL returns the query for one character by id, for ScanCharacterRow.
// Port of the first query of client/Character.java loadCharFromDB.
func SelectCharacterSQL() string {
	return "SELECT " + quoteColumns(CharacterColumns()) + " FROM characters WHERE id = ?"
}

// ScanCharacterRow reads a character from a row of CharacterColumns. The inventories
// get their sizes but no items, and there are no skills or macros.
//
// Java loads an unknown job or skin color as null and then fails on it; here it is an
// error. Java also clears PartnerID and MarriageItemID when the world has no marriage
// for the character, which is up to the caller.
// Port of the characters part of client/Character.java loadCharFromDB.
func ScanCharacterRow(row Row) (*Character, error) {
	c := New()
	var r characterRow
	if err := row.Scan(columnValues(r.columns(c))...); err != nil {
		return nil, fmt.Errorf("character: scan characters row: %w", err)
	}
	var ok bool
	if c.Job, ok = JobByID(r.job); !ok {
		return nil, fmt.Errorf("character: character %d: unknown job %d", c.ID, r.job)
	}
	if c.Skin, ok = SkinColorByID(r.skin); !ok {
		return nil, fmt.Errorf("character: character %d: unknown skin color %d", c.ID, r.skin)
	}
	var err error
	if c.RemainingSP, err = parseSP(r.sp); err != nil {
		return nil, fmt.Errorf("character: character %d: %w", c.ID, err)
	}
	c.SetGMLevel(r.gm)
	c.MerchantMesos = r.merchantMesos.V
	c.HasMerchant = r.hasMerchant.V == 1
	c.FinishedDojoTutorial = r.finishedDojoTutorial == 1
	c.PartySearch = r.partySearch == -1 || r.partySearch > 0 // JDBC's getBoolean
	c.Inventory(InventoryEquip).SetSlotLimit(int(r.equipSlots))
	c.Inventory(InventoryUse).SetSlotLimit(int(r.useSlots))
	c.Inventory(InventorySetup).SetSlotLimit(int(r.setupSlots))
	c.Inventory(InventoryEtc).SetSlotLimit(int(r.etcSlots))
	if c.MarriageItemID > 0 && c.PartnerID <= 0 {
		c.MarriageItemID = -1
	}
	return c, nil
}

// parseSP reads the sp column. Fewer than ten numbers leave the rest 0. Like Java's
// split, it ignores commas at the end.
// Port of client/Character.java loadCharSkillPoints.
func parseSP(s string) (sp [SkillBooks]int32, err error) {
	trimmed := strings.TrimRight(s, ",")
	if trimmed == "" && s != "" {
		return sp, nil
	}
	parts := strings.Split(trimmed, ",")
	if len(parts) > len(sp) {
		return sp, fmt.Errorf("bad sp %q: more than %d skill books", s, len(sp))
	}
	for i, p := range parts {
		n, err := strconv.ParseInt(p, 10, 32)
		if err != nil {
			return sp, fmt.Errorf("bad sp %q: %w", s, err)
		}
		sp[i] = int32(n)
	}
	return sp, nil
}

// formatSP is the reverse of parseSP. Port of the sp part of client/Character.java saveCharToDB.
func formatSP(sp [SkillBooks]int32) string {
	parts := make([]string, len(sp))
	for i, n := range sp {
		parts[i] = strconv.Itoa(int(n))
	}
	return strings.Join(parts, ",")
}

// abs is Java's Math.abs, which leaves the lowest int as it is.
func abs(n int32) int32 {
	if n < 0 {
		return -n
	}
	return n
}

func boolInt(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

// UpdateCharacterSQL returns the statement that saves a character, and its arguments.
// It leaves out the columns Java saves elsewhere (name, world, guild, ranks, merchant,
// family and so on). Without a party it writes -1, and without a messenger position 4.
// Port of the characters part of client/Character.java saveCharToDB.
func UpdateCharacterSQL(c *Character) (string, []any) {
	party := c.PartyID
	if party <= 0 {
		party = -1
	}
	messenger, messengerPosition := c.MessengerID, c.MessengerPosition
	if messenger <= 0 {
		messenger, messengerPosition = 0, 4
	}
	cols := []column{
		{"level", c.Level},
		{"fame", c.Fame},
		{"str", c.Str},
		{"dex", c.Dex},
		{"luk", c.Luk},
		{"int", c.Int},
		{"exp", abs(c.Exp)},
		{"gachaexp", abs(c.GachaExp)},
		{"hp", c.HP},
		{"mp", c.MP},
		{"maxhp", c.MaxHP},
		{"maxmp", c.MaxMP},
		{"sp", formatSP(c.RemainingSP)},
		{"ap", c.RemainingAP},
		{"gm", c.GMLevel},
		{"skincolor", int32(c.Skin)},
		{"gender", c.Gender},
		{"job", int32(c.Job)},
		{"hair", c.Hair},
		{"face", c.Face},
		{"map", c.MapID},
		{"meso", c.Meso},
		{"hpMpUsed", c.HPMPAPUsed},
		{"spawnpoint", c.SpawnPoint},
		{"party", party},
		{"buddyCapacity", c.BuddyCapacity},
		{"messengerid", messenger},
		{"messengerposition", messengerPosition},
		{"mountlevel", c.Mount.Level},
		{"mountexp", c.Mount.Exp},
		{"mounttiredness", c.Mount.Tiredness},
		{"equipslots", c.Inventory(InventoryEquip).SlotLimit()},
		{"useslots", c.Inventory(InventoryUse).SlotLimit()},
		{"setupslots", c.Inventory(InventorySetup).SlotLimit()},
		{"etcslots", c.Inventory(InventoryEtc).SlotLimit()},
		{"monsterbookcover", c.MonsterBookCover},
		{"vanquisherStage", c.VanquisherStage},
		{"dojoPoints", c.DojoPoints},
		{"lastDojoStage", c.DojoStage},
		{"finishedDojoTutorial", boolInt(c.FinishedDojoTutorial)},
		{"vanquisherKills", c.VanquisherKills},
		{"matchcardwins", c.MatchCard.Wins},
		{"matchcardlosses", c.MatchCard.Losses},
		{"matchcardties", c.MatchCard.Ties},
		{"omokwins", c.Omok.Wins},
		{"omoklosses", c.Omok.Losses},
		{"omokties", c.Omok.Ties},
		{"dataString", c.DataString},
		{"fquest", c.QuestFame},
		{"jailexpire", c.JailExpiration},
		{"partnerId", c.PartnerID},
		{"marriageItemId", c.MarriageItemID},
		{"lastExpGainTime", c.LastExpGainTime},
		{"ariantPoints", c.AriantPoints},
		{"partySearch", boolInt(c.PartySearch)},
	}
	query := "UPDATE characters SET `" + strings.Join(columnNames(cols), "` = ?, `") + "` = ? WHERE id = ?"
	return query, append(columnValues(cols), c.ID)
}

// InsertCharacterSQL returns the statement that creates a character, and its arguments.
// The row's id is the statement's last insert id. The spawn point is always 0, and the
// columns left out take the table's defaults.
// Port of the characters part of client/Character.java insertNewChar.
func InsertCharacterSQL(c *Character) (string, []any) {
	cols := []column{
		{"str", c.Str},
		{"dex", c.Dex},
		{"luk", c.Luk},
		{"int", c.Int},
		{"gm", c.GMLevel},
		{"skincolor", int32(c.Skin)},
		{"gender", c.Gender},
		{"job", int32(c.Job)},
		{"hair", c.Hair},
		{"face", c.Face},
		{"map", c.MapID},
		{"meso", abs(c.Meso)},
		{"spawnpoint", int32(0)},
		{"accountid", c.AccountID},
		{"name", c.Name},
		{"world", c.World},
		{"hp", c.HP},
		{"mp", c.MP},
		{"maxhp", c.MaxHP},
		{"maxmp", c.MaxMP},
		{"level", c.Level},
		{"ap", c.RemainingAP},
		{"sp", formatSP(c.RemainingSP)},
	}
	return insertSQL("INSERT", "characters", cols), columnValues(cols)
}

// ---- inventoryitems and inventoryequipment

// ItemStore is where a saved item is: the type column of inventoryitems.
// Port of client/inventory/ItemFactory.java. Items of StoreMerchant also have a row in
// inventorymerchant, which this package does not cover.
type ItemStore int32

// The item stores.
const (
	StoreInventory     ItemStore = 1
	StoreStorage       ItemStore = 2
	StoreCashExplorer  ItemStore = 3
	StoreCashCygnus    ItemStore = 4
	StoreCashAran      ItemStore = 5
	StoreMerchant      ItemStore = 6
	StoreCashOverall   ItemStore = 7
	StoreMarriageGifts ItemStore = 8
	StoreDuey          ItemStore = 9
)

// ByAccount reports whether the store's items belong to an account, not a character.
func (s ItemStore) ByAccount() bool {
	switch s {
	case StoreStorage, StoreCashExplorer, StoreCashCygnus, StoreCashAran, StoreCashOverall:
		return true
	}
	return false
}

func (s ItemStore) ownerColumn() string {
	if s.ByAccount() {
		return "accountid"
	}
	return "characterid"
}

// ItemRow is an item with the parts of its row that say where it is.
type ItemRow struct {
	ID            int32 // inventoryitemid
	Store         ItemStore
	CharacterID   sql.Null[int32]
	AccountID     sql.Null[int32]
	InventoryType InventoryType
	EquipID       sql.Null[int32] // inventoryequipmentid
	Item          *Item
}

// itemRow is the raw columns of an item. The equipment columns are NULL for an item
// without an inventoryequipment row.
type itemRow struct {
	inventoryType                int8
	itemID                       int32
	position, quantity, flag     int32
	owner, giftFrom              string
	petID                        sql.Null[int32]
	expiration                   int64
	level, itemLevel             sql.Null[int8]
	upgradeSlots, str, dex, int_ sql.Null[int32]
	luk, hp, mp, watk, matk      sql.Null[int32]
	wdef, mdef, acc, avoid       sql.Null[int32]
	hands, speed, jump, locked   sql.Null[int32]
	vicious, itemExp, ringID     sql.Null[int32]
}

// columns lists the join of the two tables in the order SELECT * gives it, which is
// that of resources/db/tables/003-inventory.sql with the shared inventoryitemid once.
func (r *itemRow) columns(row *ItemRow) []column {
	return []column{
		{"inventoryitemid", &row.ID},
		{"type", &row.Store},
		{"characterid", &row.CharacterID},
		{"accountid", &row.AccountID},
		{"itemid", &r.itemID},
		{"inventorytype", &r.inventoryType},
		{"position", &r.position},
		{"quantity", &r.quantity},
		{"owner", &r.owner},
		{"petid", &r.petID},
		{"flag", &r.flag},
		{"expiration", &r.expiration},
		{"giftFrom", &r.giftFrom},
		{"inventoryequipmentid", &row.EquipID},
		{"upgradeslots", &r.upgradeSlots},
		{"level", &r.level},
		{"str", &r.str},
		{"dex", &r.dex},
		{"int", &r.int_},
		{"luk", &r.luk},
		{"hp", &r.hp},
		{"mp", &r.mp},
		{"watk", &r.watk},
		{"matk", &r.matk},
		{"wdef", &r.wdef},
		{"mdef", &r.mdef},
		{"acc", &r.acc},
		{"avoid", &r.avoid},
		{"hands", &r.hands},
		{"speed", &r.speed},
		{"jump", &r.jump},
		{"locked", &r.locked},
		{"vicious", &r.vicious},
		{"itemlevel", &r.itemLevel},
		{"itemexp", &r.itemExp},
		{"ringid", &r.ringID},
	}
}

// ItemColumns returns the columns ScanItemRow reads, in order. They are those of
// inventoryitems joined to inventoryequipment using inventoryitemid, as SELECT * gives them.
func ItemColumns() []string {
	return columnNames(new(itemRow).columns(new(ItemRow)))
}

// SelectItemsSQL returns the query for the items of a store, for ScanItemRow. Its
// arguments are the store and the character or account id. equippedOnly leaves out all
// but worn items. Like Java's, it has no ORDER BY.
// Port of the query of client/inventory/ItemFactory.java loadItemsCommon.
func SelectItemsSQL(s ItemStore, equippedOnly bool) string {
	query := "SELECT " + quoteColumns(ItemColumns()) + " FROM inventoryitems " +
		"LEFT JOIN inventoryequipment USING(inventoryitemid) WHERE type = ? AND " + s.ownerColumn() + " = ?"
	if equippedOnly {
		query += " AND inventorytype = " + strconv.Itoa(int(InventoryEquipped))
	}
	return query
}

// ScanItemRow reads an item from a row of ItemColumns. It is equipment if its inventory
// type is an equip one, whatever its id. Numbers too big for a field wrap around where
// Java casts them, including the slot of other items, which Java casts to a byte.
//
// Equipment without an inventoryequipment row gets all zeros, as in Java, and so ring
// id 0 rather than -1.
// Port of client/inventory/ItemFactory.java loadItemsCommon and loadEquipFromResultSet.
func ScanItemRow(row Row) (ItemRow, error) {
	var ret ItemRow
	var r itemRow
	if err := row.Scan(columnValues(r.columns(&ret))...); err != nil {
		return ItemRow{}, fmt.Errorf("character: scan inventoryitems row: %w", err)
	}
	var ok bool
	if ret.InventoryType, ok = InventoryTypeByID(r.inventoryType); !ok {
		return ItemRow{}, fmt.Errorf("character: item row %d: unknown inventory type %d", ret.ID, r.inventoryType)
	}

	if ret.InventoryType == InventoryEquip || ret.InventoryType == InventoryEquipped {
		it := NewEquip(r.itemID, int16(r.position), int8(r.upgradeSlots.V))
		if err := it.SetQuantity(int16(r.quantity)); err != nil {
			return ItemRow{}, err
		}
		*it.Equip = Equip{
			UpgradeSlots: int8(r.upgradeSlots.V),
			Level:        r.level.V,
			Str:          int16(r.str.V),
			Dex:          int16(r.dex.V),
			Int:          int16(r.int_.V),
			Luk:          int16(r.luk.V),
			HP:           int16(r.hp.V),
			MP:           int16(r.mp.V),
			WAtk:         int16(r.watk.V),
			MAtk:         int16(r.matk.V),
			WDef:         int16(r.wdef.V),
			MDef:         int16(r.mdef.V),
			Acc:          int16(r.acc.V),
			Avoid:        int16(r.avoid.V),
			Hands:        int16(r.hands.V),
			Speed:        int16(r.speed.V),
			Jump:         int16(r.jump.V),
			Locked:       r.locked.V,
			Vicious:      int16(r.vicious.V),
			ItemLevel:    r.itemLevel.V,
			ItemExp:      float32(r.itemExp.V),
			RingID:       r.ringID.V,
		}
		ret.Item = it
	} else {
		ret.Item = NewItem(r.itemID, int16(int8(r.position)), int16(r.quantity))
		if r.petID.Valid {
			ret.Item.PetID = r.petID.V
		}
	}
	ret.Item.Owner = r.owner
	ret.Item.Flag = int16(r.flag)
	ret.Item.SetExpiration(r.expiration)
	ret.Item.GiftFrom = r.giftFrom
	return ret, nil
}

// DeleteItemsSQL returns the statement that deletes the items of a store, as saving
// starts with. Its arguments are the store and the character or account id.
// Port of the first statement of client/inventory/ItemFactory.java saveItemsCommon.
func DeleteItemsSQL(s ItemStore) string {
	return "DELETE inventoryitems, inventoryequipment FROM inventoryitems " +
		"LEFT JOIN inventoryequipment USING(inventoryitemid) WHERE type = ? AND " + s.ownerColumn() + " = ?"
}

// InsertItemSQL returns the statement that saves an item, and its arguments. ownerID is
// a character or account id, depending on the store. If t is an equip type, an
// InsertEquipSQL with the statement's last insert id must follow.
// Port of client/inventory/ItemFactory.java saveItemsCommon.
func InsertItemSQL(s ItemStore, ownerID int32, t InventoryType, it *Item) (string, []any) {
	var characterID, accountID any // one of them NULL
	if s.ByAccount() {
		accountID = ownerID
	} else {
		characterID = ownerID
	}
	cols := []column{
		{"type", int32(s)},
		{"characterid", characterID},
		{"accountid", accountID},
		{"itemid", it.ItemID},
		{"inventorytype", int8(t)},
		{"position", it.Position},
		{"quantity", it.Quantity},
		{"owner", it.Owner},
		{"petid", it.PetID},
		{"flag", it.Flag},
		{"expiration", it.Expiration},
		{"giftFrom", it.GiftFrom},
	}
	return insertSQL("INSERT", "inventoryitems", cols), columnValues(cols)
}

// InsertEquipSQL returns the statement that saves the equipment part of an item, and
// its arguments. itemRowID is the id of the item's inventoryitems row. The locked
// column is always written as 0.
// Port of client/inventory/ItemFactory.java saveItemsCommon.
func InsertEquipSQL(itemRowID int32, e *Equip) (string, []any) {
	cols := []column{
		{"inventoryitemid", itemRowID},
		{"upgradeslots", e.UpgradeSlots},
		{"level", e.Level},
		{"str", e.Str},
		{"dex", e.Dex},
		{"int", e.Int},
		{"luk", e.Luk},
		{"hp", e.HP},
		{"mp", e.MP},
		{"watk", e.WAtk},
		{"matk", e.MAtk},
		{"wdef", e.WDef},
		{"mdef", e.MDef},
		{"acc", e.Acc},
		{"avoid", e.Avoid},
		{"hands", e.Hands},
		{"speed", e.Speed},
		{"jump", e.Jump},
		{"locked", int32(0)},
		{"vicious", e.Vicious},
		{"itemlevel", e.ItemLevel},
		{"itemexp", e.ItemExpInt()},
		{"ringid", e.RingID},
	}
	return insertSQL("INSERT", "inventoryequipment", cols), columnValues(cols)
}

// ---- skills and skillmacros

// The statements for skills and macros that take a character id; DeleteSkillSQL takes
// a skill id first. Ports of the queries of client/Character.java loadCharFromDB,
// changeSkillLevel and saveCharToDB.
const (
	SelectSkillsSQL      = "SELECT skillid, skilllevel, masterlevel, expiration FROM skills WHERE characterid = ?"
	DeleteSkillSQL       = "DELETE FROM skills WHERE skillid = ? AND characterid = ?"
	SelectSkillMacrosSQL = "SELECT skill1, skill2, skill3, name, shout, position FROM skillmacros WHERE characterid = ?"
	DeleteSkillMacrosSQL = "DELETE FROM skillmacros WHERE characterid = ?"
)

// ScanSkillRow reads a skill from a row of SelectSkillsSQL. Java drops the skills that
// are not in the game data, which is up to the caller.
// Port of the skills part of client/Character.java loadCharFromDB.
func ScanSkillRow(row Row) (skillID int32, skill Skill, err error) {
	if err := row.Scan(&skillID, &skill.Level, &skill.MasterLevel, &skill.Expiration); err != nil {
		return 0, Skill{}, fmt.Errorf("character: scan skills row: %w", err)
	}
	return skillID, skill, nil
}

// ReplaceSkillSQL returns the statement that saves a skill, and its arguments.
// Port of the skills part of client/Character.java saveCharToDB.
func ReplaceSkillSQL(characterID, skillID int32, skill Skill) (string, []any) {
	cols := []column{
		{"characterid", characterID},
		{"skillid", skillID},
		{"skilllevel", skill.Level},
		{"masterlevel", skill.MasterLevel},
		{"expiration", skill.Expiration},
	}
	return insertSQL("REPLACE", "skills", cols), columnValues(cols)
}

// ScanSkillMacroRow reads a macro from a row of SelectSkillMacrosSQL. It goes in
// Character.Macros at its position; a position that does not fit is an error, as it is
// in Java. A NULL name reads as "".
// Port of the skillmacros part of client/Character.java loadCharFromDB.
func ScanSkillMacroRow(row Row) (*SkillMacro, error) {
	var m SkillMacro
	var name sql.NullString
	if err := row.Scan(&m.Skill1, &m.Skill2, &m.Skill3, &name, &m.Shout, &m.Position); err != nil {
		return nil, fmt.Errorf("character: scan skillmacros row: %w", err)
	}
	if m.Position < 0 || m.Position >= MaxSkillMacros {
		return nil, fmt.Errorf("character: skill macro position %d", m.Position)
	}
	m.Name = name.String
	return &m, nil
}

// InsertSkillMacroSQL returns the statement that saves the macro at an index of
// Character.Macros, and its arguments. As in Java the index is what is saved, not
// m.Position.
// Port of the skillmacros part of client/Character.java saveCharToDB.
func InsertSkillMacroSQL(characterID int32, index int, m *SkillMacro) (string, []any) {
	cols := []column{
		{"characterid", characterID},
		{"skill1", m.Skill1},
		{"skill2", m.Skill2},
		{"skill3", m.Skill3},
		{"name", m.Name},
		{"shout", m.Shout},
		{"position", int32(index)},
	}
	return insertSQL("INSERT", "skillmacros", cols), columnValues(cols)
}
