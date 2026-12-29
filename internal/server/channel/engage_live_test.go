package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

const (
	engageToken = 4031358 // an engagement ring box
)

// courting has Evan, of level 50 with a ring box, and Spouse of level 50 and the other
// gender on one map.
func courting(t *testing.T) *duo {
	t.Helper()
	return newDuo(t, fakeData{}, newMobMap(1), func(p *Player) {
		p.Char.Level = 50
		p.Char.PartnerID, p.Char.MarriageItemID, p.RelationshipID, p.MarriageRing = 0, 0, 0, nil
		if p.Char.ID == 200 {
			p.Char.Gender = 0
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(character.NewItem(engageToken, 1, 1))
		} else {
			p.Char.Gender = 1
		}
	})
}

// read returns something of a player, as its own session sees it.
func read[T any](t *testing.T, ts *testServer, id int32, f func(*Player) T) (v T) {
	t.Helper()
	ts.change(t, id, func(p *Player) { v = f(p) })
	return v
}

func TestProposalRefused(t *testing.T) {
	t.Parallel()
	d := courting(t)
	propose := func(name string) []string {
		d.evan.send(ringActionRequest(0, name, int32(engageToken)))
		got, _ := d.evan.receiveAll(quietPeriod)
		return hexes(got)
	}
	// Each case spoils one precondition, and puts it right afterwards.
	for _, tt := range []struct {
		name, target, want string
		who                int32
		spoil, mend        func(*Player)
	}{
		{"nobody", "Nobody", "Unable to find Nobody on this channel.", 200, nil, nil},
		{"oneself", "Evan", "You can't engage yourself.", 200, nil, nil},
		{"holding a token", "Spouse", "You're already engaging someone!", 200,
			func(p *Player) { p.Char.MarriageItemID = engageToken }, func(p *Player) { p.Char.MarriageItemID = 0 }},
		{"married", "Spouse", "You're already engaged!", 200,
			func(p *Player) { p.RelationshipID = 3 }, func(p *Player) { p.RelationshipID = 0 }},
		{"wearing a ring", "Spouse", "You can't propose while holding a marriage ring!", 200,
			func(p *Player) { p.MarriageRing = &Ring{Worn: true} }, func(p *Player) { p.MarriageRing = nil }},
		{"too young", "Spouse", "You can only propose being level 50 or higher.", 200,
			func(p *Player) { p.Char.Level = 49 }, func(p *Player) { p.Char.Level = 50 }},
		{"the other too young", "Spouse", "You can only propose to someone level 50 or higher.", 210,
			func(p *Player) { p.Char.Level = 49 }, func(p *Player) { p.Char.Level = 50 }},
		{"taken", "Spouse", "The player is already engaged!", 210,
			func(p *Player) { p.Char.PartnerID = 3 }, func(p *Player) { p.Char.PartnerID = 0 }},
		{"same gender", "Spouse", "You may only propose to a male!", 210,
			func(p *Player) { p.Char.Gender = 0 }, func(p *Player) { p.Char.Gender = 1 }},
	} {
		if tt.spoil != nil {
			d.change(t, tt.who, tt.spoil)
		}
		if got := propose(tt.target); len(got) != 2 || got[0] != pinkText(tt.want) || got[1] != enabled {
			t.Errorf("%s: %v", tt.name, got)
		}
		if tt.mend != nil {
			d.change(t, tt.who, tt.mend)
		}
	}
	if got := read(t, d.testServer, 200, func(p *Player) int32 { return p.Char.MarriageItemID }); got != 0 {
		t.Error("a refused proposal stays", got)
	}
	d.spouse.expectSilence()
}
