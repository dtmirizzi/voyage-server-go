package channel

import (
	"context"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// The items the Cash Shop makes. Port of server/CashShop.java CashItem.toItem,
// generateCouponItem and the constructor of CashItem.

const (
	defaultCashDays = 90 // of an item whose period is 0

	// Coupons of a period of 1 that last hours. Port of constants/id/ItemId.java.
	dropCoupon2x4h = 5360042
	expCoupon2x4h  = 5211048
	expCoupon3x2h  = 5211060

	couponItemSN = 77777777 // of an item that a coupon code gives
)

// cashLife is how long a Cash Shop item lasts.
func cashLife(e cashCatalogEntry) time.Duration {
	const day = 24 * time.Hour
	switch {
	case e.Period == 1 && (e.ItemID == dropCoupon2x4h || e.ItemID == expCoupon2x4h):
		return 4 * time.Hour
	case e.Period == 1 && e.ItemID == expCoupon3x2h:
		return 2 * time.Hour
	case e.Period == 0:
		return defaultCashDays * day
	}
	return time.Duration(e.Period) * day
}

// buildCashItem is the item of a catalog entry, but for the pet behind a pet's. Use it
// only to show an item; newCashItem makes one that can be had.
func (srv *Server) buildCashItem(e cashCatalogEntry, giftFrom string) *character.Item {
	var it *character.Item
	book := srv.book()
	switch {
	case character.ItemInventoryType(e.ItemID) != character.InventoryEquip:
		it = character.NewItem(e.ItemID, 0, max(1, e.Count))
	case book == nil:
		it = character.NewEquip(e.ItemID, 0, 0)
	default:
		it = book.newEquip(e.ItemID)
	}
	it.SN = e.SN
	it.GiftFrom = giftFrom
	_ = it.CashID()
	it.SetExpiration(srv.now().Add(cashLife(e)).UnixMilli())
	// It may be traded once, in a cash trade: pets aside, and what the account shares.
	if !character.IsPet(e.ItemID) && (book == nil || !book.use(e.ItemID).accountShared) {
		it.Flag = it.Flag&^character.FlagUntradeable | karmaFlag(it)
	}
	return it
}

// newCashItem makes a Cash Shop item. A pet gets its row in the database here, without
// which it could never be let out. A failure is only logged, as in Java.
func (srv *Server) newCashItem(ctx context.Context, e cashCatalogEntry, giftFrom string) *character.Item {
	it := srv.buildCashItem(e, giftFrom)
	srv.givePetRow(ctx, it)
	return it
}

// givePetRow makes the pet of an item that is a pet.
func (srv *Server) givePetRow(ctx context.Context, it *character.Item) {
	if !character.IsPet(it.ItemID) {
		return
	}
	creator, ok := srv.store.(petCreator)
	if !ok {
		srv.log.Error("cannot make pets", "item", it.ItemID)
		return
	}
	var name string
	if book := srv.book(); book != nil {
		name, _ = book.ItemName(it.ItemID)
		name = firstPetName(name)
	}
	id, err := creator.CreatePet(ctx, name)
	if err != nil {
		srv.log.Error("could not create a pet", "item", it.ItemID, "err", err)
		return
	}
	it.PetID = id
}

// petLoader reads the pet behind an item.
type petLoader interface {
	// LoadPet returns nil for a pet that has no row. Port of client/inventory/Pet.java
	// loadFromDb.
	LoadPet(ctx context.Context, it *character.Item) (*Pet, error)
}

var _ petLoader = (*DB)(nil)

// LoadPet is client/inventory/Pet.java loadFromDb.
func (d *DB) LoadPet(ctx context.Context, it *character.Item) (*Pet, error) { return d.pet(ctx, it) }

// takePet remembers the pet of an item that comes to the player from outside of what was
// loaded with it, such as the cash inventory.
func (s *session) takePet(ctx context.Context, it *character.Item) {
	loader, ok := s.srv.store.(petLoader)
	if !ok || it.PetID < 0 {
		return
	}
	pet, err := loader.LoadPet(ctx, it)
	switch {
	case err != nil:
		s.log.Error("could not load a pet", "pet", it.PetID, "err", err)
	case pet != nil:
		s.player.keepPet(pet)
	}
}

// Port of constants/inventory/ItemConstants.java isCashStore and isMapleLife.
func isCashStore(id int32) bool { return id/10000 == 503 || id/10000 == 514 }

func isMapleLife(id int32) bool { return id/10000 == 543 && id != 5430000 }
