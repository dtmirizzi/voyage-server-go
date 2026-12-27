package script

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const counter = `var status = 0;
	function start() { cm.sendOk("" + status); }
	function action(mode, type, selection) { status++; cm.sendOk(status + "/" + mode + "/" + type + "/" + selection); }`

func say(npc int, text string) string { return talk(npc, "00", "00", text, "0000") }

func TestLookupOrder(t *testing.T) {
	loader := inline(t, map[string]string{"npc/1.js": `var from = "server";`, "npc/2.js": `var from = "server";`})
	loader.CustomsDir = t.TempDir()
	writeFile(t, filepath.Join(loader.CustomsDir, "scripts/npc/1.js"), `var from = "customs";`)
	writeFile(t, filepath.Join(loader.CustomsDir, "outside.js"), `var from = "outside";`)
	writeFile(t, filepath.Join(loader.CustomsDir, "scripts/npc/2.js/file"), ``) // a folder is no script

	for path, want := range map[string]string{"npc/1.js": "customs", "npc/2.js": "server"} {
		rt, err := loader.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := rt.Get("from"); got != want {
			t.Errorf("%s from %v, want %s", path, got, want)
		}
	}
	for _, path := range []string{"npc/3.js", "../outside.js"} {
		if file := loader.File(path); file != "" {
			t.Errorf("%s found at %s", path, file)
		}
	}
	loader.CustomsDir = ""
	if rt, err := loader.Load("npc/1.js"); err != nil || rt.Get("from") != "server" {
		t.Errorf("without customs: %v", err)
	}
}

func TestContextLivesAsLongAsTheConversation(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{"npc/1.js": counter}))
	other := &Client{Player: g, Sink: g}

	g.m.StartNPC(g.c, 1, -1, "")
	g.expect(say(1, "0"))
	g.m.NPCAction(g.c, 1, 0, -1)
	g.expect(say(1, "1/1/0/-1"))
	g.m.NPCAction(g.c, -1, 4, 9)
	g.expect(say(1, "2/-1/4/9"))

	// Each player has their own globals.
	g.m.StartNPC(other, 1, -1, "")
	g.expect(say(1, "0"))
	g.m.NPCAction(g.c, 1, 0, 0)
	g.expect(say(1, "3/1/0/0"))
	g.m.NPCAction(other, 1, 0, 0)
	g.expect(say(1, "1/1/0/0"))

	// A new click ends the conversation and starts the script over.
	g.m.StartNPC(g.c, 1, -1, "")
	g.expect(seq(npcEnd, say(1, "0"))...)
	g.m.DisposeNPC(g.c)
	g.expect(npcEnd...)
	g.m.StartNPC(g.c, 1, -1, "")
	g.expect(say(1, "0"))
}

// The file that Java resets on dispose is not the one that ran here. The script must start
// over all the same: see the comment on Manager.
func TestFallbackScriptsStartOver(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{
		"npc/1.js":            counter,
		"quest/medalQuest.js": `var n = 0; function start(mode, type, selection) { qm.sendOk("" + n++); }`,
	}))
	for range 2 {
		g.m.StartNPC(g.c, 1, -1, "noSuchFile")
		g.m.NPCAction(g.c, 1, 0, 0)
		g.expect(say(1, "0"), say(1, "1/1/0/0"))
		g.m.DisposeNPC(g.c)
		g.expect(npcEnd...)
	}
	g.medal = true
	for range 2 {
		g.m.StartQuest(g.c, 29900, 5)
		g.m.StartQuestAction(g.c, 1, 0, -1)
		g.expect(say(5, "0"), say(5, "1"))
		g.m.DisposeQuest(g.c)
		g.expect(questEnd...)
	}
}

func TestClickDelay(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{"npc/1.js": counter}))
	g.m.StartNPC(g.c, 1, -1, "")
	g.events = nil
	g.clock = g.clock.Add(500 * time.Millisecond)
	if !g.m.StartNPC(g.c, 1, -1, "") {
		t.Error("a click that comes too early returned false")
	}
	g.expect(seq(npcEnd, enable)...)
	g.m.StartNPC(g.c, 1, -1, "")
	g.events = nil
	g.m.Close(g.c) // clears the delay
	g.m.StartNPC(g.c, 1, -1, "")
	g.expect(seq(npcEnd, say(1, "0"))...)
}

