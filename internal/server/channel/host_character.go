package channel

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Compile-time assertions that npcTalk implements the host interfaces.
var (
	_ script.JobChanger     = (*npcTalk)(nil)
	_ script.Skiller        = (*npcTalk)(nil)
	_ script.PetOwner       = (*npcTalk)(nil)
	_ script.Rider          = (*npcTalk)(nil)
	_ script.Patient        = (*npcTalk)(nil)
	_ script.BuffHost       = (*npcTalk)(nil)
	_ script.SlotRemover    = (*npcTalk)(nil)
	_ script.InventoryHost  = (*npcTalk)(nil)
	_ script.EquipGiver     = (*npcTalk)(nil)
	_ script.MasteryStudent = (*npcTalk)(nil)
)

// ---- JobChanger ----

// jobChangeShow is how long the others wait for the new job's effect.
const jobChangeShow = 777 * time.Millisecond

// foreignJobChange is the effect of SHOW_FOREIGN_EFFECT for a job change.
const foreignJobChange = 8

// ChangeJob changes the player's job. Port of client/Character.java changeJob.
// Not ported with it: CustomJobs.grantSkills, as there are no custom jobs or skills.
func (t *npcTalk) ChangeJob(id int32) {
	t.changing()
	t.changeJob(id)
}

// changeJob is ChangeJob for what is not a script.
func (t *npcTalk) changeJob(id int32) {
	newJob, ok := character.JobByID(id)
	if !ok {
		return
	}
	s, me := t.s, t.p
	srv, c := s.srv, me.Char
	hadDragon := c.Job.HasSPTable() && c.Job != evanBeginner
	c.Job = newJob

	spGain := int32(1)
	if newJob.HasSPTable() || newJob%10 == 2 {
		spGain += 2
	}
	c.RemainingSP[newJob.SkillBook()] += spGain

	if newJob%100 >= 1 {
		if newJob.IsCygnus() {
			c.RemainingAP += 7
		} else if newJob%10 >= 1 {
			c.RemainingAP += 5
		}
	}

	if !c.IsGM() {
		for i := character.InventoryType(1); i < 5; i++ {
			if c.GainSlots(i, 4) {
				s.send(inventoryGrow(i, c.Inventory(i).SlotLimit()))
			}
		}
	}

	rand := func(low, high int32) int32 { return low + srv.random(high-low+1) } // Randomizer.rand
	addhp, addmp := int32(0), int32(0)
	switch job := newJob % 1000; {
	case job == 100: // 1st warrior
		addhp = rand(200, 250)
	case job == 200: // 1st mage
		addmp = rand(100, 150)
	case job%100 == 0: // 1st others
		addhp, addmp = rand(100, 150), rand(25, 50)
	case job > 0 && job < 200: // 2nd to 4th warrior
		addhp = rand(300, 350)
	case job < 300: // 2nd to 4th mage
		addmp = rand(450, 500)
	case job > 0: // 2nd to 4th others
		addhp, addmp = rand(300, 350), rand(150, 200)
	}
	// addMaxMPMaxHP: the pools are kept as shorts, of at least 50 and 5. HP and MP stay.
	c.MaxHP = max(min(c.MaxHP+addhp, 32767), 50)
	c.MaxMP = max(min(c.MaxMP+addmp, 32767), 5)
	me.clampPools()
	me.unsaved = true
	s.send(statChanged(me, true,
		statValue{character.StatHP, c.HP},
		statValue{character.StatMP, c.MP},
		statValue{character.StatMaxHP, c.ClientMaxHP()},
		statValue{character.StatMaxMP, c.ClientMaxMP()},
		statValue{character.StatAvailableAP, c.RemainingAP},
		statValue{character.StatAvailableSP, c.RemainingSP[newJob.SkillBook()]},
		statValue{character.StatJob, id},
	))
	s.updatePartyMemberAndBroadcast()
	if hadDragon {
		srv.broadcastToMap(me, removeDragon(c.ID))
	}
	s.announceJob()
	t.setMasteries(id)
	s.guildUpdate()
	s.broadcastChangeJob()
	if newJob.HasSPTable() && newJob != evanBeginner {
		s.cancelStat(buffMonsterRiding)
		s.send(spawnDragon(me))
	}
}

