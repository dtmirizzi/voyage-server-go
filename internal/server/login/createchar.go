package login

import (
	"context"
	"regexp"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Character creation on the login server. Port of
// net/server/handlers/login/CreateCharHandler.java and CheckCharNameHandler.java,
// with the recipes of client/creator/novice/{Noblesse,Beginner,Legend}Creator.java
// and CharacterFactory.java. The wire format matches the Voyage web client's
// src/net/login.js createChar and checkName.

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9]{3,12}$`)

// blockedNames is Character.java BLOCKED_NAMES (names no character may contain).
var blockedNames = []string{
	"admin", "owner", "moderator", "intern", "donor", "administrator", "fredrick", "help",
	"helper", "alert", "notice", "maplestory", "fuck", "wizet", "fucking", "negro", "fuk",
	"fuc", "penis", "pussy", "asshole", "gay", "nigger", "homo", "suck", "cum", "shit",
	"shitty", "condom", "security", "official", "rape", "nigga", "sex", "tit", "boner",
	"orgy", "clit", "fatass", "bitch", "support", "gamemaster", "cock", "gaay", "gm",
	"operate", "master", "sysop", "party", "gamemaster", "community", "message", "event",
	"test", "meso", "scania", "yata", "asiasoft", "henesys",
}

// charNameResponse is PacketCreator.java charNameResponse: CHAR_NAME_RESPONSE,
// the name, and 1 if used (taken or not allowed) else 0.
func charNameResponse(name string, used bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CHAR_NAME_RESPONSE)
	w.WriteMapleString(name)
	if used {
		w.WriteByteInt(1)
	} else {
		w.WriteByteInt(0)
	}
	return w
}

// newCharEntry is PacketCreator.java addNewCharEntry / addNewCharEntryFailed:
// ADD_NEW_CHAR_ENTRY followed by 0 + the character entry, or by the failure code.
func newCharEntry(c *database.Character, failure int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ADD_NEW_CHAR_ENTRY)
	w.WriteByteInt(failure)
	if c != nil {
		addCharEntry(w, c, false)
	}
	return w
}

func (s *session) handleCheckCharName(ctx context.Context, p *packet.Reader) error {
	name := p.ReadLengthPrefixedString()
	ok, err := s.nameAllowed(ctx, name)
	if err != nil {
		return err
	}
	s.send(charNameResponse(name, !ok))
	return nil
}

// nameAllowed is Character.java canCreateChar: 3-12 alphanumerics, none of
// BLOCKED_NAMES (case-insensitive), and not already taken in the database.
func (s *session) nameAllowed(ctx context.Context, name string) (bool, error) {
	if !namePattern.MatchString(name) {
		return false, nil
	}
	lower := strings.ToLower(name)
	for _, bad := range blockedNames {
		if strings.Contains(lower, bad) {
			return false, nil
		}
	}
	taken, err := s.srv.store.CharNameInUse(ctx, name)
	if err != nil {
		return false, err
	}
	return !taken, nil
}

// creatorRecipe is the recipe table of the three novice creators.
type creatorRecipe struct {
	job   int
	mapID int32
	guide int32 // guide item in the ETC tab (4161001 / 4161047 / 4161048)
}

func recipeForJobKind(kind int32) (creatorRecipe, bool) {
	switch kind {
	case 0: // Knights of Cygnus: NoblesseCreator -> Noblesse (1000) on 130030000
		return creatorRecipe{job: 1000, mapID: 130030000, guide: 4161047}, true
	case 1: // Adventurer: BeginnerCreator -> Beginner (0) on Mushroom Town (10000)
		return creatorRecipe{job: 0, mapID: 10000, guide: 4161001}, true
	case 2: // Aran: LegendCreator -> Legend (2000) on Aran tutorial start (914000000)
		return creatorRecipe{job: 2000, mapID: 914000000, guide: 4161048}, true
	}
	return creatorRecipe{}, false
}

func (s *session) handleCreateChar(ctx context.Context, p *packet.Reader) error {
	if p.Available() < 2 {
		return nil
	}
	name := p.ReadLengthPrefixedString()
	jobKind := p.ReadInt()
	face := p.ReadInt()
	hair := p.ReadInt()
	hairColor := p.ReadInt()
	skinColor := p.ReadInt()
	top := p.ReadInt()
	bottom := p.ReadInt()
	shoes := p.ReadInt()
	weapon := p.ReadInt()
	gender := int32(p.ReadSignedByte())

	recipe, ok := recipeForJobKind(jobKind)
	if !ok {
		s.send(newCharEntry(nil, 9))
		return nil
	}

	world := s.world
	chars, err := s.srv.store.Characters(ctx, s.accountID, world)
	if err != nil {
		return err
	}
	slots, err := s.srv.store.CharacterSlots(ctx, s.accountID)
	if err != nil {
		return err
	}
	used := len(chars)
	if s.srv.cfg.CollectiveCharSlot { // the slots are the account's, not each world's
		used = s.accountCharacters(ctx)
	}
	if used >= int(slots) {
		s.send(newCharEntry(nil, 9))
		return nil
	}

	allowed, err := s.nameAllowed(ctx, name)
	if err != nil {
		return err
	}
	if !allowed {
		s.send(newCharEntry(nil, 0x1E))
		return nil
	}

	// CharacterFactory.java refuses with -2 what the game does not offer
	if ok := s.srv.cfg.ValidLooks; ok != nil && !ok(Looks{
		Job: recipe.job, Gender: int(gender), Face: face, Hair: hair + hairColor, Skin: skinColor,
		Top: top, Bottom: bottom, Shoes: shoes, Wear: weapon,
	}) {
		s.log.Warn("tried to packet edit in character creation", "account", s.accountName)
		s.send(newCharEntry(nil, 9))
		return nil
	}

	c := character.NewDefault(s.accountID)
	c.Name = name
	c.World = int8(world)
	c.Level = 1
	c.Job = character.Job(recipe.job)
	c.MapID = recipe.mapID
	c.SpawnPoint = 0
	c.Face, c.Hair, c.Skin = int32(face), int32(hair+hairColor), character.SkinColor(skinColor)
	c.Gender = gender

	// CharacterFactory.java: top -5, bottom -6, shoes -7, weapon -11, and one
	// guide item in ETC (inventorytype 4) at slot 1. inventoryitems rows for worn
	// items carry inventorytype -1 (EQUIPPED), as database.equips queries.
	var items []database.StartingItem
	if top > 0 {
		items = append(items, database.StartingItem{ItemID: top, InventoryType: -1, Position: -5, Quantity: 1})
	}
	if bottom > 0 {
		items = append(items, database.StartingItem{ItemID: bottom, InventoryType: -1, Position: -6, Quantity: 1})
	}
	if shoes > 0 {
		items = append(items, database.StartingItem{ItemID: shoes, InventoryType: -1, Position: -7, Quantity: 1})
	}
	if weapon > 0 {
		items = append(items, database.StartingItem{ItemID: weapon, InventoryType: -1, Position: -11, Quantity: 1})
	}
	if make := s.srv.cfg.NewEquip; make != nil {
		for i := range items {
			it := make(items[i].ItemID)
			items[i].Equip, items[i].Flag = it.Equip, it.Flag
		}
	}
	items = append(items, database.StartingItem{ItemID: recipe.guide, InventoryType: 4, Position: 1, Quantity: 1})

	id, err := s.srv.store.CreateCharacter(ctx, c, items)
	if err != nil {
		s.log.Error("create character failed", "name", name, "err", err)
		s.send(newCharEntry(nil, 9))
		return nil
	}

	// Read the row back through the same path CHARLIST uses so the entry bytes are
	// identical to a character list entry.
	chars, err = s.srv.store.Characters(ctx, s.accountID, world)
	if err != nil || len(chars) == 0 {
		s.send(newCharEntry(nil, 9))
		return nil
	}
	// Java's Server keeps the account's character ids in memory and adds a newly
	// created one immediately (CharacterFactory.insertNewChar), so CHAR_SELECT for
	// it works without another CHARLIST_REQUEST.
	if s.characterWorlds == nil {
		s.characterWorlds = map[int32]int8{}
	}
	s.characterWorlds[id] = int8(world)
	defer func() { // after the entry, as in CharacterFactory.java
		if tell := s.srv.cfg.CharacterCreated; tell != nil {
			tell(world, s.accountName, name)
		}
	}()

	for i := range chars {
		if chars[i].ID == id {
			s.send(newCharEntry(&chars[i], 0))
			return nil
		}
	}
	s.send(newCharEntry(&chars[len(chars)-1], 0))
	return nil
}
