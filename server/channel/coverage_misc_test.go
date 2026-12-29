package channel

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
)

// coverage_misc_test.go — coverage for misc2.go and transfers.go.

// ---- transfers.go ----

// transferStore wraps fakeStore to control transfer-history responses.
type transferStore struct {
	*fakeStore
	namePending, nameRecent   bool
	worldPending, worldRecent bool
}

func (s *transferStore) NameChangeHistory(_ context.Context, _ int32) (bool, bool, error) {
	return s.namePending, s.nameRecent, nil
}

func (s *transferStore) WorldTransferHistory(_ context.Context, _ int32) (bool, bool, error) {
	return s.worldPending, s.worldRecent, nil
}

// transferDuo is a duo whose server uses a *transferStore.
func transferDuo(t *testing.T, level int32, pending, recent bool) *duo {
	t.Helper()
	store := &transferStore{fakeStore: newFakeStore(), namePending: pending, nameRecent: recent}
	for id, load := range store.players {
		store.players[id] = func() *Player {
			p := load()
			p.Char.MapID, p.Char.SpawnPoint = 1, 0
			if p.Char.ID == 200 {
				p.Char.Level = level
			}
			return p
		}
	}
	p := &duo{store: store.fakeStore}
	p.testServer = startServer(t, store, mobMaps{1: newMobMap(1), 2: newMobMap(2)}, fakeData{}, nil)
	p.evan, _ = p.enter(t, 20, 200)
	p.spouse, _ = p.enter(t, 21, 210)
	p.evan.receiveAll(quietPeriod)
	return p
}

func TestNameTransfer(t *testing.T) {
	t.Parallel()
	ts := []struct {
		name     string
		level    int32
		birthday int32
		pending  bool
		recent   bool
		want     string
	}{
		{"level too low", 9, 20050511, false, false, pkt(opcodes.Send_CASHSHOP_CHECK_NAME_CHANGE_POSSIBLE_RESULT, "00000000", "04", "00000000")},
		{"bad birthday", 10, 20000101, false, false, pkt(opcodes.Send_CASHSHOP_OPERATION, "5c", "c4")},
		{"pending request", 10, 20050511, true, false, pkt(opcodes.Send_CASHSHOP_CHECK_NAME_CHANGE_POSSIBLE_RESULT, "00000000", "01", "00000000")},
		{"cooldown", 10, 20050511, false, true, pkt(opcodes.Send_CASHSHOP_CHECK_NAME_CHANGE_POSSIBLE_RESULT, "00000000", "03", "00000000")},
		{"success", 10, 20050511, false, false, pkt(opcodes.Send_CASHSHOP_CHECK_NAME_CHANGE_POSSIBLE_RESULT, "00000000", "00", "00000000")},
	}
	for _, tt := range ts {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := transferDuo(t, tt.level, tt.pending, tt.recent)
			got := ask2(p, req(opcodes.Recv_NAME_TRANSFER, int32(0), tt.birthday))
			wantIn(t, tt.name, got, tt.want)
		})
	}
}

func TestWorldTransfer(t *testing.T) {
	t.Parallel()
	// worldsVisible() returns 1, so worldsVisible() <= 1 is always true,
	// making the config-off path the only reachable branch.
	p := transferDuo(t, 10, false, false)
	got := ask2(p, req(opcodes.Recv_WORLD_TRANSFER, int32(0), 20050511))
	wantIn(t, "world transfer config off", got,
		pkt(opcodes.Send_CASHSHOP_CHECK_TRANSFER_WORLD_POSSIBLE_RESULT, "00000000", "09", "00000000", "00"))
}

