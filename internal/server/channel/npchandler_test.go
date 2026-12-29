package channel

import (
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

const (
	phil    = 1002000 // the taxi of Lith Harbor
	maria   = 12101   // tells about Maple Island
	guide   = 1101008 // Mimo, who explains the game
	oddball = 7       // runs a script that a test wrote

	evanMap = 130020000

	enabled = "1f000100000000" // enableActions
)

// npcMaps puts the same NPCs on every map of testMaps.
type npcMaps struct{ list []mapNPC }

type mapWithNPCs struct {
	MapHandle
	list []mapNPC
}

func (m mapWithNPCs) npcs() []mapNPC { return m.list }

func (n npcMaps) Map(id int32) (MapHandle, error) {
	m, err := testMaps.Map(id)
	if m == nil || err != nil {
		return nil, err
	}
	return mapWithNPCs{m, n.list}, nil
}

// oidOf is the object id of an NPC on the maps of npcServer.
func oidOf(npc int32) int32 { return 500 + npc }

// npcServer runs a server whose NPCs talk with the scripts in dir.
func npcServer(t *testing.T, dir string, store Store, change func(*Server)) *testServer {
	t.Helper()
	var maps npcMaps
	for _, id := range []int32{phil, maria, guide, oddball, npcDuey, npcGachaponMin, 8} {
		maps.list = append(maps.list, mapNPC{oid: oidOf(id), id: id})
	}
	names, err := data.Parse([]byte(`{"8": {"name": "Henesys Maple TV"}}`), "Npc.img")
	if err != nil {
		t.Fatal(err)
	}
	game := &NPCs{
		GameData: fakeData{},
		scripts:  script.NewManager(script.Loader{ScriptsDir: dir}, noQuestScripts{}, discard),
		names:    func() *data.Node { return names },
		book:     testBook(t),
	}
	return startServer(t, store, maps, game, change)
}

const fixtures = "testdata/scripts" // copies of the Java server's

// writeScripts makes a scripts folder of files given by path.
func writeScripts(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for path, src := range files {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// click is NPC_TALK as the web client writes it: the object and where the player is.
func click(oid int32) *packet.Writer {
	w := request(opcodes.Recv_NPC_TALK)
	w.WriteInt(oid)
	w.WritePos(packet.Point{X: 1, Y: 2})
	return w
}

func answerNPC(kind, mode int) *packet.Writer {
	w := request(opcodes.Recv_NPC_TALK_MORE)
	w.WriteByteInt(kind)
	w.WriteByteInt(mode)
	return w
}

func chooseNPC(kind, mode int, selection int32) *packet.Writer {
	w := answerNPC(kind, mode)
	w.WriteInt(selection)
	return w
}

func textNPC(mode int, text string) *packet.Writer {
	w := answerNPC(answerText, mode)
	w.WriteMapleString(text)
	return w
}

// The packets below are spelled out from tools/PacketCreator.java.

func le32(n int32) string {
	return hex.EncodeToString(binary.LittleEndian.AppendUint32(nil, uint32(n)))
}

func mapleString(s string) string {
	return hex.EncodeToString(binary.LittleEndian.AppendUint16(nil, uint16(len(s)))) + hex.EncodeToString([]byte(s))
}

// dialog is getNPCTalk: NPC_TALK (0x130), 4, npc, type, speaker, text, buttons.
func dialog(npc int32, kind, text, buttons string) string {
	return "300104" + le32(npc) + kind + "00" + mapleString(text) + buttons
}

func sayOK(npc int32, text string) string       { return dialog(npc, "00", text, "0000") }
func sayNext(npc int32, text string) string     { return dialog(npc, "00", text, "0001") }
func sayPrev(npc int32, text string) string     { return dialog(npc, "00", text, "0100") }
func sayNextPrev(npc int32, text string) string { return dialog(npc, "00", text, "0101") }
func yesNo(npc int32, text string) string       { return dialog(npc, "01", text, "") }
func menu(npc int32, text string) string        { return dialog(npc, "04", text, "") }

func pinkText(s string) string { return "440005" + mapleString(s) }

// talking reports whether a conversation with an NPC is open.
func (ts *testServer) talking(c *script.Client) bool {
	return ts.data.(*NPCs).scripts.NPCConversation(c) != nil
}

const (
	philHello  = "Do you wanna head over to some other town? With a little money involved, I can make it happen. It's a tad expensive, but I run a special 90% discount for beginners."
	philMenu   = "It's understandable that you may be confused about this place if this is your first time around. If you got any questions about this place, fire away.\r\n#L0##bWhat kind of towns are here in Victoria Island?#l\r\n#L1#Please take me somewhere else.#k#l"
	philPrices = "Oh you aren't a beginner, huh? Then I'm afraid I may have to charge you full price. Where would you like to go?#b\r\n#L0##m102000000# (1000 mesos)#l\r\n#L1##m100000000# (1000 mesos)#l\r\n#L2##m101000000# (800 mesos)#l\r\n#L3##m103000000# (1000 mesos)#l\r\n#L4##m120000000# (800 mesos)#l"
	philSure   = "I guess you don't need to be here. Do you really want to move to #b#m101000000##k? Well it'll cost you #b800 mesos#k. What do you think?"
	philStay   = "There's a lot to see in this town, too. Let me know if you want to go somewhere else."
	philPoor   = "You don't have enough mesos. With your abilities, you should have more than that!"

	maria1 = "This is the town called #bAmherst#k, located at the northeast part of the Maple Island. You know that Maple Island is for beginners, right? I'm glad there are only weak monsters around this place."
	maria2 = "If you want to get stronger, then go to #bSouthperry#k where there's a harbor. Ride on the gigantic ship and head to the place called #bVictoria Island#k. It's incomparable in size compared to this tiny island."
	maria3 = "At the Victoria Island, you can choose your job. Is it called #bPerion#k...? I heard there's a bare, desolate town where warriors live. A highland...what kind of a place would that be?"

	guideMenu = "Wait! You'll figure the stuff out by the time you reach Lv. 10 anyway, but if you absolutely want to prepare beforehand, you may view the following information.\r\n\r\n Tell me, what would you like to know?\r\n#b#L0#About you#l\r\n#L1#Mini Map#l\r\n#L2#Quest Window#l\r\n#L3#Inventory#l\r\n#L4#Regular Attack Hunting#l\r\n#L5#How to Pick Up Items#l\r\n#L6#How to Equip Items#l\r\n#L7#Skill Window#l\r\n#L8#How to Use Quick Slots#l\r\n#L9#How to Break Boxes#l\r\n#L10#How to Sit in a Chair#l\r\n#L11#World Map#l\r\n#L12#Quest Notifications#l\r\n#L13#Enhancing Stats#l\r\n#L14#Who are the Cygnus Knights?#l"
	guideWho  = "I serve under Shinsoo, the guardian of Empress Cygnus. My master, Shinsoo, has ordered me to guide everyone who comes to Maple World to join Cygnus Knights. I will be assisting and following you around until you become a Knight or reach Lv. 11. Please let me know if you have any questions."
	guideRest = "There is no need for you to check this info now. These are basics that you'll pick up as you play. You can always ask me questions that come up after you've reached Lv. 10, so just relax."
)

// The dialogs of three of the Java server's scripts, for Evan, who is no beginner.
func TestNPCScripts(t *testing.T) {
	type exchange struct {
		send *packet.Writer
		want []string
	}
	for _, tt := range []struct {
		name  string
		npc   int32
		meso  int32
		steps []exchange
	}{
		{"taxi, no", phil, 5000, []exchange{
			{click(oidOf(phil)), []string{sayNext(phil, philHello)}},
			{answerNPC(0, 1), []string{menu(phil, philMenu)}},
			{chooseNPC(4, 1, 1), []string{menu(phil, philPrices)}},
			{chooseNPC(4, 1, 2), []string{yesNo(phil, philSure)}},
			{answerNPC(1, 0), []string{sayNext(phil, philStay), enabled}},
			{answerNPC(0, 1), nil}, // it is over
		}},
		{"taxi, too poor", phil, 799, []exchange{
			{click(oidOf(phil)), []string{sayNext(phil, philHello)}},
			{answerNPC(0, 1), []string{menu(phil, philMenu)}},
			{chooseNPC(4, 1, 1), []string{menu(phil, philPrices)}},
			{chooseNPC(4, 1, 2), []string{yesNo(phil, philSure)}},
			{answerNPC(1, 1), []string{sayNext(phil, philPoor), enabled}},
		}},
		{"about Maple Island", maria, 0, []exchange{
			{click(oidOf(maria)), []string{sayNext(maria, maria1)}},
			{answerNPC(0, 1), nil}, // status goes from -1 to 0, for which it says nothing
			{answerNPC(0, 1), []string{sayNextPrev(maria, maria2)}},
			{answerNPC(0, 1), []string{sayPrev(maria, maria3)}},
			{answerNPC(0, 1), []string{enabled}},
		}},
		{"guide, hint", guide, 0, []exchange{
			{click(oidOf(guide)), []string{menu(guide, guideMenu)}},
			// TALK_GUIDE (0xE0), 1, hint, 7000
			{chooseNPC(4, 1, 3), []string{"e00001" + le32(3) + le32(7000), enabled}},
		}},
		{"guide, talk", guide, 0, []exchange{
			{click(oidOf(guide)), []string{menu(guide, guideMenu)}},
			{chooseNPC(4, 1, 0), []string{sayNext(guide, guideWho)}},
			{answerNPC(0, 1), []string{sayNextPrev(guide, guideRest), enabled}},
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := newFakeStore()
			store.players[200] = func() *Player {
				p := seedEvan()
				p.Char.Meso = tt.meso
				return p
			}
			ts := npcServer(t, fixtures, store, nil)
			c, _ := ts.enter(t, 20, 200)
			for _, step := range tt.steps {
				c.send(step.send)
				for _, want := range step.want {
					c.expect(want)
				}
			}
			c.expectSilence()
		})
	}
}

// What a script cannot do yet ends the conversation before anything has changed: the taxi
// must not take the fare and then stay.
func TestNPCScriptThatChangesThePlayer(t *testing.T) {
	ts := npcServer(t, fixtures, newFakeStore(), nil)
	c, _ := ts.enter(t, 20, 200)
	meso := seedEvan().Char.Meso
	c.send(click(oidOf(phil)))
	c.send(answerNPC(0, 1))
	c.send(chooseNPC(4, 1, 1))
	c.send(chooseNPC(4, 1, 2))
	for range 4 {
		c.receive()
	}
	c.send(answerNPC(1, 1))
	c.expect(pinkText("This NPC can't do that yet."))
	c.expect(enabled)
	c.send(answerNPC(1, 1)) // it is over
	c.expectSilence()
	ts.change(t, 200, func(p *Player) {
		if p.Char.Meso != meso || p.Map.ID() != evanMap {
			t.Errorf("%d mesos on map %d", p.Char.Meso, p.Map.ID())
		}
	})
}

func TestNPCTalkAnswers(t *testing.T) {
	dir := writeScripts(t, map[string]string{"npc/7.js": `
		function start() { cm.sendGetText("Name?"); }
		function action(mode, type, selection) {
			cm.sendOk([mode, type, selection, cm.getText()].join("/"));
		}`})
	quiz := request(opcodes.Recv_NPC_TALK_MORE)
	quiz.WriteByteInt(answerQuiz)
	quiz.WriteMapleString("42")
	short := answerNPC(4, 1)
	short.WriteByteInt(200)
	ts := npcServer(t, dir, newFakeStore(), nil)
	c, _ := ts.enter(t, 20, 200)
	c.send(answerNPC(0, 1)) // before any conversation
	c.send(textNPC(1, "x"))
	c.send(answerNPC(answerText, 0))
	c.send(click(oidOf(oddball)))
	c.expect(dialog(oddball, "02", "Name?", "0000"+"00000000"))
	for _, step := range []struct {
		send *packet.Writer
		want string
	}{
		{textNPC(1, "Bob"), "1/2/-1/Bob"},
		{quiz, "1/5/-1/42"},
		{answerNPC(0, -1), "-1/0/-1/42"},
		{chooseNPC(4, 1, 1000), "1/4/1000/42"},
		{short, "1/4/200/42"}, // one unsigned byte
	} {
		c.send(step.send)
		c.expect(sayOK(oddball, step.want))
	}
	c.send(answerNPC(answerText, 0)) // cancel ends it without asking the script
	c.expect(enabled)
	c.send(textNPC(1, "Bob"))
	c.expectSilence()
}

// What scripts read of the player.
func TestNPCScriptReads(t *testing.T) {
	dir := writeScripts(t, map[string]string{"npc/7.js": `
		function start() {
			var p = cm.getPlayer();
			cm.sendOk([p.getId(), p.getName(), p.getGender(), cm.getLevel(), cm.getJobId(), cm.getMeso(), cm.isLeader(),
				cm.getMapId(), cm.getPlayerCount(130020000), cm.getPlayerCount(1)].join(" "));
			cm.sendOk([cm.getItemQuantity(4000000), cm.getItemQuantity(123), cm.haveItem(2000000, 5), cm.haveItem(2000000, 6),
				cm.haveItemWithId(1302000), cm.haveItemWithId(1302000, true)].join(" "));
			cm.sendOk([cm.getQuestStatus(1000), cm.isQuestStarted(1021), cm.getQuestStatus(1), cm.getQuestProgress(1021, 100101),
				cm.getQuestProgress(3250, 7067), cm.getQuestProgress(1), cm.containsAreaInfo(21, "o1="), cm.containsAreaInfo(1, "x")].join(" "));
			cm.playSound("s");
		}`})
	ts := npcServer(t, dir, newFakeStore(), nil)
	admin, _ := ts.enter(t, 1, 1) // on another map
	spouse, _ := ts.enter(t, 21, 210)
	c, _ := ts.enter(t, 20, 200)
	spouse.receiveAll(quietPeriod)
	admin.receiveAll(quietPeriod)
	c.send(click(oidOf(oddball)))
	c.expect(sayOK(oddball, "200 Evan 0 120 2211 987654321 false 130020000 2 0"))
	c.expect(sayOK(oddball, "100 0 true false false true"))
	c.expect(sayOK(oddball, "2 true 0 010 info  true false"))
	sound := "8a00" + "04" + mapleString("s") // FIELD_EFFECT, for everyone on the map
	c.expect(sound)
	spouse.expect(sound)
	admin.expectSilence()
}

func TestNPCClicks(t *testing.T) {
	scripts := map[string]string{
		"npc/7.js":        `function start() { cm.sendOk("hi " + cm.getNpcObjectId()); }`,
		"npc/gachapon.js": `function start() { cm.sendOk("gachapon"); }`,
		"npc/mapleTV.js":  `function start() { cm.sendOk("tv"); }`,
		"npc/1002000.js":  `function start() { nope(); }`,
		"npc/9010009.js":  `function start() { cm.sendOk("not Duey's"); }`,
	}
	dead := func(p *Player) { p.Char.HP = 0 }
	for _, tt := range []struct {
		name   string
		npc    int32
		change func(*Player)
		want   string // "" for silence
	}{
		{"script", oddball, nil, sayOK(oddball, "hi 507")},
		{"gachapon", npcGachaponMin, nil, sayOK(npcGachaponMin, "gachapon")},
		{"Maple TV", 8, nil, sayOK(8, "tv")},
		{"no script", maria, nil, enabled},
		{"script fails", phil, nil, enabled},
		{"Duey", npcDuey, nil, enabled},
		{"dead", oddball, dead, enabled},
		{"not on the map", 999, nil, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ts := npcServer(t, writeScripts(t, scripts), newFakeStore(), nil)
			c, _ := ts.enter(t, 20, 200)
			if tt.change != nil {
				ts.change(t, 200, tt.change)
			}
			c.send(click(oidOf(tt.npc)))
			if tt.want != "" {
				c.expect(tt.want)
			}
			c.expectSilence()
		})
	}
}

func TestNPCClickWhileTalkingAndRightAfter(t *testing.T) {
	dir := writeScripts(t, map[string]string{"npc/7.js": `
		function start() { cm.sendOk("hi"); }
		function action() { cm.dispose(); }`})
	ts := npcServer(t, dir, newFakeStore(), func(srv *Server) { srv.now = time.Now })
	c, _ := ts.enter(t, 20, 200)
	c.send(click(oidOf(oddball)))
	c.expect(sayOK(oddball, "hi"))
	c.send(click(oidOf(oddball))) // one is open
	c.expect(enabled)
	c.send(answerNPC(0, 1))
	c.expect(enabled)
	c.send(click(oidOf(oddball))) // too soon
	c.expect(enabled)
	time.Sleep(npcCooldown + 50*time.Millisecond)
	c.send(click(oidOf(oddball)))
	c.expect(sayOK(oddball, "hi"))
}

// A conversation must not outlive its player.
func TestNPCTalkEndsWithTheConnection(t *testing.T) {
	ts := npcServer(t, fixtures, newFakeStore(), nil)
	c, _ := ts.enter(t, 20, 200)
	c.send(click(oidOf(phil)))
	c.receive()
	var client *script.Client
	ts.change(t, 200, func(p *Player) { client = p.session.npc.client })
	if !ts.talking(client) {
		t.Fatal("not talking")
	}
	_ = c.conn.Close()
	waitFor(t, func() bool { return ts.playerCount() == 0 })
	if ts.talking(client) {
		t.Error("still talking")
	}
}

// noQuestScripts lets no scripted quest start.
type noQuestScripts struct{}

func (noQuestScripts) HasScriptRequirement(int16, bool) bool { return false }
func (noQuestScripts) IsAutoComplete(int16) bool             { return false }
func (noQuestScripts) IsMedalQuest(int16) bool               { return false }

// emptyBook is game data without any quest or item.
func emptyBook() *questBook {
	none := func() *data.Node { return nil }
	return &questBook{
		quest: func(string) *data.Node { return none() },
		item:  func(int32) *data.Node { return none() },
		name:  func(int32) string { return "" },
		skill: func(int32) *data.Node { return none() },
	}
}

// questScripts lets a test open quest conversations.
type questScripts struct{ noQuestScripts }

func (questScripts) HasScriptRequirement(int16, bool) bool { return true }

// The answers go to an open quest conversation. No packet opens one yet, so this works on
// a session without a connection.
func TestNPCTalkMoreOfAQuest(t *testing.T) {
	dir := writeScripts(t, map[string]string{"quest/5.js": `
		function start(mode, type, selection) { qm.sendOk(["start", mode, type, selection, qm.getText()].join("/")); }
		function end(mode, type, selection) { qm.sendOk(["end", mode, type, selection].join("/")); }`})
	game := &NPCs{GameData: fakeData{}, scripts: script.NewManager(script.Loader{ScriptsDir: dir}, questScripts{}, discard), book: emptyBook()}
	srv := New(DefaultConfig(), newFakeStore(), testMaps, game, &Handoff{}, discard)
	s := &session{srv: srv, out: make(chan []byte, 10), log: discard}
	p := NewPlayer(seedEvan().Char)
	p.Map, p.session, s.player = mapWithNPCs{fakeMap{id: 1}, []mapNPC{{id: 9}}}, s, p
	p.Quests = []*Quest{{ID: 5, Status: questStarted}}
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-s.out:
			if hex.EncodeToString(got) != want {
				t.Errorf("\n got %x\nwant %s", got, want)
			}
		default:
			t.Errorf("nothing sent, want %s", want)
		}
	}
	reply := func(w *packet.Writer) {
		r := packet.NewReader(w.Bytes())
		r.ReadShort()
		s.handleNPCTalkMore(r)
	}
	c := s.npcTalk().client

	game.scripts.EndQuest(c, 5, 9)
	expect(sayOK(9, "end/1/0/0"))
	reply(chooseNPC(4, 1, 3))
	expect(sayOK(9, "end/1/4/3"))
	game.scripts.Close(c) // also lets the next one start at once

	p.Quests[0].Status = 0
	game.scripts.StartQuest(c, 5, 9)
	expect(sayOK(9, "start/1/0/0/"))
	reply(textNPC(1, "x"))
	expect(sayOK(9, "start/1/2/-1/x"))
	reply(answerNPC(answerText, 0))
	if game.scripts.QuestConversation(c) != nil || len(s.out) != 0 {
		t.Error("cancel did not just end it")
	}
}

