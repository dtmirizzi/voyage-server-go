package channel

import (
	"slices"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// What an AP adds to the most HP and MP, by job, as calcHpChange and calcMpChange of
// AssignAPProcessor.java have it with USE_RANDOMIZE_HPMP_GAIN.
func TestAPIntoPools(t *testing.T) {
	t.Parallel()
	d := newDuo(t, fakeData{}, newMobMap(1), nil)
	spend := func(stat character.Stat) {
		sends(d.evan, req(opcodes.Recv_DISTRIBUTE_AP, int32(0), int32(stat)))
	}
	for _, tt := range []struct {
		job                   character.Job
		hpLow, hpHigh         int32
		mpLow, mpHigh, perInt int32
	}{
		{0, 8, 12, 4, 6, 10},
		{100, 18, 22, 2, 4, 10},
		{1100, 18, 22, 2, 4, 10},
		{2100, 26, 30, 2, 4, 10},
		{200, 5, 9, 12, 16, 20},
		{1200, 5, 9, 12, 16, 20},
		{300, 14, 18, 6, 8, 10},
		{400, 14, 18, 6, 8, 10},
		{500, 16, 20, 7, 9, 10},
		{1500, 16, 20, 7, 9, 10},
	} {
		d.change(t, 200, func(p *Player) {
			p.Char.Job, p.Char.RemainingAP, p.Char.Int = tt.job, 100, 100
			p.Char.MaxHP, p.Char.MaxMP = 1000, 1000
		})
		spend(character.StatMaxHP)
		spend(character.StatMaxMP)
		got := read(t, d.testServer, 200, func(p *Player) [3]int32 {
			return [3]int32{p.Char.MaxHP - 1000, p.Char.MaxMP - 1000, p.Char.RemainingAP}
		})
		extra := 100 / tt.perInt
		if got[0] < tt.hpLow || got[0] > tt.hpHigh || got[1] < tt.mpLow+extra || got[1] > tt.mpHigh+extra || got[2] != 98 {
			t.Errorf("job %d: %v", tt.job, got)
		}
	}
	d.change(t, 200, func(p *Player) { p.Char.RemainingAP = 0 })
	for _, stat := range []character.Stat{character.StatMaxHP, character.StatStr} {
		got := sends(d.evan, req(opcodes.Recv_DISTRIBUTE_AP, int32(0), int32(stat)))
		if !slices.Equal(got, []string{pinkText("Couldn't execute AP assign operation."), enabled}) {
			t.Errorf("without AP, %d: %v", stat, got)
		}
	}
}

func TestSkillPointsAndRest(t *testing.T) {
	t.Parallel()
	ground := newMobMap(1)
	ground.m.Recovery = 1
	d := newDuo(t, fakeData{}, ground, nil)
	d.change(t, 200, func(p *Player) {
		p.Char.Job, p.Char.Level = 2000, 10
		p.Char.Skills.Change(20001000, character.Skill{Level: 2, Expiration: -1})
	})
	// a beginner's three skills have six points of their own between them
	raise := func(id int32) int8 {
		sends(d.evan, req(opcodes.Recv_DISTRIBUTE_SP, int32(0), id))
		return read(t, d.testServer, 200, func(p *Player) int8 {
			skill, _ := p.Char.Skills.Get(id)
			return int8(skill.Level)
		})
	}
	before := read(t, d.testServer, 200, func(p *Player) int8 {
		skill, _ := p.Char.Skills.Get(hiddenAranSkills[0])
		return int8(skill.Level)
	})
	if got := raise(hiddenAranSkills[0]); got != before {
		t.Error("raised a hidden skill", got)
	}

	d.change(t, 200, func(p *Player) { p.Char.HP, p.Char.MaxHP, p.Char.MP, p.Char.MaxMP = 10, 500, 10, 500 })
	rest := func(hp, mp int16) [2]int32 {
		sends(d.evan, req(opcodes.Recv_HEAL_OVER_TIME, int64(0), hp, mp))
		return read(t, d.testServer, 200, func(p *Player) [2]int32 { return [2]int32{p.Char.HP, p.Char.MP} })
	}
	if got := rest(500, 5); got != [2]int32{10, 10} {
		t.Errorf("healing too much heals nothing: %v", got)
	}
	if got := rest(40, 5); got != [2]int32{50, 15} {
		t.Errorf("rested to %v", got)
	}
	// MP comes back once in 1.5 seconds
	if got := rest(0, 5); got != [2]int32{50, 15} {
		t.Errorf("rested again to %v", got)
	}

	// the exp of the machine: up to the next level and through one more at most
	need := character.ExpNeededForLevel(10)
	d.change(t, 200, func(p *Player) { p.Char.Exp, p.Char.GachaExp = 0, need+character.ExpNeededForLevel(11)+7 })
	sends(d.evan, request(opcodes.Recv_USE_GACHA_EXP))
	got := read(t, d.testServer, 200, func(p *Player) [2]int32 { return [2]int32{p.Char.Level, p.Char.GachaExp} })
	if got[0] != 12 || got[1] != 7 {
		t.Errorf("level and exp left %v", got)
	}
}

func TestCoconutHitsAndSnowballRolls(t *testing.T) {
	t.Parallel()
	d := newDuo(t, fakeData{}, newMobMap(1), nil)
	key := read(t, d.testServer, 200, (*Player).field)
	hit := func(id int16) []string { return sends(d.evan, req(opcodes.Recv_COCONUT, id)) }
	if got := hit(0); len(got) != 0 {
		t.Error("a coconut without the event", got)
	}
	d.startCoconut(key)
	said(d.evan)
	if got := hit(-1); len(got) != 0 {
		t.Error("no such coconut", got)
	}
	if got := hit(0); !slices.Equal(got, []string{wire(coconutHit(0, 1000, 1))}) {
		t.Errorf("first hit: %v", got)
	}
	if got := hit(0); len(got) != 0 {
		t.Errorf("hit again at once: %v", got)
	}

	// a snowball moves after three hits at its snowman
	d.startSnowball(key, 0)
	said(d.evan)
	d.change(t, 200, func(p *Player) { p.misc2.team = 0 })
	hub := misc2Of(d.Server)
	ball := func() snowball {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return hub.snowballs[key].balls[0]
	}
	knock := func(what int8) []string {
		d.change(t, 200, func(p *Player) { p.misc2.snowball = testNow.Add(-1e9) })
		return sends(d.evan, req(opcodes.Recv_SNOWBALL, what))
	}
	if got := knock(1); len(got) != 0 {
		t.Error("the other team's snowman", got)
	}
	for range 3 {
		knock(0)
	}
	if b := ball(); b.position != 1 || b.hits != 3 {
		t.Errorf("ball %+v", b)
	}
	w := packet.NewOpcodeWriter(opcodes.Send_HIT_SNOWBALL)
	if got := knock(2); len(got) == 0 || got[len(got)-1][:4] != wire(w) {
		t.Errorf("hit at the snowball: %v", got)
	}
}
