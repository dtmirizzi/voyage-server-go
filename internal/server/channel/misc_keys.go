package channel

import (
	"context"
	"encoding/binary"
	"fmt"
	"maps"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The kinds of key bindings that the server looks at.
const (
	keyNothing = 0
	keySkill   = 1
	keyAutoPot = 7
)

// handleKeymap changes what keys do, or picks the potions that pets use.
// Port of net/server/channel/handlers/KeymapChangeHandler.java and of changeKeybinding in
// client/Character.java.
func (s *session) handleKeymap(p *packet.Reader) {
	if p.Available() < 8 {
		return
	}
	me, mode := s.player, p.ReadInt()
	bind := func(key int32, b KeyBinding) {
		me.unsaved = true
		if b.Type == keyNothing {
			delete(me.Keys, key)
		} else {
			me.Keys[key] = b
		}
	}
	switch mode {
	case 0:
		for n := p.ReadInt(); n > 0; n-- {
			key, b := p.ReadInt(), KeyBinding{Type: int32(p.ReadSignedByte()), Action: p.ReadInt()}
			if b.Type == keySkill && s.srv.data.SkillExists(b.Action) && !mayBind(me.Char, b.Action) {
				continue
			}
			bind(key, b)
		}
	case 1, 2:
		item, key := p.ReadInt(), int32(autoHPKey)
		if mode == 2 {
			key = autoMPKey
		}
		if item != 0 && me.Char.Inventory(character.InventoryUse).FindByID(item) == nil {
			s.hangUp("a potion it does not have", "item", item)
			return
		}
		bind(key, KeyBinding{Type: keyAutoPot, Action: item})
	}
}

// mayBind reports whether a character may put a skill on a key.
func mayBind(c *character.Character, skill int32) bool {
	if slices.Contains(arrowSkills, skill) || slices.Contains(hiddenAranSkills, skill) || isPartyQuestSkill(skill) {
		return false
	}
	return c.IsGM() || !isGMSkill(skill) && inJobTree(skill, c.Job)
}

const (
	skillFullSwing = 21110002
	skillOverSwing = 21120002
)

// arrowSkills are done with the arrow keys, as hiddenAranSkills are. Port of
// constants/game/GameConstants.java isAranSkills.
var arrowSkills = []int32{skillFullSwing, skillOverSwing, 21120006, 21110004, 21100005, 21100004, 21000002, 21100001}

// Port of constants/game/GameConstants.java isPqSkill.
func isPartyQuestSkill(id int32) bool {
	base := id % 10000000
	return id >= 20000014 && id <= 20000018 || id == 10000013 || id == 20001013 || base >= 1009 && base <= 1011 || base == 1020
}

// isPartyQuestSkillMap is the port of constants/game/GameConstants.java isPqSkillMap: the
// dojo and Nett's Pyramid.
func isPartyQuestSkillMap(id int32) bool {
	return id >= 925020000 && id <= 925033804 || id >= 926010100 && id <= 926023500
}

// Port of constants/game/GameConstants.java isGMSkills.
func isGMSkill(id int32) bool {
	return id >= 9001000 && id <= 9101008 || id >= 8001000 && id <= 8001001
}

// inJobTree reports whether a job can have a skill: one of its own, or of a job before it.
// Port of constants/game/GameConstants.java isInJobTree.
func inJobTree(skill int32, job character.Job) bool {
	of, have := skill/10000, int32(job)
	if of == have {
		return true
	}
	for branch := int32(10); branch <= 1000; branch *= 10 {
		switch {
		case of/branch == have/branch:
			return of <= have
		case of/branch%10 != 0:
			return false
		}
	}
	return false
}

// maxMacroName is the longest name of a macro.
const maxMacroName = 12

// Port of net/server/channel/handlers/SkillMacroHandler.java.
func (s *session) handleMacros(p *packet.Reader) {
	me := s.player
	n := int(p.ReadSignedByte())
	if n > character.MaxSkillMacros {
		return
	}
	for i := range n {
		m := &character.SkillMacro{Name: p.ReadLengthPrefixedString(), Position: int32(i)}
		if len(m.Name) > maxMacroName {
			s.autobanAlert(abPacketEdit, fmt.Sprintf("Invalid name length %s (%d) for skill macro.", m.Name, len(m.Name)))
			s.hangUp("too long a name for a macro")
			return
		}
		m.Shout = int32(p.ReadSignedByte())
		m.Skill1, m.Skill2, m.Skill3 = p.ReadInt(), p.ReadInt(), p.ReadInt()
		me.Char.Macros[i] = m
		me.unsaved = true
	}
}

// Port of net/server/channel/handlers/QuickslotKeyMappedModifiedHandler.java.
func (s *session) handleQuickslots(p *packet.Reader) {
	me := s.player
	if p.Available() != 4*len(me.Quickslots) {
		return
	}
	for i := range me.Quickslots {
		me.Quickslots[i] = byte(p.ReadInt())
	}
	me.unsaved = true
}

// handleTeleportMaps takes the map the player is on into the list of a teleport rock, or a
// map out of it. Port of net/server/channel/handlers/TrockAddMapHandler.java, and of the
// methods for it in client/Character.java.
func (s *session) handleTeleportMaps(p *packet.Reader) {
	me, add, vip := s.player, p.ReadSignedByte(), p.ReadSignedByte() == 1
	list := me.TeleportMaps[:]
	if vip {
		list = me.VIPTeleportMaps[:]
	}
	result := 2
	switch add {
	case 0:
		if i := slices.Index(list, p.ReadInt()); i >= 0 {
			copy(list[i:], list[i+1:])
			list[len(list)-1] = noMap
			me.unsaved = true
		}
	case 1:
		if m := mapData(me.Map); m != nil && m.HasFieldLimit(gamemap.FieldLimitCannotVIPRock) {
			s.tell(chat.NoticePinkText, "You may not save this map.")
			return
		}
		result = 3
		if i := slices.Index(list, noMap); i >= 0 {
			list[i] = me.Map.ID()
			me.unsaved = true
		}
	default:
		return
	}
	w := packet.NewOpcodeWriter(opcodes.Send_MAP_TRANSFER_RESULT)
	w.WriteByteInt(result)
	w.WriteBool(vip)
	for _, id := range list {
		w.WriteInt(id)
	}
	s.send(w)
}

// Port of net/server/channel/handlers/MonsterBookCoverHandler.java.
func (s *session) handleBookCover(p *packet.Reader) {
	if id := p.ReadInt(); id == 0 || id/10000 == 238 {
		s.player.Char.MonsterBookCover = id
		s.send(ints(opcodes.Send_MONSTER_BOOK_SET_COVER, id))
	}
}

// settings is a copy of what the handlers of the long tail change and the character's row
// does not hold. It is saved with the progress.
type settings struct {
	account    int32
	keys       map[int32]KeyBinding
	macros     [character.MaxSkillMacros]*character.SkillMacro
	rocks      [5]int32
	vipRocks   [10]int32
	quickslots [8]byte
	exclusions []PetExclusion
}

// copySettings is called by the owner. Macros and lists of items are replaced and never
// changed, so they are not copied.
func copySettings(p *Player) settings {
	return settings{
		account: p.Char.AccountID, keys: maps.Clone(p.Keys), macros: p.Char.Macros,
		rocks: p.TeleportMaps, vipRocks: p.VIPTeleportMaps, quickslots: p.Quickslots, exclusions: slices.Clone(p.Exclusions),
	}
}

// save is the port of those parts of client/Character.java saveCharToDB.
func (c *settings) save(ctx context.Context, tx execer, id int32) error {
	do := func(what, query string, args ...any) error {
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		return nil
	}
	for _, table := range []string{"keymap", "skillmacros", "trocklocations"} {
		if err := do(table, "DELETE FROM "+table+" WHERE characterid = ?", id); err != nil {
			return err
		}
	}
	for key, b := range c.keys {
		if err := do("keymap", "INSERT INTO keymap (characterid, `key`, `type`, `action`) VALUES (?, ?, ?, ?)", id, key, b.Type, b.Action); err != nil {
			return err
		}
	}
	for i, m := range c.macros {
		if m == nil {
			continue
		}
		query, args := character.InsertSkillMacroSQL(id, i, m)
		if err := do("skillmacros", query, args...); err != nil {
			return err
		}
	}
	for vip, list := range [][]int32{c.rocks[:], c.vipRocks[:]} {
		for _, m := range list {
			if m == noMap {
				continue
			}
			if err := do("trocklocations", "INSERT INTO trocklocations (characterid, mapid, vip) VALUES (?, ?, ?)", id, m, vip); err != nil {
				return err
			}
		}
	}
	if c.quickslots != defaultQuickslots {
		keys := int64(binary.BigEndian.Uint64(c.quickslots[:]))
		if err := do("quickslots", "INSERT INTO quickslotkeymapped (accountid, keymap) VALUES (?, ?) ON DUPLICATE KEY UPDATE keymap = ?",
			c.account, keys, keys); err != nil {
			return err
		}
	}
	for _, e := range c.exclusions {
		if err := do("petignores", "DELETE FROM petignores WHERE petid = ?", e.PetID); err != nil {
			return err
		}
		for _, item := range e.Items {
			if err := do("petignores", "INSERT INTO petignores (petid, itemid) VALUES (?, ?)", e.PetID, item); err != nil {
				return err
			}
		}
	}
	return nil
}
