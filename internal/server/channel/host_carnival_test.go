package channel

import (
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

const cpqOut, cpqWait, cpqField = int32(980000000), int32(980000100), int32(980000101)

// The NPC at the entrance: it offers the fields, then opens one for a party or challenges
// the party there.
const cpqNPC = `function start() {
		cm.sendCPQFields(true);
	}
	function action(mode, type, selection) {
		var waiting = cm.isCPQFieldWaiting(true, selection);
		var no = cm.whyNotCPQField(true, selection);
		if (no != null) cm.sendOk(no);
		else if (waiting) cm.challengeCPQ(true, selection);
		else cm.enterCPQLobby(true, selection);
		cm.dispose();
	}`

const cpqAsk = `var them;
	function start(chrs) {
		them = chrs;
		cm.getChar().setChallenged(true);
		cm.sendAcceptDecline("Fight " + cm.describeCPQParty(them) + "?");
	}
	function action(mode, type, selection) {
		cm.answerCPQChallenge(mode == 1);
		if (mode != 1) cm.getChar().setChallenged(false);
		cm.dispose();
	}`

func cpqMaps() map[int32]string {
	mobs := `, "monsterCarnival": {"deathCP": 10, "timeDefault": 600, "timeExpand": 120, "mobGenMax": 8,
		"guardianGenMax": 8, "mobGenPos": {"0": {"x": -30, "y": 90, "fh": 1, "team": 0},
		"1": {"x": 30, "y": 90, "fh": 1, "team": 1}}, "guardianGenPos": {"0": {"x": 5, "y": 100}, "1": {"x": 6, "y": 100}},
		"mob": {"0": {"id": 9300184, "spendCP": 5}}}`
	field := pqMap(`"forcedReturn": 980000010`, mobs)
	field = strings.Replace(field, `"2": {"pn": "sp", "pt": 0, "x": 20, "y": 90, "tm": 999999999, "tn": ""}`,
		`"2": {"pn": "sp", "pt": 0, "x": 20, "y": 90, "tm": 999999999, "tn": ""},
		"3": {"pn": "red00", "pt": 0, "x": -20, "y": 90, "tm": 999999999, "tn": ""},
		"4": {"pn": "blue00", "pt": 0, "x": 20, "y": 90, "tm": 999999999, "tn": ""}`, 1)
	field = strings.Replace(field, `"life": {`, `"life": {
		"1": {"type": "m", "id": "100100", "x": -50, "y": 90, "fh": 1, "cy": 100, "mobTime": 0, "team": 0},
		"2": {"type": "m", "id": "100100", "x": 50, "y": 90, "fh": 1, "cy": 100, "mobTime": 0, "team": 1},`, 1)
	return map[int32]string{
		cpqOut: pqMap("", ""), 980000010: pqMap("", ""), cpqWait: pqMap("", ""), cpqField: field,
		980000103: pqMap("", ""), 980000104: pqMap("", ""),
	}
}

// startMatch has Evan's party wait in a lobby and Spouse's challenge it.
func startMatch(t *testing.T) *pqServer {
	t.Helper()
	p := newPQServer(t, cpqOut, cpqMaps(), map[string]string{
		"npc/9000000.js": cpqNPC, "npc/cpqchallenge.js": cpqAsk,
		"reactor/9980000.js": `function act() {
			var name = rm.getReactor().getName();
			rm.dispelAllMonsters(parseInt(name.substring(1, 2)), parseInt(name.substring(0, 1)));
		}`,
	}, func(pl *Player) { pl.Char.Level = 40 })
	p.data.(*NPCs).scripts.Settings.SoloExpeditions = true // parties of one
	evan, spouse := p.clients[200], p.clients[210]
	p.party(200)
	p.party(210)

	evan.send(click(firstObjectID))
	wantPacket(t, p.got(200), hexOf("Carnival Field 6(1~4 ppl)"), "the list of fields")
	evan.send(chooseNPC(4, 1, 0))
	p.waitMap(t, 200, cpqWait)
	evan.send(mapLoaded())
	if n := p.later.ring(cpqLobbyClockDelay); n != 1 {
		t.Fatalf("%d clocks to come", n)
	}
	wantPacket(t, p.got(200), clockHex(180), "the lobby's clock")

	time.Sleep(600 * time.Millisecond) // an NPC may only be asked for that often
	spouse.send(click(firstObjectID))
	wantPacket(t, p.got(210), hexOf("Carnival Field 1(Evan/1users/Avg. Level 40)"), "a field with a party")
	spouse.send(chooseNPC(4, 1, 0))
	wantPacket(t, p.got(210), hexOf("currently deciding whether to face"), "the challenger")
	wantPacket(t, p.got(200), hexOf("210 / Level 40 / "), "the challenged")
	return p
}

// enterMatch accepts the challenge and waits for the match to start.
func enterMatch(t *testing.T) *pqServer {
	t.Helper()
	p := startMatch(t)
	p.clients[200].send(answerNPC(12, 1))
	p.waitMap(t, 210, cpqWait)
	p.clients[210].send(mapLoaded())
	p.clients[210].receiveAll(quietPeriod)
	if n := p.later.ring(cpqLobbyClockDelay); n != 1 {
		t.Fatalf("%d clocks to come", n)
	}
	got := p.got(200)
	wantPacket(t, got, clockHex(10), "the clock before the match")
	wantPacket(t, got, hexOf("begin in 10 seconds"), "the warning")
	if n := p.later.ring(cpqStart); n != 1 {
		t.Fatalf("%d matches to start", n)
	}
	p.waitMap(t, 200, cpqField)
	p.waitMap(t, 210, cpqField)
	for _, id := range []int32{200, 210} {
		p.clients[id].send(mapLoaded())
		got := p.got(id)
		wantPacket(t, got, le16(int(opcodes.Send_MONSTER_CARNIVAL_START)), "the points")
	}
	p.clients[200].receiveAll(quietPeriod)
	return p
}

func (p *pqServer) carnivalOf(t *testing.T, id int32) (in carnivalPlayer, playing bool) {
	t.Helper()
	p.do(t, id, func(n *npcTalk) {
		if n.p.misc.carnival != nil {
			in, playing = *n.p.misc.carnival, true
		}
	})
	return in, playing
}

func TestCarnivalMatch(t *testing.T) {
	t.Parallel()
	p := enterMatch(t)
	evan, spouse := p.clients[200], p.clients[210]
	p.do(t, 200, func(n *npcTalk) {
		if n.Team() != 0 || !n.fieldTaken(true, 0) || n.fieldTaken(true, 2) {
			t.Errorf("team %d", n.Team())
		}
	})

	// Monsters of the other side, killed, are worth CP.
	var oid int32
	p.fieldOf(t, cpqField, func(f *field) {
		if f.carnival == nil {
			t.Fatal("no match on the field")
		}
		for _, m := range f.mobs {
			m.info.CP = 30
			if m.team == 1 {
				oid = m.oid
			}
		}
	})
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{oid: oid, damage: []int32{999999}}))
	wantPacket(t, p.got(200), pkt(opcodes.Send_MONSTER_CARNIVAL_OBTAINED_CP, le16(30), le16(30)), "CP for a monster")
	spouse.receiveAll(quietPeriod)

	// A protector strengthens the monsters of its team, new ones too, until it is broken.
	buy := func(tab int8, num int32) { evan.send(req(opcodes.Recv_MONSTER_CARNIVAL, tab, num)) }
	buy(2, 0)
	got := p.got(200)
	wantPacket(t, got, le16(int(opcodes.Send_REACTOR_SPAWN)), "the protector")
	wantPacket(t, got, pkt(opcodes.Send_MONSTER_CARNIVAL_OBTAINED_CP, le16(27), le16(30)), "its price")
	wantPacket(t, got, enabled, "the client is free")
	buy(2, 0)
	wantPacket(t, p.got(200), pkt(opcodes.Send_MONSTER_CARNIVAL_MESSAGE, "04"), "it stands already")
	buy(0, 0) // a monster of one's own side, at one of its places
	wantPacket(t, p.got(200), pkt(opcodes.Send_MONSTER_CARNIVAL_SUMMON, "0000", mapleString("Evan")), "the call")
	var guardian int32
	p.fieldOf(t, cpqField, func(f *field) {
		for _, m := range f.mobs {
			if m.team == 0 && !m.hasStatus(0x1) {
				t.Errorf("monster %d has no buff: %+v", m.oid, m.statuses)
			}
		}
		if last := f.mobs[len(f.mobs)-1]; last.id != 9300184 || last.at.X != -30 {
			t.Errorf("a %d at %v", last.id, last.at)
		}
		guardian = f.reactors[len(f.reactors)-1].oid
	})
	buy(0, 9)
	wantPacket(t, p.got(200), pkt(opcodes.Send_MONSTER_CARNIVAL_MESSAGE, "05"), "no such monster")
	for range 4 {
		evan.send(req(opcodes.Recv_DAMAGE_REACTOR, guardian, int32(1), int16(0), int32(0x03200000), int32(0)))
	}
	waitFor(t, func() (gone bool) {
		p.fieldOf(t, cpqField, func(f *field) {
			gone = len(f.carnival.buffs[0]) == 0 && len(f.carnival.taken) == 0
			for _, m := range f.mobs {
				gone = gone && len(m.statuses) == 0
			}
		})
		return gone
	})
	evan.receiveAll(quietPeriod)
	spouse.receiveAll(quietPeriod)

	// Dying costs CP only.
	onSession(t, p.testServer, 200, func(s *session) bool { s.onPlayerDead(); return true })
	got = p.got(200)
	wantPacket(t, got, le16(int(opcodes.Send_MONSTER_CARNIVAL_DIED))+"00"+mapleString("Evan")+"0a", "the death")
	if in, _ := p.carnivalOf(t, 200); in.cp != 12 || in.total != 30 {
		t.Errorf("%d of %d CP", in.cp, in.total)
	}
	spouse.receiveAll(quietPeriod)

	// Evan's side has more at the end, which cures both sides.
	for _, id := range []int32{200, 210} {
		p.change(t, id, func(p *Player) {
			p.session.giveDebuff(diseasePoison, &MobSkill{ID: 125, Level: 1, Duration: time.Hour})
		})
	}
	evan.receiveAll(quietPeriod)
	spouse.receiveAll(quietPeriod)
	if n := p.later.ring(590 * time.Second); n != 1 {
		t.Fatalf("%d ends to come", n)
	}
	won, lost := p.got(200), p.got(210)
	wantPacket(t, won, hexOf("quest/carnival/win"), "the winner")
	wantPacket(t, won, pkt(opcodes.Send_MONSTER_CARNIVAL_RESULT, "08"), "the winner's result")
	wantPacket(t, lost, hexOf("quest/carnival/lose"), "the loser")
	wantPacket(t, lost, pkt(opcodes.Send_MONSTER_CARNIVAL_RESULT, "09"), "the loser's result")
	for _, id := range []int32{200, 210} {
		p.change(t, id, func(p *Player) {
			if p.ailment(diseasePoison) != nil {
				t.Errorf("%d is still poisoned", p.Char.ID)
			}
		})
	}
	if n := p.later.ring(carnivalFinish); n != 1 {
		t.Fatalf("%d moves", n)
	}
	p.waitMap(t, 200, 980000103)
	p.waitMap(t, 210, 980000104)
	if _, playing := p.carnivalOf(t, 200); playing {
		t.Error("still in the match")
	}
	p.do(t, 200, func(n *npcTalk) {
		if n.FestivalPoints() != 30 || n.Team() != -1 {
			t.Errorf("%d festival points, team %d", n.FestivalPoints(), n.Team())
		}
		if n.fieldTaken(true, 0) {
			t.Error("the field is not free again")
		}
	})
}

