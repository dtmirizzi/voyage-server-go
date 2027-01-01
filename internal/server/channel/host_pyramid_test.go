package channel

import (
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

const (
	soloStage = int32(926010100)
	soloTomb  = int32(926010010)
)

// pyramidGame has Evan and Spouse, both of level 45, before the pyramid. The stages have a
// place for a monster.
func pyramidGame(t *testing.T) *pqServer {
	t.Helper()
	stage := strings.Replace(pqMap("", ""), `"life": {`,
		`"life": {"1": {"type": "m", "id": "100100", "x": 5, "y": 90, "fh": 1, "cy": 100, "rx0": -60, "rx1": 40}, `, 1)
	rooms := map[int32]string{
		pyramidDunes: pqMap("", ""), pyramidResult: pqMap(`"onUserEnter": "Massacre_result"`, ""), soloTomb: pqMap("", ""),
	}
	for i := range int32(pyramidLastStage) {
		rooms[soloStage+i*100] = stage
	}
	return newPQServer(t, pyramidDunes, rooms, map[string]string{
		"npc/9000000.js": `function start() {
			var why = cm.startPyramid(0, true);
			if (why != null) cm.sendOk(why);
		}`,
		"map/onUserEnter/Massacre_result.js": `function start(ms) {
			var py = ms.getPyramid();
			if (py != null) py.sendScore(ms.getPlayer());
		}`,
	}, func(pl *Player) { pl.Char.Level = 45 })
}

func TestPyramidRefusals(t *testing.T) {
	t.Parallel()
	p := pyramidGame(t)
	p.do(t, 200, func(n *npcTalk) {
		for _, c := range []struct {
			mode int32
			solo bool
			why  string
		}{{1, true, "level"}, {0, false, "leader"}} {
			if got := n.StartPyramid(c.mode, c.solo); got != c.why {
				t.Errorf("%+v: %q", c, got)
			}
		}
	})
	p.party(200) // a party of one is none
	p.do(t, 200, func(n *npcTalk) {
		if got := n.StartPyramid(0, false); got != "party" {
			t.Errorf("one alone as a party: %q", got)
		}
		// there are no maps for the rooms of a party here
	})
}

// The stages, the gauge, hits and misses, Rage of Pharaoh and the result.
func TestPyramid(t *testing.T) {
	t.Parallel()
	p := pyramidGame(t)
	evan := p.clients[200]
	evan.send(click(firstObjectID))
	p.waitMap(t, 200, soloStage)
	wantPacket(t, p.got(200), clockHex(120), "the first stage's clock")
	evan.send(mapLoaded())
	evan.receiveAll(quietPeriod)

	// The only room of the two that has maps is taken.
	p.do(t, 210, func(n *npcTalk) {
		if got := n.StartPyramid(0, true); got != "full" {
			t.Errorf("a second run: %q", got)
		}
	})

	var run *pyramid
	p.do(t, 200, func(n *npcTalk) { run = n.pyramid })
	p.later.ring(pyramidTick)
	little := &mob{id: 100100, hp: 10}
	if h := run.hit(200, soloStage, little, 5, 0); !h.harm {
		t.Error("a hit does no harm")
	}
	little.info.Cool, little.info.CoolDamage, little.info.CoolDamageProb = true, 3, 100
	if h := run.hit(200, soloStage, little, 5, 0); !h.harm {
		t.Error("a cool hit does no harm")
	}
	little.info.RemoveOnMiss = true
	if h := run.hit(200, soloStage, little, 0, 0); h.harm || !h.gone {
		t.Errorf("a miss: %+v", h)
	}
	big := &mob{id: yeti, hp: 10}
	if h := run.hit(200, soloStage, big, 5, 0); h.harm {
		t.Error("the Yeti is hurt without Rage of Pharaoh")
	}
	if h := run.hit(200, soloStage, big, 5, 1020); !h.harm {
		t.Error("Rage of Pharaoh does the Yeti no harm")
	}
	if h := run.hit(200, soloStage+100, big, 5, 1020); h.harm {
		t.Error("a hit from another map counts")
	}

	// The second bonus gives a use of the Rage.
	p.do(t, 200, func(n *npcTalk) {
		if n.s.useRage() {
			t.Error("Rage without any left")
		}
	})
	won := 0
	for range 500 {
		if h := run.hit(200, soloStage, little, 1, 0); h.buff != 0 {
			won++
		}
	}
	p.do(t, 200, func(n *npcTalk) {
		if won != 2 || !n.s.useRage() || n.s.useRage() {
			t.Errorf("%d blessings, and one use of the Rage", won)
		}
	})

	// A stage that has lasted its time gives way to the next, with its Yeti.
	for stage := range int32(pyramidLastStage) {
		run.mu.Lock()
		run.passed = run.seconds - 1
		run.earned = run.passed * run.decrease
		run.mu.Unlock()
		p.later.ring(pyramidTick)
		if stage+1 == pyramidLastStage {
			break
		}
		p.waitMap(t, 200, soloStage+(stage+1)*100)
		evan.send(mapLoaded())
		evan.receiveAll(quietPeriod)
	}

	p.waitMap(t, 200, pyramidResult)
	evan.receiveAll(quietPeriod)
	evan.send(mapLoaded())
	// Of 500 and more hits: rank C.
	wantPacket(t, p.got(200), le16(int(opcodes.Send_PYRAMID_SCORE))+"03", "the score")
	p.do(t, 200, func(n *npcTalk) {
		if n.Pyramid() != nil {
			t.Error("still in the pyramid")
		}
		if got := n.GetAreaInfo(9708); got != "0" {
			t.Errorf("passed %q", got)
		}
		if got := n.GetAreaInfo(7760); got == "" || got == "0" {
			t.Errorf("kills %q", got)
		}
	})
}

func TestPyramidLost(t *testing.T) {
	t.Parallel()
	p := pyramidGame(t)
	p.do(t, 200, func(n *npcTalk) {
		if got := n.StartPyramid(0, true); got != "" {
			t.Fatalf("not started: %q", got)
		}
	})
	p.waitMap(t, 200, soloStage)
	var run *pyramid
	p.do(t, 200, func(n *npcTalk) { run = n.pyramid })
	p.later.ring(pyramidTick)
	run.mu.Lock()
	run.earned = -run.gaugeTotal // the gauge is empty
	run.mu.Unlock()
	p.later.ring(pyramidTick)
	p.waitMap(t, 200, pyramidResult)
}

func TestPharaohsTomb(t *testing.T) {
	t.Parallel()
	p := pyramidGame(t)
	p.do(t, 200, func(n *npcTalk) {
		if !n.EnterPharaohsTomb(0) {
			t.Fatal("no tomb")
		}
	})
	wantPacket(t, p.got(200), clockHex(60), "the tomb's clock")
	p.do(t, 210, func(n *npcTalk) {
		if n.EnterPharaohsTomb(0) {
			t.Error("the only tomb is taken")
		}
	})
	if n := p.later.ring(pyramidTombTime); n != 1 {
		t.Fatalf("%d clocks", n)
	}
	p.waitMap(t, 200, pyramidDunes)
}

func TestPyramidScore(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		s    pyramidScore
		won  bool
		mode int32
		rank byte
		exp  int32
	}{
		{pyramidScore{}, true, 0, 4, 0},
		{pyramidScore{kill: 3000}, true, 1, 0, 66000 + 6000},
		{pyramidScore{kill: 2000, cool: 1}, true, 0, 1, 55000 + 4010},
		{pyramidScore{kill: 1500}, true, 2, 2, 55250 + 3000},
		{pyramidScore{kill: 500}, true, 3, 3, 28000 + 1000},
		{pyramidScore{kill: 2000}, false, 0, 4, 4000},
	} {
		if rank, exp := c.s.result(c.won, c.mode); rank != c.rank || exp != c.exp {
			t.Errorf("%+v: rank %d, %d exp", c, rank, exp)
		}
	}
}
