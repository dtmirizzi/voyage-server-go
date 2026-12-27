package channel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/chat"
	"github.com/dtmirizzi/voyage-go/data"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
	"github.com/dtmirizzi/voyage-go/net/packet"
)

// =============================================================================
// Economy Hub & Store Attachment
// =============================================================================

// economyHubs attaches per-Server economy state without modifying Server or Player.
var economyHubs sync.Map // map[*Server]*economyHub

type economyHub struct {
	mu        sync.Mutex
	mtsMu     sync.Mutex // serializes MTS mutations, matching Java's synchronized (MTSHandler.class)
	nextObjID atomic.Int32

	trades             map[int32]*tradeSession  // charID -> active trade
	pendingTradeInvite map[int32]*tradeInvite   // invited charID -> invite
	playerShops        map[int32]*playerShop    // objectID -> shop
	playerShopByChar   map[int32]*playerShop    // charID (owner or visitor) -> shop
	hiredMerchants     map[int32]*hiredMerchant // objectID -> merchant
	merchantByOwner    map[int32]*hiredMerchant // owner charID -> merchant
	merchantByChar     map[int32]*hiredMerchant // charID (owner or visitor) -> merchant
	miniGames          map[int32]*miniGame      // objectID -> minigame
	miniGameByChar     map[int32]*miniGame      // charID -> minigame

	cashShop      map[int32]*cashShopState // charID -> active CS state
	failedCoupons map[int32]int            // charID -> consecutive wrong coupon tries
	inMTS         map[int32]bool           // charID -> currently inside MTS

	catalogOnce sync.Once
	catalog     *cashCatalog

	store economyStore
}

func economyOf(srv *Server) *economyHub {
	if v, ok := economyHubs.Load(srv); ok {
		return v.(*economyHub)
	}
	var st economyStore
	if db, ok := srv.store.(*DB); ok && db != nil && db.sql != nil {
		st = &mysqlEconomyStore{db: db.sql}
	} else {
		st = newMemEconomyStore()
	}
	h := &economyHub{
		trades:             make(map[int32]*tradeSession),
		pendingTradeInvite: make(map[int32]*tradeInvite),
		playerShops:        make(map[int32]*playerShop),
		playerShopByChar:   make(map[int32]*playerShop),
		hiredMerchants:     make(map[int32]*hiredMerchant),
		merchantByOwner:    make(map[int32]*hiredMerchant),
		merchantByChar:     make(map[int32]*hiredMerchant),
		miniGames:          make(map[int32]*miniGame),
		miniGameByChar:     make(map[int32]*miniGame),
		cashShop:           make(map[int32]*cashShopState),
		failedCoupons:      make(map[int32]int),
		inMTS:              make(map[int32]bool),
		store:              st,
	}
	h.nextObjID.Store(500000)
	actual, _ := economyHubs.LoadOrStore(srv, h)
	return actual.(*economyHub)
}

// =============================================================================
// Constants & Shared Helpers
// =============================================================================

// Cash wallet types. Port of server/CashShop.java.
const (
	cashNXCredit   = 1
	cashMaplePoint = 2
	cashNXPrepaid  = 4
)

// PlayerInteraction action bytes. Port of net/server/channel/handlers/PlayerInteractionHandler.java Action.
const (
	piCreate              byte = 0x00
	piInvite              byte = 0x02
	piDecline             byte = 0x03
	piVisit               byte = 0x04
	piRoom                byte = 0x05
	piChat                byte = 0x06
	piChatThing           byte = 0x08
	piExit                byte = 0x0A
	piOpenStore           byte = 0x0B
	piOpenCash            byte = 0x0E
	piSetItems            byte = 0x0F
	piSetMeso             byte = 0x10
	piConfirm             byte = 0x11
	piAddItem             byte = 0x16
	piBuy                 byte = 0x17
	piUpdateMerchant      byte = 0x19
	piUpdatePlayerShop    byte = 0x1A
	piRemoveItem          byte = 0x1B
	piBanPlayer           byte = 0x1C
	piPutItem             byte = 0x21
	piMerchantBuy         byte = 0x22
	piTakeItemBack        byte = 0x26
	piMaintenanceOff      byte = 0x27
	piMerchantOrganize    byte = 0x28
	piCloseMerchant       byte = 0x29
	piRealCloseMerchant   byte = 0x2A
	piMerchantMeso        byte = 0x2B
	piMerchantMesoTaken   byte = 0x2C
	piViewVisitors        byte = 0x2E
	piViewBlacklist       byte = 0x2F
	piAddToBlacklist      byte = 0x30
	piRemoveFromBlacklist byte = 0x31
	piRequestTie          byte = 0x32
	piAnswerTie           byte = 0x33
	piGiveUp              byte = 0x34
	piRequestRetreat      byte = 0x36
	piAnswerRetreat       byte = 0x37
	piExitAfterGame       byte = 0x38
	piCancelExitAfterGame byte = 0x39
	piReady               byte = 0x3A
	piUnReady             byte = 0x3B
	piExpel               byte = 0x3C
	piStart               byte = 0x3D
	piGetResult           byte = 0x3E
	piSkip                byte = 0x3F
	piMoveOmok            byte = 0x40
	piSelectCard          byte = 0x44
)

// Cash Shop operation codes. Port of net/server/channel/handlers/CashOperationHandler.java.
const (
	csOpBuy           byte = 0x03
	csOpGift          byte = 0x04
	csOpWishlist      byte = 0x05
	csOpExpandSlots   byte = 0x06
	csOpTakeFromCS    byte = 0x0D
	csOpPutIntoCS     byte = 0x0E
	csOpBuyPackage    byte = 0x1E
	csOpBuyQuestItem  byte = 0x20
	csOpBuyFriendRing byte = 0x23
)

// Cash Shop error message codes. Port of tools/PacketCreator.java showCashShopMessage.
const (
	csErrNoCash           byte = 0xA5
	csErrSelfGift         byte = 0xA8
	csErrBadRecipient     byte = 0xA9
	csErrWrongCoupon      byte = 0xB0
	csErrThreeWrongCoupon byte = 0xB1
	csErrExpiredCoupon    byte = 0xB2
	csErrUsedCoupon       byte = 0xB3
	csErrInvFull          byte = 0xBB
	csErrBadBirthday      byte = 0xC4
)

// MTS constants. Port of server/MTSItemInfo.java and net/server/channel/handlers/MTSHandler.java.
const (
	mtsFeePercent       = 7
	mtsFeeFlat          = 500
	mtsListingFee       = 5000
	mtsMinPrice         = 110
	mtsMaxPrice         = 9999999
	mtsMaxListings      = 10
	mtsPageSize         = 16
	mtsSaleDurationMs   = 7 * 24 * 60 * 60 * 1000
	mtsWantedDurationMs = 7 * 24 * 60 * 60 * 1000
)

// MTS tabs. Port of net/server/channel/handlers/MTSHandler.java.
const (
	mtsTabForSale = 1
	mtsTabAuction = 2
	mtsTabWanted  = 3
	mtsTabMyPage  = 4
)

// MTS history status codes. Port of net/server/channel/handlers/MTSHandler.java.
const (
	mtsHistSold      = 0
	mtsHistBought    = 1
	mtsHistExpired   = 2
	mtsHistCancelled = 3
)

// Fredrick NPC ID. Port of constants/id/NpcId.java FREDRICK.

// tradeFee computes MapleStory's progressive trade / shop meso tax.
// Port of server/Trade.java getFee.
func tradeFee(meso int32) int32 {
	if meso >= 100000000 {
		return int32(int64(meso) * 6 / 100)
	}
	if meso >= 25000000 {
		return int32(int64(meso) * 5 / 100)
	}
	if meso >= 10000000 {
		return int32(int64(meso) * 4 / 100)
	}
	if meso >= 5000000 {
		return int32(int64(meso) * 3 / 100)
	}
	if meso >= 1000000 {
		return int32(int64(meso) * 18 / 1000)
	}
	if meso >= 100000 {
		return int32(int64(meso) * 8 / 1000)
	}
	return 0
}

// mtsFee computes the buyer's MTS tax on top of price.
// Port of server/MTSItemInfo.java getTaxes.
func mtsFee(price int32) int32 {
	return mtsFeeFlat + int32(int64(price)*mtsFeePercent/100)
}

// mtsSellerReceives computes what a seller receives when a fixed/auction price includes fee,
// matching MTSItemInfo.java: price - (price - 500)*7/100 - 500 when price > 500.
func mtsAfterFee(total int32) int32 {
	if total <= mtsFeeFlat {
		return 0
	}
	return total - int32(int64(total-mtsFeeFlat)*mtsFeePercent/100) - mtsFeeFlat
}

// isPlayerShopPermit reports whether itemID is a personal shop permit.
func isPlayerShopPermit(itemID int32) bool {
	return itemID >= 5140000 && itemID <= 5140006
}

func isHiredMerchantPermit(itemID int32) bool {
	return itemID >= 5030000 && itemID <= 5030011
}

// cashStoreForJob selects the Cash Shop locker partition for a job.
// Port of server/CashShop.java getCashItemFactory / ItemFactory.
func cashStoreForJob(job character.Job) character.ItemStore {
	if job.IsCygnus() {
		return character.StoreCashCygnus
	}
	if job.IsAran() {
		return character.StoreCashAran
	}
	return character.StoreCashExplorer
}

// parseBirthdayYYYYMMDD converts "YYYY-MM-DD" (MySQL DATE) to YYYYMMDD int32.
func parseBirthdayYYYYMMDD(bday string) int32 {
	clean := strings.ReplaceAll(strings.TrimSpace(bday), "-", "")
	if len(clean) >= 8 {
		clean = clean[:8]
	}
	n, err := strconv.Atoi(clean)
	if err != nil {
		return 0
	}
	return int32(n)
}

// charLookBytes serializes p's look on p's own goroutine so room packets never race on Player.
func charLookBytes(p *Player) []byte {
	w := packet.NewWriter()
	addCharLook(w, p, p.Char.Inventory(character.InventoryEquipped).Items())
	return w.Bytes()
}

// cloneItem returns a deep copy of an item with independent Equip stats.
func cloneItem(it *character.Item) *character.Item {
	cp := *it
	if it.Equip != nil {
		e := *it.Equip
		cp.Equip = &e
	}
	return &cp
}

// playerGainMeso adjusts p.Char.Meso safely on p's goroutine and sends statChanged.
func (s *session) playerGainMeso(delta int32, showInChat bool) int32 {
	c := s.player.Char
	next := min(max(int64(c.Meso)+int64(delta), 0), math.MaxInt32)
	actual := int32(next - int64(c.Meso))
	if actual == 0 {
		return 0
	}
	c.Meso = int32(next)
	s.player.unsaved = true
	s.send(statChanged(s.player, false, statValue{character.StatMeso, c.Meso}))
	if showInChat {
		s.send(showGain(5, actual))
	}
	return actual
}

// givePlayerItem adds an item to p's inventory on p's goroutine and notifies the client.
func (s *session) givePlayerItem(it *character.Item) bool {
	invType := it.InventoryType()
	inv := s.player.Char.Inventory(invType)
	if inv == nil {
		return false
	}
	if it.Equip == nil && !character.IsRechargeable(it.ItemID) && !s.srv.isCash(it.ItemID) && it.Owner == "" {
		// Stack onto existing non-full stacks (slotMax default 100 for standard stackables).
		const defaultSlotMax = int16(100)
		left := it.Quantity
		for _, have := range inv.ListByID(it.ItemID) {
			if have.Owner != "" || have.Quantity >= defaultSlotMax {
				continue
			}
			add := min(left, defaultSlotMax-have.Quantity)
			if add > 0 {
				_ = have.SetQuantity(have.Quantity + add)
				s.player.unsaved = true
				s.send(s.srv.inventoryChange(s.player, true, &character.ModifyInventory{Mode: inventoryQuantity, Item: have}))
				left -= add
				if left <= 0 {
					return true
				}
			}
		}
		if left <= 0 {
			return true
		}
		cp := cloneItem(it)
		_ = cp.SetQuantity(left)
		it = cp
	} else {
		it = cloneItem(it)
	}
	slot := inv.NextFreeSlot()
	if slot == -1 {
		return false
	}
	it.Position = slot
	if inv.AddItem(it) == -1 {
		return false
	}
	s.player.unsaved = true
	s.send(s.srv.inventoryChange(s.player, true, &character.ModifyInventory{Mode: inventoryAdd, Item: it}))
	return true
}

// removePlayerItemSlot removes quantity from (invType, slot) on p's goroutine and returns the removed copy.
func (s *session) removePlayerItemSlot(invType character.InventoryType, slot, quantity int16) (*character.Item, bool) {
	inv := s.player.Char.Inventory(invType)
	if inv == nil || quantity <= 0 {
		return nil, false
	}
	it := inv.Item(slot)
	if it == nil || it.Quantity < quantity {
		return nil, false
	}
	removed := cloneItem(it)
	_ = removed.SetQuantity(quantity)
	if it.Quantity == quantity || it.Equip != nil || character.IsRechargeable(it.ItemID) {
		inv.RemoveSlot(slot)
		s.player.unsaved = true
		s.send(s.srv.inventoryChange(s.player, true, &character.ModifyInventory{Mode: inventoryRemove, Item: it}))
	} else {
		_ = it.SetQuantity(it.Quantity - quantity)
		s.player.unsaved = true
		s.send(s.srv.inventoryChange(s.player, true, &character.ModifyInventory{Mode: inventoryQuantity, Item: it}))
	}
	return removed, true
}

// canPlayerHoldItems checks whether all items fit into p's inventories.
func (s *session) canPlayerHoldItems(items []*character.Item) bool {
	need := make(map[character.InventoryType]int)
	for _, it := range items {
		if it == nil {
			continue
		}
		need[it.InventoryType()]++
	}
	for t, n := range need {
		inv := s.player.Char.Inventory(t)
		if inv == nil || int(inv.NumFreeSlot()) < n {
			return false
		}
	}
	return true
}

func distSq(a, b packet.Point) int64 {
	dx := int64(a.X) - int64(b.X)
	dy := int64(a.Y) - int64(b.Y)
	return dx*dx + dy*dy
}

// =============================================================================
// Economy Store Interface + In-Memory & MySQL Implementations
// =============================================================================

type accountEconomyInfo struct {
	Name       string
	Birthday   string
	NXCredit   int32
	MaplePoint int32
	NXPrepaid  int32
	CharSlots  int16
}

type cashGift struct {
	ID       int32
	ToCharID int32
	FromName string
	Message  string
	SN       int32
	RingID   int32
	Item     *character.Item
}

type specialCashItem struct {
	ID       int32
	SN       int32
	Modifier int32
	Info     byte
}

type couponReward struct {
	Type     int32
	ItemID   int32
	Quantity int32
}

type merchantItemRow struct {
	Item    *character.Item
	Bundles int16
}

// mtsItem mirrors a row of mts_items (including 025-mts-auctions-wanted.sql columns).
type mtsItem struct {
	ID         int32
	Tab        int32 // 1=for sale, 2=auction, 3=wanted
	Type       int32 // 1=equip, 2=use, 3=setup, 4=etc
	Seller     int32
	SellerName string
	Price      int32
	BidIncre   int32
	BuyNow     int32
	Transfer   int32 // 0=active, 1=transfer inv, 2=offer on wanted
	Ends       int64 // Unix ms
	Bid        int32
	Bidder     int32
	Bids       int32
	Held       int32
	Comment    string
	Wanted     int32 // wanted listing ID if transfer==2
	Status     int16 // MY PAGE status display code
	Item       *character.Item
}

type mtsHistoryRow struct {
	ID       int32
	CharID   int32
	ItemID   int32
	Quantity int32
	Price    int32
	Fee      int32
	Status   int32
	Time     int64
}

type economyStore interface {
	// Accounts & Characters
	AccountEconomy(ctx context.Context, accountID int32) (accountEconomyInfo, error)
	ModifyCash(ctx context.Context, accountID int32, cashType int, delta int32) error
	SpendCash(ctx context.Context, accountID int32, cashType int, cost int32) (bool, error)
	AccountIDByCharID(ctx context.Context, charID int32) (int32, error)
	CharInfoByName(ctx context.Context, name string) (charID, accountID int32, job character.Job, found bool, err error)

	// Cash Shop
	LoadCashLocker(ctx context.Context, store character.ItemStore, accountID int32) ([]*character.Item, error)
	SaveCashLocker(ctx context.Context, store character.ItemStore, accountID int32, items []*character.Item) error
	LoadAndConsumeGifts(ctx context.Context, charID int32) ([]cashGift, error)
	InsertGift(ctx context.Context, toCharID int32, fromName, message string, sn, ringID int32) error
	InsertNote(ctx context.Context, toName, fromName, message string, timestamp int64, fame int32) error
	LoadWishlist(ctx context.Context, charID int32) ([]int32, error)
	SaveWishlist(ctx context.Context, charID int32, sns []int32) error
	LoadSpecialCashItems(ctx context.Context) ([]specialCashItem, error)

	// Coupons
	LookupCoupon(ctx context.Context, code string) (id int32, retriever sql.NullString, expiration int64, found bool, err error)
	ClaimCoupon(ctx context.Context, codeID int32, retriever string) (bool, error)
	LoadCouponItems(ctx context.Context, codeID int32) ([]couponReward, error)

	// Hired Merchant / Fredrick
	LoadMerchantItems(ctx context.Context, charID int32) ([]merchantItemRow, error)
	SaveMerchantItems(ctx context.Context, charID int32, items []merchantItemRow) error
	LoadMerchantMesos(ctx context.Context, charID int32) (int32, error)
	SetMerchantMesos(ctx context.Context, charID int32, mesos int32) error
	SetHasMerchant(ctx context.Context, charID int32, has bool) error
	ClearMerchantStorage(ctx context.Context, charID int32) error

	// MTS
	MTSSettle(ctx context.Context, nowMs int64) error
	MTSPopNotice(ctx context.Context, charID int32) (listings, nx int32, ok bool, err error)
	MTSCountActive(ctx context.Context, charID int32) (int, error)
	MTSInsert(ctx context.Context, it *mtsItem) (int32, error)
	MTSGet(ctx context.Context, id int32) (*mtsItem, error)
	MTSUpdate(ctx context.Context, it *mtsItem) error
	MTSDelete(ctx context.Context, id int32) error
	MTSList(ctx context.Context, tab, itemType, page int, search string, charID int32, subMode int) (items []*mtsItem, total int, err error)
	MTSNotYetSold(ctx context.Context, charID int32) ([]*mtsItem, error)
	MTSTransferInv(ctx context.Context, charID int32) ([]*mtsItem, error)
	MTSCartAdd(ctx context.Context, charID, mtsID int32) (bool, error)
	MTSCartRemove(ctx context.Context, charID, mtsID int32) error
	MTSCartClearItem(ctx context.Context, mtsID int32) error
	MTSWantedOffers(ctx context.Context, wantedID int32) ([]*mtsItem, error)
	MTSReturnOtherOffers(ctx context.Context, wantedID, exceptID int32) error
	MTSInsertHistory(ctx context.Context, row mtsHistoryRow) error
	MTSListHistory(ctx context.Context, charID int32) ([]mtsHistoryRow, error)
}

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

