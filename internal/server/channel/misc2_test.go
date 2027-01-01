package channel

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const misc2Items = `{
	"2000000": {"info": {"price": 1}, "spec": {"hp": 50}},
	"4000000": {"info": {"price": 1}},
	"1302000": {"info": {"tuc": 7, "incPAD": 17}},
	"1812001": {"info": {}},
	"4260000": {"info": {}},
	"2340000": {"info": {}}
}`

func misc2Duo(t *testing.T, change func(*Player)) *duo {
	t.Helper()
	return newDuo(t, withWeddingEvent(t, miscGame(t, "testdata", misc2Items)), newMobMap(1, snail(0, 0)), func(p *Player) {
		if p.Char.ID == 200 {
			// only what a test puts there
			for _, kind := range []character.InventoryType{character.InventoryUse, character.InventoryEtc} {
				inv := p.Char.Inventory(kind)
				for _, it := range inv.Items() {
					inv.RemoveSlot(it.Position)
				}
			}
		}
		if change != nil {
			change(p)
		}
	})
}

// ask2 has Evan send something and returns what it gets, in one string.
func ask2(p *duo, w *packet.Writer) string {
	p.evan.send(w)
	got, _ := p.evan.receiveAll(quietPeriod)
	if len(got) == 0 { // a database write can outlast quietPeriod on a loaded machine
		got, _ = p.evan.receiveAll(2 * time.Second)
	}
	return strings.Join(hexes(got), " ")
}

func wantIn(t *testing.T, what, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s: no %s in %s", what, w, got)
		}
	}
}

func count(p *Player, id int32) int {
	return p.Char.Inventory(character.ItemInventoryType(id)).CountByID(id)
}

func item(id int32, slot, n int16) *character.Item { return character.NewItem(id, slot, n) }

func TestPetAutoPotAndLoot(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.HP = p.Char.MaxHP - 120
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(item(2000000, 1, 2))
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(item(2000000, 2, 5))
		}
	})
	var missing int32
	p.change(t, 200, func(p *Player) {
		most, _ := p.maxPools()
		p.Char.HP = most - 120
		missing = 120 - (most - most*99/100)
	})
	ask2(p, req(opcodes.Recv_PET_AUTO_POT, int8(0), int64(30), 0, int16(1), 2000000))
	p.change(t, 200, func(p *Player) {
		most, _ := p.maxPools()
		used := int(missing+49) / 50
		if got := count(p, 2000000); got != 7-used || p.Char.HP < most*99/100 {
			t.Errorf("%d potions left and %d of %d HP", got, p.Char.HP, most)
		}
	})

	// A pet with a pouch picks up an item; without one it does not.
	loot := func() int32 {
		var oid int32
		p.change(t, 200, func(p *Player) {
			srv, key := p.session.srv, p.field()
			srv.mu.Lock()
			defer srv.mu.Unlock()
			f := srv.fields[key]
			d := newDrop(item(4000000, 0, 3), 0, p.Char.ID, testNow.Add(-time.Second))
			d.at, d.kind = p.Position, dropFree
			f.lastID++
			d.oid, oid = f.lastID, f.lastID
			f.drops = append(f.drops, d)
		})
		return oid
	}
	oid := loot()
	take := func() string {
		return ask2(p, req(opcodes.Recv_PET_LOOT, 30, make([]byte, 13), oid))
	}
	take()
	p.change(t, 200, func(p *Player) {
		if count(p, 4000000) != 0 {
			t.Error("picked up without a pouch")
		}
		p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(character.NewEquip(itemPouch, -119, 0))
	})
	wantIn(t, "loot", take(), pkt(opcodes.Send_REMOVE_ITEM_FROM_MAP, "05", le32(oid), evanID, "00"))
	p.change(t, 200, func(p *Player) {
		if count(p, 4000000) != 3 {
			t.Errorf("%d picked up", count(p, 4000000))
		}
	})
}

