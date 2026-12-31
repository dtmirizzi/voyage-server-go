package script

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// lever records what a script does with it.
type lever struct{ events []string }

func (l *lever) add(format string, args ...any) {
	l.events = append(l.events, fmt.Sprintf(format, args...))
}

func (*lever) ID() int32                            { return 2001 }
func (*lever) ObjectID() int32                      { return 77 }
func (*lever) Name() string                         { return "lever" }
func (*lever) State() int32                         { return 3 }
func (*lever) Position() (x, y int32)               { return 10, 20 }
func (*lever) HitByAttack() bool                    { return true }
func (*lever) MapID() int32                         { return 1000000 }
func (*lever) AllInState(id, state int32) bool      { return id == 2001 && state == 3 }
func (*lever) HasMonster(id int32) bool             { return id == 100100 }
func (l *lever) Hit()                               { l.add("hit") }
func (l *lever) Drop(d ReactorDrop)                 { l.add("drop %+v", d) }
func (l *lever) DropFrom(d ReactorDropFrom)         { l.add("dropFrom %+v", d) }
func (l *lever) DropOwn()                           { l.add("dropOwn") }
func (l *lever) DropItemFor(item, minutes int32)    { l.add("dropItemFor %d %d", item, minutes) }
func (l *lever) Step(inside bool)                   { l.add("step %v", inside) }
func (l *lever) KillMonsters(id int32, d bool)      { l.add("kill %d %v", id, d) }
func (l *lever) SpawnNPC(id, x, y int32)            { l.add("npc %d %d,%d", id, x, y) }
func (l *lever) DestroyNPC(id int32)                { l.add("destroy npc %d", id) }
func (l *lever) SpawnFakeMonster(id, x, y int32)    { l.add("fake %d %d,%d", id, x, y) }
func (l *lever) CreateMapMonitor(m int32, p string) { l.add("monitor %d %s", m, p) }
func (l *lever) MoveEnvironment(s string, k int32)  { l.add("move %s %d", s, k) }
func (l *lever) ToggleEnvironment(s string)         { l.add("toggle %s", s) }
func (l *lever) SpawnMonsters(id, n, x, y int32, ground bool) {
	l.add("spawn %d %d %d,%d %v", id, n, x, y, ground)
}

func (l *lever) Later(wait time.Duration, do func()) {
	l.add("after %v", wait)
	do()
}

func TestReactorScript(t *testing.T) {
	for _, c := range []struct{ do, want string }{
		{"rm.dropItems()", "drop {Delayed:true X:10 Y:20 Meso:false MesoChance:0 MinMeso:0 MaxMeso:0 MinItems:0}"},
		{"rm.dropItems(true, 2, 8, 15, 1)", "drop {Delayed:true X:10 Y:20 Meso:true MesoChance:2 MinMeso:8 MaxMeso:15 MinItems:1}"},
		{"rm.sprayItems(true, 2, 8, 15)", "drop {Delayed:true X:10 Y:20 Meso:true MesoChance:2 MinMeso:8 MaxMeso:15 MinItems:0}"},
		{"rm.dropItems(1, 2, true, 3, 4, 5, 6)", "drop {Delayed:true X:1 Y:2 Meso:true MesoChance:3 MinMeso:4 MaxMeso:5 MinItems:6}"},
		{"rm.dropItems(false, 1, 2, true, 3, 4, 5, 6)", "drop {Delayed:false X:1 Y:2 Meso:true MesoChance:3 MinMeso:4 MaxMeso:5 MinItems:6}"},
		{"rm.spawnMonster(5, 3, rm.getReactor().getPosition())", "spawn 5 3 10,20 true"},
		{"rm.spawnNpc(9, rm.getPosition())", "npc 9 10,10"},
		{"rm.hitReactor()", "hit"},
		{"rm.spawnMonster(5)", "spawn 5 1 10,10 true"},
		{"rm.spawnMonster(5, 3)", "spawn 5 3 10,10 true"},
		{"rm.spawnMonster(5, -1, 2)", "spawn 5 1 -1,2 false"},
		{"rm.spawnMonster(5, 3, -1, 2)", "spawn 5 3 -1,2 true"},
		{"rm.killMonster(5)", "kill 5 false"},
		{"rm.killMonster(5, true)", "kill 5 true"},
		{"rm.getMap().killMonster(5)", "kill 5 false"},
		{"rm.spawnNpc(9)", "npc 9 10,10"},
		{`rm.getMap().moveEnvironment("trap" + rm.getReactor().getName()[4], 1)`, "move trapr 1"},
		{`rm.getMap().toggleEnvironment("a")`, "toggle a"},
		{`rm.summonBossDelayed(5, 3200, -5, 6, "Bgm", "Beware!")`, "after 3.2s; spawn 5 1 -5,6 false"},
		{`if (rm.getMap().getMonsterById(100100) == null || rm.getMap().getMonsterById(3) != null) rm.hitReactor()`, ""},
		{`if (rm.isAllReactorState(2001, 3) && rm.getReactor().getState() == 3 && rm.getMap().getId() == 1000000) rm.hitReactor()`, "hit"},
		{`if (rm.getPosition().y == 10 && rm.getReactor().getPosition().getY() == 20) rm.hitReactor()`, "hit"},
	} {
		g := newGame(t, inline(t, map[string]string{"reactor/2001.js": "function act() { " + c.do + "; }"}))
		g.c.Player = struct{ Player }{g} // which has no map of its own to show
		l := &lever{}
		g.m.RunReactor(g.c, l, ReactorAct)
		if got := strings.Join(l.events, "; "); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.do, got, c.want)
		}
		if g.log.Len() > 0 {
			t.Errorf("%s: %s", c.do, &g.log)
		}
	}
}

func TestReactorEvents(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{
		"reactor/2001.js": `var n = 0; function act() { if (n++ == 0) rm.hitReactor(); } function touch() { rm.dispelAllMonsters(1, 1); }`,
	}))
	l := &lever{}
	g.m.RunReactor(g.c, l, ReactorHit) // may be missing
	g.m.RunReactor(g.c, l, ReactorAct)
	g.m.RunReactor(g.c, l, ReactorAct) // it does not remember the first time
	if !slices.Equal(l.events, []string{"hit", "hit"}) || g.log.Len() > 0 {
		t.Errorf("events %v, log %s", l.events, &g.log)
	}
	g.m.RunReactor(g.c, l, ReactorTouch)
	if !strings.Contains(g.log.String(), "not ported") {
		t.Errorf("log %s", &g.log)
	}
	g.log.Reset()
	g.m.RunReactor(g.c, l, ReactorUntouch)
	if !strings.Contains(g.log.String(), "untouch") {
		t.Errorf("a missing function is not logged: %s", &g.log)
	}
	g = newGame(t, inline(t, nil))
	g.m.RunReactor(g.c, l, ReactorAct)
	if g.log.Len() > 0 {
		t.Errorf("a missing script: %s", &g.log)
	}
}
