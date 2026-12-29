package script

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"

	_ "github.com/go-sql-driver/mysql"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

func (g *game) Storage() *Storage         { return g.storage }
func (g *game) World() int32              { return 0 }
func (g *game) Channel() int32            { return 3 }
func (g *game) Disconnect()               { g.note("disconnect") }
func (g *game) StoredVar(key int32) int32 { return g.vars[key] }
func (g *game) SetStoredVar(key, n int32) { g.vars = map[int32]int32{key: n} }

// storageData writes an item as its id only.
var storageData = StorageData{
	WriteItem: func(w *packet.Writer, it *character.Item) { w.WriteInt(it.ItemID) },
	Fees: func(npc int32) (int32, int32) {
		if npc == 9 {
			return 500, 50
		}
		return 100, 0
	},
}

func TestSendStorage(t *testing.T) {
	g := newGame(t, Loader{})
	potion, hat, ore := character.NewItem(2000000, 1, 5), character.NewEquip(1002000, 1, 7), character.NewItem(4010000, 1, 1)
	g.storage = NewStorage(1, 8, 1234, []*character.Item{ore, potion, hat}, storageData)
	run := func(src string) {
		t.Helper()
		g.m.loader = inline(t, map[string]string{"npc/1.js": "function start() { " + src + "; }"})
		g.c.lastNPCClick = 0
		if !g.m.StartNPC(g.c, 1, -1, "") {
			t.Fatal(g.log.String())
		}
		delete(g.m.npcs, g.c) // or the next one would first end this one
	}

	run(`cm.getPlayer().getStorage().sendStorage(cm.getClient(), 9)`)
	// Sorted by inventory type: hat, potion, ore.
	g.expect("3501" + "16" + le32(9) + "08" + "7e00" + "0000" + "00000000" + le32(1234) + "0000" +
		"03" + le32(1002000) + le32(2000000) + le32(4010000) + "0000" + "00")
	if store, out := g.storage.StoreFee(), g.storage.TakeOutFee(); store != 500 || out != 50 {
		t.Errorf("fees %d and %d", store, out)
	}

	g.level = 14
	run(`cm.c.getPlayer().getStorage().sendStorage(cm.c, 9)`)
	g.expect(notice("01", "You may only use the storage once you have reached level 15."), enable)
	g.level = 0

	g.checks(
		`cm.getPlayer().getStorage().getMeso() === 1234`,
		`cm.getPlayer().getStorage().canGainSlots(40) && !cm.getPlayer().getStorage().canGainSlots(41)`,
		`!cm.getPlayer().getStorage().gainSlots(41) && cm.getPlayer().getStorage().getSlots() === 8`,
		`cm.getPlayer().getStorage().gainSlots(4) && cm.getPlayer().getStorage().getSlots() === 12`,
		`!cm.getPlayer().getStorage().isFull()`,
		`cm.getClient().getPlayer().getClient().getChannel() === 3 && cm.getClient().getWorld() === 0`,
		`cm.getClient().getChannelServer().getMapFactory().getMap(5).getId() === 5`,
		`cm.getClient().getChannelServer().getStoredVar(8) === 0`,
	)
}

func TestStorageMoves(t *testing.T) {
	g := newGame(t, Loader{})
	potion, ore := character.NewItem(2000000, 1, 5), character.NewItem(4010000, 1, 1)
	s := NewStorage(1, 3, 100, []*character.Item{ore, potion}, storageData)
	if s.ItemAt(character.InventoryUse, 0) != nil {
		t.Error("the window is not open yet")
	}
	s.Send(g.c, 9)
	g.events = nil
	// Before anything moves, a slot counts all items: the potion comes first.
	if got := s.ItemAt(character.InventoryEtc, 1); got != ore {
		t.Errorf("slot 1 has %v", got)
	}
	arrow := character.NewItem(2060000, 1, 100)
	if !s.Store(arrow) || s.Store(character.NewItem(2000001, 1, 1)) {
		t.Error("three items fit, and no fourth")
	}
	s.SendStored(g.c, character.InventoryUse)
	g.expect("3501" + "0d" + "03" + "0800" + "0000" + "00000000" + "02" + le32(2000000) + le32(2060000))
	if got := s.ItemAt(character.InventoryUse, 1); got != arrow {
		t.Errorf("slot 1 of the use tab has %v", got)
	}
	if !s.TakeOut(potion) || s.TakeOut(potion) {
		t.Error("the potion can be taken out once")
	}
	s.SendTakenOut(g.c, character.InventoryUse)
	g.expect("3501" + "09" + "03" + "0800" + "0000" + "00000000" + "01" + le32(2060000))
	if s.ItemAt(character.InventoryUse, 1) != nil || s.ItemAt(character.InventoryUse, -1) != nil {
		t.Error("an item in a slot that does not exist")
	}
	// A tab that still shows an item which is gone does not give it again.
	if s.ItemAt(character.InventoryEtc, 0) != nil {
		t.Error("the potion was taken out twice")
	}
	s.SetMeso(7)
	s.SendMeso(g.c)
	g.expect("3501" + "13" + "03" + "0200" + "0000" + "00000000" + le32(7))
	s.Close()
	if s.ItemAt(character.InventoryUse, 0) != nil {
		t.Error("the window is closed")
	}
	defer func() {
		if recover() == nil || s.Meso() != 7 {
			t.Error("a storage with a debt")
		}
	}()
	s.SetMeso(-1)
}

