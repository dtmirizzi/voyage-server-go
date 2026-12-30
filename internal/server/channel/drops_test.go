package channel

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// dropMap is a map whose ground, at 100, holds what falls on it.
func dropMap(id int32, spawns ...gamemap.LifeSpawn) mobMap {
	m := newMobMap(id, spawns...)
	d := m.m
	d.Bounds = gamemap.Rect{X: -1000, Y: -1000, Width: 2000, Height: 2000}
	d.DropMinX, d.DropMaxX = -900, 900
	return m
}

// dropGame is a server with a snail at 10 on map 1, a clock, and no luck.
type dropGame struct {
	*testServer
	store *shopStore
	ahead *atomic.Int64
}

func newDropGame(t *testing.T, drops []MobDrop, change func(*Player), maps mobMaps) dropGame {
	t.Helper()
	if maps == nil {
		maps = mobMaps{1: dropMap(1, snail(10, 0))}
	}
	store := &shopStore{fakeStore: storeOn(1, change), drops: drops}
	ahead := new(atomic.Int64)
	ts := startServer(t, store, maps, bagGame(t, new(int32)), func(srv *Server) {
		srv.now = func() time.Time { return testNow.Add(time.Duration(ahead.Load())) }
	})
	return dropGame{ts, store, ahead}
}

func (g dropGame) wait(d time.Duration) { g.ahead.Add(int64(d)) }

func (g dropGame) kill(c *testClient) {
	c.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob, []int32{15}}))
}

func pickup(oid int32) *packet.Writer {
	w := request(opcodes.Recv_ITEM_PICKUP)
	w.WriteByteInt(0)
	w.WriteInt(0)
	w.WritePos(packet.Point{})
	w.WriteInt(oid)
	w.WriteInt(0)
	return w
}

// dropped is DROP_ITEM_FROM_MAPOBJECT; from is empty for what lies there already.
func dropped(how string, oid int32, meso bool, id, owner int32, kind string, x, y int, dropper int32, from string, byPlayer bool) string {
	s := "0c01" + how + le32(oid) + map[bool]string{true: "01", false: "00"}[meso] + le32(id) + le32(owner) + kind + le16(x) + le16(y) + le32(dropper) + from
	if !meso {
		s += "008005bb46e61702"
	}
	return s + map[bool]string{true: "00", false: "01"}[byPlayer]
}

func removed(oid, by int32) string { return "0d01" + "02" + le32(oid) + le32(by) }
func expired(oid int32) string     { return "0d01" + "00" + le32(oid) }

func looted(id int32, n int) string { return "2700" + "0000" + le32(id) + le32(int32(n)) }

const unavailable = "270000fe"

func dropPackets(packets [][]byte) (all []string) {
	for _, p := range packets {
		switch opcodeOf(p) {
		case opcodes.Send_DROP_ITEM_FROM_MAPOBJECT, opcodes.Send_REMOVE_ITEM_FROM_MAP:
			all = append(all, hex.EncodeToString(p))
		}
	}
	return all
}

func expectDrops(t *testing.T, who string, c *testClient, want ...string) {
	t.Helper()
	got, _ := c.receiveAll(quietPeriod)
	if all := dropPackets(got); strings.Join(all, "\n") != strings.Join(want, "\n") {
		t.Fatalf("%s\n got %v\nwant %v", who, all, want)
	}
}