func TestNPCScriptChoice(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{
		"npc/1.js":      `function start() { (typeof im === "undefined" ? cm : im).sendOk("npc " + (typeof im)); }`,
		"npc/named.js":  `function start() { cm.sendOk(cm.getScriptName() + cm.getNpcObjectId()); }`,
		"item/box.js":   `function start() { im.sendOk("item " + im.isItemScript()); }`,
		"npc/broken.js": `function start( {`,
		"npc/2.js":      `function start() { cm.sendOk("before"); nope(); }`,
		"npc/3.js":      `function start() { cm.sendOk("hi"); } function action() { cm.getPyramid(); }`,
		"npc/4.js":      `var x = 1;`,
	}))
	g.m.StartNPC(g.c, 1, 55, "named")
	g.expect(say(1, "named55"))
	g.m.Close(g.c)
	g.events = nil
	g.m.StartItem(g.c, 1, "box")
	g.expect(say(1, "item true"))
	g.m.Close(g.c)
	g.events = nil
	g.m.StartItem(g.c, 1, "missing")
	g.expect(say(1, "npc object"))
	if g.m.NPCConversation(g.c).itemScript {
		t.Error("still an item script after falling back to the NPC's")
	}
	g.m.Close(g.c)
	g.events = nil

	g.m.StartNPC(g.c, 1, -1, "broken")
	g.expect(say(1, "npc undefined"))
	g.m.Close(g.c)
	g.events = nil

	if g.m.StartNPC(g.c, 99, -1, "") {
		t.Error("an NPC without a script started")
	}
	g.expect(npcEnd...)
	if g.m.StartNPC(g.c, 2, -1, "") {
		t.Error("a script that threw returned true")
	}
	g.expect(seq(say(2, "before"), npcEnd)...)

	g.m.StartNPC(g.c, 3, -1, "")
	g.m.NPCAction(g.c, 1, 0, 0)
	g.expect(seq(say(3, "hi"), npcEnd)...)
	if !strings.Contains(g.log.String(), "getPyramid: panic: this method is not ported yet") {
		t.Errorf("log = %s", g.log.String())
	}
	if !g.m.StartNPC(g.c, 4, -1, "") || g.m.NPCConversation(g.c) == nil {
		t.Error("a script without start did not stay open")
	}
}

func TestQuestEnd(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{"quest/7.js": `
		function end(mode, type, selection) {
			qm.gainExp(5); qm.gainMeso(10); qm.gainMeso(-10); qm.gainMeso(2.9);
			qm.completeQuest(); qm.startQuest(8); qm.forceStartQuest(9, 1);
			qm.sendStyle("x", []);
		}
		function raiseOpen() { qm.sendOk("open " + qm.isStart() + qm.getQuest()); }`}))
	g.m.EndQuest(g.c, 7, 3) // not started
	g.expect()
	g.quests[7] = QuestStarted
	g.m.EndQuest(g.c, 7, 3) // the NPC is elsewhere
	g.expect()
	g.npcOnMap = true
	g.m.EndQuest(g.c, 7, 3)
	g.expect(seq("exp 50", "meso 30", "meso -10", "meso 2",
		"complete quest 7 npc 3", "start quest 8 npc 3", "start quest 9 npc 1",
		say(3, "Sorry, there are no options of cosmetics available for you here at the moment."), questEnd)...)

	g.m.RaiseOpen(g.c, 7, 3)
	g.expect(say(3, "open true7"))
	g.m.Close(g.c)
	g.expect(questEnd...)

	g.m.StartQuest(g.c, 7, 3) // has no start function
	g.expect(questEnd...)
	g.m.StartQuest(g.c, 1234, 3) // has no script
	g.expect(questEnd...)
	g.unscripted = true
	g.m.StartQuest(g.c, 7, 3)
	g.expect(questEnd...)
}

func TestPortalScripts(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{
		"portal/count.js":   `var n = 0; function enter(pi) { n++; pi.message("" + n); return true; }`,
		"portal/nothing.js": `function enter(pi) { pi.unblockPortal(); }`,
		"portal/throws.js":  `function enter(pi) { throw 1; }`,
		"portal/empty.js":   ``,
		"portal/chat.js": `function enter(pi) {
			pi.openNpc(1); pi.openNpc(1, null); pi.forceCompleteQuest(5);
			pi.getPlayer().saveLocation("MIRROR");
			return pi.getPortal().getId() == 3; }`,
		"npc/1.js": counter,
	}))
	enter := func(name string) bool { return g.m.EnterPortal(g.c, Portal{ID: 3, ScriptName: name}) }

	// All players share the runtime of a portal, until it is reloaded.
	enter("count")
	g.m.EnterPortal(&Client{Player: g, Sink: g}, Portal{ScriptName: "count"})
	g.m.ReloadPortals()
	enter("count")
	g.expect(notice("05", "1"), notice("05", "2"), notice("05", "1"))

	for _, name := range []string{"nothing", "throws", "empty"} {
		if enter(name) {
			t.Errorf("%s returned true", name)
		}
	}
	g.expect("unblock nothing")

	if !enter("chat") {
		t.Errorf("chat returned false: %s", g.log.String())
	}
	g.expect(say(1, "0"), "complete quest 5 npc 9010000", "save MIRROR")
}

func TestConcurrentPlayers(t *testing.T) {
	loader := inline(t, map[string]string{
		"npc/1.js":     counter,
		"portal/p.js":  `var n = 0; function enter(pi) { n++; return true; }`,
		"quest/1.js":   `function start() { qm.sendOk("x"); }`,
		"npc/chain.js": `function start() { cm.dispose(); cm.openNpc(1); }`,
	})
	m := newGame(t, loader).m
	m.now = time.Now
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			g := newGame(t, loader)
			c := &Client{Player: g, Sink: g}
			for range 5 {
				m.StartNPC(c, 1, -1, "chain")
				m.NPCAction(c, 1, 0, -1)
				m.StartQuest(c, 1, 1)
				if !m.EnterPortal(c, Portal{ScriptName: "p"}) {
					t.Error("portal failed")
				}
				m.Close(c)
			}
		})
	}
	wg.Wait()
	if n := m.portalRuntime("p").Get("n"); n != int64(40) {
		t.Errorf("portal ran %v times, want 40", n)
	}
}
