package channel

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/movement"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	skillFollowTheLead = 8 // lets one have three pets out

	// Eggs, which hatch instead of coming out. Port of constants/id/ItemId.java.
	dragonEgg = 5000028
	roboEgg   = 5000047

	maxPetSpeech = 127
)

// handleSpawnPet lets a pet out, or puts it away.
//
// Port of net/server/channel/handlers/SpawnPetHandler.java and of
// client/processor/action/SpawnPetProcessor.java.
func (s *session) handleSpawnPet(p *packet.Reader) {
	p.Skip(4)
	me, slot := s.player, int16(p.ReadSignedByte())
	p.Skip(1)
	lead := p.ReadSignedByte() == 1
	it := me.Char.Inventory(character.InventoryCash).Item(slot)
	if it == nil || it.PetID < 0 || me.PetData[it.PetID] == nil {
		return
	}
	if e := s.srv.book().evolution(it.ItemID); e != nil && e.item == 0 { // an egg: called out, it hatches
		s.hatch(it, e)
		return
	}
	pet := me.PetData[it.PetID]
	if i := me.petIndex(pet.ID); i >= 0 {
		s.putPetAway(i, true)
		return
	}
	if skill, _ := me.Char.Skills.Get(skillFollowTheLead); skill.Level == 0 && me.Pets[0] != nil {
		s.putPetAway(0, false)
	}
	if lead && me.Pets[2] == nil {
		me.Pets = [3]*Pet{nil, me.Pets[0], me.Pets[1]}
	}
	pet.Position = packet.Point{X: me.Position.X, Y: me.Position.Y - 12}
	me.addPet(pet)
	i := me.petIndex(pet.ID)
	if i < 0 { // there are three already
		s.send(chat.EnableActions())
		return
	}
	pet.Summoned = true
	s.savePet(pet)
	me.unsaved = true
	s.srv.publish(me)
	s.toMap(showPet(me, i))
	s.send(petStats(me))
	s.send(chat.EnableActions())
	me.sendExclusions()
	s.startHunger(i)
}

// hatch turns an egg into one of the pets it holds, which does not come out yet.
// Port of the eggs of client/processor/action/SpawnPetProcessor.java.
func (s *session) hatch(egg *character.Item, e *petEvolution) {
	book := s.srv.book()
	for _, into := range e.into {
		if !s.has(into) {
			continue
		}
		name := "Dragon egg"
		switch egg.ItemID {
		case dragonEgg:
		case roboEgg:
			name = "Robo egg"
		default:
			name, _ = book.ItemName(egg.ItemID)
		}
		baby, _ := book.ItemName(into)
		s.tell(chat.NoticePinkText, "You can't hatch your "+name+" if you already have a "+baby+".")
		s.send(chat.EnableActions())
		return
	}
	id := s.srv.pickEvolution(egg.ItemID)
	if id == -1 {
		s.send(chat.EnableActions())
		return
	}
	t := s.npcTalk()
	born, ok := t.newPet(id)
	if !ok {
		return
	}
	s.savePet(born)
	it := character.NewItem(born.ItemID, 0, 1)
	it.PetID, it.Expiration = born.ID, egg.Expiration
	s.take(s.player.Char.Inventory(character.InventoryCash), egg, 1, false)
	s.player.keepPet(born)
	t.addNew(it)
	s.player.unsaved = true
	s.send(chat.EnableActions())
}

// putPetAway is the port of client/Character.java unequipPet. shift moves up the ones
// behind it.
func (s *session) putPetAway(i int, shift bool) {
	me := s.player
	w := ints(opcodes.Send_SPAWN_PET, me.Char.ID)
	w.WriteByteInt(i)
	w.WriteByteInt(0)
	w.WriteBool(false) // it is not hungry
	me.Pets[i].Summoned = false
	s.savePet(me.Pets[i])
	s.stopHunger(i)
	me.Pets[i] = nil
	if shift {
		copy(me.Pets[i:], me.Pets[i+1:])
		me.Pets[2] = nil
	}
	me.unsaved = true
	s.srv.publish(me)
	s.toMap(w)
	me.sendExclusions()
	s.send(petStats(me))
	s.send(chat.EnableActions())
}

// petStats is the port of tools/PacketCreator.java petStatUpdate.
func petStats(p *Player) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_STAT_CHANGED)
	w.WriteByteInt(0)
	w.WriteInt(int32(character.StatPet))
	for _, pet := range p.Pets {
		if pet == nil {
			w.WriteLong(0)
		} else {
			w.WriteLong(int64(pet.ID))
		}
	}
	w.WriteByteInt(0)
	return w
}

