package channel

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// lateServer is a server with a free market room and the given maps, which have what
// their gamemap.Map says.
func lateServer(t *testing.T, lands map[int32]*gamemap.Map) (*testServer, *fakeStore) {
	t.Helper()
	maps := mobMaps{}
	for _, id := range []int32{100000000, 910000001} {
		maps[id] = newMobMap(id)
	}
	for id, land := range lands {
		m := newMobMap(id)
		land.ID, land.Footholds = int(id), m.m.Footholds
		m.m = land
		maps[id] = m
	}
	fs := newFakeStore()
	return startServer(t, fs, maps, fakeData{}, nil), fs
}

// lateEnter puts a new character on a map and returns its client and what that got.
func lateEnter(t *testing.T, ts *testServer, fs *fakeStore, id, mapID int32, change func(*Player)) (*testClient, [][]byte) {
	t.Helper()
	mk := newEconPlayer(id, id+1000, "Late"+string(rune('A'+id%26)), mapID, packet.Point{X: 10, Y: 100})
	fs.players[id] = func() *Player {
		p := mk()
		if change != nil {
			change(p)
		}
		return p
	}
	return ts.enter(t, id+1000, id)
}

func hexText(s string) string {
	w := packet.NewWriter()
	w.WriteMapleString(s)
	return hex.EncodeToString(w.Bytes())
}

// spawnOf returns the SPAWN_PLAYER that shows a character, in hex.
func spawnOf(t *testing.T, packets [][]byte, id int32) string {
	t.Helper()
	for _, p := range packetsOf(packets, opcodes.Send_SPAWN_PLAYER) {
		if p[4:12] == hexInt(id) {
			return p
		}
	}
	t.Fatalf("character %d was not shown", id)
	return ""
}

func onPlayer(t *testing.T, ts *testServer, id int32, do func(*Player)) {
	t.Helper()
	inspectPlayer(t, ts, id, func(p *Player) bool { do(p); return true })
}

// bare is what Java writes between the guild and the job for a player without buffs, see
// PacketCreator.java writeForeignBuffs.
var bare = "00000000" + "0000fc01" + "00000000" + "00000000" + "0000" + strings.Repeat("00", 13+2+13+2+13+2+13+13+7+13+4+13+2)

// PacketCreator.java spawnPlayerMapObject: guild, mount, chalkboard and team.
func TestSpawnPlayerShowsGuildMountChalkboardAndTeam(t *testing.T) {
	ts, fs := lateServer(t, nil)
	hub := ts.social()
	hub.mu.Lock()
	hub.guilds[7] = &socialGuild{id: 7, name: "Voyagers", logoBG: 1001, logoBGColor: 3, logo: 4002, logoColor: 9}
	hub.guildByChar[301] = 7
	hub.mu.Unlock()

	owner, _ := lateEnter(t, ts, fs, 301, 100000000, func(p *Player) {
		p.Char.Mount = character.Mount{Level: 2, Exp: 3, Tiredness: 4}
	})
	onPlayer(t, ts, 301, func(p *Player) {
		p.misc2.team = 1
		p.session.writeChalkboard("Selling")
	})
	_, packets := lateEnter(t, ts, fs, 302, 100000000, nil)

	got := spawnOf(t, packets, 301)
	guild := hexText("Voyagers") + "e903" + "03" + "a20f" + "09"
	if want := hexText("LateP") + guild + bare + "0000"; !strings.Contains(got, want) {
		t.Errorf("guild: %s\nwant %s", got, want)
	}
	// end of pets, mount, no room, the chalkboard
	if want := "00" + "02000000" + "03000000" + "04000000" + "00" + "01" + hexText("Selling"); !strings.Contains(got, want) {
		t.Errorf("mount and chalkboard: %s\nwant %s", got, want)
	}
	if !strings.HasSuffix(got, "01") {
		t.Errorf("team: %s", got)
	}
	if found := packetsOf(packets, opcodes.Send_CHALKBOARD); len(found) != 0 {
		t.Errorf("Java sends no CHALKBOARD for others: %v", found)
	}

	// Clearing it takes it off what the next one sees.
	owner.send(request(opcodes.Recv_CLOSE_CHALKBOARD))
	waitFor(t, func() bool { return inspectPlayer(t, ts, 301, func(p *Player) bool { return p.chat.chalkboard == "" }) })
	_, packets = lateEnter(t, ts, fs, 303, 100000000, nil)
	if got := spawnOf(t, packets, 301); strings.Contains(got, hexText("Selling")) {
		t.Errorf("chalkboard still shown: %s", got)
	}
}