// A draw gets an overtime of the field's timeExpand, once.
func TestCarnivalDraw(t *testing.T) {
	t.Parallel()
	p := enterMatch(t)
	p.later.ring(590 * time.Second)
	got := p.got(200)
	wantPacket(t, got, hexOf("2 minute overtime"), "a draw")
	wantPacket(t, got, clockHex(120), "more time")
	p.clients[210].receiveAll(quietPeriod)
	if n := p.later.ring(120 * time.Second); n != 1 {
		t.Fatalf("%d overtimes", n)
	}
	wantPacket(t, p.got(200), pkt(opcodes.Send_MONSTER_CARNIVAL_RESULT, "0a"), "drawn")
	p.later.ring(carnivalFinish)
	p.waitMap(t, 200, 980000104)
	p.waitMap(t, 210, 980000104)
}

// A team that leaves early leaves the other without a result; later the other has won.
func TestCarnivalLeftEarly(t *testing.T) {
	t.Parallel()
	p := enterMatch(t)
	onSession(t, p.testServer, 210, func(s *session) bool { s.eventPartyLeft(false); return true })
	p.waitMap(t, 210, 980000010)
	got := p.got(200)
	wantPacket(t, got, pkt(opcodes.Send_MONSTER_CARNIVAL_LEAVE, "0701", mapleString("Spouse")), "who left")
	wantPacket(t, got, pkt(opcodes.Send_MONSTER_CARNIVAL_RESULT, "0b"), "abandoned")
	p.later.ring(carnivalFinish)
	p.waitMap(t, 200, 980000010)
	if _, playing := p.carnivalOf(t, 200); playing {
		t.Error("still in the match")
	}
}