func TestMobDrops(t *testing.T) {
	g := newDropGame(t, []MobDrop{{4000000, 999999, 1, 1, 0}, {0, 400000, 4, 6, 0}, {2000000, 0, 1, 1, 0}}, nil, nil)
	g.store.global = []GlobalDrop{{MobDrop{4031865, 1, 1, 1, 0}, -1}, {MobDrop{4031865, 1, 1, 1, 0}, 5}}
	evan, _ := g.enter(t, 20, 200)
	spouse, _ := g.enter(t, 21, 210)
	evan.receiveAll(quietPeriod)
	g.kill(evan)
	first := int32(firstMob) + 1
	// The first falls where the snail was, the next to its right, then left. The snail stood
	// just above the ground.
	from := le16(10) + le16(99) + le16(300)
	drops := func(kind string) []string {
		return []string{
			dropped("01", first, true, 4, 200, kind, 10, 100, firstMob, from, false),
			dropped("01", first+1, false, 4000000, 200, kind, 35, 100, firstMob, from, false),
			dropped("01", first+2, false, 4031865, 200, kind, -15, 100, firstMob, from, false),
		}
	}
	expectDrops(t, "the owner", evan, drops("02")...)
	expectDrops(t, "someone else", spouse, drops("00")...)

	// It can't be taken while it falls, nor by others for a while.
	evan.send(pickup(first))
	expectHexes(t, "at once", evan, enabled)
	g.wait(time.Second)
	spouse.send(pickup(first))
	expectHexes(t, "someone else's", spouse, enabled)
	spouse.send(pickup(99999))
	expectHexes(t, "nothing", spouse, enabled)
	evan.send(pickup(first))
	expectHexes(t, "mesos", evan, stats("01", le32(0x40000), le32(987654325)), "2700"+"00"+"0100"+le32(4)+"0000", removed(first, 200), enabled)
	evan.send(pickup(first + 1))
	expectHexes(t, "an item", evan, quantity(4, 24, 101), looted(4000000, 1), removed(first+1, 200), enabled)
	expectHexes(t, "who sees it", spouse, removed(first, 200), removed(first+1, 200))
	g.wait(ownedFor)
	spouse.send(pickup(first + 2))
	expectHexes(t, "after a while", spouse, removed(first+2, 210), enabled)
	g.store.mu.Lock()
	defer g.store.mu.Unlock()
	if g.store.nx[21] != 100 {
		t.Errorf("NX %v", g.store.nx)
	}
}

func dropMesos(n int32) *packet.Writer {
	w := request(opcodes.Recv_MESO_DROP)
	w.WriteInt(0)
	w.WriteInt(n)
	return w
}

func TestPlayerDrops(t *testing.T) {
	g := newDropGame(t, nil, func(p *Player) {
		p.Char.Meso = 1000
		for slot, id := range []int32{4000000, 4000100, 4000101, 2070000} {
			it := character.NewItem(id, int16(slot+1), 10)
			p.Char.Inventory(it.InventoryType()).AddItemFromDB(it)
		}
	}, nil)
	evan, _ := g.enter(t, 20, 200)
	oid := int32(firstMob) + 1
	at := le16(0) + le16(0)
	lies := func(how string, oid int32, meso bool, id int32) string {
		return dropped(how, oid, meso, id, 200, "02", 0, 100, 200, at+le16(0), true)
	}
	evan.send(moveItem(4, 1, 0, 4))
	expectHexes(t, "a part", evan, changes(1, "0104"+"0100"+"0600"), lies("01", oid, false, 4000000), lies("00", oid, false, 4000000))
	g.wait(time.Second)
	evan.send(moveItem(4, 2, 0, 10))
	expectHexes(t, "what can't be traded", evan, changes(1, "0304"+"0200"),
		dropped("03", oid+1, false, 4000100, 200, "02", 0, 100, 200, at+le16(0), false))
	g.wait(time.Second)
	evan.send(moveItem(2, 4, 0, 1))
	expectHexes(t, "stars go all at once", evan, changes(1, "0302"+"0400"), lies("01", oid+2, false, 2070000), lies("00", oid+2, false, 2070000))
	g.wait(time.Second)
	for _, w := range []*packet.Writer{moveItem(4, 1, 0, 7), moveItem(4, 1, 0, -1), moveItem(4, 9, 0, 1), dropMesos(9), dropMesos(1001), dropMesos(50001), dropMesos(-10)} {
		evan.send(w)
		expectHexes(t, "too much", evan, enabled)
		g.wait(time.Second)
	}
	evan.send(dropMesos(100))
	expectHexes(t, "mesos", evan, stats("01", le32(0x40000), le32(900)), lies("01", oid+3, true, 100))

	// Who comes later sees it lie there, and may take it. Spouse has one of the only kind.
	spouse, packets := g.enter(t, 21, 210)
	want := []string{
		dropped("02", oid, false, 4000000, 200, "00", 0, 100, 200, "", true),
		dropped("02", oid+2, false, 2070000, 200, "00", 0, 100, 200, "", true),
		dropped("02", oid+3, true, 100, 200, "00", 0, 100, 200, "", true),
	}
	for i := range want { // free for all from the start
		want[i] = strings.Replace(want[i], le32(200)+"00", le32(200)+"02", 1)
	}
	if got := dropPackets(packets); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("\n got %v\nwant %v", got, want)
	}
	g.wait(time.Second)
	spouse.send(pickup(oid))
	expectHexes(t, "stacked", spouse, quantity(4, 1, 14), looted(4000000, 4), removed(oid, 210), enabled)

	// The rest is swept up in time.
	evan.receiveAll(quietPeriod)
	g.wait(180*time.Second + time.Second)
	g.mu.Lock()
	g.expireDrops(g.fields[fieldKey{0, 1, 1, 0}])
	g.mu.Unlock()
	expectHexes(t, "expired", evan, expired(oid+2), expired(oid+3))
}

