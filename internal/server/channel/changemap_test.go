package channel

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	forest1 = 130030000 // "west00" leads to "east00" of the next
	forest2 = 130030001
	town    = 100000000
)

// assetsDir returns where the game data is, or skips the test.
func assetsDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("ASSETS_PATH")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Skip(err)
		}
		dir = filepath.Join(home, "voyage-monorepo", "voyage-assets")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Skipf("no game data: %v", err)
	}
	return dir
}

// realMaps returns the maps of the game data, or skips the test.
func realMaps(t *testing.T) GameMaps {
	t.Helper()
	r, err := gamemap.NewRegistryFromAssets(assetsDir(t))
	if err != nil {
		t.Fatal(err)
	}
	return GameMaps{r}
}

// storeOn is a store whose characters are on a map, at its first portal.
func storeOn(mapID int32, change func(*Player)) *fakeStore {
	store := newFakeStore()
	for id, load := range store.players {
		store.players[id] = func() *Player {
			p := load()
			p.Char.MapID, p.Char.SpawnPoint = mapID, 0
			if change != nil {
				change(p)
			}
			return p
		}
	}
	return store
}

func mapLoaded() *packet.Writer { return request(opcodes.Recv_PLAYER_MAP_TRANSFER) }

// walkTo is a move to a point.
func walkTo(t *testing.T, x, y int16) *packet.Writer {
	t.Helper()
	at := binary.LittleEndian.AppendUint16(binary.LittleEndian.AppendUint16(nil, uint16(x)), uint16(y))
	return moveRequest(t, 0, 0, "0100"+hex.EncodeToString(at)+"000000002a0003fe01")
}

// goTo is CHANGE_MAP for a map that the client names.
func goTo(target int32, rest ...byte) *packet.Writer {
	w := request(opcodes.Recv_CHANGE_MAP)
	w.WriteByteInt(1)
	w.WriteInt(target)
	w.WriteMapleString("")
	w.WriteBytes(append([]byte{0}, rest...))
	return w
}

// warpHex is the SET_FIELD of a warp on channel 1.
func warpHex(mapID int32, portal byte, hp uint16, chase string) string {
	b := binary.LittleEndian.AppendUint32(nil, uint32(mapID))
	b = binary.LittleEndian.AppendUint16(append(b, portal), hp)
	if chase == "" {
		chase = "00"
	}
	now := binary.LittleEndian.AppendUint64(nil, uint64(fileTime(testNow.UnixMilli())))
	return "7d00" + "00000000" + "00000000" + "00" + hex.EncodeToString(b) + chase + hex.EncodeToString(now)
}

func opsOf(packets [][]byte) (ops []opcodes.SendOpcode) {
	for _, p := range packets {
		op := opcodes.SendOpcode(binary.LittleEndian.Uint16(p))
		if len(ops) == 0 || op != opcodes.Send_SPAWN_NPC || ops[len(ops)-1] != op { // NPCs count once
			ops = append(ops, op)
		}
	}
	return ops
}

func (ts *testServer) mapOf(t *testing.T, id int32) int32 { return ts.member(t, id).now.Load().mapID }

