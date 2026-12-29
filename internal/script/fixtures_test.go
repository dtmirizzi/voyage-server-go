package script

import (
	"testing"
)

// The texts of scripts/npc/1002000.js.
const (
	phil        = 1002000
	philHello   = "Do you wanna head over to some other town? With a little money involved, I can make it happen. It's a tad expensive, but I run a special 90% discount for beginners."
	philStay    = "There's a lot to see in this town, too. Let me know if you want to go somewhere else."
	philMenu    = "It's understandable that you may be confused about this place if this is your first time around. If you got any questions about this place, fire away.\r\n#L0##bWhat kind of towns are here in Victoria Island?#l\r\n#L1#Please take me somewhere else.#k#l"
	philTowns   = "There are 7 big towns here in Victoria Island. Which of those do you want to know more of?#b\r\n#L0##m104000000##l\r\n#L1##m102000000##l\r\n#L2##m101000000##l\r\n#L3##m100000000##l\r\n#L4##m103000000##l\r\n#L5##m120000000##l\r\n#L6##m105040300##l"
	philPerion1 = "Alright I'll explain to you more about #bPerion#k. It's a warrior-town located at the northern-most part of Victoria Island, surrounded by rocky mountains. With an unfriendly atmosphere, only the strong survives there."
	philPerion2 = "Around the highland you'll find a really skinny tree, a wild hog running around the place, and monkeys that live all over the island. There's also a deep valley, and when you go deep into it, you'll find a humongous dragon with the power to match his size. Better go in there very carefully, or don't go at all."
	philPerion3 = "If you want to be a #bWarrior#k then find #rDances with Balrog#k, the chief of Perion. If you're level 10 or higher, along with a good STR level, he may make you a warrior after all. If not, better keep training yourself until you reach that level."
	philPrices  = "Oh you aren't a beginner, huh? Then I'm afraid I may have to charge you full price. Where would you like to go?#b\r\n#L0##m102000000# (1000 mesos)#l\r\n#L1##m100000000# (1000 mesos)#l\r\n#L2##m101000000# (800 mesos)#l\r\n#L3##m103000000# (1000 mesos)#l\r\n#L4##m120000000# (800 mesos)#l"
	philCheap   = "There's a special 90% discount for all beginners. Alright, where would you want to go?#b\r\n#L0##m102000000# (100 mesos)#l\r\n#L1##m100000000# (100 mesos)#l\r\n#L2##m101000000# (80 mesos)#l\r\n#L3##m103000000# (100 mesos)#l\r\n#L4##m120000000# (80 mesos)#l"
	philPoor    = "You don't have enough mesos. With your abilities, you should have more than that!"
)

func philConfirm(town, price string) string {
	return yesNo(phil, "I guess you don't need to be here. Do you really want to move to #b#m"+town+"##k? Well it'll cost you #b"+price+" mesos#k. What do you think?")
}

func startPhil(t *testing.T) *game {
	t.Helper()
	g := newGame(t, fixtures())
	if !g.m.StartNPC(g.c, phil, -1, "") {
		t.Fatal("the script did not start")
	}
	g.expect(next(phil, philHello))
	return g
}

func TestNPCFixtureTaxi(t *testing.T) {
	for _, test := range []struct {
		name           string
		job, meso      int32
		menu, price    string
		cost, mesoLeft int32
	}{
		{"beginner", 0, 100, philCheap, "80", 80, 20},
		{"warrior", 100, 1000, philPrices, "800", 800, 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			g := startPhil(t)
			g.job, g.meso = test.job, test.meso
			g.m.NPCAction(g.c, 1, 0, -1) // Next
			g.expect(simple(phil, philMenu))
			g.m.NPCAction(g.c, 1, 4, 1) // Please take me somewhere else
			g.expect(simple(phil, test.menu))
			g.m.NPCAction(g.c, 1, 4, 2) // Ellinia
			g.expect(philConfirm("101000000", test.price))
			g.m.NPCAction(g.c, 1, 1, -1) // Yes
			g.expect(seq("meso -"+test.price, "warp 101000000", npcEnd, enable)...)
			if g.meso != test.mesoLeft || g.m.NPCConversation(g.c) != nil {
				t.Fatalf("meso = %d, conversation = %v", g.meso, g.m.NPCConversation(g.c))
			}
			g.m.NPCAction(g.c, 1, 0, -1) // nobody is talking any more
			g.expect()
		})
	}
}