// A game master of low rank gives nothing away.
func TestDropRank(t *testing.T) {
	g := newDropGame(t, nil, func(p *Player) {
		p.Char.GMLevel = 2
		p.Char.Inventory(character.InventoryEtc).AddItemFromDB(character.NewItem(4000000, 1, 1))
	}, nil)
	evan, _ := g.enter(t, 20, 200)
	evan.send(moveItem(4, 1, 0, 1))
	expectHexes(t, "an item", evan, pinkText("You cannot drop items at your GM level."), enabled)
	evan.send(dropMesos(100))
	expectHexes(t, "mesos", evan, pinkText("You cannot drop mesos at your GM level."), enabled)
}

func TestPickupLimits(t *testing.T) {
	g := newDropGame(t, []MobDrop{{4000000, 999999, 1, 1, 0}}, func(p *Player) {
		etc := p.Char.Inventory(character.InventoryEtc)
		if p.Char.ID == 200 {
			etc.SetSlotLimit(1)
			etc.AddItemFromDB(character.NewItem(4000101, 1, 1))
		} else {
			etc.AddItemFromDB(character.NewItem(4000000, 1, 199))
			etc.AddItemFromDB(character.NewItem(4000101, 2, 1))
		}
	}, nil)
	evan, _ := g.enter(t, 20, 200)
	spouse, _ := g.enter(t, 21, 210)
	g.kill(evan)
	oid := int32(firstMob) + 1
	evan.receiveAll(quietPeriod)
	spouse.receiveAll(quietPeriod)
	g.wait(time.Second)
	evan.send(pickup(oid))
	expectHexes(t, "no space", evan, full, "270000ff", enabled)
	g.wait(ownedFor)

	// It stays there, until someone who is close takes it.
	spouse.send(walkTo(t, 899, 0))
	spouse.receiveAll(quietPeriod)
	spouse.send(pickup(oid))
	expectHexes(t, "too far away", spouse, enabled)
	spouse.send(walkTo(t, 30, 0))
	spouse.receiveAll(quietPeriod)
	spouse.send(pickup(oid))
	expectHexes(t, "close", spouse, quantity(4, 1, 200), looted(4000000, 1), removed(oid, 210), enabled)

	// One of a kind.
	evan.receiveAll(quietPeriod)
	g.mu.Lock()
	f := g.fields[fieldKey{0, 1, 1, 0}]
	d := newDrop(character.NewItem(4000101, 0, 1), 0, 200, g.now())
	d.kind = dropFree
	g.addDrop(f, d, packet.Point{}, 0)
	for range shippedGame.ItemLimitOnMap - 1 {
		g.addDrop(f, newDrop(nil, 5, 200, g.now()), packet.Point{}, 0)
	}
	if len(f.drops) != shippedGame.ItemLimitOnMap || f.drops[0] != d {
		t.Errorf("%d drops", len(f.drops))
	}
	g.mu.Unlock()
	spouse.receiveAll(quietPeriod)
	g.wait(time.Second)
	spouse.send(pickup(d.oid))
	expectHexes(t, "a second one", spouse, full, "270000ff", enabled)
	g.mu.Lock()
	g.addDrop(f, newDrop(nil, 5, 200, g.now()), packet.Point{}, 0)
	if len(f.drops) != shippedGame.ItemLimitOnMap || f.drops[0] == d {
		t.Errorf("%d drops, and the oldest is still there", len(f.drops))
	}
	g.mu.Unlock()
}

