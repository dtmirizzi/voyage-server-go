package channel

import (
	"context"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// ---- invitations

// inviteLasts is the count of InvitationTask runs that an invitation survives: the next one
// drops it. Port of net/server/coordinator/world/InviteCoordinator.java runTimeoutSchedule.
const inviteLasts = 5

// ageInvites counts a run against every invitation and drops those that are too old.
func ageInvites[V any](invites map[int32]V, age func(*V) *int) {
	for id, inv := range invites {
		if ticks := age(&inv); *ticks > inviteLasts {
			delete(invites, id)
		} else {
			*ticks++
			invites[id] = inv
		}
	}
}

func (srv *Server) expireInvitations() {
	trades := economyOf(srv)
	trades.mu.Lock()
	ageInvites(trades.pendingTradeInvite, func(v **tradeInvite) *int { return &(*v).ticks })
	trades.mu.Unlock()

	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	plain := func(v *socialInvite) *int { return &v.ticks }
	ageInvites(hub.partyInvites, plain)
	ageInvites(hub.guildInvites, plain)
	ageInvites(hub.allianceInvites, plain)
	ageInvites(hub.messengerInvites, plain)
	ageInvites(hub.familyInvites, plain)
	ageInvites(hub.summonInvites, func(v *socialSummonInvite) *int { return &v.ticks })
}

// ---- the scrolling message, which a boss's HP bar takes the place of

// serverMessageHidden is the count of ServerMessageTask runs that the message stays away
// after a boss's HP was last shown. Port of World.java runDisabledServerMessagesSchedule.
const serverMessageHidden = 4

// hideServerMessage takes the scrolling message away, if it is there. srv.mu must be held.
// Port of client/Client.java announceDisableServerMessage.
func hideServerMessage(m *member) {
	if !m.quiet {
		m.send(serverMessage(""))
	}
	m.quiet, m.quietFor = true, 0
}

// endBossBar forgets the boss a player was shown and brings the message back. srv.mu must be
// held. Port of client/Character.java resetPlayerAggro.
func endBossBar(m *member) {
	m.boss, m.bossAt = nil, time.Time{}
	if m.quiet {
		m.quiet = false
		m.send(serverMessage(m.session.ch.ServerMessage()))
	}
}

func (srv *Server) restoreServerMessages() {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, m := range srv.players {
		switch {
		case !m.quiet:
		case m.quietFor >= serverMessageHidden:
			m.quiet = false
			m.send(serverMessage(m.session.ch.ServerMessage()))
		default:
			m.quietFor++
		}
	}
}

// ---- damage that a map does

// The maps that buffMapProtection knows. Port of constants/id/MapId.java.
const (
	mapOrbisTowerBottom = 200082300
	mapInternetCafe     = 193000000
	mapElNath           = 211000000
	mapAquarium         = 230000000
)

func (srv *Server) damageByMaps() {
	for _, m := range srv.everyone() {
		m.session.post(func(p *Player) { p.session.takeMapDamage() })
	}
}

// takeMapDamage is one run of CharacterHpDecreaseTask: on a map that drains HP, every second
// one takes some, unless the player wears what protects there. Port of
// World.java runPlayerHpDecreaseSchedule and client/Character.java doHurtHp.
func (s *session) takeMapDamage() {
	me := s.player
	m := mapData(me.Map)
	if m == nil || m.DecHP <= 0 {
		me.mapDamageRuns = 0
		return
	}
	if me.chat.inCashShop { // isAwayFromWorld
		return
	}
	if me.mapDamageRuns = (me.mapDamageRuns + 1) % mapDamageCount; me.mapDamageRuns != 0 {
		return
	}
	worn := me.Char.Inventory(character.InventoryEquipped)
	if m.ProtectItem > 0 && worn.FindByID(int32(m.ProtectItem)) != nil || me.protectedFrom(int32(m.ID), int32(m.ReturnMap)) {
		return
	}
	s.applyDamageHPMP(-int32(m.DecHP), 0)
}

// protectedFrom is the port of client/Character.java buffMapProtection: a thawing potion, or
// shoes with spikes, against the cold or the water.
func (p *Player) protectedFrom(mapID, returnMap int32) bool {
	cold := returnMap == mapElNath && mapID != mapOrbisTowerBottom || returnMap == mapInternetCafe
	if value, ok := p.buffValue(buffMapProtection); ok {
		if value == 1 && cold {
			return true
		}
		return value == 2 && (returnMap == mapAquarium || mapID == mapOrbisTowerBottom)
	}
	return cold && slices.ContainsFunc(p.Char.Inventory(character.InventoryEquipped).Items(),
		func(it *character.Item) bool { return it.Flag&character.FlagCold != 0 })
}

// ---- items and skills that run out

// petSnail is the only pet that goes when its time is up, with USE_ERASE_PET_ON_EXPIRATION
// off as in config.yaml. Port of constants/inventory/ItemConstants.java isExpirablePet.
const petSnail = 5000054

func (srv *Server) expireEveryonesItems() {
	for _, m := range srv.everyone() {
		m.session.post(func(p *Player) { p.session.expireItemsAndSkills() })
	}
}

// Port of tools/PacketCreator.java itemExpired.
func itemExpired(itemID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO)
	w.WriteByteInt(2)
	w.WriteInt(itemID)
	return w
}