// Without a storage or a channel, those methods stay unported.
func TestNoStorageHost(t *testing.T) {
	for _, src := range []string{`cm.getPlayer().getStorage()`, `cm.getClient().getChannel()`} {
		g := newGame(t, inline(t, map[string]string{"npc/1.js": "function start() { " + src + "; }"}))
		g.c.Player = struct{ Player }{g}
		if g.m.StartNPC(g.c, 1, -1, ""); !strings.Contains(g.log.String(), "not ported yet") {
			t.Errorf("%s: %s", src, g.log.String())
		}
	}
}

// TestStorageDatabase needs a throwaway MySQL with the tables of 003-inventory.sql and
// 010-storage.sql, whose DSN is in VOYAGE_STORAGE_DB.
func TestStorageItemsReturnsClone(t *testing.T) {
	potion := character.NewItem(2000000, 1, 5)
	hat := character.NewEquip(1002000, 1, 7)
	s := NewStorage(1, 4, 500, []*character.Item{potion, hat}, storageData)

	items := s.Items()
	if len(items) != 2 {
		t.Fatalf("Items() returned %d items, want 2", len(items))
	}
	// Items() must return a clone, not the original slice.
	items[0] = character.NewItem(9999999, 1, 1)
	if s.Items()[0].ItemID == 9999999 {
		t.Error("Items() did not return a clone")
	}
}

func TestNilStorageHandle(t *testing.T) {
	// When StorageHost is implemented but Storage() returns nil, the handle()
	// method must not panic and must return an empty handle.
	g := newGame(t, Loader{})
	// g.storage is already nil by default; g implements StorageHost via
	// func (g *game) Storage() *Storage { return g.storage }.
	// A script that accesses getStorage() on a nil storage should not crash.
	g.m.loader = inline(t, map[string]string{"npc/1.js": "function start() { " +
		"var s = cm.getPlayer().getStorage(); " +
		"if (s == null || s == undefined) cm.getPlayer().dropMessage(1, 'nil'); " +
		"}"})
	g.c.lastNPCClick = 0
	if !g.m.StartNPC(g.c, 1, -1, "") {
		t.Fatal(g.log.String())
	}
	// The script ran without panicking; the nil storage was handled.
}

func TestStorageDatabase(t *testing.T) {
	dsn := os.Getenv("VOYAGE_STORAGE_DB")
	if dsn == "" {
		t.Skip("VOYAGE_STORAGE_DB is not set")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() }) // after those of load
	ctx, account := context.Background(), int32(987654321)
	load := func(world int32) *Storage {
		t.Helper()
		s, err := LoadStorage(ctx, db, account, world, storageData)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = db.ExecContext(ctx, character.DeleteItemsSQL(character.StoreStorage), character.StoreStorage, s.id)
			_, _ = db.ExecContext(ctx, "DELETE FROM storages WHERE storageid = ?", s.id)
		})
		return s
	}
	s := load(0)
	if s.Slots() != 4 || s.Meso() != 0 || len(s.Items()) != 0 {
		t.Fatalf("a new storage has %d slots, %d mesos and %v", s.Slots(), s.Meso(), s.Items())
	}
	hat := character.NewEquip(1002000, 3, 7)
	hat.Equip.Str, hat.Owner = 12, "Tester"
	s.Store(character.NewItem(2000000, 1, 5))
	s.Store(hat)
	s.GainSlots(4)
	s.SetMeso(99)
	for range 2 { // the second save replaces the first
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Save(ctx, tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	again := load(0)
	items := again.Items()
	if again.id != s.id || again.Slots() != 8 || again.Meso() != 99 || len(items) != 2 {
		t.Fatalf("loaded %d slots, %d mesos and %d items", again.Slots(), again.Meso(), len(items))
	}
	for _, it := range items {
		if it.ItemID == 1002000 && (it.Equip == nil || it.Equip.Str != 12 || it.Owner != "Tester" || it.Position != 3) ||
			it.ItemID == 2000000 && it.Quantity != 5 {
			t.Errorf("loaded %+v", it)
		}
	}
	if other := load(1); other.id == s.id || len(other.Items()) != 0 {
		t.Error("another world has the same storage")
	}
}