// What a quest asks for drops for those who are on it, and only they see it. Quest 100 wants
// 3 of 4000001.
func TestQuestDrops(t *testing.T) {
	quest := func(id int32) func(*Player) {
		return func(p *Player) {
			if p.Char.ID == id {
				p.Quests = append(p.Quests, &Quest{ID: 100, Status: questStarted})
			}
		}
	}
	table := []MobDrop{{4000001, 999999, 1, 1, 100}}
	oid := int32(firstMob) + 1

	g := newDropGame(t, table, quest(0), nil)
	evan, _ := g.enter(t, 20, 200)
	g.kill(evan)
	expectDrops(t, "nobody is on it", evan)

	g = newDropGame(t, table, quest(210), nil)
	evan, _ = g.enter(t, 20, 200)
	spouse, _ := g.enter(t, 21, 210)
	spouse.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob, []int32{1}}))
	spouse.receiveAll(quietPeriod)
	evan.receiveAll(quietPeriod)
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob, []int32{14}}))
	expectDrops(t, "who is not on it", evan)
	from := le16(10) + le16(99) + le16(300)
	expectDrops(t, "who is", spouse, dropped("01", oid, false, 4000001, 200, "00", 10, 100, firstMob, from, false))
	g.wait(time.Second)
	evan.send(pickup(oid))
	expectHexes(t, "the owner has no use for it", evan, unavailable, enabled)
	g.wait(ownedFor)
	spouse.send(pickup(oid))
	got, _ := spouse.receiveAll(quietPeriod)
	if all := hexes(got); len(all) < 2 || all[len(all)-2] != removed(oid, 210) {
		t.Errorf("got %v", all)
	}
}

func TestPickUpCard(t *testing.T) {
	g := newDropGame(t, []MobDrop{{2380000, 999999, 1, 1, 0}}, func(p *Player) { p.Cards = nil; p.Char.HP = 100 }, nil)
	evan, _ := g.enter(t, 20, 200)
	spouse, _ := g.enter(t, 21, 210)
	g.kill(evan)
	evan.receiveAll(quietPeriod)
	spouse.receiveAll(quietPeriod)
	oid := int32(firstMob) + 1
	g.wait(time.Second)
	evan.send(pickup(oid))
	got, _ := evan.receiveAll(quietPeriod)
	all := strings.Join(hexes(got), " ")
	card := le16(int(opcodes.Send_MONSTER_BOOK_SET_CARD)) + "01" + le32(2380000) + le32(1)
	shown := le16(int(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)) + "0d"
	if !strings.HasSuffix(all, card+" "+shown+" "+removed(oid, 200)+" "+enabled) {
		t.Errorf("got %s", all)
	}
	expectHexes(t, "the others", spouse, le16(int(opcodes.Send_SHOW_FOREIGN_EFFECT))+le32(200)+"0d", removed(oid, 200))
}

func TestCatchMonster(t *testing.T) {
	scorpion := snail(10, -1)
	scorpion.ID = 9300157
	g := newDropGame(t, nil, func(p *Player) {
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(2270002, 1, 5))
	}, mobMaps{1: dropMap(1, scorpion)})
	evan, _ := g.enter(t, 20, 200)
	try := func() *packet.Writer {
		w := useItem(opcodes.Recv_USE_CATCH_ITEM, 1, 2270002)
		w.WriteInt(firstMob)
		return w
	}
	evan.send(try())
	expectHexes(t, "too strong", evan, le16(int(opcodes.Send_BRIDLE_MOB_CATCH_FAIL))+"000000000000000000", enabled)
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob, []int32{12}}))
	evan.receiveAll(quietPeriod)
	g.wait(time.Second)
	evan.send(try())
	got, _ := evan.receiveAll(quietPeriod)
	all := strings.Join(hexes(got), " ")
	caught := le16(int(opcodes.Send_CATCH_MONSTER_WITH_ITEM)) + le32(firstMob) + le32(2270002) + "01"
	if !strings.HasPrefix(all, caught) || !strings.Contains(all, changes(1, "0102"+"0100"+"0400")+" "+newStack(4, 1, 4031868, 1)) {
		t.Errorf("got %s", all)
	}
	g.fieldOf(t, 1, func(f *field) {
		if f.mob(firstMob) != nil {
			t.Error("it is still there")
		}
	})
}

