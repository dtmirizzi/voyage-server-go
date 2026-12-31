package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

const ariantArena = int32(980010101)

// ariantMatch has Evan and Spouse fight in the arena.
func ariantMatch(t *testing.T) (p *pqServer) {
	t.Helper()
	p = newPQServer(t, 980010100, map[int32]string{
		980010100: pqMap("", ""), ariantArena: pqMap("", ""),
		ariantLobbyMap: pqMap("", ""), ariantKingsRoom: pqMap("", ""),
	}, map[string]string{"npc/9000000.js": `function start() {
		var arena = cm.getPlayer().getAriantColiseum(), me = cm.getPlayer();
		me.gainAriantPoints(2);
		var found = [arena.getAriantScore(me), arena.getAriantRewardTier(me), me.getAriantPoints()];
		arena.clearAriantScore(me); arena.clearAriantRewardTier(me);
		cm.sendOk(found.concat(arena.getAriantScore(me), arena.getAriantRewardTier(me)).join(" "));
	}`}, func(pl *Player) { pl.Char.Level = 25 })
	started := false
	e := &script.Expedition{Members: []script.ExpeditionMember{{ID: 200}, {ID: 210}}, FinishRegistration: func() { started = true }}
	p.do(t, 200, func(n *npcTalk) {
		for _, wrong := range []string{
			n.StartAriantBattle("ARIANT", e, 980010000+1),
			n.StartAriantBattle("ARIANT", nil, 980010100),
			n.StartAriantBattle("ARIANT", &script.Expedition{Members: e.Members[:1]}, 980010100),
		} {
			if wrong == "" {
				t.Error("a match that may not start did")
			}
		}
	})
	p.party(210)
	p.do(t, 200, func(n *npcTalk) {
		if say := n.StartAriantBattle("ARIANT", e, 980010100); say == "" {
			t.Error("started with a party")
		}
	})
	hub := p.social()
	hub.mu.Lock()
	delete(hub.partyByChar, 210)
	hub.mu.Unlock()
	p.do(t, 200, func(n *npcTalk) {
		if say := n.StartAriantBattle("ARIANT", e, 980010100); say != "" {
			t.Errorf("not started: %s", say)
		}
	})
	if !started {
		t.Error("the expedition still takes members")
	}
	for _, id := range []int32{200, 210} {
		p.waitMap(t, id, ariantArena)
		p.clients[id].send(mapLoaded())
		wantPacket(t, p.got(id), clockHex(600), "the arena's clock")
	}
	return p
}

func (p *pqServer) jewels(t *testing.T, id int32) (n int) {
	t.Helper()
	p.do(t, id, func(talk *npcTalk) { n = talk.p.Char.Inventory(character.InventoryEtc).CountByID(ariantJewel) })
	return n
}

func TestAriantColiseum(t *testing.T) {
	t.Parallel()
	p := ariantMatch(t)
	evan := p.clients[200]
	p.do(t, 200, func(n *npcTalk) {
		n.s.give(ariantJewel, 30)
		n.s.updateAriantScore(0)
		if !n.InColiseum() {
			t.Error("not in the coliseum")
		}
	})
	p.later.ring(ariantUpdates)
	wantPacket(t, p.got(200), le16(int(opcodes.Send_ARIANT_ARENA_USER_SCORE))+"02"+mapleString("Evan")+le32(30), "the ranking")
	evan.receiveAll(quietPeriod)

	if n := p.later.ring(ariantBoardAt); n != 1 {
		t.Fatalf("%d score boards", n)
	}
	wantPacket(t, p.got(200), le16(int(opcodes.Send_ARIANT_ARENA_SHOW_RESULT)), "the results")
	if n := p.later.ring(ariantLength); n != 1 {
		t.Fatalf("%d ends", n)
	}
	p.waitMap(t, 200, ariantKingsRoom)
	p.waitMap(t, 210, ariantKingsRoom)
	evan.send(mapLoaded())
	evan.receiveAll(quietPeriod)
	// The arena is still asked for what was won: 30 jewels are reward tier 3.
	evan.send(click(firstObjectID))
	wantPacket(t, p.got(200), sayOK(keeperNPC, "30 3 2 0 0"), "the score")

	// Leaving the king's room is leaving the arena.
	p.do(t, 200, func(n *npcTalk) { n.ChangeMap(ariantLobbyMap) })
	if n := p.jewels(t, 200); n != 0 {
		t.Errorf("%d jewels kept", n)
	}
}

func TestAriantLeave(t *testing.T) {
	t.Parallel()
	p := ariantMatch(t)
	p.do(t, 200, func(n *npcTalk) { n.s.give(ariantJewel, 1) })
	p.do(t, 200, func(n *npcTalk) { n.ChangeMap(ariantKingsRoom) })
	p.waitMap(t, 210, ariantLobbyMap) // one player is no match
	if n := p.jewels(t, 200); n != 0 {
		t.Errorf("%d jewels kept", n)
	}
	p.do(t, 210, func(n *npcTalk) {
		if n.InColiseum() {
			t.Error("still in the coliseum")
		}
	})
}

func TestAriantDisconnect(t *testing.T) {
	t.Parallel()
	p := ariantMatch(t)
	p.clients[210].conn.Close()
	p.waitMap(t, 200, ariantLobbyMap)
}

func TestUnfairMatch(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		winner, second, lost int32
		others               []int32
		unfair               bool
	}{
		{0, 0, 0, nil, false},
		{100, 0, 0, []int32{0}, true},
		{10, 9, 0, []int32{9}, false},
		{100, 30, 0, []int32{30, 30}, true},
		{100, 70, 0, []int32{70}, false},
	} {
		if got := isUnfairMatch(c.winner, c.second, c.lost, c.others); got != c.unfair {
			t.Errorf("%+v: %t", c, got)
		}
	}
}