func (m *memEconomyStore) MTSSettle(_ context.Context, nowMs int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, it := range m.mtsItems {
		if it.Transfer != 0 || it.Ends <= 0 || it.Ends > nowMs {
			continue
		}
		switch it.Tab {
		case mtsTabForSale:
			it.Transfer = 1
			m.mtsHistory = append(m.mtsHistory, mtsHistoryRow{
				CharID: it.Seller, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
				Price: it.Price, Status: mtsHistExpired, Time: nowMs,
			})
		case mtsTabAuction:
			if it.Bidder > 0 && it.Bid > 0 {
				// Award to highest bidder; credit seller with bid - fee.
				sellerAcc := m.charsByID[it.Seller].accountID
				if sellerAcc > 0 {
					m.ensureAccountLocked(sellerAcc).NXPrepaid += mtsAfterFee(it.Bid)
				}
				m.mtsHistory = append(m.mtsHistory,
					mtsHistoryRow{CharID: it.Seller, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity), Price: it.Bid, Fee: it.Bid - mtsAfterFee(it.Bid), Status: mtsHistSold, Time: nowMs},
					mtsHistoryRow{CharID: it.Bidder, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity), Price: it.Bid, Status: mtsHistBought, Time: nowMs},
				)
				it.Seller = it.Bidder
				it.Transfer = 1
				it.Held = 0
			} else {
				it.Transfer = 1
				m.mtsHistory = append(m.mtsHistory, mtsHistoryRow{
					CharID: it.Seller, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
					Price: it.Price, Status: mtsHistExpired, Time: nowMs,
				})
			}
		case mtsTabWanted:
			// Refund held NX to requester, record notice & history, return all offers.
			if it.Held > 0 {
				if acc := m.charsByID[it.Seller].accountID; acc > 0 {
					m.ensureAccountLocked(acc).NXPrepaid += it.Held
				}
				n := m.mtsNotices[it.Seller]
				n[0]++
				n[1] += it.Held
				m.mtsNotices[it.Seller] = n
			}
			m.mtsHistory = append(m.mtsHistory, mtsHistoryRow{
				CharID: it.Seller, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
				Price: it.Price, Status: mtsHistExpired, Time: nowMs,
			})
			for _, off := range m.mtsItems {
				if off.Transfer == 2 && off.Wanted == id {
					off.Transfer = 1
					off.Wanted = 0
				}
			}
			delete(m.mtsItems, id)
		}
		// Clean from carts
		for cid, ids := range m.mtsCart {
			m.mtsCart[cid] = slices.DeleteFunc(ids, func(x int32) bool { return x == id })
		}
	}
	return nil
}

func (m *memEconomyStore) MTSPopNotice(_ context.Context, charID int32) (int32, int32, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.mtsNotices[charID]
	if !ok {
		return 0, 0, false, nil
	}
	delete(m.mtsNotices, charID)
	return n[0], n[1], true, nil
}

func (m *memEconomyStore) MTSCountActive(_ context.Context, charID int32) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, it := range m.mtsItems {
		if it.Seller == charID && it.Transfer == 0 {
			n++
		}
	}
	return n, nil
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

func (m *memEconomyStore) MTSList(_ context.Context, tab, itemType, page int, search string, charID int32, subMode int) ([]*mtsItem, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var matched []*mtsItem
	searchLow := strings.ToLower(strings.TrimSpace(search))
	if tab == mtsTabMyPage {
		switch subMode {
		case 0: // Cart
			for _, id := range m.mtsCart[charID] {
				if it, ok := m.mtsItems[id]; ok && it.Transfer == 0 {
					matched = append(matched, cloneMTSItem(it))
				}
			}
		case 1: // Active bids / wanted
			for _, it := range m.mtsItems {
				if it.Transfer == 0 && (it.Bidder == charID || (it.Tab == mtsTabWanted && it.Seller == charID)) {
					matched = append(matched, cloneMTSItem(it))
				}
			}
		case 2: // Offered to wanted
			for _, it := range m.mtsItems {
				if it.Transfer == 2 && it.Seller == charID {
					matched = append(matched, cloneMTSItem(it))
				}
			}
		default: // All my selling / active listings
			for _, it := range m.mtsItems {
				if it.Transfer == 0 && it.Seller == charID {
					matched = append(matched, cloneMTSItem(it))
				}
			}
		}
	} else {
		for _, it := range m.mtsItems {
			if it.Transfer != 0 || int(it.Tab) != tab {
				continue
			}
			if itemType != 0 && int(it.Type) != itemType {
				continue
			}
			if searchLow != "" && !strings.Contains(strings.ToLower(it.SellerName), searchLow) &&
				!strings.Contains(strings.ToLower(it.Comment), searchLow) &&
				!strings.Contains(strconv.Itoa(int(it.Item.ItemID)), searchLow) {
				continue
			}
			matched = append(matched, cloneMTSItem(it))
		}
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].ID > matched[j].ID })
	total := len(matched)
	start := page * mtsPageSize
	if start >= total {
		return nil, total, nil
	}
	end := min(start+mtsPageSize, total)
	return matched[start:end], total, nil
}

func (m *memEconomyStore) MTSNotYetSold(_ context.Context, charID int32) ([]*mtsItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*mtsItem
	for _, it := range m.mtsItems {
		if it.Seller == charID && it.Transfer == 0 && (it.Tab == mtsTabForSale || it.Tab == mtsTabAuction) {
			out = append(out, cloneMTSItem(it))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}

func (m *memEconomyStore) MTSTransferInv(_ context.Context, charID int32) ([]*mtsItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*mtsItem
	for _, it := range m.mtsItems {
		if it.Seller == charID && it.Transfer == 1 {
			out = append(out, cloneMTSItem(it))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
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

func (m *memEconomyStore) MTSWantedOffers(_ context.Context, wantedID int32) ([]*mtsItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*mtsItem
	for _, it := range m.mtsItems {
		if it.Transfer == 2 && it.Wanted == wantedID {
			out = append(out, cloneMTSItem(it))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memEconomyStore) MTSReturnOtherOffers(_ context.Context, wantedID, exceptID int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, it := range m.mtsItems {
		if it.Transfer == 2 && it.Wanted == wantedID && it.ID != exceptID {
			it.Transfer = 1
			it.Wanted = 0
		}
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

// --- MySQL Economy Store (real MariaDB/MySQL schema parity) ---

type mysqlEconomyStore struct {
	db *sql.DB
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
			"INSERT INTO fredstorage (cid, daynotes) VALUES (?, 0) ON DUPLICATE KEY UPDATE timestamp = CURRENT_TIMESTAMP",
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

// =============================================================================
// Subsystem 1: Player Interaction (Trade, PlayerShop, HiredMerchant, MiniGame)
// =============================================================================

type tradeSide struct {
	charID    int32
	name      string
	member    *member
	look      []byte
	items     []*character.Item
	meso      int32
	confirmed bool
}

type tradeSession struct {
	isCash bool
	mapID  int32
	a      *tradeSide // initiator (seat 0)
	b      *tradeSide // partner (seat 1)
	done   bool
}

type tradeInvite struct {
	trade     *tradeSession
	inviterID int32
}

type shopItem struct {
	item      *character.Item
	bundles   int16
	perBundle int16
	price     int32
}

type soldRecord struct {
	itemID   int32
	quantity int16
	mesos    int32
	buyer    string
}

type shopVisitor struct {
	charID   int32
	name     string
	member   *member
	look     []byte
	joinedAt time.Time
}

type playerShop struct {
	objID       int32
	mapID       int32
	pos         packet.Point
	itemID      int32
	description string
	ownerID     int32
	ownerName   string
	ownerMember *member
	ownerLook   []byte
	open        bool
	items       []*shopItem
	visitors    [3]*shopVisitor
	banned      map[int32]bool
}

type pastVisitor struct {
	name     string
	duration time.Duration
}

type hiredMerchant struct {
	objID         int32
	mapID         int32
	pos           packet.Point
	itemID        int32
	description   string
	ownerID       int32
	ownerName     string
	ownerMember   *member
	open          bool
	inMaintenance bool
	openedAt      time.Time
	merchantMesos int32
	items         []*shopItem
	sold          []soldRecord
	messages      []struct {
		text string
		slot byte
	}
	visitors     [3]*shopVisitor
	pastVisitors []pastVisitor
	blacklist    map[string]bool
}

type miniGame struct {
	objID       int32
	mapID       int32
	isOmok      bool
	pieceType   byte
	description string
	password    string
	ownerID     int32
	ownerName   string
	ownerMember *member
	ownerLook   []byte
	ownerRecord character.MiniGameRecord
	ownerScore  int32

	visitorID     int32
	visitorName   string
	visitorMember *member
	visitorLook   []byte
	visitorRecord character.MiniGameRecord
	visitorScore  int32

	visitorReady bool
	started      bool
	loser        int // 0 = owner moves first, 1 = visitor moves first
	turn         int // 0 = owner, 1 = visitor

	// Omok 15x15 board (0=empty, 1=owner, 2=visitor) + history for retreat
	board [15][15]byte
	moves [][3]int

	// MatchCard deck
	cards       []int32
	firstCard   int
	matchesLeft int
	ownerPairs  int
	visitPairs  int
}

func (g *miniGame) roomType() byte {
	if g.isOmok {
		return 1
	}
	return 2
}

// handlePlayerInteraction dispatches Recv_PLAYER_INTERACTION (0x7B).
// Port of net/server/channel/handlers/PlayerInteractionHandler.java handlePacket.
func (s *session) handlePlayerInteraction(ctx context.Context, r *packet.Reader) error {
	p := s.player
	hub := economyOf(s.srv)
	action := r.ReadUnsignedByte()

	switch action {
	case piCreate:
		return s.piHandleCreate(ctx, hub, r)
	case piOpenCash:
		return s.piHandleOpenCash(ctx, hub, r)
	case piInvite:
		return s.piHandleInvite(hub, r)
	case piDecline:
		return s.piHandleDecline(hub, r)
	case piVisit:
		return s.piHandleVisit(hub, r)
	case piChat:
		return s.piHandleChat(hub, r)
	case piSetItems:
		return s.piHandleSetItems(hub, r)
	case piSetMeso:
		return s.piHandleSetMeso(hub, r)
	case piConfirm:
		return s.piHandleConfirm(hub)
	case piExit:
		return s.piHandleExit(ctx, hub)

	// Personal Shop
	case piOpenStore:
		return s.piHandleOpenStore(hub)
	case piAddItem:
		return s.piHandleShopAddItem(hub, r)
	case piRemoveItem:
		return s.piHandleShopRemoveItem(hub, r)
	case piBuy:
		return s.piHandleShopBuy(hub, r)
	case piBanPlayer:
		return s.piHandleShopBan(hub, r)

	// Hired Merchant
	case piPutItem:
		return s.piHandleMerchantPutItem(ctx, hub, r)
	case piTakeItemBack:
		return s.piHandleMerchantTakeBack(ctx, hub, r)
	case piMerchantBuy:
		return s.piHandleMerchantBuy(ctx, hub, r)
	case piMerchantMeso:
		return s.piHandleMerchantTakeMeso(ctx, hub)
	case piMerchantOrganize:
		return s.piHandleMerchantOrganize(ctx, hub)
	case piMaintenanceOff:
		return s.piHandleMerchantMaintenanceOff(hub)
	case piCloseMerchant:
		return s.piHandleMerchantClose(ctx, hub)
	case piViewVisitors:
		return s.piHandleMerchantViewVisitors(hub)
	case piViewBlacklist:
		return s.piHandleMerchantViewBlacklist(hub)
	case piAddToBlacklist:
		return s.piHandleMerchantAddBlacklist(hub, r)
	case piRemoveFromBlacklist:
		return s.piHandleMerchantRemoveBlacklist(hub, r)

	// MiniGame (Omok & MatchCard)
	case piReady, piUnReady, piStart, piSkip, piMoveOmok, piSelectCard,
		piRequestTie, piAnswerTie, piGiveUp, piRequestRetreat, piAnswerRetreat, piExpel:
		return s.piHandleMiniGame(hub, action, r)
	}
	_ = p
	return nil
}

func (hub *economyHub) isBusyLocked(charID int32) bool {
	if hub.trades[charID] != nil {
		return true
	}
	if hub.playerShopByChar[charID] != nil {
		return true
	}
	if hub.merchantByChar[charID] != nil {
		return true
	}
	if hub.miniGameByChar[charID] != nil {
		return true
	}
	return false
}

func (hub *economyHub) checkShopProximityLocked(mapID int32, pos packet.Point) bool {
	for _, sh := range hub.playerShops {
		if sh.mapID == mapID && distSq(sh.pos, pos) <= 23000 {
			return false
		}
	}
	for _, hm := range hub.hiredMerchants {
		if hm.mapID == mapID && distSq(hm.pos, pos) <= 23000 {
			return false
		}
	}
	return true
}

func (s *session) piHandleCreate(ctx context.Context, hub *economyHub, r *packet.Reader) error {
	p := s.player
	createType := r.ReadUnsignedByte()
	look := charLookBytes(p)

	switch createType {
	case 3, 6: // Normal trade (3) or Cash trade (6)
		hub.mu.Lock()
		if hub.isBusyLocked(p.Char.ID) {
			hub.mu.Unlock()
			s.send(chat.EnableActions())
			return nil
		}
		tr := &tradeSession{
			isCash: createType == 6,
			mapID:  p.Map.ID(),
			a: &tradeSide{
				charID: p.Char.ID,
				name:   p.Char.Name,
				member: p.member,
				look:   look,
			},
		}
		hub.trades[p.Char.ID] = tr
		hub.mu.Unlock()
		s.send(tradeStartPacket(tr, 0, look, p.Char.Name))

	case 4: // Personal Shop
		desc := r.ReadLengthPrefixedString()
		r.Skip(1)
		itemPos := r.ReadShort()
		itemID := r.ReadInt()
		if !isFreeMarketRoom(p.Map.ID()) {
			s.send(miniRoomErrorPacket(15))
			return nil
		}
		if !isPlayerShopPermit(itemID) {
			s.send(chat.EnableActions())
			return nil
		}
		permit := p.Char.Inventory(character.InventoryCash).Item(itemPos)
		if permit == nil || permit.ItemID != itemID {
			s.send(chat.EnableActions())
			return nil
		}
		hub.mu.Lock()
		if hub.isBusyLocked(p.Char.ID) || !hub.checkShopProximityLocked(p.Map.ID(), p.Position) {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(13))
			return nil
		}
		shop := &playerShop{
			objID:       hub.nextObjID.Add(1),
			mapID:       p.Map.ID(),
			pos:         p.Position,
			itemID:      itemID,
			description: desc,
			ownerID:     p.Char.ID,
			ownerName:   p.Char.Name,
			ownerMember: p.member,
			ownerLook:   look,
			banned:      make(map[int32]bool),
		}
		hub.playerShops[shop.objID] = shop
		hub.playerShopByChar[p.Char.ID] = shop
		hub.mu.Unlock()
		s.send(s.srv.playerShopPacket(p, shop, true))

	case 5: // Hired Merchant
		desc := r.ReadLengthPrefixedString()
		r.Skip(1)
		itemPos := r.ReadShort()
		itemID := r.ReadInt()
		if !isFreeMarketRoom(p.Map.ID()) {
			s.send(miniRoomErrorPacket(15))
			return nil
		}
		if !isHiredMerchantPermit(itemID) {
			s.send(chat.EnableActions())
			return nil
		}
		permit := p.Char.Inventory(character.InventoryCash).Item(itemPos)
		if permit == nil || permit.ItemID != itemID {
			s.send(chat.EnableActions())
			return nil
		}
		existingItems, _ := hub.store.LoadMerchantItems(ctx, p.Char.ID)
		existingMesos, _ := hub.store.LoadMerchantMesos(ctx, p.Char.ID)
		if len(existingItems) > 0 || existingMesos > 0 {
			s.send(retrieveFirstMessagePacket())
			return nil
		}
		hub.mu.Lock()
		if hub.isBusyLocked(p.Char.ID) || hub.merchantByOwner[p.Char.ID] != nil || !hub.checkShopProximityLocked(p.Map.ID(), p.Position) {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(13))
			return nil
		}
		hm := &hiredMerchant{
			objID:         hub.nextObjID.Add(1),
			mapID:         p.Map.ID(),
			pos:           p.Position,
			itemID:        itemID,
			description:   desc,
			ownerID:       p.Char.ID,
			ownerName:     p.Char.Name,
			ownerMember:   p.member,
			openedAt:      s.srv.now(),
			merchantMesos: p.Char.MerchantMesos,
			blacklist:     make(map[string]bool),
		}
		hub.hiredMerchants[hm.objID] = hm
		hub.merchantByOwner[p.Char.ID] = hm
		hub.merchantByChar[p.Char.ID] = hm
		hub.mu.Unlock()
		s.send(s.srv.hiredMerchantPacket(p, hm, true, true))

	case 1, 2: // Omok (1) or MatchCard (2)
		desc := r.ReadLengthPrefixedString()
		hasPass := r.ReadUnsignedByte()
		pass := ""
		if hasPass != 0 {
			pass = r.ReadLengthPrefixedString()
		}
		piece := r.ReadUnsignedByte()
		if p.chat.chalkboard != "" {
			s.send(miniRoomErrorPacket(13))
			return nil
		}
		hub.mu.Lock()
		if hub.isBusyLocked(p.Char.ID) {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(13))
			return nil
		}
		g := &miniGame{
			objID:       hub.nextObjID.Add(1),
			mapID:       p.Map.ID(),
			isOmok:      createType == 1,
			pieceType:   piece,
			description: desc,
			password:    pass,
			ownerID:     p.Char.ID,
			ownerName:   p.Char.Name,
			ownerMember: p.member,
			ownerLook:   look,
			ownerScore:  2000,
			firstCard:   -1,
		}
		if g.isOmok {
			g.ownerRecord = p.Char.Omok
		} else {
			g.ownerRecord = p.Char.MatchCard
		}
		hub.miniGames[g.objID] = g
		hub.miniGameByChar[p.Char.ID] = g
		hub.mu.Unlock()

		s.send(miniGameRoomPacket(g, true))
		s.broadcastOnMap(miniGameBoxPacket(g, 1))
	}
	return nil
}

// piHandleOpenCash handles cash trade birthday verification & hired merchant opening.
// Port of PlayerInteractionHandler.java Action.OPEN_CASH.
func (s *session) piHandleOpenCash(ctx context.Context, hub *economyHub, r *packet.Reader) error {
	p := s.player
	subAction := r.ReadUnsignedByte()
	roomType := r.ReadUnsignedByte()
	if roomType == 6 { // Cash trade birthday step
		bday := r.ReadInt()
		target := int32(0)
		if r.Available() >= 4 {
			target = r.ReadInt()
		}
		info, err := hub.store.AccountEconomy(ctx, p.Char.AccountID)
		if err != nil {
			s.send(cashTradeBirthdayPacket(subAction, false, target))
			return nil
		}
		ok := parseBirthdayYYYYMMDD(info.Birthday) == bday
		s.send(cashTradeBirthdayPacket(subAction, ok, target))
		return nil
	}
	// Hired merchant open
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID {
		hub.mu.Unlock()
		return nil
	}
	hm.open = true
	hm.inMaintenance = false
	hm.openedAt = s.srv.now()
	hub.mu.Unlock()

	p.Char.HasMerchant = true
	p.unsaved = true
	_ = hub.store.SetHasMerchant(ctx, p.Char.ID, true)
	s.broadcastOnMap(spawnHiredMerchantBoxPacket(hm))
	return nil
}

func (s *session) piHandleInvite(hub *economyHub, r *packet.Reader) error {
	p := s.player
	targetID := r.ReadInt()
	s.srv.mu.Lock()
	target := s.srv.player(p.world, targetID)
	s.srv.mu.Unlock()
	if target == nil || target.id == p.Char.ID {
		s.send(tradeResultPacket(0, 1))
		return nil
	}
	tv := target.now.Load()
	if tv == nil || tv.mapID != p.Map.ID() {
		s.send(tradeResultPacket(0, 12))
		return nil
	}
	hub.mu.Lock()
	tr := hub.trades[p.Char.ID]
	if tr == nil || tr.a.charID != p.Char.ID || tr.b != nil || hub.isBusyLocked(targetID) {
		hub.mu.Unlock()
		s.send(miniRoomErrorPacket(3))
		return nil
	}
	hub.pendingTradeInvite[targetID] = &tradeInvite{trade: tr, inviterID: p.Char.ID}
	hub.mu.Unlock()

	target.send(tradeInvitePacket(p.Char.Name, tr.isCash))
	return nil
}

func (s *session) piHandleDecline(hub *economyHub, r *packet.Reader) error {
	p := s.player
	if r.Available() >= 4 {
		_ = r.ReadInt()
	}
	reason := byte(3)
	if r.Available() >= 1 {
		reason = r.ReadUnsignedByte()
	}
	hub.mu.Lock()
	inv := hub.pendingTradeInvite[p.Char.ID]
	delete(hub.pendingTradeInvite, p.Char.ID)
	var inviter *member
	if inv != nil && inv.trade != nil && !inv.trade.done && inv.trade.b == nil {
		inviter = inv.trade.a.member
		inv.trade.done = true
		delete(hub.trades, inv.trade.a.charID)
	}
	hub.mu.Unlock()

	if inviter != nil {
		inviter.send(tradeDeclinePacket(p.Char.Name, reason))
	}
	return nil
}

func (s *session) piHandleVisit(hub *economyHub, r *packet.Reader) error {
	p := s.player
	objID := int32(0)
	if r.Available() >= 4 {
		objID = r.ReadInt()
	}
	look := charLookBytes(p)

	hub.mu.Lock()
	if hub.isBusyLocked(p.Char.ID) {
		hub.mu.Unlock()
		s.send(chat.EnableActions())
		return nil
	}

	// 1. Check pending trade invite (client sends 0x000050B7 or 0)
	if inv, ok := hub.pendingTradeInvite[p.Char.ID]; ok && (objID == 0 || objID == 0x50B7) {
		delete(hub.pendingTradeInvite, p.Char.ID)
		tr := inv.trade
		if tr == nil || tr.done || tr.b != nil || tr.mapID != p.Map.ID() {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(1))
			return nil
		}
		tr.b = &tradeSide{
			charID: p.Char.ID,
			name:   p.Char.Name,
			member: p.member,
			look:   look,
		}
		hub.trades[p.Char.ID] = tr
		aMember, aLook, aName := tr.a.member, tr.a.look, tr.a.name
		hub.mu.Unlock()

		s.send(tradeStartPacket(tr, 1, look, p.Char.Name, aLook, aName))
		aMember.send(tradePartnerAddPacket(look, p.Char.Name))
		return nil
	}

	// 2. PlayerShop
	if shop, ok := hub.playerShops[objID]; ok && shop.mapID == p.Map.ID() {
		if !shop.open {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(1))
			return nil
		}
		if shop.banned[p.Char.ID] {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(17))
			return nil
		}
		slot := -1
		for i := range shop.visitors {
			if shop.visitors[i] == nil {
				slot = i
				break
			}
		}
		if slot < 0 {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(2))
			return nil
		}
		shop.visitors[slot] = &shopVisitor{charID: p.Char.ID, name: p.Char.Name, member: p.member, look: look, joinedAt: s.srv.now()}
		hub.playerShopByChar[p.Char.ID] = shop
		shopPkt := s.srv.playerShopPacket(p, shop, false)
		joinPkt := playerShopNewVisitorPacket(look, p.Char.Name, slot+1)
		boxPkt := updatePlayerShopBoxPacket(shop)
		recipients := shopRecipientsLocked(shop, p.Char.ID)
		hub.mu.Unlock()

		s.send(shopPkt)
		for _, m := range recipients {
			m.send(joinPkt)
		}
		s.broadcastOnMap(boxPkt)
		return nil
	}

	// 3. HiredMerchant
	if hm, ok := hub.hiredMerchants[objID]; ok && hm.mapID == p.Map.ID() {
		if hm.ownerID == p.Char.ID {
			// Owner re-entering maintenance mode
			hm.inMaintenance = true
			hub.merchantByChar[p.Char.ID] = hm
			pkt := s.srv.hiredMerchantPacket(p, hm, true, false)
			hub.mu.Unlock()
			s.send(pkt)
			return nil
		}
		if !hm.open || hm.inMaintenance {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(18))
			return nil
		}
		if hm.blacklist[strings.ToLower(p.Char.Name)] {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(17))
			return nil
		}
		slot := -1
		for i := range hm.visitors {
			if hm.visitors[i] == nil {
				slot = i
				break
			}
		}
		if slot < 0 {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(2))
			return nil
		}
		hm.visitors[slot] = &shopVisitor{charID: p.Char.ID, name: p.Char.Name, member: p.member, look: look, joinedAt: s.srv.now()}
		hub.merchantByChar[p.Char.ID] = hm
		pkt := s.srv.hiredMerchantPacket(p, hm, false, false)
		joinPkt := hiredMerchantVisitorAddPacket(look, p.Char.Name, slot+1)
		boxPkt := updateHiredMerchantBoxPacket(hm)
		recipients := merchantRecipientsLocked(hm, p.Char.ID)
		hub.mu.Unlock()

		s.send(pkt)
		for _, m := range recipients {
			m.send(joinPkt)
		}
		s.broadcastOnMap(boxPkt)
		return nil
	}

	// 4. MiniGame
	if g, ok := hub.miniGames[objID]; ok && g.mapID == p.Map.ID() {
		if g.visitorMember != nil {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(2))
			return nil
		}
		if g.password != "" {
			hasPass := byte(0)
			if r.Available() >= 1 {
				hasPass = r.ReadUnsignedByte()
			}
			pass := ""
			if hasPass != 0 && r.Available() >= 2 {
				pass = r.ReadLengthPrefixedString()
			}
			if pass != g.password {
				hub.mu.Unlock()
				s.send(miniRoomErrorPacket(22))
				return nil
			}
		}
		g.visitorID = p.Char.ID
		g.visitorName = p.Char.Name
		g.visitorMember = p.member
		g.visitorLook = look
		g.visitorScore = 2000
		if g.isOmok {
			g.visitorRecord = p.Char.Omok
		} else {
			g.visitorRecord = p.Char.MatchCard
		}
		hub.miniGameByChar[p.Char.ID] = g
		roomPkt := miniGameRoomPacket(g, false)
		joinPkt := miniGameNewVisitorPacket(g)
		boxPkt := miniGameBoxPacket(g, 2)
		owner := g.ownerMember
		hub.mu.Unlock()

		s.send(roomPkt)
		owner.send(joinPkt)
		s.broadcastOnMap(boxPkt)
		return nil
	}

	hub.mu.Unlock()
	s.send(miniRoomErrorPacket(1))
	return nil
}

