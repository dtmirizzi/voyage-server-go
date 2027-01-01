package channel

import (
	"context"
	"math"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Shops of NPCs. Port of server/Shop.java and server/ShopFactory.java.
//
// The client's window waits for one answer to each request, and a second one is an error to
// it.

// ItemStore is what a Store can have besides: what is for sale and what monsters drop. *DB
// implements it. Without it there are no shops, and monsters drop nothing.
type ItemStore interface {
	// Shop returns the shop with an id, or with byNPC that of an NPC. It returns nil if there
	// is none.
	Shop(ctx context.Context, id int32, byNPC bool) (*Shop, error)
	MobDrops(ctx context.Context, mobID int32) ([]MobDrop, error)
	// GlobalDrops returns what every monster can drop.
	GlobalDrops(ctx context.Context) ([]GlobalDrop, error)
	SavePet(ctx context.Context, pet Pet) error
	// AddNX adds to an account's NX credit.
	AddNX(ctx context.Context, accountID, amount int32) error
}

// Shop is what an NPC sells, in the order of its rows.
type Shop struct {
	ID, NPC int32
	Items   []ShopItem
}

// ShopItem is one thing for sale, for mesos or else for Perfect Pitch.
type ShopItem struct{ ItemID, Price, Pitch int32 }

type shopCache struct{ byID, byNPC onceMap[int32, *Shop] }

const itemPerfectPitch = 4310000

// What a shop answers. Port of the codes of tools/PacketCreator.java shopTransaction.
const (
	shopBought    = 0
	shopNoMesos   = 2
	shopNoSpace   = 3
	shopCantSell  = 5
	shopError     = 6
	shopSold      = 8
	shopNoPitches = 0x0D
)

// rechargeables are what every shop refills: they are listed without a price where they are
// not for sale. Port of the static part of server/Shop.java.
var rechargeables = func() (ids []int32) {
	for id := int32(2070000); id <= 2070016; id++ { // stars
		if id != 2070014 { // Devil Rain, which does not exist
			ids = append(ids, id)
		}
	}
	ids = append(ids, 2331000, 2332000, 2070018)
	for id := int32(2330000); id <= 2330005; id++ { // bullets
		ids = append(ids, id)
	}
	return ids
}()

// shop returns the shop with an id, or with byNPC that of an NPC, or nil.
func (srv *Server) shop(id int32, byNPC bool) *Shop {
	store, ok := srv.store.(ItemStore)
	if !ok || srv.book() == nil {
		return nil
	}
	cache := &srv.shops.byID
	if byNPC {
		cache = &srv.shops.byNPC
	}
	sh, err := cache.get(id, func() (*Shop, error) {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		sh, err := store.Shop(ctx, id, byNPC)
		if sh == nil || err != nil {
			return nil, err
		}
		full := *sh
		full.Items = slices.Clone(sh.Items)
		for _, id := range rechargeables {
			if !slices.ContainsFunc(sh.Items, func(it ShopItem) bool { return it.ItemID == id }) {
				full.Items = append(full.Items, ShopItem{ItemID: id})
			}
		}
		return &full, nil
	})
	if err != nil {
		srv.log.Error("could not load a shop", "shop", id, "npc", byNPC, "err", err)
	}
	return sh
}

// openShop shows the player a shop. Port of server/Shop.java sendShop.
func (s *session) openShop(sh *Shop) {
	s.player.shop = sh
	s.send(shopWindow(s.srv.book(), sh, s.slotMax))
}

// Port of tools/PacketCreator.java getNPCShop.
func shopWindow(book *questBook, sh *Shop, slotMax func(int32) int16) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_OPEN_NPC_SHOP)
	w.WriteInt(sh.NPC)
	w.WriteShort(len(sh.Items))
	for _, it := range sh.Items {
		w.WriteInt(it.ItemID)
		w.WriteInt(it.Price)
		if it.Price == 0 {
			w.WriteInt(it.Pitch)
		} else {
			w.WriteInt(0)
		}
		w.WriteLong(0) // when it expires, and a level
		if character.IsRechargeable(it.ItemID) {
			w.WriteDouble(book.use(it.ItemID).unitPrice)
		} else {
			w.WriteShort(1)
		}
		w.WriteShort(int(slotMax(it.ItemID)))
	}
	return w
}

func (s *session) answerShop(code int) {
	w := packet.NewOpcodeWriter(opcodes.Send_CONFIRM_SHOP_TRANSACTION)
	w.WriteByteInt(code)
	s.send(w)
}

// handleShop buys, sells, recharges or leaves.
// Port of net/server/channel/handlers/NPCShopHandler.java.
func (s *session) handleShop(p *packet.Reader) {
	mode, sh := p.ReadSignedByte(), s.player.shop
	if sh == nil && mode >= 0 && mode <= 2 {
		s.enableActions()
		return
	}
	switch mode {
	case 0:
		slot, id, quantity := p.ReadShort(), p.ReadInt(), p.ReadShort()
		if quantity < 1 {
			s.autobanAlert(abPacketEdit, s.player.Char.Name+" tried to packet edit a npc shop.")
			s.log.Warn("bought less than one", "character", s.player.Char.ID, "item", id, "quantity", quantity)
			s.close()
			return
		}
		s.answerShop(s.buy(sh, slot, id, quantity))
	case 1:
		slot, id, quantity := p.ReadShort(), p.ReadInt(), p.ReadShort()
		s.answerShop(s.sell(s.player.Char.Inventory(character.ItemInventoryType(id)), slot, quantity))
	case 2:
		s.answerShop(s.recharge(p.ReadShort()))
	case 3:
		s.player.shop = nil
	}
}