// The whole way in the real game: a snail dies, what it drops is picked up and is still there
// after a relog.
func TestSnailDropInDatabase(t *testing.T) {
	const snailShell = 4000019
	assets := assetsDir(t)
	db := openTestDB(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	account, id := addThrowaway(t, db)
	t.Cleanup(func() { // before addThrowaway's own cleanup
		for _, query := range []string{
			"DELETE FROM queststatus WHERE characterid = ?", "DELETE FROM questprogress WHERE characterid = ?",
			"DELETE FROM monsterbook WHERE charid = ?",
			"DELETE e FROM inventoryequipment e JOIN inventoryitems i USING (inventoryitemid) WHERE i.characterid = ?",
			"DELETE FROM inventoryitems WHERE characterid = ?", "DELETE FROM skills WHERE characterid = ?",
		} {
			if _, err := db.sql.Exec(query, id); err != nil {
				t.Errorf("%s: %v", query, err)
			}
		}
	})
	if _, err := db.sql.ExecContext(t.Context(), "UPDATE characters SET map = 50000 WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	reg, err := gamemap.NewRegistryFromAssets(assets)
	if err != nil {
		t.Fatal(err)
	}
	game, err := OpenAssets(assets, log)
	if err != nil {
		t.Fatal(err)
	}
	ahead := new(atomic.Int64)
	ts := startServer(t, db, GameMaps{reg}, game, func(srv *Server) {
		srv.now = func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
	})
	ts.arrive(t, account)
	c := dial(t, ts.addr)
	c.send(loggedInRequest(id))
	waitFor(t, func() bool { return ts.playerCount() == 1 }) // the real map takes a while to read
	c.receiveAll(quietPeriod)

	// Snails drop a shell 6 times in 10, so kill some until one does.
	var shell *drop
	key := fieldKey{0, 1, 50000, 0}
	for range 40 {
		var oid int32
		ts.mu.Lock()
		f := ts.fields[key]
		for _, m := range f.mobs {
			if m.id == 100100 {
				oid = m.oid
			}
		}
		ts.mu.Unlock()
		if oid == 0 { // all dead: more come
			ahead.Add(int64(time.Minute))
			ts.updateFields(ts.ch)
			continue
		}
		c.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{oid, []int32{100}}))
		c.receiveAll(quietPeriod)
		ts.mu.Lock()
		for _, d := range f.drops {
			if d.id == snailShell && d.item != nil {
				shell = d
			}
		}
		ts.mu.Unlock()
		if shell != nil {
			break
		}
	}
	if shell == nil {
		t.Fatal("no snail dropped its shell")
	}
	ts.mu.Lock()
	oid, at := shell.oid, shell.at
	ts.mu.Unlock()
	ahead.Add(int64(time.Second))
	c.send(walkTo(t, int16(at.X), int16(at.Y)))
	c.receiveAll(quietPeriod)
	c.send(pickup(oid))
	got, _ := c.receiveAll(quietPeriod)
	if all := hexes(got); len(all) == 0 || !strings.Contains(strings.Join(all, " "), looted(snailShell, 1)) {
		t.Fatalf("got %v", all)
	}
	ts.memberOf(t, id).session.post(func(p *Player) { p.session.addCard(2380000) })
	c.receiveAll(quietPeriod)
	_ = c.conn.Close()
	waitFor(t, func() bool {
		state, _, err := db.AccountLoginState(context.Background(), account)
		return err == nil && state == database.NotLoggedIn
	})
	var n int
	if ok, err := db.one(t.Context(), []any{&n}, "SELECT quantity FROM inventoryitems WHERE characterid = ? AND itemid = ? AND inventorytype = 4", id, snailShell); !ok || err != nil || n != 1 {
		t.Errorf("%d in the database, %v %v", n, ok, err)
	}
	p, err := db.Player(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if it := p.Char.Inventory(character.InventoryEtc).FindByID(snailShell); it == nil || it.Quantity != 1 {
		t.Errorf("after a relog: %v", fmt.Sprint(it))
	}
	if len(p.Cards) != 1 || p.Cards[0] != (MonsterCard{ID: 2380000, Level: 1}) {
		t.Errorf("cards %v", p.Cards)
	}
}

func TestItemStoreInDatabase(t *testing.T) {
	db := openTestDB(t)
	drops, err := db.MobDrops(t.Context(), 100100)
	if i := slices.IndexFunc(drops, func(d MobDrop) bool { return d.ItemID == 4000019 }); err != nil || i < 0 || drops[i].Chance <= 0 || drops[i].Max != 1 {
		t.Errorf("a snail drops %v, %v", drops, err)
	}
	if all, err := db.GlobalDrops(t.Context()); err != nil || len(all) == 0 || all[0].Chance <= 0 {
		t.Errorf("all drop %v, %v", all, err)
	}
	var id, npc int32
	if ok, err := db.one(t.Context(), []any{&id, &npc}, "SELECT s.shopid, s.npcid FROM shops s JOIN shopitems i USING (shopid) WHERE i.price > 0 LIMIT 1"); !ok || err != nil {
		t.Fatalf("no shop: %v", err)
	}
	sh, err := db.Shop(t.Context(), id, false)
	if err != nil || sh == nil || sh.NPC != npc || len(sh.Items) == 0 {
		t.Errorf("shop %+v, %v", sh, err)
	}
	if sh, err := db.Shop(t.Context(), npc, true); err != nil || sh == nil || sh.NPC != npc {
		t.Errorf("shop of %d: %+v, %v", npc, sh, err)
	}
	if sh, err := db.Shop(t.Context(), -5, false); sh != nil || err != nil {
		t.Errorf("no shop: %+v, %v", sh, err)
	}

	account, _ := addThrowaway(t, db)
	for range 2 {
		if err := db.AddNX(t.Context(), account, 100); err != nil {
			t.Fatal(err)
		}
	}
	var nx int
	if _, err := db.one(t.Context(), []any{&nx}, "SELECT nxCredit FROM accounts WHERE id = ?", account); err != nil || nx != 200 {
		t.Errorf("%d NX, %v", nx, err)
	}
	res, err := db.sql.ExecContext(t.Context(), "INSERT INTO pets (name, level, closeness, fullness, summoned) VALUES ('zz', 1, 0, 50, 1)")
	if err != nil {
		t.Fatal(err)
	}
	pet, _ := res.LastInsertId()
	t.Cleanup(func() {
		if _, err := db.sql.Exec("DELETE FROM pets WHERE petid = ?", pet); err != nil {
			t.Errorf("pet %d is left behind: %v", pet, err)
		}
	})
	if err := db.SavePet(t.Context(), Pet{ID: int32(pet), Name: "zy", Level: 3, Tameness: 20, Fullness: 80}); err != nil {
		t.Fatal(err)
	}
	var name string
	var level, tame, fullness, out int
	if _, err := db.one(t.Context(), []any{&name, &level, &tame, &fullness, &out},
		"SELECT name, level, closeness, fullness, summoned FROM pets WHERE petid = ?", pet); err != nil || name != "zy" || level != 3 || tame != 20 || fullness != 80 || out != 0 {
		t.Errorf("%s %d %d %d %d, %v", name, level, tame, fullness, out, err)
	}
}

// Scrolls and rocks take one elsewhere, and are kept if they can't.
func TestTravelItems(t *testing.T) {
	maps := mobMaps{1: dropMap(1), 2: dropMap(2)}
	for _, m := range maps {
		m.m.ReturnMap, m.m.ForcedReturnMap = 2, gamemap.MapIDNone
		m.m.Portals = []*gamemap.Portal{{ID: 0, Name: "sp", TargetMap: gamemap.MapIDNone}}
	}
	g := newDropGame(t, nil, func(p *Player) {
		p.Char.HP, p.Char.GMLevel = 100, 0
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(2030000, 1, 5))
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(2030001, 2, 5))
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5041000, 1, 5))
	}, maps)
	evan, _ := g.enter(t, 20, 200)
	g.enter(t, 21, 210)
	left := func(kind character.InventoryType, slot int16) int16 {
		n, err := ask(t.Context(), g.memberOf(t, 200).session, func(p *Player) int16 { return p.Char.Inventory(kind).Item(slot).Quantity })
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	check := func(what string, mapID int32, kind character.InventoryType, slot, quantity int16) {
		t.Helper()
		evan.receiveAll(quietPeriod)
		if at, n := g.mapOf(t, 200), left(kind, slot); at != mapID || n != quantity {
			t.Errorf("%s: on map %d with %d left, want %d with %d", what, at, n, mapID, quantity)
		}
	}
	evan.send(useItem(opcodes.Recv_USE_RETURN_SCROLL, 2, 2030001)) // no such map
	check("a map that is not there", 1, character.InventoryUse, 2, 5)
	evan.send(useItem(opcodes.Recv_USE_RETURN_SCROLL, 1, 2030000))
	check("to town", 2, character.InventoryUse, 1, 4)
	evan.send(useItem(opcodes.Recv_USE_RETURN_SCROLL, 1, 2030000))
	check("in town, where it is used up all the same", 2, character.InventoryUse, 1, 3)

	rock := func(name string) *packet.Writer {
		w := useCash(1, 5041000)
		w.WriteByteInt(1)
		w.WriteMapleString(name)
		return w
	}
	evan.send(rock("Nobody"))
	check("to nobody", 2, character.InventoryCash, 1, 5)
	g.wait(time.Minute)
	evan.send(rock("spouse"))
	check("to a player", 1, character.InventoryCash, 1, 4)
}