func (s *session) piHandleChat(hub *economyHub, r *packet.Reader) error {
	p := s.player
	msg := r.ReadLengthPrefixedString()
	hub.mu.Lock()
	if tr := hub.trades[p.Char.ID]; tr != nil {
		seat := byte(0)
		if tr.b != nil && tr.b.charID == p.Char.ID {
			seat = 1
		}
		pkt := tradeChatPacket(p.Char.Name, msg, seat)
		a, b := tr.a.member, (*member)(nil)
		if tr.b != nil {
			b = tr.b.member
		}
		hub.mu.Unlock()
		a.send(pkt)
		if b != nil {
			b.send(pkt)
		}
		return nil
	}
	if shop := hub.playerShopByChar[p.Char.ID]; shop != nil {
		slot := byte(0)
		for i, v := range shop.visitors {
			if v != nil && v.charID == p.Char.ID {
				slot = byte(i + 1)
			}
		}
		pkt := playerShopChatPacket(p.Char.Name, msg, slot)
		rec := shopRecipientsLocked(shop, 0)
		hub.mu.Unlock()
		for _, m := range rec {
			m.send(pkt)
		}
		return nil
	}
	if hm := hub.merchantByChar[p.Char.ID]; hm != nil {
		slot := byte(0)
		for i, v := range hm.visitors {
			if v != nil && v.charID == p.Char.ID {
				slot = byte(i + 1)
			}
		}
		full := p.Char.Name + " : " + msg
		hm.messages = append(hm.messages, struct {
			text string
			slot byte
		}{full, slot})
		pkt := hiredMerchantChatPacket(full, slot)
		rec := merchantRecipientsLocked(hm, 0)
		hub.mu.Unlock()
		for _, m := range rec {
			m.send(pkt)
		}
		return nil
	}
	if g := hub.miniGameByChar[p.Char.ID]; g != nil {
		slot := byte(0)
		if g.visitorID == p.Char.ID {
			slot = 1
		}
		pkt := playerShopChatPacket(p.Char.Name, msg, slot)
		owner, vis := g.ownerMember, g.visitorMember
		hub.mu.Unlock()
		owner.send(pkt)
		if vis != nil {
			vis.send(pkt)
		}
		return nil
	}
	hub.mu.Unlock()
	return nil
}

func (s *session) piHandleSetItems(hub *economyHub, r *packet.Reader) error {
	p := s.player
	invType, ok := character.InventoryTypeByID(int8(r.ReadUnsignedByte()))
	if !ok {
		return nil
	}
	slot := r.ReadShort()
	quantity := r.ReadShort()
	targetSlot := r.ReadUnsignedByte()
	if quantity <= 0 || targetSlot < 1 || targetSlot > 9 {
		return nil
	}

	hub.mu.Lock()
	tr := hub.trades[p.Char.ID]
	if tr == nil || tr.done || tr.b == nil {
		hub.mu.Unlock()
		return nil
	}
	selfSide, otherSide := tr.a, tr.b
	if tr.b.charID == p.Char.ID {
		selfSide, otherSide = tr.b, tr.a
	}
	if selfSide.confirmed || len(selfSide.items) >= 9 {
		hub.mu.Unlock()
		return nil
	}
	isCashTrade := tr.isCash
	hub.mu.Unlock()

	it := p.Char.Inventory(invType).Item(slot)
	if it == nil || it.Quantity < quantity {
		return nil
	}
	if it.Flag&character.FlagUntradeable != 0 || it.Flag&character.FlagLock != 0 {
		s.send(chat.EnableActions())
		return nil
	}
	if s.srv.isCash(it.ItemID) && !isCashTrade {
		s.send(chat.EnableActions())
		return nil
	}
	removed, ok := s.removePlayerItemSlot(invType, slot, quantity)
	if !ok {
		return nil
	}
	removed.Position = int16(targetSlot)

	hub.mu.Lock()
	if tr.done {
		hub.mu.Unlock()
		// Trade ended concurrently; return item immediately.
		s.givePlayerItem(removed)
		return nil
	}
	selfSide.items = append(selfSide.items, removed)
	otherMember := otherSide.member
	hub.mu.Unlock()

	s.send(s.srv.tradeItemAddPacket(p, 0, removed))
	otherMember.send(s.srv.tradeItemAddPacket(p, 1, removed))
	return nil
}

func (s *session) piHandleSetMeso(hub *economyHub, r *packet.Reader) error {
	p := s.player
	amount := r.ReadInt()
	if amount <= 0 || amount > p.Char.Meso {
		return nil
	}

	hub.mu.Lock()
	tr := hub.trades[p.Char.ID]
	if tr == nil || tr.done || tr.b == nil {
		hub.mu.Unlock()
		return nil
	}
	selfSide, otherSide := tr.a, tr.b
	if tr.b.charID == p.Char.ID {
		selfSide, otherSide = tr.b, tr.a
	}
	if selfSide.confirmed || int64(selfSide.meso)+int64(amount) > math.MaxInt32 {
		hub.mu.Unlock()
		return nil
	}
	selfSide.meso += amount
	totalMeso := selfSide.meso
	otherMember := otherSide.member
	hub.mu.Unlock()

	s.playerGainMeso(-amount, false)
	s.send(tradeMesoSetPacket(0, totalMeso))
	otherMember.send(tradeMesoSetPacket(1, totalMeso))
	return nil
}

// piHandleConfirm commits a trade atomically without cross-goroutine deadlock.
// Port of server/Trade.java completeTrade.
func (s *session) piHandleConfirm(hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	tr := hub.trades[p.Char.ID]
	if tr == nil || tr.done || tr.b == nil {
		hub.mu.Unlock()
		return nil
	}
	selfSide, otherSide := tr.a, tr.b
	if tr.b.charID == p.Char.ID {
		selfSide, otherSide = tr.b, tr.a
	}
	selfSide.confirmed = true
	if !otherSide.confirmed {
		otherMember := otherSide.member
		hub.mu.Unlock()
		otherMember.send(tradeConfirmationPacket())
		return nil
	}
	// Both sides confirmed: complete trade atomically.
	tr.done = true
	delete(hub.trades, tr.a.charID)
	delete(hub.trades, tr.b.charID)

	selfRecvItems := slices.Clone(otherSide.items)
	selfRecvMeso := otherSide.meso - tradeFee(otherSide.meso)
	otherRecvItems := slices.Clone(selfSide.items)
	otherRecvMeso := selfSide.meso - tradeFee(selfSide.meso)
	otherMember := otherSide.member
	hub.mu.Unlock()

	// Deliver to caller synchronously on caller's goroutine.
	for _, it := range selfRecvItems {
		s.givePlayerItem(it)
	}
	if selfRecvMeso > 0 {
		s.playerGainMeso(selfRecvMeso, false)
	}
	s.send(tradeResultPacket(0, 7))

	// Deliver to partner asynchronously via non-blocking inbox post.
	otherMember.session.post(func(op *Player) {
		for _, it := range otherRecvItems {
			op.session.givePlayerItem(it)
		}
		if otherRecvMeso > 0 {
			op.session.playerGainMeso(otherRecvMeso, false)
		}
		op.session.send(tradeResultPacket(0, 7))
	})
	return nil
}

func (s *session) piHandleExit(ctx context.Context, hub *economyHub) error {
	p := s.player
	hub.mu.Lock()

	// 1. Trade cancel
	if tr := hub.trades[p.Char.ID]; tr != nil {
		if tr.done {
			delete(hub.trades, p.Char.ID)
			hub.mu.Unlock()
			return nil
		}
		tr.done = true
		delete(hub.trades, tr.a.charID)
		if tr.b != nil {
			delete(hub.trades, tr.b.charID)
		}
		for tid, inv := range hub.pendingTradeInvite {
			if inv.trade == tr {
				delete(hub.pendingTradeInvite, tid)
			}
		}
		selfSide := tr.a
		var otherSide *tradeSide
		if tr.b != nil && tr.b.charID == p.Char.ID {
			selfSide, otherSide = tr.b, tr.a
		} else {
			otherSide = tr.b
		}
		selfItems, selfMeso := slices.Clone(selfSide.items), selfSide.meso
		var otherMember *member
		var otherItems []*character.Item
		var otherMeso int32
		if otherSide != nil {
			otherMember = otherSide.member
			otherItems, otherMeso = slices.Clone(otherSide.items), otherSide.meso
		}
		hub.mu.Unlock()

		for _, it := range selfItems {
			s.givePlayerItem(it)
		}
		if selfMeso > 0 {
			s.playerGainMeso(selfMeso, false)
		}
		if otherMember != nil {
			otherMember.session.post(func(op *Player) {
				for _, it := range otherItems {
					op.session.givePlayerItem(it)
				}
				if otherMeso > 0 {
					op.session.playerGainMeso(otherMeso, false)
				}
				op.session.send(tradeResultPacket(0, 2))
			})
		}
		return nil
	}

	// 2. PlayerShop exit
	if shop := hub.playerShopByChar[p.Char.ID]; shop != nil {
		if shop.ownerID == p.Char.ID {
			delete(hub.playerShops, shop.objID)
			delete(hub.playerShopByChar, p.Char.ID)
			var visitors []*member
			for i, v := range shop.visitors {
				if v != nil {
					delete(hub.playerShopByChar, v.charID)
					visitors = append(visitors, v.member)
					shop.visitors[i] = nil
				}
			}
			leftItems := slices.Clone(shop.items)
			shop.items = nil
			wasOpen := shop.open
			hub.mu.Unlock()

			for _, si := range leftItems {
				if si.bundles > 0 {
					ret := cloneItem(si.item)
					_ = ret.SetQuantity(si.bundles * si.perBundle)
					s.givePlayerItem(ret)
				}
			}
			for _, v := range visitors {
				v.send(tradeResultPacket(0, 10))
			}
			if wasOpen {
				s.broadcastOnMap(removePlayerShopBoxPacket(p.Char.ID))
			}
			return nil
		}
		// Visitor leaving
		slot := -1
		for i, v := range shop.visitors {
			if v != nil && v.charID == p.Char.ID {
				slot = i
				shop.visitors[i] = nil
				break
			}
		}
		delete(hub.playerShopByChar, p.Char.ID)
		rec := shopRecipientsLocked(shop, p.Char.ID)
		boxPkt := updatePlayerShopBoxPacket(shop)
		hub.mu.Unlock()

		if slot >= 0 {
			leavePkt := playerShopRemoveVisitorPacket(slot + 1)
			for _, m := range rec {
				m.send(leavePkt)
			}
			s.broadcastOnMap(boxPkt)
		}
		return nil
	}

	// 3. HiredMerchant exit
	if hm := hub.merchantByChar[p.Char.ID]; hm != nil {
		delete(hub.merchantByChar, p.Char.ID)
		if hm.ownerID == p.Char.ID {
			if !hm.open {
				// Canceled before opening: close and return items
				delete(hub.hiredMerchants, hm.objID)
				delete(hub.merchantByOwner, p.Char.ID)
				left := slices.Clone(hm.items)
				hm.items = nil
				hub.mu.Unlock()
				for _, si := range left {
					if si.bundles > 0 {
						ret := cloneItem(si.item)
						_ = ret.SetQuantity(si.bundles * si.perBundle)
						s.givePlayerItem(ret)
					}
				}
				_ = hub.store.ClearMerchantStorage(ctx, p.Char.ID)
				return nil
			}
			hm.inMaintenance = false
			boxPkt := updateHiredMerchantBoxPacket(hm)
			hub.mu.Unlock()
			s.broadcastOnMap(boxPkt)
			return nil
		}
		slot := -1
		for i, v := range hm.visitors {
			if v != nil && v.charID == p.Char.ID {
				slot = i
				hm.pastVisitors = append(hm.pastVisitors, pastVisitor{
					name:     v.name,
					duration: s.srv.now().Sub(v.joinedAt),
				})
				hm.visitors[i] = nil
				break
			}
		}
		rec := merchantRecipientsLocked(hm, p.Char.ID)
		boxPkt := updateHiredMerchantBoxPacket(hm)
		hub.mu.Unlock()
		if slot >= 0 {
			leavePkt := hiredMerchantVisitorLeavePacket(slot + 1)
			for _, m := range rec {
				m.send(leavePkt)
			}
			s.broadcastOnMap(boxPkt)
		}
		return nil
	}

	// 4. MiniGame exit
	if g := hub.miniGameByChar[p.Char.ID]; g != nil {
		if g.ownerID == p.Char.ID {
			delete(hub.miniGames, g.objID)
			delete(hub.miniGameByChar, p.Char.ID)
			vis := g.visitorMember
			if vis != nil {
				delete(hub.miniGameByChar, g.visitorID)
			}
			hub.mu.Unlock()
			if vis != nil {
				vis.send(miniGameClosePacket(true, 3))
			}
			s.broadcastOnMap(removePlayerShopBoxPacket(p.Char.ID))
			return nil
		}
		delete(hub.miniGameByChar, p.Char.ID)
		owner := g.ownerMember
		wasStarted := g.started
		var resultPkt *packet.Writer
		if wasStarted {
			g.started = false
			g.ownerRecord.Wins++
			g.visitorRecord.Losses++
			resultPkt = miniGameResultPacket(g, 0, 1, 1)
		}
		g.visitorID = 0
		g.visitorName = ""
		g.visitorMember = nil
		g.visitorLook = nil
		g.visitorReady = false
		boxPkt := miniGameBoxPacket(g, 1)
		hub.mu.Unlock()

		if resultPkt != nil {
			owner.send(resultPkt)
		}
		owner.send(miniGameRemoveVisitorPacket())
		s.broadcastOnMap(boxPkt)
		return nil
	}

	hub.mu.Unlock()
	return nil
}