// buy is the port of server/Shop.java buy. Java can also take Golden Maple Leaves for mesos,
// but looks for them among the cash items, where they never are.
//
// Stars and bullets come as a full stack for the price of one, however many are asked for.
func (s *session) buy(sh *Shop, slot int16, id int32, quantity int16) int {
	if slot < 0 || int(slot) >= len(sh.Items) || sh.Items[slot].ItemID != id {
		return shopError
	}
	c, it, stars := s.player.Char, sh.Items[slot], character.IsRechargeable(id)
	if character.ItemInventoryType(id) == character.InventoryEquip && quantity != 1 || character.IsPet(id) {
		return shopError // Java fails
	}
	cost := func(price int32) int32 {
		return int32(min(float64(float32(price)*float32(quantity)), math.MaxInt32))
	}
	var amount int32
	switch {
	case it.Price > 0:
		if amount = cost(it.Price); c.Meso < amount {
			return shopNoMesos
		}
	case it.Pitch > 0:
		if amount = cost(it.Pitch); int64(c.Inventory(character.InventoryEtc).CountByID(itemPerfectPitch)) < int64(amount) {
			return shopNoPitches
		}
	default:
		return shopError
	}
	if !s.hasSpace(id, quantity, "") {
		return shopNoSpace
	}
	if stars {
		quantity = s.slotMax(id)
	}
	if !s.give(id, quantity) {
		return shopNoSpace
	}
	if it.Price <= 0 {
		s.takeByID(character.InventoryEtc, itemPerfectPitch, amount, false)
		return shopBought
	}
	if stars {
		amount = it.Price
	}
	s.addMeso(-amount, false, false)
	return shopBought
}

// sell is the port of server/Shop.java sell.
func (s *session) sell(inv *character.Inventory, slot, quantity int16) int {
	if quantity == 0 {
		quantity = 1
	} else if quantity < 0 {
		return shopError
	}
	if inv == nil || inv.Item(slot) == nil {
		return shopCantSell
	}
	it := inv.Item(slot)
	id := it.ItemID
	if character.IsRechargeable(id) {
		quantity = it.Quantity
	} else if it.Quantity < quantity {
		return shopCantSell
	}
	s.take(inv, it, quantity, false)
	if mesos := s.srv.book().use(id).sellPrice(id, quantity); mesos > 0 {
		s.addMeso(mesos, false, false)
	}
	return shopSold
}

// recharge is the port of server/Shop.java recharge.
func (s *session) recharge(slot int16) int {
	c := s.player.Char
	it := c.Inventory(character.InventoryUse).Item(slot)
	if it == nil || !character.IsRechargeable(it.ItemID) {
		return shopError
	}
	slotMax := s.slotMax(it.ItemID)
	if it.Quantity >= slotMax {
		return shopError
	}
	price := int32(math.Ceil(s.srv.book().use(it.ItemID).unitPrice * float64(slotMax-it.Quantity)))
	if c.Meso < price {
		return shopNoMesos
	}
	it.Quantity = slotMax
	s.refresh(it)
	s.addMeso(-price, false, true)
	return shopSold
}

// Shop is the port of server/Shop.java createFromDB, without the stars that it adds.
func (d *DB) Shop(ctx context.Context, id int32, byNPC bool) (*Shop, error) {
	query := "SELECT shopid, npcid FROM shops WHERE shopid = ?"
	if byNPC {
		query = "SELECT shopid, npcid FROM shops WHERE npcid = ? LIMIT 1"
	}
	var sh Shop
	if ok, err := d.one(ctx, []any{&sh.ID, &sh.NPC}, query, id); !ok || err != nil {
		return nil, err
	}
	err := d.each(ctx, func(row character.Row) error {
		var it ShopItem
		err := row.Scan(&it.ItemID, &it.Price, &it.Pitch)
		sh.Items = append(sh.Items, it)
		return err
	}, "SELECT itemid, price, pitch FROM shopitems WHERE shopid = ? ORDER BY position DESC", sh.ID)
	if err != nil {
		return nil, err
	}
	return &sh, nil
}

// SavePet is the port of client/inventory/Pet.java saveToDb.
func (d *DB) SavePet(ctx context.Context, p Pet) error {
	_, err := d.sql.ExecContext(ctx, "UPDATE pets SET name = ?, level = ?, closeness = ?, fullness = ?, summoned = ?, flag = ? WHERE petid = ?",
		p.Name, p.Level, p.Tameness, p.Fullness, p.Summoned, p.Attribute, p.ID)
	return err
}

// AddNX is the port of gainCash and save in server/CashShop.java, at once.
func (d *DB) AddNX(ctx context.Context, accountID, amount int32) error {
	_, err := d.sql.ExecContext(ctx, "UPDATE accounts SET nxCredit = COALESCE(nxCredit, 0) + ? WHERE id = ?", amount, accountID)
	return err
}