// Port of tools/PacketCreator.java updateInventorySlotLimit.
func inventoryGrow(t character.InventoryType, limit int8) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_INVENTORY_GROW)
	w.WriteByteInt(int(t))
	w.WriteByteInt(int(limit))
	return w
}

// Port of tools/PacketCreator.java removeDragon.
func removeDragon(characterID int32) *packet.Writer {
	return ints(opcodes.Send_REMOVE_DRAGON, characterID)
}

// Port of tools/PacketCreator.java jobMessage: 0 is for the guild, 1 for the family.
func jobMessage(kind int, job int32, name string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_NOTIFY_JOB_CHANGE)
	w.WriteByteInt(kind)
	w.WriteInt(job)
	w.WriteMapleString("> " + name)
	return w
}

// announceJob tells the guild and the family of a new job.
func (s *session) announceJob() {
	srv, me := s.srv, s.player
	hub := srv.social()
	var guild, family []int32
	hub.mu.Lock()
	if g := hub.guilds[hub.guildByChar[me.Char.ID]]; g != nil {
		guild = g.memberIDs()
	}
	if mine := hub.familyByChar[me.Char.ID]; mine != nil {
		for id, e := range hub.familyByChar {
			if e.familyID == mine.familyID {
				family = append(family, id)
			}
		}
	}
	hub.mu.Unlock()
	job := int32(me.Char.Job)
	srv.familySeen(me.Char)
	srv.broadcastToIDs(me.world, guild, me.Char.ID, jobMessage(0, job, me.Char.Name))
	srv.broadcastToIDs(me.world, family, me.Char.ID, jobMessage(1, job, me.Char.Name))
	s.announceNewJob(family)
}

// guildUpdate tells the guild and its alliance of the player's level and job.
// Port of client/Character.java guildUpdate and Guild.java memberLevelJobUpdate.
func (s *session) guildUpdate() {
	srv, me := s.srv, s.player
	id, level, job := me.Char.ID, me.Char.Level, int32(me.Char.Job)
	hub := srv.social()
	hub.mu.Lock()
	g := hub.guilds[hub.guildByChar[id]]
	if g == nil {
		hub.mu.Unlock()
		return
	}
	for _, m := range g.members {
		if m.id == id {
			m.level, m.job = level, job
		}
	}
	guildID, allianceID, members := g.id, g.allianceID, g.memberIDs()
	var allied []int32
	if a := hub.alliances[allianceID]; a != nil {
		_, _, allied = hub.allianceSnapshotLocked(a)
	}
	hub.mu.Unlock()

	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x3C)
	w.WriteInt(guildID)
	w.WriteInt(id)
	w.WriteInt(level)
	w.WriteInt(job)
	srv.broadcastToIDs(me.world, members, 0, w)
	if allianceID > 0 {
		a := packet.NewOpcodeWriter(opcodes.Send_ALLIANCE_OPERATION)
		a.WriteByteInt(0x18)
		a.WriteInt(allianceID)
		a.WriteInt(guildID)
		a.WriteInt(id)
		a.WriteInt(level)
		a.WriteInt(job)
		srv.broadcastToIDs(me.world, allied, id, a)
	}
}

// broadcastChangeJob has everyone on the map load the player anew.
// Port of client/Character.java broadcastChangeJob, sendDestroyData and sendSpawnData.
func (s *session) broadcastChangeJob() {
	srv, me := s.srv, s.player
	srv.publish(me)
	func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		now := me.member.now.Load()
		srv.onMap(me, func(o *member, v *view) {
			o.send(removePlayer(me.Char.ID))
			if !me.chat.hidden || o.gmLevel.Load() > 1 {
				o.send(spawnPlayer(v, me.member, now, me.member.look(now), false))
				if now.hitNumbers != 0 {
					o.send(hitNumbersPacket(me.Char.ID, now.hitNumbers))
				}
			}
		})
		if me.chat.hidden {
			srv.showDarkSight(me)
		}
	}()
	srv.after(jobChangeShow, func() {
		s.later(func(p *Player) {
			w := ints(opcodes.Send_SHOW_FOREIGN_EFFECT, p.Char.ID)
			w.WriteByteInt(foreignJobChange)
			srv.mu.Lock()
			defer srv.mu.Unlock()
			srv.othersOnMap(p, func(o *member, _ *view) { o.send(w) })
		})
	})
}

