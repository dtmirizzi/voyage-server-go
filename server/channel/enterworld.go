package channel

import (
	"context"
	"fmt"
	"time"

	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
	"github.com/dtmirizzi/voyage-go/net/packet"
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
// Not ported, each with nothing to send for a player who has none of it: buffs and
// diseases kept from another channel, hiding game masters, map scripts, NPCs, monsters
// and the rest of a map's objects, clocks and boats, messengers, events, and the timers
// that end cooldowns, items and quests. Families, guilds and parties go through Groups.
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

	looks := srv.lockWithLooks(p)
	defer srv.mu.Unlock()
	srv.players = append(srv.players, p)
	s.send(serverMessage(s.ch.ServerMessage())) // 228, in Channel.addPlayer

	s.send(info)                                                        // 243
	s.send(keymap(p.Keys))                                              // 249
	s.send(quickslots(p.Quickslots))                                    // 250
	s.send(macros(c.Macros))                                            // 251
	s.send(autoPot(opcodes.Send_AUTO_HP_POT, p.Keys[autoHPKey].Action)) // 255
	s.send(autoPot(opcodes.Send_AUTO_MP_POT, p.Keys[autoMPKey].Action)) // 258

	srv.enterMap(p, looks) // 260

	srv.tellBuddies(p, s.channel) // 265
	for _, b := range p.Buddies { // 266-270
		if o := srv.player(p.world, b.ID); o != nil && o.buddy(c.ID) != nil {
			b.Channel = o.channel
		}
	}
	s.send(buddyList(p.Buddies)) // 271

	s.send(familyPrivileges()) // 273
	if family := srv.groups.FamilyInfo(p); family != nil {
		s.send(family) // 282
	} else {
		s.send(noFamily()) // 292
	}
	for _, w := range srv.groups.GuildInfo(p) { // 295-327
		s.send(w)
	}
	if len(notes) > 0 {
		s.send(showNotes(notes)) // 329
	}
	srv.groups.PartyOnline(p, true) // 331-342

	s.send(buddyList(p.Buddies)) // 354
	if n := len(p.BuddyRequests); n > 0 {
		r := p.BuddyRequests[n-1]
		p.BuddyRequests = p.BuddyRequests[:n-1]
		channel := -1
		for _, o := range srv.players {
			if o.world == p.world && o.Char.Name == r.Name {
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
		s.send(updateMount(c.ID, c.Mount)) // 376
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
	if c.Job.HasSPTable() && c.Job != evanBeginner {
		s.send(spawnDragon(p)) // 408
	}
	p.sendExclusions() // 411
	if parcel {
		s.send(parcelNotice(quick)) // 412
	}
	if partner := srv.partner(p); partner != nil { // 424-432
		s.send(partnerMoved(partner.Char.ID, partner.Char.MapID))
		partner.send(partnerMoved(c.ID, c.MapID))
	}
	if srv.cfg.ScriptedNPCs != nil {
		s.send(npcScriptable(srv.cfg.ScriptedNPCs)) // 451
	}
	s.log.Info("player entered", "character", c.ID, "name", c.Name, "map", c.MapID)
}

// knownEquips is GameData with the equipment that was looked up beforehand.
type knownEquips struct {
	GameData
	equips map[int32]EquipInfo
}

func (k knownEquips) Equip(itemID int32) EquipInfo { return k.equips[itemID] }

// lockWithLooks locks srv.mu once it has the info of all equipment that showing p and the
// others on its map to each other needs. It returns a server to write their looks with,
// which does not go to the game data for that.
//
// Who is on the map is only known under the lock, and the info must be looked up without
// it, so this goes on until nobody has come whose equipment is still unknown.
func (srv *Server) lockWithLooks(p *Player) *Server {
	known := make(map[int32]EquipInfo)
	for {
		var missing []int32
		need := func(o *Player) {
			if o.equipsChecked || o.Char.Job.IsGM() {
				return // wornEquips does not look
			}
			for _, it := range o.Char.Inventory(character.InventoryEquipped).Items() {
				if _, ok := known[it.ItemID]; !ok {
					missing = append(missing, it.ItemID)
				}
			}
		}
		srv.mu.Lock()
		need(p)
		srv.othersOnMap(p, need)
		if len(missing) == 0 {
			return &Server{data: knownEquips{srv.data, known}}
		}
		srv.mu.Unlock()
		for _, id := range missing {
			known[id] = srv.data.Equip(id)
		}
	}
}

// enterMap shows a player to the others on its map, and them to it. srv.mu must be held,
// and looks is from lockWithLooks.
// Port of server/maps/MapleMap.java addPlayer and sendObjectPlacement.
func (srv *Server) enterMap(p *Player, looks *Server) {
	for i, pet := range p.Pets {
		if pet == nil {
			break
		}
		pet.Position = p.Map.GroundBelow(p.Position)
		p.send(showPet(p, i)) // 2409
	}
	p.sendExclusions()                                                             // 2414
	srv.othersOnMap(p, func(o *Player) { o.send(looks.spawnPlayer(o, p, true)) })  // 2450
	srv.othersOnMap(p, func(o *Player) { p.send(looks.spawnPlayer(p, o, false)) }) // 2453
	p.send(resetForcedStats())                                                     // 2497
}

// sendExclusions sends what the summoned pets do not pick up.
// Port of client/Character.java commitExcludedItems.
func (p *Player) sendExclusions() {
	for _, e := range p.Exclusions {
		if i := p.petIndex(e.PetID); i >= 0 && len(e.Items) > 0 {
			p.send(petExclusions(p.Char.ID, i, e))
		}
	}
}

// tellBuddies tells a player's online buddies which channel it is on, -1 for none.
// srv.mu must be held. Port of net/server/world/World.java updateBuddies.
func (srv *Server) tellBuddies(p *Player, channel int) {
	for _, b := range p.Buddies {
		o := srv.player(p.world, b.ID)
		if o == nil {
			continue
		}
		if me := o.buddy(p.Char.ID); me != nil {
			me.Channel = channel
			o.send(buddyChannel(p.Char.ID, max(channel-1, -1)))
		}
	}
}

// partner returns the online spouse of a player, or nil. srv.mu must be held.
func (srv *Server) partner(p *Player) *Player {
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