// --- Personal Shop Handlers ---

func (s *session) piHandleOpenStore(hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	shop := hub.playerShopByChar[p.Char.ID]
	if shop == nil || shop.ownerID != p.Char.ID {
		hub.mu.Unlock()
		return nil
	}
	shop.open = true
	boxPkt := updatePlayerShopBoxPacket(shop)
	hub.mu.Unlock()
	s.broadcastOnMap(boxPkt)
	return nil
}

func (s *session) piHandleShopAddItem(hub *economyHub, r *packet.Reader) error {
	p := s.player
	invType, ok := character.InventoryTypeByID(int8(r.ReadUnsignedByte()))
	if !ok {
		return nil
	}
	slot := r.ReadShort()
	bundles := r.ReadShort()
	perBundle := r.ReadShort()
	price := r.ReadInt()
	if bundles <= 0 || perBundle <= 0 || price <= 0 {
		return nil
	}
	totalQty := int32(bundles) * int32(perBundle)
	if totalQty > math.MaxInt16 {
		return nil
	}
	hub.mu.Lock()
	shop := hub.playerShopByChar[p.Char.ID]
	if shop == nil || shop.ownerID != p.Char.ID || len(shop.items) >= 16 {
		hub.mu.Unlock()
		return nil
	}
	hub.mu.Unlock()

	it := p.Char.Inventory(invType).Item(slot)
	if it == nil || it.Quantity < int16(totalQty) || it.Flag&character.FlagUntradeable != 0 || s.srv.isCash(it.ItemID) {
		s.send(chat.EnableActions())
		return nil
	}
	removed, ok := s.removePlayerItemSlot(invType, slot, int16(totalQty))
	if !ok {
		return nil
	}
	_ = removed.SetQuantity(perBundle)

	hub.mu.Lock()
	shop.items = append(shop.items, &shopItem{
		item:      removed,
		bundles:   bundles,
		perBundle: perBundle,
		price:     price,
	})
	upd := s.srv.playerShopItemUpdatePacket(p, shop)
	rec := shopRecipientsLocked(shop, 0)
	hub.mu.Unlock()
	for _, m := range rec {
		m.send(upd)
	}
	return nil
}

func (s *session) piHandleShopRemoveItem(hub *economyHub, r *packet.Reader) error {
	p := s.player
	index := int(r.ReadShort())
	hub.mu.Lock()
	shop := hub.playerShopByChar[p.Char.ID]
	if shop == nil || shop.ownerID != p.Char.ID || index < 0 || index >= len(shop.items) {
		hub.mu.Unlock()
		return nil
	}
	si := shop.items[index]
	shop.items = slices.Delete(shop.items, index, index+1)
	upd := s.srv.playerShopItemUpdatePacket(p, shop)
	rec := shopRecipientsLocked(shop, 0)
	hub.mu.Unlock()

	if si.bundles > 0 {
		ret := cloneItem(si.item)
		_ = ret.SetQuantity(si.bundles * si.perBundle)
		s.givePlayerItem(ret)
	}
	for _, m := range rec {
		m.send(upd)
	}
	return nil
}

func (s *session) piHandleShopBuy(hub *economyHub, r *packet.Reader) error {
	p := s.player
	index := int(r.ReadUnsignedByte())
	quantity := r.ReadShort()
	if quantity <= 0 {
		return nil
	}
	hub.mu.Lock()
	shop := hub.playerShopByChar[p.Char.ID]
	if shop == nil || shop.ownerID == p.Char.ID || !shop.open || index < 0 || index >= len(shop.items) {
		hub.mu.Unlock()
		return nil
	}
	si := shop.items[index]
	if si.bundles < quantity {
		hub.mu.Unlock()
		return nil
	}
	totalCost := int64(si.price) * int64(quantity)
	if totalCost > math.MaxInt32 || totalCost > int64(p.Char.Meso) {
		hub.mu.Unlock()
		s.send(chat.EnableActions())
		return nil
	}
	bought := cloneItem(si.item)
	_ = bought.SetQuantity(quantity * si.perBundle)
	if !s.canPlayerHoldItems([]*character.Item{bought}) {
		hub.mu.Unlock()
		s.send(chat.EnableActions())
		return nil
	}

	si.bundles -= quantity
	net := int32(totalCost) - tradeFee(int32(totalCost))
	sold := soldRecord{itemID: si.item.ItemID, quantity: quantity, mesos: int32(totalCost), buyer: p.Char.Name}
	ownerMember := shop.ownerMember
	upd := s.srv.playerShopItemUpdatePacket(p, shop)
	ownerUpd := playerShopOwnerUpdatePacket(sold, index)
	rec := shopRecipientsLocked(shop, 0)

	allSold := true
	for _, x := range shop.items {
		if x.bundles > 0 {
			allSold = false
			break
		}
	}
	var closeVisitors []*member
	if allSold {
		delete(hub.playerShops, shop.objID)
		delete(hub.playerShopByChar, shop.ownerID)
		for i, v := range shop.visitors {
			if v != nil {
				delete(hub.playerShopByChar, v.charID)
				closeVisitors = append(closeVisitors, v.member)
				shop.visitors[i] = nil
			}
		}
	}
	hub.mu.Unlock()

	// Deduct mesos & give item on buyer's goroutine.
	s.playerGainMeso(-int32(totalCost), false)
	s.givePlayerItem(bought)

	// Credit owner asynchronously.
	ownerMember.session.post(func(op *Player) {
		op.session.playerGainMeso(net, false)
		op.session.send(ownerUpd)
		if allSold {
			op.session.send(tradeResultPacket(0, 10))
		}
	})
	for _, m := range rec {
		m.send(upd)
	}
	if allSold {
		for _, v := range closeVisitors {
			v.send(tradeResultPacket(0, 10))
		}
		s.broadcastOnMap(removePlayerShopBoxPacket(shop.ownerID))
	}
	return nil
}

func (s *session) piHandleShopBan(hub *economyHub, r *packet.Reader) error {
	p := s.player
	slot := int(r.ReadUnsignedByte()) // 1..3
	hub.mu.Lock()
	shop := hub.playerShopByChar[p.Char.ID]
	if shop == nil || shop.ownerID != p.Char.ID || slot < 1 || slot > 3 {
		hub.mu.Unlock()
		return nil
	}
	v := shop.visitors[slot-1]
	if v == nil {
		hub.mu.Unlock()
		return nil
	}
	shop.banned[v.charID] = true
	shop.visitors[slot-1] = nil
	delete(hub.playerShopByChar, v.charID)
	rec := shopRecipientsLocked(shop, 0)
	boxPkt := updatePlayerShopBoxPacket(shop)
	hub.mu.Unlock()

	v.member.send(tradeResultPacket(byte(slot), 5))
	leavePkt := playerShopRemoveVisitorPacket(slot)
	for _, m := range rec {
		m.send(leavePkt)
	}
	s.broadcastOnMap(boxPkt)
	return nil
}

// --- Hired Merchant Handlers ---

func (s *session) piHandleMerchantPutItem(ctx context.Context, hub *economyHub, r *packet.Reader) error {
	p := s.player
	invType, ok := character.InventoryTypeByID(int8(r.ReadUnsignedByte()))
	if !ok {
		return nil
	}
	slot := r.ReadShort()
	bundles := r.ReadShort()
	perBundle := r.ReadShort()
	price := r.ReadInt()
	if bundles <= 0 || perBundle <= 0 || price <= 0 {
		return nil
	}
	totalQty := int32(bundles) * int32(perBundle)
	if totalQty > math.MaxInt16 {
		return nil
	}
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID || len(hm.items) >= 16 {
		hub.mu.Unlock()
		return nil
	}
	hub.mu.Unlock()

	it := p.Char.Inventory(invType).Item(slot)
	if it == nil || it.Quantity < int16(totalQty) || it.Flag&character.FlagUntradeable != 0 || s.srv.isCash(it.ItemID) {
		s.send(chat.EnableActions())
		return nil
	}
	removed, ok := s.removePlayerItemSlot(invType, slot, int16(totalQty))
	if !ok {
		return nil
	}
	_ = removed.SetQuantity(perBundle)

	hub.mu.Lock()
	hm.items = append(hm.items, &shopItem{item: removed, bundles: bundles, perBundle: perBundle, price: price})
	rows := merchantRowsLocked(hm)
	upd := s.srv.updateHiredMerchantPacket(p, hm, true)
	hub.mu.Unlock()

	_ = hub.store.SaveMerchantItems(ctx, p.Char.ID, rows)
	s.send(upd)
	return nil
}

func (s *session) piHandleMerchantTakeBack(ctx context.Context, hub *economyHub, r *packet.Reader) error {
	p := s.player
	index := int(r.ReadShort())
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID || index < 0 || index >= len(hm.items) {
		hub.mu.Unlock()
		return nil
	}
	si := hm.items[index]
	hm.items = slices.Delete(hm.items, index, index+1)
	rows := merchantRowsLocked(hm)
	upd := s.srv.updateHiredMerchantPacket(p, hm, true)
	hub.mu.Unlock()

	if si.bundles > 0 {
		ret := cloneItem(si.item)
		_ = ret.SetQuantity(si.bundles * si.perBundle)
		s.givePlayerItem(ret)
	}
	_ = hub.store.SaveMerchantItems(ctx, p.Char.ID, rows)
	s.send(upd)
	return nil
}

func (s *session) piHandleMerchantBuy(ctx context.Context, hub *economyHub, r *packet.Reader) error {
	p := s.player
	index := int(r.ReadUnsignedByte())
	quantity := r.ReadShort()
	if quantity <= 0 {
		return nil
	}
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID == p.Char.ID || !hm.open || hm.inMaintenance || index < 0 || index >= len(hm.items) {
		hub.mu.Unlock()
		return nil
	}
	si := hm.items[index]
	if si.bundles < quantity {
		hub.mu.Unlock()
		return nil
	}
	totalCost := int64(si.price) * int64(quantity)
	if totalCost > math.MaxInt32 || totalCost > int64(p.Char.Meso) {
		hub.mu.Unlock()
		s.send(chat.EnableActions())
		return nil
	}
	bought := cloneItem(si.item)
	_ = bought.SetQuantity(quantity * si.perBundle)
	if !s.canPlayerHoldItems([]*character.Item{bought}) {
		hub.mu.Unlock()
		s.send(chat.EnableActions())
		return nil
	}
	si.bundles -= quantity
	net := int32(totalCost) - tradeFee(int32(totalCost))
	hm.merchantMesos = int32(min(int64(hm.merchantMesos)+int64(net), math.MaxInt32))
	hm.sold = append(hm.sold, soldRecord{itemID: si.item.ItemID, quantity: quantity, mesos: int32(totalCost), buyer: p.Char.Name})
	ownerID := hm.ownerID
	newMesos := hm.merchantMesos
	rows := merchantRowsLocked(hm)
	updVisitor := s.srv.updateHiredMerchantPacket(p, hm, false)
	rec := merchantRecipientsLocked(hm, 0)
	hub.mu.Unlock()

	s.playerGainMeso(-int32(totalCost), false)
	s.givePlayerItem(bought)
	_ = hub.store.SetMerchantMesos(ctx, ownerID, newMesos)
	_ = hub.store.SaveMerchantItems(ctx, ownerID, rows)
	for _, m := range rec {
		m.send(updVisitor)
	}
	return nil
}

func (s *session) piHandleMerchantTakeMeso(ctx context.Context, hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID {
		hub.mu.Unlock()
		return nil
	}
	take := hm.merchantMesos
	hm.merchantMesos = 0
	hub.mu.Unlock()

	if take > 0 {
		s.playerGainMeso(take, false)
	}
	p.Char.MerchantMesos = 0
	p.unsaved = true
	_ = hub.store.SetMerchantMesos(ctx, p.Char.ID, 0)
	s.send(hiredMerchantMesoTakenPacket())
	return nil
}

func (s *session) piHandleMerchantOrganize(ctx context.Context, hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID {
		hub.mu.Unlock()
		return nil
	}
	hm.items = slices.DeleteFunc(hm.items, func(si *shopItem) bool { return si.bundles <= 0 })
	rows := merchantRowsLocked(hm)
	upd := s.srv.updateHiredMerchantPacket(p, hm, true)
	hub.mu.Unlock()

	_ = hub.store.SaveMerchantItems(ctx, p.Char.ID, rows)
	s.send(upd)
	return nil
}

func (s *session) piHandleMerchantMaintenanceOff(hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID {
		hub.mu.Unlock()
		return nil
	}
	hm.open = true
	hm.inMaintenance = false
	delete(hub.merchantByChar, p.Char.ID)
	boxPkt := updateHiredMerchantBoxPacket(hm)
	hub.mu.Unlock()

	s.send(hiredMerchantOwnerMaintenanceLeavePacket())
	s.broadcastOnMap(boxPkt)
	return nil
}

func (s *session) piHandleMerchantClose(ctx context.Context, hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	hm := hub.merchantByOwner[p.Char.ID]
	if hm == nil {
		hub.mu.Unlock()
		return nil
	}
	delete(hub.hiredMerchants, hm.objID)
	delete(hub.merchantByOwner, p.Char.ID)
	delete(hub.merchantByChar, p.Char.ID)
	var visitors []*member
	for i, v := range hm.visitors {
		if v != nil {
			delete(hub.merchantByChar, v.charID)
			visitors = append(visitors, v.member)
			hm.visitors[i] = nil
		}
	}
	leftItems := slices.Clone(hm.items)
	mesos := hm.merchantMesos
	hm.items = nil
	hm.merchantMesos = 0
	hub.mu.Unlock()

	// Return items that fit; leave anything that doesn't fit in Fredrick storage.
	var remaining []merchantItemRow
	for _, si := range leftItems {
		if si.bundles <= 0 {
			continue
		}
		ret := cloneItem(si.item)
		_ = ret.SetQuantity(si.bundles * si.perBundle)
		if !s.givePlayerItem(ret) {
			remaining = append(remaining, merchantItemRow{Item: cloneItem(si.item), Bundles: si.bundles})
		}
	}
	if mesos > 0 {
		s.playerGainMeso(mesos, false)
	}
	p.Char.HasMerchant = false
	p.Char.MerchantMesos = 0
	p.unsaved = true
	if len(remaining) == 0 {
		_ = hub.store.ClearMerchantStorage(ctx, p.Char.ID)
	} else {
		_ = hub.store.SetHasMerchant(ctx, p.Char.ID, false)
		_ = hub.store.SetMerchantMesos(ctx, p.Char.ID, 0)
		_ = hub.store.SaveMerchantItems(ctx, p.Char.ID, remaining)
	}
	for _, v := range visitors {
		v.send(leaveHiredMerchantPacket(0, 17))
	}
	s.send(hiredMerchantOwnerLeavePacket())
	s.broadcastOnMap(removeHiredMerchantBoxPacket(p.Char.ID))
	return nil
}

func (s *session) piHandleMerchantViewVisitors(hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID {
		hub.mu.Unlock()
		return nil
	}
	list := slices.Clone(hm.pastVisitors)
	hub.mu.Unlock()
	s.send(viewMerchantVisitorHistoryPacket(list))
	return nil
}

func (s *session) piHandleMerchantViewBlacklist(hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID {
		hub.mu.Unlock()
		return nil
	}
	names := make([]string, 0, len(hm.blacklist))
	for n := range hm.blacklist {
		names = append(names, n)
	}
	sort.Strings(names)
	hub.mu.Unlock()
	s.send(viewMerchantBlacklistPacket(names))
	return nil
}

func (s *session) piHandleMerchantAddBlacklist(hub *economyHub, r *packet.Reader) error {
	p := s.player
	name := strings.ToLower(strings.TrimSpace(r.ReadLengthPrefixedString()))
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm != nil && hm.ownerID == p.Char.ID && name != "" {
		hm.blacklist[name] = true
	}
	hub.mu.Unlock()
	return nil
}

func (s *session) piHandleMerchantRemoveBlacklist(hub *economyHub, r *packet.Reader) error {
	p := s.player
	name := strings.ToLower(strings.TrimSpace(r.ReadLengthPrefixedString()))
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm != nil && hm.ownerID == p.Char.ID {
		delete(hm.blacklist, name)
	}
	hub.mu.Unlock()
	return nil
}

func merchantRowsLocked(hm *hiredMerchant) []merchantItemRow {
	rows := make([]merchantItemRow, 0, len(hm.items))
	for _, si := range hm.items {
		if si.bundles > 0 {
			rows = append(rows, merchantItemRow{Item: cloneItem(si.item), Bundles: si.bundles})
		}
	}
	return rows
}

func shopRecipientsLocked(shop *playerShop, exceptCharID int32) []*member {
	var out []*member
	if shop.ownerMember != nil && shop.ownerID != exceptCharID {
		out = append(out, shop.ownerMember)
	}
	for _, v := range shop.visitors {
		if v != nil && v.charID != exceptCharID {
			out = append(out, v.member)
		}
	}
	return out
}

func merchantRecipientsLocked(hm *hiredMerchant, exceptCharID int32) []*member {
	var out []*member
	if hm.ownerMember != nil && hm.inMaintenance && hm.ownerID != exceptCharID {
		out = append(out, hm.ownerMember)
	}
	for _, v := range hm.visitors {
		if v != nil && v.charID != exceptCharID {
			out = append(out, v.member)
		}
	}
	return out
}

// --- MiniGame (Omok & MatchCard) Skeleton State Machine ---

