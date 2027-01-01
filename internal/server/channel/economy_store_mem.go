package channel

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// --- In-memory Economy Store (used with fakeStore in unit tests) ---

type memCoupon struct {
	id         int32
	code       string
	retriever  sql.NullString
	expiration int64
	items      []couponReward
}

type memCharRec struct {
	charID    int32
	accountID int32
	name      string
	job       character.Job
}

type memEconomyStore struct {
	mu            sync.Mutex
	accounts      map[int32]*accountEconomyInfo
	charsByID     map[int32]memCharRec
	charsByName   map[string]memCharRec
	lockers       map[string][]*character.Item // "store:accID"
	gifts         map[int32][]cashGift
	notes         []Note
	wishlists     map[int32][]int32
	specials      []specialCashItem
	coupons       map[string]*memCoupon
	merchantItems map[int32][]merchantItemRow
	merchantMesos map[int32]int32
	hasMerchant   map[int32]bool
	fredStorage   map[int32]bool

	nextMTSID  int32
	mtsItems   map[int32]*mtsItem
	mtsCart    map[int32][]int32
	mtsHistory []mtsHistoryRow
	mtsNotices map[int32][2]int32 // charID -> [listings, nx]
}

func newMemEconomyStore() *memEconomyStore {
	return &memEconomyStore{
		accounts:      make(map[int32]*accountEconomyInfo),
		charsByID:     make(map[int32]memCharRec),
		charsByName:   make(map[string]memCharRec),
		lockers:       make(map[string][]*character.Item),
		gifts:         make(map[int32][]cashGift),
		wishlists:     make(map[int32][]int32),
		coupons:       make(map[string]*memCoupon),
		merchantItems: make(map[int32][]merchantItemRow),
		merchantMesos: make(map[int32]int32),
		hasMerchant:   make(map[int32]bool),
		fredStorage:   make(map[int32]bool),
		nextMTSID:     1,
		mtsItems:      make(map[int32]*mtsItem),
		mtsCart:       make(map[int32][]int32),
		mtsNotices:    make(map[int32][2]int32),
	}
}

func (m *memEconomyStore) ensureAccountLocked(accountID int32) *accountEconomyInfo {
	a, ok := m.accounts[accountID]
	if !ok {
		a = &accountEconomyInfo{
			Name:      fmt.Sprintf("acct%d", accountID),
			Birthday:  "2005-05-11",
			CharSlots: 3,
		}
		m.accounts[accountID] = a
	}
	return a
}

func (m *memEconomyStore) AccountEconomy(_ context.Context, accountID int32) (accountEconomyInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return *m.ensureAccountLocked(accountID), nil
}

func (m *memEconomyStore) ModifyCash(_ context.Context, accountID int32, cashType int, delta int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.ensureAccountLocked(accountID)
	switch cashType {
	case cashNXCredit:
		a.NXCredit = max(0, a.NXCredit+delta)
	case cashMaplePoint:
		a.MaplePoint = max(0, a.MaplePoint+delta)
	case cashNXPrepaid:
		a.NXPrepaid = max(0, a.NXPrepaid+delta)
	}
	return nil
}

func (m *memEconomyStore) SpendCash(_ context.Context, accountID int32, cashType int, cost int32) (bool, error) {
	if cost < 0 {
		return false, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.ensureAccountLocked(accountID)
	var bal *int32
	switch cashType {
	case cashNXCredit:
		bal = &a.NXCredit
	case cashMaplePoint:
		bal = &a.MaplePoint
	case cashNXPrepaid:
		bal = &a.NXPrepaid
	default:
		return false, nil
	}
	if *bal < cost {
		return false, nil
	}
	*bal -= cost
	return true, nil
}

func (m *memEconomyStore) AccountIDByCharID(_ context.Context, charID int32) (int32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rec, ok := m.charsByID[charID]; ok {
		return rec.accountID, nil
	}
	return 0, sql.ErrNoRows
}

func (m *memEconomyStore) CharInfoByName(_ context.Context, name string) (int32, int32, character.Job, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.charsByName[strings.ToLower(name)]
	if !ok {
		return 0, 0, 0, false, nil
	}
	return rec.charID, rec.accountID, rec.job, true, nil
}

func lockerKey(store character.ItemStore, accountID int32) string {
	return fmt.Sprintf("%d:%d", store, accountID)
}

func (m *memEconomyStore) LoadCashLocker(_ context.Context, store character.ItemStore, accountID int32) ([]*character.Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	src := m.lockers[lockerKey(store, accountID)]
	out := make([]*character.Item, len(src))
	for i, it := range src {
		out[i] = cloneItem(it)
	}
	return out, nil
}

func (m *memEconomyStore) SaveCashLocker(_ context.Context, store character.ItemStore, accountID int32, items []*character.Item) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]*character.Item, len(items))
	for i, it := range items {
		cp[i] = cloneItem(it)
	}
	m.lockers[lockerKey(store, accountID)] = cp
	return nil
}