func TestPortal(t *testing.T) {
	store := storeOn(forest1, nil)
	data := &lockCheckedData{}
	ts := startServer(t, store, realMaps(t), data, func(srv *Server) { srv.data, data.srv = data, srv })
	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.receiveAll(quietPeriod)
	evan.send(mapLoaded())
	evan.send(walkTo(t, -2670, -90))
	spouse.receive()

	evan.send(changeMapRequest("west00"))
	got, _ := evan.receiveAll(quietPeriod)
	if want := warpHex(forest2, 1, 1100, ""); len(got) == 0 || hex.EncodeToString(got[0]) != want {
		t.Fatalf("\n got %x\nwant %s", got, want)
	}
	if ops, want := opsOf(got), []opcodes.SendOpcode{
		opcodes.Send_SET_FIELD, opcodes.Send_SPAWN_PET, opcodes.Send_PET_EXCEPTION_LIST,
		opcodes.Send_SPAWN_NPC, opcodes.Send_SPAWN_NPC_REQUEST_CONTROLLER, opcodes.Send_SPAWN_NPC, opcodes.Send_FORCED_STAT_RESET,
		opcodes.Send_FIELD_OBSTACLE_ONOFF_LIST,
	}; !slices.Equal(ops, want) {
		t.Errorf("\n got %v\nwant %v", ops, want)
	}
	if got, want := ts.where(t, 200), (where{at: packet.Point{X: 76, Y: 24}, stance: 3}); got != want {
		t.Errorf("at %+v, want %+v", got, want)
	}
	if got := ts.mapOf(t, 200); got != forest2 {
		t.Errorf("on map %d", got)
	}
	// the one who stays sees it go, and as its partner hears where to
	spouse.expect("a100" + "c8000000")
	spouse.expect("b700" + "c8000000") // MapleMap.java removePlayer takes the dragon too
	spouse.expect(hex.EncodeToString(partnerMoved(200, forest2).Bytes()))

	// They no longer see each other move or talk.
	evan.send(walkTo(t, 70, 24))
	spouse.expectSilence()
	spouse.send(generalChatRequest("Hello?", 0))
	spouse.receive()
	evan.expectSilence()

	// The other one follows, and they see each other.
	spouse.send(mapLoaded())
	spouse.send(walkTo(t, -2670, -90))
	spouse.send(changeMapRequest("west00"))
	arrived, _ := spouse.receiveAll(quietPeriod)
	seen, _ := evan.receiveAll(quietPeriod)
	if a := packetsOf(arrived, opcodes.Send_SPAWN_PLAYER); len(a) != 1 || !strings.HasPrefix(a[0], "a000c8000000") ||
		!strings.Contains(a[0], "46001800"+"03"+"2a00") { // where evan walked to
		t.Errorf("the one who came sees %v", a)
	}
	if ops, want := opsOf(seen), []opcodes.SendOpcode{
		opcodes.Send_SPAWN_PLAYER, opcodes.Send_NOTIFY_MARRIED_PARTNER_MAP_TRANSFER}; !slices.Equal(ops, want) {
		t.Errorf("the one there got %v, want %v", ops, want)
	}

	// and it is saved there
	_ = evan.conn.Close()
	waitFor(t, func() bool { return store.state(20) == database.NotLoggedIn })
	saves := store.saved()
	if !slices.Contains(saves[len(saves)-1].args, any(int32(forest2))) {
		t.Errorf("saved %v", saves[len(saves)-1].args)
	}
	data.mu.Lock()
	defer data.mu.Unlock()
	if len(data.bad) > 0 {
		t.Errorf("game data used with the lock held: %v", data.bad)
	}
}

// The client is always answered, or it would wait forever, and the player stays.
func TestPortalRefused(t *testing.T) {
	ts := startServer(t, storeOn(forest1, nil), realMaps(t), fakeData{}, nil)
	c, _ := ts.enter(t, 20, 200)
	refused := func(why string, w *packet.Writer) {
		t.Helper()
		c.send(w)
		if got := hex.EncodeToString(c.receive()); got != enabled {
			t.Errorf("%s: got %s", why, got)
		}
		if got := ts.mapOf(t, 200); got != forest1 {
			t.Errorf("%s: went to %d", why, got)
		}
	}
	c.send(walkTo(t, -2670, -90))
	refused("the map is not loaded", changeMapRequest("west00"))
	c.send(mapLoaded())
	refused("no such portal", changeMapRequest("nowhere"))
	refused("a portal that leads nowhere", changeMapRequest("scr00")) // it has a script
	refused("a map that only game masters may name", goTo(town, 0, 0))
	c.send(walkTo(t, -2000, -90))
	refused("too far away", changeMapRequest("west00"))
	c.expectSilence()

	c.send(walkTo(t, -2100, -90))
	c.send(changeMapRequest("west00"))
	if got := hex.EncodeToString(c.receive()); got != warpHex(forest2, 1, 1100, "") {
		t.Errorf("close enough: got %s", got)
	}
	c.receiveAll(quietPeriod)
	c.send(changeMapRequest("east00")) // until it says that it loaded the new map
	c.expect(enabled)
}

