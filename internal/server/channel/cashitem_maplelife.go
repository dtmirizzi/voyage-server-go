package channel

import (
	"context"
	"database/sql"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Maple Life: a card that makes a character of level 30.
// Port of the 543 of UseCashItemHandler.java, client/creator/CharacterFactory.java,
// client/creator/veteran and the parts of client/Character.java insertNewChar they use.

const (
	itemMapleLifeB    = 5432000
	maxCharacterSlots = 15
)

// The results of CharacterFactory.java createNewCharacter.
const (
	lifeCreated = 0
	lifeName    = -1
	lifeInvalid = -2
	lifeNoSlot  = -3
)

// veteranStore makes the characters of Maple Life. *DB implements it.
type veteranStore interface {
	Characters(ctx context.Context, accountID int32, world int) ([]database.Character, error)
	CreateVeteran(ctx context.Context, c *character.Character) (int32, error)
}

var _ veteranStore = (*DB)(nil)

// CreateVeteran writes a new character with its keys, items and skills.
func (d *DB) CreateVeteran(ctx context.Context, c *character.Character) (id int32, err error) {
	err = inTx(ctx, d.sql, func(tx *sql.Tx) error {
		insert := func(query string, args []any) (int64, error) {
			res, err := tx.ExecContext(ctx, query, args...)
			if err != nil {
				return 0, err
			}
			return res.LastInsertId()
		}
		row, err := insert(character.InsertCharacterSQL(c))
		if err != nil {
			return err
		}
		id = int32(row)
		for _, k := range character.DefaultKeymap() {
			if _, err := insert("INSERT INTO keymap (characterid, `key`, `type`, `action`) VALUES (?, ?, ?, ?)",
				[]any{id, k[0], k[1], k[2]}); err != nil {
				return err
			}
		}
		for _, inv := range c.Inventories() {
			for _, it := range inv.Items() {
				itemRow, err := insert(character.InsertItemSQL(character.StoreInventory, id, inv.Type(), it))
				if err != nil {
					return err
				}
				if it.Equip != nil {
					if _, err := insert(character.InsertEquipSQL(int32(itemRow), it.Equip)); err != nil {
						return err
					}
				}
			}
		}
		for _, skillID := range c.Skills.IDs() {
			skill, _ := c.Skills.Get(skillID)
			if _, err := insert("INSERT INTO skills (characterid, skillid, skilllevel, masterlevel, expiration) VALUES (?, ?, ?, ?, ?)",
				[]any{id, skillID, skill.Level, skill.MasterLevel, skill.Expiration}); err != nil {
				return err
			}
		}
		return nil
	})
	return id, err
}

// bagged is some of an item that a veteran starts with.
type bagged struct {
	item  int32
	count int16
}

// veteran is one of the five recipes of client/creator/veteran.
type veteran struct {
	job                   character.Job
	mapID                 int32
	str, dex, int_        int32
	ap, sp, hp, mp        int32
	top, bottom           [2]int32 // by gender
	shoes, weapon         int32
	bag                   [2][]int32 // equipment in the bag, by gender
	use                   []bagged
	hpBySP, mpBySP        []int32 // what improveSp adds
	firstSkill, restSkill int32   // where improveSp goes
}

var (
	potions = []bagged{{2000002, 100}, {2000003, 100}}

	// veterans are by the number the client sends.
	veterans = [...]veteran{
		{ // WarriorCreator.java
			job: character.Warrior, mapID: 102000000, str: 35, dex: 5, int_: 4, ap: 123, sp: 61, hp: 905, mp: 208,
			top: [2]int32{1040021, 0}, bottom: [2]int32{1060016, 0}, shoes: 1072039, weapon: 1302008,
			bag:    [2][]int32{{1442001, 1422001, 1312005}, {1051010, 1442001, 1422001, 1312005}},
			use:    potions,
			hpBySP: []int32{0, 72, 144, 212, 280, 348, 412, 476, 540, 600, 660}, firstSkill: 1000000, restSkill: 1000001,
		},
		{ // MagicianCreator.java
			job: character.Magician, mapID: 101000000, str: 12, dex: 5, int_: 20, ap: 138, sp: 67, hp: 405, mp: 729,
			top: [2]int32{0, 1041041}, bottom: [2]int32{0, 1061034}, shoes: 1072075, weapon: 1372003,
			bag:    [2][]int32{{1050003, 1382017}, {1382017}},
			use:    []bagged{{2000001, 100}, {2000006, 100}},
			mpBySP: []int32{0, 40, 80, 118, 156, 194, 230, 266, 302, 336, 370}, firstSkill: 2000000, restSkill: 2000001,
		},
		{ // BowmanCreator.java
			job: character.Bowman, mapID: 100000000, str: 12, dex: 25, int_: 4, ap: 133, sp: 61, hp: 797, mp: 404,
			top: [2]int32{1040067, 1041054}, bottom: [2]int32{1060056, 1061050}, shoes: 1072081, weapon: 1452005,
			bag: [2][]int32{{1462000}, {1462000}},
			use: potions,
		},
		{ // ThiefCreator.java
			job: character.Thief, mapID: 103000000, str: 12, dex: 25, int_: 4, ap: 133, sp: 61, hp: 794, mp: 407,
			top: [2]int32{1040057, 1041047}, bottom: [2]int32{1060043, 1061043}, shoes: 1072032, weapon: 1472008,
			bag: [2][]int32{{1332012}, {1332012}},
			use: append([]bagged{{2070000, 500}}, potions...),
		},
		{ // PirateCreator.java
			job: character.Pirate, mapID: 120000000, str: 12, dex: 20, int_: 4, ap: 138, sp: 61, hp: 846, mp: 503,
			shoes: 1072294, weapon: 1482004,
			bag: [2][]int32{{1052107, 1492004}, {1052107, 1492004}},
			use: append([]bagged{{2330000, 800}}, potions...),
		},
	}
)

const itemRelaxer = 3010000

// mapleLife makes a character from what the card's window sends, and reports whether the
// card is used up.
// Port of PacketCreator.java sendMapleLifeError and sendMapleLifeNameError.
func (s *session) mapleLife(id int32, p *packet.Reader) bool {
	hub := economyOf(s.srv)
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if id == itemMapleLifeB { // the card brings a slot with it
		_, ok, err := hub.addCharacterSlot(ctx, s.player.Char.AccountID)
		if err != nil {
			s.log.Error("could not add a character slot", "err", err)
			return false
		}
		if !ok {
			s.popup("You have already used up all 12 extra character slots.")
			return false
		}
	}
	name := p.ReadLengthPrefixedString()
	face, hair, color, skin := p.ReadInt(), p.ReadInt(), p.ReadInt(), p.ReadInt()
	gender, job, improveSp := p.ReadInt(), p.ReadInt(), p.ReadInt()
	recipe := veterans[4] // Java takes any other number for a pirate
	if job >= 0 && job < 4 {
		recipe = veterans[job]
	}
	// Java fails on these.
	if gender < 0 || gender > 1 || improveSp < 0 || int(improveSp) >= len(recipe.hpBySP) && recipe.hpBySP != nil ||
		int(improveSp) >= len(recipe.mpBySP) && recipe.mpBySP != nil {
		return false
	}
	status, err := s.createVeteran(ctx, recipe, name, face, hair+color, skin, gender, improveSp)
	if err != nil {
		s.log.Error("could not create a character", "name", name, "err", err)
		status = lifeInvalid
	}
	switch status {
	case lifeCreated:
		s.send(mapleLifeError(0))
		s.send(chat.Hint("#bSuccess#k on creation of the new character through the Maple Life card.", 500, 10))
		return true
	case lifeName:
		w := packet.NewOpcodeWriter(opcodes.Send_MAPLELIFE_RESULT)
		w.WriteInt(2)
		w.WriteInt(3)
		w.WriteByteInt(0)
		s.send(w)
	default:
		s.send(mapleLifeError(int32(-status)))
	}
	return false
}

func mapleLifeError(code int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MAPLELIFE_ERROR)
	w.WriteByteInt(0)
	w.WriteInt(code)
	return w
}

