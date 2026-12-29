package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

func TestGainTameness(t *testing.T) {
	assets, err := OpenAssets(assetsDir(t), discard)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(DefaultConfig(), newFakeStore(), testMaps, assets, &Handoff{}, discard)
	s := &session{srv: srv, out: make(chan []byte, 100), log: discard, inbox: make(chan func(*Player), 10)}
	c := character.New()
	c.ID, c.Level, c.HP, c.MaxHP = 5, 120, 50, 50
	p := NewPlayer(c)
	p.Map, p.session, s.player = fakeMap{id: 1}, s, p
	p.member = newMember(p)
	srv.publish(p)
	t.Cleanup(s.endNPCTalk)

	// Add a pet
	pet := &Pet{
		ID: 1, ItemID: 5000000, Name: "TestPet",
		Level: 1, Tameness: 0, Fullness: 50,
	}
	p.PetData[1] = pet
	p.Pets[0] = pet

	nt := s.npcTalk()

	// Test gaining tameness
	nt.GainTameness(100)
	if pet.Tameness != 100 {
		t.Errorf("tameness = %d, want 100", pet.Tameness)
	}
	if pet.Fullness != 50 {
		t.Errorf("fullness should not change when incFullness is 0, got %d", pet.Fullness)
	}
	for len(s.out) > 0 {
		<-s.out
	}
}

func TestRemoveEquipFromSlot(t *testing.T) {
	assets, err := OpenAssets(assetsDir(t), discard)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(DefaultConfig(), newFakeStore(), testMaps, assets, &Handoff{}, discard)
	s := &session{srv: srv, out: make(chan []byte, 100), log: discard, inbox: make(chan func(*Player), 10)}
	c := character.New()
	c.ID, c.Level, c.HP, c.MaxHP = 5, 120, 50, 50
	p := NewPlayer(c)
	p.Map, p.session, s.player = fakeMap{id: 1}, s, p
	p.member = newMember(p)
	srv.publish(p)
	t.Cleanup(s.endNPCTalk)

	// Add an equipped item at a specific slot
	inv := p.Char.Inventory(character.InventoryEquipped)
	weapon := character.NewItem(1302000, -11, 1) // sword at slot -11 (weapon)
	inv.AddItemFromDB(weapon)

	nt := s.npcTalk()

	// Remove the weapon by its slot
	nt.RemoveEquipFromSlot(-11)
	// Check that the weapon was removed
	if inv.FindByID(1302000) != nil {
		t.Error("weapon was not removed")
	}
	if !p.unsaved {
		t.Error("player not marked unsaved")
	}
	for len(s.out) > 0 {
		<-s.out
	}
}