func (s *session) piHandleMiniGame(hub *economyHub, action byte, r *packet.Reader) error {
	p := s.player
	hub.mu.Lock()
	g := hub.miniGameByChar[p.Char.ID]
	if g == nil {
		hub.mu.Unlock()
		return nil
	}
	isOwner := g.ownerID == p.Char.ID
	owner, vis := g.ownerMember, g.visitorMember

	switch action {
	case piReady:
		if !isOwner {
			g.visitorReady = true
			pkt := miniGameReadyPacket(true)
			hub.mu.Unlock()
			owner.send(pkt)
			if vis != nil {
				vis.send(pkt)
			}
			return nil
		}
	case piUnReady:
		if !isOwner {
			g.visitorReady = false
			pkt := miniGameReadyPacket(false)
			hub.mu.Unlock()
			owner.send(pkt)
			if vis != nil {
				vis.send(pkt)
			}
			return nil
		}
	case piStart:
		if isOwner && vis != nil && g.visitorReady {
			g.started = true
			g.turn = g.loser
			g.board = [15][15]byte{}
			g.moves = nil
			var pkt *packet.Writer
			if g.isOmok {
				pkt = miniGameStartOmokPacket(g.loser)
			} else {
				var pairs int
				switch g.pieceType {
				case 1:
					pairs = 10
				case 2:
					pairs = 15
				default:
					pairs = 6
				}
				g.matchesLeft = pairs
				g.ownerPairs, g.visitPairs = 0, 0
				g.firstCard = -1
				g.cards = make([]int32, pairs*2)
				for i := 0; i < pairs; i++ {
					g.cards[2*i] = int32(i)
					g.cards[2*i+1] = int32(i)
				}
				pkt = miniGameStartMatchCardPacket(g)
			}
			hub.mu.Unlock()
			owner.send(pkt)
			vis.send(pkt)
			return nil
		}
	case piSkip:
		if g.started {
			g.turn = 1 - g.turn
			pkt := miniGameSkipPacket(isOwner)
			hub.mu.Unlock()
			owner.send(pkt)
			if vis != nil {
				vis.send(pkt)
			}
			return nil
		}
	case piMoveOmok:
		if g.isOmok && g.started && vis != nil {
			x := int(r.ReadInt())
			y := int(r.ReadInt())
			piece := r.ReadUnsignedByte()
			side := 0
			if !isOwner {
				side = 1
			}
			if x >= 0 && x < 15 && y >= 0 && y < 15 && g.board[x][y] == 0 && g.turn == side {
				stone := byte(side + 1)
				g.board[x][y] = stone
				g.moves = append(g.moves, [3]int{x, y, side})
				movePkt := miniGameMoveOmokPacket(x, y, piece)
				won := checkOmokWin(&g.board, x, y, stone)
				var winPkt *packet.Writer
				if won {
					g.started = false
					if isOwner {
						g.ownerRecord.Wins++
						g.visitorRecord.Losses++
						g.loser = 1
						winPkt = miniGameResultPacket(g, 0, 1, 0)
					} else {
						g.ownerRecord.Losses++
						g.visitorRecord.Wins++
						g.loser = 0
						winPkt = miniGameResultPacket(g, 0, 2, 0)
					}
				} else {
					g.turn = 1 - g.turn
				}
				hub.mu.Unlock()
				owner.send(movePkt)
				vis.send(movePkt)
				if winPkt != nil {
					owner.send(winPkt)
					vis.send(winPkt)
				}
				return nil
			}
		}
	case piSelectCard:
		if !g.isOmok && g.started && vis != nil {
			turn := int(r.ReadUnsignedByte())
			slot := int(r.ReadUnsignedByte())
			if slot >= 0 && slot < len(g.cards) {
				if turn == 1 {
					g.firstCard = slot
					pkt := matchCardSelectPacket(1, slot, 0, 0)
					hub.mu.Unlock()
					owner.send(pkt)
					vis.send(pkt)
					return nil
				}
				first := g.firstCard
				g.firstCard = -1
				if first >= 0 && first < len(g.cards) && first != slot {
					matched := g.cards[first] == g.cards[slot]
					var typ int
					if matched {
						if isOwner {
							typ = 2
							g.ownerPairs++
						} else {
							typ = 3
							g.visitPairs++
						}
						g.matchesLeft--
					} else {
						if isOwner {
							typ = 0
						} else {
							typ = 1
						}
						g.turn = 1 - g.turn
					}
					pkt := matchCardSelectPacket(0, slot, first, typ)
					var resPkt *packet.Writer
					if g.matchesLeft <= 0 {
						g.started = false
						if g.ownerPairs > g.visitPairs {
							g.ownerRecord.Wins++
							g.visitorRecord.Losses++
							resPkt = miniGameResultPacket(g, 0, 1, 0)
						} else if g.visitPairs > g.ownerPairs {
							g.ownerRecord.Losses++
							g.visitorRecord.Wins++
							resPkt = miniGameResultPacket(g, 0, 2, 0)
						} else {
							g.ownerRecord.Ties++
							g.visitorRecord.Ties++
							resPkt = miniGameResultPacket(g, 1, 3, 0)
						}
					}
					hub.mu.Unlock()
					owner.send(pkt)
					vis.send(pkt)
					if resPkt != nil {
						owner.send(resPkt)
						vis.send(resPkt)
					}
					return nil
				}
			}
		}
	case piRequestTie:
		if g.started && vis != nil {
			target := vis
			if !isOwner {
				target = owner
			}
			hub.mu.Unlock()
			target.send(miniGameSimplePacket(piRequestTie))
			return nil
		}
	case piAnswerTie:
		if g.started && vis != nil {
			accepted := r.ReadUnsignedByte() != 0
			if accepted {
				g.started = false
				g.ownerRecord.Ties++
				g.visitorRecord.Ties++
				resPkt := miniGameResultPacket(g, 1, 3, 0)
				hub.mu.Unlock()
				owner.send(resPkt)
				vis.send(resPkt)
				return nil
			}
			target := vis
			if !isOwner {
				target = owner
			}
			hub.mu.Unlock()
			target.send(miniGameSimplePacket(piAnswerTie))
			return nil
		}
	case piGiveUp:
		if g.started && vis != nil {
			g.started = false
			var resPkt *packet.Writer
			if isOwner {
				g.ownerRecord.Losses++
				g.visitorRecord.Wins++
				resPkt = miniGameResultPacket(g, 0, 2, 1)
			} else {
				g.ownerRecord.Wins++
				g.visitorRecord.Losses++
				resPkt = miniGameResultPacket(g, 0, 1, 1)
			}
			hub.mu.Unlock()
			owner.send(resPkt)
			vis.send(resPkt)
			return nil
		}
	case piRequestRetreat:
		if g.isOmok && g.started && vis != nil {
			target := vis
			if !isOwner {
				target = owner
			}
			hub.mu.Unlock()
			target.send(miniGameSimplePacket(piRequestRetreat))
			return nil
		}
	case piAnswerRetreat:
		if g.isOmok && g.started && vis != nil {
			accepted := r.ReadUnsignedByte() != 0
			count := 0
			if accepted && len(g.moves) > 0 {
				last := g.moves[len(g.moves)-1]
				g.board[last[0]][last[1]] = 0
				g.moves = g.moves[:len(g.moves)-1]
				g.turn = last[2]
				count = 1
			}
			pkt := miniGameRetreatResultPacket(accepted, count, g.turn)
			hub.mu.Unlock()
			owner.send(pkt)
			vis.send(pkt)
			return nil
		}
	case piExpel:
		if isOwner && vis != nil && !g.started {
			delete(hub.miniGameByChar, g.visitorID)
			g.visitorID = 0
			g.visitorName = ""
			g.visitorMember = nil
			g.visitorLook = nil
			g.visitorReady = false
			boxPkt := miniGameBoxPacket(g, 1)
			hub.mu.Unlock()
			vis.send(miniGameClosePacket(true, 5))
			owner.send(miniGameRemoveVisitorPacket())
			s.broadcastOnMap(boxPkt)
			return nil
		}
	}
	hub.mu.Unlock()
	return nil
}

func checkOmokWin(board *[15][15]byte, x, y int, stone byte) bool {
	dirs := [4][2]int{{1, 0}, {0, 1}, {1, 1}, {1, -1}}
	for _, d := range dirs {
		count := 1
		for _, sign := range [2]int{1, -1} {
			nx, ny := x+d[0]*sign, y+d[1]*sign
			for nx >= 0 && nx < 15 && ny >= 0 && ny < 15 && board[nx][ny] == stone {
				count++
				nx += d[0] * sign
				ny += d[1] * sign
			}
		}
		if count >= 5 {
			return true
		}
	}
	return false
}

func (s *session) broadcastOnMap(w *packet.Writer) {
	s.send(w)
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.othersOnMap(s.player, func(o *member, _ *view) { o.send(w) })
}

// =============================================================================
// Subsystem 2: Hired Merchant Request (0x3F) & Fredrick (0x40)
// =============================================================================

// handleHiredMerchantRequest handles Recv_HIRED_MERCHANT_REQUEST (0x3F).
// Port of net/server/channel/handlers/HiredMerchantRequest.java.
func (s *session) handleHiredMerchantRequest(ctx context.Context) error {
	p := s.player
	hub := economyOf(s.srv)

	hub.mu.Lock()
	nearOther := !hub.checkShopProximityLocked(p.Map.ID(), p.Position)
	hasOpen := hub.merchantByOwner[p.Char.ID] != nil
	hub.mu.Unlock()
	if nearOther {
		s.send(miniRoomErrorPacket(13))
		return nil
	}
	if !isFreeMarketRoom(p.Map.ID()) {
		s.send(chat.ServerNotice(1, "You cannot open your hired merchant here."))
		return nil
	}
	if p.Char.HasMerchant || hasOpen {
		s.send(chat.ServerNotice(1, "You already have a store open."))
		return nil
	}
	items, err := hub.store.LoadMerchantItems(ctx, p.Char.ID)
	if err != nil {
		return err
	}
	mesos, err := hub.store.LoadMerchantMesos(ctx, p.Char.ID)
	if err != nil {
		return err
	}
	if len(items) == 0 && mesos == 0 {
		s.send(hiredMerchantBoxPacket())
	} else {
		s.send(retrieveFirstMessagePacket())
	}
	return nil
}

// handleFredrickAction handles Recv_FREDRICK_ACTION (0x40).
// Port of net/server/channel/handlers/FredrickHandler.java and FredrickProcessor.java.
func (s *session) handleFredrickAction(ctx context.Context, r *packet.Reader) error {
	p := s.player
	hub := economyOf(s.srv)
	op := r.ReadUnsignedByte()

	switch op {
	case 0x1A: // Retrieve items & mesos from Fredrick
		items, err := hub.store.LoadMerchantItems(ctx, p.Char.ID)
		if err != nil {
			return err
		}
		mesos, err := hub.store.LoadMerchantMesos(ctx, p.Char.ID)
		if err != nil {
			return err
		}
		if int64(p.Char.Meso)+int64(mesos) > math.MaxInt32 {
			s.send(fredrickMessagePacket(0x1F)) // too many mesos
			return nil
		}
		expanded := make([]*character.Item, 0, len(items))
		for _, row := range items {
			cp := cloneItem(row.Item)
			if row.Bundles > 1 && cp.Equip == nil {
				_ = cp.SetQuantity(min(int16(math.MaxInt16), cp.Quantity*row.Bundles))
			}
			expanded = append(expanded, cp)
		}
		if !s.canPlayerHoldItems(expanded) {
			s.send(fredrickMessagePacket(0x22)) // inventory full
			return nil
		}
		for _, it := range expanded {
			s.givePlayerItem(it)
		}
		if mesos > 0 {
			s.playerGainMeso(mesos, false)
		}
		p.Char.MerchantMesos = 0
		p.Char.HasMerchant = false
		p.unsaved = true
		if err := hub.store.ClearMerchantStorage(ctx, p.Char.ID); err != nil {
			return err
		}
		s.send(fredrickMessagePacket(0x1E)) // retrieved all items
	case 0x1C: // Exit
	}
	return nil
}

// =============================================================================
// Subsystem 3: Cash Shop (0x28, 0xE4, 0xE5) & Coupons (0xE6)
// =============================================================================

type cashCatalogEntry struct {
	SN     int32
	ItemID int32
	Count  int16
	Price  int32
	Period int32 // days; 0 = permanent
	OnSale bool
}

type cashCatalog struct {
	items    map[int32]cashCatalogEntry
	packages map[int32][]int32 // package itemID -> component SNs
}

type cashShopState struct {
	store    character.ItemStore
	locker   []*character.Item
	wishlist []int32
}

func (hub *economyHub) getCatalog(srv *Server) *cashCatalog {
	hub.catalogOnce.Do(func() {
		cat := &cashCatalog{
			items:    make(map[int32]cashCatalogEntry),
			packages: make(map[int32][]int32),
		}
		if srv.data != nil {
			if a, ok := srv.data.(*Assets); ok && a != nil && a.character != nil {
				// Assets opens sibling folders below ASSETS_PATH; attempt to read Etc/Commodity.img
				// and Etc/CashPackage.img if present on disk.
				if etcDir := findEtcDir(a); etcDir != "" {
					if etc, err := data.NewProvider(etcDir); err == nil {
						loadCashCatalogFromEtc(cat, etc)
					}
				}
			}
		}
		hub.catalog = cat
	})
	return hub.catalog
}

func findEtcDir(a *Assets) string {
	// Derive ASSETS_PATH from character provider's root name if possible; fallback empty.
	_ = a
	for _, cand := range []string{"Etc", "wz/Etc", "../Etc"} {
		if _, err := data.NewProvider(cand); err == nil {
			return cand
		}
	}
	return ""
}

func loadCashCatalogFromEtc(cat *cashCatalog, etc *data.Provider) {
	if n, err := etc.GetData("Commodity.img"); err == nil && n != nil {
		for _, c := range n.Children() {
			sn := int32(data.GetIntPathDefault("SN", c, 0))
			if sn == 0 {
				continue
			}
			cat.items[sn] = cashCatalogEntry{
				SN:     sn,
				ItemID: int32(data.GetIntPathDefault("ItemId", c, 0)),
				Count:  int16(max(1, data.GetIntPathDefault("Count", c, 1))),
				Price:  int32(data.GetIntPathDefault("Price", c, 0)),
				Period: int32(data.GetIntPathDefault("Period", c, 0)),
				OnSale: data.GetIntPathDefault("OnSale", c, 0) == 1,
			}
		}
	}
	if n, err := etc.GetData("CashPackage.img"); err == nil && n != nil {
		for _, pkg := range n.Children() {
			pkgID, err := strconv.Atoi(pkg.Name())
			if err != nil {
				continue
			}
			snNode := pkg.ChildByPath("SN")
			if snNode == nil {
				continue
			}
			var sns []int32
			for _, child := range snNode.Children() {
				if v := int32(data.GetIntConvert(child, 0)); v != 0 {
					sns = append(sns, v)
				}
			}
			cat.packages[int32(pkgID)] = sns
		}
	}
}

func makeCashShopItem(entry cashCatalogEntry, now time.Time, giftFrom string) *character.Item {
	var it *character.Item
	if character.ItemInventoryType(entry.ItemID) == character.InventoryEquip {
		it = character.NewEquip(entry.ItemID, 0, 0)
	} else {
		it = character.NewItem(entry.ItemID, 0, max(1, entry.Count))
	}
	it.SN = entry.SN
	it.GiftFrom = giftFrom
	_ = it.CashID()
	if entry.Period > 0 && !character.IsPermanentItem(entry.ItemID) {
		it.SetExpiration(now.UnixMilli() + int64(entry.Period)*24*60*60*1000)
	} else {
		it.SetExpiration(-1)
	}
	return it
}

// handleEnterCashShop handles Recv_ENTER_CASHSHOP (0x28).
// Port of net/server/channel/handlers/EnterCashShopHandler.java.
func (s *session) handleEnterCashShop(ctx context.Context) error {
	p := s.player
	hub := economyOf(s.srv)

	p.chat.inCashShop = true
	s.srv.publish(p)
	s.srv.mu.Lock()
	s.srv.othersOnMap(p, func(o *member, _ *view) { o.send(removePlayer(p.Char.ID)) })
	s.srv.mu.Unlock()

	acct, err := hub.store.AccountEconomy(ctx, p.Char.AccountID)
	if err != nil {
		return err
	}
	csStore := cashStoreForJob(p.Char.Job)
	locker, err := hub.store.LoadCashLocker(ctx, csStore, p.Char.AccountID)
	if err != nil {
		return err
	}
	gifts, err := hub.store.LoadAndConsumeGifts(ctx, p.Char.ID)
	if err != nil {
		return err
	}
	cat := hub.getCatalog(s.srv)
	for i := range gifts {
		if entry, ok := cat.items[gifts[i].SN]; ok {
			gifts[i].Item = makeCashShopItem(entry, s.srv.now(), gifts[i].FromName)
		} else {
			it := character.NewItem(5000000, 0, 1)
			it.SN = gifts[i].SN
			it.GiftFrom = gifts[i].FromName
			gifts[i].Item = it
		}
		if gifts[i].RingID > -1 && gifts[i].Item.Equip != nil {
			gifts[i].Item.Equip.RingID = gifts[i].RingID
		}
	}
	wishlist, err := hub.store.LoadWishlist(ctx, p.Char.ID)
	if err != nil {
		return err
	}
	specials, _ := hub.store.LoadSpecialCashItems(ctx)

	hub.mu.Lock()
	hub.cashShop[p.Char.ID] = &cashShopState{
		store:    csStore,
		locker:   locker,
		wishlist: wishlist,
	}
	hub.mu.Unlock()

	s.send(s.srv.openCashShopPacket(p, acct.Name, specials, false))
	s.send(showCashInventoryPacket(locker, p.Char.AccountID, 4, acct.CharSlots))
	s.send(showGiftsPacket(gifts))
	s.send(showWishListPacket(wishlist, false))
	s.send(showCashPacket(acct.NXCredit, acct.MaplePoint, acct.NXPrepaid))
	return nil
}

// handleCheckCash handles Recv_CHECK_CASH (0xE4).
// Port of net/server/channel/handlers/TouchingCashShopHandler.java.
func (s *session) handleCheckCash(ctx context.Context) error {
	hub := economyOf(s.srv)
	acct, err := hub.store.AccountEconomy(ctx, s.player.Char.AccountID)
	if err != nil {
		return err
	}
	s.send(showCashPacket(acct.NXCredit, acct.MaplePoint, acct.NXPrepaid))
	return nil
}

