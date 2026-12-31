package channel

import (
	"context"
	"fmt"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	autoHPKey = 91 // the keys that hold the potions pets use
	autoMPKey = 92

	mountSlot        = -18
	evanBeginner     = 2001
	blessingOfFairy  = 12 // plus 10000000 per job type
	blessingMaxLevel = 20
)

// prepare puts a loaded player on its map and drops what the game data does not know.
// Port of those parts of client/Character.java loadCharFromDB.
func (s *session) prepare(p *Player) error {
	m, err := s.srv.maps.Map(p.Char.MapID)
	if err == nil && m == nil {
		m, err = s.srv.maps.Map(henesys)
	}
	if err != nil {
		return err
	}
	if m == nil {
		return fmt.Errorf("channel: neither map %d nor %d exists", p.Char.MapID, henesys)
	}
	at, ok := m.Portal(p.Char.SpawnPoint)
	if !ok {
		p.Char.SpawnPoint = 0
		if at, ok = m.Portal(0); !ok {
			return fmt.Errorf("channel: map %d has no portal", m.ID())
		}
	}
	p.Map, p.Position, p.Char.MapID = m, at, m.ID()

	var known character.Skills
	for _, id := range p.Char.Skills.IDs() {
		if s.srv.data.SkillExists(id) {
			skill, _ := p.Char.Skills.Get(id)
			known.Change(id, skill)
		}
	}
	p.Char.Skills = known
	p.clampPools()
	p.session, p.world, p.channel = s, s.world, s.channel
	return nil
}