// masteries are the fourth job skills whose master level a job change opens.
// Port of client/Character.java setMasteries.
var masteries = map[int32][]int32{
	112:  {1120004, 1121001, 1121008},
	122:  {1220005, 1221001, 1221009},
	132:  {1321007, 1320005, 1321001},
	212:  {2121001, 2121002, 2121006},
	222:  {2221001, 2221002, 2221006},
	232:  {2321001, 2321002, 2321005},
	312:  {3120005, 3121007, 3121002},
	322:  {3220004, 3221006, 3221002},
	412:  {4121006, 4120002, 4120005},
	422:  {4220002, 4220005, 4221007},
	512:  {5121007, 5121002, 5121009, 5121001},
	522:  {5220001, 5220011, 5220002, 5221004},
	2112: {21120002, 21120001, 21121003},
	2217: {22171000, 22171002},
	2218: {22181000, 22181001},
}

func (t *npcTalk) setMasteries(job int32) {
	for _, id := range masteries[job] {
		if have, _ := t.p.Char.Skills.Get(id); have.Level > 0 {
			continue
		}
		t.ChangeSkill(id, script.Skill{Level: 0, MasterLevel: 10, Expiration: -1})
	}
}

// ResetStats resets the player's stats as if they just advanced to their current job.
// Port of client/Character.java resetStats.
func (t *npcTalk) ResetStats() {
	t.changing()
	c := t.p.Char
	tap := c.RemainingAP + c.Str + c.Dex + c.Int + c.Luk
	tsp := int32(1)
	tstr, tdex, tint, tluk := int32(4), int32(4), int32(4), int32(4)

	switch c.Job {
	case 100, 1100, 2100:
		tstr = 35
		tsp += (c.Level - 10) * 3
	case 200, 1200:
		tint = 20
		tsp += (c.Level - 8) * 3
	case 300, 1300, 400, 1400:
		tdex = 25
		tsp += (c.Level - 10) * 3
	case 500, 1500:
		tdex = 20
		tsp += (c.Level - 10) * 3
	}

	tap -= tstr + tdex + tint + tluk
	if tap < 0 {
		return
	}

	c.Str, c.Dex, c.Int, c.Luk = tstr, tdex, tint, tluk
	c.RemainingAP = tap
	c.RemainingSP[c.Job.SkillBook()] = tsp

	t.p.unsaved = true
	t.s.send(statChanged(t.p, true,
		statValue{character.StatStr, c.Str},
		statValue{character.StatDex, c.Dex},
		statValue{character.StatInt, c.Int},
		statValue{character.StatLuk, c.Luk},
		statValue{character.StatAvailableAP, c.RemainingAP},
		statValue{character.StatAvailableSP, c.RemainingSP[c.Job.SkillBook()]},
	))
}

// ---- Skiller ----

// Skill returns a skill the player has learned.
// Port of client/Character.java getSkillLevel and getMasterLevel.
func (t *npcTalk) Skill(id int32) (script.Skill, bool) {
	skill, ok := t.p.Char.Skills.Get(id)
	if !ok {
		return script.Skill{}, false
	}
	return script.Skill{Level: skill.Level, MasterLevel: skill.MasterLevel, Expiration: skill.Expiration}, true
}

// skillForgetter deletes a skill that a character no longer has. Saving a character only
// replaces the skills it has, so what it forgets has to be deleted when it does.
type skillForgetter interface {
	ForgetSkill(ctx context.Context, characterID, skillID int32) error
}

