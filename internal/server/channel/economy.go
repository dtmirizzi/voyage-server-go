package channel

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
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
	inMTS         map[int32]*mtsView       // charID -> what it is looking at in the MTS

	catalogOnce sync.Once
	catalog     *cashCatalog

	merchantRun time.Time // when the merchants' schedule last ran; guarded by mu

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
		inMTS:              make(map[int32]*mtsView),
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

// MTS tabs: what a listing is, and MY PAGE. Port of net/server/channel/handlers/MTSHandler.java.
const (
	mtsTabForSale = 1
	mtsTabWanted  = 2
	mtsTabAuction = 3
	mtsTabMyPage  = 4
	mtsTabOffer   = 5 // an item offered to a wanted request
)

// MY PAGE's categories, its history statuses and the auction statuses, as in MTSHandler.java.
const (
	mtsMyCart     = 0
	mtsMyOffers   = 1
	mtsMyHistory  = 2
	mtsMyAuctions = 3

	mtsHistSold      = 0
	mtsHistBought    = 1
	mtsHistBidLost   = 2
	mtsHistCancelled = 3

	mtsExhibit = 1
	mtsBidding = 2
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