// PacketCreator.java updatePlayerShopBox, spawnHiredMerchantBox; MapleMap.java
// sendObjectPlacement; Character.java closePlayerShop.
func TestLateArrivalSeesShopsAndMerchants(t *testing.T) {
	ts, fs := lateServer(t, nil)
	owner, _ := lateEnter(t, ts, fs, 311, 910000001, func(p *Player) {
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5140000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 10))
	})
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(4)
	w.WriteMapleString("Potions")
	_ = w.WriteByte(0)
	w.WriteShort(1)
	w.WriteInt(5140000)
	owner.send(w)
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piAddItem)
	_ = w.WriteByte(byte(character.InventoryUse))
	w.WriteShort(1)
	w.WriteShort(1)
	w.WriteShort(10)
	w.WriteInt(50)
	owner.send(w)
	owner.receiveAll(quietPeriod)

	// Two merchants: only an opened one is on the map (PlayerInteractionHandler.java OPEN_CASH).
	ts.mu.Lock()
	ownerMember := ts.player(0, 311)
	ts.mu.Unlock()
	hub := economyOf(ts.Server)
	hub.mu.Lock()
	shopID := hub.playerShopByChar[311].objID
	for i, open := range []bool{true, false} {
		id := int32(900 + i)
		hub.hiredMerchants[id] = &hiredMerchant{objID: id, at: channelKey{0, 1}, mapID: 910000001, pos: packet.Point{X: 500, Y: 100},
			itemID: 5030000, ownerID: 800 + id, ownerName: "Away", ownerMember: ownerMember, description: "Ores", open: open}
	}
	hub.mu.Unlock()

	_, packets := lateEnter(t, ts, fs, 312, 910000001, nil)
	// 4, id, description, no password, item % 100, no visitor of 3, 0
	sign := "04" + hexInt(shopID) + hexText("Potions") + "00" + "00" + "00" + "03" + "00"
	boxes := packetsOf(packets, opcodes.Send_UPDATE_CHAR_BOX)
	if len(boxes) != 1 || boxes[0][4:] != hexInt(311)+sign {
		t.Errorf("shop boxes %v, want %s", boxes, hexInt(311)+sign)
	}
	if got := spawnOf(t, packets, 311); !strings.Contains(got, sign) {
		t.Errorf("SPAWN_PLAYER without the sign: %s", got)
	}
	merchants := packetsOf(packets, opcodes.Send_SPAWN_HIRED_MERCHANT)
	want := hexInt(1700) + hexInt(5030000) + "f401" + "6400" + "0000" + hexText("Away") + "05" + hexInt(900) +
		hexText("Ores") + "00" + "0104"
	if len(merchants) != 1 || merchants[0][4:] != want {
		t.Errorf("merchants %v, want %s", merchants, want)
	}

	// The owner goes: the shop closes and what was in it goes back.
	var saved *Player
	onPlayer(t, ts, 311, func(p *Player) { saved = p })
	_ = owner.conn.Close()
	waitFor(t, func() bool { return ts.playerCount() == 1 })
	hub.mu.Lock()
	shops := len(hub.playerShops) + len(hub.playerShopByChar)
	hub.mu.Unlock()
	if shops != 0 {
		t.Errorf("%d shop entries left", shops)
	}
	if n := saved.Char.Inventory(character.InventoryUse).CountByID(2000000); n != 10 {
		t.Errorf("owner has %d potions, want 10", n)
	}
}

// A warp closes the rooms, see Character.java changeMapInternal.
func TestChangeMapClosesShop(t *testing.T) {
	ts, fs := lateServer(t, nil)
	owner, _ := lateEnter(t, ts, fs, 321, 910000001, nil)
	ts.mu.Lock()
	m := ts.player(0, 321)
	ts.mu.Unlock()
	hub := economyOf(ts.Server)
	hub.mu.Lock()
	shop := &playerShop{objID: 5, mapID: 910000001, ownerID: 321, ownerMember: m, open: true, banned: map[string]bool{}}
	hub.playerShops[5], hub.playerShopByChar[321] = shop, shop
	hub.mu.Unlock()
	viewer, _ := lateEnter(t, ts, fs, 322, 910000001, nil)
	owner.receiveAll(quietPeriod)

	onPlayer(t, ts, 321, func(p *Player) {
		if err := p.session.changeMap(100000000, portalByID(0)); err != nil {
			t.Error(err)
		}
	})
	packets, _ := viewer.receiveAll(quietPeriod)
	if boxes := packetsOf(packets, opcodes.Send_UPDATE_CHAR_BOX); len(boxes) != 1 || boxes[0][4:] != hexInt(321)+"00" {
		t.Errorf("box removal %v", boxes)
	}
}