// expireItemsAndSkills takes away what has run out. A locked item only loses its lock.
// Port of the task in client/Character.java expirationTask. Coupon rates are not ported.
func (s *session) expireItemsAndSkills() {
	me := s.player
	now := s.srv.now().UnixMilli()
	for _, id := range me.Char.Skills.IDs() {
		if skill, ok := me.Char.Skills.Get(id); ok && skill.Expiration != -1 && skill.Expiration < now {
			s.changeSkill(id, character.Skill{Level: -1, Expiration: -1})
		}
	}
	for _, inv := range me.Char.Inventories() {
		var gone []*character.Item
		for _, it := range inv.Items() {
			switch {
			case it.Expiration == -1 || it.Expiration >= now:
			case it.Flag&character.FlagLock != 0:
				it.Flag &^= character.FlagLock
				it.SetExpiration(-1)
				me.unsaved = true
				s.refresh(it)
			case !character.IsPet(it.ItemID):
				s.send(itemExpired(it.ItemID))
				gone = append(gone, it)
			default:
				s.putAwayPet(it)
				if it.ItemID == petSnail {
					s.send(itemExpired(it.ItemID))
					gone = append(gone, it)
				} else {
					it.SetExpiration(-1)
					me.unsaved = true
					s.refresh(it)
				}
			}
		}
		if len(gone) == 0 {
			continue
		}
		replaced := make([]int32, len(gone))
		for i, it := range gone {
			replaced[i] = it.ItemID
			s.take(inv, it, it.Quantity, true)
		}
		if inv.Type() == character.InventoryEquipped {
			s.equipChanged()
		}
		for _, id := range replaced {
			s.replaceExpired(id)
		}
	}
}

// replaceExpired gives what takes the place of an item that ran out, if its data names one.
// Port of server/ItemInformationProvider.java getReplaceOnExpire.
func (s *session) replaceExpired(itemID int32) {
	book := s.srv.book()
	if book == nil {
		return
	}
	n := book.item(itemID)
	if n == nil {
		return
	}
	next := int32(data.GetIntConvertPath("info/replace/itemid", n, 0))
	if next <= 0 {
		return
	}
	if msg := data.GetStringPathDefault("info/replace/msg", n, ""); msg != "" {
		s.tell(chat.NoticeType(0), msg)
	}
	s.give(next, 1)
}

// ---- hired merchants

// merchantRuns is the count of HiredMerchantTask runs that a merchant stays open for:
// 24 hours. Port of World.java runHiredMerchantSchedule.
const (
	merchantRuns          = 144
	merchantScheduleSlack = 5 * time.Minute
)

// merchantStartRuns is what a new merchant starts counting from: 1 if the schedule ran more
// than five minutes ago. hub.mu must be held. Port of World.java registerHiredMerchant.
func (srv *Server) merchantStartRuns(hub *economyHub) int {
	last := hub.merchantRun
	if last.IsZero() {
		last = srv.started
	}
	if srv.now().Sub(last) > merchantScheduleSlack {
		return 1
	}
	return 0
}