// readPath reads a path, and returns its bytes to pass on. They are nil for an empty one.
func readPath(p *packet.Reader) (cmds []movement.Command, path []byte, err error) {
	from := p.Position()
	if cmds, err = movement.Parse(p); err != nil {
		if errors.Is(err, movement.ErrEmpty) {
			err = nil
		}
		return cmds, nil, err
	}
	length := p.Position() - from
	p.Seek(from)
	return cmds, p.ReadBytes(length), nil
}

// Port of net/server/channel/handlers/MovePetHandler.java.
func (s *session) handleMovePet(p *packet.Reader) error {
	me, id := s.player, int32(p.ReadLong())
	start := p.ReadPos()
	cmds, path, err := readPath(p)
	i := me.petIndex(id)
	if err != nil || path == nil || i < 0 {
		return err
	}
	pet := me.Pets[i]
	at, moved := movement.ApplyPet(movement.Position{X: pet.Position.X, Y: pet.Position.Y}, cmds)
	if !moved {
		return nil
	}
	pet.Position = packet.Point{X: at.X, Y: at.Y}
	s.srv.publish(me)
	w := ints(opcodes.Send_MOVE_PET, me.Char.ID)
	w.WriteByteInt(i)
	w.WritePos(start)
	w.WriteBytes(path)
	s.showOthers(w)
	return nil
}

// Port of net/server/channel/handlers/PetChatHandler.java.
func (s *session) handlePetChat(p *packet.Reader) {
	me, i := s.player, s.player.petIndex(p.ReadInt())
	p.Skip(4)
	kind, act := p.ReadSignedByte(), p.ReadSignedByte()
	if i < 0 || act < 0 {
		return
	}
	text := p.ReadLengthPrefixedString()
	if len(text) > maxPetSpeech {
		s.autobanAlert(abPacketEdit, me.Char.Name+" tried to packet edit with pets.")
		s.hangUp("a pet that says too much")
		return
	}
	w := ints(opcodes.Send_PET_CHAT, me.Char.ID)
	w.WriteByteInt(i)
	w.WriteByteInt(int(kind))
	w.WriteByteInt(int(act))
	w.WriteMapleString(text)
	w.WriteBool(me.Char.Inventory(character.InventoryEquipped).Item(petQuoteSlots[i]) != nil)
	s.toMap(w)
	s.logChat("Pet", text)
}

// handlePetCommand has a pet obey, or not.
// Port of net/server/channel/handlers/PetCommandHandler.java, and of getPetCommand in
// client/inventory/PetDataFactory.java.
func (s *session) handlePetCommand(p *packet.Reader) {
	me, i := s.player, s.player.petIndex(p.ReadInt())
	game := s.npcTalk().game()
	if i < 0 || game == nil {
		return
	}
	p.Skip(5)
	command := p.ReadSignedByte()
	pet, chance, gain := me.Pets[i], int32(0), int32(0)
	if n := game.book.item(pet.ItemID); n != nil {
		get := func(name string) int32 {
			return int32(data.GetIntPathDefault("interact/"+strconv.Itoa(int(command))+"/"+name, n, 0))
		}
		chance, gain = get("prob"), get("inc")
	}
	obeys := s.random(100) < chance
	if obeys {
		s.feedPet(i, gain, 0, true)
	}
	w := ints(opcodes.Send_PET_COMMAND, me.Char.ID)
	w.WriteByteInt(i)
	w.WriteByteInt(0)
	w.WriteByteInt(int(command))
	w.WriteBool(obeys)
	w.WriteBool(false)
	s.toMap(w)
}

// handlePetExclusions sets what a pet does not pick up.
// Port of net/server/channel/handlers/PetExcludeItemsHandler.java.
func (s *session) handlePetExclusions(p *packet.Reader) {
	me, id := s.player, p.ReadInt()
	p.Skip(4)
	if me.petIndex(id) < 0 {
		return
	}
	e := PetExclusion{PetID: id}
	bad := false
	for n := p.ReadSignedByte(); n > 0; n-- {
		item := p.ReadInt()
		if bad = item < 0; bad {
			s.autobanAlert(abPacketEdit, fmt.Sprintf("negative item id value in PetExcludeItemsHandler (%d)", item))
			break
		}
		if !slices.Contains(e.Items, item) {
			e.Items = append(e.Items, item)
		}
	}
	if i := slices.IndexFunc(me.Exclusions, func(e PetExclusion) bool { return e.PetID == id }); i >= 0 {
		me.Exclusions[i] = e
	} else {
		me.Exclusions = append(me.Exclusions, e)
	}
	me.unsaved = true
	if !bad {
		me.sendExclusions()
	}
}
