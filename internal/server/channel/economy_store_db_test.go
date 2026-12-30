package channel

import (
	"context"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// cleanRows deletes what a test left behind in a table.
func cleanRows(t *testing.T, db *DB, query string, args ...any) {
	t.Helper()
	t.Cleanup(func() {
		if _, err := db.sql.ExecContext(context.Background(), query, args...); err != nil {
			t.Errorf("%s: %v", query, err)
		}
	})
}

func execRow(t *testing.T, db *DB, query string, args ...any) int32 {
	t.Helper()
	res, err := db.sql.ExecContext(t.Context(), query, args...)
	if err != nil {
		t.Fatal(query, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return int32(id)
}

func storedName(t *testing.T, db *DB, id int32) (name string) {
	t.Helper()
	if err := db.sql.QueryRowContext(t.Context(), "SELECT name FROM characters WHERE id = ?", id).Scan(&name); err != nil {
		t.Fatal(err)
	}
	return name
}

func storedEquip() *character.Item {
	it := character.NewEquip(1302000, 1, 7)
	*it.Equip = character.Equip{
		UpgradeSlots: 7, Level: 2, Str: 1, Dex: 2, Int: 3, Luk: 4, HP: 5, MP: 6, WAtk: 17, MAtk: 8,
		WDef: 9, MDef: 10, Acc: 11, Avoid: 12, Hands: 13, Speed: 14, Jump: 15, Vicious: 1,
		ItemLevel: 2, ItemExp: 3, RingID: -1,
	}
	it.Owner, it.GiftFrom = "Maker", "Friend"
	return it
}

// The cash shop's and the hired merchant's rows are what the store reads back.
func TestCashAndMerchantStoreInDatabase(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	account, id := addThrowaway(t, db)
	st := &mysqlEconomyStore{db: db.sql}
	name := storedName(t, db, id)

	for _, c := range []struct{ kind, add, spend int32 }{
		{cashNXCredit, 100, 30}, {cashMaplePoint, 200, 40}, {cashNXPrepaid, 300, 50},
	} {
		if err := st.ModifyCash(ctx, account, int(c.kind), c.add); err != nil {
			t.Fatal(err)
		}
		if ok, err := st.SpendCash(ctx, account, int(c.kind), c.spend); !ok || err != nil {
			t.Fatal("spend", ok, err)
		}
		if ok, err := st.SpendCash(ctx, account, int(c.kind), 1000); ok || err != nil {
			t.Fatal("spent what is not there", ok, err)
		}
	}
	info, err := st.AccountEconomy(ctx, account)
	if err != nil || info.NXCredit != 70 || info.MaplePoint != 160 || info.NXPrepaid != 250 {
		t.Fatalf("economy %+v, %v", info, err)
	}
	if err := st.ModifyCash(ctx, account, cashNXCredit, -1000); err != nil {
		t.Fatal(err)
	}
	if info, _ := st.AccountEconomy(ctx, account); info.NXCredit != 0 {
		t.Errorf("credit went below zero: %d", info.NXCredit)
	}
	if err := st.ModifyCash(ctx, account, 9, 1); err == nil {
		t.Error("an unknown kind of cash was accepted")
	}
	for _, c := range []struct{ kind, cost int32 }{{9, 1}, {cashNXCredit, -1}} {
		if ok, err := st.SpendCash(ctx, account, int(c.kind), c.cost); ok || err != nil {
			t.Error("spent", c, ok, err)
		}
	}

	if cid, acc, _, found, err := st.CharInfoByName(ctx, name); cid != id || acc != account || !found || err != nil {
		t.Error("by name", cid, acc, found, err)
	}
	if _, _, _, found, err := st.CharInfoByName(ctx, "zz_nobody"); found || err != nil {
		t.Error("nobody", found, err)
	}
	if acc, err := st.AccountIDByCharID(ctx, id); acc != account || err != nil {
		t.Error("account of the character", acc, err)
	}

	// The locker: what is saved is loaded, and saving again replaces it.
	cleanRows(t, db, "DELETE e, i FROM inventoryitems i LEFT JOIN inventoryequipment e USING (inventoryitemid) WHERE i.accountid = ?", account)
	equip, stack := storedEquip(), character.NewItem(2000000, 2, 5)
	for range 2 {
		if err := st.SaveCashLocker(ctx, character.StoreCashExplorer, account, []*character.Item{equip, stack}); err != nil {
			t.Fatal(err)
		}
	}
	locker, err := st.LoadCashLocker(ctx, character.StoreCashExplorer, account)
	if err != nil || len(locker) != 2 {
		t.Fatalf("locker %v, %v", locker, err)
	}
	for _, it := range locker {
		if it.Equip != nil && (it.Equip.WAtk != 17 || it.Owner != "Maker") {
			t.Errorf("equip %+v", it.Equip)
		}
		if it.Equip == nil && it.Quantity != 5 {
			t.Errorf("stack %+v", it)
		}
	}

	// Gifts are told of once.
	cleanRows(t, db, "DELETE FROM gifts WHERE `to` = ?", id)
	if err := st.InsertGift(ctx, id, "Friend", "Enjoy", 10000001, -1); err != nil {
		t.Fatal(err)
	}
	gifts, err := st.LoadAndConsumeGifts(ctx, id)
	if err != nil || len(gifts) != 1 || gifts[0].FromName != "Friend" || gifts[0].Message != "Enjoy" || gifts[0].SN != 10000001 {
		t.Fatalf("gifts %+v, %v", gifts, err)
	}
	if gifts, err := st.LoadAndConsumeGifts(ctx, id); err != nil || len(gifts) != 0 {
		t.Error("told of again", gifts, err)
	}

	cleanRows(t, db, "DELETE FROM notes WHERE `to` = ?", name)
	if err := st.InsertNote(ctx, name, "Friend", "Hi", 5, 1); err != nil {
		t.Fatal(err)
	}
	if notes, err := db.Notes(ctx, name); err != nil || len(notes) != 1 || notes[0].Message != "Hi" || notes[0].Fame != 1 {
		t.Error("notes", notes, err)
	}

	cleanRows(t, db, "DELETE FROM wishlists WHERE charid = ?", id)
	if err := st.SaveWishlist(ctx, id, []int32{7, 0, 9}); err != nil {
		t.Fatal(err)
	}
	if got, err := st.LoadWishlist(ctx, id); err != nil || !reflect.DeepEqual(got, []int32{7, 9}) {
		t.Error("wishlist", got, err)
	}

	special := int32(1<<30) + id
	execRow(t, db, "INSERT INTO specialcashitems (id, sn, modifier, info) VALUES (?, 5, 1024, 1)", special)
	cleanRows(t, db, "DELETE FROM specialcashitems WHERE id = ?", special)
	items, err := st.LoadSpecialCashItems(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, sc := range items {
		if sc.ID == special {
			found = sc == specialCashItem{ID: special, SN: 5, Modifier: 1024, Info: 1}
		}
	}
	if !found {
		t.Error("the special item is not among", items)
	}

	// A coupon is claimed once.
	code := "ZZ" + strconv.Itoa(int(id)) + "X" + strconv.Itoa(rand.IntN(1e6))
	codeID := execRow(t, db, "INSERT INTO nxcode (code, expiration) VALUES (?, 99)", code)
	cleanRows(t, db, "DELETE FROM nxcode WHERE id = ?", codeID)
	execRow(t, db, "INSERT INTO nxcode_items (codeid, type, item, quantity) VALUES (?, 5, 2000000, 3)", codeID)
	cleanRows(t, db, "DELETE FROM nxcode_items WHERE codeid = ?", codeID)
	got, retriever, expires, ok, err := st.LookupCoupon(ctx, code)
	if got != codeID || retriever.Valid || expires != 99 || !ok || err != nil {
		t.Error("coupon", got, retriever, expires, ok, err)
	}
	if _, _, _, ok, err := st.LookupCoupon(ctx, "ZZNONE"); ok || err != nil {
		t.Error("no coupon", ok, err)
	}
	for _, want := range []bool{true, false} {
		if ok, err := st.ClaimCoupon(ctx, codeID, name); ok != want || err != nil {
			t.Error("claim", ok, err)
		}
	}
	if rewards, err := st.LoadCouponItems(ctx, codeID); err != nil || !reflect.DeepEqual(rewards, []couponReward{{5, 2000000, 3}}) {
		t.Error("rewards", rewards, err)
	}

	// The hired merchant's goods, mesos and flag.
	cleanRows(t, db, "DELETE FROM fredstorage WHERE cid = ?", id)
	cleanRows(t, db, "DELETE FROM inventorymerchant WHERE characterid = ?", id)
	cleanRows(t, db, "DELETE e, i FROM inventoryitems i LEFT JOIN inventoryequipment e USING (inventoryitemid) WHERE i.characterid = ?", id)
	goods := []merchantItemRow{{Item: storedEquip(), Bundles: 1}, {Item: character.NewItem(2000000, 2, 10), Bundles: 3}}
	for range 2 {
		if err := st.SaveMerchantItems(ctx, id, goods); err != nil {
			t.Fatal(err)
		}
	}
	kept, err := st.LoadMerchantItems(ctx, id)
	if err != nil || len(kept) != 2 {
		t.Fatalf("goods %v, %v", kept, err)
	}
	for _, row := range kept {
		if want := map[bool]int16{true: 1, false: 3}[row.Item.Equip != nil]; row.Bundles != want {
			t.Errorf("item %d in %d bundles", row.Item.ItemID, row.Bundles)
		}
	}
	if err := st.SetMerchantMesos(ctx, id, 1234); err != nil {
		t.Fatal(err)
	}
	if m, err := st.LoadMerchantMesos(ctx, id); m != 1234 || err != nil {
		t.Error("mesos", m, err)
	}
	for _, has := range []bool{true, false, true} {
		if err := st.SetHasMerchant(ctx, id, has); err != nil {
			t.Fatal(err)
		}
		if row := characterRow(t, db, id); (row["HasMerchant"] == "1") != has {
			t.Error("HasMerchant", row["HasMerchant"], has)
		}
	}
	if err := st.ClearMerchantStorage(ctx, id); err != nil {
		t.Fatal(err)
	}
	row := characterRow(t, db, id)
	if kept, err := st.LoadMerchantItems(ctx, id); err != nil || len(kept) != 0 || row["MerchantMesos"] != "0" || row["HasMerchant"] != "0" {
		t.Error("not cleared", kept, err, row["MerchantMesos"], row["HasMerchant"])
	}
}

// The MTS: listings, the cart, offers, and what happens when time runs out.
func TestMTSStoreInDatabase(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, seller := addThrowaway(t, db)
	_, buyer := addThrowaway(t, db)
	st := &mysqlEconomyStore{db: db.sql}
	for _, id := range []int32{seller, buyer} {
		cleanRows(t, db, "DELETE FROM mts_cart WHERE cid = ?", id)
		cleanRows(t, db, "DELETE FROM mts_history WHERE cid = ?", id)
		cleanRows(t, db, "DELETE FROM mts_notices WHERE cid = ?", id)
		cleanRows(t, db, "DELETE FROM mts_items WHERE seller = ?", id)
	}
	insert := func(m mtsItem) int32 {
		t.Helper()
		if m.Item == nil {
			m.Item = character.NewItem(2000000, 1, 4)
		}
		got, err := st.MTSInsert(ctx, &m)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	get := func(id int32) *mtsItem {
		t.Helper()
		m, err := st.MTSGet(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	// A type of its own keeps other tests' listings out of the tab's list.
	kind := int32(100 + rand.IntN(1e6))
	now := int64(1_000_000_000_000)

	sale := insert(mtsItem{Tab: mtsTabForSale, Type: kind, Seller: seller, SellerName: "zzsell", Price: 500, Item: storedEquip(), Ends: now})
	if m := get(sale); m == nil || m.Price != 500 || m.Item.Equip == nil || *m.Item.Equip != *storedEquip().Equip ||
		m.Item.Owner != "Maker" || m.Item.GiftFrom != "Friend" || m.Ends != now {
		t.Fatalf("listing %+v", m)
	}
	if m := get(-1); m != nil {
		t.Error("a listing from nowhere", m)
	}
	auction := insert(mtsItem{Tab: mtsTabAuction, Type: kind, Seller: seller, SellerName: "zzsell", Price: 600, Bid: 1000, Bidder: buyer, Bids: 1, Ends: now + 1})
	wanted := insert(mtsItem{Tab: mtsTabWanted, Type: kind, Seller: buyer, SellerName: "zz_buy", Price: 800, Held: 800, Comment: "please"})
	offer := insert(mtsItem{Tab: mtsTabOffer, Type: kind, Seller: seller, SellerName: "zzsell", Wanted: wanted})
	other := insert(mtsItem{Tab: mtsTabOffer, Type: kind, Seller: seller, SellerName: "zzsell", Wanted: wanted})

	find := func(q mtsQuery, want ...int32) {
		t.Helper()
		list, total, err := st.MTSFind(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int32
		for _, m := range list {
			ids = append(ids, m.ID)
		}
		if total != len(want) || !slices.Equal(ids, want) {
			t.Error("found", ids, total, "of", q, "not", want)
		}
	}
	find(mtsQuery{Tabs: []int32{mtsTabForSale}, Type: kind}, sale)
	find(mtsQuery{Type: kind, SellerLike: "zsel"}, other, offer, auction, sale)
	find(mtsQuery{Type: kind, SellerLike: "zz_"}, wanted) // "_" is not a wildcard
	find(mtsQuery{Type: kind, ByItem: true})
	find(mtsQuery{Type: kind, ByItem: true, ItemIDs: []int32{storedEquip().ItemID}}, sale)
	find(mtsQuery{Type: kind, SellerOrBidder: buyer}, wanted, auction)
	find(mtsQuery{Type: kind, Wanted: wanted}, offer, other) // oldest first
	find(mtsQuery{Type: kind, EndedBy: now}, sale)
	find(mtsQuery{Type: kind, Transfer: 1})
	if list, total, err := st.MTSFind(ctx, mtsQuery{Type: kind, Page: 1}); err != nil || total != 5 || len(list) != 0 {
		t.Error("second page", list, total, err)
	}
	if ok, err := st.MTSCartAdd(ctx, buyer, sale); !ok || err != nil {
		t.Error("cart", ok, err)
	}
	if ok, err := st.MTSCartAdd(ctx, buyer, sale); ok || err != nil {
		t.Error("twice in the cart", ok, err)
	}
	find(mtsQuery{CartOf: buyer}, sale)
	for _, remove := range []func() error{
		func() error { return st.MTSCartRemove(ctx, buyer, sale) },
		func() error { _, err := st.MTSCartAdd(ctx, buyer, sale); return err },
		func() error { return st.MTSCartClearItem(ctx, sale) },
	} {
		if err := remove(); err != nil {
			t.Fatal(err)
		}
	}
	find(mtsQuery{CartOf: buyer})

	for range 2 {
		if err := st.MTSAddNotice(ctx, buyer, 400); err != nil {
			t.Fatal(err)
		}
	}
	if listings, nx, err := st.MTSPopNotice(ctx, buyer); listings != 2 || nx != 800 || err != nil {
		t.Error("notice", listings, nx, err)
	}
	if listings, _, err := st.MTSPopNotice(ctx, buyer); listings != 0 || err != nil {
		t.Error("told again", listings, err)
	}
	for _, h := range []mtsHistoryRow{{CharID: seller, ItemID: 2000000, Quantity: 4, Price: 9, Fee: 1, Status: mtsHistSold, Time: now}, {CharID: seller, ItemID: 2000001, Time: now}} {
		if err := st.MTSInsertHistory(ctx, h); err != nil {
			t.Fatal(err)
		}
	}
	if rows, err := st.MTSListHistory(ctx, seller); err != nil || len(rows) != 2 || rows[0].ItemID != 2000001 || rows[1].Fee != 1 || rows[1].Quantity != 4 {
		t.Error("history", rows, err)
	}

	m := get(sale)
	m.Price, m.SellerName = 42, "zzelse"
	if err := st.MTSUpdate(ctx, m); err != nil {
		t.Fatal(err)
	}
	if m := get(sale); m.Price != 42 || m.SellerName != "zzelse" {
		t.Error("not updated", m)
	}
	if err := st.MTSDelete(ctx, sale); err != nil {
		t.Fatal(err)
	}
	if m := get(sale); m != nil {
		t.Error("not deleted", m)
	}
}

// Every statement of the store fails when its context is done, and says so.
func TestEconomyStoreReportsFailure(t *testing.T) {
	db := openTestDB(t)
	st := &mysqlEconomyStore{db: db.sql}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	item := character.NewItem(2000000, 1, 1)
	for i, call := range []func() error{
		func() error { _, err := st.AccountEconomy(ctx, -1); return err },
		func() error { return st.ModifyCash(ctx, -1, cashNXCredit, 1) },
		func() error { _, err := st.SpendCash(ctx, -1, cashNXCredit, 1); return err },
		func() error { _, err := st.AccountIDByCharID(ctx, -1); return err },
		func() error { _, _, _, _, err := st.CharInfoByName(ctx, "x"); return err },
		func() error { _, err := st.LoadCashLocker(ctx, character.StoreCashExplorer, -1); return err },
		func() error { return st.SaveCashLocker(ctx, character.StoreCashExplorer, -1, nil) },
		func() error { _, err := st.LoadAndConsumeGifts(ctx, -1); return err },
		func() error { return st.InsertGift(ctx, -1, "", "", 0, 0) },
		func() error { return st.InsertNote(ctx, "", "", "", 0, 0) },
		func() error { _, err := st.LoadWishlist(ctx, -1); return err },
		func() error { return st.SaveWishlist(ctx, -1, nil) },
		func() error { _, err := st.LoadSpecialCashItems(ctx); return err },
		func() error { _, _, _, _, err := st.LookupCoupon(ctx, "x"); return err },
		func() error { _, err := st.ClaimCoupon(ctx, -1, "x"); return err },
		func() error { _, err := st.LoadCouponItems(ctx, -1); return err },
		func() error { _, err := st.LoadMerchantItems(ctx, -1); return err },
		func() error { return st.SaveMerchantItems(ctx, -1, []merchantItemRow{{Item: item}}) },
		func() error { _, err := st.LoadMerchantMesos(ctx, -1); return err },
		func() error { return st.SetMerchantMesos(ctx, -1, 0) },
		func() error { return st.SetHasMerchant(ctx, -1, true) },
		func() error { return st.ClearMerchantStorage(ctx, -1) },
		func() error { _, _, err := st.MTSPopNotice(ctx, -1); return err },
		func() error { return st.MTSAddNotice(ctx, -1, 1) },
		func() error { _, err := st.MTSInsert(ctx, &mtsItem{Item: item}); return err },
		func() error { _, err := st.MTSGet(ctx, -1); return err },
		func() error { return st.MTSUpdate(ctx, &mtsItem{}) },
		func() error { return st.MTSDelete(ctx, -1) },
		func() error { _, _, err := st.MTSFind(ctx, mtsQuery{Seller: -1}); return err },
		func() error { _, err := st.MTSCartAdd(ctx, -1, -1); return err },
		func() error { return st.MTSCartRemove(ctx, -1, -1) },
		func() error { return st.MTSCartClearItem(ctx, -1) },
		func() error { return st.MTSInsertHistory(ctx, mtsHistoryRow{}) },
		func() error { _, err := st.MTSListHistory(ctx, -1); return err },
	} {
		if call() == nil {
			t.Error("call", i, "reports no error")
		}
	}
}
