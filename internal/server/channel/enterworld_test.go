package channel

import (
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// step is a packet of the enter-world sequence and the Java line that sends it: a line of
// PlayerLoggedinHandler.java unless it says otherwise.
type step struct {
	line string
	op   opcodes.SendOpcode
}

// The full sequence, for the character with something of everything.
var evanSequence = []step{
	{"163 loadCharFromDB, Character.java:7050 commitExcludedItems", opcodes.Send_PET_EXCEPTION_LIST},
	{"228 cserv.addPlayer, Channel.java:271", opcodes.Send_SERVERMESSAGE},
	{"243 getCharInfo", opcodes.Send_SET_FIELD},
	{"249 sendKeymap", opcodes.Send_KEYMAP},
	{"250 sendQuickmap", opcodes.Send_QUICKSLOT_INIT},
	{"251 sendMacros", opcodes.Send_MACRO_SYS_DATA_INIT},
	{"255 sendAutoHpPot", opcodes.Send_AUTO_HP_POT},
	{"258 sendAutoMpPot", opcodes.Send_AUTO_MP_POT},
	{"260 getMap().addPlayer, MapleMap.java:2409 showPet", opcodes.Send_SPAWN_PET},
	{"260, MapleMap.java:2414 commitExcludedItems", opcodes.Send_PET_EXCEPTION_LIST},
	{"260, MapleMap.java:2497 resetForcedStats", opcodes.Send_FORCED_STAT_RESET},
	{"271 updateBuddylist", opcodes.Send_BUDDYLIST},
	{"273 loadFamily", opcodes.Send_FAMILY_PRIVILEGE_LIST},
	{"292 getFamilyInfo(null)", opcodes.Send_FAMILY_INFO_RESULT},
	{"329 noteService.show", opcodes.Send_MEMO_RESULT},
	{"354 updateBuddylist", opcodes.Send_BUDDYLIST},
	{"358 requestBuddylistAdd", opcodes.Send_BUDDYLIST},
	{"361 updateGender", opcodes.Send_SET_GENDER},
	{"363 enableReport", opcodes.Send_CLAIM_STATUS_CHANGED},
	{"364 changeSkillLevel, Character.java:1825", opcodes.Send_UPDATE_SKILLS},
	{"408 createDragon", opcodes.Send_SPAWN_DRAGON},
	{"411 commitExcludedItems", opcodes.Send_PET_EXCEPTION_LIST},
	{"412 showDueyNotification", opcodes.Send_PARCEL},
	{"451 setNPCScriptable", opcodes.Send_SET_NPC_SCRIPTABLE},
}

// What a character that has nothing gets, with the GM's extra.
var adminSequence = []step{
	{"228 cserv.addPlayer, Channel.java:271", opcodes.Send_SERVERMESSAGE},
	{"243 getCharInfo", opcodes.Send_SET_FIELD},
	{"249 sendKeymap", opcodes.Send_KEYMAP},
	{"250 sendQuickmap", opcodes.Send_QUICKSLOT_INIT},
	{"251 sendMacros", opcodes.Send_MACRO_SYS_DATA_INIT},
	{"255 sendAutoHpPot", opcodes.Send_AUTO_HP_POT},
	{"258 sendAutoMpPot", opcodes.Send_AUTO_MP_POT},
	{"260, MapleMap.java:2497 resetForcedStats", opcodes.Send_FORCED_STAT_RESET},
	{"271 updateBuddylist", opcodes.Send_BUDDYLIST},
	{"273 loadFamily", opcodes.Send_FAMILY_PRIVILEGE_LIST},
	{"292 getFamilyInfo(null)", opcodes.Send_FAMILY_INFO_RESULT},
	{"354 updateBuddylist", opcodes.Send_BUDDYLIST},
	{"361 updateGender", opcodes.Send_SET_GENDER},
	{"363 enableReport", opcodes.Send_CLAIM_STATUS_CHANGED},
	{"364 changeSkillLevel, Character.java:1825", opcodes.Send_UPDATE_SKILLS},
	{"387 broadcastGMMessage", opcodes.Send_SCRIPT_PROGRESS_MESSAGE},
	{"451 setNPCScriptable", opcodes.Send_SET_NPC_SCRIPTABLE},
}

// What the second of a couple gets, on the map the first one is on.
var spouseSequence = []step{
	{"228 cserv.addPlayer, Channel.java:271", opcodes.Send_SERVERMESSAGE},
	{"243 getCharInfo", opcodes.Send_SET_FIELD},
	{"249 sendKeymap", opcodes.Send_KEYMAP},
	{"250 sendQuickmap", opcodes.Send_QUICKSLOT_INIT},
	{"251 sendMacros", opcodes.Send_MACRO_SYS_DATA_INIT},
	{"255 sendAutoHpPot", opcodes.Send_AUTO_HP_POT},
	{"258 sendAutoMpPot", opcodes.Send_AUTO_MP_POT},
	{"260, MapleMap.java:2453 sendObjectPlacement", opcodes.Send_SPAWN_PLAYER},
	{"260, MapleMap.java:2497 resetForcedStats", opcodes.Send_FORCED_STAT_RESET},
	{"271 updateBuddylist", opcodes.Send_BUDDYLIST},
	{"273 loadFamily", opcodes.Send_FAMILY_PRIVILEGE_LIST},
	{"292 getFamilyInfo(null)", opcodes.Send_FAMILY_INFO_RESULT},
	{"354 updateBuddylist", opcodes.Send_BUDDYLIST},
	{"361 updateGender", opcodes.Send_SET_GENDER},
	{"363 enableReport", opcodes.Send_CLAIM_STATUS_CHANGED},
	{"364 changeSkillLevel, Character.java:1825", opcodes.Send_UPDATE_SKILLS},
	{"429 OnNotifyWeddingPartnerTransfer to player", opcodes.Send_NOTIFY_MARRIED_PARTNER_MAP_TRANSFER},
	{"451 setNPCScriptable", opcodes.Send_SET_NPC_SCRIPTABLE},
}

// What the first one gets from that.
var spouseSeenByEvan = []step{
	{"260, MapleMap.java:2450 broadcastSpawnPlayerMapObjectMessage", opcodes.Send_SPAWN_PLAYER},
	{"265 loggedOn, World.java:1345", opcodes.Send_BUDDYLIST},
	{"430 OnNotifyWeddingPartnerTransfer to partner", opcodes.Send_NOTIFY_MARRIED_PARTNER_MAP_TRANSFER},
}

// And when it leaves: the lines are those of client/Client.java.
var spouseLeavesEvan = []step{
	{"934 notifyMapTransferToPartner", opcodes.Send_NOTIFY_MARRIED_PARTNER_MAP_TRANSFER},
	{"960 getMap().removePlayer", opcodes.Send_REMOVE_PLAYER_FROM_MAP},
	{"1032 loggedOff", opcodes.Send_BUDDYLIST},
}

func checkSequence(t *testing.T, packets [][]byte, want []step) {
	t.Helper()
	for i := range max(len(packets), len(want)) {
		if i >= len(want) {
			t.Fatalf("packet %d: %x is one too many", i, packets[i])
		}
		if i >= len(packets) {
			t.Fatalf("packet %d: missing %s (line %s)", i, want[i].op, want[i].line)
		}
		if op := opcodeOf(packets[i]); op != want[i].op {
			t.Fatalf("packet %d: got %s, want %s (line %s)", i, op, want[i].op, want[i].line)
		}
	}
}

func opcodeOf(p []byte) opcodes.SendOpcode {
	return opcodes.SendOpcode(uint16(p[0]) | uint16(p[1])<<8)
}

// enter brings a character into the world and returns its client and what that got.
func (ts *testServer) enter(t *testing.T, account, character int32) (*testClient, [][]byte) {
	t.Helper()
	ts.arrive(t, account)
	c := dial(t, ts.addr)
	c.send(loggedInRequest(character))
	// Under -race, loading a real map outlasts quietPeriod, so wait for the map itself.
	packets, closed := c.receiveAll(quietPeriod)
	for deadline := time.Now().Add(30 * time.Second); findPacket(packets, opcodes.Send_SET_FIELD) == nil && !closed && time.Now().Before(deadline); {
		var more [][]byte
		more, closed = c.receiveAll(quietPeriod)
		packets = append(packets, more...)
	}
	if closed {
		t.Fatalf("character %d was hung up on", character)
	}
	return c, packets
}

func TestEnterWorldSequence(t *testing.T) {
	ts := startServer(t, newFakeStore(), testMaps, fakeData{}, nil)
	_, packets := ts.enter(t, 1, 1)
	checkSequence(t, packets, adminSequence)
	evan, packets := ts.enter(t, 20, 200)
	checkSequence(t, packets, evanSequence)
	spouse, packets := ts.enter(t, 21, 210)
	checkSequence(t, packets, spouseSequence)
	packets, _ = evan.receiveAll(quietPeriod)
	checkSequence(t, packets, spouseSeenByEvan)
	_ = spouse.conn.Close()
	packets, _ = evan.receiveAll(quietPeriod)
	checkSequence(t, packets, spouseLeavesEvan)
}

// TestJavaSequence holds the same tables against the recording of the Java server.
func TestJavaSequence(t *testing.T) {
	b, err := os.ReadFile(goldenFile)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][][]byte{}
	for _, l := range strings.Split(string(b), "\n") {
		if who, packet, ok := strings.Cut(l, ": "); ok && !strings.Contains(l, ": ea00") {
			if p, err := hex.DecodeString(packet); err == nil {
				got[who] = append(got[who], p)
			}
		}
	}
	for who, want := range map[string][]step{
		"gm enters/admin": adminSequence, "evan enters/evan": evanSequence, "spouse enters/spouse": spouseSequence,
		"spouse enters/evan": spouseSeenByEvan, "spouse leaves/evan": spouseLeavesEvan,
	} {
		t.Run(who, func(t *testing.T) { checkSequence(t, got[who], want) })
	}
}

