package script

import (
	"testing"
)

func TestDojoEnergy(t *testing.T) {
	r := richGame(t)
	r.m.loader = inline(t, map[string]string{"npc/1.js": `function start() { cm.dojoEnergy(); cm.resetDojoEnergy(); }`})
	if !r.m.StartNPC(r.c, 1, -1, "") {
		t.Fatal(r.log.String())
	}
	// dojoEnergy: SESSION_VALUE packet (0x5A = 90 = 0x005A LE)
	// NewOpcodeWriter writes opcode as 2-byte LE: 5a 00
	// Then WriteMapleString("energy") = 06 00 "energy", WriteMapleString("0") = 01 00 "0"
	// resetDojoEnergy calls SetDojoEnergy(0) -> "dojoEnergy 0"
	r.expect("5a00"+str("energy")+str("0"), "dojoEnergy 0")
}

func TestResetPartyDojoEnergy(t *testing.T) {
	r := richGame(t)
	r.party = &Party{ID: 1, Members: []PartyMember{
		{ID: 7, Name: "Tester", Level: 30, JobID: 232, MapID: r.mapID, Online: true, Client: r.c},
	}}
	r.m.loader = inline(t, map[string]string{"npc/1.js": `function start() { cm.resetPartyDojoEnergy(); }`})
	if !r.m.StartNPC(r.c, 1, -1, "") {
		t.Fatal(r.log.String())
	}
	// resetPartyDojoEnergy sets dojo energy on all party members on the same map.
	// The party has one member (the player) on the same map.
	r.expect("dojoEnergy 0")
}

func TestDivideTeams(t *testing.T) {
	// Test with even limit
	r := richGame(t)
	r.gmEvent = &fakeGMEvent{4}
	r.m.loader = inline(t, map[string]string{"npc/1.js": `function start() { cm.divideTeams(); cm.sendOk("ok"); }`})
	if !r.m.StartNPC(r.c, 1, -1, "") {
		t.Fatal(r.log.String())
	}
	// getEvent().getLimit() = 4, 4 % 2 = 0, so team should be 0
	// sendOk sends the dialog, doesn't dispose - need NPCAction to end it
	// NPCAction on a script without 'action' fails and disposes via failNPC -> DisposeNPC
	r.m.NPCAction(r.c, 1, 0, -1)
	r.expect(seq("team 0", say(1, "ok"), npcEnd)...)

	// Test with odd limit
	r2 := richGame(t)
	r2.gmEvent = &fakeGMEvent{5}
	r2.m.loader = inline(t, map[string]string{"npc/1.js": `function start() { cm.divideTeams(); cm.sendOk("ok"); }`})
	if !r2.m.StartNPC(r2.c, 1, -1, "") {
		t.Fatal(r2.log.String())
	}
	r2.m.NPCAction(r2.c, 1, 0, -1)
	r2.expect(seq("team 1", say(1, "ok"), npcEnd)...)

	// Test without event (should be no-op)
	r3 := richGame(t)
	r3.gmEvent = nil
	r3.m.loader = inline(t, map[string]string{"npc/1.js": `function start() { cm.divideTeams(); cm.sendOk("ok"); }`})
	if !r3.m.StartNPC(r3.c, 1, -1, "") {
		t.Fatal(r3.log.String())
	}
	r3.m.NPCAction(r3.c, 1, 0, -1)
	// No "team" event since there's no event
	r3.expect(seq(say(1, "ok"), npcEnd)...)
}
