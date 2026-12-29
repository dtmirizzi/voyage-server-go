package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

func TestPyramid(t *testing.T) {
	t.Parallel()
	const hall, solo, both = int32(926010000), int32(926010100), int32(926023100)
	p := newPQServer(t, hall, map[int32]string{
		hall: pqMap("", ""), solo: pqMap(`"onUserEnter": "Massacre_result"`, ""), both: pqMap("", ""),
	}, map[string]string{
		"npc/9000000.js": `function start() { if (!cm.createPyramid("EASY", false)) cm.sendOk("full"); }`,
		"map/onUserEnter/Massacre_result.js": `function start(ms) {
			var py = ms.getPyramid();
			if (py != null) py.sendScore(ms.getPlayer());
		}`,
	}, nil)
	evan := p.clients[200]

	evan.send(click(firstObjectID))
	p.waitMap(t, 200, solo)
	evan.receiveAll(quietPeriod)
	evan.send(mapLoaded())
	// Nothing counts in the pyramid, so the rank is D and worth nothing.
	wantPacket(t, p.got(200), le16(int(opcodes.Send_PYRAMID_SCORE))+"04"+le32(0), "the score")

	p.party(200, 210)
	p.do(t, 210, func(n *npcTalk) { n.ChangeMap(hall) })
	p.do(t, 200, func(n *npcTalk) { n.ChangeMap(hall) })
	p.do(t, 200, func(n *npcTalk) {
		if !n.CreatePyramid("HELL", true) || n.Pyramid() == nil {
			t.Error("no pyramid")
		}
		if n.CreatePyramid("HARD", true) {
			t.Error("there is no such map")
		}
	})
	p.waitMap(t, 200, both)
	p.waitMap(t, 210, both)
}

func TestPyramidScore(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		p    pyramid
		rank byte
		exp  int32
	}{
		{pyramid{}, 4, 0},
		{pyramid{stage: 5, kill: 3000, mode: 1}, 0, 66000 + 6000},
		{pyramid{stage: 5, kill: 2000, cool: 1}, 1, 55000 + 4010},
		{pyramid{stage: 5, kill: 1500, mode: 2}, 2, 55250 + 3000},
		{pyramid{stage: 5, kill: 500, mode: 3}, 3, 28000 + 1000},
		{pyramid{stage: 4, kill: 2000}, 3, 22000 + 4000},
	} {
		if rank, exp := c.p.score(); rank != c.rank || exp != c.exp {
			t.Errorf("%+v: rank %d, %d exp", c.p, rank, exp)
		}
	}
}
