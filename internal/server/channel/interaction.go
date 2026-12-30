package channel

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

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
	banned      map[int32]bool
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
		if hub.isBusyLocked(p.Char.ID) || !hub.checkShopProximityLocked(channelKey{p.world, p.channel}, p.Map.ID(), p.Position) {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(13))
			return nil
		}
		shop := &playerShop{
			at:          channelKey{p.world, p.channel},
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
		if hub.isBusyLocked(p.Char.ID) || hub.merchantByOwner[p.Char.ID] != nil || !hub.checkShopProximityLocked(channelKey{p.world, p.channel}, p.Map.ID(), p.Position) {
			hub.mu.Unlock()
			s.send(miniRoomErrorPacket(13))
			return nil
		}
		hm := &hiredMerchant{
			at:            channelKey{p.world, p.channel},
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
		hm.runs = s.srv.merchantStartRuns(hub)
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
	if hm, ok := hub.hiredMerchants[objID]; ok && hm.mapID == p.Map.ID() && hm.at == (channelKey{p.world, p.channel}) {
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
	if g, ok := hub.miniGames[objID]; ok && g.mapID == p.Map.ID() && g.at == (channelKey{p.world, p.channel}) {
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

func (s *session) broadcastOnMap(w *packet.Writer) {
	s.send(w)
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.othersOnMap(s.player, func(o *member, _ *view) { o.send(w) })
}