// handleCashOperation handles Recv_CASHSHOP_OPERATION (0xE5).
// Port of net/server/channel/handlers/CashOperationHandler.java.
func (s *session) handleCashOperation(ctx context.Context, r *packet.Reader) error {
	p := s.player
	hub := economyOf(s.srv)
	cat := hub.getCatalog(s.srv)
	action := r.ReadUnsignedByte()

	hub.mu.Lock()
	st := hub.cashShop[p.Char.ID]
	if st == nil {
		st = &cashShopState{store: cashStoreForJob(p.Char.Job)}
		hub.cashShop[p.Char.ID] = st
	}
	hub.mu.Unlock()

	sendCash := func() {
		if acct, err := hub.store.AccountEconomy(ctx, p.Char.AccountID); err == nil {
			s.send(showCashPacket(acct.NXCredit, acct.MaplePoint, acct.NXPrepaid))
		}
	}

	switch action {
	case csOpBuy: // 0x03: buy single item
		r.Skip(1)
		cashType := int(r.ReadInt())
		sn := r.ReadInt()
		entry, ok := cat.items[sn]
		if !ok || !entry.OnSale || entry.Price < 0 {
			s.send(showCashShopMessagePacket(0x00))
			sendCash()
			return nil
		}
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashType, entry.Price)
		if err != nil {
			return err
		}
		if !paid {
			s.send(showCashShopMessagePacket(csErrNoCash))
			sendCash()
			return nil
		}
		it := makeCashShopItem(entry, s.srv.now(), "")
		hub.mu.Lock()
		st.locker = append(st.locker, it)
		snapshot := slices.Clone(st.locker)
		hub.mu.Unlock()
		if err := hub.store.SaveCashLocker(ctx, st.store, p.Char.AccountID, snapshot); err != nil {
			return err
		}
		s.send(showBoughtCashItemPacket(it, p.Char.AccountID))
		sendCash()

	case csOpBuyPackage: // 0x1E: buy cash package
		r.Skip(1)
		cashType := int(r.ReadInt())
		sn := r.ReadInt()
		entry, ok := cat.items[sn]
		if !ok || !entry.OnSale || entry.Price < 0 {
			s.send(showCashShopMessagePacket(0x00))
			sendCash()
			return nil
		}
		partSNs := cat.packages[entry.ItemID]
		if len(partSNs) == 0 {
			s.send(showCashShopMessagePacket(0x00))
			sendCash()
			return nil
		}
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashType, entry.Price)
		if err != nil {
			return err
		}
		if !paid {
			s.send(showCashShopMessagePacket(csErrNoCash))
			sendCash()
			return nil
		}
		now := s.srv.now()
		bought := make([]*character.Item, 0, len(partSNs))
		for _, psn := range partSNs {
			pe, ok := cat.items[psn]
			if !ok {
				continue
			}
			bought = append(bought, makeCashShopItem(pe, now, ""))
		}
		hub.mu.Lock()
		st.locker = append(st.locker, bought...)
		snapshot := slices.Clone(st.locker)
		hub.mu.Unlock()
		if err := hub.store.SaveCashLocker(ctx, st.store, p.Char.AccountID, snapshot); err != nil {
			return err
		}
		s.send(showBoughtCashPackagePacket(bought, p.Char.AccountID))
		sendCash()

	case csOpGift: // 0x04: gift item to another player
		bday := r.ReadInt()
		sn := r.ReadInt()
		recipient := r.ReadLengthPrefixedString()
		message := r.ReadLengthPrefixedString()

		acct, err := hub.store.AccountEconomy(ctx, p.Char.AccountID)
		if err != nil {
			return err
		}
		if parseBirthdayYYYYMMDD(acct.Birthday) != bday {
			s.send(showGiftFailedPacket(csErrBadBirthday))
			return nil
		}
		recCID, recAccID, recJob, found, err := hub.store.CharInfoByName(ctx, recipient)
		if err != nil {
			return err
		}
		if !found {
			s.send(showGiftFailedPacket(csErrBadRecipient))
			return nil
		}
		if recAccID == p.Char.AccountID {
			s.send(showGiftFailedPacket(csErrSelfGift))
			return nil
		}
		entry, ok := cat.items[sn]
		if !ok || !entry.OnSale || entry.Price < 0 {
			s.send(showGiftFailedPacket(0x00))
			return nil
		}
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashNXPrepaid, entry.Price)
		if err != nil {
			return err
		}
		if !paid {
			s.send(showCashShopMessagePacket(csErrNoCash))
			sendCash()
			return nil
		}
		giftItem := makeCashShopItem(entry, s.srv.now(), p.Char.Name)
		recStore := cashStoreForJob(recJob)
		recLocker, _ := hub.store.LoadCashLocker(ctx, recStore, recAccID)
		recLocker = append(recLocker, giftItem)
		if err := hub.store.SaveCashLocker(ctx, recStore, recAccID, recLocker); err != nil {
			return err
		}
		if err := hub.store.InsertGift(ctx, recCID, p.Char.Name, message, sn, -1); err != nil {
			return err
		}
		_ = hub.store.InsertNote(ctx, recipient, p.Char.Name, message, s.srv.now().UnixMilli(), 0)
		s.send(showGiftSucceedPacket(recipient, entry))
		sendCash()

	case csOpWishlist: // 0x05: update 10 wishlist slots
		sns := make([]int32, 0, 10)
		for i := 0; i < 10 && r.Available() >= 4; i++ {
			if sn := r.ReadInt(); sn != 0 {
				sns = append(sns, sn)
			}
		}
		hub.mu.Lock()
		st.wishlist = sns
		hub.mu.Unlock()
		if err := hub.store.SaveWishlist(ctx, p.Char.ID, sns); err != nil {
			return err
		}
		s.send(showWishListPacket(sns, true))
		sendCash()

	case csOpExpandSlots: // 0x06: expand inventory tab slots (+4 or +8, max 96)
		r.Skip(1)
		cashType := int(r.ReadInt())
		mode := r.ReadUnsignedByte()
		var invType character.InventoryType
		var addSlots int8 = 4
		var cost int32 = 4000
		if mode == 0 {
			t, ok := character.InventoryTypeByID(int8(r.ReadUnsignedByte()))
			if !ok {
				sendCash()
				return nil
			}
			invType = t
		} else {
			sn := r.ReadInt()
			if entry, ok := cat.items[sn]; ok {
				cost = entry.Price
				switch entry.ItemID {
				case 9110000:
					invType = character.InventoryEquip
				case 9110001:
					invType = character.InventoryEquip
					addSlots = 8
				case 9110002:
					invType = character.InventoryUse
				case 9110003:
					invType = character.InventoryUse
					addSlots = 8
				case 9110004:
					invType = character.InventorySetup
				case 9110005:
					invType = character.InventorySetup
					addSlots = 8
				case 9110006:
					invType = character.InventoryEtc
				case 9110007:
					invType = character.InventoryEtc
					addSlots = 8
				default:
					invType = character.InventoryEquip
				}
			} else {
				sendCash()
				return nil
			}
		}
		inv := p.Char.Inventory(invType)
		if inv == nil || inv.SlotLimit() >= 96 {
			s.send(showCashShopMessagePacket(0x00))
			sendCash()
			return nil
		}
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashType, cost)
		if err != nil {
			return err
		}
		if !paid {
			s.send(showCashShopMessagePacket(csErrNoCash))
			sendCash()
			return nil
		}
		newLimit := min(96, int(inv.SlotLimit())+int(addSlots))
		inv.SetSlotLimit(newLimit)
		p.unsaved = true
		s.send(showBoughtInventorySlotsPacket(invType, int16(newLimit)))
		sendCash()

	case csOpTakeFromCS: // 0x0D: move item from CS locker into character inventory
		uniqueID := r.ReadLong()
		hub.mu.Lock()
		idx := slices.IndexFunc(st.locker, func(it *character.Item) bool { return itemUniqueID(it) == uniqueID })
		if idx < 0 {
			hub.mu.Unlock()
			sendCash()
			return nil
		}
		it := st.locker[idx]
		if !s.canPlayerHoldItems([]*character.Item{it}) {
			hub.mu.Unlock()
			s.send(showCashShopMessagePacket(csErrInvFull))
			sendCash()
			return nil
		}
		st.locker = slices.Delete(st.locker, idx, idx+1)
		snapshot := slices.Clone(st.locker)
		hub.mu.Unlock()

		inv := p.Char.Inventory(it.InventoryType())
		slot := inv.NextFreeSlot()
		it.Position = slot
		inv.AddItem(it)
		p.unsaved = true
		if err := hub.store.SaveCashLocker(ctx, st.store, p.Char.AccountID, snapshot); err != nil {
			return err
		}
		s.send(s.srv.takeFromCashInventoryPacket(p, it))
		sendCash()

	case csOpPutIntoCS: // 0x0E: move item from character inventory into CS locker
		uniqueID := r.ReadLong()
		invType, ok := character.InventoryTypeByID(int8(r.ReadUnsignedByte()))
		if !ok {
			sendCash()
			return nil
		}
		inv := p.Char.Inventory(invType)
		if inv == nil {
			sendCash()
			return nil
		}
		var found *character.Item
		for _, it := range inv.Items() {
			if itemUniqueID(it) == uniqueID {
				found = it
				break
			}
		}
		if found == nil {
			sendCash()
			return nil
		}
		inv.RemoveSlot(found.Position)
		p.unsaved = true
		hub.mu.Lock()
		st.locker = append(st.locker, found)
		snapshot := slices.Clone(st.locker)
		hub.mu.Unlock()
		if err := hub.store.SaveCashLocker(ctx, st.store, p.Char.AccountID, snapshot); err != nil {
			return err
		}
		s.send(putIntoCashInventoryPacket(found, p.Char.AccountID))
		sendCash()

	default:
		sendCash()
	}
	return nil
}

func itemUniqueID(it *character.Item) int64 {
	if it.PetID > -1 {
		return int64(it.PetID)
	}
	if it.Equip != nil && it.Equip.RingID > -1 {
		return int64(it.Equip.RingID)
	}
	return int64(it.CashID())
}

// handleCouponCode handles Recv_COUPON_CODE (0xE6).
// Port of net/server/channel/handlers/CouponCodeHandler.java.
func (s *session) handleCouponCode(ctx context.Context, r *packet.Reader) error {
	p := s.player
	hub := economyOf(s.srv)
	r.Skip(2)
	code := strings.ToUpper(strings.TrimSpace(r.ReadLengthPrefixedString()))

	sendCash := func() {
		if acct, err := hub.store.AccountEconomy(ctx, p.Char.AccountID); err == nil {
			s.send(showCashPacket(acct.NXCredit, acct.MaplePoint, acct.NXPrepaid))
		}
	}

	hub.mu.Lock()
	fails := hub.failedCoupons[p.Char.ID]
	hub.mu.Unlock()
	if fails >= 3 {
		s.send(showCashShopMessagePacket(csErrThreeWrongCoupon))
		sendCash()
		return nil
	}

	codeID, retriever, expiration, found, err := hub.store.LookupCoupon(ctx, code)
	if err != nil {
		return err
	}
	if !found {
		hub.mu.Lock()
		hub.failedCoupons[p.Char.ID]++
		fails = hub.failedCoupons[p.Char.ID]
		hub.mu.Unlock()
		if fails >= 3 {
			s.send(showCashShopMessagePacket(csErrThreeWrongCoupon))
		} else {
			s.send(showCashShopMessagePacket(csErrWrongCoupon))
		}
		sendCash()
		return nil
	}
	if retriever.Valid {
		s.send(showCashShopMessagePacket(csErrUsedCoupon))
		sendCash()
		return nil
	}
	if expiration > 0 && expiration < s.srv.now().UnixMilli() {
		s.send(showCashShopMessagePacket(csErrExpiredCoupon))
		sendCash()
		return nil
	}

	rewards, err := hub.store.LoadCouponItems(ctx, codeID)
	if err != nil {
		return err
	}
	// Pre-check inventory space for regular items.
	var regularCheck []*character.Item
	for _, rw := range rewards {
		if rw.Type >= 5 && !s.srv.isCash(rw.ItemID) {
			regularCheck = append(regularCheck, character.NewItem(rw.ItemID, 0, int16(min(rw.Quantity, math.MaxInt16))))
		}
	}
	if !s.canPlayerHoldItems(regularCheck) {
		s.send(showCashShopMessagePacket(csErrInvFull))
		sendCash()
		return nil
	}

	claimed, err := hub.store.ClaimCoupon(ctx, codeID, p.Char.Name)
	if err != nil {
		return err
	}
	if !claimed {
		s.send(showCashShopMessagePacket(csErrUsedCoupon))
		sendCash()
		return nil
	}
	hub.mu.Lock()
	hub.failedCoupons[p.Char.ID] = 0
	st := hub.cashShop[p.Char.ID]
	if st == nil {
		st = &cashShopState{store: cashStoreForJob(p.Char.Job)}
		hub.cashShop[p.Char.ID] = st
	}
	hub.mu.Unlock()

	var (
		mesos       int32
		maplePoints int32
		nxCredit    int32
		nxPrepaid   int32
		cashItems   []*character.Item
		regItems    [][2]int32 // [qty, itemID]
	)
	for _, rw := range rewards {
		switch rw.Type {
		case 0: // mesos
			s.playerGainMeso(rw.Quantity, false)
			mesos += rw.Quantity
		case 1: // maplePoint
			_ = hub.store.ModifyCash(ctx, p.Char.AccountID, cashMaplePoint, rw.Quantity)
			maplePoints += rw.Quantity
		case 2: // nxPrepaid
			_ = hub.store.ModifyCash(ctx, p.Char.AccountID, cashNXPrepaid, rw.Quantity)
			nxPrepaid += rw.Quantity
		case 3: // nxCredit + nxPrepaid/5000
			_ = hub.store.ModifyCash(ctx, p.Char.AccountID, cashNXCredit, rw.Quantity)
			nxCredit += rw.Quantity
			if bonus := rw.Quantity / 5000; bonus > 0 {
				_ = hub.store.ModifyCash(ctx, p.Char.AccountID, cashNXPrepaid, bonus)
				nxPrepaid += bonus
			}
		case 4: // nxCredit
			_ = hub.store.ModifyCash(ctx, p.Char.AccountID, cashNXCredit, rw.Quantity)
			nxCredit += rw.Quantity
		default: // item
			qty := int16(min(max(1, rw.Quantity), math.MaxInt16))
			if s.srv.isCash(rw.ItemID) {
				var it *character.Item
				if character.ItemInventoryType(rw.ItemID) == character.InventoryEquip {
					it = character.NewEquip(rw.ItemID, 0, 0)
				} else {
					it = character.NewItem(rw.ItemID, 0, qty)
				}
				_ = it.CashID()
				cashItems = append(cashItems, it)
			} else {
				var it *character.Item
				if character.ItemInventoryType(rw.ItemID) == character.InventoryEquip {
					it = character.NewEquip(rw.ItemID, 0, 0)
				} else {
					it = character.NewItem(rw.ItemID, 0, qty)
				}
				s.givePlayerItem(it)
				regItems = append(regItems, [2]int32{int32(qty), rw.ItemID})
			}
		}
	}
	if len(cashItems) > 0 {
		hub.mu.Lock()
		st.locker = append(st.locker, cashItems...)
		snapshot := slices.Clone(st.locker)
		hub.mu.Unlock()
		_ = hub.store.SaveCashLocker(ctx, st.store, p.Char.AccountID, snapshot)
	}
	if nxCredit > 0 || nxPrepaid > 0 {
		s.send(showBoughtQuestItemPacket(5021013))
	}
	if maplePoints > 0 || mesos > 0 || len(cashItems) > 0 || len(regItems) > 0 {
		s.send(showCouponRedeemedItemsPacket(p.Char.AccountID, maplePoints, mesos, cashItems, regItems))
	}
	sendCash()
	return nil
}

// =============================================================================
// Subsystem 4: Maple Trade System / MTS (0x9C, 0xFB, 0xFC, 0xFD)
// =============================================================================

// handleEnterMTS handles Recv_ENTER_MTS (0x9C).
// Port of net/server/channel/handlers/EnterMTSHandler.java.
func (s *session) handleEnterMTS(ctx context.Context) error {
	p := s.player
	hub := economyOf(s.srv)

	if p.Char.Level < 10 {
		s.send(chat.ServerNotice(1, "You must be at least level 10 to enter the Maple Trade System."))
		s.send(chat.EnableActions())
		return nil
	}

	p.chat.inCashShop = true
	s.srv.publish(p)
	s.srv.mu.Lock()
	s.srv.othersOnMap(p, func(o *member, _ *view) { o.send(removePlayer(p.Char.ID)) })
	s.srv.mu.Unlock()

	hub.mtsMu.Lock()
	defer hub.mtsMu.Unlock()

	_ = hub.store.MTSSettle(ctx, s.srv.now().UnixMilli())

	acct, err := hub.store.AccountEconomy(ctx, p.Char.AccountID)
	if err != nil {
		return err
	}
	hub.mu.Lock()
	hub.inMTS[p.Char.ID] = true
	hub.mu.Unlock()

	page0, total, _ := hub.store.MTSList(ctx, mtsTabForSale, 0, 0, "", p.Char.ID, 0)
	pages := (total + mtsPageSize - 1) / mtsPageSize
	notSold, _ := hub.store.MTSNotYetSold(ctx, p.Char.ID)
	transfer, _ := hub.store.MTSTransferInv(ctx, p.Char.ID)

	s.send(s.srv.openCashShopPacket(p, acct.Name, nil, true))
	s.send(s.srv.sendMTSPacket(p, page0, mtsTabForSale, 0, 0, pages))
	s.send(s.srv.mtsNotYetSoldPacket(p, notSold))
	s.send(s.srv.mtsTransferInventoryPacket(p, transfer))
	s.send(showMTSCashPacket(acct.NXPrepaid, acct.MaplePoint))

	if listings, nx, ok, _ := hub.store.MTSPopNotice(ctx, p.Char.ID); ok && listings > 0 {
		s.send(mtsWantedListingOverPacket(nx, listings))
	}
	return nil
}

// handleMTSCharge handles Recv_MTS_CHARGE (0xFB).
// Port of net/server/channel/handlers/MTSChargeHandler.java.
func (s *session) handleMTSCharge() {
	s.send(packet.NewOpcodeWriter(opcodes.Send_MTS_CHARGE_RESULT))
}

// handleMTSCheckCash handles Recv_MTS_CHECK_CASH (0xFC).
// Port of net/server/channel/handlers/MTSCheckCashHandler.java.
func (s *session) handleMTSCheckCash(ctx context.Context) error {
	hub := economyOf(s.srv)
	acct, err := hub.store.AccountEconomy(ctx, s.player.Char.AccountID)
	if err != nil {
		return err
	}
	s.send(showMTSCashPacket(acct.NXPrepaid, acct.MaplePoint))
	return nil
}

