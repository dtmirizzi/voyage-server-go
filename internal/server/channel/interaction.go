package channel

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// =============================================================================
// Subsystem 1: Player Interaction (Trade, PlayerShop, HiredMerchant, MiniGame)
// =============================================================================

// The omok sets (one for each piece type) and the match cards. Port of constants/id/ItemId.java.
const (
	itemOmokBase   = 4080000
	itemMatchCards = 4080100
)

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
	ticks     int // runs of the invitation task it has seen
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
	at          channelKey // where it stands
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
	banned      map[string]bool // by name
	chatLog     []shopLine
	chatSlot    map[int32]byte // the seat each speaker last spoke from
}

type shopLine struct {
	charID     int32
	name, text string
}

type pastVisitor struct {
	name     string
	duration time.Duration
}

type hiredMerchant struct {
	at            channelKey // where it stands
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
	runs          int // of the schedule that closes it after a day; guarded by the hub's mu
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
	at          channelKey // where it stands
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

	progress int // 0 between matches; 1 in one, with a bit for each side whose tie was turned down
	loser    int // sent with the start of a match

	// Omok: the board, one byte a cell from 1, and the stones in the order placed
	piece       [omokCells]byte
	moves       [][2]int // cell, side
	retreatFrom int      // the side asking to withdraw its move, or noRetreat
	retreatUsed int      // which sides have had one this match

	// MatchCard
	cards                      []int32
	firstCard                  int
	ownerPoints, visitorPoints int

	ownerForfeits, visitorForfeits int
	lastVisitor                    int32
	ownerQuit, visitorQuit         bool
	nextTie                        time.Time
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
	case piAddItem, piPutItem, piRemoveItem, piBuy, piMerchantBuy, piTakeItemBack, piCloseMerchant, piMaintenanceOff:
		// isTradeOpen
		hub.mu.Lock()
		trading := hub.trades[p.Char.ID] != nil
		hub.mu.Unlock()
		if trading {
			s.enableActions()
			return nil
		}
	}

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
		return s.exitRoom(ctx, hub)

	// Personal Shop and Hired Merchant
	case piOpenStore:
		return s.openStore(ctx, hub, r, false)
	case piAddItem, piPutItem:
		return s.shopAddItem(ctx, hub, r)
	case piRemoveItem:
		return s.shopTakeBack(ctx, hub, r, false)
	case piTakeItemBack:
		return s.shopTakeBack(ctx, hub, r, true)
	case piBuy, piMerchantBuy:
		return s.shopBuy(ctx, hub, r)
	case piBanPlayer:
		return s.shopBan(hub, r)
	case piMerchantMeso:
		return s.merchantTakeMeso(ctx, hub)
	case piMerchantOrganize:
		return s.merchantOrganize(ctx, hub)
	case piMaintenanceOff:
		return s.merchantMaintenanceOff(ctx, hub)
	case piCloseMerchant:
		return s.merchantClose(ctx, hub)
	case piViewVisitors:
		return s.piHandleMerchantViewVisitors(hub)
	case piViewBlacklist:
		return s.piHandleMerchantViewBlacklist(hub)
	case piAddToBlacklist:
		return s.merchantBlacklist(hub, r, true)
	case piRemoveFromBlacklist:
		return s.merchantBlacklist(hub, r, false)

	// MiniGame (Omok & MatchCard)
	case piReady, piUnReady, piStart, piSkip, piMoveOmok, piSelectCard,
		piRequestTie, piAnswerTie, piGiveUp, piRequestRetreat, piAnswerRetreat, piExpel,
		piExitAfterGame, piCancelExitAfterGame:
		return s.piHandleMiniGame(hub, action, r)
	}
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

func (hub *economyHub) checkShopProximityLocked(at channelKey, mapID int32, pos packet.Point) bool {
	for _, sh := range hub.playerShops {
		if sh.at == at && sh.mapID == mapID && distSq(sh.pos, pos) <= 23000 {
			return false
		}
	}
	for _, hm := range hub.hiredMerchants {
		if hm.at == at && hm.mapID == mapID && distSq(hm.pos, pos) <= 23000 {
			return false
		}
	}
	return true
}

func (s *session) piHandleCreate(ctx context.Context, hub *economyHub, r *packet.Reader) error {
	p := s.player
	createType := r.ReadUnsignedByte()
	look := charLookBytes(p)
	if p.Char.HP <= 0 {
		s.send(miniRoomErrorPacket(4))
		return nil
	}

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

	case 4, 5: // a personal shop or a hired merchant
		return s.createShop(ctx, hub, r)

	case 1, 2: // Omok (1) or MatchCard (2)
		if status := s.miniroomStatus(true); status > 0 {
			s.send(miniRoomErrorPacket(status))
			return nil
		}
		desc := r.ReadLengthPrefixedString()
		hasPass := r.ReadUnsignedByte()
		pass := ""
		if hasPass != 0 {
			pass = r.ReadLengthPrefixedString()
		}
		// the piece or card set, which the player must own
		kind, limit, item := r.ReadSignedByte(), int8(11), int32(itemOmokBase)
		if createType == 2 {
			limit, item = 2, itemMatchCards
		}
		piece := byte(max(0, min(kind, limit)))
		if createType == 1 {
			item += int32(piece)
		}
		if p.Char.Inventory(character.ItemInventoryType(item)).CountByID(item) < 1 {
			s.send(miniRoomErrorPacket(6))
			return nil
		}
		hub.mu.Lock()
		if hub.isBusyLocked(p.Char.ID) {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(13))
			return nil
		}
		g := &miniGame{
			at:          channelKey{p.world, p.channel},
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
			loser:       1,
			retreatFrom: noRetreat,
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
		s.broadcastOnMap(miniGameBoxPacket(g, 1, false))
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
	return s.openStore(ctx, hub, r, true)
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
	if tv == nil || tv.mapID != p.Map.ID() || target.channel != p.channel {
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
	if shop, ok := hub.playerShops[objID]; ok && shop.mapID == p.Map.ID() && shop.at == (channelKey{p.world, p.channel}) {
		s.visitShop(hub, shop)
		return nil
	}

	// 3. HiredMerchant
	if hm, ok := hub.hiredMerchants[objID]; ok && hm.open && hm.mapID == p.Map.ID() && hm.at == (channelKey{p.world, p.channel}) {
		s.visitMerchant(hub, hm)
		return nil
	}

	// 4. MiniGame
	if g, ok := hub.miniGames[objID]; ok && g.mapID == p.Map.ID() && g.at == (channelKey{p.world, p.channel}) {
		s.visitMiniGame(hub, g, r)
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
		s.shopChat(hub, shop, msg)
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
		hub.mu.Unlock()
		s.leavePlayerShop(hub, shop)
		return nil
	}

	// 3. HiredMerchant exit
	if hm := hub.merchantByChar[p.Char.ID]; hm != nil {
		hub.mu.Unlock()
		return s.leaveMerchant(ctx, hub, hm, false)
	}

	// 4. MiniGame exit (the player leaves the map or the game)
	if g := hub.miniGameByChar[p.Char.ID]; g != nil {
		s.leaveMiniGame(hub, g, true)
		return nil
	}
	hub.mu.Unlock()
	return nil
}

func (s *session) broadcastOnMap(w *packet.Writer) {
	s.send(w)
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.othersOnMap(s.player, func(o *member, _ *view) { o.send(w) })
}
