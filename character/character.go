// Package character is the state of a player character: stats, inventories, skills,
// and how they map to the database rows. It is the data model only; packets, timers
// and the rest of the behavior of client/Character.java live elsewhere.
//
// Nothing here locks. A character must have one owner at a time.
package character

import (
	"strconv"
	"time"
)

// Stat is a bit of the client's stat update mask. Port of client/Stat.java.
type Stat int32

// The stats.
const (
	StatSkin        Stat = 0x1
	StatFace        Stat = 0x2
	StatHair        Stat = 0x4
	StatLevel       Stat = 0x10
	StatJob         Stat = 0x20
	StatStr         Stat = 0x40
	StatDex         Stat = 0x80
	StatInt         Stat = 0x100
	StatLuk         Stat = 0x200
	StatHP          Stat = 0x400
	StatMaxHP       Stat = 0x800
	StatMP          Stat = 0x1000
	StatMaxMP       Stat = 0x2000
	StatAvailableAP Stat = 0x4000
	StatAvailableSP Stat = 0x8000
	StatExp         Stat = 0x10000
	StatFame        Stat = 0x20000
	StatMeso        Stat = 0x40000
	StatPet         Stat = 0x180008
	StatGachaExp    Stat = 0x200000
)

var statNames = map[Stat]string{
	StatSkin: "SKIN", StatFace: "FACE", StatHair: "HAIR", StatLevel: "LEVEL", StatJob: "JOB",
	StatStr: "STR", StatDex: "DEX", StatInt: "INT", StatLuk: "LUK",
	StatHP: "HP", StatMaxHP: "MAXHP", StatMP: "MP", StatMaxMP: "MAXMP",
	StatAvailableAP: "AVAILABLEAP", StatAvailableSP: "AVAILABLESP",
	StatExp: "EXP", StatFame: "FAME", StatMeso: "MESO", StatPet: "PET", StatGachaExp: "GACHAEXP",
}

// String returns the Java enum name, or the number of an unknown stat.
func (s Stat) String() string {
	if name, ok := statNames[s]; ok {
		return name
	}
	return strconv.Itoa(int(s))
}

// StatByValue returns the stat with a value, and whether there is one.
// Port of client/Stat.java getByValue.
func StatByValue(value int32) (Stat, bool) {
	_, ok := statNames[Stat(value)]
	return Stat(value), ok
}

// StatBy5ByteEncoding returns the ability stat a client bit stands for, and whether
// there is one. Port of client/Stat.java getBy5ByteEncoding.
func StatBy5ByteEncoding(encoded int32) (Stat, bool) {
	switch s := Stat(encoded); s {
	case StatStr, StatDex, StatInt, StatLuk:
		return s, true
	}
	return 0, false
}

// StatByName returns the stat with a Java enum name, and whether there is one.
// Port of client/Stat.java getByString.
func StatByName(name string) (Stat, bool) {
	for s, n := range statNames {
		if n == name {
			return s, true
		}
	}
	return 0, false
}

// SkinColor is a skin color id. Port of client/SkinColor.java.
type SkinColor int32

// The skin colors.
const (
	SkinLight  SkinColor = 0
	SkinTanned SkinColor = 1
	SkinDark   SkinColor = 2
	SkinPale   SkinColor = 3
	SkinBlue   SkinColor = 4
	SkinGreen  SkinColor = 5
	SkinWhite  SkinColor = 9
	SkinPink   SkinColor = 10
	SkinBrown  SkinColor = 11
)

// SkinColorByID returns the skin color with an id, and whether there is one.
// Port of client/SkinColor.java getById.
func SkinColorByID(id int32) (SkinColor, bool) {
	s := SkinColor(id)
	return s, (s >= SkinLight && s <= SkinGreen) || (s >= SkinWhite && s <= SkinBrown)
}

// SkillBooks is the number of SP pools. Port of the size of remainingSp in
// client/AbstractCharacterObject.java.
const SkillBooks = 10

// clientMaxPool is the highest max HP or MP the client is told.
const clientMaxPool = 30000

// Mount is the state of a character's mount. Port of the stored part of client/Mount.java.
type Mount struct {
	Level, Exp, Tiredness int32
}

// MiniGameRecord is the results of one kind of minigame.
type MiniGameRecord struct {
	Wins, Losses, Ties int32
}