// handleMTSOperation handles Recv_MTS_OPERATION (0xFD).
// Port of net/server/channel/handlers/MTSHandler.java.
func (s *session) handleMTSOperation(ctx context.Context, r *packet.Reader) error {
	p := s.player
	hub := economyOf(s.srv)

	hub.mtsMu.Lock()
	defer hub.mtsMu.Unlock()

	nowMs := s.srv.now().UnixMilli()
	_ = hub.store.MTSSettle(ctx, nowMs)

	refresh := func(tab, itemType, page, subMode int) {
		items, total, _ := hub.store.MTSList(ctx, tab, itemType, page, "", p.Char.ID, subMode)
		pages := (total + mtsPageSize - 1) / mtsPageSize
		notSold, _ := hub.store.MTSNotYetSold(ctx, p.Char.ID)
		transfer, _ := hub.store.MTSTransferInv(ctx, p.Char.ID)
		acct, _ := hub.store.AccountEconomy(ctx, p.Char.AccountID)
		s.send(s.srv.sendMTSPacket(p, items, tab, itemType, page, pages))
		s.send(s.srv.mtsNotYetSoldPacket(p, notSold))
		s.send(s.srv.mtsTransferInventoryPacket(p, transfer))
		s.send(showMTSCashPacket(acct.NXPrepaid, acct.MaplePoint))
	}

	op := r.ReadUnsignedByte()
	switch op {
	case 2, 18: // 2 = sell fixed-price, 18 = sell auction
		isAuction := op == 18
		invType, ok := character.InventoryTypeByID(int8(r.ReadInt()))
		if !ok {
			s.send(mtsResultCodePacket(0x1E, 0x4F))
			return nil
		}
		itemID := r.ReadInt()
		slot := r.ReadShort()
		quantity := int16(1)
		if r.Available() >= 2 {
			quantity = r.ReadShort()
		}
		var price, buyNow, bidIncre int32
		var durationHours int32 = 168
		if isAuction {
			price = r.ReadInt()
			if r.Available() >= 4 {
				buyNow = r.ReadInt()
			}
			if r.Available() >= 4 {
				bidIncre = r.ReadInt()
			}
			if r.Available() >= 4 {
				durationHours = max(24, min(168, r.ReadInt()))
			}
		} else {
			price = r.ReadInt()
		}
		if price < mtsMinPrice || price > mtsMaxPrice {
			s.send(mtsResultCodePacket(0x1E, 0x4F))
			return nil
		}
		if p.Char.Meso < mtsListingFee {
			s.send(mtsResultCodePacket(0x1E, 0x43)) // not enough mesos
			return nil
		}
		activeCount, _ := hub.store.MTSCountActive(ctx, p.Char.ID)
		if activeCount >= mtsMaxListings {
			s.send(mtsResultCodePacket(0x1E, 0x4F))
			return nil
		}
		it := p.Char.Inventory(invType).Item(slot)
		if it == nil || it.ItemID != itemID || it.Quantity < quantity || quantity <= 0 || it.Flag&character.FlagUntradeable != 0 || s.srv.isCash(it.ItemID) {
			s.send(mtsResultCodePacket(0x1E, 0x4F))
			return nil
		}
		removed, ok := s.removePlayerItemSlot(invType, slot, quantity)
		if !ok {
			s.send(mtsResultCodePacket(0x1E, 0x4F))
			return nil
		}
		s.playerGainMeso(-mtsListingFee, false)
		tab := int32(mtsTabForSale)
		ends := nowMs + mtsSaleDurationMs
		if isAuction {
			tab = mtsTabAuction
			ends = nowMs + int64(durationHours)*60*60*1000
			if bidIncre <= 0 {
				bidIncre = max(10, price/10)
			}
		}
		_, err := hub.store.MTSInsert(ctx, &mtsItem{
			Tab:        tab,
			Type:       int32(invType),
			Seller:     p.Char.ID,
			SellerName: p.Char.Name,
			Price:      price,
			BidIncre:   bidIncre,
			BuyNow:     buyNow,
			Ends:       ends,
			Item:       removed,
		})
		if err != nil {
			s.givePlayerItem(removed)
			s.playerGainMeso(mtsListingFee, false)
			return err
		}
		s.send(mtsResultPacket(0x1D))
		refresh(int(tab), 0, 0, 0)

	case 3: // sellToWanted (offer an item to a wanted request)
		wantedID := r.ReadInt()
		invType, ok := character.InventoryTypeByID(int8(r.ReadInt()))
		if !ok {
			s.send(mtsResultPacket(0x20))
			return nil
		}
		slot := r.ReadShort()
		quantity := int16(1)
		if r.Available() >= 2 {
			quantity = r.ReadShort()
		}
		wanted, err := hub.store.MTSGet(ctx, wantedID)
		if err != nil || wanted == nil || wanted.Tab != mtsTabWanted || wanted.Transfer != 0 || wanted.Seller == p.Char.ID {
			s.send(mtsResultPacket(0x20))
			return nil
		}
		it := p.Char.Inventory(invType).Item(slot)
		if it == nil || it.ItemID != wanted.Item.ItemID || it.Quantity < quantity || quantity < wanted.Item.Quantity {
			s.send(mtsResultPacket(0x20))
			return nil
		}
		removed, ok := s.removePlayerItemSlot(invType, slot, wanted.Item.Quantity)
		if !ok {
			s.send(mtsResultPacket(0x20))
			return nil
		}
		_, err = hub.store.MTSInsert(ctx, &mtsItem{
			Tab:        mtsTabWanted,
			Type:       int32(invType),
			Seller:     p.Char.ID,
			SellerName: p.Char.Name,
			Price:      wanted.Price,
			Transfer:   2,
			Wanted:     wanted.ID,
			Ends:       wanted.Ends,
			Item:       removed,
		})
		if err != nil {
			s.givePlayerItem(removed)
			return err
		}
		s.send(mtsResultPacket(0x1F))
		refresh(mtsTabWanted, 0, 0, 0)

	case 4: // askFor (create a wanted request, holding price + fee in NX Prepaid)
		itemID := r.ReadInt()
		price := r.ReadInt()
		quantity := int16(1)
		if r.Available() >= 2 {
			quantity = max(1, r.ReadShort())
		}
		comment := ""
		if r.Available() >= 2 {
			comment = r.ReadLengthPrefixedString()
		}
		if price < mtsMinPrice || price > mtsMaxPrice {
			s.send(mtsResultPacket(0x38))
			return nil
		}
		totalHold := price + mtsFee(price)
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashNXPrepaid, totalHold)
		if err != nil || !paid {
			s.send(mtsResultPacket(0x38))
			return nil
		}
		invType := character.ItemInventoryType(itemID)
		var it *character.Item
		if invType == character.InventoryEquip {
			it = character.NewEquip(itemID, 0, 0)
		} else {
			it = character.NewItem(itemID, 0, quantity)
		}
		_, err = hub.store.MTSInsert(ctx, &mtsItem{
			Tab:        mtsTabWanted,
			Type:       int32(invType),
			Seller:     p.Char.ID,
			SellerName: p.Char.Name,
			Price:      price,
			Held:       totalHold,
			Comment:    comment,
			Ends:       nowMs + mtsWantedDurationMs,
			Item:       it,
		})
		if err != nil {
			_ = hub.store.ModifyCash(ctx, p.Char.AccountID, cashNXPrepaid, totalHold)
			return err
		}
		s.send(mtsResultPacket(0x37))
		refresh(mtsTabWanted, 0, 0, 0)

	case 5: // browse page
		tab := int(r.ReadInt())
		itemType := int(r.ReadInt())
		page := int(r.ReadInt())
		subMode := 0
		if tab == mtsTabMyPage {
			subMode = itemType
		}
		items, total, _ := hub.store.MTSList(ctx, tab, itemType, page, "", p.Char.ID, subMode)
		pages := (total + mtsPageSize - 1) / mtsPageSize
		s.send(s.srv.sendMTSPacket(p, items, tab, itemType, page, pages))

	case 6: // search
		tab := int(r.ReadInt())
		itemType := int(r.ReadInt())
		_ = r.ReadInt() // sort/mode
		query := r.ReadLengthPrefixedString()
		items, total, _ := hub.store.MTSList(ctx, tab, itemType, 0, query, p.Char.ID, 0)
		pages := (total + mtsPageSize - 1) / mtsPageSize
		s.send(s.srv.sendMTSPacket(p, items, tab, itemType, 0, pages))

	case 7: // cancelSale
		mtsID := r.ReadInt()
		it, err := hub.store.MTSGet(ctx, mtsID)
		if err != nil || it == nil || it.Seller != p.Char.ID || it.Transfer != 0 || (it.Tab == mtsTabAuction && it.Bids > 0) {
			s.send(mtsResultPacket(0x26))
			return nil
		}
		it.Transfer = 1
		if err := hub.store.MTSUpdate(ctx, it); err != nil {
			return err
		}
		_ = hub.store.MTSCartClearItem(ctx, it.ID)
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: p.Char.ID, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
			Price: it.Price, Status: mtsHistCancelled, Time: nowMs,
		})
		s.send(mtsResultPacket(0x25))
		refresh(int(it.Tab), 0, 0, 0)

	case 8: // takeHome (transfer inv -> player inventory)
		mtsID := r.ReadInt()
		it, err := hub.store.MTSGet(ctx, mtsID)
		if err != nil || it == nil || it.Seller != p.Char.ID || it.Transfer != 1 {
			s.send(mtsResultPacket(0x28))
			return nil
		}
		if !s.canPlayerHoldItems([]*character.Item{it.Item}) {
			s.send(mtsResultCodePacket(0x28, 0x47))
			return nil
		}
		if err := hub.store.MTSDelete(ctx, it.ID); err != nil {
			return err
		}
		s.givePlayerItem(it.Item)
		s.send(mtsConfirmTransferPacket(int(it.Item.InventoryType()), int(it.Item.Position)))
		refresh(mtsTabForSale, 0, 0, 0)

	case 9: // cartAdd
		mtsID := r.ReadInt()
		it, _ := hub.store.MTSGet(ctx, mtsID)
		if it == nil || it.Transfer != 0 || it.Seller == p.Char.ID {
			s.send(mtsResultPacket(0x2A))
			return nil
		}
		added, _ := hub.store.MTSCartAdd(ctx, p.Char.ID, mtsID)
		if !added {
			s.send(mtsResultPacket(0x2A))
			return nil
		}
		s.send(mtsResultPacket(0x29))

	case 10: // cartRemove
		mtsID := r.ReadInt()
		_ = hub.store.MTSCartRemove(ctx, p.Char.ID, mtsID)
		s.send(mtsResultPacket(0x2B))
		refresh(mtsTabMyPage, 0, 0, 0)

	case 11: // buyList (view offers on my wanted request)
		wantedID := r.ReadInt()
		wanted, _ := hub.store.MTSGet(ctx, wantedID)
		if wanted == nil || wanted.Tab != mtsTabWanted || wanted.Seller != p.Char.ID {
			s.send(mtsResultPacket(0x2E))
			return nil
		}
		offers, _ := hub.store.MTSWantedOffers(ctx, wantedID)
		s.send(s.srv.mtsBuyListPacket(p, offers))

	case 12: // buyOffer (accept an offered item on my wanted request)
		offerID := r.ReadInt()
		offer, _ := hub.store.MTSGet(ctx, offerID)
		if offer == nil || offer.Transfer != 2 || offer.Wanted <= 0 {
			s.send(mtsResultPacket(0x36))
			return nil
		}
		wanted, _ := hub.store.MTSGet(ctx, offer.Wanted)
		if wanted == nil || wanted.Tab != mtsTabWanted || wanted.Seller != p.Char.ID || wanted.Transfer != 0 {
			s.send(mtsResultPacket(0x36))
			return nil
		}
		// Credit offerer with wanted.Price, move offered item to requester's transfer inv, return other offers.
		if offerAcc, err := hub.store.AccountIDByCharID(ctx, offer.Seller); err == nil {
			_ = hub.store.ModifyCash(ctx, offerAcc, cashNXPrepaid, wanted.Price)
		}
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: offer.Seller, ItemID: offer.Item.ItemID, Quantity: int32(offer.Item.Quantity),
			Price: wanted.Price, Status: mtsHistSold, Time: nowMs,
		})
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: p.Char.ID, ItemID: offer.Item.ItemID, Quantity: int32(offer.Item.Quantity),
			Price: wanted.Price, Fee: wanted.Held - wanted.Price, Status: mtsHistBought, Time: nowMs,
		})
		offer.Seller = p.Char.ID
		offer.SellerName = p.Char.Name
		offer.Transfer = 1
		offer.Wanted = 0
		_ = hub.store.MTSUpdate(ctx, offer)
		_ = hub.store.MTSReturnOtherOffers(ctx, wanted.ID, offer.ID)
		_ = hub.store.MTSDelete(ctx, wanted.ID)
		s.send(mtsResultPacket(0x35))
		refresh(mtsTabWanted, 0, 0, 0)

	case 13: // cancelWanted (refund held NX + return offers)
		wantedID := r.ReadInt()
		wanted, _ := hub.store.MTSGet(ctx, wantedID)
		if wanted == nil || wanted.Tab != mtsTabWanted || wanted.Seller != p.Char.ID || wanted.Transfer != 0 {
			s.send(mtsResultPacket(0x32))
			return nil
		}
		if wanted.Held > 0 {
			_ = hub.store.ModifyCash(ctx, p.Char.AccountID, cashNXPrepaid, wanted.Held)
		}
		_ = hub.store.MTSReturnOtherOffers(ctx, wanted.ID, 0)
		_ = hub.store.MTSDelete(ctx, wanted.ID)
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: p.Char.ID, ItemID: wanted.Item.ItemID, Quantity: int32(wanted.Item.Quantity),
			Price: wanted.Price, Status: mtsHistCancelled, Time: nowMs,
		})
		s.send(mtsResultPacket(0x31))
		refresh(mtsTabWanted, 0, 0, 0)

	case 16, 17: // buy fixed-price item (16=browse, 17=cart)
		mtsID := r.ReadInt()
		it, _ := hub.store.MTSGet(ctx, mtsID)
		if it == nil || it.Tab != mtsTabForSale || it.Transfer != 0 || it.Seller == p.Char.ID {
			s.send(mtsFailBuyPacket())
			return nil
		}
		totalCost := it.Price + mtsFee(it.Price)
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashNXPrepaid, totalCost)
		if err != nil || !paid {
			s.send(mtsFailBuyPacket())
			return nil
		}
		sellerID := it.Seller
		if sellerAcc, err := hub.store.AccountIDByCharID(ctx, sellerID); err == nil {
			_ = hub.store.ModifyCash(ctx, sellerAcc, cashNXPrepaid, it.Price)
		}
		it.Seller = p.Char.ID
		it.SellerName = p.Char.Name
		it.Transfer = 1
		_ = hub.store.MTSUpdate(ctx, it)
		_ = hub.store.MTSCartClearItem(ctx, it.ID)
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: sellerID, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
			Price: it.Price, Status: mtsHistSold, Time: nowMs,
		})
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: p.Char.ID, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
			Price: it.Price, Fee: totalCost - it.Price, Status: mtsHistBought, Time: nowMs,
		})
		s.send(mtsResultPacket(0x33))
		refresh(mtsTabForSale, 0, 0, 0)

	case 19: // bid on auction
		mtsID := r.ReadInt()
		bidAmount := r.ReadInt()
		it, _ := hub.store.MTSGet(ctx, mtsID)
		if it == nil || it.Tab != mtsTabAuction || it.Transfer != 0 || it.Seller == p.Char.ID {
			s.send(mtsFailBuyPacket())
			return nil
		}
		if it.Bidder == p.Char.ID {
			s.send(mtsResultPacket(0x3C)) // cannot bid consecutively
			return nil
		}
		minBid := it.Price
		if it.Bids > 0 {
			minBid = it.Bid + max(1, it.BidIncre)
		}
		if bidAmount < minBid || bidAmount > mtsMaxPrice {
			s.send(mtsFailBuyPacket())
			return nil
		}
		totalHold := bidAmount + mtsFee(bidAmount)
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashNXPrepaid, totalHold)
		if err != nil || !paid {
			s.send(mtsFailBuyPacket())
			return nil
		}
		// Refund previous highest bidder
		if it.Bidder > 0 && it.Held > 0 {
			if prevAcc, err := hub.store.AccountIDByCharID(ctx, it.Bidder); err == nil {
				_ = hub.store.ModifyCash(ctx, prevAcc, cashNXPrepaid, it.Held)
			}
		}
		it.Bid = bidAmount
		it.Bidder = p.Char.ID
		it.Bids++
		it.Held = totalHold
		_ = hub.store.MTSUpdate(ctx, it)
		s.send(mtsResultPacket(0x33))
		refresh(mtsTabAuction, 0, 0, 0)

	case 20: // buyNow on auction
		mtsID := r.ReadInt()
		it, _ := hub.store.MTSGet(ctx, mtsID)
		if it == nil || it.Tab != mtsTabAuction || it.Transfer != 0 || it.Seller == p.Char.ID || it.BuyNow <= 0 {
			s.send(mtsFailBuyPacket())
			return nil
		}
		totalCost := it.BuyNow + mtsFee(it.BuyNow)
		paid, err := hub.store.SpendCash(ctx, p.Char.AccountID, cashNXPrepaid, totalCost)
		if err != nil || !paid {
			s.send(mtsFailBuyPacket())
			return nil
		}
		// Refund previous highest bidder if any
		if it.Bidder > 0 && it.Held > 0 {
			if prevAcc, err := hub.store.AccountIDByCharID(ctx, it.Bidder); err == nil {
				_ = hub.store.ModifyCash(ctx, prevAcc, cashNXPrepaid, it.Held)
			}
		}
		sellerID := it.Seller
		if sellerAcc, err := hub.store.AccountIDByCharID(ctx, sellerID); err == nil {
			_ = hub.store.ModifyCash(ctx, sellerAcc, cashNXPrepaid, it.BuyNow)
		}
		it.Seller = p.Char.ID
		it.SellerName = p.Char.Name
		it.Transfer = 1
		it.Held = 0
		_ = hub.store.MTSUpdate(ctx, it)
		_ = hub.store.MTSCartClearItem(ctx, it.ID)
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: sellerID, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
			Price: it.BuyNow, Status: mtsHistSold, Time: nowMs,
		})
		_ = hub.store.MTSInsertHistory(ctx, mtsHistoryRow{
			CharID: p.Char.ID, ItemID: it.Item.ItemID, Quantity: int32(it.Item.Quantity),
			Price: it.BuyNow, Fee: totalCost - it.BuyNow, Status: mtsHistBought, Time: nowMs,
		})
		s.send(mtsResultPacket(0x33))
		refresh(mtsTabAuction, 0, 0, 0)
	}
	return nil
}

// =============================================================================
// Packet Builders (Byte-exact ports of tools/PacketCreator.java)
// =============================================================================

// --- Trade & PlayerShop & HiredMerchant & MiniGame Packets ---

func miniRoomErrorPacket(status byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piRoom)
	_ = w.WriteByte(0)
	_ = w.WriteByte(status)
	return w
}

func tradeStartPacket(tr *tradeSession, number byte, selfLook []byte, selfName string, partner ...any) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piRoom)
	if tr.isCash {
		_ = w.WriteByte(6)
	} else {
		_ = w.WriteByte(3)
	}
	_ = w.WriteByte(2)
	_ = w.WriteByte(number)
	if number == 1 && len(partner) == 2 {
		_ = w.WriteByte(0)
		w.WriteBytes(partner[0].([]byte))
		w.WriteMapleString(partner[1].(string))
	}
	_ = w.WriteByte(number)
	w.WriteBytes(selfLook)
	w.WriteMapleString(selfName)
	_ = w.WriteByte(0xFF)
	return w
}

func tradePartnerAddPacket(look []byte, name string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	_ = w.WriteByte(1)
	w.WriteBytes(look)
	w.WriteMapleString(name)
	return w
}

func tradeInvitePacket(name string, isCash bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piInvite)
	if isCash {
		_ = w.WriteByte(6)
	} else {
		_ = w.WriteByte(3)
	}
	w.WriteMapleString(name)
	w.WriteBytes([]byte{0xB7, 0x50, 0x00, 0x00})
	return w
}

func tradeDeclinePacket(name string, reason byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piDecline)
	_ = w.WriteByte(reason)
	w.WriteMapleString(name)
	return w
}

func cashTradeBirthdayPacket(action byte, ok bool, value int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piOpenCash)
	_ = w.WriteByte(action)
	_ = w.WriteByte(6)
	w.WriteBool(ok)
	w.WriteInt(value)
	if action == 4 {
		_ = w.WriteByte(0)
	}
	return w
}

func (srv *Server) tradeItemAddPacket(p *Player, number byte, it *character.Item) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piSetItems)
	_ = w.WriteByte(number)
	_ = w.WriteByte(byte(it.Position))
	srv.addItemDetails(w, p, it)
	return w
}

func tradeMesoSetPacket(number byte, meso int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piSetMeso)
	_ = w.WriteByte(number)
	w.WriteInt(meso)
	return w
}

func tradeConfirmationPacket() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piConfirm)
	return w
}

func tradeResultPacket(number, operation byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	_ = w.WriteByte(number)
	_ = w.WriteByte(operation)
	return w
}

func tradeChatPacket(name, msg string, seat byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piChat)
	_ = w.WriteByte(piChatThing)
	_ = w.WriteByte(seat)
	w.WriteMapleString(name + " : " + msg)
	return w
}

func (srv *Server) playerShopPacket(p *Player, shop *playerShop, owner bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piRoom)
	_ = w.WriteByte(4)
	_ = w.WriteByte(4)
	if owner {
		_ = w.WriteByte(0)
	} else {
		_ = w.WriteByte(1)
	}
	_ = w.WriteByte(0)
	w.WriteBytes(shop.ownerLook)
	w.WriteMapleString(shop.ownerName)
	for i, v := range shop.visitors {
		if v != nil {
			_ = w.WriteByte(byte(i + 1))
			w.WriteBytes(v.look)
			w.WriteMapleString(v.name)
		}
	}
	_ = w.WriteByte(0xFF)
	w.WriteMapleString(shop.description)
	_ = w.WriteByte(0x10)
	w.WriteByteInt(len(shop.items))
	for _, si := range shop.items {
		w.WriteShort(int(si.bundles))
		w.WriteShort(int(si.item.Quantity))
		w.WriteInt(si.price)
		srv.addItemDetails(w, p, si.item)
	}
	return w
}

func (srv *Server) playerShopItemUpdatePacket(p *Player, shop *playerShop) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piUpdateMerchant)
	w.WriteByteInt(len(shop.items))
	for _, si := range shop.items {
		w.WriteShort(int(si.bundles))
		w.WriteShort(int(si.item.Quantity))
		w.WriteInt(si.price)
		srv.addItemDetails(w, p, si.item)
	}
	return w
}

func playerShopOwnerUpdatePacket(sold soldRecord, pos int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piUpdatePlayerShop)
	w.WriteByteInt(pos)
	w.WriteShort(int(sold.quantity))
	w.WriteMapleString(sold.buyer)
	return w
}

func playerShopChatPacket(name, msg string, slot byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piChat)
	_ = w.WriteByte(piChatThing)
	_ = w.WriteByte(slot)
	w.WriteMapleString(name + " : " + msg)
	return w
}

func playerShopNewVisitorPacket(look []byte, name string, slot int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteByteInt(slot)
	w.WriteBytes(look)
	w.WriteMapleString(name)
	return w
}

func playerShopRemoveVisitorPacket(slot int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	if slot != 0 {
		w.WriteShort(slot)
	}
	return w
}

func updatePlayerShopBoxPacket(shop *playerShop) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_UPDATE_CHAR_BOX)
	w.WriteInt(shop.ownerID)
	_ = w.WriteByte(4)
	w.WriteInt(shop.objID)
	w.WriteMapleString(shop.description)
	_ = w.WriteByte(0)
	_ = w.WriteByte(byte(shop.itemID % 100))
	cur := 1
	for _, v := range shop.visitors {
		if v != nil {
			cur++
		}
	}
	w.WriteByteInt(cur)
	_ = w.WriteByte(4)
	_ = w.WriteByte(0)
	return w
}

func removePlayerShopBoxPacket(ownerID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_UPDATE_CHAR_BOX)
	w.WriteInt(ownerID)
	_ = w.WriteByte(0)
	return w
}

