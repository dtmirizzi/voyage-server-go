package character

import (
	"math"
	"testing"
)

// The values are read off constants/game/ExpTable.java.
func TestExpTables(t *testing.T) {
	if n := len(expTable); n != 201 {
		t.Fatalf("%d levels, want 0 to 200", n)
	}
	for level, want := range map[int32]int32{
		0: 15, 1: 15, 2: 34, 10: 1242, 50: 567772, 120: 23772654, 199: 1608855764,
		200: 1697021059, 201: 2000000000, 255: 2000000000,
	} {
		if got := ExpNeededForLevel(level); got != want {
			t.Errorf("ExpNeededForLevel(%d) = %d, want %d", level, got, want)
		}
	}
	if len(equipExpTable) != 31 || EquipExpNeededForLevel(1) != 15 || EquipExpNeededForLevel(30) != 10000 {
		t.Error("equip table")
	}
	if len(petExpTable) != 31 || TamenessNeededForLevel(29) != 30000 || TamenessNeededForLevel(30) != math.MaxInt32 {
		t.Error("pet table")
	}
	if len(mountExpTable) != 29 || MountExpNeededForLevel(1) != 24 || MountExpNeededForLevel(28) != 4550 {
		t.Error("mount table")
	}
}

func TestGainExp(t *testing.T) {
	tests := []struct {
		name               string
		job                Job
		level, exp         int32
		gain               int64
		equip, party       int32
		wantLevel, wantExp int32
	}{
		{"no level", Beginner, 1, 0, 14, 0, 0, 1, 14},
		{"exact level", Beginner, 1, 0, 15, 0, 0, 2, 0},
		{"bonus shares count", Beginner, 1, 0, 10, 3, 4, 2, 2},
		{"several levels", Beginner, 1, 0, 15 + 34 + 57 + 1, 0, 0, 4, 1},
		{"loss stops at zero", Hero, 50, 100, -500, 0, 0, 50, 0},
		{"loss", Hero, 50, 100, -40, 0, 0, 50, 60},
		{"reaches the class limit", Hero, 199, 0, math.MaxInt32, 0, 0, 200, 0},
		{"cygnus limit", DawnWarrior4, 119, 0, math.MaxInt32, 0, 0, 120, 0},
		{"at the limit", Hero, 200, 0, 1000, 0, 0, 200, 0},
		// Past the int range the rest is added after leveling, with the party share again.
		// Level 198 and 199 need 1525246918 and 1608855764.
		{"overflow", Hero, 198, 1000000000, math.MaxInt32, 0, 0, 200, 0},
		{"overflow counts shares twice", Hero, 197, 1446028553, 701455094, 0, 10, 198, 701455094 + 1446028553 + 10 - 1446028554 + 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := New()
			c.Job, c.Level, c.Exp = tt.job, tt.level, tt.exp
			c.GainExp(tt.gain, tt.equip, tt.party, tt.job.MaxLevel(false), nil)
			if c.Level != tt.wantLevel || c.Exp != tt.wantExp {
				t.Errorf("level %d exp %d, want %d, %d", c.Level, c.Exp, tt.wantLevel, tt.wantExp)
			}
			if tt.wantLevel < 200 && tt.job != DawnWarrior4 && c.LastExpGainTime.IsZero() {
				t.Error("LastExpGainTime not set")
			}
		})
	}
}

func TestMaxLevel(t *testing.T) {
	if Fighter.MaxLevel(true) != 70 || Fighter.MaxLevel(false) != 200 || SuperGM.MaxLevel(true) != 200 || Noblesse.MaxLevel(false) != 120 {
		t.Error("MaxLevel")
	}
	c := New()
	c.Job, c.Level = Fighter, 69
	levels := 0
	c.GainExp(1e9, 0, 0, c.Job.MaxLevel(true), func() { levels++; c.LevelUp(true) })
	if c.Level != 70 || c.Exp != 0 || levels != 1 {
		t.Errorf("level %d exp %d after %d levels", c.Level, c.Exp, levels)
	}
}

func TestLevelUpGains(t *testing.T) {
	ap := func(j Job, level int32) int32 {
		return (&Character{Job: j, Level: level}).LevelUpAP()
	}
	for _, tt := range []struct {
		job         Job
		level, want int32
	}{{Hero, 15, 5}, {DawnWarrior1, 10, 5}, {DawnWarrior1, 11, 7}, {DawnWarrior1, 17, 7}, {DawnWarrior1, 18, 6}, {DawnWarrior1, 76, 6}, {DawnWarrior1, 77, 5}} {
		if got := ap(tt.job, tt.level); got != tt.want {
			t.Errorf("AP of %v at %d = %d, want %d", tt.job, tt.level, got, tt.want)
		}
	}

	for _, tt := range []struct {
		job             Job
		level, str, dex int32
		ok              bool
	}{{Beginner, 5, 5, 0, true}, {Noblesse, 6, 4, 1, true}, {Legend, 10, 4, 1, true}, {Beginner, 11, 0, 0, false}, {Evan, 1, 0, 0, false}} {
		str, dex, ok := (&Character{Job: tt.job, Level: tt.level}).StarterStats()
		if str != tt.str || dex != tt.dex || ok != tt.ok {
			t.Errorf("StarterStats of %v at %d = %d, %d, %v", tt.job, tt.level, str, dex, ok)
		}
	}

	for job, want := range map[Job][2]Range{
		Legend:          {{12, 16}, {10, 12}},
		DarkKnight:      {{24, 28}, {4, 6}},
		BlazeWizard3:    {{10, 14}, {22, 24}},
		NightWalker2:    {{20, 24}, {14, 16}},
		Marksman:        {{20, 24}, {14, 16}},
		SuperGM:         {{30000, 30000}, {30000, 30000}},
		ThunderBreaker1: {{22, 28}, {18, 23}},
		Aran3:           {{44, 48}, {4, 8}},
		Evan5:           {},
	} {
		if hp, mp := job.LevelUpHPMP(); hp != want[0] || mp != want[1] {
			t.Errorf("LevelUpHPMP of %v = %v, %v", job, hp, mp)
		}
	}
}