func TestStorage(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4000000, 1, 10))
		}
	})
	store := func(n int) string { return ask2(p, req(opcodes.Recv_STORAGE, int8(5), int16(1), 4000000, int16(n))) }
	if got := store(4); got != enabled { // no window
		t.Errorf("without a window: %s", got)
	}
	var meso int32
	p.change(t, 200, func(p *Player) {
		p.Char.GMLevel = 0
		meso = p.Char.Meso
		p.session.storage()
	})
	wantIn(t, "store", store(4), pkt(opcodes.Send_STORAGE, "0d"))
	wantIn(t, "too many", store(40), pkt(opcodes.Send_STORAGE, "12"))
	wantIn(t, "mesos in", ask2(p, req(opcodes.Recv_STORAGE, int8(7), -1000)), pkt(opcodes.Send_STORAGE, "13", "04", "0200", "0000", le32(0), le32(1000)))
	wantIn(t, "more than there is", ask2(p, req(opcodes.Recv_STORAGE, int8(7), 2000)), pkt(opcodes.Send_STORAGE, "0b"))
	p.change(t, 200, func(p *Player) {
		st := p.misc2.storage
		if count(p, 4000000) != 6 || len(st.Items()) != 1 || st.Items()[0].Quantity != 4 || st.Meso() != 1000 || p.Char.Meso != meso-1100 {
			t.Errorf("%d kept, %d stored, %d mesos there, %d here", count(p, 4000000), len(st.Items()), st.Meso(), meso-p.Char.Meso)
		}
		if u, err := newCharacterUpdate(p); err != nil || u.progress == nil || u.progress.storage != st {
			t.Errorf("the storage is not saved: %v", err)
		}
	})
	wantIn(t, "take out", ask2(p, req(opcodes.Recv_STORAGE, int8(4), int8(character.InventoryEtc), int8(0))), pkt(opcodes.Send_STORAGE, "09"))
	p.change(t, 200, func(p *Player) {
		if count(p, 4000000) != 10 || len(p.misc2.storage.Items()) != 0 {
			t.Errorf("%d after taking out", count(p, 4000000))
		}
	})
}

func TestStorageInDatabase(t *testing.T) {
	db := openTestDB(t)
	account, id := addThrowaway(t, db)
	t.Cleanup(func() {
		ctx := context.Background()
		var storage int32
		if err := db.sql.QueryRowContext(ctx, "SELECT storageid FROM storages WHERE accountid = ?", account).Scan(&storage); err == nil {
			_ = inTx(ctx, db.sql, func(tx *sql.Tx) error { return saveStoreItems(ctx, tx, character.StoreStorage, storage, nil) })
		}
		if _, err := db.sql.ExecContext(ctx, "DELETE FROM storages WHERE accountid = ?", account); err != nil {
			t.Error(err)
		}
	})
	p, err := db.Player(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	p.session = &session{srv: &Server{store: db}, player: p}
	p.Map = newMobMap(1)
	st := p.session.storage()
	if st == nil {
		t.Fatal("no storage")
	}
	st.Store(item(4000000, 0, 7))
	st.SetMeso(123)
	p.unsaved = true
	u, err := newCharacterUpdate(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveProgress(t.Context(), u); err != nil {
		t.Fatal(err)
	}
	p.misc2.storage = nil
	st = p.session.storage()
	if st.Meso() != 123 || len(st.Items()) != 1 || st.Items()[0].Quantity != 7 {
		t.Errorf("read back %d mesos and %d items", st.Meso(), len(st.Items()))
	}
}

func TestDuey(t *testing.T) {
	db := openTestDB(t)
	_, sender := addThrowaway(t, db)
	_, receiver := addThrowaway(t, db)
	var name string
	if err := db.sql.QueryRowContext(t.Context(), "SELECT name FROM characters WHERE id = ?", receiver).Scan(&name); err != nil {
		t.Fatal(err)
	}
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4000000, 1, 10))
		}
	})
	hub := misc2Of(p.Server)
	hub.db = db.sql
	t.Cleanup(func() {
		ctx := context.Background()
		all, err := hub.parcels(ctx, receiver, 0)
		if err != nil {
			t.Error(err)
		}
		for _, d := range all {
			if _, err := hub.removeParcel(ctx, receiver, d.id); err != nil {
				t.Error(err)
			}
		}
	})
	p.change(t, 200, func(p *Player) { p.Char.ID, p.Char.GMLevel, p.Char.Meso = sender, 0, 100000 })
	send := func(amount int, meso int) string {
		return ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueySend), int8(character.InventoryEtc), int16(1), int16(amount), meso, name, int8(0)))
	}
	wantIn(t, "send", send(3, 500), pkt(opcodes.Send_PARCEL, "12"))
	p.change(t, 200, func(p *Player) {
		if count(p, 4000000) != 7 || p.Char.Meso != 100000-5500 {
			t.Errorf("after sending: %d items, %d mesos", count(p, 4000000), p.Char.Meso)
		}
		p.Char.ID = receiver // now it is the other
	})
	all, err := hub.parcels(t.Context(), receiver, 0)
	if err != nil || len(all) != 1 || all[0].mesos != 500 || all[0].item == nil || all[0].item.Quantity != 3 {
		t.Fatalf("parcels %+v, %v", all, err)
	}
	wantIn(t, "list", ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueyOpen))), pkt(opcodes.Send_PARCEL, "08", "00", "01", le32(all[0].id)))
	claim := func() string { return ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueyClaim), all[0].id)) }
	wantIn(t, "claim", claim(), pkt(opcodes.Send_PARCEL, "17", le32(all[0].id), "04"))
	wantIn(t, "claim again", claim(), pkt(opcodes.Send_PARCEL, "13"))
	p.change(t, 200, func(p *Player) {
		if count(p, 4000000) != 10 || p.Char.Meso != 100000-5000 {
			t.Errorf("after claiming: %d items, %d mesos", count(p, 4000000), p.Char.Meso)
		}
		p.Char.ID = 200
	})
}