// enterWorld adds a player to the channel and sends everything the client needs to start
// playing, in Java's order. The numbers are the lines of the calls in
// PlayerLoggedinHandler.java; the order is what enterworld_test.go checks.
//
// Not ported, each with nothing to send for a player who has none of it: buffs kept from
// another channel, hiding game masters, map scripts, the rest of a
// map's objects, clocks and boats, messengers, events, and the timers that end items.
//
// Port of net/server/channel/handlers/PlayerLoggedinHandler.java handlePacket from line
// 228 on.
func (s *session) enterWorld(ctx context.Context, p *Player) {
	srv, c := s.srv, p.Char
	now := srv.now()
	s.player = p // from here on leaveWorld undoes everything
	s.ch.AddPlayer()
	// What waits for the disk or the database comes first: srv.mu is held after that, and
	// srv.data must not be used then, as even what it has cached can be behind a file that
	// another session is reading.
	info := srv.charInfo(p, s.channel, srv.seeds(), now)
	notes, err := srv.store.Notes(ctx, c.Name)
	if err != nil {
		s.log.Error("could not load the notes", "character", c.ID, "err", err)
	}
	parcel, quick, err := srv.store.TakeParcelNotice(ctx, c.ID)
	if err != nil {
		s.log.Error("could not look for parcels", "character", c.ID, "err", err)
	}
	timers := srv.questTimers(p, now)
	s.watchCooldowns(now)
	s.resumeDiseases()

	p.placePets()
	s.loadHitNumbers(ctx)
	s.giveBackBuffs()
	for _, c := range p.misc.summons { // where their owner is
		c.at.X, c.at.Y = p.Position.X, p.Position.Y
	}
	p.placeDragon()
	p.member = newMember(p)
	p.member.hp.Store(p.hpBar())
	srv.publish(p)
	srv.loadField(p.field(), p.Map)
	for _, c := range p.misc.summons {
		c.oid = s.newObjectID()
	}
	if len(p.misc.summons) > 0 {
		srv.publish(p)
	}
	groups := srv.groupsEntering(p)

	// Java's expirationTask first runs at once. It is deferred before the lock is, so
	// that it runs after srv.mu is released.
	defer s.expireItemsAndSkills()
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.players = append(srv.players, p.member)
	s.send(serverMessage(s.ch.ServerMessage())) // 228, in Channel.addPlayer

	s.send(info) // 243
	if on := s.shownHitNumbers(); on != 0 {
		s.send(hitNumbersPacket(c.ID, on))
	}
	if srv.cfg.game().HolidayPQ {
		s.send(openQuests(holidayQuests...))
	}
	s.send(keymap(p.Keys))                                              // 249
	s.send(quickslots(p.Quickslots))                                    // 250
	s.send(macros(c.Macros))                                            // 251
	s.send(autoPot(opcodes.Send_AUTO_HP_POT, p.Keys[autoHPKey].Action)) // 255
	s.send(autoPot(opcodes.Send_AUTO_MP_POT, p.Keys[autoMPKey].Action)) // 258

	srv.enterMap(p) // 260

	srv.tellBuddies(p, s.channel) // 265
	for _, b := range p.Buddies { // 266-270
		if o := srv.player(p.world, b.ID); o != nil && o.now.Load().buddies[c.ID] {
			b.Channel = o.channel
		}
	}
	s.send(buddyList(p.Buddies)) // 271

	s.send(familyPrivileges()) // 273
	if groups.family != nil {
		s.send(groups.family) // 282
		for _, id := range groups.seniors {
			if senior := srv.player(p.world, id); senior != nil {
				senior.send(familyLoginNotice(c.Name)) // 284
			}
		}
	} else {
		s.send(noFamily()) // 292
	}
	for _, w := range groups.guild { // 295-327
		s.send(w)
	}
	if len(notes) > 0 {
		s.send(showNotes(notes)) // 329
	}
	srv.partyOnline(p, groups.party) // 331-342

	s.send(buddyList(p.Buddies)) // 354
	if n := len(p.BuddyRequests); n > 0 {
		r := p.BuddyRequests[0] // the first of them, as pollLast of what was pushed
		p.BuddyRequests = p.BuddyRequests[1:]
		channel := -1
		for _, o := range srv.players {
			if o.world == p.world && o.name == r.Name {
				channel = o.channel
			}
		}
		s.send(buddyRequest(r, channel)) // 358
	}
	s.send(gender(c.Gender)) // 361
	s.send(enableReport())   // 363
	blessing := character.Skill{Level: int8(p.LinkedLevel / 10), MasterLevel: blessingMaxLevel, Expiration: -1}
	blessingID := 10000000*c.Job.Type() + blessingOfFairy
	c.Skills.Change(blessingID, blessing)
	s.send(updateSkill(blessingID, blessing)) // 364

	if c.Inventory(character.InventoryEquipped).Item(mountSlot) != nil {
		s.send(updateMount(c.ID, c.Mount, false)) // 376
	}
	s.pendantChanged()
	for i, pet := range p.Pets { // 372
		if pet != nil {
			s.startHunger(i)
		}
	}
	for _, w := range timers {
		s.send(w) // 379
	}
	if c.GMLevel > 1 {
		title := "Admin "
		if c.GMLevel < 6 {
			title = "GM "
		}
		srv.broadcastGM(p.world, titleMessage(title+c.Name+" has logged in")) // 387
	}
	for _, a := range p.diseases {
		s.send(giveDebuff(a)) // 395
	}
	if c.Job.HasSPTable() && c.Job != evanBeginner {
		s.send(spawnDragon(p)) // 408
	}
	p.sendExclusions() // 411
	if parcel {
		s.send(parcelNotice(quick)) // 412
	}
	if partner := srv.partner(p); partner != nil { // 424-432
		s.send(partnerMoved(partner.id, partner.now.Load().mapID))
		partner.send(partnerMoved(c.ID, c.MapID))
	}
	if srv.cfg.ScriptedNPCs != nil {
		s.send(npcScriptable(srv.cfg.ScriptedNPCs)) // 451
	}
	s.log.Info("player entered", "character", c.ID, "name", c.Name, "map", c.MapID)
}

// placeDragon puts a dragon where the player is; its stance stays.
// Port of the part of server/maps/MapleMap.java addPlayer that does so.
func (p *Player) placeDragon() { p.dragon.X, p.dragon.Y = p.Position.X, p.Position.Y }

// placePets puts the summoned pets where the player is.
// Port of the part of server/maps/MapleMap.java addPlayer that does so.
func (p *Player) placePets() {
	for _, pet := range p.Pets {
		if pet == nil {
			break
		}
		pet.Position = p.Map.GroundBelow(p.Position)
	}
}

