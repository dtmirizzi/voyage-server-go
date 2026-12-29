package script

import (
	"testing"
)

// TestMethods runs one statement at a time as an NPC script and checks all it does.
func TestMethods(t *testing.T) {
	fieldEffect := func(mode, path string) string { return "8a00" + mode + str(path) }
	for src, want := range map[string][]string{
		`cm.sendNext("a")`:                 {"300104010000000000" + "0100" + "61" + "0001"},
		`cm.sendPrev("a", 2)`:              {"300104010000000002" + "0100" + "61" + "0100"},
		`cm.sendYesNo("a", 1)`:             {"300104010000000101" + "0100" + "61"},
		`cm.sendAcceptDecline("a")`:        {"300104010000000c00" + "0100" + "61"},
		`cm.sendStyle("a", [30, 31])`:      {"300104010000000700" + "0100" + "61" + "02" + "1e0000001f000000"},
		`cm.sendGetNumber("a", 1, 2, 256)`: {"300104010000000300" + "0100" + "61" + "010000000200000000010000"},
		`cm.sendGetText("a")`:              {"300104010000000200" + "0100" + "61" + "0000" + "00000000"},
		`cm.sendDimensionalMirror("a")`:    {"300104" + "667b8900" + "0e00" + "00000000" + "0100" + "61"},
		`cm.npcTalk(2, "a")`:               {"300104020000000000" + "0100" + "61" + "0000"},

		`cm.playerMessage(3, "a")`:        {"440003" + "010061" + "ff00"},
		`cm.playerMessage(4, "a")`:        {"44000401" + "010061"},
		`cm.playerMessage(4, "")`:         {"44000400"},
		`cm.playerMessage(6, "a")`:        {"440006" + "010061" + "00000000"},
		`cm.getPlayer().dropMessage("a")`: {"440000" + "010061"},
		`cm.mapMessage(5, "a")`:           {"map 440005" + "010061"},

		`cm.showEffect("a")`:              {"map " + fieldEffect("03", "a")},
		`cm.mapEffect("a")`:               {fieldEffect("03", "a")},
		`cm.mapSound("a")`:                {fieldEffect("04", "a")},
		`cm.playSound("a")`:               {"map " + fieldEffect("04", "a")},
		`cm.changeMusic("a")`:             {"map " + fieldEffect("06", "a")},
		`cm.environmentChange("a", 2)`:    {"map " + fieldEffect("02", "a")},
		`cm.mapClock(10)`:                 {"map 9300" + "02" + "0a000000"},
		`cm.showIntro("a")`:               {"ce0012" + "010061"},
		`cm.showInfo("a")`:                {"ce0017" + "010061" + "01000000", enable},
		`cm.displayGuide(2)`:              {"ce0017" + str("UI/tutorial.img/2") + "01000000"},
		`cm.showInstruction("a", 0, 0)`:   {"d600" + "010061" + "2800" + "0500" + "01", enable},
		`cm.showInstruction("aaaaa",0,9)`: {"d600" + str("aaaaa") + "3200" + "0900" + "01", enable},
		`cm.showInfoText("a")`:            {"270009" + "010061"},
		`cm.earnTitle("a")`:               {"7a00" + "010061"},
		`cm.disableMinimap()`:             {"90001c00"},
		`cm.openUI(7)`:                    {"dc0007"},
		`cm.lockUI()`:                     {"de0001", "dd0001"},
		`cm.unlockUI()`:                   {"de0000", "dd0000"},
		`cm.spawnGuide()`:                 {"df0001"},
		`cm.removeGuide()`:                {"df0000"},
		`cm.talkGuide("a")`:               {"e00000" + "010061" + "c8000000a00f0000"},
		`cm.goDojoUp()`:                   {"cf000006"},
		`cm.enableActions()`:              {enable},
		`cm.updateAreaInfo(22013, "a")`:   {`area 22013 "a"`, enable},

		`cm.warp(1)`:                     {"warp 1"},
		`cm.warp(1, 2)`:                  {"warp 1 2"},
		`cm.warp(1, "in00")`:             {`warp 1 "in00"`},
		`cm.warpMap(1)`:                  {"warp all 1"},
		`cm.gainMeso(-1000 / 10)`:        {"meso -100"},
		`cm.gainMeso(-2.5)`:              {"meso -2"},
		`cm.gainExp(5)`:                  {"exp 5"},
		`cm.gainFame(-1)`:                {"fame -1"},
		`cm.setQuestProgress(1,2)`:       {`progress 1/0 "2"`},
		`cm.setQuestProgress(1, 2, "x")`: {`progress 1/2 "x"`},
		`cm.completeQuest(5)`:            {"complete quest 5 npc 1"},

		`cm.gainItem(4000000)`:                      {"add 4000000 x1 false -1", itemGain(4000000, 1)},
		`cm.gainItem(4000000, false)`:               {"add 4000000 x1 false -1"},
		`cm.gainItem(4000000, 3, true, true, 1000)`: {"add 4000000 x3 true 1000", itemGain(4000000, 3)},
		`cm.gainItem(2000000, -2)`:                  {"remove 2000000 x2", itemGain(2000000, -2)},
		`cm.removeAll(1000000)`: {"remove 1000000 x2", itemGain(1000000, -2),
			"unequip 1000000 x1", itemGain(1000000, -1)},
		`cm.removeAll(4000000)`: nil,
	} {
		t.Run(src, func(t *testing.T) {
			g := newGame(t, inline(t, map[string]string{"npc/1.js": "function start() { " + src + "; }"}))
			g.items[1000000], g.equipped[1000000] = 2, 1
			if !g.m.StartNPC(g.c, 1, -1, "") {
				t.Fatal(g.log.String())
			}
			g.expect(want...)
		})
	}
}

