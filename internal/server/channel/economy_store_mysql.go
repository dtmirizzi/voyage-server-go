package channel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// --- MySQL Economy Store (real MariaDB/MySQL schema parity) ---

type mysqlEconomyStore struct {
	db *sql.DB

	settling sync.Mutex // Java's MTSHandler.LOCK: an auction must be settled once
}

func cashColumn(cashType int) (string, bool) {
	switch cashType {
	case cashNXCredit:
		return "nxCredit", true
	case cashMaplePoint:
		return "maplePoint", true
	case cashNXPrepaid:
		return "nxPrepaid", true
	}
	return "", false
}

func (d *mysqlEconomyStore) AccountEconomy(ctx context.Context, accountID int32) (accountEconomyInfo, error) {
	var info accountEconomyInfo
	var bday sql.NullString
	var nxC, mp, nxP sql.NullInt32
	err := d.db.QueryRowContext(ctx,
		"SELECT `name`, DATE_FORMAT(birthday, '%Y-%m-%d'), COALESCE(nxCredit, 0), COALESCE(maplePoint, 0), COALESCE(nxPrepaid, 0), characterslots FROM accounts WHERE id = ?",
		accountID).Scan(&info.Name, &bday, &nxC, &mp, &nxP, &info.CharSlots)
	if err != nil {
		return info, err
	}
	info.Birthday = bday.String
	info.NXCredit = nxC.Int32
	info.MaplePoint = mp.Int32
	info.NXPrepaid = nxP.Int32
	return info, nil
}

func (d *mysqlEconomyStore) ModifyCash(ctx context.Context, accountID int32, cashType int, delta int32) error {
	col, ok := cashColumn(cashType)
	if !ok {
		return fmt.Errorf("channel: unknown cash type %d", cashType)
	}
	_, err := d.db.ExecContext(ctx,
		"UPDATE accounts SET "+col+" = GREATEST(0, COALESCE("+col+", 0) + ?) WHERE id = ?",
		delta, accountID)
	return err
}