func packetsOf(packets [][]byte, op opcodes.SendOpcode) (hexes []string) {
	for _, p := range packets {
		if opcodeOf(p) == op {
			hexes = append(hexes, hex.EncodeToString(p))
		}
	}
	return hexes
}

func TestOptionalPackets(t *testing.T) {
	store := newFakeStore()
	store.players[1] = func() *Player {
		p := seedAdmin()
		p.Char.SetGMLevel(3)
		p.Char.Mount = character.Mount{Level: 2, Exp: 3, Tiredness: 4}
		p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(character.NewEquip(1902000, -18, 0))
		now := testNow.UnixMilli()
		p.Quests = []*Quest{
			{ID: 3900, Status: questStarted, ExpiresAt: now + 5000},
			{ID: 3250, Status: questStarted, ExpiresAt: now + 5000}, // has no time limit of its own
		}
		return p
	}
	ts := startServer(t, store, testMaps, fakeData{}, nil)
	_, packets := ts.enter(t, 1, 1)
	for _, tt := range []struct {
		op   opcodes.SendOpcode
		want string
	}{
		{opcodes.Send_SET_TAMING_MOB_INFO, "3000" + "01000000" + "02000000" + "03000000" + "04000000" + "00"},
		{opcodes.Send_UPDATE_QUEST_INFO, "d300" + "06" + "0100" + "3c0f" + "88130000"},
		{opcodes.Send_SCRIPT_PROGRESS_MESSAGE, "7a00" + "1600" + hex.EncodeToString([]byte("GM Admin has logged in"))},
	} {
		if got := packetsOf(packets, tt.op); !slices.Equal(got, []string{tt.want}) {
			t.Errorf("%s: got %q, want %s", tt.op, got, tt.want)
		}
	}
	var order []opcodes.SendOpcode
	for _, p := range packets {
		switch op := opcodeOf(p); op {
		case opcodes.Send_SET_TAMING_MOB_INFO, opcodes.Send_UPDATE_QUEST_INFO, opcodes.Send_SCRIPT_PROGRESS_MESSAGE:
			order = append(order, op)
		}
	}
	// lines 376, 379 and 387
	want := []opcodes.SendOpcode{opcodes.Send_SET_TAMING_MOB_INFO, opcodes.Send_UPDATE_QUEST_INFO, opcodes.Send_SCRIPT_PROGRESS_MESSAGE}
	if !slices.Equal(order, want) {
		t.Errorf("order %v, want %v", order, want)
	}
}