// Character is a player character. It has a field for every column of the characters
// table, and the inventories, skills and macros.
// Port of the stored fields of client/Character.java and client/AbstractCharacterObject.java.
type Character struct {
	ID         int32
	AccountID  int32
	World      int8
	Name       string
	GMLevel    int32 // set with SetGMLevel
	CreateDate time.Time

	Level, Exp, GachaExp int32
	Job                  Job
	Str, Dex, Int, Luk   int32
	HP, MaxHP, MP, MaxMP int32
	HPMPAPUsed           int32 // column hpMpUsed: AP spent on HP and MP
	RemainingAP          int32
	RemainingSP          [SkillBooks]int32 // by Job.SkillBook
	Fame, QuestFame      int32
	Meso                 int32

	Skin       SkinColor
	Gender     int32
	Hair, Face int32

	// MapID and SpawnPoint are where the character goes at login. Java works both out
	// from the live map when it saves (forced return map, return map when dead, nearest
	// spawn point), so whoever has the map must set them before UpdateCharacterSQL.
	MapID      int32
	SpawnPoint int32

	PartyID           int32 // 0 or less for none
	BuddyCapacity     int32
	MessengerID       int32 // 0 or less for none
	MessengerPosition int32
	GuildID           int32 // 0 for none
	GuildRank         int32
	AllianceRank      int32
	FamilyID          int32
	PartnerID         int32
	MarriageItemID    int32
	PartySearch       bool // takes party search invites

	Rank, RankMove       int32
	JobRank, JobRankMove int32

	Mount            Mount
	Omok, MatchCard  MiniGameRecord
	MerchantMesos    int32
	HasMerchant      bool
	MonsterBookCover int32

	VanquisherStage, VanquisherKills int32
	AriantPoints                     int32
	DojoPoints, DojoStage            int32
	FinishedDojoTutorial             bool
	SummonValue, Reborns, PQPoints   int32 // stored, but unused by Java

	DataString      string
	LastLogoutTime  time.Time
	LastExpGainTime time.Time
	JailExpiration  int64 // Unix milliseconds

	Skills Skills
	Macros [MaxSkillMacros]*SkillMacro

	inventories [len(inventoryTypes)]*Inventory // in the order of inventoryTypes
}

// New returns a character with empty inventories of the default sizes.
// Port of the constructor and field defaults of client/Character.java.
func New() *Character {
	c := &Character{
		MessengerPosition: 4,
		PartnerID:         -1,
		MarriageItemID:    -1,
		JailExpiration:    -1,
		PartySearch:       true,
		Mount:             Mount{Level: 1},
	}
	for i, t := range inventoryTypes {
		limit := int8(DefaultSlotLimit)
		switch t {
		case InventoryCash:
			limit = CashSlotLimit
		case InventoryCanHold:
			limit = 0
		}
		c.inventories[i] = NewInventory(t, limit)
	}
	return c
}

// NewDefault returns a level 1 beginner of an account, as character creation starts from.
// Port of client/Character.java getDefault, without the key bindings and teleport rocks.
func NewDefault(accountID int32) *Character {
	c := New()
	c.AccountID = accountID
	c.Level = 1
	c.Str, c.Dex, c.Int, c.Luk = 12, 5, 4, 4
	c.HP, c.MaxHP, c.MP, c.MaxMP = 50, 50, 5, 5
	c.BuddyCapacity = 20 // InsertCharacterSQL leaves it out, so the row gets 25
	return c
}

// Inventory returns the inventory of a type, or nil if there is no such type.
// Port of client/Character.java getInventory.
func (c *Character) Inventory(t InventoryType) *Inventory {
	for i, x := range inventoryTypes {
		if x == t {
			return c.inventories[i]
		}
	}
	return nil
}

// Inventories returns every inventory in the order Java saves them.
func (c *Character) Inventories() []*Inventory {
	return append([]*Inventory(nil), c.inventories[:]...)
}

// SetGMLevel sets the GM level. Java means to cap it at 6 but does not, so only
// negative levels change. Port of client/Character.java setGMLevel.
func (c *Character) SetGMLevel(level int32) {
	c.GMLevel = max(level, 0)
}

// IsGM reports whether the character is a GM. Level 1 is not.
// Port of client/Character.java isGM.
func (c *Character) IsGM() bool { return c.GMLevel > 1 }

// JobStyle returns the character's fighting style; a pirate with more STR than DEX is
// a Brawler. Port of client/Character.java getJobStyle.
func (c *Character) JobStyle() Job {
	if c.Str > c.Dex {
		return c.Job.Style(StyleStr)
	}
	return c.Job.Style(StyleDex)
}

// JobSP returns the SP the character's job can spend.
// Port of client/Character.java getRemainingSp.
func (c *Character) JobSP() int32 {
	return c.RemainingSP[c.Job.SkillBook()]
}

// ClientMaxHP returns the max HP the client is told.
// Port of clientmaxhp in client/AbstractCharacterObject.java setMaxHp.
func (c *Character) ClientMaxHP() int32 { return min(clientMaxPool, c.MaxHP) }

// ClientMaxMP returns the max MP the client is told.
// Port of clientmaxmp in client/AbstractCharacterObject.java setMaxMp.
func (c *Character) ClientMaxMP() int32 { return min(clientMaxPool, c.MaxMP) }

// GainFame changes the fame, keeping it within 30000 of zero, and returns the change.
// Port of client/Character.java applyFame.
func (c *Character) GainFame(delta int32) int32 {
	fame := c.Fame + delta
	if fame < -30000 {
		delta = -(30000 + c.Fame)
	} else if fame > 30000 {
		delta = 30000 - c.Fame
	}
	c.Fame += delta
	return delta
}

// CanGainSlots reports whether an inventory can grow by slots.
// Port of client/Character.java canGainSlots.
func (c *Character) CanGainSlots(t InventoryType, slots int) bool {
	return int(c.Inventory(t).SlotLimit())+slots <= MaxSlotLimit
}

// GainSlots grows an inventory by slots, or reports false if it would get too big.
// Port of client/Character.java gainSlotsInternal.
func (c *Character) GainSlots(t InventoryType, slots int) bool {
	if !c.CanGainSlots(t, slots) {
		return false
	}
	inv := c.Inventory(t)
	inv.SetSlotLimit(int(inv.SlotLimit()) + slots)
	return true
}
