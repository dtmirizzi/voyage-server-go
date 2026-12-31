package channel

import (
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

const cpqOut, cpqWait, cpqField = int32(980000000), int32(980000100), int32(980000101)

// The NPC at the entrance: it offers the fields, then takes a party to one or challenges
// the party there.
const cpqNPC = `function start() {
		if (!cm.sendCPQMapLists()) cm.sendOk("All fields are taken.");
	}
	function action(mode, type, selection) {
		if (!cm.fieldTaken(selection)) { cm.cpqLobby(selection); cm.dispose(); }
		else if (cm.fieldLobbied(selection)) { cm.challengeParty(selection); }
		else { cm.sendOk("taken"); }
	}`

const cpqAsk = `var them;
	function start(chrs) {
		them = chrs;
		cm.getChar().setChallenged(true);
		cm.sendAcceptDecline("Fight " + them.size() + " of " + them.get(0).getName() + "?");
	}
	function action(mode, type, selection) {
		cm.answerCPQChallenge(mode == 1);
		if (mode != 1) cm.getChar().setChallenged(false);
		cm.dispose();
	}`

func cpqMaps() map[int32]string {
	mobs := `, "monsterCarnival": {"deathCP": 10, "timeDefault": 600, "timeExpand": 120, "mobGenMax": 8,
		"guardianGenMax": 8, "guardianGenPos": {"0": {"x": 5, "y": 100}, "1": {"x": 6, "y": 100}},
		"mob": {"0": {"id": 9300184, "spendCP": 5}}}`
	field := pqMap("", mobs)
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
	evan, spouse := p.clients[200], p.clients[210]
	p.party(200)
	p.party(210)

	evan.send(click(firstObjectID))
	wantPacket(t, p.got(200), hexOf("Carnival Field 6 (3x3)"), "the list of fields")
	evan.send(chooseNPC(4, 1, 0))
	p.waitMap(t, 200, cpqWait)
	evan.send(mapLoaded())
	wantPacket(t, p.got(200), hexOf("challenges from other groups"), "in the lobby")
	if n := p.later.ring(cpqLobbyClockDelay); n != 1 {
		t.Fatalf("%d clocks to come", n)
	}
	wantPacket(t, p.got(200), clockHex(180), "the lobby's clock")

	time.Sleep(600 * time.Millisecond) // an NPC may only be asked for that often
	spouse.send(click(firstObjectID))
	wantPacket(t, p.got(210), hexOf("Field 1 (Level: 40 / 1x1)"), "a field with a party")
	spouse.send(chooseNPC(4, 1, 0))
	wantPacket(t, p.got(210), hexOf("A challenge has been sent"), "the challenger")
	wantPacket(t, p.got(200), hexOf("Fight 1 of 210?"), "the challenged")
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
	wantPacket(t, p.got(200), clockHex(10), "the clock before the match")
	if n := p.later.ring(11 * time.Second); n != 1 {
		t.Fatalf("%d matches to start", n)
	}
	p.waitMap(t, 200, cpqField)
	p.waitMap(t, 210, cpqField)
	for _, id := range []int32{200, 210} {
		p.clients[id].send(mapLoaded())
		got := p.got(id)
		wantPacket(t, got, hexOf("Summon Monsters"), "the match's welcome")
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
		if n.Team() != 0 || !n.FieldTaken(false, 0) || !n.FieldTaken(false, 1) || n.FieldTaken(false, 2) {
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

	// A guardian strengthens the monsters of its team, new ones too, until it is broken.
	buy := func(tab, n int8) { evan.send(req(opcodes.Recv_MONSTER_CARNIVAL, tab, n)) }
	buy(2, 0)
	got := p.got(200)
	wantPacket(t, got, le16(int(opcodes.Send_REACTOR_SPAWN)), "the guardian")
	wantPacket(t, got, pkt(opcodes.Send_MONSTER_CARNIVAL_OBTAINED_CP, le16(27), le16(30)), "its price")
	if strings.Contains(got, enabled) {
		t.Error("Java does not free the client for a guardian")
	}
	buy(2, 0)
	wantPacket(t, p.got(200), pkt(opcodes.Send_MONSTER_CARNIVAL_MESSAGE, "04"), "it stands already")
	buy(0, 0) // a monster of one's own side
	evan.receiveAll(quietPeriod)
	var guardian int32
	p.fieldOf(t, cpqField, func(f *field) {
		for _, m := range f.mobs {
			if m.team == 0 && !m.hasStatus(0x1) {
				t.Errorf("monster %d has no buff: %+v", m.oid, m.statuses)
			}
		}
		guardian = f.reactors[len(f.reactors)-1].oid
	})
	for range 4 {
		evan.send(req(opcodes.Recv_DAMAGE_REACTOR, guardian, int32(1), int16(0), int32(0x03200000), int32(0)))
	}
	waitFor(t, func() (gone bool) {
		p.fieldOf(t, cpqField, func(f *field) {
			gone = len(f.carnival.buffs[0]) == 0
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
	p.clients[200].receiveAll(quietPeriod)
	p.clients[210].receiveAll(quietPeriod)
	if n := p.later.ring(590 * time.Second); n != 1 {
		t.Fatalf("%d ends to come", n)
	}
	wantPacket(t, p.got(200), hexOf("quest/carnival/win"), "the winner")
	wantPacket(t, p.got(210), hexOf("quest/carnival/lose"), "the loser")
	for _, id := range []int32{200, 210} {
		p.change(t, id, func(p *Player) {
			if p.ailment(diseasePoison) != nil {
				t.Errorf("%d is still poisoned", p.Char.ID)
			}
		})
	}
	if n := p.later.ring(600 * time.Second); n != 1 {
		t.Fatalf("%d times up", n)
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
	})
}

func TestCarnivalDrawAndLeave(t *testing.T) {
	t.Parallel()
	p := enterMatch(t)
	p.later.ring(590 * time.Second)
	p.later.ring(600 * time.Second)
	got := p.got(200)
	wantPacket(t, got, hexOf("has been extended"), "a draw")
	wantPacket(t, got, clockHex(180), "more time")
	p.clients[210].receiveAll(quietPeriod)

	onSession(t, p.testServer, 210, func(s *session) bool { s.eventPartyLeft(false); return true })
	p.waitMap(t, 200, 980000010)
	p.waitMap(t, 210, 980000010)
	wantPacket(t, p.got(200), hexOf("Maple Blue left the Carnival"), "who left")
	if _, playing := p.carnivalOf(t, 200); playing {
		t.Error("still in the match")
	}
}

func TestCarnivalDisconnect(t *testing.T) {
	t.Parallel()
	p := enterMatch(t)
	p.clients[210].conn.Close()
	p.waitMap(t, 200, 980000010)
}

func TestCarnivalDeclinedAndLobbyRunsOut(t *testing.T) {
	t.Parallel()
	p := startMatch(t)
	p.do(t, 210, func(n *npcTalk) {
		if say := n.ChallengeParty(false, 0); say != cpqChallengeAnswer {
			t.Errorf("asked twice: %q", say)
		}
	})
	p.clients[200].send(answerNPC(12, 0))
	wantPacket(t, p.got(210), hexOf("canceled your challenge"), "declined")
	p.do(t, 210, func(n *npcTalk) {
		for what, say := range map[string]string{
			n.ChallengeParty(false, 1): cpqCountError, // nobody is there
			n.ChallengeParty(true, 0):  cpqLeaderNotFound,
		} {
			if what != say {
				t.Errorf("%q, want %q", what, say)
			}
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
	p.do(t, 210, func(n *npcTalk) { n.p.Char.Level = 80 })
	p.clients[200].send(answerNPC(12, 1))
	p.waitMap(t, 210, cpqWait)
	p.later.ring(11 * time.Second)
	p.waitMap(t, 200, cpqOut)
	p.waitMap(t, 210, cpqOut)
}