func TestCarnivalDisconnect(t *testing.T) {
	t.Parallel()
	p := enterMatch(t)
	p.clients[210].conn.Close()
	wantPacket(t, p.got(200), pkt(opcodes.Send_MONSTER_CARNIVAL_RESULT, "0b"), "abandoned")
	p.later.ring(carnivalFinish)
	p.waitMap(t, 200, 980000010)
}

// One who goes to a map that is neither the field nor its revival room is out of the match.
func TestCarnivalWalksOut(t *testing.T) {
	t.Parallel()
	p := enterMatch(t)
	p.change(t, 210, func(p *Player) {
		if err := p.session.changeMap(cpqOut, portalByID(0)); err != nil {
			t.Error(err)
		}
	})
	waitFor(t, func() bool { _, playing := p.carnivalOf(t, 210); return !playing })
	wantPacket(t, p.got(200), pkt(opcodes.Send_MONSTER_CARNIVAL_LEAVE, "0701", mapleString("Spouse")), "who left")
}

func TestCarnivalDeclinedAndLobbyRunsOut(t *testing.T) {
	t.Parallel()
	p := startMatch(t)
	p.do(t, 210, func(n *npcTalk) {
		if say := n.ChallengeCPQ(true, 0); say != cpqChallengeAnswer {
			t.Errorf("asked twice: %q", say)
		}
	})
	p.clients[200].send(answerNPC(12, 0))
	wantPacket(t, p.got(210), hexOf("has declined your invitation"), "declined")
	wantPacket(t, p.got(200), hexOf("You have declined an invitation from Spouse"), "in the lobby")
	p.do(t, 210, func(n *npcTalk) {
		if say := n.WhyNotCPQField(true, 7); say != cpqFindError {
			t.Errorf("field 7: %q", say)
		}
	})
	if n := p.later.ring(cpqLobbyWait); n != 1 {
		t.Fatalf("%d lobby timers", n)
	}
	p.waitMap(t, 200, cpqOut)
}

func TestCarnivalUnfitParty(t *testing.T) {
	t.Parallel()
	p := startMatch(t)
	p.change(t, 210, func(p *Player) { p.Char.Level = 80; p.session.srv.publish(p); p.publishPosition() })
	p.clients[200].send(answerNPC(12, 1))
	p.waitMap(t, 210, cpqWait)
	p.later.ring(cpqStart)
	p.waitMap(t, 200, cpqOut)
	p.waitMap(t, 210, cpqOut)
}
