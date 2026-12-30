package channel

import (
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

const dojoHall, dojoRoom1 = int32(925020001), int32(925020100)

func energyHex(amount string) string {
	return le16(int(opcodes.Send_SESSION_VALUE)) + mapleString("energy") + mapleString(amount)
}

func TestDojo(t *testing.T) {
	t.Parallel()
	maps := map[int32]string{
		dojoHall:  pqMap("", ""),
		dojoRoom1: pqMap(`"onFirstUserEnter": "dojang_1st", "onUserEnter": "dojang_Eff"`, ""),
		dojoExit:  pqMap("", ""),
	}
	for i := int32(2); i <= 5; i++ {
		maps[dojoRoom1+100*(i-1)] = pqMap("", "")
	}
	p := newPQServer(t, dojoHall, maps, map[string]string{
		"npc/9000000.js": `function start() {
			var ch = cm.getClient().getChannelServer(), found = [];
			found.push(ch.ingressDojo(false, 0));
			found.push(ch.ingressDojo(false, 0));
			ch.resetDojoMap(925020100);
			found.push(ch.lookupPartyDojo(null));
			ch.freeDojoSectionIfEmpty(925020101);
			found.push(ch.ingressDojo(false, 0));
			cm.getPlayer().setDojoStage(3); found.push(cm.getPlayer().getDojoStage());
			cm.getPlayer().setVanquisherKills(2); found.push(cm.getPlayer().getVanquisherKills());
			cm.getPlayer().setVanquisherStage(1); found.push(cm.getPlayer().getVanquisherStage());
			cm.getPlayer().setFinishedDojoTutorial(); found.push(cm.getPlayer().getFinishedDojoTutorial());
			cm.getPlayer().enteredScript("tuto", 1); found.push(cm.getPlayer().hasEntered("tuto"));
			found.push(cm.getPlayer().hasEntered("tuto", 2));
			cm.sendOk(found.join(" "));
		}`,
		"map/onFirstUserEnter/dojang_1st.js": `function start(ms) {
			ms.getPlayer().resetEnteredScript();
			var stage = (ms.getMapId() / 100) % 100;
			if (ms.getClient().getChannelServer().setDojoProgress(ms.getMapId())) {
				var mob = ms.getMonsterLifeFactory(9300183 + stage);
				mob.setBoss(false);
				ms.getMap().spawnDojoMonster(mob);
			}
		}`,
		"map/onUserEnter/dojang_Eff.js": `function start(ms) {
			ms.getPlayer().showDojoClock();
			ms.dojoEnergy();
		}`,
	}, nil)
	evan := p.clients[200]

	// Slot 0, then 1, then the empty 1 is given back and taken again.
	evan.send(click(firstObjectID))
	if want := sayOK(keeperNPC, "0 1 -1 1 3 2 1 true true false"); !strings.Contains(p.got(200), want) {
		t.Fatal("the NPC did not say what was expected")
	}

	p.do(t, 200, func(n *npcTalk) { n.ChangeMap(dojoRoom1) })
	evan.send(mapLoaded())
	got := p.got(200)
	wantPacket(t, got, clockHex(5*60), "the dojo's clock")
	wantPacket(t, got, energyHex("0"), "dojo energy on entering")
	var oid int32
	p.fieldOf(t, dojoRoom1, func(f *field) {
		if len(f.mobs) != 1 || f.mobs[0].id != pqMob || f.mobs[0].info.Boss {
			t.Fatalf("monsters %+v", f.mobs)
		}
		oid = f.mobs[0].oid
	})

	// An attack gains energy, so does being hit.
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{oid: oid, damage: []int32{1}}))
	wantPacket(t, p.got(200), energyHex("100"), "energy for an attack")
	onSession(t, p.testServer, 200, func(s *session) bool { s.gainDojoEnergy(shippedGame.DojoEnergyHurt); return true })
	wantPacket(t, p.got(200), energyHex("120"), "energy for being hit")

	// The Bamboo takes a full bar, and does at most 30% of a boss's HP with a blow.
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, skillBamboo, blows{oid: oid, damage: []int32{999999}}))
	evan.receiveAll(quietPeriod)
	p.fieldOf(t, dojoRoom1, func(f *field) {
		if f.mobs[0].hp != pqMobHP-1 {
			t.Errorf("hit without the energy: %d HP", f.mobs[0].hp)
		}
	})
	p.do(t, 200, func(n *npcTalk) { n.SetDojoEnergy(20000) })
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, skillBamboo, blows{oid: oid, damage: []int32{999999}}))
	got = p.got(200)
	wantPacket(t, got, energyHex("0"), "the bar empties")
	wantPacket(t, got, hexOf("energy bar has been reset"), "the notice")
	p.fieldOf(t, dojoRoom1, func(f *field) {
		if f.mobs[0].hp != pqMobHP-1-300 {
			t.Errorf("%d HP after the Bamboo", f.mobs[0].hp)
		}
	})

	// Time runs out.
	if n := p.later.ring(5*time.Minute + 3*time.Second); n == 0 {
		t.Fatal("no dojo clock")
	}
	p.waitMap(t, 200, dojoExit)
	p.do(t, 200, func(n *npcTalk) {
		if slot := n.IngressDojo(false, nil, 0); slot != 0 {
			t.Errorf("slot %d after the time ran out", slot)
		}
	})
}

func TestDojoParty(t *testing.T) {
	t.Parallel()
	p := newPQServer(t, dojoHall, map[int32]string{dojoHall: pqMap("", ""), dojoExit: pqMap("", "")}, nil, nil)
	party := &script.Party{ID: 7}
	p.do(t, 200, func(n *npcTalk) {
		check := func(what string, got, want int32) {
			if got != want {
				t.Errorf("%s: %d, want %d", what, got, want)
			}
		}
		check("the first", n.IngressDojo(true, party, 0), 0)
		check("a second for the same party", n.IngressDojo(true, party, 0), -2)
		check("looked up", n.LookupPartyDojo(7), 0)
		for i := int32(1); i < dojoPartySlots; i++ {
			check("another party", n.IngressDojo(true, &script.Party{ID: 7 + i}, 0), i)
		}
		check("all taken", n.IngressDojo(true, &script.Party{ID: 99}, 0), -1)

		room := dojoPartyBase + int32(100)
		if !n.SetDojoProgress(room+600) || n.SetDojoProgress(room+600) {
			t.Error("progress counts once")
		}
		n.DismissDojoSchedule(room+600, party) // cleared: it keeps running
		check("kept", n.LookupPartyDojo(7), 0)
		n.ResetDojo(room)
		n.DismissDojoSchedule(room+600, party)
		check("dismissed", n.LookupPartyDojo(7), -1)
		n.ResetDojoMap(dojoPartyBase + 3700) // maps that don't exist are left alone
		n.ShowDojoClock()
		n.EnteredScript("a", 1)
		n.EnteredScript("b", 1)
		if !n.HasEnteredMap("a", 1) || n.HasEnteredMap("b", 1) {
			t.Error("the first script seen on a map stays")
		}
		n.SetDojoPoints(5)
		check("points", n.DojoPoints(), 5)
	})
}