func TestNPCFixtureTooPoor(t *testing.T) {
	g := startPhil(t)
	g.job, g.meso = 100, 799
	g.m.NPCAction(g.c, 1, 0, -1)
	g.m.NPCAction(g.c, 1, 4, 1)
	g.m.NPCAction(g.c, 1, 4, 2)
	g.events = nil
	g.m.NPCAction(g.c, 1, 1, -1)
	g.expect(seq(next(phil, philPoor), npcEnd, enable)...)
}

func TestNPCFixtureTownInfo(t *testing.T) {
	g := startPhil(t)
	g.m.NPCAction(g.c, 1, 0, -1)
	g.expect(simple(phil, philMenu))
	g.m.NPCAction(g.c, 1, 4, 0) // What kind of towns
	g.expect(simple(phil, philTowns))
	g.m.NPCAction(g.c, 1, 4, 1) // Perion
	g.expect(next(phil, philPerion1))
	g.m.NPCAction(g.c, 1, 0, -1) // Next
	g.expect(nextPrev(phil, philPerion2))
	g.m.NPCAction(g.c, 0, 0, -1) // Prev
	g.expect(next(phil, philPerion1))
	g.m.NPCAction(g.c, 1, 0, -1)
	g.expect(nextPrev(phil, philPerion2))
	g.m.NPCAction(g.c, 1, 0, -1)
	g.expect(nextPrev(phil, philPerion3))
	g.m.NPCAction(g.c, 1, 0, -1) // past the last page
	g.expect(seq(npcEnd, enable)...)
}

func TestNPCFixtureEndChat(t *testing.T) {
	g := startPhil(t)
	g.m.NPCAction(g.c, -1, 0, -1)
	g.expect(seq(npcEnd, enable)...)

	g = startPhil(t)
	g.meso = 100
	g.m.NPCAction(g.c, 1, 0, -1)
	g.m.NPCAction(g.c, 1, 4, 1)
	g.m.NPCAction(g.c, 1, 4, 0)
	g.events = nil
	g.m.NPCAction(g.c, 0, 1, -1) // No
	g.expect(seq(next(phil, philStay), npcEnd, enable)...)
}

func TestQuestFixture(t *testing.T) {
	const npc = 1101002
	text := "Not long ago, we received a distress signal of #bAdvanced Knight #p1103000##k, currently stationed somewhere in #rEl Nath#k. His Your job is to find him, first go talk to #b#p1101002##k and receive further instructions on your mission."
	g := newGame(t, fixtures())
	g.m.StartQuest(g.c, 20400, npc)
	g.expect(next(npc, text))
	if qm := g.m.QuestConversation(g.c); qm == nil || !qm.IsStart() || qm.Quest() != 20400 {
		t.Fatalf("quest conversation = %+v", qm)
	}
	g.m.StartQuest(g.c, 20400, npc) // ignored: one is open
	g.expect()
	g.m.StartQuestAction(g.c, 1, 0, -1)
	g.expect(seq("complete quest 20400 npc 1101002", questEnd)...)
	if g.m.QuestConversation(g.c) != nil {
		t.Fatal("still open")
	}

	g.m.StartQuest(g.c, 20400, npc)
	g.expect(next(npc, text))
	g.m.StartQuestAction(g.c, -1, 0, -1)
	g.expect(questEnd...)
}

func TestPortalFixtures(t *testing.T) {
	enter := func(g *game, script string, want bool) {
		t.Helper()
		if got := g.m.EnterPortal(g.c, Portal{ScriptName: script}); got != want {
			t.Errorf("%s = %v, want %v (%s)", script, got, want, g.log.String())
		}
	}

	g := newGame(t, fixtures())
	enter(g, "tutorMinimap", true)
	// guideHint: TALK_GUIDE (0xE0), 1, hint, 7000
	g.expect("e000"+"01"+"01000000"+"581b0000", "block tutorMinimap")

	enter(g, "babyPigOut", true)
	g.expect(notice("05", "Please rescue the baby pig!"))
	g.quests[22015] = QuestCompleted
	enter(g, "babyPigOut", true)
	g.expect(portalSound, "warp 100030300 2")

	enter(g, "balog_end", true)
	g.expect("add 4001261 x1 false -1", itemGain(4001261, 1), portalSound, "warp 105100100 0")
	g.full = true
	enter(g, "balog_end", false)
	g.expect(notice("05", "Please make 1 ETC room."))

	enter(g, "missing", false)
	g.expect()
}