// NPCs are shown in the middle of entering the map: each with its controller, then each
// again, then FORCED_STAT_RESET.
func TestShowNPCs(t *testing.T) {
	m := gameMap{&gamemap.Map{ID: evanMap, NPCSpawns: []gamemap.LifeSpawn{
		{ID: 1012000, Pos: data.Point{X: 149, Y: 200}, Cy: 267, F: 0, Foothold: 126, Rx0: 99, Rx1: 199},
		{ID: phil, Pos: data.Point{X: -5}, Cy: -6, F: 1, Foothold: 7, Rx0: -8, Rx1: 9, Hide: true},
	}}}
	ts := startServer(t, newFakeStore(), npcMaps{m.npcs()}, fakeData{}, nil)
	c, packets := ts.enter(t, 20, 200)
	at := slices.IndexFunc(packets, func(p []byte) bool { return opcodeOf(p) == opcodes.Send_SPAWN_NPC })
	if at < 0 || len(packets) < at+7 || opcodeOf(packets[at+6]) != opcodes.Send_FORCED_STAT_RESET {
		t.Fatalf("not before FORCED_STAT_RESET: %v", hexes(packets))
	}
	for i, want := range []string{
		"0101" + "02ca9a3b" + le32(1012000) + "9500" + "0b01" + "01" + "7e00" + "6300" + "c700" + "01",
		"0101" + "03ca9a3b" + le32(phil) + "fbff" + "faff" + "00" + "0700" + "f8ff" + "0900" + "01",
	} {
		if got := hex.EncodeToString(packets[at+2*i]); got != want {
			t.Errorf("NPC %d\n got %s\nwant %s", i, got, want)
		}
		// The first one on the map controls it.
		if got := hex.EncodeToString(packets[at+2*i+1]); got != "030101"+want[4:] {
			t.Errorf("control of NPC %d\n got %s", i, got)
		}
		if got := hex.EncodeToString(packets[at+4+i]); got != want {
			t.Errorf("NPC %d again\n got %s\nwant %s", i, got, want)
		}
	}
	c.send(click(firstObjectID)) // the server has no scripts
	c.expect(enabled)
	c.send(answerNPC(0, 1))
	c.expectSilence()
}