func (srv *Server) hiredMerchantPacket(p *Player, hm *hiredMerchant, isOwner, firstTime bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piRoom)
	_ = w.WriteByte(5)
	_ = w.WriteByte(4)
	slot := 0
	if !isOwner {
		for i, v := range hm.visitors {
			if v != nil && v.charID == p.Char.ID {
				slot = i + 1
				break
			}
		}
	}
	w.WriteShort(slot)
	w.WriteInt(hm.itemID)
	w.WriteMapleString("Hired Merchant")
	for i, v := range hm.visitors {
		if v != nil {
			_ = w.WriteByte(byte(i + 1))
			w.WriteBytes(v.look)
			w.WriteMapleString(v.name)
		}
	}
	_ = w.WriteByte(0xFF)
	if isOwner {
		w.WriteShort(len(hm.messages))
		for _, m := range hm.messages {
			w.WriteMapleString(m.text)
			_ = w.WriteByte(m.slot)
		}
	} else {
		w.WriteShort(0)
	}
	w.WriteMapleString(hm.ownerName)
	if isOwner {
		w.WriteShort(0)
		w.WriteShort(int(srv.now().Sub(hm.openedAt).Minutes()))
		w.WriteBool(firstTime)
		w.WriteByteInt(len(hm.sold))
		for _, sr := range hm.sold {
			w.WriteInt(sr.itemID)
			w.WriteShort(int(sr.quantity))
			w.WriteInt(sr.mesos)
			w.WriteMapleString(sr.buyer)
		}
		w.WriteInt(hm.merchantMesos)
	}
	w.WriteMapleString(hm.description)
	_ = w.WriteByte(0x10)
	if isOwner {
		w.WriteInt(hm.merchantMesos)
	} else {
		w.WriteInt(p.Char.Meso)
	}
	w.WriteByteInt(len(hm.items))
	if len(hm.items) == 0 {
		_ = w.WriteByte(0)
	} else {
		for _, si := range hm.items {
			w.WriteShort(int(si.bundles))
			w.WriteShort(int(si.item.Quantity))
			w.WriteInt(si.price)
			srv.addItemDetails(w, p, si.item)
		}
	}
	return w
}

func (srv *Server) updateHiredMerchantPacket(p *Player, hm *hiredMerchant, isOwner bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piUpdateMerchant)
	if isOwner {
		w.WriteInt(hm.merchantMesos)
	} else {
		w.WriteInt(p.Char.Meso)
	}
	w.WriteByteInt(len(hm.items))
	for _, si := range hm.items {
		w.WriteShort(int(si.bundles))
		w.WriteShort(int(si.item.Quantity))
		w.WriteInt(si.price)
		srv.addItemDetails(w, p, si.item)
	}
	return w
}

func hiredMerchantChatPacket(msg string, slot byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piChat)
	_ = w.WriteByte(piChatThing)
	_ = w.WriteByte(slot)
	w.WriteMapleString(msg)
	return w
}

func hiredMerchantVisitorAddPacket(look []byte, name string, slot int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteByteInt(slot)
	w.WriteBytes(look)
	w.WriteMapleString(name)
	return w
}

func hiredMerchantVisitorLeavePacket(slot int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	if slot != 0 {
		w.WriteByteInt(slot)
	}
	return w
}

func leaveHiredMerchantPacket(slot, status byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	_ = w.WriteByte(slot)
	_ = w.WriteByte(status)
	return w
}

func hiredMerchantOwnerLeavePacket() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piRealCloseMerchant)
	_ = w.WriteByte(0)
	return w
}

func hiredMerchantOwnerMaintenanceLeavePacket() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piRealCloseMerchant)
	_ = w.WriteByte(5)
	return w
}

func hiredMerchantMesoTakenPacket() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piMerchantMesoTaken)
	return w
}

func viewMerchantVisitorHistoryPacket(list []pastVisitor) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piViewVisitors)
	w.WriteShort(len(list))
	for _, v := range list {
		w.WriteMapleString(v.name)
		w.WriteInt(int32(v.duration.Milliseconds()))
	}
	return w
}

func viewMerchantBlacklistPacket(names []string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piViewBlacklist)
	w.WriteShort(len(names))
	for _, n := range names {
		w.WriteMapleString(n)
	}
	return w
}

func spawnHiredMerchantBoxPacket(hm *hiredMerchant) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_HIRED_MERCHANT)
	w.WriteInt(hm.ownerID)
	w.WriteInt(hm.itemID)
	w.WriteShort(int(hm.pos.X))
	w.WriteShort(int(hm.pos.Y))
	w.WriteShort(0)
	w.WriteMapleString(hm.ownerName)
	_ = w.WriteByte(5)
	w.WriteInt(hm.objID)
	w.WriteMapleString(hm.description)
	_ = w.WriteByte(byte(hm.itemID % 100))
	w.WriteBytes([]byte{1, 4})
	return w
}

func updateHiredMerchantBoxPacket(hm *hiredMerchant) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_UPDATE_HIRED_MERCHANT)
	w.WriteInt(hm.ownerID)
	_ = w.WriteByte(5)
	w.WriteInt(hm.objID)
	w.WriteMapleString(hm.description)
	_ = w.WriteByte(byte(hm.itemID % 100))
	cur := 1
	for _, v := range hm.visitors {
		if v != nil {
			cur++
		}
	}
	w.WriteByteInt(cur)
	_ = w.WriteByte(4)
	return w
}

func removeHiredMerchantBoxPacket(ownerID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_DESTROY_HIRED_MERCHANT)
	w.WriteInt(ownerID)
	return w
}

func hiredMerchantBoxPacket() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ENTRUSTED_SHOP_CHECK_RESULT)
	_ = w.WriteByte(0x07)
	return w
}

func retrieveFirstMessagePacket() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ENTRUSTED_SHOP_CHECK_RESULT)
	_ = w.WriteByte(0x09)
	return w
}

func fredrickMessagePacket(op byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FREDRICK_MESSAGE)
	_ = w.WriteByte(op)
	return w
}

// --- MiniGame Packets ---

func miniGameRoomPacket(g *miniGame, owner bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piRoom)
	_ = w.WriteByte(g.roomType())
	if g.isOmok {
		_ = w.WriteByte(0)
	} else {
		_ = w.WriteByte(2)
	}
	w.WriteBool(!owner)
	_ = w.WriteByte(0)
	w.WriteBytes(g.ownerLook)
	w.WriteMapleString(g.ownerName)
	if g.visitorMember != nil {
		_ = w.WriteByte(1)
		w.WriteBytes(g.visitorLook)
		w.WriteMapleString(g.visitorName)
	}
	_ = w.WriteByte(0xFF)
	_ = w.WriteByte(0)
	w.WriteInt(int32(g.roomType()))
	w.WriteInt(g.ownerRecord.Wins)
	w.WriteInt(g.ownerRecord.Ties)
	w.WriteInt(g.ownerRecord.Losses)
	w.WriteInt(g.ownerScore)
	if g.visitorMember != nil {
		_ = w.WriteByte(1)
		w.WriteInt(int32(g.roomType()))
		w.WriteInt(g.visitorRecord.Wins)
		w.WriteInt(g.visitorRecord.Ties)
		w.WriteInt(g.visitorRecord.Losses)
		w.WriteInt(g.visitorScore)
	}
	_ = w.WriteByte(0xFF)
	w.WriteMapleString(g.description)
	_ = w.WriteByte(g.pieceType)
	_ = w.WriteByte(0)
	return w
}

func miniGameNewVisitorPacket(g *miniGame) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	_ = w.WriteByte(1)
	w.WriteBytes(g.visitorLook)
	w.WriteMapleString(g.visitorName)
	w.WriteInt(1)
	w.WriteInt(g.visitorRecord.Wins)
	w.WriteInt(g.visitorRecord.Ties)
	w.WriteInt(g.visitorRecord.Losses)
	w.WriteInt(g.visitorScore)
	return w
}

func miniGameRemoveVisitorPacket() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	_ = w.WriteByte(1)
	return w
}

func miniGameClosePacket(visitor bool, typ byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	w.WriteBool(visitor)
	_ = w.WriteByte(typ)
	return w
}

func miniGameReadyPacket(ready bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	if ready {
		_ = w.WriteByte(piReady)
	} else {
		_ = w.WriteByte(piUnReady)
	}
	return w
}

func miniGameSimplePacket(action byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(action)
	return w
}

func miniGameStartOmokPacket(loser int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piStart)
	w.WriteByteInt(loser)
	return w
}

func miniGameStartMatchCardPacket(g *miniGame) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piStart)
	w.WriteByteInt(g.loser)
	w.WriteByteInt(len(g.cards))
	for _, c := range g.cards {
		w.WriteInt(c)
	}
	return w
}

func miniGameSkipPacket(owner bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	if owner {
		_ = w.WriteByte(piSkip)
		_ = w.WriteByte(1)
	} else {
		w.WriteShort(int(piSkip))
	}
	return w
}

func miniGameMoveOmokPacket(x, y int, piece byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piMoveOmok)
	w.WriteInt(int32(x))
	w.WriteInt(int32(y))
	_ = w.WriteByte(piece)
	return w
}

func matchCardSelectPacket(turn, slot, firstSlot, typ int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piSelectCard)
	w.WriteByteInt(turn)
	if turn == 1 {
		w.WriteByteInt(slot)
	} else {
		w.WriteByteInt(slot)
		w.WriteByteInt(firstSlot)
		w.WriteByteInt(typ)
	}
	return w
}

func miniGameRetreatResultPacket(accepted bool, count, side int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piAnswerRetreat)
	w.WriteBool(accepted)
	if accepted {
		w.WriteByteInt(count)
		w.WriteByteInt(side)
	}
	return w
}

func miniGameResultPacket(g *miniGame, tie, result, forfeit int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piGetResult)
	matchType := 0
	if tie != 0 {
		matchType = 1
	} else if forfeit == 1 {
		matchType = 2
	}
	w.WriteByteInt(matchType)
	w.WriteBool(result == 2)
	if matchType == 1 {
		_ = w.WriteByte(0)
		w.WriteShort(0)
		w.WriteInt(g.ownerRecord.Wins)
		w.WriteInt(g.ownerRecord.Ties)
		w.WriteInt(g.ownerRecord.Losses)
		w.WriteInt(g.ownerScore)
		w.WriteInt(0)
		w.WriteInt(g.visitorRecord.Wins)
		w.WriteInt(g.visitorRecord.Ties)
		w.WriteInt(g.visitorRecord.Losses)
		w.WriteInt(g.visitorScore)
		_ = w.WriteByte(0)
	} else {
		w.WriteInt(0)
		w.WriteInt(g.ownerRecord.Wins)
		w.WriteInt(g.ownerRecord.Ties)
		w.WriteInt(g.ownerRecord.Losses)
		w.WriteInt(g.ownerScore)
		w.WriteInt(0)
		w.WriteInt(g.visitorRecord.Wins)
		w.WriteInt(g.visitorRecord.Ties)
		w.WriteInt(g.visitorRecord.Losses)
		w.WriteInt(g.visitorScore)
	}
	return w
}

func miniGameBoxPacket(g *miniGame, amount int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_UPDATE_CHAR_BOX)
	w.WriteInt(g.ownerID)
	_ = w.WriteByte(g.roomType())
	w.WriteInt(g.objID)
	w.WriteMapleString(g.description)
	w.WriteBool(g.password != "")
	_ = w.WriteByte(g.pieceType)
	w.WriteByteInt(amount)
	_ = w.WriteByte(2)
	_ = w.WriteByte(0)
	return w
}

// --- Cash Shop & Coupon Packets ---

func addCashItemInformation(w *packet.Writer, it *character.Item, accountID int32, giftMessage *string) {
	isGift := giftMessage != nil
	w.WriteLong(itemUniqueID(it))
	if !isGift {
		w.WriteInt(accountID)
		w.WriteInt(0)
	}
	w.WriteInt(it.ItemID)
	if !isGift {
		w.WriteInt(it.SN)
		w.WriteShort(int(it.Quantity))
	}
	writePadded(w, it.GiftFrom, 13)
	if isGift {
		writePadded(w, *giftMessage, 73)
		return
	}
	w.WriteLong(fileTime(it.Expiration))
	w.WriteLong(0)
}

func (srv *Server) openCashShopPacket(p *Player, accountName string, specials []specialCashItem, mts bool) *packet.Writer {
	op := opcodes.Send_SET_CASH_SHOP
	if mts {
		op = opcodes.Send_SET_ITC
	}
	w := packet.NewOpcodeWriter(op)
	srv.addCharacterInfo(w, p, srv.now())
	if !mts {
		_ = w.WriteByte(1)
	}
	w.WriteMapleString(accountName)
	if mts {
		w.WriteInt(mtsListingFee)
		w.WriteInt(mtsFeePercent)
		w.WriteInt(mtsFeeFlat)
		w.WriteInt(24)
		w.WriteInt(168)
		w.WriteLong(fileTime(srv.now().UnixMilli()))
	} else {
		w.WriteInt(0)
		w.WriteShort(len(specials))
		for _, sc := range specials {
			w.WriteInt(sc.SN)
			w.WriteInt(sc.Modifier)
			_ = w.WriteByte(sc.Info)
		}
		w.WriteZeroBytes(121)
		// 8 tabs x 2 genders x 5 bestsellers (empty zeroes when none recorded yet)
		w.WriteZeroBytes(8 * 2 * 5 * 12)
		w.WriteInt(0)
		w.WriteShort(0)
		_ = w.WriteByte(0)
		w.WriteInt(75)
	}
	return w
}

func showCashPacket(nxCredit, maplePoint, nxPrepaid int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_QUERY_CASH_RESULT)
	w.WriteInt(nxCredit)
	w.WriteInt(maplePoint)
	w.WriteInt(nxPrepaid)
	return w
}

func showCashInventoryPacket(items []*character.Item, accountID int32, storageSlots, charSlots int16) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x4B)
	w.WriteShort(len(items))
	for _, it := range items {
		addCashItemInformation(w, it, accountID, nil)
	}
	w.WriteShort(int(storageSlots))
	w.WriteShort(int(charSlots))
	return w
}

func showGiftsPacket(gifts []cashGift) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x4D)
	w.WriteShort(len(gifts))
	for _, g := range gifts {
		msg := g.Message
		addCashItemInformation(w, g.Item, 0, &msg)
	}
	return w
}

func showWishListPacket(sns []int32, update bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	if update {
		_ = w.WriteByte(0x55)
	} else {
		_ = w.WriteByte(0x4F)
	}
	for i := 0; i < 10; i++ {
		if i < len(sns) {
			w.WriteInt(sns[i])
		} else {
			w.WriteInt(0)
		}
	}
	return w
}

func showBoughtCashItemPacket(it *character.Item, accountID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x57)
	addCashItemInformation(w, it, accountID, nil)
	return w
}

func showBoughtCashPackagePacket(items []*character.Item, accountID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x89)
	w.WriteByteInt(len(items))
	for _, it := range items {
		addCashItemInformation(w, it, accountID, nil)
	}
	w.WriteShort(0)
	return w
}

func showBoughtQuestItemPacket(itemID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x8D)
	w.WriteInt(1)
	w.WriteShort(1)
	_ = w.WriteByte(0x0B)
	_ = w.WriteByte(0)
	w.WriteInt(itemID)
	return w
}

func showCashShopMessagePacket(code byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x5C)
	_ = w.WriteByte(code)
	return w
}

func showGiftSucceedPacket(to string, entry cashCatalogEntry) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x5E)
	w.WriteMapleString(to)
	w.WriteInt(entry.ItemID)
	w.WriteShort(int(entry.Count))
	w.WriteInt(entry.Price)
	return w
}

func showGiftFailedPacket(reason byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x5F)
	_ = w.WriteByte(reason)
	return w
}

func showBoughtInventorySlotsPacket(invType character.InventoryType, slots int16) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x60)
	w.WriteByteInt(int(invType))
	w.WriteShort(int(slots))
	return w
}

func (srv *Server) takeFromCashInventoryPacket(p *Player, it *character.Item) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x68)
	w.WriteShort(int(it.Position))
	srv.addItemDetails(w, p, it)
	return w
}

func putIntoCashInventoryPacket(it *character.Item, accountID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x6A)
	addCashItemInformation(w, it, accountID, nil)
	return w
}

func showCouponRedeemedItemsPacket(accountID, maplePoints, mesos int32, cashItems []*character.Item, regItems [][2]int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x59)
	if len(cashItems) > 255 {
		cashItems = cashItems[:255]
	}
	w.WriteByteInt(len(cashItems))
	for _, it := range cashItems {
		addCashItemInformation(w, it, accountID, nil)
	}
	w.WriteInt(maplePoints)
	w.WriteInt(int32(len(regItems)))
	for _, pair := range regItems {
		w.WriteShort(int(pair[0]))
		w.WriteShort(0x1F)
		w.WriteInt(pair[1])
	}
	w.WriteInt(mesos)
	return w
}

// --- MTS Packets ---

func (srv *Server) addMTSItemInfo(w *packet.Writer, p *Player, it *mtsItem) {
	srv.addItemDetails(w, p, it.Item)
	w.WriteInt(it.ID)
	w.WriteInt(it.Price)
	w.WriteInt(mtsFee(it.Price))
	w.WriteShort(0)
	w.WriteShort(0)
	w.WriteLong(fileTime(it.Ends))
	w.WriteMapleString(it.SellerName)
	w.WriteMapleString(it.SellerName)
	w.WriteMapleString(it.Comment)
	w.WriteInt(it.Bids)
	w.WriteInt(it.BidIncre)
	w.WriteInt(it.Bid)
	w.WriteInt(0)
	w.WriteInt(it.BuyNow)
	w.WriteInt(0)
	w.WriteShort(int(it.Status))
}

func (srv *Server) sendMTSPacket(p *Player, items []*mtsItem, tab, itemType, page, pages int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(0x15)
	w.WriteInt(int32(pages * mtsPageSize))
	w.WriteInt(int32(len(items)))
	w.WriteInt(int32(tab))
	w.WriteInt(int32(itemType))
	w.WriteInt(int32(page))
	_ = w.WriteByte(1)
	_ = w.WriteByte(1)
	for _, it := range items {
		srv.addMTSItemInfo(w, p, it)
	}
	_ = w.WriteByte(1)
	return w
}

func (srv *Server) mtsNotYetSoldPacket(p *Player, items []*mtsItem) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(0x23)
	w.WriteInt(int32(len(items)))
	for _, it := range items {
		srv.addMTSItemInfo(w, p, it)
	}
	return w
}

func (srv *Server) mtsTransferInventoryPacket(p *Player, items []*mtsItem) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(0x21)
	w.WriteInt(int32(len(items)))
	for _, it := range items {
		srv.addMTSItemInfo(w, p, it)
	}
	w.WriteInt(0)
	_ = w.WriteByte(1)
	return w
}

func (srv *Server) mtsBuyListPacket(p *Player, items []*mtsItem) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(0x2D)
	w.WriteInt(int32(len(items)))
	for _, it := range items {
		srv.addMTSItemInfo(w, p, it)
	}
	return w
}

func mtsConfirmTransferPacket(invType, pos int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(0x27)
	w.WriteInt(int32(invType))
	w.WriteInt(int32(pos))
	return w
}

func mtsResultPacket(mode byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(mode)
	return w
}

func mtsResultCodePacket(mode, code byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(mode)
	_ = w.WriteByte(code)
	return w
}

func mtsFailBuyPacket() *packet.Writer {
	return mtsResultCodePacket(0x34, 0x42)
}

func mtsWantedListingOverPacket(nx, items int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(0x3D)
	w.WriteInt(nx)
	w.WriteInt(items)
	return w
}

func showMTSCashPacket(nxPrepaid, maplePoint int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION2)
	w.WriteInt(nxPrepaid)
	w.WriteInt(maplePoint)
	return w
}

// Unused filepath import guard in case findEtcDir evolves.
var _ = filepath.Join