// PacketCreator.java addAnnounceBox(MiniGame) as spawnPlayerMapObject calls it.
func TestSpawnPlayerShowsMiniGame(t *testing.T) {
	ts, fs := lateServer(t, nil)
	lateEnter(t, ts, fs, 331, 100000000, nil)
	ts.mu.Lock()
	m := ts.player(0, 331)
	ts.mu.Unlock()
	hub := economyOf(ts.Server)
	g := &miniGame{objID: 77, mapID: 100000000, isOmok: false, pieceType: 2, description: "Cards", password: "x",
		ownerID: 331, ownerMember: m}
	hub.mu.Lock()
	hub.miniGames[77], hub.miniGameByChar[331] = g, g
	hub.mu.Unlock()

	head := "02" + hexInt(77) + hexText("Cards") + "01" + "02"
	for i, c := range []struct {
		visitor, started bool
		want             string
	}{
		{false, false, head + "01" + "02" + "00"},
		{true, false, head + "02" + "02" + "00"},
		{true, true, head + "02" + "02" + "01"},
	} {
		hub.mu.Lock()
		g.visitorMember, g.progress = nil, 0
		if c.started {
			g.progress = 1
		}
		if c.visitor {
			g.visitorMember = m
		}
		hub.mu.Unlock()
		_, packets := lateEnter(t, ts, fs, 332+int32(i), 100000000, nil)
		if got := spawnOf(t, packets, 331); !strings.Contains(got, c.want) {
			t.Errorf("case %d: %s\nwant %s", i, got, c.want)
		}
	}
}

// MapleMap.java addPlayer: forced equips, godly stats and the clock, in that order.
func TestEnterMapForcedEquipStatsAndClock(t *testing.T) {
	ts, fs := lateServer(t, map[int32]*gamemap.Map{
		200000001: {FieldType: 81},
		200000002: {FieldType: 4},
		914000200: {HasClock: true},
	})
	entry := func(id, mapID int32) []string {
		_, packets := lateEnter(t, ts, fs, id, mapID, nil)
		var got []string
		for _, p := range packets {
			switch opcodeOf(p) {
			case opcodes.Send_FORCED_MAP_EQUIP, opcodes.Send_COCONUT_SCORE, opcodes.Send_FORCED_STAT_RESET,
				opcodes.Send_FORCED_STAT_SET, opcodes.Send_CLOCK:
				got = append(got, opcodeOf(p).String()+" "+hex.EncodeToString(p[2:]))
			}
		}
		return got
	}
	line := func(op opcodes.SendOpcode, body string) string { return op.String() + " " + body }
	reset := line(opcodes.Send_FORCED_STAT_RESET, "")
	now := testNow.Local()
	clock := hex.EncodeToString([]byte{1, byte(now.Hour()), byte(now.Minute()), byte(now.Second())})

	for _, c := range []struct {
		mapID int32
		want  []string
	}{
		{100000000, []string{reset}},
		{200000001, []string{line(opcodes.Send_FORCED_MAP_EQUIP, ""), reset}},
		{200000002, []string{line(opcodes.Send_COCONUT_SCORE, "00000000"), line(opcodes.Send_FORCED_MAP_EQUIP, "00"), reset}},
		{914000200, []string{reset,
			line(opcodes.Send_FORCED_STAT_SET, "1f0f0000e703e703e703e703ff00e703e703788c"),
			line(opcodes.Send_CLOCK, clock)}},
	} {
		got := entry(c.mapID%1000+400+c.mapID/100000000, c.mapID)
		if strings.Join(got, "; ") != strings.Join(c.want, "; ") {
			t.Errorf("map %d: %v, want %v", c.mapID, got, c.want)
		}
	}
}