// Whoever is online is told of a parcel at once, by the sender's name, and only once.
func TestParcelToSomeoneOnline(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	tell := func() {
		p.store.mu.Lock()
		p.store.parcels[210] = true
		p.store.mu.Unlock()
		p.tellOfParcel(t.Context(), 210, "Evan")
	}
	tell()
	wantIn(t, "told", strings.Join(said(p.spouse), " "), pkt(opcodes.Send_PARCEL, "19", mapleString("Evan"), "01"))
	p.tellOfParcel(t.Context(), 210, "Evan")
	if got := said(p.spouse); len(got) != 0 {
		t.Error("told again", got)
	}
}

func TestParcelTimes(t *testing.T) {
	t.Parallel()
	sent := time.Date(2026, 1, 31, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		quick bool
		age   time.Duration
		want  time.Time
	}{
		{false, time.Hour, time.Date(2026, 2, 28, 12, 0, 0, 0, time.UTC)},
		{true, time.Hour, time.Date(2026, 2, 28, 12, 0, 0, 0, time.UTC)}, // the 30th
		{true, 25 * time.Hour, time.Date(2026, 2, 28, 12, 0, 0, 0, time.UTC)},
	} {
		if got := (parcel{sent: sent, quick: c.quick}).shownUntil(sent.Add(c.age)); !got.Equal(c.want) {
			t.Error(c, got)
		}
	}
	mid := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	if got := (parcel{sent: mid, quick: true}).shownUntil(mid.Add(time.Hour)); !got.Equal(time.Date(2026, 4, 9, 0, 0, 0, 0, time.UTC)) {
		t.Error("quick, just sent", got)
	}
}

