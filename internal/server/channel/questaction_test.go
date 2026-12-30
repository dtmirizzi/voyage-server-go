package channel

import (
	"encoding/binary"
	"encoding/hex"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

const (
	kizan    = 1102005
	noblesse = character.Job(1000)
	tiru     = 9300328 // what 20011 has one hunt
)

// questGame has the quests above, and random numbers that are all 0.
func questGame(t *testing.T, dir string) *NPCs {
	book := testBook(t)
	return &NPCs{
		GameData: fakeData{},
		scripts:  script.NewManager(script.Loader{ScriptsDir: dir}, book, discard),
		names:    func() *data.Node { return nil },
		book:     book,
		random:   func(int32) int32 { return 0 },
	}
}

func questRequest(action int, quest int16) *packet.Writer {
	w := request(opcodes.Recv_QUEST_ACTION)
	w.WriteByteInt(action)
	w.WriteShort(int(quest))
	return w
}

// questAt is a QUEST_ACTION with an NPC and a position, as the web client writes it.
func questAt(action int, quest int16, at packet.Point) *packet.Writer {
	w := questRequest(action, quest)
	w.WriteInt(kizan)
	w.WritePos(at)
	return w
}

// The packets below are spelled out from tools/PacketCreator.java.

func le16(n int) string { return hex.EncodeToString(binary.LittleEndian.AppendUint16(nil, uint16(n))) }

const questDing = "ce0009"

var never = hex.EncodeToString(binary.LittleEndian.AppendUint64(nil, defaultTime)) // getTime(-1)

func gained(item, n int32) string { return "ce000301" + le32(item) + le32(n) }
func hint(n int32) string         { return "e00001" + le32(n) + le32(7000) }
func stats(on, mask, values string) string {
	return "1f00" + on + mask + values
}

func gotExp(n int32) string {
	return "270003" + "01" + le32(n) + "01" + strings.Repeat("00", 28)
}

func started(quest int, progress string) string {
	return "2700" + "01" + le16(quest) + "01" + mapleString(progress)
}

func finished(quest int, at time.Time) string {
	return "2700" + "01" + le16(quest) + "02" + hex.EncodeToString(binary.LittleEndian.AppendUint64(nil, uint64(fileTime(at.UnixMilli()))))
}

func questInfoPacket(quest int, npc int32, next int) string {
	return "d300" + "08" + le16(quest) + le32(npc) + le16(next)
}

func newStack(tab, slot int, id int32, n int) string {
	return "1d00" + "01" + "01" + "00" + le8(tab) + le16(slot) + "02" + le32(id) + "00" + never + le16(n) + "0000" + "0000"
}

func le8(n int) string { return hex.EncodeToString([]byte{byte(n)}) }

const (
	kizanSent  = "Are you the Noblesse my brother Kimu sent? Nice to meet you! I'm Kizan. I'll give you the reward Kimu asked me to give you. Remember, you can check your Inventory by pressing the #bI key#k. Red potions help you recover HP, and blue ones help recover MP. It's a good idea to learn how to use them beforehand so you'll be ready with them when you're in danger. \r\n\r\n#fUI/UIWindow.img/Quest/reward# \r\n\r\n#v2000020# #z2000020# \r\n#v2000021# #z2000021# \r\n\r\n#fUI/UIWindow.img/QuestIcon/8/0#15 exp"
	kizanHunt  = "There are a number of ways to hunt, but the most basic way is with your #bRegular Attack#k. All you need is a weapon in your hand, since it's a simple matter of just swinging your weapon at monsters."
	kizanKey   = "Press the #bC#k to use your Regular Attack. Usually the C is located #bat the bottom left of the keyboard#k, but you don't need me to tell you that, right? Find the C and try it out!"
	kizanOffer = "Now that you've tried it, we've got to test it out. In this area, you can find the weakest #r#o100120##ks in Ereve, which is perfect for you. Try hunting #r1#k. I'll give you a reward when you get back."
	kizanWell  = "Ah, it seems like you've successfully hunted a #o100120#. Pretty simple, right? Regular Attacks may be easy to use, but they are pretty weak. Don't worry, though. #p1102006# will teach you how to use more powerful skills. Wait, let me give you a well-deserved quest reward before you go."
	kizanGear  = "This equipment is for Noblesses. It's much cooler than what you're wearing right now, isn't it? Follow the arrows to your left to meet my younger brother #b#p1102006##k. How about you change into your new Noblesse outfit before you go? \r\n\r\n#fUI/UIWindow.img/QuestIcon/4/0# \r\n#i1002869# #t1002869# - 1 \r\n#i1052177# #t1052177# - 1 \r\n\r\n#fUI/UIWindow.img/QuestIcon/8/0# 30 exp"
)

func acceptDecline(npc int32, text string) string { return dialog(npc, "0c", text, "") }

// playKizan is what a Noblesse of level 1 does at Kizan, who sends it to hunt, up to the
// start of 20011. It checks every packet.
func playKizan(t *testing.T, c *testClient, now time.Time, at packet.Point) {
	t.Helper()
	expect := func(want ...string) {
		t.Helper()
		for _, w := range want {
			c.expect(w)
		}
	}
	c.send(questAt(questScriptEnd, 20010, at))
	expect(
		newStack(2, 1, 2000020, 5), gained(2000020, 5),
		newStack(2, 2, 2000021, 5), gained(2000021, 5),
		stats("00", le32(0x10000), le32(15)), gotExp(15),
		// the 5 AP of level 2 go to STR, as 4 or 5 with DEX
		stats("01", le32(0x43C0), le16(17)+le16(5)+le16(4)+le16(4)+le16(0)),
		// level 2, with 12 more HP and 10 more MP
		stats("01", le32(0x1FCD0), "02"+le16(17)+le16(5)+le16(62)+le16(62)+le16(15)+le16(15)+le16(0)+le16(0)+le32(0)),
		hint(3), questDing, sayOK(kizan, kizanSent))
	c.expectSilence()            // the quest itself waits for the end of the conversation
	c.send(answerNPC(0, -1))     // what the client sends for OK
	expect(finished(20010, now)) // and then no more: 20010 counts as done

	time.Sleep(clickDelay)
	c.send(questAt(questScriptStart, 20011, at))
	expect(sayNext(kizan, kizanHunt))
	c.send(answerNPC(0, 1))
	expect(sayNextPrev(kizan, kizanKey))
	c.send(answerNPC(0, 0)) // back
	expect(sayNext(kizan, kizanHunt))
	c.send(answerNPC(0, 1))
	expect(sayNextPrev(kizan, kizanKey))
	c.send(answerNPC(0, 1))
	expect(acceptDecline(kizan, kizanOffer))
	c.send(answerNPC(12, 1))
	expect(hint(4), started(20011, "000"), questInfoPacket(20011, kizan, 0))
	c.expectSilence()
}

// clickDelay is more than what the script manager wants between two conversations.
const clickDelay = 550 * time.Millisecond

// newNoblesse makes a character ready to go to Kizan.
func newNoblesse(p *Player) {
	p.Char.Job, p.Char.Level, p.Char.Exp = noblesse, 1, 0
	p.Char.Str, p.Char.Dex, p.Char.Int, p.Char.Luk, p.Char.RemainingAP = 12, 5, 4, 4, 0
	p.Char.RemainingSP = [character.SkillBooks]int32{}
	p.Char.HP, p.Char.MaxHP, p.Char.MP, p.Char.MaxMP = 50, 50, 5, 5
	p.Quests = []*Quest{{ID: 20010, Status: questStarted, CompletedAt: testNow.UnixMilli()}}
}

// killTiru is what a hunt would do. There are no monsters on the Go server yet.
func killTiru(p *Player) { p.quest(20011).SetProgress(tiru, "001") }

func TestKizan(t *testing.T) {
	store := newFakeStore()
	store.players[200] = func() *Player {
		p := seedEvan()
		newNoblesse(p)
		bag := character.New()
		p.Char.Inventory(character.InventoryUse).CloneContents(bag.Inventory(character.InventoryUse))
		p.Char.Inventory(character.InventoryEquip).CloneContents(bag.Inventory(character.InventoryEquip))
		p.Char.Inventory(character.InventoryEquipped).FlushContents() // it has bonuses
		return p
	}
	maps := npcMaps{[]mapNPC{{oid: 500, id: kizan}}}
	ts := startServer(t, store, maps, questGame(t, fixtures), nil)
	spouse, _ := ts.enter(t, 21, 210)
	c, _ := ts.enter(t, 20, 200)
	spouse.receiveAll(quietPeriod)
	at := packet.Point{X: 30, Y: 40}
	playKizan(t, c, testNow, at)
	for _, effect := range []string{"00", "09"} { // the other one sees the new level and the quest
		spouse.expect("c600" + le32(200) + effect)
	}

	c.send(questAt(questScriptEnd, 20011, at)) // nothing hunted yet
	c.send(questAt(questScriptStart, 20011, at))
	c.expectSilence()

	ts.change(t, 200, killTiru)
	time.Sleep(clickDelay)
	c.send(questAt(questScriptEnd, 20011, at))
	c.expect(sayNext(kizan, kizanWell))
	c.send(answerNPC(0, 1))
	gear := func(slot int, id int32, slots, defense, flag int) string {
		return "1d00" + "01" + "01" + "00" + "01" + le16(slot) + "01" + le32(id) + "00" + never + le8(slots) + "00" +
			strings.Repeat("0000", 8) + le16(defense) + strings.Repeat("0000", 6) + "0000" + le16(flag) +
			"00" + "01" + "00000000" + "00000000" + strings.Repeat("00", 8) + hex.EncodeToString(binary.LittleEndian.AppendUint64(nil, zeroTime)) + "ffffffff"
	}
	for _, want := range []string{
		gear(1, 1002869, 0, 3, 8), gained(1002869, 1), gear(2, 1052177, 7, 0, 0), gained(1052177, 1),
		questDing, stats("00", le32(0x10000), le32(30)), gotExp(30), hint(6), sayPrev(kizan, kizanGear),
	} {
		c.expect(want)
	}
	c.send(answerNPC(0, 0)) // back, and on again: no second reward
	c.expect(sayNext(kizan, kizanWell))
	c.send(answerNPC(0, 1))
	c.expect(sayPrev(kizan, kizanGear))
	c.send(answerNPC(0, -1))
	c.expect(finished(20011, testNow))
	time.Sleep(clickDelay)
	c.send(questAt(questScriptEnd, 20011, at))
	c.expectSilence()

	// all of it is in one save
	_ = c.conn.Close()
	waitFor(t, func() bool { return len(store.saved()) == 1 })
	saved := store.saved()[0].progress
	if saved == nil {
		t.Fatal("only the row was saved")
	}
	for i, id := range []int16{20010, 20011} {
		if q := saved.quests[i]; q.ID != id || q.Status != questCompleted || q.Completed != 1 || len(q.progress) != 0 {
			t.Errorf("saved %+v", q)
		}
	}
	if n := len(saved.items); n < 4 {
		t.Errorf("%d items saved", n)
	}
}

func TestKizanDeclined(t *testing.T) {
	store := newFakeStore()
	store.players[200] = func() *Player {
		p := seedEvan()
		newNoblesse(p)
		p.Quests[0].Status = questCompleted
		return p
	}
	ts := startServer(t, store, npcMaps{[]mapNPC{{oid: 500, id: kizan}}}, questGame(t, fixtures), nil)
	c, _ := ts.enter(t, 20, 200)
	c.send(questAt(questScriptStart, 20011, packet.Point{}))
	c.expect(sayNext(kizan, kizanHunt))
	c.send(answerNPC(0, 1))
	c.expect(sayNextPrev(kizan, kizanKey))
	c.send(answerNPC(0, 1))
	c.expect(acceptDecline(kizan, kizanOffer))
	c.send(answerNPC(12, -1)) // END CHAT
	c.expectSilence()
	ts.change(t, 200, func(p *Player) {
		p.session.npc.client = &script.Client{Player: p.session.npc, Sink: p.session.npc} // without the click delay
		if p.quest(20011) != nil || p.unsaved {
			t.Error("the quest was started")
		}
	})
	c.send(questAt(questScriptStart, 20011, packet.Point{}))
	c.send(answerNPC(0, 1))
	c.send(answerNPC(0, 1))
	c.expect(sayNext(kizan, kizanHunt))
	c.expect(sayNextPrev(kizan, kizanKey))
	c.expect(acceptDecline(kizan, kizanOffer))
	c.send(answerNPC(12, 0)) // the script means to say something, but ends for any 0 but PREV
	c.expectSilence()
	ts.change(t, 200, func(p *Player) {
		if p.quest(20011) != nil || ts.data.(*NPCs).scripts.QuestConversation(p.session.npc.client) != nil {
			t.Error("the quest was started, or the talk goes on")
		}
	})
}

// voyageData returns the real game data and scripts, or skips.
func voyageData(t *testing.T) (assets, scripts string) {
	t.Helper()
	home, _ := os.UserHomeDir()
	root := filepath.Join(home, "voyage-monorepo")
	assets, scripts = filepath.Join(root, "voyage-assets"), filepath.Join(root, "apps", "Voyage-Server", "scripts")
	if dir := os.Getenv("ASSETS_PATH"); dir != "" {
		assets = dir
	}
	for _, dir := range []string{filepath.Join(assets, "Quest"), filepath.Join(scripts, "quest")} {
		if _, err := os.Stat(dir); err != nil {
			t.Skipf("no game data: %v", err)
		}
	}
	return assets, scripts
}

// TestKizanInDatabase is TestKizan with the real scripts, game data, map and database, for
// a throwaway character: the rows that logging out leaves, and that a login reads back.
func TestKizanInDatabase(t *testing.T) {
	assets, scripts := voyageData(t)
	db := openTestDB(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	account, id := addThrowaway(t, db)
	t.Cleanup(func() { // before addThrowaway's own cleanup
		for _, query := range []string{
			"DELETE FROM queststatus WHERE characterid = ?", "DELETE FROM questprogress WHERE characterid = ?",
			"DELETE e FROM inventoryequipment e JOIN inventoryitems i USING (inventoryitemid) WHERE i.characterid = ?",
			"DELETE FROM inventoryitems WHERE characterid = ?", "DELETE FROM skills WHERE characterid = ?",
		} {
			if _, err := db.sql.Exec(query, id); err != nil {
				t.Errorf("%s: %v", query, err)
			}
		}
	})
	for _, query := range []string{
		"UPDATE characters SET map = 130030002, job = 1000 WHERE id = ?",
		"INSERT INTO queststatus (characterid, quest, status, forfeited) VALUES (?, 20010, 1, 3)",
	} {
		if _, err := db.sql.ExecContext(t.Context(), query, id); err != nil {
			t.Fatal(err)
		}
	}
	reg, err := gamemap.NewRegistryFromAssets(assets)
	if err != nil {
		t.Fatal(err)
	}
	real, err := OpenAssets(assets, log)
	if err != nil {
		t.Fatal(err)
	}
	game, err := WithNPCs(real, assets, scripts, log)
	if err != nil {
		t.Fatal(err)
	}
	game.random = func(int32) int32 { return 0 }
	ts := startServer(t, db, GameMaps{reg}, game, nil)
	enter := func() *testClient { // the real map can take longer to read than ts.enter waits
		t.Helper()
		c, _ := ts.enter(t, account, id)
		waitFor(t, func() bool { return ts.playerCount() == 1 })
		c.receiveAll(quietPeriod)
		return c
	}
	leave := func(c *testClient) {
		t.Helper()
		_ = c.conn.Close()
		waitFor(t, func() bool {
			state, _, err := db.AccountLoginState(t.Context(), account)
			return err == nil && state == database.NotLoggedIn
		})
	}
	rows := func() (list []string) {
		t.Helper()
		err := db.each(t.Context(), func(row character.Row) error {
			var s string
			err := row.Scan(&s)
			list = append(list, s)
			return err
		}, `SELECT CONCAT_WS(' ', quest, status, time, expires, forfeited, completed, COALESCE(progressid, '-'), COALESCE(progress, '-'))
			FROM queststatus s LEFT JOIN questprogress p USING (queststatusid) WHERE s.characterid = ? ORDER BY quest`, id)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	items := func() (list []string) {
		t.Helper()
		err := db.each(t.Context(), func(row character.Row) error {
			var s string
			err := row.Scan(&s)
			list = append(list, s)
			return err
		}, `SELECT CONCAT_WS(' ', itemid, position, quantity, flag, COALESCE(upgradeslots, '-'), COALESCE(wdef, '-'))
			FROM inventoryitems LEFT JOIN inventoryequipment USING (inventoryitemid) WHERE characterid = ? ORDER BY itemid`, id)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	check := func(got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("\n got %q\nwant %q", got, want)
		}
	}

	c := enter()
	var at packet.Point
	ts.change(t, id, func(p *Player) { at = p.Position })
	playKizan(t, c, testNow, at)
	leave(c)
	done := strconv.FormatInt(testNow.Unix(), 10)
	check(rows(), "20010 2 "+done+" 0 3 1 - -", "20011 1 "+done+" 0 0 0 9300328 000")
	check(items(), "2000020 1 5 0 - -", "2000021 2 5 0 - -")

	c = enter()
	ts.change(t, id, killTiru)
	c.send(questAt(questScriptEnd, 20011, at))
	c.expect(sayNext(kizan, kizanWell))
	c.send(answerNPC(0, 1))
	for range 8 {
		c.receive()
	}
	c.expect(sayPrev(kizan, kizanGear))
	c.send(answerNPC(0, -1))
	c.expect(finished(20011, testNow))
	leave(c)
	check(rows(), "20010 2 "+done+" 0 3 1 - -", "20011 2 "+done+" 0 0 1 - -")
	check(items(), "1002869 1 1 8 0 3", "1052177 2 1 8 0 5", "2000020 1 5 0 - -", "2000021 2 5 0 - -")
	if row := characterRow(t, db, id); row["level"] != "2" || row["exp"] != "30" || row["str"] != "17" || row["maxhp"] != "62" {
		t.Errorf("level %s, exp %s, str %s, max HP %s", row["level"], row["exp"], row["str"], row["maxhp"])
	}
}

// quester is a session without a connection for a player next to Kizan.
type quester struct {
	*npcTalk
	t *testing.T
}

func newQuester(t *testing.T, change func(*Player)) quester {
	t.Helper()
	srv := New(DefaultConfig(), newFakeStore(), testMaps, questGame(t, t.TempDir()), &Handoff{}, discard)
	srv.now = func() time.Time { return testNow }
	s := &session{srv: srv, out: make(chan []byte, 100), log: discard, inbox: make(chan func(*Player), 10)}
	s.ch = world.FromConfig(config.Default())[0].Channel(1)
	c := character.New()
	c.ID, c.Level, c.Job, c.HP, c.MaxHP, c.Meso = 5, 10, noblesse, 50, 50, 1000
	p := NewPlayer(c)
	p.Map, p.session, s.player = mapWithNPCs{fakeMap{id: 1}, []mapNPC{{id: kizan}}}, s, p
	if change != nil {
		change(p)
	}
	p.member = newMember(p)
	srv.publish(p)
	t.Cleanup(s.endNPCTalk)
	return quester{s.npcTalk(), t}
}

// do handles a packet and checks the answers.
func (q quester) do(w *packet.Writer, want ...string) {
	q.t.Helper()
	r := packet.NewReader(w.Bytes())
	r.ReadShort()
	q.s.handleQuestAction(r)
	q.sent(want...)
}

func (q quester) sent(want ...string) {
	q.t.Helper()
	var got []string
	for len(q.s.out) > 0 {
		got = append(got, hex.EncodeToString(<-q.s.out))
	}
	if !slices.Equal(got, want) {
		q.t.Errorf("\n got %q\nwant %q", got, want)
	}
}

func popup(s string) string { return "440001" + mapleString(s) }

const noSpace = "Please check if you have enough space in your inventory."

func quantity(tab, slot, n int) string {
	return "1d00" + "01" + "01" + "01" + le8(tab) + le16(slot) + le16(n)
}
func emptied(tab, slot int) string { return "1d00" + "01" + "01" + "03" + le8(tab) + le16(slot) }

// An unscripted quest: items given and lost, restored, taken, and rewards.
func TestQuestActions(t *testing.T) {
	q := newQuester(t, nil)
	near := packet.Point{X: 1200, Y: 800}
	q.do(questAt(questComplete, 100, near)) // not started
	q.do(questAt(questStart, 100, near),
		newStack(4, 1, 4000001, 3), gained(4000001, 3), started(100, ""), questInfoPacket(100, kizan, 0))
	q.do(questAt(questStart, 100, near)) // it is

	// what was lost comes back, but no more than that
	restore := questRequest(questRestoreItem, 100)
	restore.WriteInt(2)
	restore.WriteInt(4000001)
	restore.WriteInt(2000000) // not of this quest
	q.do(restore)
	q.remove(character.InventoryEtc, 4000001, 2)
	q.sent(quantity(4, 1, 1))
	q.do(questAt(questComplete, 100, near))
	q.do(restore, quantity(4, 1, 3))

	q.do(questAt(questComplete, 100, near),
		finished(100, testNow), questDing,
		stats("00", le32(0x10000), le32(7)), gotExp(7),
		emptied(4, 1), gained(4000001, -3), newStack(2, 1, 2000000, 2), gained(2000000, 2),
		questInfoPacket(100, kizan, 101),
		stats("00", le32(0x40000), le32(1050)), "270005"+le32(50),
		stats("00", le32(0x20000), le16(2)), "270004"+le32(2))
	q.do(questAt(questStart, 100, near)) // once is enough
	if got := q.p.quest(100); got.Status != questCompleted || got.Completed != 1 || !q.p.unsaved {
		t.Errorf("%+v", got)
	}
}

func TestQuestChoiceAndInterval(t *testing.T) {
	q := newQuester(t, nil)
	at := packet.Point{}
	q.do(questAt(questStart, 101, at), started(101, ""), questInfoPacket(101, kizan, 0))
	choose := func(n int32) *packet.Writer {
		w := questAt(questComplete, 101, at)
		w.WriteInt(n)
		return w
	}
	q.do(choose(-1))
	q.do(choose(2))
	q.do(choose(1),
		finished(101, testNow), questDing, newStack(2, 1, 2000001, 1), gained(2000001, 1),
		stats("00", le32(0x40000), le32(900)), "270005"+le32(-100), questInfoPacket(101, kizan, 0))
	q.do(questAt(questStart, 101, at), pinkText("This quest will become available again in approximately 1 hours, 0 minutes, 0 seconds."))
	q.p.quest(101).CompletedAt -= time.Hour.Milliseconds()
	q.do(questAt(questStart, 101, at), started(101, ""), questInfoPacket(101, kizan, 0))
	if n := q.p.quest(101).Completed; n != 1 {
		t.Errorf("completed %d times", n)
	}
	q.p.Char.Meso = 99
	q.do(choose(0), pinkText("You don't have enough mesos to complete this quest."))
}

func TestQuestForfeitAndTimeLimit(t *testing.T) {
	q := newQuester(t, nil)
	at := packet.Point{}
	q.do(questRequest(questForfeit, 102)) // not started
	start := []string{"d300" + "06" + "0100" + le16(102) + le32(60000), started(102, ""), questInfoPacket(102, kizan, 0)}
	q.do(questAt(questStart, 102, at), start...)
	if len(q.timers) != 1 || q.p.quest(102).ExpiresAt != testNow.UnixMilli()+60000 {
		t.Errorf("%d timers, %+v", len(q.timers), q.p.quest(102))
	}
	// its reward has something that is not ported, so it can't be completed by half
	q.do(questAt(questComplete, 102, at), pinkText(cannotYet), enabled)
	stopped := "d300" + "07" + "0100" + le16(102)
	q.do(questRequest(questForfeit, 102), stopped, "2700"+"01"+le16(102)+"00")
	if got := q.p.quest(102); got.Status != 0 || got.Forfeited != 1 {
		t.Errorf("%+v", got)
	}

	q.do(questAt(questStart, 102, at), start...)
	q.expireQuest(102) // the timer of the first time
	q.sent()
	q.s.srv.now = func() time.Time { return testNow.Add(time.Minute) }
	q.s.watchQuests()
	q.sent(stopped, "2700"+"01"+le16(102)+"00", "d300"+"0f"+le16(102))
	if got := q.p.quest(102); got.Status != 0 || got.Forfeited != 2 {
		t.Errorf("%+v", got)
	}
}

// A quest whose progress is kept in another one.
func TestQuestInfoProgress(t *testing.T) {
	q := newQuester(t, nil)
	at := packet.Point{}
	info := func(text string) string { return started(7103, text) }
	q.do(questAt(questStart, 103, at), started(103, ""), info(""), questInfoPacket(103, kizan, 0))
	q.do(questAt(questComplete, 103, at))
	q.setProgress(103, 7103, "ok")
	q.sent(started(103, ""), info("ok"))
	if got := q.QuestProgress(103, 7103); got != "ok" {
		t.Errorf("progress %q", got)
	}
	q.do(questAt(questComplete, 103, at), finished(103, testNow), questDing, questInfoPacket(103, kizan, 0))
}

func TestQuestRefusals(t *testing.T) {
	far := pinkText("Approach the NPC to fulfill this quest operation.")
	at := packet.Point{}
	low := func(p *Player) { p.Char.Level = 4 }
	full := func(p *Player) {
		for range 24 {
			p.Char.Inventory(character.InventoryEtc).AddItem(character.NewItem(4000009, 0, 1))
		}
	}
	worn := func(p *Player) {
		p.Quests = []*Quest{{ID: 105, Status: questStarted}}
		p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(character.NewEquip(1302000, -11, 0))
	}
	other := questRequest(questStart, 100)
	other.WriteInt(9)
	for _, tt := range []struct {
		name   string
		change func(*Player)
		send   *packet.Writer
		want   []string
	}{
		{"level", low, questAt(questStart, 100, at), nil},
		{"NPC is not here", nil, other, nil},
		{"far to the side", func(p *Player) { p.Position.X = 1201 }, questAt(questStart, 100, packet.Point{X: 1201}), []string{far}},
		{"far down", func(p *Player) { p.Position.Y = 801 }, questAt(questStart, 100, packet.Point{Y: 801}), []string{far}},
		{"no space", full, questAt(questStart, 100, at), []string{popup(noSpace)}},
		{"worn", worn, questAt(questComplete, 105, at), []string{pinkText("Unequip the required Sword before trying this quest operation.")}},
		{"no such quest", nil, questAt(questComplete, 999, at), nil},
		{"other job", func(p *Player) { p.Char.Job = 0 }, questAt(questScriptStart, 20010, at), nil},
		{"no script file", nil, questAt(questScriptStart, 104, at), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			q := newQuester(t, tt.change)
			q.do(tt.send, tt.want...)
			if q.p.unsaved {
				t.Error("something changed")
			}
		})
	}
}

// A position that is far from where the server has the player does not count.
func TestQuestPosition(t *testing.T) {
	q := newQuester(t, nil)
	q.do(questAt(questStart, 102, packet.Point{X: 900, Y: 801}),
		"d300"+"06"+"0100"+le16(102)+le32(60000), started(102, ""), questInfoPacket(102, kizan, 0))
}

// A script that needs something missing must not get as far as its rewards.
func TestQuestScriptGaps(t *testing.T) {
	q := newQuester(t, nil)
	run := func(src string, want ...string) {
		t.Helper()
		dir := writeScripts(t, map[string]string{"quest/104.js": src})
		game := q.game()
		game.scripts = script.NewManager(script.Loader{ScriptsDir: dir}, game.book, discard)
		q.p.Quests = nil
		q.client = &script.Client{Player: q.npcTalk, Sink: q.npcTalk}
		q.do(questAt(questScriptStart, 104, packet.Point{}), want...)
	}
	for _, missing := range []string{"qm.getPlayer().flyToTheMoon()", "Java.type('client.Family')"} {
		run("function start() { qm.gainMeso(5); "+missing+"; }", pinkText(cannotYet), enabled)
	}
	run("function start() { /* qm.teachSkill() */ qm.gainMeso(5); qm.dispose(); // qm.warpMap(1)\n}",
		stats("00", le32(0x40000), le32(1005)), "270005"+le32(5))
}

// The rest of what scripts can change.
func TestQuestScriptChanges(t *testing.T) {
	q := newQuester(t, nil)
	dir := writeScripts(t, map[string]string{"quest/104.js": `function start() {
		qm.gainItem(2000000, 150);
		qm.gainItem(2000000, -120);
		qm.gainFame(1);
		qm.updateAreaInfo(21, "a=1");
		qm.updateAreaInfo(21, "a=2");
		qm.setQuestProgress(104, 1, 5);
		qm.sendOk([qm.canHold(2000000, 2370), qm.canHold(2000000, 2371), qm.canHold(4000002), qm.canHoldAll([4000002], [2]),
			qm.containsAreaInfo(21, "a=2"), qm.getQuestProgress(104, 1), qm.getPlayer().getJob().getId()].join(" "));
		qm.gainItem(2000000, -31);
	}`})
	game := q.game()
	game.scripts = script.NewManager(script.Loader{ScriptsDir: dir}, game.book, discard)
	q.do(questAt(questScriptStart, 104, packet.Point{}),
		newStack(2, 1, 2000000, 100), newStack(2, 2, 2000000, 50), gained(2000000, 150),
		emptied(2, 1), quantity(2, 2, 30), gained(2000000, -120),
		stats("00", le32(0x20000), le16(1)), "270004"+le32(1),
		"27000a"+le16(21)+mapleString("a=1"), enabled, "27000a"+le16(21)+mapleString("a=2"), enabled,
		sayOK(kizan, "true false true false true 5 1000"),
		// taking more than there is fails the script; the news of the quest comes then
		"2700"+"01"+le16(104)+"00")
	if got := q.ItemQuantity(2000000, false); got != 30 {
		t.Errorf("%d left", got)
	}
}

func TestQuestScriptWarps(t *testing.T) {
	dir := writeScripts(t, map[string]string{"quest/104.js": `function start() { qm.warp(200082200, 0); qm.dispose(); }`})
	ts := startServer(t, newFakeStore(), npcMaps{[]mapNPC{{oid: 500, id: kizan}}}, questGame(t, dir), nil)
	c, _ := ts.enter(t, 20, 200)
	c.send(questAt(questScriptStart, 104, packet.Point{}))
	if got := c.receive(); opcodeOf(got) != opcodes.Send_SET_FIELD {
		t.Errorf("got %x", got)
	}
	c.receiveAll(quietPeriod)
	if got := ts.mapOf(t, 200); got != 200082200 {
		t.Errorf("on map %d", got)
	}
}

// Rewards that are not for everyone, one at random, and one that expires.
func TestQuestRewards(t *testing.T) {
	q := newQuester(t, nil)
	at := packet.Point{}
	q.game().random = func(n int32) int32 { return n - 1 } // the last one
	q.do(questAt(questStart, 106, at),
		finished(100, testNow), hex.EncodeToString(updateSkill(1000, character.Skill{Level: 1, Expiration: -1}).Bytes()),
		hex.EncodeToString(updateSkill(1121000, character.Skill{Level: 2, MasterLevel: 10, Expiration: -1}).Bytes()),
		"2700"+"01"+le16(106)+"00", started(106, "go"), questInfoPacket(106, kizan, 0))
	if n := q.p.Char.Skills.Len(); n != 2 {
		t.Errorf("%d skills", n)
	}
	q.s.handleQuestAction(packet.NewReader(questAt(questComplete, 106, at).Bytes()[2:]))
	for _, id := range []int32{2000000, 2000001, 2000020, 2000022, 2000023, 1302000} {
		want := id == 2000001 || id == 2000023 || id == 1302000
		if got := q.HaveItemWithID(id, false); got != want {
			t.Errorf("item %d: %v", id, got)
		}
	}
	sword := q.p.Char.Inventory(character.InventoryEquip).FindByID(1302000)
	if sword == nil || sword.Expiration != testNow.Add(10*time.Minute).UnixMilli() {
		t.Errorf("sword %+v", sword)
	}
}

// A level up of a job with skill points, and what skills add.
func TestQuestExpOfAJob(t *testing.T) {
	q := newQuester(t, func(p *Player) {
		p.Char.Job, p.Char.Level, p.Char.Str = character.Warrior, 11, 35
		p.Char.Skills.Change(1000001, character.Skill{Level: 3, Expiration: -1})
	})
	q.game().book.skill = func(job int32) *data.Node {
		n, err := data.Parse([]byte(`{"skill": {"1000001": {"level": {"3": {"x": 12}}}}}`), "100.img")
		if err != nil || job != 100 {
			t.Fatal(job, err)
		}
		return n
	}
	q.gainExp(character.ExpNeededForLevel(11) + character.ExpNeededForLevel(12) + 5)
	if c := q.p.Char; c.Level != 13 || c.Exp != 5 || c.MaxHP != 50+2*(24+12) || c.HP != c.MaxHP || c.RemainingAP != 10 || c.RemainingSP[0] != 6 || c.Str != 35 {
		t.Errorf("%+v", c)
	}
	q.p.Char.Level = 199
	q.gainExp(-1) // too much for an int
	if c := q.p.Char; c.Level != 200 || c.Exp != 0 {
		t.Errorf("level %d, exp %d", c.Level, c.Exp)
	}
}

func TestQuestScriptItems(t *testing.T) {
	q := newQuester(t, func(p *Player) { p.Char.Inventory(character.InventoryUse).SetSlotLimit(24) })
	for range 23 {
		q.p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000021, 0, 100))
	}
	dir := writeScripts(t, map[string]string{"quest/104.js": `function start() {
		qm.gainItem(2000000, 100, false);
		qm.sendOk([qm.canHold(2000001, 1), qm.canHold(2000001, 1, 2000000, 100), qm.canHold(2000001, 1, 2000000, 99)].join(" "));
		qm.gainItem(2000001, 1);
		qm.gainItem(1052177, 1, true, false, 1000);
		qm.dispose();
	}`})
	q.game().scripts = script.NewManager(script.Loader{ScriptsDir: dir}, q.game().book, discard)
	q.s.handleQuestAction(packet.NewReader(questAt(questScriptStart, 104, packet.Point{}).Bytes()[2:]))
	<-q.s.out
	if got := hex.EncodeToString(<-q.s.out); got != sayOK(kizan, "false true false") {
		t.Errorf("got %s", got)
	}
	if got := hex.EncodeToString(<-q.s.out); got != popup("Your inventory is full. Please remove an item from your USE inventory.") {
		t.Errorf("got %s", got)
	}
	robe := q.p.Char.Inventory(character.InventoryEquip).FindByID(1052177)
	if robe == nil || robe.Expiration != testNow.UnixMilli()+1000 {
		t.Errorf("robe %+v", robe)
	}
	e := character.Equip{Str: 20, HP: 200, Luk: 1}
	q.s.srv.randomizeStats(&e) // the lowest, as all random numbers are 0
	if e != (character.Equip{Str: 18, HP: 190}) {
		t.Errorf("%+v", e)
	}
}