// TestRemoteStore tests handleRemoteStore branches.
func TestRemoteStore(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	hub := economyOf(p.Server)

	// No merchant.
	wantIn(t, "no merchant", ask2(p, req(opcodes.Recv_REMOTE_STORE)),
		pinkText("You don't have a Merchant open."))

	// Own merchant: open it (was in maintenance, now opened).
	p.change(t, 200, func(p *Player) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hm := &hiredMerchant{
			objID: 9, mapID: 1, ownerID: 200, ownerName: "Evan",
			ownerMember: p.member, open: false, inMaintenance: true,
		}
		hub.hiredMerchants[9], hub.merchantByOwner[200] = hm, hm
	})
	got := ask2(p, req(opcodes.Recv_REMOTE_STORE))
	wantIn(t, "own merchant", got, pkt(opcodes.Send_PLAYER_INTERACTION, "05", "05", "04"))

	// Spouse opens their own merchant (open: false, inMaintenance: false -> gets opened).
	p.change(t, 210, func(p *Player) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hm := &hiredMerchant{
			objID: 10, mapID: 1, ownerID: 210, ownerName: "Spouse",
			ownerMember: p.member, open: false, inMaintenance: false,
		}
		hub.hiredMerchants[10], hub.merchantByOwner[210] = hm, hm
	})
	p.spouse.send(req(opcodes.Recv_REMOTE_STORE))
	spouseGot, _ := p.spouse.receiveAll(quietPeriod)
	if len(spouseGot) == 0 {
		t.Error("spouse got nothing from remote store")
	}
	wantIn(t, "spouse opens merchant", strings.Join(hexes(spouseGot), " "),
		pkt(opcodes.Send_PLAYER_INTERACTION, "05", "05", "04"))
}

// TestTransferStore tests NameChangeHistory, WorldTransferHistory, CharNameExists,
// RecordNameChange on a DB store (exercises the SQL paths).
func TestTransferStore(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	// NameChangeHistory with no rows.
	pending, recent, err := db.NameChangeHistory(ctx, -1)
	if err != nil || pending || recent {
		t.Errorf("no rows: pending=%v recent=%v err=%v", pending, recent, err)
	}
	// WorldTransferHistory with no rows.
	pending, recent, err = db.WorldTransferHistory(ctx, -1)
	if err != nil || pending || recent {
		t.Errorf("no rows: pending=%v recent=%v err=%v", pending, recent, err)
	}
	// CharNameExists: does not exist.
	exists, err := db.CharNameExists(ctx, "nonexistent_name_zz")
	if err != nil || exists {
		t.Errorf("nonexistent: exists=%v err=%v", exists, err)
	}
	// CharNameExists: exists.
	exists, err = db.CharNameExists(ctx, "Admin")
	if err != nil || !exists {
		t.Errorf("Admin: exists=%v err=%v", exists, err)
	}
	// RecordNameChange.
	// Never write namechanges rows for character id 1: the Java server on the
	// same MySQL applies pending name changes and would rename Admin.
	_, cid := addThrowaway(t, db)
	t.Cleanup(func() { _, _ = db.sql.Exec("DELETE FROM namechanges WHERE characterid = ?", cid) })
	if err := db.RecordNameChange(ctx, cid, "OldName", "NewName"); err != nil {
		t.Errorf("record name change: %v", err)
	}
}

func TestTransferHelpers(t *testing.T) {
	t.Parallel()
	// srvCfg.
	cfg := srvCfg()
	if cfg.CashShop.AllowNameChange != 1 || cfg.CashShop.AllowWorldTransfer != 1 {
		t.Error("srvCfg defaults")
	}
	// worldsVisible.
	if n := worldsVisible(); n != 1 {
		t.Errorf("worldsVisible = %d", n)
	}
	// visibleWorldNames.
	srv := &Server{}
	if names := visibleWorldNames(srv); !slices.Equal(names, []string{"Scania"}) {
		t.Errorf("visibleWorldNames = %v", names)
	}
	// slicesClone.
	orig := []int{1, 2, 3}
	clone := slicesClone(orig)
	orig[0] = 99
	if clone[0] != 1 || slices.Equal(orig, clone) {
		t.Error("slicesClone did not produce an independent copy")
	}
}

// ---- misc2.go uncovered functions ----

