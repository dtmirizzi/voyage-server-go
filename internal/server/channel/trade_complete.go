package channel

import (
	"math"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// How a trade ends. Port of server/Trade.java.
//
// What a trader put in belongs to the trade until it ends. Then each side is owed what it
// gets, and takes it on its own goroutine, at the latest before it leaves the world.

// The results of Trade.TradeResult.
const (
	tradeNoResponse    = 1
	tradePartnerCancel = 2
	tradeSuccessful    = 7
	tradeUnsuccessful  = 8
	tradeUniqueLimit   = 9
	tradeExpired       = 10
	tradeAnotherMap    = 12
)

const (
	// Under this level a character may be given only so many mesos in trades.
	tradeLimitLevel = 15
	tradeMesoLimit  = 1000000

	// verdictWait is how long a side waits for the other to look at what it would get.
	verdictWait = 5 * time.Second
)

// tradeOwed is what a player gets from a trade that ended.
type tradeOwed struct {
	items   []*character.Item
	meso    int32
	packets []*packet.Writer
}

// tradeVerdict is what a side finds of what it would get.
type tradeVerdict struct {
	mesoFits, fits, uniquesFit bool
	level                      int32
	traded                     int64 // mesos taken in trades before
}

// canReceive reports whether all items fit into the player's inventories.
// Port of client/inventory/Inventory.java checkSpotsAndOwnership.
func (s *session) canReceive(items []*character.Item) bool {
	book := s.srv.book()
	type kind struct {
		id    int32
		owner string
	}
	var order []kind
	amounts := map[kind][]int{}
	for _, it := range items {
		if book.itemInfo(it.ItemID).only && it.Quantity > 1 { // checkItemRestricted
			return false
		}
		k := kind{it.ItemID, it.Owner}
		sum, seen := amounts[k]
		if !seen {
			order = append(order, k)
		}
		if seen && it.InventoryType() != character.InventoryEquip && !character.IsRechargeable(it.ItemID) {
			sum[0] += int(it.Quantity)
			continue
		}
		amounts[k] = append(sum, int(it.Quantity))
	}
	used := map[character.InventoryType]int{}
	for _, k := range order {
		t := character.ItemInventoryType(k.id)
		inv := s.player.Char.Inventory(t)
		if inv == nil {
			return false
		}
		if book.itemInfo(k.id).only && s.has(k.id) {
			return false
		}
		slotMax := int(s.slotMax(k.id))
		for _, quantity := range amounts[k] {
			if t == character.InventoryEquip {
				if inv.IsFullAfterSomeItems(0, used[t]) {
					return false
				}
				used[t] += quantity
				continue
			}
			need := 1
			if !character.IsRechargeable(k.id) {
				for _, have := range inv.ListByID(k.id) {
					if have.Owner == k.owner {
						quantity -= min(quantity, max(slotMax-int(have.Quantity), 0))
					}
				}
				need = (quantity + slotMax - 1) / slotMax
			}
			if need > 0 && inv.IsFullAfterSomeItems(need-1, used[t]) {
				return false
			}
			used[t] += need
		}
	}
	return true
}

// slotMax is the most of an item that one slot of the player's holds. Claw and Gun Mastery
// raise it for stars and bullets. Items unknown to the data stack to 100.
// Port of server/ItemInformationProvider.java getSlotMax and getExtraSlotMaxFromPlayer.
func (s *session) slotMax(itemID int32) int16 {
	most := s.srv.book().itemInfo(itemID).slotMax
	if most <= 0 {
		most = 100
		if character.ItemInventoryType(itemID) == character.InventoryEquip {
			most = 1
		}
	}
	c := s.player.Char
	var mastery int32
	switch {
	case itemID/10000 == 207 && c.Job.IsA(character.NightWalker1):
		mastery = 14100000
	case itemID/10000 == 207:
		mastery = 4100000
	case itemID/10000 == 233:
		mastery = 5200000
	default:
		return most
	}
	skill, _ := c.Skills.Get(mastery)
	return most + int16(skill.Level)*10
}

// judgeTrade looks at what the player would get.
func (s *session) judgeTrade(items []*character.Item, meso int32) tradeVerdict {
	c := s.player.Char
	v := tradeVerdict{
		mesoFits: int64(c.Meso)+int64(meso-tradeFee(meso)) <= math.MaxInt32,
		fits:     s.canReceive(items), uniquesFit: true,
		level: c.Level, traded: s.player.mesosTraded,
	}
	book := s.srv.book()
	for _, it := range items {
		if book.itemInfo(it.ItemID).only {
			inv := c.Inventory(it.InventoryType())
			v.uniquesFit = v.uniquesFit && (inv == nil || inv.FindByID(it.ItemID) == nil)
		}
	}
	return v
}

// collectTrade gives the player what it is owed.
func (s *session) collectTrade() {
	hub := economyOf(s.srv)
	id := s.player.Char.ID
	hub.mu.Lock()
	owed := hub.owed[id]
	delete(hub.owed, id)
	hub.mu.Unlock()
	for _, o := range owed {
		for _, it := range o.items {
			if !s.givePlayerItem(it) {
				s.log.Error("lost an item of a trade", "character", id, "item", it.ItemID, "quantity", it.Quantity)
			}
		}
		if o.meso > 0 {
			s.playerGainMeso(o.meso, false)
		}
		for _, w := range o.packets {
			s.send(w)
		}
	}
}

// tradeSides returns the trade's side of a player and the other one, which is nil while
// nobody has joined.
func (tr *tradeSession) tradeSides(charID int32) (self, other *tradeSide, seat byte) {
	if tr.b != nil && tr.b.charID == charID {
		return tr.b, tr.a, 1
	}
	return tr.a, tr.b, 0
}

// dropTradeLocked takes a trade out of the hub. hub.mu must be held.
func (hub *economyHub) dropTradeLocked(tr *tradeSession) {
	tr.done = true
	delete(hub.trades, tr.a.charID)
	if tr.b != nil {
		delete(hub.trades, tr.b.charID)
	}
	for id, inv := range hub.pendingTradeInvite {
		if inv.trade == tr {
			delete(hub.pendingTradeInvite, id)
		}
	}
}

// returnTradeLocked ends a trade without an exchange: each side is owed what it put in.
// The result is that of the player and of its partner. hub.mu must be held.
func (hub *economyHub) returnTradeLocked(tr *tradeSession, charID int32, mine, theirs byte, note ...[2]string) {
	self, other, seat := tr.tradeSides(charID)
	hub.dropTradeLocked(tr)
	owe := func(side *tradeSide, seat, result byte, which int) {
		o := tradeOwed{items: slices.Clone(side.items), meso: side.meso, packets: []*packet.Writer{tradeResultPacket(seat, result)}}
		for _, n := range note {
			if n[which] != "" {
				o.packets = append(o.packets, chat.ServerNotice(chat.NoticePinkText, n[which]))
			}
		}
		hub.owed[side.charID] = append(hub.owed[side.charID], o)
	}
	owe(self, seat, mine, 0)
	if other != nil {
		owe(other, 1-seat, theirs, 1)
	}
}

// cancelTrade ends the player's trade, if it is in one.
// Port of server/Trade.java cancelTrade.
func (s *session) cancelTrade(hub *economyHub, mine, theirs byte) {
	id := s.player.Char.ID
	hub.mu.Lock()
	tr := hub.trades[id]
	var partner *member
	if tr != nil {
		if _, other, _ := tr.tradeSides(id); other != nil {
			partner = other.member
		}
		hub.returnTradeLocked(tr, id, mine, theirs)
	}
	hub.mu.Unlock()
	if tr == nil {
		return
	}
	s.collectTrade()
	if partner != nil {
		partner.session.later(func(p *Player) { p.session.collectTrade() })
	}
}

// piHandleConfirm confirms the player's side, and with both confirmed completes the trade.
//
// The partner's goroutine looks at what it would get and then waits, so that neither
// inventory changes between the checks and the exchange.
//
// Port of server/Trade.java completeTrade.
func (s *session) piHandleConfirm(hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	tr := hub.trades[p.Char.ID]
	if tr == nil || tr.done || tr.b == nil {
		hub.mu.Unlock()
		return nil
	}
	selfSide, otherSide, seat := tr.tradeSides(p.Char.ID)
	selfSide.confirmed = true
	if !otherSide.confirmed {
		otherMember := otherSide.member
		hub.mu.Unlock()
		otherMember.send(tradeConfirmationPacket())
		return nil
	}
	tr.done = true // nothing is put in any more
	mine, theirs := slices.Clone(selfSide.items), slices.Clone(otherSide.items)
	myMeso, theirMeso := selfSide.meso, otherSide.meso
	partner, isCash := otherSide.member, tr.isCash
	hub.mu.Unlock()

	// ask the partner
	looked := make(chan tradeVerdict, 1)
	decided := make(chan func(*session), 1)
	var theirVerdict tradeVerdict
	answered := partner.session.post(func(op *Player) {
		looked <- op.session.judgeTrade(mine, myMeso)
		(<-decided)(op.session)
	})
	if answered {
		timeout := time.NewTimer(verdictWait)
		defer timeout.Stop()
		select {
		case theirVerdict = <-looked:
		case <-partner.session.leaving:
			answered = false
		case <-timeout.C:
			answered = false
		}
	}
	// decided is always told, or the partner would wait for ever
	then := func(op *session) { op.collectTrade() }
	defer func() { decided <- then }()

	myVerdict := s.judgeTrade(theirs, theirMeso)
	hub.mu.Lock()
	switch {
	case hub.trades[p.Char.ID] != tr: // the partner left and ended it
	case !answered:
		hub.returnTradeLocked(tr, p.Char.ID, tradeUnsuccessful, tradeUnsuccessful)
		partner.session.later(func(op *Player) { op.session.collectTrade() })
	default:
		now := s.srv.now().UnixMilli()
		expired := func(it *character.Item) bool { return it.Expiration > 0 && it.Expiration < now }
		const (
			noMeso  = "There is not enough meso inventory space to complete the trade."
			theyNo  = "Partner does not have enough meso inventory space to complete the trade."
			noRoom  = "There is not enough inventory space to complete the trade."
			theyNot = "Partner does not have enough inventory space to complete the trade."
			oneOnly = "Partner cannot hold more than one one-of-a-kind item at a time."
			daily   = "Characters under level 15 may not trade more than 1 million mesos per day."
		)
		refuse := func(my, other byte, notes ...[2]string) {
			hub.returnTradeLocked(tr, p.Char.ID, my, other, notes...)
		}
		tooMuch := func(v tradeVerdict, gets int32) bool {
			return v.traded+int64(gets) > tradeMesoLimit
		}
		var mesosTaken, theirMesosTaken int64
		switch {
		case !myVerdict.mesoFits:
			refuse(tradeUnsuccessful, tradeUnsuccessful, [2]string{noMeso, theyNo})
		case !theirVerdict.mesoFits:
			refuse(tradeUnsuccessful, tradeUnsuccessful, [2]string{theyNo, noMeso})
		case !myVerdict.fits && myVerdict.uniquesFit:
			refuse(tradeUnsuccessful, tradeUnsuccessful, [2]string{noRoom, theyNot})
		case !myVerdict.fits:
			refuse(tradeUniqueLimit, tradeUnsuccessful, [2]string{"", oneOnly})
		case !theirVerdict.fits && theirVerdict.uniquesFit:
			refuse(tradeUnsuccessful, tradeUnsuccessful, [2]string{theyNot, noRoom})
		case !theirVerdict.fits:
			refuse(tradeUnsuccessful, tradeUniqueLimit, [2]string{oneOnly, ""})
		case isCash && (slices.ContainsFunc(mine, expired) || slices.ContainsFunc(theirs, expired)):
			refuse(tradeExpired, tradeExpired)
		case !isCash && myVerdict.level < tradeLimitLevel && tooMuch(myVerdict, theirMeso):
			refuse(tradeNoResponse, tradeNoResponse)
			hub.owed[p.Char.ID] = append(hub.owed[p.Char.ID], tradeOwed{packets: []*packet.Writer{chat.ServerNotice(chat.NoticePopup, daily)}})
		case !isCash && myVerdict.level >= tradeLimitLevel && theirVerdict.level < tradeLimitLevel && tooMuch(theirVerdict, myMeso):
			refuse(tradeNoResponse, tradeNoResponse)
			hub.owed[partner.id] = append(hub.owed[partner.id], tradeOwed{packets: []*packet.Writer{chat.ServerNotice(chat.NoticePopup, daily)}})
		default:
			switch { // Java looks at one side only
			case isCash:
			case myVerdict.level < tradeLimitLevel:
				mesosTaken = int64(theirMeso)
			case theirVerdict.level < tradeLimitLevel:
				theirMesosTaken = int64(myMeso)
			}
			hub.dropTradeLocked(tr)
			exchange := func(to int32, seat byte, items []*character.Item, meso int32) {
				got := make([]*character.Item, len(items))
				for i, it := range items {
					got[i] = cloneItem(it)
					clearKarma(got[i])
				}
				hub.owed[to] = append(hub.owed[to], tradeOwed{
					items: got, meso: meso - tradeFee(meso), packets: []*packet.Writer{tradeResultPacket(seat, tradeSuccessful)},
				})
			}
			exchange(p.Char.ID, seat, theirs, theirMeso)
			exchange(partner.id, 1-seat, mine, myMeso)
			p.mesosTraded += mesosTaken
			then = func(op *session) {
				op.player.mesosTraded += theirMesosTaken
				op.collectTrade()
			}
		}
	}
	hub.mu.Unlock()
	s.collectTrade()
	return nil
}

// mayTradeWith says why a game master and another may not trade, "" if they may.
// Port of server/Trade.java inviteTrade.
func (s *session) mayTradeWith(other *member) string {
	mine, theirs := s.player.Char.GMLevel, other.gmLevel.Load()
	least := s.srv.cfg.game().MinimumGMLevelToTrade
	switch {
	case mine > 1 && theirs <= 1 && int(mine) < least:
		return "You cannot trade with non-GM characters."
	case mine <= 1 && theirs > 1 && int(theirs) < least:
		return "You cannot trade with this GM character."
	}
	return ""
}