// If a part can't be saved nothing is, or its reward could be had again.
func TestSaveProgressIsAllOrNothing(t *testing.T) {
	db := openTestDB(t)
	_, id := addThrowaway(t, db)
	before := characterRow(t, db, id)
	p, err := db.Player(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	p.Char.Meso = 77
	p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 0, 1))
	bad := &Quest{ID: 1, Status: questStarted}
	bad.SetProgress(0, strings.Repeat("too long for the column ", 20))
	p.Quests = []*Quest{bad}
	query, args := character.UpdateCharacterSQL(p.Char)
	u := characterUpdate{id: id, query: query, args: args, progress: copyProgress(p)}
	if err := db.SaveProgress(t.Context(), u); err == nil {
		t.Error("no error")
	}
	if got := changed(before, characterRow(t, db, id)); len(got) > 0 {
		t.Errorf("saved %v", got)
	}
	for _, table := range []string{"inventoryitems", "queststatus", "questprogress"} {
		var n int
		if _, err := db.one(t.Context(), []any{&n}, "SELECT COUNT(*) FROM "+table+" WHERE characterid = ?", id); err != nil || n != 0 {
			t.Errorf("%d rows in %s, %v", n, table, err)
		}
	}
}

// Everything that is saved comes back as it was.
func TestSaveProgressRoundTrip(t *testing.T) {
	db := openTestDB(t)
	_, id := addThrowaway(t, db)
	t.Cleanup(func() {
		for _, query := range []string{
			"DELETE e FROM inventoryequipment e JOIN inventoryitems i USING (inventoryitemid) WHERE i.characterid = ?",
			"DELETE FROM inventoryitems WHERE characterid = ?", "DELETE FROM skills WHERE characterid = ?", "DELETE FROM area_info WHERE charid = ?",
			"DELETE FROM queststatus WHERE characterid = ?", "DELETE FROM questprogress WHERE characterid = ?", "DELETE FROM medalmaps WHERE characterid = ?",
		} {
			if _, err := db.sql.Exec(query, id); err != nil {
				t.Errorf("%s: %v", query, err)
			}
		}
	})
	p, err := db.Player(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	worn := character.NewEquip(1302000, -11, 7)
	worn.Equip.WAtk, worn.Equip.ItemExp, worn.Owner, worn.Flag, worn.GiftFrom = 17, 3, "Me", 8, "You"
	p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(worn)
	p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(2070000, 5, 500))
	p.Char.Skills.Change(1000, character.Skill{Level: 1, MasterLevel: 3, Expiration: -1})
	p.Areas = []AreaInfo{{Area: 21, Info: "a=1"}}
	q := &Quest{ID: 5, Status: questStarted, CompletedAt: testNow.UnixMilli(), ExpiresAt: testNow.UnixMilli() + 5, Forfeited: 2, Completed: 3, MedalMaps: []int32{100, 200}}
	q.SetProgress(9, "001")
	p.Quests = []*Quest{q}
	query, args := character.UpdateCharacterSQL(p.Char)
	u := characterUpdate{id: id, query: query, args: args, progress: copyProgress(p)}
	for range 2 { // the second one replaces the first
		if err := db.SaveProgress(t.Context(), u); err != nil {
			t.Fatal(err)
		}
	}
	back, err := db.Player(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := copyProgress(back), u.progress; !reflect.DeepEqual(got, want) {
		t.Errorf("\n got %+v\nwant %+v", got, want)
	}
}