func (m *memEconomyStore) LoadAndConsumeGifts(_ context.Context, charID int32) ([]cashGift, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g := slices.Clone(m.gifts[charID])
	delete(m.gifts, charID)
	return g, nil
}

func (m *memEconomyStore) InsertGift(_ context.Context, toCharID int32, fromName, message string, sn, ringID int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gifts[toCharID] = append(m.gifts[toCharID], cashGift{
		ID:       int32(len(m.gifts[toCharID]) + 1),
		ToCharID: toCharID,
		FromName: fromName,
		Message:  message,
		SN:       sn,
		RingID:   ringID,
	})
	return nil
}

func (m *memEconomyStore) InsertNote(_ context.Context, toName, fromName, message string, timestamp int64, fame int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notes = append(m.notes, Note{
		ID:      int32(len(m.notes) + 1),
		From:    fromName,
		Message: message,
		SentAt:  timestamp,
		Fame:    fame,
	})
	return nil
}

func (m *memEconomyStore) LoadWishlist(_ context.Context, charID int32) ([]int32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.wishlists[charID]), nil
}

func (m *memEconomyStore) SaveWishlist(_ context.Context, charID int32, sns []int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.wishlists[charID] = slices.Clone(sns)
	return nil
}

func (m *memEconomyStore) LoadSpecialCashItems(_ context.Context) ([]specialCashItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.specials), nil
}

func (m *memEconomyStore) LookupCoupon(_ context.Context, code string) (int32, sql.NullString, int64, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.coupons[strings.ToUpper(code)]
	if !ok {
		return 0, sql.NullString{}, 0, false, nil
	}
	return c.id, c.retriever, c.expiration, true, nil
}

func (m *memEconomyStore) ClaimCoupon(_ context.Context, codeID int32, retriever string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.coupons {
		if c.id == codeID {
			if c.retriever.Valid {
				return false, nil
			}
			c.retriever = sql.NullString{String: retriever, Valid: true}
			return true, nil
		}
	}
	return false, nil
}

func (m *memEconomyStore) LoadCouponItems(_ context.Context, codeID int32) ([]couponReward, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.coupons {
		if c.id == codeID {
			return slices.Clone(c.items), nil
		}
	}
	return nil, nil
}

func (m *memEconomyStore) LoadMerchantItems(_ context.Context, charID int32) ([]merchantItemRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	src := m.merchantItems[charID]
	out := make([]merchantItemRow, len(src))
	for i, r := range src {
		out[i] = merchantItemRow{Item: cloneItem(r.Item), Bundles: r.Bundles}
	}
	return out, nil
}

func (m *memEconomyStore) SaveMerchantItems(_ context.Context, charID int32, items []merchantItemRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]merchantItemRow, len(items))
	for i, r := range items {
		cp[i] = merchantItemRow{Item: cloneItem(r.Item), Bundles: r.Bundles}
	}
	m.merchantItems[charID] = cp
	if len(items) > 0 {
		m.fredStorage[charID] = true
	}
	return nil
}

func (m *memEconomyStore) LoadMerchantMesos(_ context.Context, charID int32) (int32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.merchantMesos[charID], nil
}

func (m *memEconomyStore) SetMerchantMesos(_ context.Context, charID int32, mesos int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.merchantMesos[charID] = mesos
	return nil
}

func (m *memEconomyStore) SetHasMerchant(_ context.Context, charID int32, has bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hasMerchant[charID] = has
	return nil
}

func (m *memEconomyStore) ClearMerchantStorage(_ context.Context, charID int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.merchantItems, charID)
	m.merchantMesos[charID] = 0
	m.hasMerchant[charID] = false
	delete(m.fredStorage, charID)
	return nil
}

