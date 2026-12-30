package channel

import (
	"math"
	"slices"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

func notice(text string) string { return wire(chat.ServerNotice(chat.NoticePopup, text)) }

// has checks that one of the packets got is the one wanted.
func (r *room) has(what string, got []string, want string) {
	r.t.Helper()
	if !slices.Contains(got, want) {
		r.t.Errorf("%s: no %s in %v", what, want, got)
	}
}

func (r *room) change(id int32, f func(p *Player)) {
	r.t.Helper()
	inspectPlayer(r.t, r.ts, id, func(p *Player) bool { f(p); return true })
}

// PlayerInteractionHandler.java ADD_ITEM and PUT_ITEM, BUY, and PlayerShop.java buy.
func TestShopRefusalsAndSellingOut(t *testing.T) {
	t.Parallel()
	r := freeMarket(t)
	add := func(slot, bundles, per int16, price int32) []string {
		return r.do(r.a, piAddItem, int8(4), slot, bundles, per, price)
	}
	r.has("no shop", add(1, 1, 1, 10), notice("You can't sell without owning a shop."))
	r.change(keeper, func(p *Player) {
		bound := character.NewItem(4000001, 2, 1)
		bound.Flag = character.FlagUntradeable
		p.Char.Inventory(character.InventoryEtc).AddItemFromDB(bound)
		p.Char.Inventory(character.InventoryEtc).AddItemFromDB(character.NewItem(4000003, 3, 1))
	})
	r.do(r.a, piCreate, int8(4), "wares", int8(0), int16(1), int32(shopPermit))
	r.has("untradeable", add(2, 1, 1, 10), notice(msgShopItem))
	r.has("nothing there", add(9, 1, 1, 10), notice(msgShopItem))
	r.has("more than there is", add(1, 101, 1, 10), notice(msgShopItem))
	add(1, 1, 1, 0) // no price: nothing happens
	r.has("a cash item", r.do(r.a, piAddItem, int8(5), int16(1), int16(1), int16(1), int32(10)),
		notice("Cash items are not allowed to be sold on the Player Store."))
	add(1, 5, 2, 1000)
	add(3, 1, 1, 7)
	if r.etc(keeper) != 90 {
		t.Fatalf("keeper has %d", r.etc(keeper))
	}
	r.do(r.a, piOpenStore)
	permits := inspectPlayer(t, r.ts, keeper, func(p *Player) int { return p.Char.Inventory(character.InventoryCash).CountByID(shopPermit) })
	if permits != 0 {
		t.Errorf("the permit is not used up: %d", permits)
	}
	r.has("add to an open shop", add(1, 1, 1, 10), notice("You can't sell it anymore."))

	id := locked(r, func() int32 { return r.hub.playerShopByChar[keeper].objID })
	said(r.a)
	r.do(r.b, piVisit, id)
	r.change(visitor, func(p *Player) { p.Char.Meso = 100 })
	r.has("too dear", r.do(r.b, piBuy, int8(0), int16(1)), notice("You don't have enough mesos to purchase this item."))
	r.change(visitor, func(p *Player) { p.Char.Meso = 1_000_000 })
	r.change(keeper, func(p *Player) { p.Char.Meso = math.MaxInt32 - 10 })
	r.has("the owner is full", r.do(r.b, piBuy, int8(0), int16(1)),
		notice("Transaction failed since the shop owner can't hold any more mesos."))
	r.change(keeper, func(p *Player) { p.Char.Meso = 0 })
	said(r.a)
	r.do(r.b, piBuy, int8(0), int16(5))
	got := r.do(r.b, piBuy, int8(1), int16(1))
	r.has("the visitor is put out", got, wire(tradeResultPacket(1, 3)))
	r.has("sold out", said(r.a), notice("Your items are sold out, and therefore your shop is closed."))
	if locked(r, func() int { return len(r.hub.playerShops) + len(r.hub.playerShopByChar) }) != 0 {
		t.Error("the shop stays")
	}
	if r.meso(keeper) != 5007 {
		t.Errorf("keeper has %d mesos", r.meso(keeper))
	}
}

// HiredMerchant.java closeShop keeps the mesos, which FredrickProcessor.java gives back with
// what the merchant still had.
func TestMerchantTakeBackAndFredrick(t *testing.T) {
	t.Parallel()
	r := freeMarket(t)
	ore := func(slot int16, quantity int16) {
		r.change(keeper, func(p *Player) {
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(character.NewItem(4000000, slot, quantity))
		})
	}
	r.do(r.a, piCreate, int8(5), "ore", int8(0), int16(2), int32(hirePermit))
	r.do(r.a, piPutItem, int8(4), int16(1), int16(10), int16(10), int32(1000))
	if r.etc(keeper) != 0 {
		t.Fatalf("keeper has %d", r.etc(keeper))
	}
	// a full tab: nothing to take it back into
	for slot := int16(1); slot <= 22; slot++ {
		ore(slot, 100)
	}
	r.has("no room", r.do(r.a, piTakeItemBack, int16(0)),
		notice("Have a slot available on your inventory to claim back the item."))
	if rows, err := r.hub.store.LoadMerchantItems(t.Context(), keeper); err != nil || len(rows) != 1 || rows[0].Bundles != 10 {
		t.Fatalf("kept %v %v", rows, err)
	}
	r.do(r.a, piExit) // never opened: what is in it waits at Fredrick's
	if locked(r, func() int { return len(r.hub.hiredMerchants) + len(r.hub.merchantByOwner) }) != 0 {
		t.Fatal("the merchant stays")
	}
	if err := r.hub.store.SetMerchantMesos(t.Context(), keeper, 500); err != nil {
		t.Fatal(err)
	}
	fredrick := func() []string { return sends(r.a, req(opcodes.Recv_FREDRICK_ACTION, int8(0x1A))) }
	r.has("no room at Fredrick's", fredrick(), wire(fredrickMessagePacket(0x22)))
	r.change(keeper, func(p *Player) {
		inv := p.Char.Inventory(character.InventoryEtc)
		for slot := int16(1); slot <= 22; slot++ {
			_ = inv.RemoveItem(slot, 100, false)
		}
		p.Char.Meso = math.MaxInt32
	})
	r.has("too many mesos", fredrick(), wire(fredrickMessagePacket(0x1F)))
	r.change(keeper, func(p *Player) { p.Char.Meso = 100 })
	r.has("given back", fredrick(), wire(fredrickMessagePacket(0x1E)))
	if r.etc(keeper) != 100 || r.meso(keeper) != 600 {
		t.Errorf("got %d items, %d mesos", r.etc(keeper), r.meso(keeper))
	}
	if got := fredrick(); !slices.Contains(got, wire(fredrickMessagePacket(0x1E))) || r.etc(keeper) != 100 {
		t.Errorf("twice: %v, %d items", got, r.etc(keeper))
	}
}

// MiniGame.java: records, scores, ties, withdrawing a move and leaving.
func TestOmokScoresAndRecords(t *testing.T) {
	t.Parallel()
	r := freeMarket(t)
	r.do(r.a, piCreate, int8(1), "play", int8(0), int8(0))
	g := locked(r, func() *miniGame { return r.hub.miniGameByChar[keeper] })
	if g == nil {
		t.Fatal("no room")
	}
	r.do(r.b, piVisit, g.objID, int8(0))
	said(r.a)
	records := func() (character.MiniGameRecord, character.MiniGameRecord) {
		rec := func(id int32) character.MiniGameRecord {
			return inspectPlayer(t, r.ts, id, func(p *Player) character.MiniGameRecord { return p.Char.Omok })
		}
		return rec(keeper), rec(visitor)
	}
	scores := func() [2]int32 { return locked(r, func() [2]int32 { return [2]int32{g.ownerScore, g.visitorScore} }) }
	start := func() {
		r.do(r.a, piStart)
		said(r.b)
	}
	move := func(c int, x, y int32) {
		who, piece := r.a, int8(1)
		if c == 1 {
			who, piece = r.b, 2
		}
		r.do(who, piMoveOmok, x, y, piece)
	}

	// five in a row
	start()
	for x := range int32(5) {
		move(0, x, 0)
		if x < 4 {
			move(1, x, 1)
		}
	}
	a, b := records()
	if a.Wins != 1 || b.Losses != 1 || scores() != [2]int32{50, 15} {
		t.Errorf("won: %+v %+v %v", a, b, scores())
	}
	// giving up costs 15
	start()
	r.do(r.b, piGiveUp)
	a, b = records()
	if a.Wins != 2 || b.Losses != 2 || scores() != [2]int32{100, 0} {
		t.Errorf("gave up: %+v %+v %v", a, b, scores())
	}
	// a tie is worth 10, once in five minutes; a tie turned down is not asked again
	start()
	said(r.a)
	r.do(r.a, piRequestTie)
	said(r.b)
	r.do(r.b, piAnswerTie, int8(0))
	r.says("turned down", said(r.a), miniGameSimplePacket(piAnswerTie))
	r.do(r.a, piRequestTie)
	if got := said(r.b); slices.Contains(got, wire(miniGameSimplePacket(piRequestTie))) {
		t.Errorf("asked again: %v", got)
	}
	r.do(r.b, piRequestTie)
	said(r.a)
	r.do(r.a, piAnswerTie, int8(1))
	a, b = records()
	if a.Ties != 1 || b.Ties != 1 || scores() != [2]int32{110, 10} {
		t.Errorf("tied: %+v %+v %v", a, b, scores())
	}
	// withdrawing takes back to the asker's last stone, once a match
	start()
	move(0, 7, 7)
	move(1, 8, 8)
	said(r.a)
	r.do(r.a, piRequestRetreat)
	said(r.b)
	got := r.do(r.b, piAnswerRetreat, int8(1))
	r.says("withdrawn", got, miniGameRetreatResultPacket(true, 2, 0))
	move(0, 7, 7)
	said(r.b)
	if got := r.do(r.a, piRequestRetreat); slices.Contains(said(r.b), wire(miniGameSimplePacket(piRequestRetreat))) {
		t.Errorf("withdrawn twice: %v", got)
	}
	// leaving after the game, asked for during it
	r.do(r.b, piExitAfterGame)
	r.do(r.a, piGiveUp)
	if locked(r, func() *member { return g.visitorMember }) != nil {
		t.Error("the visitor stays")
	}
	a, b = records()
	if b.Wins != 1 || a.Losses != 1 {
		t.Errorf("after giving up: %+v %+v", a, b)
	}
}

// MiniGame.java shuffleList, setOwnerPoints and setVisitorPoints.
func TestMatchCardToTheEnd(t *testing.T) {
	t.Parallel()
	r := freeMarket(t)
	r.do(r.a, piCreate, int8(2), "cards", int8(0), int8(0))
	g := locked(r, func() *miniGame { return r.hub.miniGameByChar[keeper] })
	if g == nil {
		t.Fatal("no room")
	}
	r.do(r.b, piVisit, g.objID, int8(0))
	r.do(r.a, piStart)
	cards := locked(r, func() []int32 { return slices.Clone(g.cards) })
	if len(cards) != 12 {
		t.Fatalf("cards %v", cards)
	}
	for card := range int32(6) {
		first := int8(slices.Index(cards, card))
		second := int8(len(cards) - 1 - slices.Index(reversed(cards), card))
		r.do(r.a, piSelectCard, int8(1), first)
		r.do(r.a, piSelectCard, int8(0), second)
	}
	rec := inspectPlayer(t, r.ts, keeper, func(p *Player) character.MiniGameRecord { return p.Char.MatchCard })
	if rec.Wins != 1 || locked(r, func() int { return g.progress }) != 0 {
		t.Errorf("record %+v", rec)
	}
}

func reversed(s []int32) []int32 {
	out := slices.Clone(s)
	slices.Reverse(out)
	return out
}