// enterMap shows a player to the others on its map, and them to it. srv.mu must be held.
// Port of server/maps/MapleMap.java addPlayer and sendObjectPlacement.
func (srv *Server) enterMap(p *Player) {
	for i, pet := range p.Pets {
		if pet == nil {
			break
		}
		p.send(showPet(p, i)) // 2409
	}
	p.sendExclusions() // 2414
	if board := p.chat.chalkboard; board != "" {
		p.send(chat.Chalkboard(p.Char.ID, board, false)) // 2437
	}
	me, mine := p.member, p.member.now.Load()
	srv.witnesses(p, func(o *member, v *view) {
		o.send(spawnPlayer(v, me, mine, me.look(mine), true)) // 2450
		if mine.hitNumbers != 0 {
			o.send(hitNumbersPacket(me.id, mine.hitNumbers))
		}
		if mine.dragon.job != 0 {
			o.send(dragonPacket(me.id, mine.dragon)) // 2484
		}
	})
	if p.chat.hidden {
		p.send(adminResult(adminHide, 1)) // 2445
		srv.showDarkSight(p)              // 2448
	}
	srv.othersOnMap(p, func(o *member, v *view) {
		if !v.hidden || me.gmLevel.Load() > 1 {
			p.send(spawnPlayer(mine, o, v, o.look(v), false)) // 2453
			if v.hitNumbers != 0 {
				p.send(hitNumbersPacket(o.id, v.hitNumbers))
			}
		}
		if v.dragon.job != 0 {
			p.send(dragonPacket(o.id, v.dragon)) // 2453
		}
	})
	srv.showDiseases(p)  // 2535
	p.session.showNPCs() // 2453
	srv.showMobs(p)      // 2453
	srv.showDrops(p)
	srv.showReactors(p)
	srv.showDoors(p)
	srv.showBoxes(p)   // 2453
	srv.showKites(p)   // 2453
	srv.showMists(p)   // 2453
	showForcedEquip(p) // 2464
	srv.showSummons(p) // 2490
	srv.showMapEffect(p)
	p.send(resetForcedStats()) // 2497
	if isGodlyStatMap(p.Map.ID()) {
		p.send(aranGodlyStats()) // 2505
	}
	srv.enterEventMap(p) // 2461, 2510
	srv.showMapClock(p)  // 2522
	srv.showBoat(p)
}

// sendExclusions sends what the summoned pets do not pick up.
// Port of client/Character.java commitExcludedItems.
func (p *Player) sendExclusions() {
	for _, w := range p.exclusionPackets() {
		p.send(w)
	}
}

func (p *Player) exclusionPackets() (packets []*packet.Writer) {
	for _, e := range p.Exclusions {
		if i := p.petIndex(e.PetID); i >= 0 && len(e.Items) > 0 {
			packets = append(packets, petExclusions(p.Char.ID, i, e))
		}
	}
	return packets
}

// tellBuddies tells a player's online buddies which channel it is on, -1 for none.
// srv.mu must be held.
//
// Their lists are theirs to change, in the order of these calls. The packets are sent at
// once instead, so that they stay between what Java sends before and after them.
//
// Port of net/server/world/World.java updateBuddies.
func (srv *Server) tellBuddies(p *Player, channel int) {
	id := p.Char.ID
	for _, b := range p.Buddies {
		o := srv.player(p.world, b.ID)
		if o == nil || !o.now.Load().buddies[id] {
			continue
		}
		o.send(buddyChannel(id, max(channel-1, -1)))
		if !o.session.post(func(o *Player) {
			if me := o.buddy(id); me != nil {
				me.Channel = channel
			}
		}) {
			o.session.close() // as with packets: one that does not keep up is dropped
		}
	}
}

// partner returns the online spouse of a player, or nil. srv.mu must be held.
func (srv *Server) partner(p *Player) *member {
	if p.Char.PartnerID <= 0 {
		return nil
	}
	return srv.player(p.world, p.Char.PartnerID)
}

// questTimers shows the time left for started quests that have a time limit.
// Port of client/Character.java reloadQuestExpirations.
func (srv *Server) questTimers(p *Player, now time.Time) (packets []*packet.Writer) {
	for _, q := range p.Quests {
		left := q.ExpiresAt - now.UnixMilli()
		if q.Status == questStarted && q.ExpiresAt > 0 && left > 0 && srv.data.Quest(q.ID).TimeLimit > 0 {
			packets = append(packets, questTimeLimit(q.ID, int32(left)))
		}
	}
	return packets
}