func cloneMTSItem(it *mtsItem) *mtsItem {
	cp := *it
	if it.Item != nil {
		cp.Item = cloneItem(it.Item)
	}
	return &cp
}

func (m *memEconomyStore) MTSAddNotice(_ context.Context, charID, nx int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := m.mtsNotices[charID]
	m.mtsNotices[charID] = [2]int32{n[0] + 1, n[1] + nx}
	return nil
}

func (m *memEconomyStore) MTSPopNotice(_ context.Context, charID int32) (int32, int32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := m.mtsNotices[charID]
	delete(m.mtsNotices, charID)
	return n[0], n[1], nil
}

func (m *memEconomyStore) MTSInsert(_ context.Context, it *mtsItem) (int32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := cloneMTSItem(it)
	cp.ID = m.nextMTSID
	m.nextMTSID++
	m.mtsItems[cp.ID] = cp
	return cp.ID, nil
}

func (m *memEconomyStore) MTSGet(_ context.Context, id int32) (*mtsItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.mtsItems[id]
	if !ok {
		return nil, nil
	}
	return cloneMTSItem(it), nil
}

func (m *memEconomyStore) MTSUpdate(_ context.Context, it *mtsItem) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.mtsItems[it.ID]; !ok {
		return sql.ErrNoRows
	}
	m.mtsItems[it.ID] = cloneMTSItem(it)
	return nil
}

func (m *memEconomyStore) MTSDelete(_ context.Context, id int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.mtsItems, id)
	return nil
}

func (m *memEconomyStore) MTSFind(_ context.Context, q mtsQuery) ([]*mtsItem, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var found []*mtsItem
	for _, it := range m.mtsItems {
		switch {
		case it.Transfer != q.Transfer,
			len(q.Tabs) > 0 && !slices.Contains(q.Tabs, it.Tab),
			q.Seller != 0 && it.Seller != q.Seller,
			q.SellerOrBidder != 0 && it.Seller != q.SellerOrBidder && it.Bidder != q.SellerOrBidder,
			q.Wanted != 0 && it.Wanted != q.Wanted,
			q.Type != 0 && it.Type != q.Type,
			!strings.Contains(strings.ToLower(it.SellerName), strings.ToLower(q.SellerLike)),
			q.ByItem && !slices.Contains(q.ItemIDs, it.Item.ItemID),
			q.CartOf != 0 && !slices.Contains(m.mtsCart[q.CartOf], it.ID),
			q.EndedBy != 0 && (it.Ends <= 0 || it.Ends > q.EndedBy):
		default:
			found = append(found, cloneMTSItem(it))
		}
	}
	sort.Slice(found, func(i, j int) bool { return (found[i].ID > found[j].ID) != (q.Wanted != 0) })
	total := len(found)
	if q.Page >= 0 {
		start := min(q.Page*mtsPageSize, total)
		found = found[start:min(start+mtsPageSize, total)]
	}
	return found, total, nil
}

func (m *memEconomyStore) MTSCartAdd(_ context.Context, charID, mtsID int32) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if slices.Contains(m.mtsCart[charID], mtsID) {
		return false, nil
	}
	m.mtsCart[charID] = append(m.mtsCart[charID], mtsID)
	return true, nil
}

func (m *memEconomyStore) MTSCartRemove(_ context.Context, charID, mtsID int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mtsCart[charID] = slices.DeleteFunc(m.mtsCart[charID], func(x int32) bool { return x == mtsID })
	return nil
}

func (m *memEconomyStore) MTSCartClearItem(_ context.Context, mtsID int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for cid, ids := range m.mtsCart {
		m.mtsCart[cid] = slices.DeleteFunc(ids, func(x int32) bool { return x == mtsID })
	}
	return nil
}

func (m *memEconomyStore) MTSInsertHistory(_ context.Context, row mtsHistoryRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	row.ID = int32(len(m.mtsHistory) + 1)
	m.mtsHistory = append(m.mtsHistory, row)
	return nil
}

func (m *memEconomyStore) MTSListHistory(_ context.Context, charID int32) ([]mtsHistoryRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []mtsHistoryRow
	for _, h := range m.mtsHistory {
		if h.CharID == charID {
			out = append(out, h)
		}
	}
	return out, nil
}