// ForgetSkill is the DELETE of client/Character.java changeSkillLevel.
func (d *DB) ForgetSkill(ctx context.Context, characterID, skillID int32) error {
	_, err := d.sql.ExecContext(ctx, character.DeleteSkillSQL, skillID, characterID)
	return err
}

// ChangeSkill teaches or forgets a skill, at no cost in SP.
// Port of client/Character.java changeSkillLevel.
func (t *npcTalk) ChangeSkill(id int32, skill script.Skill) {
	t.changing()
	t.s.changeSkill(id, character.Skill{Level: skill.Level, MasterLevel: skill.MasterLevel, Expiration: skill.Expiration})
}

// changeSkill is ChangeSkill on the session's own goroutine, with no conversation.
func (s *session) changeSkill(id int32, next character.Skill) {
	c := s.player.Char
	c.Skills.Change(id, next)
	s.player.unsaved = true
	if next.Level > -1 {
		if !character.IsHiddenSkill(id) {
			s.send(updateSkill(id, next))
		}
		return
	}
	s.send(updateSkill(id, character.Skill{Level: -1, MasterLevel: next.MasterLevel, Expiration: -1}))
	if store, ok := s.srv.store.(skillForgetter); ok {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		if err := store.ForgetSkill(ctx, c.ID, id); err != nil {
			s.log.Error("could not delete a skill", "skill", id, "err", err)
		}
	}
}

// ---- PetOwner ----

// scriptPet is what scripts see of a pet whose item is in that slot.
func scriptPet(pet *Pet, slot int16) *script.Pet {
	return &script.Pet{ItemID: pet.ItemID, Tameness: pet.Tameness, Fullness: pet.Fullness,
		Level: pet.Level, Position: slot, Name: pet.Name}
}

// Pets returns the summoned pets. Port of client/Character.java getPet.
func (t *npcTalk) Pets() [3]*script.Pet {
	var pets [3]*script.Pet
	for i, pet := range t.p.Pets {
		if pet == nil {
			continue
		}
		if it := t.s.petItem(pet); it != nil {
			pets[i] = scriptPet(pet, it.Position)
		}
	}
	return pets
}

// DriedPets returns the pets in the inventory whose life is over.
// Port of scripting/AbstractPlayerInteraction.java getDriedPets. As there, a pet item
// without an expiry (-1) counts too.
func (t *npcTalk) DriedPets() []script.Pet {
	now := t.s.srv.now().UnixMilli()
	var dried []script.Pet
	for _, it := range t.p.Char.Inventory(character.InventoryCash).Items() {
		if it.PetID < 0 || it.Expiration >= now || !t.s.srv.book().canRevive(it.ItemID) {
			continue
		}
		if pet := t.p.PetData[it.PetID]; pet != nil {
			dried = append(dried, *scriptPet(pet, it.Position))
		}
	}
	return dried
}

// petCreator makes the row of a new pet.
type petCreator interface {
	// CreatePet returns the id of a new pet of that name. Port of client/inventory/Pet.java
	// createPet.
	CreatePet(ctx context.Context, name string) (int32, error)
}

// CreatePet is client/inventory/Pet.java createPet.
func (d *DB) CreatePet(ctx context.Context, name string) (id int32, err error) {
	err = inTx(ctx, d.sql, func(tx *sql.Tx) error {
		ids, err := freeCashIDs(ctx, tx, 1)
		if err != nil {
			return err
		}
		id = ids[0]
		_, err = tx.ExecContext(ctx,
			"INSERT INTO pets (petid, name, level, closeness, fullness, summoned, flag) VALUES (?, ?, 1, 0, 100, 0, 0)",
			id, name)
		return err
	})
	return id, err
}