func TestMakerFee(t *testing.T) {
	t.Parallel()
	// Test all item type branches in makerFee.
	types := []struct {
		id       int32
		category string
	}{
		{1302000, "weapon"},   // default
		{1002357, "hat"},      // 100
		{1040002, "coat"},     // 104
		{1050000, "longcoat"}, // 105
		{1060002, "pants"},    // 106
		{1072001, "shoes"},    // 107
		{1082002, "gloves"},   // 108
		{1092030, "shield"},   // 109
		{1102041, "cape"},     // default (not in switch)
	}
	for _, tt := range types {
		stim := makerFee(tt.id, 50, 0)
		if stim <= 0 {
			t.Errorf("%s stimulant fee: %f", tt.category, stim)
		}
		reag := makerFee(tt.id, 50, 1)
		if reag <= 0 {
			t.Errorf("%s reagent fee: %f", tt.category, reag)
		}
	}
}

func TestIsMakerReagent(t *testing.T) {
	t.Parallel()
	if !isMakerReagent(4250000) {
		t.Error("4250000 is a reagent")
	}
	if isMakerReagent(4260000) {
		t.Error("4260000 is not a reagent")
	}
}

func TestCut(t *testing.T) {
	t.Parallel()
	if s := cut("hello", 10); s != "hello" {
		t.Errorf("short: %q", s)
	}
	if s := cut("hello world", 5); s != "hello" {
		t.Errorf("long: %q", s)
	}
}

func TestSearchJob(t *testing.T) {
	t.Parallel()
	cases := []struct {
		job, want int32
	}{
		{0, 0},       // beginner
		{1000, 0},    // novice (1000%1000==0)
		{100, 100},   // warrior < 600
		{112, 110},   // page -> 110
		{500, 500},   // pirate < 600
		{2100, 2100}, // aran >= 1000
		{2211, 2200}, // evan -> 2200
		{900, 900},   // GM -> 900 (default)
	}
	for _, c := range cases {
		if got := searchJob(c.job); got != c.want {
			t.Errorf("searchJob(%d) = %d, want %d", c.job, got, c.want)
		}
	}
}

func TestInVicinity(t *testing.T) {
	t.Parallel()
	// Same 10000000 block (a/10000000 < 90).
	if !inVicinity(100000000, 101000000) {
		t.Error("same block should be true")
	}
	if inVicinity(100000000, 200000000) {
		t.Error("different block should be false")
	}
	// 90+ block: a/10000000 >= 90, uses a/10000000 == b/1000000.
	// a=900000000: a/10000000=90. b/1000000 must be 90.
	if !inVicinity(900000000, 90000000) {
		t.Error("90+ block matching should be true")
	}
	if inVicinity(900000000, 91000000) {
		t.Error("90+ block not matching should be false")
	}
}

func TestBtoi(t *testing.T) {
	t.Parallel()
	if btoi(true) != 1 {
		t.Error("true -> 1")
	}
	if btoi(false) != 0 {
		t.Error("false -> 0")
	}
}

func TestDueyFee(t *testing.T) {
	t.Parallel()
	cases := []struct {
		meso int64
		want int64
	}{
		{50, 0},
		{100000, 800},        // 8/1000
		{1000000, 18000},     // 18/1000
		{5000000, 150000},    // 3%
		{10000000, 400000},   // 4%
		{25000000, 1250000},  // 5%
		{100000000, 6000000}, // 6%
	}
	for _, c := range cases {
		if got := dueyFee(c.meso); got != c.want {
			t.Errorf("dueyFee(%d) = %d, want %d", c.meso, got, c.want)
		}
	}
}