// createVeteran is createNewCharacter of CharacterFactory.java, with COLLECTIVE_CHARSLOT off.
func (s *session) createVeteran(ctx context.Context, v veteran, name string, face, hair, skin, gender, improveSp int32) (int, error) {
	store, ok := s.srv.store.(veteranStore)
	if !ok {
		return lifeInvalid, nil
	}
	accountID := s.player.Char.AccountID
	account, err := economyOf(s.srv).store.AccountEconomy(ctx, accountID)
	if err != nil {
		return 0, err
	}
	there, err := store.Characters(ctx, accountID, s.world)
	if err != nil {
		return 0, err
	}
	if len(there) >= int(account.CharSlots) {
		return lifeNoSlot, nil
	}
	if ok, err := s.canName(ctx, name); err != nil || !ok {
		return lifeName, err
	}
	if !s.srv.validLooks(gender, face, hair, skin) {
		s.log.Warn("tried to packet edit in character creation", "account", accountID)
		return lifeInvalid, nil
	}

	c := character.NewDefault(accountID)
	c.Name, c.World, c.Job, c.MapID = name, int8(s.world), v.job, v.mapID
	c.Face, c.Hair, c.Skin, c.Gender = face, hair, character.SkinColor(skin), gender
	c.Level, c.Meso = 30, 100000
	c.Str, c.Dex, c.Int = v.str, v.dex, v.int_
	c.MaxHP, c.MaxMP, c.RemainingAP = v.hp, v.mp, v.ap
	if v.hpBySP != nil {
		c.MaxHP += v.hpBySP[improveSp]
	}
	if v.mpBySP != nil {
		c.MaxMP += v.mpBySP[improveSp]
	}
	c.HP, c.MP = c.MaxHP, c.MaxMP
	sp := v.sp
	if improveSp > 0 && v.firstSkill != 0 {
		points := improveSp + 5
		sp -= points
		s.startingSkill(c, v.firstSkill, 5)
		if points > 5 {
			s.startingSkill(c, v.restSkill, points-5)
		}
	}
	c.RemainingSP[c.Job.SkillBook()] = sp

	worn := c.Inventory(character.InventoryEquipped)
	for _, wear := range []struct {
		item int32
		slot int16
	}{{v.top[gender], -5}, {v.bottom[gender], -6}, {v.shoes, -7}, {v.weapon, -11}} {
		if wear.item > 0 {
			it := s.srv.newStartingEquip(wear.item)
			it.Position = wear.slot
			worn.AddItemFromDB(it)
		}
	}
	for _, item := range v.bag[gender] {
		addStarting(c, character.InventoryEquip, s.srv.newStartingEquip(item))
	}
	for _, b := range append(slices.Clip(v.use), bagged{itemRelaxer, 1}) {
		addStarting(c, character.ItemInventoryType(b.item), character.NewItem(b.item, 0, b.count))
	}
	if c.ID, err = store.CreateVeteran(ctx, c); err != nil {
		return 0, err
	}
	s.showNewCharacter(c, account.Name)
	return lifeCreated, nil
}