func (d *mysqlEconomyStore) SpendCash(ctx context.Context, accountID int32, cashType int, cost int32) (bool, error) {
	if cost < 0 {
		return false, nil
	}
	col, ok := cashColumn(cashType)
	if !ok {
		return false, nil
	}
	res, err := d.db.ExecContext(ctx,
		"UPDATE accounts SET "+col+" = COALESCE("+col+", 0) - ? WHERE id = ? AND COALESCE("+col+", 0) >= ?",
		cost, accountID, cost)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (d *mysqlEconomyStore) AccountIDByCharID(ctx context.Context, charID int32) (int32, error) {
	var accID int32
	err := d.db.QueryRowContext(ctx, "SELECT accountid FROM characters WHERE id = ?", charID).Scan(&accID)
	return accID, err
}

func (d *mysqlEconomyStore) CharInfoByName(ctx context.Context, name string) (int32, int32, character.Job, bool, error) {
	var cid, accID, jobID int32
	err := d.db.QueryRowContext(ctx, "SELECT id, accountid, job FROM characters WHERE `name` = ?", name).Scan(&cid, &accID, &jobID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, 0, false, err
	}
	return cid, accID, character.Job(jobID), true, nil
}

func (d *mysqlEconomyStore) LoadCashLocker(ctx context.Context, store character.ItemStore, accountID int32) ([]*character.Item, error) {
	rows, err := d.db.QueryContext(ctx, character.SelectItemsSQL(store, false), store, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []*character.Item
	for rows.Next() {
		r, err := character.ScanItemRow(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, r.Item)
	}
	return items, rows.Err()
}

func (d *mysqlEconomyStore) SaveCashLocker(ctx context.Context, store character.ItemStore, accountID int32, items []*character.Item) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, character.DeleteItemsSQL(store), store, accountID); err != nil {
		return err
	}
	for _, it := range items {
		q, args := character.InsertItemSQL(store, accountID, it.InventoryType(), it)
		res, err := tx.ExecContext(ctx, q, args...)
		if err != nil {
			return err
		}
		if it.Equip != nil {
			id, err := res.LastInsertId()
			if err != nil {
				return err
			}
			eq, eargs := character.InsertEquipSQL(int32(id), it.Equip)
			if _, err := tx.ExecContext(ctx, eq, eargs...); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (d *mysqlEconomyStore) LoadAndConsumeGifts(ctx context.Context, charID int32) ([]cashGift, error) {
	rows, err := d.db.QueryContext(ctx,
		"SELECT id, `to`, `from`, message, sn, ringid FROM gifts WHERE `to` = ?", charID)
	if err != nil {
		return nil, err
	}
	var out []cashGift
	for rows.Next() {
		var g cashGift
		if err := rows.Scan(&g.ID, &g.ToCharID, &g.FromName, &g.Message, &g.SN, &g.RingID); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) > 0 {
		if _, err := d.db.ExecContext(ctx, "DELETE FROM gifts WHERE `to` = ?", charID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (d *mysqlEconomyStore) InsertGift(ctx context.Context, toCharID int32, fromName, message string, sn, ringID int32) error {
	_, err := d.db.ExecContext(ctx,
		"INSERT INTO gifts (`to`, `from`, message, sn, ringid) VALUES (?, ?, ?, ?, ?)",
		toCharID, fromName, message, sn, ringID)
	return err
}

func (d *mysqlEconomyStore) InsertNote(ctx context.Context, toName, fromName, message string, timestamp int64, fame int32) error {
	_, err := d.db.ExecContext(ctx,
		"INSERT INTO notes (`to`, `from`, message, timestamp, fame) VALUES (?, ?, ?, ?, ?)",
		toName, fromName, message, timestamp, fame)
	return err
}

func (d *mysqlEconomyStore) LoadWishlist(ctx context.Context, charID int32) ([]int32, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT sn FROM wishlists WHERE charid = ? ORDER BY id ASC", charID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sns []int32
	for rows.Next() {
		var sn int32
		if err := rows.Scan(&sn); err != nil {
			return nil, err
		}
		sns = append(sns, sn)
	}
	return sns, rows.Err()
}

func (d *mysqlEconomyStore) SaveWishlist(ctx context.Context, charID int32, sns []int32) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "DELETE FROM wishlists WHERE charid = ?", charID); err != nil {
		return err
	}
	for _, sn := range sns {
		if sn == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO wishlists (charid, sn) VALUES (?, ?)", charID, sn); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *mysqlEconomyStore) LoadSpecialCashItems(ctx context.Context) ([]specialCashItem, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT id, sn, modifier, info FROM specialcashitems")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []specialCashItem
	for rows.Next() {
		var sc specialCashItem
		var info int32
		if err := rows.Scan(&sc.ID, &sc.SN, &sc.Modifier, &info); err != nil {
			return nil, err
		}
		sc.Info = byte(info)
		out = append(out, sc)
	}
	return out, rows.Err()
}

func (d *mysqlEconomyStore) LookupCoupon(ctx context.Context, code string) (int32, sql.NullString, int64, bool, error) {
	var id int32
	var ret sql.NullString
	var exp int64
	err := d.db.QueryRowContext(ctx,
		"SELECT id, retriever, expiration FROM nxcode WHERE code = ?", strings.ToUpper(code)).Scan(&id, &ret, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, sql.NullString{}, 0, false, nil
	}
	if err != nil {
		return 0, sql.NullString{}, 0, false, err
	}
	return id, ret, exp, true, nil
}

func (d *mysqlEconomyStore) ClaimCoupon(ctx context.Context, codeID int32, retriever string) (bool, error) {
	res, err := d.db.ExecContext(ctx,
		"UPDATE nxcode SET retriever = ? WHERE id = ? AND retriever IS NULL", retriever, codeID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (d *mysqlEconomyStore) LoadCouponItems(ctx context.Context, codeID int32) ([]couponReward, error) {
	rows, err := d.db.QueryContext(ctx,
		"SELECT type, item, quantity FROM nxcode_items WHERE codeid = ?", codeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []couponReward
	for rows.Next() {
		var r couponReward
		if err := rows.Scan(&r.Type, &r.ItemID, &r.Quantity); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *mysqlEconomyStore) LoadMerchantItems(ctx context.Context, charID int32) ([]merchantItemRow, error) {
	rows, err := d.db.QueryContext(ctx, character.SelectItemsSQL(character.StoreMerchant, false), character.StoreMerchant, charID)
	if err != nil {
		return nil, err
	}
	var base []character.ItemRow
	for rows.Next() {
		r, err := character.ScanItemRow(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		base = append(base, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	bundlesByID := make(map[int32]int16, len(base))
	brows, err := d.db.QueryContext(ctx, "SELECT inventoryitemid, bundles FROM inventorymerchant WHERE characterid = ?", charID)
	if err == nil {
		for brows.Next() {
			var iid, b int32
			if err := brows.Scan(&iid, &b); err == nil {
				bundlesByID[iid] = int16(b)
			}
		}
		brows.Close()
	}
	out := make([]merchantItemRow, len(base))
	for i, r := range base {
		b := bundlesByID[r.ID]
		if b <= 0 {
			b = 1
		}
		out[i] = merchantItemRow{Item: r.Item, Bundles: b}
	}
	return out, nil
}

func (d *mysqlEconomyStore) SaveMerchantItems(ctx context.Context, charID int32, items []merchantItemRow) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "DELETE FROM inventorymerchant WHERE characterid = ?", charID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, character.DeleteItemsSQL(character.StoreMerchant), character.StoreMerchant, charID); err != nil {
		return err
	}
	for _, row := range items {
		q, args := character.InsertItemSQL(character.StoreMerchant, charID, row.Item.InventoryType(), row.Item)
		res, err := tx.ExecContext(ctx, q, args...)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if row.Item.Equip != nil {
			eq, eargs := character.InsertEquipSQL(int32(id), row.Item.Equip)
			if _, err := tx.ExecContext(ctx, eq, eargs...); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO inventorymerchant (inventoryitemid, characterid, bundles) VALUES (?, ?, ?)",
			id, charID, row.Bundles); err != nil {
			return err
		}
	}
	if len(items) > 0 {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO fredstorage (cid, daynotes) VALUES (?, 0) ON DUPLICATE KEY UPDATE daynotes = 0, timestamp = CURRENT_TIMESTAMP",
			charID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *mysqlEconomyStore) LoadMerchantMesos(ctx context.Context, charID int32) (int32, error) {
	var m sql.NullInt32
	err := d.db.QueryRowContext(ctx, "SELECT COALESCE(MerchantMesos, 0) FROM characters WHERE id = ?", charID).Scan(&m)
	return m.Int32, err
}

func (d *mysqlEconomyStore) SetMerchantMesos(ctx context.Context, charID int32, mesos int32) error {
	_, err := d.db.ExecContext(ctx, "UPDATE characters SET MerchantMesos = ? WHERE id = ?", mesos, charID)
	return err
}

func (d *mysqlEconomyStore) SetHasMerchant(ctx context.Context, charID int32, has bool) error {
	v := 0
	if has {
		v = 1
	}
	_, err := d.db.ExecContext(ctx, "UPDATE characters SET HasMerchant = ? WHERE id = ?", v, charID)
	return err
}

func (d *mysqlEconomyStore) ClearMerchantStorage(ctx context.Context, charID int32) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "DELETE FROM inventorymerchant WHERE characterid = ?", charID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, character.DeleteItemsSQL(character.StoreMerchant), character.StoreMerchant, charID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM fredstorage WHERE cid = ?", charID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE characters SET MerchantMesos = 0, HasMerchant = 0 WHERE id = ?", charID); err != nil {
		return err
	}
	return tx.Commit()
}

const mtsSelectCols = `id, tab, type, itemid, quantity, seller, price, COALESCE(bid_incre,0), COALESCE(buy_now,0),
	COALESCE(position,0), COALESCE(upgradeslots,0), COALESCE(level,0), itemlevel, itemexp, ringid,
	COALESCE(str,0), COALESCE(dex,0), COALESCE(` + "`int`" + `,0), COALESCE(luk,0),
	COALESCE(hp,0), COALESCE(mp,0), COALESCE(watk,0), COALESCE(matk,0),
	COALESCE(wdef,0), COALESCE(mdef,0), COALESCE(acc,0), COALESCE(avoid,0),
	COALESCE(hands,0), COALESCE(speed,0), COALESCE(jump,0), COALESCE(locked,0),
	COALESCE(isequip,0), COALESCE(owner,''), sellername, sell_ends, COALESCE(transfer,0),
	vicious, flag, expiration, giftFrom, bid, bidder, bids, held, comment, wanted, ends`

func scanMTSItem(row interface{ Scan(...any) error }) (*mtsItem, error) {
	var m mtsItem
	var itemID, qty, pos, upg, lvl, itemLvl, itemExp, ringID int32
	var str, dex, int_, luk, hp, mp, watk, matk, wdef, mdef, acc, avoid, hands, speed, jump, locked int32
	var isEquip, vicious, flag int32
	var owner, sellEnds, giftFrom string
	var expiration int64
	err := row.Scan(
		&m.ID, &m.Tab, &m.Type, &itemID, &qty, &m.Seller, &m.Price, &m.BidIncre, &m.BuyNow,
		&pos, &upg, &lvl, &itemLvl, &itemExp, &ringID,
		&str, &dex, &int_, &luk, &hp, &mp, &watk, &matk, &wdef, &mdef, &acc, &avoid, &hands, &speed, &jump, &locked,
		&isEquip, &owner, &m.SellerName, &sellEnds, &m.Transfer,
		&vicious, &flag, &expiration, &giftFrom,
		&m.Bid, &m.Bidder, &m.Bids, &m.Held, &m.Comment, &m.Wanted, &m.Ends,
	)
	if err != nil {
		return nil, err
	}
	if m.Ends == 0 && sellEnds != "" {
		if parsed, err := strconv.ParseInt(sellEnds, 10, 64); err == nil {
			m.Ends = parsed
		}
	}
	if isEquip != 0 || character.ItemInventoryType(itemID) == character.InventoryEquip {
		eq := character.NewEquip(itemID, int16(pos), int8(upg))
		_ = eq.SetQuantity(int16(max(1, qty)))
		*eq.Equip = character.Equip{
			UpgradeSlots: int8(upg), Level: int8(lvl),
			Str: int16(str), Dex: int16(dex), Int: int16(int_), Luk: int16(luk),
			HP: int16(hp), MP: int16(mp), WAtk: int16(watk), MAtk: int16(matk),
			WDef: int16(wdef), MDef: int16(mdef), Acc: int16(acc), Avoid: int16(avoid),
			Hands: int16(hands), Speed: int16(speed), Jump: int16(jump),
			Locked: locked, Vicious: int16(vicious), ItemLevel: int8(itemLvl),
			ItemExp: float32(itemExp), RingID: ringID,
		}
		m.Item = eq
	} else {
		m.Item = character.NewItem(itemID, int16(pos), int16(qty))
	}
	m.Item.Owner = owner
	m.Item.Flag = int16(flag)
	m.Item.SetExpiration(expiration)
	m.Item.GiftFrom = giftFrom
	return &m, nil
}

func (d *mysqlEconomyStore) MTSSettle(ctx context.Context, nowMs int64) error {
	d.settling.Lock()
	defer d.settling.Unlock()
	rows, err := d.db.QueryContext(ctx,
		"SELECT "+mtsSelectCols+" FROM mts_items WHERE transfer = 0 AND ends > 0 AND ends <= ?", nowMs)
	if err != nil {
		return err
	}
	var expired []*mtsItem
	for rows.Next() {
		it, err := scanMTSItem(rows)
		if err != nil {
			rows.Close()
			return err
		}
		expired = append(expired, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, it := range expired {
		switch it.Tab {
		case mtsTabForSale:
			_, _ = d.db.ExecContext(ctx, "UPDATE mts_items SET transfer = 1 WHERE id = ?", it.ID)
			_ = d.MTSInsertHistory(ctx, mtsHistoryRow{
				CharID: it.Seller, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
				Price: it.Price, Status: mtsHistExpired, Time: nowMs,
			})
		case mtsTabAuction:
			if it.Bidder > 0 && it.Bid > 0 {
				if acc, err := d.AccountIDByCharID(ctx, it.Seller); err == nil {
					_ = d.ModifyCash(ctx, acc, cashNXPrepaid, mtsAfterFee(it.Bid))
				}
				_, _ = d.db.ExecContext(ctx, "UPDATE mts_items SET seller = ?, transfer = 1, held = 0 WHERE id = ?", it.Bidder, it.ID)
				_ = d.MTSInsertHistory(ctx, mtsHistoryRow{
					CharID: it.Seller, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
					Price: it.Bid, Fee: it.Bid - mtsAfterFee(it.Bid), Status: mtsHistSold, Time: nowMs,
				})
				_ = d.MTSInsertHistory(ctx, mtsHistoryRow{
					CharID: it.Bidder, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
					Price: it.Bid, Status: mtsHistBought, Time: nowMs,
				})
			} else {
				_, _ = d.db.ExecContext(ctx, "UPDATE mts_items SET transfer = 1 WHERE id = ?", it.ID)
				_ = d.MTSInsertHistory(ctx, mtsHistoryRow{
					CharID: it.Seller, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
					Price: it.Price, Status: mtsHistExpired, Time: nowMs,
				})
			}
		case mtsTabWanted:
			if it.Held > 0 {
				if acc, err := d.AccountIDByCharID(ctx, it.Seller); err == nil {
					_ = d.ModifyCash(ctx, acc, cashNXPrepaid, it.Held)
				}
				_, _ = d.db.ExecContext(ctx,
					"INSERT INTO mts_notices (cid, listings, nx) VALUES (?, 1, ?) ON DUPLICATE KEY UPDATE listings = listings + 1, nx = nx + VALUES(nx)",
					it.Seller, it.Held)
			}
			_ = d.MTSInsertHistory(ctx, mtsHistoryRow{
				CharID: it.Seller, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
				Price: it.Price, Status: mtsHistExpired, Time: nowMs,
			})
			_, _ = d.db.ExecContext(ctx, "UPDATE mts_items SET transfer = 1, wanted = 0 WHERE transfer = 2 AND wanted = ?", it.ID)
			_, _ = d.db.ExecContext(ctx, "DELETE FROM mts_items WHERE id = ?", it.ID)
		}
		_, _ = d.db.ExecContext(ctx, "DELETE FROM mts_cart WHERE itemid = ?", it.ID)
	}
	return nil
}

func (d *mysqlEconomyStore) MTSPopNotice(ctx context.Context, charID int32) (int32, int32, bool, error) {
	var listings, nx int32
	err := d.db.QueryRowContext(ctx, "SELECT listings, nx FROM mts_notices WHERE cid = ?", charID).Scan(&listings, &nx)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, false, err
	}
	_, _ = d.db.ExecContext(ctx, "DELETE FROM mts_notices WHERE cid = ?", charID)
	return listings, nx, true, nil
}

func (d *mysqlEconomyStore) MTSCountActive(ctx context.Context, charID int32) (int, error) {
	var n int
	err := d.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM mts_items WHERE seller = ? AND transfer = 0", charID).Scan(&n)
	return n, err
}

func (d *mysqlEconomyStore) MTSInsert(ctx context.Context, m *mtsItem) (int32, error) {
	it := m.Item
	isEq := 0
	var upg, lvl, itemLvl, itemExp, ringID int32
	var str, dex, int_, luk, hp, mp, watk, matk, wdef, mdef, acc, avoid, hands, speed, jump, locked, vicious int32
	itemLvl = 1
	ringID = -1
	if it.Equip != nil {
		isEq = 1
		e := it.Equip
		upg, lvl = int32(e.UpgradeSlots), int32(e.Level)
		itemLvl, itemExp, ringID = int32(e.ItemLevel), e.ItemExpInt(), e.RingID
		str, dex, int_, luk = int32(e.Str), int32(e.Dex), int32(e.Int), int32(e.Luk)
		hp, mp, watk, matk = int32(e.HP), int32(e.MP), int32(e.WAtk), int32(e.MAtk)
		wdef, mdef, acc, avoid = int32(e.WDef), int32(e.MDef), int32(e.Acc), int32(e.Avoid)
		hands, speed, jump, locked, vicious = int32(e.Hands), int32(e.Speed), int32(e.Jump), e.Locked, int32(e.Vicious)
	}
	sellEnds := strconv.FormatInt(m.Ends, 10)
	if len(sellEnds) > 16 {
		sellEnds = sellEnds[:16]
	}
	res, err := d.db.ExecContext(ctx,
		`INSERT INTO mts_items (
			tab, type, itemid, quantity, seller, price, bid_incre, buy_now, position,
			upgradeslots, level, itemlevel, itemexp, ringid,
			str, dex, `+"`int`"+`, luk, hp, mp, watk, matk, wdef, mdef, acc, avoid,
			hands, speed, jump, locked, isequip, owner, sellername, sell_ends,
			transfer, vicious, flag, expiration, giftFrom,
			bid, bidder, bids, held, comment, wanted, ends
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.Tab, m.Type, it.ItemID, it.Quantity, m.Seller, m.Price, m.BidIncre, m.BuyNow, it.Position,
		upg, lvl, itemLvl, itemExp, ringID,
		str, dex, int_, luk, hp, mp, watk, matk, wdef, mdef, acc, avoid,
		hands, speed, jump, locked, isEq, it.Owner, m.SellerName, sellEnds,
		m.Transfer, vicious, it.Flag, it.Expiration, it.GiftFrom,
		m.Bid, m.Bidder, m.Bids, m.Held, m.Comment, m.Wanted, m.Ends)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	return int32(id), err
}

func (d *mysqlEconomyStore) MTSGet(ctx context.Context, id int32) (*mtsItem, error) {
	row := d.db.QueryRowContext(ctx, "SELECT "+mtsSelectCols+" FROM mts_items WHERE id = ?", id)
	it, err := scanMTSItem(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return it, err
}

func (d *mysqlEconomyStore) MTSUpdate(ctx context.Context, m *mtsItem) error {
	_, err := d.db.ExecContext(ctx,
		"UPDATE mts_items SET seller = ?, sellername = ?, price = ?, transfer = ?, bid = ?, bidder = ?, bids = ?, held = ?, wanted = ?, ends = ? WHERE id = ?",
		m.Seller, m.SellerName, m.Price, m.Transfer, m.Bid, m.Bidder, m.Bids, m.Held, m.Wanted, m.Ends, m.ID)
	return err
}

func (d *mysqlEconomyStore) MTSDelete(ctx context.Context, id int32) error {
	_, err := d.db.ExecContext(ctx, "DELETE FROM mts_items WHERE id = ?", id)
	return err
}

func (d *mysqlEconomyStore) MTSList(ctx context.Context, tab, itemType, page int, search string, charID int32, subMode int) ([]*mtsItem, int, error) {
	var where string
	var args []any
	if tab == mtsTabMyPage {
		switch subMode {
		case 0: // Cart
			where = "transfer = 0 AND id IN (SELECT itemid FROM mts_cart WHERE cid = ?)"
			args = append(args, charID)
		case 1: // Active bids or wanted
			where = "transfer = 0 AND (bidder = ? OR (tab = 3 AND seller = ?))"
			args = append(args, charID, charID)
		case 2: // Offered to wanted
			where = "transfer = 2 AND seller = ?"
			args = append(args, charID)
		default:
			where = "transfer = 0 AND seller = ?"
			args = append(args, charID)
		}
	} else {
		where = "transfer = 0 AND tab = ?"
		args = append(args, tab)
		if itemType != 0 {
			where += " AND type = ?"
			args = append(args, itemType)
		}
		if s := strings.TrimSpace(search); s != "" {
			where += " AND (sellername LIKE ? OR comment LIKE ? OR CAST(itemid AS CHAR) LIKE ?)"
			pat := "%" + s + "%"
			args = append(args, pat, pat, pat)
		}
	}
	var total int
	if err := d.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM mts_items WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	qArgs := append(slices.Clone(args), mtsPageSize, page*mtsPageSize)
	rows, err := d.db.QueryContext(ctx,
		"SELECT "+mtsSelectCols+" FROM mts_items WHERE "+where+" ORDER BY id DESC LIMIT ? OFFSET ?", qArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*mtsItem
	for rows.Next() {
		it, err := scanMTSItem(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, it)
	}
	return out, total, rows.Err()
}

func (d *mysqlEconomyStore) MTSNotYetSold(ctx context.Context, charID int32) ([]*mtsItem, error) {
	rows, err := d.db.QueryContext(ctx,
		"SELECT "+mtsSelectCols+" FROM mts_items WHERE seller = ? AND transfer = 0 AND tab IN (1, 2) ORDER BY id DESC", charID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*mtsItem
	for rows.Next() {
		it, err := scanMTSItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (d *mysqlEconomyStore) MTSTransferInv(ctx context.Context, charID int32) ([]*mtsItem, error) {
	rows, err := d.db.QueryContext(ctx,
		"SELECT "+mtsSelectCols+" FROM mts_items WHERE seller = ? AND transfer = 1 ORDER BY id DESC", charID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*mtsItem
	for rows.Next() {
		it, err := scanMTSItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (d *mysqlEconomyStore) MTSCartAdd(ctx context.Context, charID, mtsID int32) (bool, error) {
	var count int
	if err := d.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM mts_cart WHERE cid = ? AND itemid = ?", charID, mtsID).Scan(&count); err != nil {
		return false, err
	}
	if count > 0 {
		return false, nil
	}
	_, err := d.db.ExecContext(ctx, "INSERT INTO mts_cart (cid, itemid) VALUES (?, ?)", charID, mtsID)
	return err == nil, err
}

func (d *mysqlEconomyStore) MTSCartRemove(ctx context.Context, charID, mtsID int32) error {
	_, err := d.db.ExecContext(ctx, "DELETE FROM mts_cart WHERE cid = ? AND itemid = ?", charID, mtsID)
	return err
}

func (d *mysqlEconomyStore) MTSCartClearItem(ctx context.Context, mtsID int32) error {
	_, err := d.db.ExecContext(ctx, "DELETE FROM mts_cart WHERE itemid = ?", mtsID)
	return err
}

func (d *mysqlEconomyStore) MTSWantedOffers(ctx context.Context, wantedID int32) ([]*mtsItem, error) {
	rows, err := d.db.QueryContext(ctx,
		"SELECT "+mtsSelectCols+" FROM mts_items WHERE transfer = 2 AND wanted = ? ORDER BY id ASC", wantedID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*mtsItem
	for rows.Next() {
		it, err := scanMTSItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (d *mysqlEconomyStore) MTSReturnOtherOffers(ctx context.Context, wantedID, exceptID int32) error {
	_, err := d.db.ExecContext(ctx,
		"UPDATE mts_items SET transfer = 1, wanted = 0 WHERE transfer = 2 AND wanted = ? AND id <> ?", wantedID, exceptID)
	return err
}

func (d *mysqlEconomyStore) MTSInsertHistory(ctx context.Context, row mtsHistoryRow) error {
	_, err := d.db.ExecContext(ctx,
		"INSERT INTO mts_history (cid, itemid, quantity, price, fee, status, time) VALUES (?, ?, ?, ?, ?, ?, ?)",
		row.CharID, row.ItemID, row.Quantity, row.Price, row.Fee, row.Status, row.Time)
	return err
}

func (d *mysqlEconomyStore) MTSListHistory(ctx context.Context, charID int32) ([]mtsHistoryRow, error) {
	rows, err := d.db.QueryContext(ctx,
		"SELECT id, cid, itemid, quantity, price, fee, status, time FROM mts_history WHERE cid = ? ORDER BY id DESC", charID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []mtsHistoryRow
	for rows.Next() {
		var h mtsHistoryRow
		if err := rows.Scan(&h.ID, &h.CharID, &h.ItemID, &h.Quantity, &h.Price, &h.Fee, &h.Status, &h.Time); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
