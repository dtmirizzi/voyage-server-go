package channel

import "github.com/dtmirizzi/voyage-go/internal/character"

// GainTameness makes every summoned pet tamer.
// Port of scripting/npc/NPCConversationManager.java gainTameness.
func (t *npcTalk) GainTameness(tameness int32) {
	for i, pet := range t.p.Pets {
		if pet != nil {
			t.s.feedPet(i, tameness, 0, false)
		}
	}
}

// RemoveEquipFromSlot removes what is worn in a slot.
// Port of scripting/AbstractPlayerInteraction.java removeEquipFromSlot.
func (t *npcTalk) RemoveEquipFromSlot(slot int16) {
	inv := t.p.Char.Inventory(character.InventoryEquipped)
	for _, it := range inv.Items() {
		if it.Position != slot {
			continue
		}
		if err := inv.RemoveItem(it.Position, it.Quantity, false); err != nil {
			t.s.srv.log.Warn("remove equip", "slot", slot, "err", err)
			return
		}
		t.p.unsaved = true
		t.changed(inventoryRemove, it)
		t.s.equipChanged()
		return
	}
}

// petOwnerSpeed is Pet.PetAttribute.OWNER_SPEED.
const petOwnerSpeed = 0x01

// givePetOwnerSpeed gives the pet that leads its owner's speed.
// Port of server/quest/actions/PetSpeedAction.java and client/inventory/Pet.java
// addPetAttribute.
func (s *session) givePetOwnerSpeed() {
	pet := s.player.Pets[0]
	if pet == nil {
		return
	}
	pet.Attribute |= petOwnerSpeed
	s.savePet(pet)
	if it := s.petItem(pet); it != nil {
		s.refresh(it)
	}
}
