package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

func TestSetHair(t *testing.T) {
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

	nt := s.npcTalk()

	const newHair = 30000 // a default hair style
	nt.SetHair(newHair)
	if p.Char.Hair != newHair {
		t.Errorf("hair = %d, want %d", p.Char.Hair, newHair)
	}
	if !p.unsaved {
		t.Error("player not marked unsaved")
	}
	// Should have sent at least a statChanged packet
	if len(s.out) == 0 {
		t.Error("no packets sent")
	}
	// Drain the packets
	for len(s.out) > 0 {
		<-s.out
	}
}

func TestSetFace(t *testing.T) {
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

	nt := s.npcTalk()

	const newFace = 20000 // a default face
	nt.SetFace(newFace)
	if p.Char.Face != newFace {
		t.Errorf("face = %d, want %d", p.Char.Face, newFace)
	}
	if !p.unsaved {
		t.Error("player not marked unsaved")
	}
	for len(s.out) > 0 {
		<-s.out
	}
}

func TestSetSkin(t *testing.T) {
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

	nt := s.npcTalk()

	nt.SetSkin(2) // dark skin
	if p.Char.Skin != character.SkinDark {
		t.Errorf("skin = %v, want %v", p.Char.Skin, character.SkinDark)
	}
	if !p.unsaved {
		t.Error("player not marked unsaved")
	}
	for len(s.out) > 0 {
		<-s.out
	}
}

func TestSheetMethods(t *testing.T) {
	assets, err := OpenAssets(assetsDir(t), discard)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(DefaultConfig(), newFakeStore(), testMaps, assets, &Handoff{}, discard)
	s := &session{srv: srv, out: make(chan []byte, 100), log: discard, inbox: make(chan func(*Player), 10)}
	c := character.New()
	c.ID, c.Level, c.HP, c.MaxHP = 5, 50, 500, 500
	c.Str, c.Dex, c.Int, c.Luk = 50, 25, 20, 10
	c.Hair, c.Face = 30000, 20000
	c.GMLevel = 0
	c.RemainingSP = [character.SkillBooks]int32{0: 10}
	p := NewPlayer(c)
	p.Map, p.session, s.player = fakeMap{id: 1}, s, p
	p.member = newMember(p)
	srv.publish(p)
	t.Cleanup(s.endNPCTalk)

	nt := s.npcTalk()

	if nt.Hair() != 30000 {
		t.Errorf("Hair() = %d, want 30000", nt.Hair())
	}
	if nt.Face() != 20000 {
		t.Errorf("Face() = %d, want 20000", nt.Face())
	}
	if nt.HP() != 500 {
		t.Errorf("HP() = %d, want 500", nt.HP())
	}
	if nt.Str() != 50 {
		t.Errorf("Str() = %d, want 50", nt.Str())
	}
	if nt.Dex() != 25 {
		t.Errorf("Dex() = %d, want 25", nt.Dex())
	}
	if nt.Int() != 20 {
		t.Errorf("Int() = %d, want 20", nt.Int())
	}
	if nt.RemainingSP() != 10 {
		t.Errorf("RemainingSP() = %d, want 10", nt.RemainingSP())
	}
	if nt.GMLevel() != 0 {
		t.Errorf("GMLevel() = %d, want 0", nt.GMLevel())
	}
}