func TestBBS(t *testing.T) {
	db := openTestDB(t)
	_, id := addThrowaway(t, db)
	guild := 2000000000 + id%1000000
	p := misc2Duo(t, nil)
	misc2Of(p.Server).db = db.sql
	t.Cleanup(func() {
		ctx := context.Background()
		for _, q := range []string{
			"DELETE FROM bbs_replies WHERE threadid IN (SELECT threadid FROM bbs_threads WHERE guildid = ?)",
			"DELETE FROM bbs_threads WHERE guildid = ?",
		} {
			if _, err := db.sql.ExecContext(ctx, q, guild); err != nil {
				t.Error(err)
			}
		}
	})
	p.change(t, 200, func(p *Player) { p.Char.GuildID, p.Char.GuildRank = guild, 5 })
	head := func(kind string) string { return pkt(opcodes.Send_GUILD_BBS_PACKET, kind) }
	list := func() string { return ask2(p, req(opcodes.Recv_BBS_OPERATION, int8(2), 0)) }
	if got, want := list(), head("06")+"00"+le32(0)+le32(0); got != want {
		t.Errorf("empty board: %s, not %s", got, want)
	}
	write := func(notice int8, title string) string {
		return ask2(p, req(opcodes.Recv_BBS_OPERATION, int8(0), int8(0), notice, title, "text", 1))
	}
	wantIn(t, "notice", write(1, "rules"), head("07")+le32(0))
	wantIn(t, "thread", write(0, "hello"), head("07")+le32(1), mapleString("hello"))
	wantIn(t, "list", list(), head("06")+"01"+le32(0), le32(1)+le32(1)+le32(1))
	reply := ask2(p, req(opcodes.Recv_BBS_OPERATION, int8(4), 1, "first"))
	wantIn(t, "reply", reply, mapleString("first"))
	var replyID int32
	if err := db.sql.QueryRowContext(t.Context(), "SELECT r.replyid FROM bbs_replies r JOIN bbs_threads t USING(threadid) WHERE t.guildid = ?", guild).Scan(&replyID); err != nil {
		t.Fatal(err)
	}
	p.change(t, 200, func(p *Player) { p.Char.GuildID = guild + 1 })
	ask2(p, req(opcodes.Recv_BBS_OPERATION, int8(5), 1, replyID)) // of another guild
	p.change(t, 200, func(p *Player) { p.Char.GuildID = guild })
	wantIn(t, "delete the reply", ask2(p, req(opcodes.Recv_BBS_OPERATION, int8(5), 1, replyID)), head("07")+le32(1))
	ask2(p, req(opcodes.Recv_BBS_OPERATION, int8(1), 1))
	wantIn(t, "after deleting", list(), head("06")+"01"+le32(0), le32(0)+le32(0))
}

func TestPartySearch(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 210 {
			p.Char.Level = 110
		}
	})
	ask2(p, req(opcodes.Recv_PARTY_OPERATION, int8(1)))
	p.spouse.receiveAll(quietPeriod)
	// Its own level is outside the range.
	wantIn(t, "range", ask2(p, req(opcodes.Recv_PARTY_SEARCH_START, 10, 20, 6, 1<<7)), enabled)
	ask2(p, req(opcodes.Recv_PARTY_SEARCH_START, 100, 130, 6, 1<<7)) // Dawn Warriors
	p.runPartySearch()
	got, _ := p.spouse.receiveAll(quietPeriod)
	wantIn(t, "invitation", strings.Join(hexes(got), " "), mapleString("PS: Evan"))
	p.runPartySearch()
	if got, _ := p.spouse.receiveAll(quietPeriod); len(got) != 0 {
		t.Errorf("invited twice: %v", hexes(got))
	}
	ask2(p, req(opcodes.Recv_PARTY_SEARCH_UPDATE))
	hub := misc2Of(p.Server)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if len(hub.seekers) != 0 {
		t.Error("still searching")
	}
}

func TestOwl(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	open := func() string { return ask2(p, req(opcodes.Recv_OWL_ACTION)) }
	wantIn(t, "defaults", open(), pkt(opcodes.Send_SHOP_SCANNER_RESULT, "07", "0a", le32(1082002)))
	warp := func(owner int32) string { return ask2(p, req(opcodes.Recv_OWL_WARP, owner, 1)) }
	wantIn(t, "nobody", warp(210), pkt(opcodes.Send_SHOP_LINK_RESULT, "01"))
	hub := economyOf(p.Server)
	var found bool
	p.change(t, 210, func(p *Player) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		m := &hiredMerchant{objID: 9, mapID: 1, ownerID: 210, ownerName: "Spouse", description: "cheap", ownerMember: p.member, open: true,
			at:    channelKey{p.world, p.channel},
			items: []*shopItem{{item: item(4000000, 0, 1), bundles: 2, perBundle: 5, price: 77}}}
		hub.hiredMerchants[9], hub.merchantByOwner[210] = m, m
	})
	p.change(t, 200, func(p *Player) { found = p.session.searchShops(4000000) })
	got, _ := p.evan.receiveAll(quietPeriod)
	wantIn(t, "search", strings.Join(hexes(got), " "),
		le32(4000000)+le32(1)+mapleString("Spouse")+le32(1)+mapleString("cheap")+le32(2)+le32(5)+le32(77)+le32(210)+"00"+"04")
	if !found {
		t.Error("nothing found")
	}
	wantIn(t, "not in the market", warp(210), pkt(opcodes.Send_SERVERMESSAGE, "01"))
}

