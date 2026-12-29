package channel

import (
	"slices"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Every coconut that falls counts for the team of whoever knocked it down.
func TestCoconutsFall(t *testing.T) {
	t.Parallel()
	d := newDuo(t, fakeData{}, newMobMap(1), nil)
	key := read(t, d.testServer, 200, (*Player).field)
	d.startCoconut(key)
	hub := misc2Of(d.Server)
	knock := func(team int) {
		t.Helper()
		d.change(t, 200, func(p *Player) { p.misc2.team = team })
		hub.mu.Lock()
		start := hub.coconuts[key].maple + hub.coconuts[key].story
		hub.mu.Unlock()
		for range 2000 {
			hub.mu.Lock()
			e := hub.coconuts[key]
			e.nuts[0].hittable, e.nuts[0].hits, e.nuts[0].after = true, 3, testNow.Add(-1e9)
			done := e.maple+e.story > start
			hub.mu.Unlock()
			if done {
				return
			}
			sends(d.evan, req(opcodes.Recv_COCONUT, int16(0)))
		}
		t.Fatal("nothing falls")
	}
	knock(0)
	knock(1)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if e := hub.coconuts[key]; e.maple != 1 || e.story != 1 {
		t.Errorf("score %d to %d", e.maple, e.story)
	}
}

// A point of SP raises a skill, up to what there is to spend.
func TestSpendBeginnerSP(t *testing.T) {
	t.Parallel()
	const beginners = 1000
	d := newDuo(t, fakeData{}, newMobMap(1), func(p *Player) {
		p.Char.Job, p.Char.Level = 0, 3
		p.Char.Skills = character.Skills{}
	})
	spend := func(id int32) []string { return sends(d.evan, req(opcodes.Recv_DISTRIBUTE_SP, int32(0), id)) }
	level := func() int32 {
		return inspectPlayer(t, d.testServer, 200, func(p *Player) int32 {
			s, _ := p.Char.Skills.Get(beginners)
			return int32(s.Level)
		})
	}
	// a beginner of level 3 has 2 points of its own
	for range 3 {
		spend(beginners)
	}
	if n := level(); n != 2 {
		t.Errorf("level %d", n)
	}
	for _, id := range hiddenAranSkills[:1] {
		if got := spend(id); !slices.Equal(got, []string{enabled}) {
			t.Errorf("a hidden skill: %v", got)
		}
	}
}

// Catching a monster needs it to be weak enough, and a net can't be thrown again at once.
func TestCatchingItems(t *testing.T) {
	t.Parallel()
	ghost, junior := snail(10, -1), snail(10, -1)
	ghost.ID, junior.ID = 9500197, int(mobPJunior)
	g := newDropGame(t, nil, func(p *Player) {
		use := p.Char.Inventory(character.InventoryUse)
		use.AddItemFromDB(character.NewItem(2270001, 1, 5))
		use.AddItemFromDB(character.NewItem(itemFishNet, 2, 5))
	}, mobMaps{1: dropMap(1, ghost, junior)})
	evan, _ := g.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	try := func(slot int, item, oid int32) []string {
		w := useItem(opcodes.Recv_USE_CATCH_ITEM, slot, item)
		w.WriteInt(oid)
		return sends(evan, w)
	}
	fail := wire(packet.NewOpcodeWriter(opcodes.Send_BRIDLE_MOB_CATCH_FAIL))
	if got := try(1, 2270001, firstMob); len(got) != 2 || !strings.HasPrefix(got[0], fail) {
		t.Errorf("a strong ghost: %v", got)
	}
	g.wait(1e10)
	if got := try(1, 2270001, firstMob+1); !slices.Equal(got, []string{enabled}) {
		t.Errorf("the wrong monster: %v", got)
	}
	wrong := try(2, itemFishNet, firstMob+1)
	if len(wrong) < 2 {
		t.Errorf("a junior netted: %v", wrong)
	}
	g.fieldOf(t, 1, func(f *field) {
		if f.mob(firstMob) == nil || f.mob(firstMob+1) != nil {
			t.Error("the wrong one is gone")
		}
	})
}