// showNewCharacter sends the new character's entry, and tells the game masters.
// Port of the end of createNewCharacter in client/creator/CharacterFactory.java, and of
// PacketCreator.java addNewCharEntry and addCharEntry.
func (s *session) showNewCharacter(c *character.Character, account string) {
	p := &Player{Char: c}
	w := packet.NewOpcodeWriter(opcodes.Send_ADD_NEW_CHAR_ENTRY)
	w.WriteByteInt(0)
	addCharStats(w, p)
	addCharLook(w, p, c.Inventory(character.InventoryEquipped).Items())
	w.WriteByteInt(0) // in no family
	// A new one is no game master, and has no ranks yet.
	w.WriteByteInt(1)
	for range 4 {
		w.WriteInt(0)
	}
	s.send(w)

	s.srv.AnnounceNewCharacter(s.world, account, c.Name)
}

// AnnounceNewCharacter tells the game masters of a world, as the login server does of one
// that it made. Port of the end of client/creator/CharacterFactory.java.
func (srv *Server) AnnounceNewCharacter(world int, account, name string) {
	tip := chat.YellowTip("[New Char]: " + account + " has created a new character with IGN " + name)
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, m := range srv.players {
		if m.world == world && m.gmLevel.Load() > 1 {
			m.send(tip)
		}
	}
}

func addStarting(c *character.Character, kind character.InventoryType, it *character.Item) {
	inv := c.Inventory(kind)
	it.Position = inv.NextFreeSlot()
	inv.AddItem(it)
}

// startingSkill gives a skill a level, with all of its levels open.
func (s *session) startingSkill(c *character.Character, id, level int32) {
	c.Skills.Change(id, character.Skill{Level: int8(level), MasterLevel: s.srv.data.SkillLevels(id), Expiration: -1})
}

// newStartingEquip is server/ItemInformationProvider.java getEquipById.
func (srv *Server) newStartingEquip(id int32) *character.Item {
	it := character.NewEquip(id, 0, 0)
	if book := srv.book(); book != nil {
		info := book.itemInfo(id)
		stats := info.stats
		stats.UpgradeSlots = info.slots
		stats.RingID, stats.ItemLevel = -1, 1
		*it.Equip = stats
	}
	return it
}

// validLooks reports whether a new character may look so. The equipment is the server's, so
// it is not looked at.
// Port of client/creator/MakeCharInfoValidator.java and MakeCharInfo.java verifyCharacter.
func (srv *Server) validLooks(gender, face, hair, skin int32) bool {
	book := srv.book()
	if book == nil || book.etc == nil {
		return false
	}
	root := book.etc("MakeCharInfo.img")
	if root == nil {
		return false
	}
	path := "Info/CharMale"
	if gender == 1 {
		path = "Info/CharFemale"
	}
	info := root.ChildByPath(path)
	if info == nil {
		return false
	}
	has := func(list string, id int32) bool {
		n := info.ChildByPath(list)
		return n != nil && slices.ContainsFunc(n.Children(), func(c *data.Node) bool { return data.GetIntConvert(c, -1) == int(id) })
	}
	return has("0", face) && has("1", hair-hair%10) && has("2", hair%10) && has("3", skin)
}
