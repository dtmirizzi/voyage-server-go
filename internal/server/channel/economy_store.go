package channel

import (
	"context"
	"database/sql"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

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
	Tab        int32 // 1=for sale, 2=wanted, 3=auction, 5=offered to a wanted request
	Type       int32 // 1=equip, 2=use, 3=setup, 4=etc
	Seller     int32
	SellerName string
	Price      int32
	BidIncre   int32
	BuyNow     int32
	Transfer   int32 // 1: in the seller's Transfer Inventory
	Ends       int64 // Unix ms
	Bid        int32
	Bidder     int32
	Bids       int32
	Held       int32
	Comment    string
	Wanted     int32 // the request an offered item belongs to
	Status     int16 // MY PAGE status display code
	Fee        int32 // what a buyer pays on top, as shown; not stored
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

// mtsQuery picks listings. A field left zero does not narrow the choice, except Transfer.
type mtsQuery struct {
	Tabs           []int32
	Transfer       int32
	Seller         int32
	SellerOrBidder int32
	Wanted         int32
	Type           int32
	SellerLike     string  // a part of the seller's name
	ItemIDs        []int32 // used if ByItem; none match an empty list
	ByItem         bool
	CartOf         int32 // only what is in this character's cart
	EndedBy        int64 // only what ran out by then
	Page           int   // of mtsPageSize; negative for all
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
	MTSFind(ctx context.Context, q mtsQuery) (items []*mtsItem, total int, err error) // newest first; a request's offers oldest first
	MTSInsert(ctx context.Context, it *mtsItem) (int32, error)
	MTSGet(ctx context.Context, id int32) (*mtsItem, error)
	MTSUpdate(ctx context.Context, it *mtsItem) error
	MTSDelete(ctx context.Context, id int32) error
	MTSCartAdd(ctx context.Context, charID, mtsID int32) (bool, error)
	MTSCartRemove(ctx context.Context, charID, mtsID int32) error
	MTSCartClearItem(ctx context.Context, mtsID int32) error
	MTSAddNotice(ctx context.Context, charID, nx int32) error
	MTSPopNotice(ctx context.Context, charID int32) (listings, nx int32, err error)
	MTSInsertHistory(ctx context.Context, row mtsHistoryRow) error
	MTSListHistory(ctx context.Context, charID int32) ([]mtsHistoryRow, error)
}