func TestWithNPCsErrors(t *testing.T) {
	assets := t.TempDir()
	if _, err := WithNPCs(fakeData{}, assets, filepath.Join(assets, "none"), discard); err == nil {
		t.Error("no error without scripts")
	}
	if _, err := WithNPCs(fakeData{}, assets, fixtures, discard); err == nil {
		t.Error("no error without the names")
	}
}

// Phil on the real map, with the real data and the Java server's own scripts.
func TestRealNPC(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	assets := filepath.Join(home, "voyage-monorepo", "voyage-assets")
	scripts := filepath.Join(home, "voyage-monorepo", "apps", "Voyage-Server", "scripts")
	for _, dir := range []string{assets, scripts} {
		if _, err := os.Stat(dir); err != nil {
			t.Skip(err)
		}
	}
	maps, err := gamemap.NewRegistryFromAssets(assets)
	if err != nil {
		t.Fatal(err)
	}
	game, err := WithNPCs(fakeData{}, assets, scripts, discard)
	if err != nil {
		t.Fatal(err)
	}
	if name := game.name(phil); name != "Phil" {
		t.Errorf("name %q", name)
	}
	if name := game.name(1); name != "MISSINGNO" {
		t.Errorf("name of nobody %q", name)
	}
	store := newFakeStore()
	store.players[200] = func() *Player {
		p := seedEvan()
		p.Char.MapID = 104000000
		return p
	}
	ts := startServer(t, store, GameMaps{maps}, game, nil)
	c, packets := ts.enter(t, 20, 200)
	oid := int32(0)
	for _, p := range packets {
		if opcodeOf(p) == opcodes.Send_SPAWN_NPC && binary.LittleEndian.Uint32(p[6:]) == phil {
			oid = int32(binary.LittleEndian.Uint32(p[2:]))
		}
	}
	if oid == 0 {
		t.Fatal("Phil is not there")
	}
	c.send(click(oid))
	c.expect(sayNext(phil, philHello))
	if state := store.state(20); state != database.LoggedIn {
		t.Errorf("state %d", state)
	}
}