// newPet makes a pet of an item, which is not the player's yet.
// Port of client/inventory/Pet.java createPet.
func (t *npcTalk) newPet(itemID int32) (*Pet, bool) {
	creator, ok := t.s.srv.store.(petCreator)
	if !ok {
		t.s.log.Error("cannot make pets", "item", itemID)
		return nil, false
	}
	name, _ := t.s.srv.book().ItemName(itemID)
	name = firstPetName(name)
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	id, err := creator.CreatePet(ctx, name)
	if err != nil {
		t.s.log.Error("could not create a pet", "item", itemID, "err", err)
		return nil, false
	}
	return &Pet{ID: id, ItemID: itemID, Name: name, Level: 1, Fullness: 100}, true
}

// keepPet remembers the data of a pet whose item the player gets.
func (p *Player) keepPet(pet *Pet) {
	if p.PetData == nil {
		p.PetData = make(map[int32]*Pet)
	}
	p.PetData[pet.ID] = pet
}

// EvolvePet gives the player a new pet that is like the old one but for its kind, and takes
// the old one, room for the new one or not. Port of scripting/AbstractPlayerInteraction.java
// evolvePet and gainItem.
func (t *npcTalk) EvolvePet(old script.Pet, id int32, life time.Duration) bool {
	t.changing()
	book := t.s.srv.book()
	cash := t.p.Char.Inventory(character.InventoryCash)
	before := cash.Item(old.Position)
	if book == nil || before == nil || before.PetID < 0 {
		t.s.log.Error("cannot evolve a pet", "item", old.ItemID)
		return false
	}
	born, ok := t.newPet(id)
	if !ok {
		return false
	}
	petID, name := born.ID, born.Name
	if oldName, _ := book.ItemName(old.ItemID); old.Name != oldName {
		name = old.Name
	}
	pet := &Pet{ID: petID, ItemID: id, Name: name, Level: old.Level, Tameness: old.Tameness,
		Fullness: old.Fullness, Summoned: true}
	t.s.savePet(pet)
	it := character.NewItem(id, 0, 1)
	it.PetID, it.Expiration = petID, t.s.srv.now().Add(life).UnixMilli()
	t.p.keepPet(pet)
	added := t.addNew(it)
	t.s.take(cash, before, 1, false)
	t.p.unsaved = true
	return added
}

// ---- Rider ----

// MountLevel returns the level of the player's mount. A character always has one.
// Port of client/Character.java getMount and client/Mount.java getLevel.
func (t *npcTalk) MountLevel() (level int32, ok bool) { return t.p.Char.Mount.Level, true }

// ---- Patient ----

// UpdateHP changes the player's HP. The client is told.
// Port of client/AbstractCharacterObject.java updateHp.
func (t *npcTalk) UpdateHP(hp int32) {
	t.changing()
	c := t.p.Char
	c.HP = max(hp, 0)
	t.p.clampPools()
	t.p.publishPosition()
	t.p.unsaved = true
	t.s.send(statChanged(t.p, true, statValue{character.StatHP, c.HP}))
}

// ---- BuffHost ----

// BuffSource returns the skill or item whose effect gives a stat, or -1.
// Port of client/Character.java getBuffSource.
func (t *npcTalk) BuffSource(stat int64) int32 {
	b := t.p.best(buffStat{value: uint64(stat)})
	if b == nil {
		return -1
	}
	return max(b.source, -b.source) // an item's source is negative here, and not in Java
}

// ---- SlotRemover ----

// RemoveFromSlot takes items out of a slot.
// Port of client/inventory/manipulator/InventoryManipulator.java removeFromSlot.
func (t *npcTalk) RemoveFromSlot(kind character.InventoryType, slot, quantity int16, fromDrop bool) {
	t.changing()
	inv := t.p.Char.Inventory(kind)
	if inv == nil {
		return
	}
	item := inv.Item(slot)
	if item == nil {
		return
	}
	if kind == character.InventoryEquipped {
		t.p.wearRing(item, false)
		defer t.s.srv.publish(t.p)
	}
	t.s.take(inv, item, quantity, fromDrop)
}

// ---- InventoryHost ----