func TestSaveGifts(t *testing.T) {
	t.Parallel()
	// Nil db: both paths.
	hub := &misc2Hub{db: nil}
	if err := hub.saveGifts(t.Context(), 1, nil); err != nil {
		t.Errorf("nil db: %v", err)
	}
	if err := hub.saveGifts(t.Context(), 1, []*character.Item{item(4000000, 0, 1)}); err != nil {
		t.Errorf("nil db with items: %v", err)
	}
	// With a real DB.
	db := openTestDB(t)
	hub2 := &misc2Hub{db: db.sql}
	items := []*character.Item{item(4000000, 0, 3)}
	if err := hub2.saveGifts(t.Context(), 200, items); err != nil {
		t.Errorf("real db: %v", err)
	}
	// Read back.
	loaded, err := loadStoreItems(t.Context(), db.sql, character.StoreMarriageGifts, 200)
	if err != nil || len(loaded) != 1 || loaded[0].ItemID != 4000000 || loaded[0].Quantity != 3 {
		t.Errorf("read back: %d items, err=%v", len(loaded), err)
	}
}

func TestIgnores(t *testing.T) {
	t.Parallel()
	p := NewPlayer(character.New())
	// No pet ignore item equipped.
	if p.ignores(4000000) {
		t.Error("should not ignore without the item")
	}
	// With pet ignore item equipped.
	p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(character.NewEquip(itemPetIgnore, -119, 0))
	if p.ignores(4000000) {
		t.Error("should not ignore without exclusions")
	}
	p.Exclusions = []PetExclusion{{PetID: 30, Items: []int32{4000000}}}
	if !p.ignores(4000000) {
		t.Error("should ignore 4000000")
	}
	if p.ignores(4000001) {
		t.Error("should not ignore 4000001")
	}
	// Meso magnet: math.MaxInt32 for mesos, add to exclusions.
	p.Exclusions[0].Items = append(p.Exclusions[0].Items, math.MaxInt32)
	if !p.ignores(math.MaxInt32) {
		t.Error("should ignore mesos when meso magnet is worn and in exclusions")
	}
}

func TestClearKarma(t *testing.T) {
	t.Parallel()
	// Item without karma flag: unchanged.
	it := character.NewItem(4000000, 1, 1)
	clearKarma(it)
	if it.Flag != 0 {
		t.Errorf("no karma flag should stay 0, got %d", it.Flag)
	}
	// Item with karma flag: karma is cleared, untradeable is set.
	it.Flag = karmaFlag(it) | character.FlagUntradeable
	clearKarma(it)
	if hasKarma(it) {
		t.Error("karma should be cleared")
	}
	if it.Flag&character.FlagUntradeable == 0 {
		t.Error("untradeable should be set")
	}
}

func TestHandleAdminShop(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	got := ask2(p, req(opcodes.Recv_ADMIN_SHOP, int8(1)))
	// handleAdminShop only logs a debug message and returns nothing.
	if got != "" {
		t.Errorf("expected silence, got %s", got)
	}
}

func TestMakeBoosted(t *testing.T) {
	t.Parallel()
	// makeBoosted is called by handleMaker when making an equip with reagents or stimulant.
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			// Add Maker skill and materials.
			p.Char.Skills.Change(20001007, character.Skill{Level: 1})
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4000000, 1, 10))
			// Add reagent (4250000 series) to etc inventory.
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4250000, 2, 5))
			// Add stimulant item to use.
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(item(2022428, 1, 1))
		}
	})
	hub := misc2Of(p.Server)
	// Recipe for a sword: needs 1 etc item, produces 1 sword.
	hub.recipes[1302000] = makerRecipe{
		level: 1, makerLevel: 1, cost: 1000,
		stimulant: 2022428,
		need:      []itemCount{{4000000, 1}},
		gain:      []itemCount{{1302000, 1}},
	}
	// Send maker request with stimulant and one reagent.
	// Packet: kind(1)=int32(1), id=int32(1302000), wantStimulant=int8(1),
	//         count=int32(1), gem=int32(4250000).
	got := ask2(p, req(opcodes.Recv_MAKER_SKILL, int32(1), int32(1302000), int8(1), int32(1), int32(4250000)))
	// Expect a maker result with the made item.
	wantIn(t, "make boosted", got, pkt(opcodes.Send_MAKER_RESULT, le32(0), le32(1)))
}
