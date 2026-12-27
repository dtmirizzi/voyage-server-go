package script

import (
	"slices"
	"strings"
	"testing"
)

func TestGameConstants(t *testing.T) {
	g := newGame(t, Loader{})
	const gc = `Java.type('constants.game.GameConstants')`
	g.job = 1111
	g.checks(gc+`.getJobBranch(cm.getJob()) === 3 && `+gc+`.getJobMaxLevel(cm.getPlayer().getJob()) === 120`,
		gc+`.getHallOfFameMapid(cm.getJob()) === 130000100 && cm.getPlayer().isCygnus()`)
	g.job = 0
	g.checks(gc+`.getJobBranch(cm.getJob()) === 0 && `+gc+`.getHallOfFameMapid(cm.getJob()) === 130000110`,
		gc+`.getJobName(112) === "Hero" && `+gc+`.getJobName(1111) === "Dawnwarrior" && `+gc+`.getJobName(7) === ""`,
		`[1, 2, 3, 4, 11, 12, 13, 21, 111, 100].map(function (n) { return `+gc+`.ordinal(n); }).join() === "1st,2nd,3rd,4th,11th,12th,13th,21st,111th,100th"`,
		gc+`.isAriantColiseumArena(980010101) && !`+gc+`.isAriantColiseumArena(980010100) && `+gc+`.isAriantColiseumLobby(980010100)`,
		gc+`.isAran(2000) && !`+gc+`.isAran(2001) && `+gc+`.isAran(2112)`,
		gc+`.isDojoBossArea(925020100) && !`+gc+`.isDojoBossArea(925020600)`,
	)
	for job, want := range map[int32]int32{112: 102000004, 200: 101000004, 322: 100000204, 400: 103000008, 500: 120000105, 2100: 140010110} {
		if got := hallOfFameMap(*jobHandle(job).host.(jobRef).Job); got != want {
			t.Errorf("%d: %d, want %d", job, got, want)
		}
	}
	for job, want := range map[int32]int32{0: 10, 100: 30, 110: 70, 111: 120, 112: 200, 1112: 120} {
		if got := jobMaxLevel(*jobHandle(job).host.(jobRef).Job); got != want {
			t.Errorf("%d: %d, want %d", job, got, want)
		}
	}
}

// What is not there fails the script, as it did without Java.
func TestJavaTypeFails(t *testing.T) {
	for src, want := range map[string]string{
		`Java.type('client.Family')`:                                   "Java.type('client.Family') is not ported yet",
		`Java.type('constants.game.GameConstants').getMonsterHP(1)`:    "not ported yet",
		`Java.type('constants.game.GameConstants').getJobBranch(null)`: "nil pointer",
		`Java.type('constants.game.GameConstants').getJobBranch(100)`:  "no overload",
	} {
		g := newGame(t, inline(t, map[string]string{"npc/1.js": "function start() { " + src + "; }"}))
		if g.m.StartNPC(g.c, 1, -1, ""); !strings.Contains(g.log.String(), want) {
			t.Errorf("%s: %s", src, g.log.String())
		}
	}
}

// Finding F-8: the script of Shinsoo, on a player with no more than the live server's has.
func TestShinsoo(t *testing.T) {
	const training = "Don't stop training. Every ounce of your energy is required to protect the world of Maple...."
	for _, job := range []int32{0, 1000, 1110, 112} {
		g := newGame(t, fixtures())
		g.c.Player = struct{ Player }{g}
		g.job = job
		if !g.m.StartNPC(g.c, 1101001, -1, "") {
			t.Fatal(g.log.String())
		}
		if g.events[0] != say(1101001, training) {
			t.Errorf("job %d: %q", job, g.events)
		}
	}
	r := richGame(t)
	r.m.loader = fixtures()
	r.job = 1111
	r.m.StartNPC(r.c, 1101001, -1, "")
	if len(r.events) < 3 || r.events[0] != "use 2022458" || !strings.Contains(r.events[2], str("Let me cast you my blessings")[4:]) {
		t.Errorf("%q %s", r.events, r.log.String())
	}
}

func TestQuestGapsOfJavaClasses(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{
		"quest/1.js": `const G = Java.type("constants.game.GameConstants"); function start() { G.getJobBranch(qm.getPlayer().getJob()); }`,
		"quest/2.js": `const G = Java.type('constants.game.GameConstants'); function start() { G.getMonsterHP(1); }`,
	}))
	if got := g.m.QuestGaps(g.c, 1); got != nil {
		t.Errorf("%q", got)
	}
	if got := g.m.QuestGaps(g.c, 2); !slices.Equal(got, []string{"getMonsterHP"}) {
		t.Errorf("%q", got)
	}
}