// Slots returns how many slots of a tab are used, and its limit.
// Port of client/inventory/Inventory.java getNumFreeSlot and getSlotLimit.
func (t *npcTalk) Slots(it character.InventoryType) (used, limit int32) {
	inv := t.p.Char.Inventory(it)
	if inv == nil {
		return 0, 0
	}
	return int32(inv.Len()), int32(inv.SlotLimit())
}

// ---- EquipGiver ----

// GainAndEquip puts a new equip into a worn slot, in place of what was there.
// Port of scripting/AbstractPlayerInteraction.java gainAndEquip.
func (t *npcTalk) GainAndEquip(itemID int32, slot int16) {
	t.changing()
	book := t.s.srv.book()
	if book == nil || character.ItemInventoryType(itemID) != character.InventoryEquip || !book.itemInfo(itemID).known {
		t.s.log.Error("cannot wear an item", "item", itemID)
		return
	}
	worn := t.p.Char.Inventory(character.InventoryEquipped)
	if old := worn.Item(slot); old != nil {
		t.RemoveFromSlot(character.InventoryEquipped, slot, old.Quantity, false)
	}
	it := book.newEquip(itemID)
	it.Position = slot
	worn.AddItemFromDB(it)
	t.p.wearRing(it, true)
	t.p.unsaved = true
	t.s.srv.publish(t.p)
	t.changed(inventoryAdd, it)
}

// ---- MasteryStudent ----

// AvailableMasteryBooks returns the mastery books the player can use.
// Port of server/ItemInformationProvider.java usableMasteryBooks.
func (t *npcTalk) AvailableMasteryBooks() []int32 { return t.usableBooks(2290000, 2290139) }

// usableBooks are the books of those ids that teach the player something.
// Port of server/ItemInformationProvider.java canUseSkillBook.
func (t *npcTalk) usableBooks(first, last int32) []int32 {
	book := t.s.srv.book()
	if book == nil {
		return nil
	}
	c := t.p.Char
	var usable []int32
	for id := first; id <= last; id++ {
		use := book.use(id)
		if len(use.skills) == 0 {
			continue
		}
		skillID := use.skillFor(c.Job)
		if skillID == 0 {
			continue
		}
		skill, _ := c.Skills.Get(skillID)
		if (use.reqSkillLevel == 0 || int32(skill.Level) >= use.reqSkillLevel) && skill.MasterLevel < use.masterLevel {
			usable = append(usable, id)
		}
	}
	return usable
}

// MaxMastery gives every skill that the game names its highest master level, without
// levels. Port of scripting/npc/NPCConversationManager.java maxMastery.
func (t *npcTalk) MaxMastery() {
	t.changing()
	book := t.s.srv.book()
	if book == nil {
		return
	}
	for _, name := range book.skillNames() {
		id, err := strconv.ParseInt(name, 10, 32)
		if err != nil {
			break
		}
		levels := t.s.srv.data.SkillLevels(int32(id))
		if !t.s.srv.data.SkillExists(int32(id)) {
			continue
		}
		t.ChangeSkill(int32(id), script.Skill{Level: 0, MasterLevel: levels, Expiration: -1})
	}
}

// updatePartyMemberAndBroadcast updates the party member record and broadcasts a silent update.
// Port of client/Character.java setMPC and silentPartyUpdate, after a change of job,
// level or map.
func (s *session) updatePartyMemberAndBroadcast() {
	srv, me := s.srv, s.player
	hub := srv.social()
	hub.mu.Lock()
	pid := hub.partyByChar[me.Char.ID]
	party := hub.parties[pid]
	if party == nil {
		hub.mu.Unlock()
		return
	}
	member := party.memberByID(me.Char.ID)
	if member != nil {
		member.job = int32(me.Char.Job)
		member.level = me.Char.Level
		member.mapID = me.Map.ID()
	}
	snap := party.clone()
	ids := slices.Clone(party.memberIDs())
	hub.mu.Unlock()

	for _, m := range srv.onlineMembersByIDs(me.world, ids) {
		m.send(updatePartyPacket(m.channel, snap, partyOpSilentUpdate, partyMember{}))
	}
}
