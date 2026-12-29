package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// The blessing that Shinsoo casts on a Cygnus Knight, without the knight having the item.
func TestScriptUseItem(t *testing.T) {
	const blessing = 2022458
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

	s.npcTalk().UseItem(blessing)
	if len(p.buffs) != 1 || p.buffs[0].source != -blessing {
		t.Fatalf("buffs %v", p.buffs)
	}
	s.npcTalk().CancelItem(blessing)
	if len(p.buffs) != 0 {
		t.Errorf("buffs %v", p.buffs)
	}
}