func TestMaker(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4000000, 1, 10))
			p.Char.Skills.Change(20001007, character.Skill{Level: 1, Expiration: -1}) // Maker, as Java finds it for an Evan
		}
	})
	hub := misc2Of(p.Server)
	hub.recipes[4260000] = makerRecipe{level: 1, makerLevel: 1, cost: 1000,
		need: []itemCount{{4000000, 4}}, gain: []itemCount{{4260000, 1}}}
	make1 := func() string { return ask2(p, req(opcodes.Recv_MAKER_SKILL, 1, 4260000)) }
	var meso int32
	p.change(t, 200, func(p *Player) { meso = p.Char.Meso })
	wantIn(t, "made", make1(), pkt(opcodes.Send_MAKER_RESULT, le32(0), le32(1), "00", le32(4260000), le32(1), le32(1), le32(4000000), le32(4), le32(0), "00", le32(1000)))
	make1()
	wantIn(t, "not enough", make1(), pkt(opcodes.Send_MAKER_RESULT, le32(0), le32(0), le32(0), le32(0)))
	p.change(t, 200, func(p *Player) {
		if count(p, 4000000) != 2 || count(p, 4260000) != 2 || p.Char.Meso != meso-2000 {
			t.Errorf("%d left, %d made, %d paid", count(p, 4000000), count(p, 4260000), meso-p.Char.Meso)
		}
	})
	if kept, ok := pickReagents(1302000, []int32{4250000, 4250001, 4250100}); !ok || !slices.Equal(kept, []int32{4250001, 4250100}) {
		t.Errorf("reagents %v, %v", kept, ok)
	}
	if _, ok := pickReagents(1002357, []int32{4250000}); ok {
		t.Error("an attack gem in a hat")
	}
	if crystalFor(1) != 4260000 || crystalFor(61) != 4260002 || crystalFor(200) != 4260008 {
		t.Error("crystals")
	}
}

// TestMakerRecipeInDatabase reads one of the recipes that are there; it writes nothing.
func TestMakerRecipeInDatabase(t *testing.T) {
	db := openTestDB(t)
	hub := &misc2Hub{db: db.sql, recipes: map[int32]makerRecipe{}}
	var id int32
	err := db.sql.QueryRowContext(t.Context(), "SELECT itemid FROM makercreatedata WHERE itemid IN (SELECT itemid FROM makerrecipedata) LIMIT 1").Scan(&id)
	if err != nil {
		t.Skip("no recipes:", err)
	}
	if r, err := hub.recipe(t.Context(), id); err != nil || r.level < 0 || len(r.need) == 0 || len(r.gain) != 1 {
		t.Errorf("recipe of %d: %+v, %v", id, r, err)
	}
	if r, err := hub.recipe(t.Context(), -5); err != nil || r.level >= 0 {
		t.Errorf("no recipe: %+v, %v", r, err)
	}
}

func TestCashShopSurprise(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	hub := economyOf(p.Server)
	cat := hub.getCatalog(p.Server)
	cat.items[1] = cashCatalogEntry{SN: 1, ItemID: 5000000, Count: 1, OnSale: true}
	box := item(itemCashSurprise, 0, 1)
	var cashID int64
	p.change(t, 200, func(p *Player) {
		p.chat.inCashShop = true
		cashID = itemUniqueID(box)
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hub.cashShop[200] = &cashShopState{store: character.StoreCashExplorer, locker: []*character.Item{box}}
	})
	open := func() string { return ask2(p, req(opcodes.Recv_CASHSHOP_SURPRISE, cashID)) }
	failed := pkt(opcodes.Send_CASHSHOP_CASH_ITEM_GACHAPON_RESULT, "e4")
	wantIn(t, "open", open(), pkt(opcodes.Send_CASHSHOP_CASH_ITEM_GACHAPON_RESULT, "e5"), le32(0))
	wantIn(t, "gone", open(), failed)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if l := hub.cashShop[200].locker; len(l) != 1 || l[0].ItemID != 5000000 {
		t.Errorf("the locker has %d items", len(l))
	}
}