func TestChalkboardAndMarket(t *testing.T) {
	ts := startServer(t, storeOn(forest1, nil), realMaps(t), fakeData{}, nil)
	c, _ := ts.enter(t, 20, 200)
	ts.change(t, 200, func(p *Player) {
		p.chat.chalkboard = "Hi"
		if err := p.session.enterPortal(&gamemap.Portal{TargetMap: 910000001}); err != nil {
			t.Error(err)
		}
	})
	c.expect(hex.EncodeToString(chat.ServerNotice(chat.NoticePinkText, "You cannot enter this map with the chalkboard opened.").Bytes()))
	c.expect(enabled)
	c.send(mapLoaded())
	c.send(walkTo(t, -2670, -90))
	c.send(changeMapRequest("west00"))
	got, _ := c.receiveAll(quietPeriod)
	if b := packetsOf(got, opcodes.Send_CHALKBOARD); len(b) != 1 {
		t.Errorf("chalkboards after a warp: %v", b)
	}
}

func TestRespawn(t *testing.T) {
	// Henesys is the town of the map east of it.
	ts := startServer(t, storeOn(100010000, func(p *Player) { p.Char.HP = 0 }), realMaps(t), fakeData{}, nil)
	c, _ := ts.enter(t, 20, 200)
	c.send(mapLoaded())
	c.receiveAll(quietPeriod) // the monsters
	c.send(goTo(0, 1, 0))     // it asks for a Wheel of Fortune, too
	got, _ := c.receiveAll(quietPeriod)
	if len(got) < 3 {
		t.Fatalf("got %x", got)
	}
	portal := got[0][15]
	if s := hex.EncodeToString(got[0]); s != warpHex(town, portal, 0, "") || portal > 19 {
		t.Errorf("warp %s", s)
	}
	last := fmt.Sprintf("%x", got[len(got)-2:])
	if want := "[1f0001000400003200 " + enabled + "]"; last != want {
		t.Errorf("at the end %s, want %s", last, want)
	}
	ts.change(t, 200, func(p *Player) {
		if p.Char.HP != 50 || p.Char.MapID != town || p.Map.ID() != town {
			t.Errorf("HP %d on map %d", p.Char.HP, p.Char.MapID)
		}
	})
}

func TestGameMasterNamesTheMap(t *testing.T) {
	ts := startServer(t, storeOn(forest1, nil), realMaps(t), fakeData{}, nil)
	c, _ := ts.enter(t, 1, 1)
	c.send(mapLoaded())
	c.send(goTo(123, 0, 0))
	c.expect(enabled)
	if got := ts.mapOf(t, 1); got != forest1 {
		t.Errorf("a map that does not exist: went to %d", got)
	}
	c.send(goTo(town, 0, 1, 100, 0, 0, 0, 0xce, 0xff, 0xff, 0xff)) // following someone at 100, -50
	got, _ := c.receiveAll(quietPeriod)
	if want := warpHex(town, 0, 50, "01"+"64000000"+"ceffffff"); len(got) == 0 || hex.EncodeToString(got[0]) != want {
		t.Fatalf("\n got %x\nwant %s", got, want)
	}
	if got := hex.EncodeToString(got[len(got)-1]); got != enabled {
		t.Errorf("at the end %s", got)
	}
	c.send(mapLoaded())
	c.send(goTo(forest1, 0, 0)) // the following is over
	c.expect(warpHex(forest1, 0, 50, ""))
}

func TestLeavingTheCashShop(t *testing.T) {
	ts := startServer(t, newFakeStore(), testMaps, fakeData{}, nil)
	c, _ := ts.enter(t, 20, 200)
	c.send(mapLoaded())
	c.send(request(opcodes.Recv_CHANGE_MAP))
	if got, closed := c.receiveAll(answerWait); !closed || len(got) > 0 {
		t.Errorf("got %x, closed: %v", got, closed)
	}
}

func TestIntroLeadsTo(t *testing.T) {
	for _, tt := range []struct {
		from, to int32
		want     bool
	}{
		{0, 10000, true},
		{0, 20000, false},
		{2010000, lithHarbor, true},
		{2010000, town, false},
		{913040100, ereve, true},
		{913040100, 913040106, true},
		{913040100, town, false},
		{914090010, 914090011, true},
		{914090010, 914090013, true},
		{914090010, aranIntro, true},
		{914090010, 914090014, false},
		{1020100, 1020000, true},
		{1020100, 1010000, false},
		{980040100, witchTowerEntrance, true},
		{980045000, witchTowerEntrance, true},
		{980046000, witchTowerEntrance, false},
		{town, 10000, false},
	} {
		if got := introLeadsTo(tt.from, tt.to); got != tt.want {
			t.Errorf("%d to %d: %v", tt.from, tt.to, got)
		}
	}
}