func TestQueries(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{"npc/1.js": `function start() {}
		function action() { [
			cm.getNpc() === 1, cm.getJobId() === 0, cm.getLevel() === 30, cm.getName() === "Tester",
			cm.getGender() === 1, cm.getMapId() === 104000000, cm.getMeso() === 50,
			cm.getPlayer().getMeso() === 50, cm.getChar().getId() === 7, cm.getPlayerCount(1) === 4,
			cm.haveItem(4000000), cm.haveItem(4000000, 2), !cm.hasItem(4000000, 3), !cm.hasItem(1),
			cm.itemQuantity(4000000) === 2, cm.getItemQuantity(1000000) === 0,
			!cm.haveItemWithId(1000000), cm.haveItemWithId(1000000, true),
			cm.canHold(1), cm.canHold(1, 2), cm.canHold(1, 2, 3, 4), cm.canHoldAll([1, 2]), !cm.canHoldAll([1], []),
			cm.isQuestStarted(5), cm.isQuestActive(5), !cm.isQuestCompleted(5), cm.getQuestStatus(5) === 1,
			cm.getQuestProgress(5) === "012", cm.getQuestProgressInt(5) === 12, !cm.isLeader(),
			!cm.containsAreaInfo(1, "a"), cm.getText() === null, cm.getScriptName() === null,
			cm.getCurrentTime() === 1000000,
			cm.numberWithCommas(-1234567) === "-1,234,567", cm.numberWithCommas(123) === "123",
			cm.getFirstJobStatRequirement(1) === "STR 35", cm.getFirstJobStatRequirement(9) === null,
		].forEach(function (ok, n) { if (ok !== true) throw new Error("check " + n); });
		cm.sendOk("fine"); }`}))
	g.meso = 50
	g.items[4000000], g.equipped[1000000] = 2, 1
	g.quests[5], g.progress = QuestStarted, "012"
	g.m.StartNPC(g.c, 1, -1, "")
	g.m.NPCAction(g.c, 1, 0, -1)
	g.expect(say(1, "fine"))
}

func TestGetText(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{"npc/1.js": `
		function start() { cm.sendGetText("?"); } function action() { cm.sendOk(cm.getText()); }`}))
	g.m.StartNPC(g.c, 1, -1, "")
	g.events = nil
	g.m.NPCConversation(g.c).SetGetText("hello")
	g.m.NPCAction(g.c, 1, 2, -1)
	g.expect(say(1, "hello"))
}

func TestFullInventory(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{"npc/1.js": `function start() { cm.gainItem(4000000, 1); }`}))
	g.full = true
	g.m.StartNPC(g.c, 1, -1, "")
	g.expect(notice("01", "Your inventory is full. Please remove an item from your ETC inventory."))
}

func TestQuestNoRecord(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{"npc/1.js": `function start() {
			cm.getQuestNoRecord(5);
			cm.dispose();
		}`}))
	g.m.StartNPC(g.c, 1, -1, "")
}

func TestResetQuestProgress(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{"npc/1.js": `function start() {
			cm.resetAllQuestProgress(5);
			cm.resetQuestProgress(5, 0);
			cm.dispose();
		}`}))
	g.m.StartNPC(g.c, 1, -1, "")
	// Clear the dispose events, check only the progress notes.
	events := g.events
	foundResetAll, foundResetProgress := false, false
	for _, e := range events {
		if e == "resetAll 5" {
			foundResetAll = true
		}
		if e == "resetProgress 5/0" {
			foundResetProgress = true
		}
	}
	if !foundResetAll || !foundResetProgress {
		t.Errorf("missing expected events in %v", events)
	}
}

func TestCpqCalcAvgLvl(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{"npc/1.js": `function start() {
			var avg = cm.cpqCalcAvgLvl(104000000);
			cm.sendOk("avg " + avg);
		}`}))
	here := g.where(g.mapID)
	here.players = []*Client{g.c}
	g.m.StartNPC(g.c, 1, -1, "")
	// Player is alone on map 104000000 at level 30.
	g.expect(say(1, "avg 30"))
}

// A ported method that a list of missing ones names too would be lost.
func TestNotPortedListsAreDisjoint(t *testing.T) {
	g := newGame(t, Loader{})
	base := (&interaction{manager: g.m, client: g.c}).methods()
	for _, name := range append(append([]string{}, conversationNotPorted...), portalNotPorted...) {
		if _, ok := base[name]; ok {
			t.Errorf("%s is already a method of all scripts", name)
		}
	}
}
