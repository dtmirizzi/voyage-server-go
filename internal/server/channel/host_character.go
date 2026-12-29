package channel

import (
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Compile-time assertions that npcTalk implements the host interfaces.
var (
	_ script.JobChanger    = (*npcTalk)(nil)
	_ script.Skiller       = (*npcTalk)(nil)
	_ script.PetOwner      = (*npcTalk)(nil)
	_ script.Rider         = (*npcTalk)(nil)
	_ script.Patient       = (*npcTalk)(nil)
	_ script.BuffHost      = (*npcTalk)(nil)
	_ script.SlotRemover   = (*npcTalk)(nil)
	_ script.InventoryHost = (*npcTalk)(nil)
)

// ---- JobChanger ----

// ChangeJob changes the player's job. Port of client/Character.java changeJob.
func (t *npcTalk) ChangeJob(id int32) {
	t.changing()
	newJob, ok := character.JobByID(id)
	if !ok {
		return
	}
	c := t.p.Char
	c.Job = newJob

	// SP gain. Port of the spGain logic in Character.java changeJob.
	spGain := int32(1)
	if newJob.HasSPTable() {
		spGain += 2
	} else {
		if newJob%10 == 2 {
			spGain += 2
		}
	}
	if spGain > 0 {
		c.RemainingSP[newJob.SkillBook()] += spGain
	}

	// AP gain. Port of the AP awards in Character.java changeJob.
	if newJob%100 >= 1 {
		if newJob.IsCygnus() {
			c.RemainingAP += 7
		} else if newJob%10 >= 1 {
			c.RemainingAP += 5
		}
	} else {
		if newJob%1000 >= 1 {
			c.RemainingAP += 4
		}
	}

	// HP/MP gain. Port of the addhp/addmp logic in Character.java changeJob.
	addhp, addmp := int32(0), int32(0)
	job_ := newJob % 1000
	if job_ == 100 { // 1st warrior
		addhp += t.s.srv.random(250-200) + 200
	} else if job_ == 200 { // 1st mage
		addmp += t.s.srv.random(150-100) + 100
	} else if job_%100 == 0 { // 1st others
		addhp += t.s.srv.random(150-100) + 100
		addmp += t.s.srv.random(50-25) + 25
	} else if job_ > 0 && job_ < 200 { // 2nd~4th warrior
		addhp += t.s.srv.random(350-300) + 300
	} else if job_ < 300 { // 2nd~4th mage
		addmp += t.s.srv.random(500-450) + 450
	} else if job_ > 0 { // 2nd~4th others
		addhp += t.s.srv.random(350-300) + 300
		addmp += t.s.srv.random(200-150) + 150
	}

	// Apply HP/MP changes
	s := t.s
	me := s.player
	c.MaxHP += addhp
	c.MaxMP += addmp
	c.HP = min(c.HP+addhp, c.MaxHP)
	c.MP = min(c.MP+addmp, c.MaxMP)
	s.changePools(0, 0) // clamps and sends stats

	// Inventory slot gains for non-GMs
	if !c.IsGM() {
		for i := character.InventoryType(1); i < 5; i++ {
			c.GainSlots(i, 4)
		}
	}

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

	// Silent party update - update the party member record and broadcast
	s.updatePartyMemberAndBroadcast()
}

// ResetStats resets the player's stats as if they just advanced to their current job.
// Port of client/Character.java resetStats.
func (t *npcTalk) ResetStats() {
	t.changing()
	c := t.p.Char
	tap := c.RemainingAP + c.Str + c.Dex + c.Int + c.Luk
	tsp := int32(1)
	tstr, tdex, tint, tluk := int32(4), int32(4), int32(4), int32(4)

	jobID := c.Job
	switch jobID {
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
	s := t.s
	s.send(statChanged(t.p, true,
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
	return script.Skill{
		Level:       skill.Level,
		MasterLevel: skill.MasterLevel,
		Expiration:  skill.Expiration,
	}, true
}

// ChangeSkill teaches or forgets a skill.
// Port of client/Character.java changeSkillLevel.
func (t *npcTalk) ChangeSkill(id int32, skill script.Skill) {
	c := t.p.Char
	old, hadOld := c.Skills.Get(id)
	c.Skills.Change(id, character.Skill{
		Level:       skill.Level,
		MasterLevel: skill.MasterLevel,
		Expiration:  skill.Expiration,
	})
	t.p.unsaved = true

	// Tell the client about the change
	if skill.Level > -1 && !character.IsHiddenSkill(id) {
		newSkill, _ := c.Skills.Get(id)
		t.s.send(updateSkill(id, newSkill))
	} else if skill.Level == -1 {
		// Forget skill - send update with level 0 and master level 0
		t.s.send(updateSkill(id, character.Skill{}))
	}

	// Update remaining SP if the skill was just learned
	if !hadOld && skill.Level > -1 && old.Level == 0 {
		book := c.Job.SkillBook()
		if c.RemainingSP[book] > 0 {
			c.RemainingSP[book]--
			t.s.send(statChanged(t.p, true, statValue{character.StatAvailableSP, c.RemainingSP[book]}))
		}
	}
}

// ---- PetOwner ----

// Pets returns the summoned pets.
func (t *npcTalk) Pets() [3]*script.Pet {
	var pets [3]*script.Pet
	for i, pet := range t.p.Pets {
		if pet != nil {
			pets[i] = &script.Pet{
				ItemID:   pet.ItemID,
				Tameness: pet.Tameness,
				Fullness: pet.Fullness,
				Level:    pet.Level,
				Position: int16(pet.ID),
				Name:     pet.Name,
			}
		}
	}
	return pets
}

// DriedPets returns the pets in the inventory whose life is over.
// Port of client/Character.java getDriedPets.
func (t *npcTalk) DriedPets() []script.Pet {
	var dried []script.Pet
	for _, pet := range t.p.PetData {
		if !pet.Summoned {
			dried = append(dried, script.Pet{
				ItemID:   pet.ItemID,
				Tameness: pet.Tameness,
				Fullness: pet.Fullness,
				Level:    pet.Level,
				Position: int16(pet.ID),
				Name:     pet.Name,
			})
		}
	}
	return dried
}

// EvolvePet gives the player a new pet that is like the old one but for its kind.
// Port of client/Character.java evolvePet.
func (t *npcTalk) EvolvePet(old script.Pet, id int32, life time.Duration) bool {
	// Find the old pet in the player's pet data
	var oldPet *Pet
	for _, pet := range t.p.PetData {
		if pet.ItemID == old.ItemID {
			oldPet = pet
			break
		}
	}
	if oldPet == nil {
		return false
	}

	// Remove old pet item from inventory
	inv := t.p.Char.Inventory(character.InventoryCash)
	for _, it := range inv.Items() {
		if it.PetID == oldPet.ID {
			t.s.take(inv, it, it.Quantity, false)
			break
		}
	}

	// Give new pet item
	book := t.s.srv.book()
	if book == nil {
		return false
	}
	newItem := book.newEquip(id)
	if newItem == nil {
		return false
	}

	// Try to add the new item
	return t.addNew(newItem)
}

// ---- Rider ----

// MountLevel returns the level of the player's mount, and whether they have one.
// Port of client/Character.java getMountLevel.
func (t *npcTalk) MountLevel() (level int32, ok bool) {
	c := t.p.Char
	// A player has a mount if they have the mount item equipped or if their mount level is > 1
	if c.Mount.Level > 1 {
		return c.Mount.Level, true
	}
	// Check if they have a mount item (tamed mount)
	for _, it := range c.Inventory(character.InventoryEquipped).Items() {
		if it.ItemID >= 1902000 && it.ItemID <= 1902007 || it.ItemID == 1912000 || it.ItemID == 1912005 {
			return c.Mount.Level, true
		}
	}
	return 0, false
}

// ---- Patient ----

// UpdateHP changes the player's HP. The client is told.
// Port of client/AbstractCharacterObject.java updateHp.
func (t *npcTalk) UpdateHP(hp int32) {
	c := t.p.Char
	c.HP = hp
	t.p.clampPools()
	t.p.publishPosition()
	t.s.send(statChanged(t.p, true, statValue{character.StatHP, c.HP}))
}

// ---- BuffHost ----

// BuffSource returns the source of a buff stat: the skill id or negative item id.
// Port of client/Character.java getBuffSource.
func (t *npcTalk) BuffSource(stat int64) int32 {
	for _, b := range t.p.buffs {
		for _, s := range b.stats {
			if int64(s.stat.value) == stat {
				return b.source
			}
		}
	}
	return -1
}

// ---- SlotRemover ----

// RemoveFromSlot takes items out of a slot.
// Port of InventoryManipulator.java removeFromSlot.
func (t *npcTalk) RemoveFromSlot(it character.InventoryType, slot, quantity int16, fromDrop bool) {
	inv := t.p.Char.Inventory(it)
	if inv == nil {
		return
	}
	item := inv.Item(slot)
	if item == nil {
		return
	}
	t.s.take(inv, item, quantity, false)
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

// updatePartyMemberAndBroadcast updates the party member record and broadcasts a silent update.
// Port of client/Character.java setMPC and silentPartyUpdate after a job change.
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
	// Update the member entry in the party
	member := party.memberByID(me.Char.ID)
	if member != nil {
		member.job = int32(me.Char.Job)
		member.level = me.Char.Level
	}
	snap := party.clone()
	ids := party.memberIDs()
	hub.mu.Unlock()

	for _, m := range srv.onlineMembersByIDs(me.world, ids) {
		m.send(updatePartyPacket(m.channel, snap, partyOpSilentUpdate, partyMember{}))
	}
}

// ---- Additional script methods ----

// GainAndEquip gives an equip item and equips it in the given slot.
// Port of scripting/AbstractPlayerInteraction.java gainAndEquip.
func (t *npcTalk) GainAndEquip(itemID int32, slot int16) {
	t.changing()
	book := t.s.srv.book()
	if book == nil {
		return
	}
	c := t.p.Char

	// Remove existing equip in the slot
	worn := c.Inventory(character.InventoryEquipped)
	if old := worn.Item(slot); old != nil {
		worn.RemoveSlot(slot)
		t.p.wearRing(old, false)
		t.changed(inventoryRemove, old)
	}

	// Create and equip the new item
	newItem := book.newEquip(itemID)
	newItem.Position = slot
	worn.AddItemFromDB(newItem)
	t.p.wearRing(newItem, true)
	t.p.unsaved = true
	t.changed(inventoryAdd, newItem)
	t.s.equipChanged()
}

// RemoveHPQItems removes Henesys PQ items from the player and party.
// Port of AbstractPlayerInteraction.java removeHPQItems.
func (t *npcTalk) RemoveHPQItems() {
	items := []int32{
		4001107, 4001108, 4001109, 4001110, 4001111, 4001112, // Primrose seeds
		4001106, // Moon Bunny's Rice Cake
	}
	for _, item := range items {
		t.removePartyItems(item)
	}
}

// removePartyItems removes an item from the player and their party members.
// Port of AbstractPlayerInteraction.java removePartyItems.
func (t *npcTalk) removePartyItems(itemID int32) {
	hub := t.s.srv.social()
	hub.mu.Lock()
	pid := hub.partyByChar[t.p.Char.ID]
	party := hub.parties[pid]
	world := t.p.world
	hub.mu.Unlock()

	if party == nil {
		inv := t.p.Char.Inventory(character.ItemInventoryType(itemID))
		if inv != nil {
			for _, it := range inv.ListByID(itemID) {
				t.s.take(inv, it, it.Quantity, false)
			}
		}
		return
	}

	ids := party.memberIDs()
	for _, m := range t.s.srv.onlineMembersByIDs(world, ids) {
		m.session.post(func(pl *Player) {
			if pl != nil {
				inv := pl.Char.Inventory(character.ItemInventoryType(itemID))
				if inv != nil {
					for _, it := range inv.ListByID(itemID) {
						pl.session.take(inv, it, it.Quantity, false)
					}
				}
			}
		})
	}
}

// GetAvailableMasteryBooks returns the mastery books the player can use.
// Port of ItemInformationProvider.java usableMasteryBooks.
func (t *npcTalk) GetAvailableMasteryBooks() []int32 {
	// Requires full mastery book data from game files. Return empty for now.
	return nil
}

// GetAvailableSkillBooks returns skill books the player can use.
// Port of ItemInformationProvider.java usableSkillBooks.
func (t *npcTalk) GetAvailableSkillBooks() []int32 {
	// Requires full skill book data. Return empty for now.
	return nil
}

// GetSkillBookInfo returns a description of how a skill book is obtained.
// Port of SkillbookInformationProvider.java getSkillbookAvailability.
func (t *npcTalk) GetSkillBookInfo(itemID int32) string {
	book := t.s.srv.book()
	if book == nil {
		return ""
	}
	use := book.use(itemID)
	if len(use.skills) == 0 {
		return ""
	}
	return "    Obtainable through #rquestline#k."
}

// MaxMastery sets all the player's skills to their max level.
// Port of NPCConversationManager.java maxMastery.
func (t *npcTalk) MaxMastery() {
	t.changing()
	c := t.p.Char
	for _, id := range c.Skills.IDs() {
		skill, _ := c.Skills.Get(id)
		if skill.MasterLevel > 0 && skill.Level < int8(skill.MasterLevel) {
			c.Skills.Change(id, character.Skill{
				Level:       int8(skill.MasterLevel),
				MasterLevel: skill.MasterLevel,
				Expiration:  skill.Expiration,
			})
			if !character.IsHiddenSkill(id) {
				updated, _ := c.Skills.Get(id)
				t.s.send(updateSkill(id, updated))
			}
		}
	}
	t.p.unsaved = true
}

// GetNamesWhoDropsItem returns the names of monsters that drop an item.
// Port of ItemInformationProvider.java getWhoDrops.
func (t *npcTalk) GetNamesWhoDropsItem(itemID int32) []string {
	// Requires monster drop data. Return nil for now.
	return nil
}

// CanHoldAllAfterRemoving checks whether items would fit after removing others.
// Port of AbstractPlayerInteraction.java canHoldAllAfterRemoving.
func (t *npcTalk) CanHoldAllAfterRemoving(add, remove []script.ItemStack) bool {
	t.changing()
	return t.canHoldAfterRemoving(add, remove)
}