func TestMissingMapIsHenesys(t *testing.T) {
	store := newFakeStore()
	store.players[1] = func() *Player {
		p := seedAdmin()
		p.Char.MapID, p.Char.SpawnPoint = 123, 7
		return p
	}
	maps := fakeMaps{henesys: {0: {X: 1, Y: 2}}}
	ts := startServer(t, store, maps, fakeData{}, nil)
	_, packets := ts.enter(t, 1, 1)
	field := packetsOf(packets, opcodes.Send_SET_FIELD)
	if want := "00e1f505" + "00" + "00000000"; len(field) != 1 || !strings.Contains(field[0], want) {
		t.Errorf("SET_FIELD %v has no %s", field, want)
	}
}

// A character on another map, or that is no buddy or spouse, is not told anything.
func TestStrangersAreNotTold(t *testing.T) {
	ts := startServer(t, newFakeStore(), testMaps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	admin, _ := ts.enter(t, 1, 1)
	evan.expectSilence()
	_ = admin.conn.Close()
	evan.expectSilence()
}

// Regression test for F-3: who arrives sees the others in the stance and on the foothold
// their last move left them. The one arriving drops in, whatever it did before.
func TestSpawnShowsStanceAndFoothold(t *testing.T) {
	store := newFakeStore()
	store.players[210] = func() *Player {
		p := seedSpouse()
		p.Stance, p.Foothold = 5, 7
		return p
	}
	ts := startServer(t, store, testMaps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.send(moveRequest(t, 365, -32, walkPath)) // to -300, 275 in stance 3 on foothold 42
	waitFor(t, func() bool { return ts.where(t, 200).foothold == 42 })

	_, packets := ts.enter(t, 21, 210)
	seen := packetsOf(packets, opcodes.Send_SPAWN_PLAYER)
	if want := "d4fe1301" + "03" + "2a00" + "00"; len(seen) != 1 || !strings.Contains(seen[0], want) {
		t.Errorf("the one arriving got %v, want one with %s", seen, want)
	}
	packets, _ = evan.receiveAll(quietPeriod)
	seen = packetsOf(packets, opcodes.Send_SPAWN_PLAYER)
	if want := "1603c1ff" + "06" + "0000" + "00"; len(seen) != 1 || !strings.Contains(seen[0], want) { // 790, -21-42
		t.Errorf("the one there got %v, want one with %s", seen, want)
	}
}

// lockCheckedData notes the uses of the game data while its server's lock is held.
type lockCheckedData struct {
	fakeData
	srv  *Server
	mu   sync.Mutex
	used int
	bad  []string
}

func (d *lockCheckedData) check(what string, id int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.used++
	if !d.srv.mu.TryLock() {
		d.bad = append(d.bad, fmt.Sprintf("%s %d", what, id))
		return
	}
	d.srv.mu.Unlock()
}

func (d *lockCheckedData) Equip(id int32) EquipInfo {
	d.check("equip", int(id))
	return d.fakeData.Equip(id)
}

func (d *lockCheckedData) Quest(id int16) QuestInfo {
	d.check("quest", int(id))
	return d.fakeData.Quest(id)
}

func (d *lockCheckedData) Mob(id int32) (MobInfo, bool) {
	d.check("monster", int(id))
	return d.fakeData.Mob(id)
}

func (d *lockCheckedData) SkillEffect(id, level int32) (SkillEffect, bool) {
	d.check("skill effect", int(id))
	return d.fakeData.SkillEffect(id, level)
}

func (d *lockCheckedData) SkillExists(id int32) bool {
	d.check("skill", int(id))
	return d.fakeData.SkillExists(id)
}

// Regression test for F-4: the game data may have to read a file, so nobody uses it while
// holding the lock that every other session needs. The players come one at a time, so that
// nobody else can be the one holding it.
func TestGameDataIsReadWithoutTheLock(t *testing.T) {
	store := newFakeStore()
	store.players[210] = func() *Player {
		p := seedSpouse()
		p.Quests = []*Quest{{ID: 3900, Status: questStarted, ExpiresAt: testNow.UnixMilli() + 5000}}
		return p
	}
	data := &lockCheckedData{}
	ts := startServer(t, store, testMaps, data, func(srv *Server) { srv.data, data.srv = data, srv })
	ts.enter(t, 20, 200)
	_, packets := ts.enter(t, 21, 210) // and the looks of both are checked
	if got := packetsOf(packets, opcodes.Send_UPDATE_QUEST_INFO); len(got) != 1 {
		t.Errorf("quest timers %v, want one", got)
	}
	data.mu.Lock()
	defer data.mu.Unlock()
	if data.used == 0 || len(data.bad) > 0 {
		t.Errorf("%d uses, with the lock held: %v", data.used, data.bad)
	}
}

func TestNewYearCardNotYetReceived(t *testing.T) {
	p := NewPlayer(character.New())
	p.NewYearCards = seedCards()
	p.NewYearCards[0].Received = false
	if got := receivedCards(p); len(got) != 1 || got[0].ID != 4 {
		t.Errorf("got %v", got)
	}
}

func TestLookOfCashItems(t *testing.T) {
	srv := &Server{data: fakeData{}}
	p := NewPlayer(character.New())
	p.Char.Level = 200
	worn := p.Char.Inventory(character.InventoryEquipped)
	for slot, id := range map[int16]int32{-1: 1002000, -101: 1002357, -111: 1702099} {
		worn.AddItemFromDB(character.NewEquip(id, slot, 0))
	}
	w := serverMessage("")
	n := len(w.Bytes())
	checked, _ := srv.wornEquips(p)
	addCharEquips(w, p, checked)
	got := hex.EncodeToString(w.Bytes()[n:])
	hat := func(id int32) string { return fmt.Sprintf("01%02x%02x%02x00", id&255, id>>8&255, id>>16) }
	want := hat(1002357) + "ff" + hat(1002000) + "ff" + "d3f81900" + strings.Repeat("00", 12)
	if got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
}
