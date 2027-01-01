package channel

import (
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// expeditionScript is an NPC that the captain, character 200, and another talk to.
func expeditionScript() string {
	return steps(
		// 0: the captain registers one, and the other joins it
		`var T = Java.type('server.expeditions.ExpeditionType');
		if (cm.getPlayer().getId() == 200) {
			see(cm.getExpedition(T.ZAKUM)); see(cm.createExpedition(T.ZAKUM)); see(cm.createExpedition(T.ZAKUM));
			var e = cm.getExpedition(T.ZAKUM);
			see(e.isRegistering()); see(e.isInProgress()); see(e.isLeader(cm.getPlayer())); see(e.getLeader().getName());
			see(cm.isLeaderExpedition(T.ZAKUM)); see(T.ZAKUM.getMinSize()); see(e.getMemberList().size());
		} else {
			var e = cm.getExpedition(T.ZAKUM);
			see(e.contains(cm.getPlayer())); see(e.addMember(cm.getPlayer())); see(e.contains(cm.getPlayer()));
			see(e.isLeader(cm.getPlayer()));
		}`,
		// 1: the captain starts it
		`var T = Java.type('server.expeditions.ExpeditionType');
		var e = cm.getExpedition(T.ZAKUM);
		see(cm.getExpeditionMemberNames(T.ZAKUM)); see(e.getMembers().size()); see(e.getProperty("bomb"));
		e.setProperty("bomb", "1"); see(cm.getExpedition(T.ZAKUM).getProperty("bomb"));
		e.start(); see(cm.getExpedition(T.ZAKUM).isInProgress());
		see(cm.getExpedition(T.ZAKUM).addMemberInt(cm.getPlayer()));`,
		// 2: bans one, and ends it
		`var T = Java.type('server.expeditions.ExpeditionType');
		var e = cm.getExpedition(T.ZAKUM);
		e.ban(e.getMemberList().get(1)); see(cm.getExpedition(T.ZAKUM).getMemberList().size());
		cm.endExpedition(e); see(cm.getExpedition(T.ZAKUM));`,
		// 3: one that nobody starts
		`var T = Java.type('server.expeditions.ExpeditionType');
		see(cm.createExpedition(T.HORNTAIL));`,
		// 4
		`var T = Java.type('server.expeditions.ExpeditionType');
		see(cm.getExpedition(T.HORNTAIL));`,
	)
}

func TestExpeditionsLive(t *testing.T) {
	t.Parallel()
	g := newScriptedMaps(t, `{}`, map[string]string{"npc/9000000.js": expeditionScript()})
	clock := func(seconds int32) string { return le16(int(opcodes.Send_CLOCK)) + "02" + le32(seconds) }
	stopped := le16(int(opcodes.Send_STOP_CLOCK)) + "00"
	notice := func(message string) string {
		return le16(int(opcodes.Send_SERVERMESSAGE)) + "06" + mapleString("[Expedition] "+message)
	}
	expect := func(what, got string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: want %s in%s", what, w, got)
			}
		}
	}

	g.evan.send(click(firstObjectID))
	expect("the captain", received(g.evan), clock(300),
		notice("You have become the expedition captain. Gather enough people for your team then talk to the NPC to start."),
		sayNext(keeperNPC, "null 0 -1 true false true Evan true 6 1"))
	expect("the map", received(g.spouse), notice("Evan has been declared the expedition captain. Please register for the expedition."))

	g.spouse.send(click(firstObjectID))
	got := received(g.spouse)
	expect("who joins", got, notice("Spouse has joined the expedition!"),
		sayNext(keeperNPC, "false You have registered for the expedition successfully! true false"),
		le16(int(opcodes.Send_CLOCK))+"02")
	expect("the captain hears", received(g.evan), notice("Spouse has joined the expedition!"))

	g.evan.send(answerNPC(0, 1))
	expect("start", received(g.evan), stopped, notice("The expedition has started! Good luck, brave heroes!"),
		sayNext(keeperNPC, "Evan, Spouse,  2 null 1 true 1"))
	expect("start, for the other", received(g.spouse), stopped, notice("The expedition has started! Good luck, brave heroes!"))

	g.evan.send(answerNPC(0, 1))
	expect("ending", received(g.evan), stopped, sayNext(keeperNPC, "1 null"))
	expect("banned", received(g.spouse), stopped, notice("You have been banned from this expedition."))

	g.evan.send(answerNPC(0, 1))
	expect("another", received(g.evan), clock(300), sayNext(keeperNPC, "0"))
	g.spouse.receiveAll(quietPeriod)
	// the first one's does nothing any more
	if n := g.later.ring(expeditionMinutes); n != 2 {
		t.Fatalf("%d registrations to end", n)
	}
	gone := notice("The time limit has been reached. Expedition has been disbanded.")
	expect("too late", received(g.spouse), gone)
	expect("too late, the captain", received(g.evan), gone, stopped)
	g.evan.send(answerNPC(0, 1))
	expect("it is gone", received(g.evan), sayNext(keeperNPC, "null"))
}

func TestExpeditionEventLive(t *testing.T) {
	t.Parallel()
	g := newScriptedMaps(t, `{}`, map[string]string{
		"npc/9000000.js": steps(
			`var T = Java.type('server.expeditions.ExpeditionType');
			cm.createExpedition(T.ZAKUM);
			see(cm.getEventManager("Raid").startInstance(cm.getExpedition(T.ZAKUM)));
			see(cm.getExpedition(T.ZAKUM).isInProgress()); see(cm.getPlayer().getEventInstance().getName());
			cm.getPlayer().getEventInstance().setEventCleared(); see(cm.getExpedition(T.ZAKUM));`,
		),
		"event/Raid.js": `function init() {}
			function setup(channel) { return em.newInstance("Raid" + channel); }
			function afterSetup(eim) {}
			function playerEntry(eim, player) {}
			function playerUnregistered(eim, player) {}
			function playerExit(eim, player) {}
			function dispose(eim) {}
			function cancelSchedule() {}`,
	})
	g.evan.send(click(firstObjectID))
	got := received(g.evan)
	if want := sayNext(keeperNPC, "true true Raid1 null"); !strings.Contains(got, want) {
		t.Errorf("want %s in%s", want, got)
	}
}