// MapleMap.java sendNightEffect: the layers of type 3 and more.
func TestNightEffect(t *testing.T) {
	ts, fs := lateServer(t, map[int32]*gamemap.Map{200000003: {BackTypes: map[int]int{0: 0, 2: 3, 5: 4, 6: 2}}})
	client, _ := lateEnter(t, ts, fs, 341, 200000003, nil)
	onPlayer(t, ts, 341, func(p *Player) { ts.broadcastNightEffect(p) })
	packets, _ := client.receiveAll(quietPeriod)
	want := []string{"01" + "00000000" + "02" + "00000000", "01" + "00000000" + "05" + "00000000"}
	got := packetsOf(packets, opcodes.Send_SET_BACK_EFFECT)
	if len(got) != 2 || got[0][4:] != want[0] || got[1][4:] != want[1] {
		t.Errorf("night: %v, want %v", got, want)
	}
}

// MapleMap.java addPlayer, sendObjectPlacement, removePlayer and MoveDragonHandler.java:
// others see an Evan's dragon where it is.
func TestOthersSeeDragon(t *testing.T) {
	ts, fs := lateServer(t, nil)
	evan := func(p *Player) { p.Char.Job = 2200 }
	owner, _ := lateEnter(t, ts, fs, 351, 100000000, evan)
	first, packets := lateEnter(t, ts, fs, 352, 100000000, nil)
	// PlayerLoggedinHandler.java makes the dragon after addPlayer: not on the map yet.
	if got := packetsOf(packets, opcodes.Send_SPAWN_DRAGON); len(got) != 0 {
		t.Fatalf("dragon at login %v", got)
	}
	warp := func(to int32) {
		onPlayer(t, ts, 351, func(p *Player) {
			if err := p.session.changeMap(to, portalByID(0)); err != nil {
				t.Error(err)
			}
		})
	}
	warp(910000001)
	stays, _ := lateEnter(t, ts, fs, 354, 100000000, nil)
	first.receiveAll(quietPeriod)
	stays.receiveAll(quietPeriod)
	warp(100000000) // at portal 0
	packets, _ = stays.receiveAll(quietPeriod)
	// owner id, x, y, stance, job
	at := hexInt(351) + hexInt(0) + hexInt(0) + "00" + "9808"
	if got := packetsOf(packets, opcodes.Send_SPAWN_DRAGON); len(got) != 1 || got[0][4:] != at {
		t.Fatalf("dragon on the new map %v, want %s", got, at)
	}
	owner.receiveAll(quietPeriod)
	first.receiveAll(quietPeriod)

	w := request(opcodes.Recv_MOVE_DRAGON)
	w.WritePos(packet.Point{X: 10, Y: 100})
	path, err := hex.DecodeString("01" + "00" + "2c01" + "9cff" + "00000000" + "0700" + "05" + "6400")
	if err != nil {
		t.Fatal(err)
	}
	w.WriteBytes(path)
	owner.send(w)
	packets, _ = first.receiveAll(quietPeriod)
	if findPacket(packets, opcodes.Send_MOVE_DRAGON) == nil {
		t.Fatal("no MOVE_DRAGON")
	}
	_, packets = lateEnter(t, ts, fs, 353, 100000000, nil)
	moved := hexInt(351) + hexInt(300) + hexInt(-100) + "05" + "9808"
	if got := packetsOf(packets, opcodes.Send_SPAWN_DRAGON); len(got) != 1 || got[0][4:] != moved {
		t.Errorf("moved dragon %v, want %s", got, moved)
	}

	warp(910000001)
	packets, _ = first.receiveAll(quietPeriod)
	if got := packetsOf(packets, opcodes.Send_REMOVE_DRAGON); len(got) != 1 || got[0][4:] != hexInt(351) {
		t.Errorf("remove dragon %v", got)
	}
}

// HiredMerchant.java getShopRoomInfo, in PacketCreator.java updateHiredMerchantBox: the
// visitors of three or four places, and full while closed.
func TestMerchantBoxRoomInfo(t *testing.T) {
	hm := &hiredMerchant{ownerID: 1, objID: 2, itemID: 5030001, description: "d", open: true}
	hm.visitors[1] = &shopVisitor{}
	head := hexInt(1) + "05" + hexInt(2) + hexText("d") + "01"
	for _, want := range []string{head + "01" + "04", head + "04" + "04"} {
		if got := hex.EncodeToString(updateHiredMerchantBoxPacket(hm).Bytes()[2:]); got != want {
			t.Errorf("box %s, want %s", got, want)
		}
		hm.inMaintenance = true
	}
}