func (srv *Server) runMerchantSchedule(ctx context.Context) {
	hub := economyOf(srv)
	hub.mu.Lock()
	hub.merchantRun = srv.now()
	var expired []*hiredMerchant
	for _, hm := range hub.hiredMerchants {
		if hm.runs <= merchantRuns {
			hm.runs++
		} else {
			expired = append(expired, hm)
		}
	}
	hub.mu.Unlock()
	for _, hm := range expired {
		// An owner who is here closes it on its own goroutine.
		owner, _ := srv.findOnlineByID(hm.ownerMember.world, hm.ownerID)
		if owner != nil && owner.session.post(func(p *Player) {
			ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
			defer cancel()
			srv.forceCloseMerchant(ctx, hm, p)
		}) {
			continue
		}
		srv.forceCloseMerchant(ctx, hm, nil)
	}
}

// forceCloseMerchant closes a merchant whose time is up. What it has left is kept for
// Fredrick, unless its owner is managing it and has room for all of it. owner is the owner's
// player if this runs on its goroutine, else nil.
// Port of server/maps/HiredMerchant.java forceClose, closeOwnerMerchant and closeShop.
func (srv *Server) forceCloseMerchant(ctx context.Context, hm *hiredMerchant, owner *Player) {
	hub := economyOf(srv)
	hub.mu.Lock()
	if hub.hiredMerchants[hm.objID] != hm { // closed meanwhile
		hub.mu.Unlock()
		return
	}
	managing := owner != nil && hub.merchantByChar[hm.ownerID] == hm
	delete(hub.hiredMerchants, hm.objID)
	delete(hub.merchantByOwner, hm.ownerID)
	if hub.merchantByChar[hm.ownerID] == hm {
		delete(hub.merchantByChar, hm.ownerID)
	}
	visitors := hm.visitors
	for i, v := range visitors {
		if v != nil {
			delete(hub.merchantByChar, v.charID)
			hm.visitors[i] = nil
		}
	}
	rows := merchantRowsLocked(hm)
	hm.open, hm.items = false, nil
	hub.mu.Unlock()

	for i, v := range visitors {
		if v != nil {
			v.member.send(leaveHiredMerchantPacket(byte(i+1), 0x11))
			v.member.send(miniRoomErrorPacket(0x12)) // PacketCreator.java hiredMerchantMaintenanceMessage
		}
	}
	at := fieldKey{hm.ownerMember.world, hm.ownerMember.channel, hm.mapID, 0}
	srv.mu.Lock()
	srv.onField(at, func(o *member, _ *view) { o.send(removeHiredMerchantBoxPacket(hm.ownerID)) })
	srv.mu.Unlock()

	if managing {
		s := owner.session
		s.send(hiredMerchantOwnerLeavePacket())
		s.send(leaveHiredMerchantPacket(0, 3))
		all := make([]*character.Item, len(rows))
		for i, row := range rows {
			all[i] = cloneItem(row.Item)
			if all[i].Equip == nil {
				_ = all[i].SetQuantity(row.Item.Quantity * row.Bundles)
			}
		}
		if s.canPlayerHoldItems(all) {
			for _, it := range all {
				s.givePlayerItem(it)
			}
			rows = nil
		}
	}
	if err := hub.store.SaveMerchantItems(ctx, hm.ownerID, rows); err != nil {
		srv.log.Error("could not save the items of a merchant", "owner", hm.ownerID, "err", err)
	}
	if err := hub.store.SetHasMerchant(ctx, hm.ownerID, false); err != nil {
		srv.log.Error("could not close a merchant", "owner", hm.ownerID, "err", err)
	}
	closed := func(p *Player) { p.Char.HasMerchant, p.unsaved = false, true }
	if owner != nil {
		closed(owner)
	} else if m, _ := srv.findOnlineByID(hm.ownerMember.world, hm.ownerID); m != nil {
		m.session.later(closed)
	}
}