func TestFieldObstacle(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	hit := func(damage int) string { return ask2(p, req(opcodes.Recv_FIELD_DAMAGE_MOB, firstMob, damage)) }
	if got := hit(5); got != "" { // nothing moves
		t.Errorf("hit without an obstacle: %s", got)
	}
	p.spouse.receiveAll(quietPeriod)
	p.moveEnvironment(fieldKey{0, 1, 1, 0}, "trap", 1)
	p.evan.receiveAll(quietPeriod)
	p.spouse.receiveAll(quietPeriod)
	hit(5)
	got, _ := p.spouse.receiveAll(quietPeriod)
	wantIn(t, "seen", strings.Join(hexes(got), " "), pkt(opcodes.Send_DAMAGE_MONSTER, le32(firstMob), "00", le32(5)))
	p.fieldOf(t, 1, func(f *field) {
		if m := f.mobs[0]; m.hp != m.info.HP-5 {
			t.Errorf("%d of %d HP", m.hp, m.info.HP)
		}
	})
	hit(maxFieldMobDamage + 1)
	p.fieldOf(t, 1, func(f *field) {
		if m := f.mobs[0]; m.hp != m.info.HP-5 {
			t.Error("too hard a hit counted")
		}
	})
}

func TestCoconutAndSnowball(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	key := fieldKey{0, 1, 1, 0}
	p.startCoconut(key)
	p.startSnowball(key, 0)
	p.evan.receiveAll(quietPeriod)
	p.spouse.receiveAll(quietPeriod)
	hit := pkt(opcodes.Send_COCONUT_HIT, "0300", "e803", "01")
	p.says(t, req(opcodes.Recv_COCONUT, int16(3)), []string{hit}, []string{hit})
	p.says(t, req(opcodes.Recv_COCONUT, int16(3)), nil, nil) // too soon
	p.says(t, req(opcodes.Recv_COCONUT, int16(600)), nil, nil)

	wantIn(t, "at the snowball", ask2(p, req(opcodes.Recv_SNOWBALL, int8(2))), pkt(opcodes.Send_HIT_SNOWBALL, "02"))
	if got := ask2(p, req(opcodes.Recv_SNOWBALL, int8(3))); got != "" { // the other team's
		t.Errorf("hit for the other team: %s", got)
	}
}

func TestWedding(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4000000, 1, 10))
		}
	})
	give := func() string { return ask2(p, req(opcodes.Recv_WEDDING_ACTION, int8(6), int16(1), 4000000, int16(2))) }
	if got := give(); got != enabled {
		t.Errorf("no wedding: %s", got)
	}
	in := p.startWedding(t, 999, 210, 200, 210) // Spouse marries someone else
	if got := give(); got != "" {
		t.Errorf("before looking at a registry: %s", got)
	}
	in.SetProperty("wishlistSelection", "1") // the bride's
	if got := ask2(p, req(opcodes.Recv_WEDDING_ACTION, int8(6), int16(1), 4000001, int16(2))); got != "" {
		t.Errorf("not what is in the slot: %s", got)
	}
	wantIn(t, "gift", give(), pkt(opcodes.Send_WEDDING_GIFT_RESULT, "0b"))
	wantIn(t, "one only", give(), pkt(opcodes.Send_WEDDING_GIFT_RESULT, "0c"))
	p.spouse.send(req(opcodes.Recv_WEDDING_ACTION, int8(7), int8(4), int8(0)))
	got, _ := p.spouse.receiveAll(quietPeriod)
	wantIn(t, "collected", strings.Join(hexes(got), " "), pkt(opcodes.Send_WEDDING_GIFT_RESULT, "0f"))
	p.change(t, 210, func(p *Player) {
		left, _ := in.GetObjectProperty("brideGiftlist").([]*character.Item)
		if count(p, 4000000) != 2 || len(left) != 0 {
			t.Errorf("%d collected, %d left", count(p, 4000000), len(left))
		}
	})

	bless := func() string { return ask2(p, req(opcodes.Recv_WEDDING_TALK_MORE)) }
	in.SetProperty("weddingStage", "1")
	in.SetProperty("guestBlessings", "1")
	if got := bless(); got != "" {
		t.Errorf("blessed from elsewhere: %s", got)
	}
	p.change(t, 200, func(p *Player) { p.Map = newMobMap(weddingAltar) })
	wantIn(t, "blessing", bless(), pkt(opcodes.Send_SHOW_ITEM_GAIN_INCHAT, "09"))
	if got := bless(); got != "" {
		t.Errorf("blessed twice: %s", got)
	}
}
