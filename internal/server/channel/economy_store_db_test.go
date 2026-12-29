package channel

import (
	"context"
	"math/rand/v2"
	"reflect"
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
	sellerAcc, seller := addThrowaway(t, db)
	buyerAcc, buyer := addThrowaway(t, db)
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
	sold := insert(mtsItem{Tab: mtsTabAuction, Type: kind, Seller: seller, SellerName: "zzsell", Price: 600, Bid: 1000, Bidder: buyer, Bids: 1, Ends: now})
	unsold := insert(mtsItem{Tab: mtsTabAuction, Type: kind, Seller: seller, SellerName: "zzsell", Price: 700, Ends: now})
	wanted := insert(mtsItem{Tab: mtsTabWanted, Type: kind, Seller: buyer, SellerName: "zzbuy", Price: 800, Held: 800, Comment: "please", Ends: now})
	offer := insert(mtsItem{Tab: mtsTabForSale, Type: kind, Seller: seller, SellerName: "zzsell", Transfer: 2, Wanted: wanted})
	other := insert(mtsItem{Tab: mtsTabForSale, Type: kind, Seller: seller, SellerName: "zzsell", Transfer: 2, Wanted: wanted})

	if n, err := st.MTSCountActive(ctx, seller); n != 3 || err != nil {
		t.Error("active", n, err)
	}
	if list, total, err := st.MTSList(ctx, mtsTabForSale, int(kind), 0, " zzsell ", 0, 0); err != nil || total != 1 || len(list) != 1 || list[0].ID != sale {
		t.Error("for sale", list, total, err)
	}
	if list, err := st.MTSNotYetSold(ctx, seller); err != nil || len(list) != 3 || list[0].ID != unsold {
		t.Error("not yet sold", list, err)
	}
	if list, err := st.MTSWantedOffers(ctx, wanted); err != nil || len(list) != 2 || list[0].ID != offer {
		t.Error("offers", list, err)
	}
	if ok, err := st.MTSCartAdd(ctx, buyer, sale); !ok || err != nil {
		t.Error("cart", ok, err)
	}
	if ok, err := st.MTSCartAdd(ctx, buyer, sale); ok || err != nil {
		t.Error("twice in the cart", ok, err)
	}
	myPage := func(who int32, mode int) (ids []int32) {
		t.Helper()
		list, total, err := st.MTSList(ctx, mtsTabMyPage, 0, 0, "", who, mode)
		if err != nil || total != len(list) {
			t.Fatal(total, list, err)
		}
		for _, m := range list {
			ids = append(ids, m.ID)
		}
		return ids
	}
	for _, c := range []struct {
		who  int32
		mode int
		want []int32
	}{
		{buyer, 0, []int32{sale}},
		{buyer, 1, []int32{wanted, sold}},
		{seller, 2, []int32{other, offer}},
		{seller, 3, []int32{unsold, sold, sale}},
	} {
		if got := myPage(c.who, c.mode); !reflect.DeepEqual(got, c.want) {
			t.Error("my page", c.mode, got, c.want)
		}
	}
	for _, remove := range []func() error{
		func() error { return st.MTSCartRemove(ctx, buyer, sale) },
		func() error { _, err := st.MTSCartAdd(ctx, buyer, sale); return err },
		func() error { return st.MTSCartClearItem(ctx, sale) },
	} {
		if err := remove(); err != nil {
			t.Fatal(err)
		}
	}
	if got := myPage(buyer, 0); len(got) != 0 {
		t.Error("still in the cart", got)
	}
	if err := st.MTSReturnOtherOffers(ctx, wanted, offer); err != nil {
		t.Fatal(err)
	}
	if list, err := st.MTSTransferInv(ctx, seller); err != nil || len(list) != 1 || list[0].ID != other {
		t.Error("returned offer", list, err)
	}

	// Time runs out. MTSSettle is global, so the listings of this test end long before now.
	if err := st.MTSSettle(ctx, now); err != nil {
		t.Fatal(err)
	}
	if m := get(sale); m.Transfer != 1 || m.Seller != seller {
		t.Error("the unsold item does not return", m)
	}
	if m := get(sold); m.Transfer != 1 || m.Seller != buyer {
		t.Error("the winner does not get the item", m)
	}
	if m := get(unsold); m.Transfer != 1 || m.Seller != seller {
		t.Error("the auction without bids does not return", m)
	}
	if m := get(wanted); m != nil {
		t.Error("the request is still there", m)
	}
	if m := get(offer); m.Transfer != 1 || m.Wanted != 0 {
		t.Error("the offer does not return", m)
	}
	if info, err := st.AccountEconomy(ctx, sellerAcc); err != nil || info.NXPrepaid != mtsAfterFee(1000) {
		t.Error("the seller was paid", info.NXPrepaid, err)
	}
	if info, err := st.AccountEconomy(ctx, buyerAcc); err != nil || info.NXPrepaid != 800 {
		t.Error("the held NX does not return", info.NXPrepaid, err)
	}
	if listings, nx, ok, err := st.MTSPopNotice(ctx, buyer); listings != 1 || nx != 800 || !ok || err != nil {
		t.Error("notice", listings, nx, ok, err)
	}
	if _, _, ok, err := st.MTSPopNotice(ctx, buyer); ok || err != nil {
		t.Error("told again", ok, err)
	}
	history := func(who int32) map[int32]int {
		t.Helper()
		rows, err := st.MTSListHistory(ctx, who)
		if err != nil {
			t.Fatal(err)
		}
		n := map[int32]int{}
		for _, h := range rows {
			n[h.Status]++
		}
		return n
	}
	if got := history(seller); !reflect.DeepEqual(got, map[int32]int{mtsHistExpired: 2, mtsHistSold: 1}) {
		t.Error("seller's history", got)
	}
	if got := history(buyer); !reflect.DeepEqual(got, map[int32]int{mtsHistExpired: 1, mtsHistBought: 1}) {
		t.Error("buyer's history", got)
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
		func() error { return st.MTSSettle(ctx, 1) },
		func() error { _, _, _, err := st.MTSPopNotice(ctx, -1); return err },
		func() error { _, err := st.MTSCountActive(ctx, -1); return err },
		func() error { _, err := st.MTSInsert(ctx, &mtsItem{Item: item}); return err },
		func() error { _, err := st.MTSGet(ctx, -1); return err },
		func() error { return st.MTSUpdate(ctx, &mtsItem{}) },
		func() error { return st.MTSDelete(ctx, -1) },
		func() error { _, _, err := st.MTSList(ctx, mtsTabForSale, 0, 0, "", -1, 0); return err },
		func() error { _, err := st.MTSNotYetSold(ctx, -1); return err },
		func() error { _, err := st.MTSTransferInv(ctx, -1); return err },
		func() error { _, err := st.MTSCartAdd(ctx, -1, -1); return err },
		func() error { return st.MTSCartRemove(ctx, -1, -1) },
		func() error { return st.MTSCartClearItem(ctx, -1) },
		func() error { _, err := st.MTSWantedOffers(ctx, -1); return err },
		func() error { return st.MTSReturnOtherOffers(ctx, -1, -1) },
		func() error { return st.MTSInsertHistory(ctx, mtsHistoryRow{}) },
		func() error { _, err := st.MTSListHistory(ctx, -1); return err },
	} {
		if call() == nil {
			t.Error("call", i, "reports no error")
		}
	}
}
