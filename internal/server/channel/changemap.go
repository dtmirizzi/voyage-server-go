package channel

import (
	"context"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Port of constants/id/MapId.java.
const (
	lithHarbor         = 104000000
	ereve              = 130000000
	aranIntro          = 140090000
	aranTutorial2      = 914090011
	aranTutorial4      = 914090013
	witchTowerEntrance = 980040000
	freeMarketEntrance = 910000000
)

const (
	// portalReach is how far from a portal one can enter it, squared.
	portalReach = 400000
	// revivedHP is what a character has after it died and went to town.
	revivedHP = 50
)

// portalMap is a MapHandle that has more of its map's data than entering the world needs.
type portalMap interface{ gameMap() *gamemap.Map }

func (g gameMap) gameMap() *gamemap.Map { return g.m }

// mapData returns a map's data, or nil, of which nothing can be found.
func mapData(m MapHandle) *gamemap.Map {
	if m, ok := m.(portalMap); ok {
		return m.gameMap()
	}
	return nil
}

// handleChangeMap takes the player through a portal, or to a map that the client names:
// after dying, in some intros, and for game masters.
//
// The client may not go anywhere until it has said that it loaded the map it is on, see
// handleMapLoaded. Every refusal is answered, as the client waits. That goes for failures
// too, where Java only prints the exception.
//
// Port of net/server/channel/handlers/ChangeMapHandler.java handlePacket.
func (s *session) handleChangeMap(ctx context.Context, p *packet.Reader) error {
	me := s.player
	if p.Available() == 0 && me.chat.inCashShop { // leaving the Cash Shop or the MTS
		return s.leaveShop(ctx)
	}
	if !me.mapLoaded {
		s.send(chat.EnableActions())
		return nil
	}
	s.cancelTrade(economyOf(s.srv), tradeAnotherMap, tradeAnotherMap)
	if p.Available() == 0 || me.chat.inCashShop {
		// Java hangs up on who is not in the shop, and on who is and wants to go elsewhere.
		s.close()
		return nil
	}
	from := me.field() // of the portal
	p.Skip(1)          // 1 after dying
	target := p.ReadInt()
	name := p.ReadLengthPrefixedString()
	// The client can't show a map that the game data no longer has, and asks for Henesys.
	// Port of the rescue in net/server/channel/handlers/ChangeMapHandler.java.
	if target == henesys && !s.srv.mapExists(me.Map.ID()) {
		if me.Char.HP > 0 {
			return s.changeMap(henesys, func(m *gamemap.Map) *gamemap.Portal { return m.PortalByID(0) })
		}
		return s.respawnTo(henesys)
	}
	portal := mapData(me.Map).PortalByName(name)
	p.Skip(1)
	wheel := p.ReadSignedByte() > 0
	if p.ReadSignedByte() == 1 && me.Char.GMLevel > 1 && p.Available() == 8 {
		me.chasing = true
		me.Position = packet.Point{X: p.ReadInt(), Y: p.ReadInt()}
		me.publishPosition()
	}

	if target != -1 && wheel && me.Char.HP < 1 {
		used, err := s.useWheel()
		if err != nil {
			s.send(chat.EnableActions())
			return err
		}
		if used {
			target = -1 // revived where it was
		}
	}
	if target != -1 {
		if err := s.changeMapTo(target); err != nil {
			s.send(chat.EnableActions())
			return err
		}
	}
	// Java goes on after that, with the portal of the map the player was on.
	if portal != nil && !s.srv.portalOpen(from, portal) {
		s.send(blockedMap(1))
		s.send(chat.EnableActions())
		return nil
	}
	s.finishEventRun()
	switch {
	case portal == nil:
		s.send(chat.EnableActions())
	case distanceSq(portal, me.Position) > portalReach:
		s.send(chat.EnableActions())
	default:
		return s.enterPortal(portal)
	}
	return nil
}

// changeMapTo is the part of handlePacket for a client that names the map it wants. Where
// it may not go, it stays.
func (s *session) changeMapTo(target int32) error {
	me := s.player
	switch {
	case me.Char.HP < 1:
		return s.respawn()
	case me.Char.GMLevel > 1:
	case !introLeadsTo(me.Map.ID(), target):
		return nil
	case me.Map.ID()/100 == 20100:
		s.send(lockUI(false))
		s.send(disableUI(false))
	}
	return s.changeMap(target, func(m *gamemap.Map) *gamemap.Portal { return m.PortalByID(0) })
}

// introLeadsTo reports whether a client may ask for a map without a portal, which happens
// at the end of the clips and tutorials.
func introLeadsTo(from, to int32) bool {
	area := from / 100
	switch {
	case area == 0:
		return to == 10000
	case area == 20100:
		return to == lithHarbor
	case area == 9130401: // Cygnus
		return to == ereve || to/100 == 9130401
	case area == 9140900: // Aran
		return to >= aranTutorial2 && to <= aranTutorial4 || to == aranIntro
	case area/10 == 1020: // the adventurers' clips
		return to == 1020000
	case area/10 >= 980040 && area/10 <= 980045:
		return to == witchTowerEntrance
	}
	return false
}

// respawn takes a dead player to the town of its map. Port of client/Character.java
// respawn, without what it does to buffs and safety charms.
func (s *session) respawn() error {
	me := s.player
	// An event may see to its dead itself. Port of the eim in ChangeMapHandler.java.
	if in := s.eventInstance(); in != nil && !in.RevivePlayer(s.npcTalk().client) {
		return nil
	}
	town := int32(gamemap.MapIDNone)
	if m := mapData(me.Map); m != nil {
		town = int32(m.ReturnMap)
	}
	return s.respawnTo(town)
}

// respawnTo is client/Character.java respawn(int).
func (s *session) respawnTo(town int32) error {
	me := s.player
	if err := s.changeMap(town, randomSpawnPoint); err != nil {
		return err
	}
	if me.safetyCharm {
		s.healByCharm()
	} else {
		me.Char.HP = revivedHP
		s.send(hpChanged(revivedHP))
	}
	me.Stance = 0
	me.publishPosition()
	return nil
}

// randomSpawnPoint returns one of the portals where players appear.
// Port of server/maps/MapleMap.java getRandomPlayerSpawnpoint.
func randomSpawnPoint(m *gamemap.Map) *gamemap.Portal {
	var points []*gamemap.Portal
	for _, p := range m.Portals {
		if (p.Type == gamemap.PortalTypeSpawn || p.Type == gamemap.PortalTypeTeleport) && p.TargetMap == gamemap.MapIDNone {
			points = append(points, p)
		}
	}
	if len(points) == 0 {
		return nil
	}
	return points[rand.IntN(len(points))]
}

func distanceSq(portal *gamemap.Portal, at packet.Point) int64 {
	dx, dy := int64(portal.Pos.X)-int64(at.X), int64(portal.Pos.Y)-int64(at.Y)
	return dx*dx + dy*dy
}

// enterPortal takes the player to where a portal of its map leads. Scripted portals run
// the portal script which decides whether and where the player goes. Plain portals warp
// to the target map.
// Port of server/maps/GenericPortal.java enterPortal.
func (s *session) enterPortal(portal *gamemap.Portal) error {
	me := s.player
	portal = s.srv.scripted(me.field(), portal)
	target := int32(portal.TargetMap)
	// A gate leads nowhere until its stage is cleared, which gives it its script. The guild
	// quest's opens by itself. Port of isGateClosed in server/maps/GenericPortal.java.
	if portal.Type == gamemap.PortalTypeGate && portal.Script == "" && portal.Name != "join00" {
		s.send(blockedMap(1))
		s.send(chat.EnableActions())
		return nil
	}
	switch {
	case portal.Script != "":
		if s.npcTalk().isPortalBlocked(portal.Script) {
			s.send(chat.EnableActions())
			return nil
		}
		if s.enterScriptedPortal(portal) {
			return nil // script already warped the player
		}
		// Script returned false or panicked: send EnableActions so the client unlocks.
		// The script already sent any message (pi.message).
		s.send(chat.EnableActions())
	case target == gamemap.MapIDNone:
		s.send(chat.EnableActions())
	case me.chat.chalkboard != "" && isFreeMarketRoom(target):
		s.send(chat.ServerNotice(chat.NoticePinkText, "You cannot enter this map with the chalkboard opened."))
		s.send(chat.EnableActions())
	default:
		err := s.changeMap(target, func(m *gamemap.Map) *gamemap.Portal { return m.PortalByName(portal.TargetName) })
		if err != nil {
			s.send(chat.EnableActions())
		}
		return err
	}
	return nil
}

// Port of constants/game/GameConstants.java isFreeMarketRoom.
func isFreeMarketRoom(mapID int32) bool {
	return mapID/1000000 == 910 && mapID > freeMarketEntrance
}

// changeMap takes the player to another map, to the portal that choose returns or else to
// the first one. If there is no such map the player stays.
//
// The client gets a short SET_FIELD and then what entering any map brings. The row in the
// database is not written now: like Java, the next save stores the place.
//
// Not ported, as there is none of it yet: parties and events, and what enterWorld lists as
// missing from maps.
//
// Port of client/Character.java changeMap(MapleMap, Portal) and changeMapInternal, and of
// server/maps/MapleMap.java removePlayer.
func (s *session) changeMap(id int32, choose func(*gamemap.Map) *gamemap.Portal) error {
	return s.moveTo(id, choose, nil, nil)
}

// changeMapAt takes the player to a place on another map that is no portal.
// Port of client/Character.java changeMap(MapleMap, Point).
func (s *session) changeMapAt(id int32, at packet.Point) error {
	return s.moveTo(id, func(*gamemap.Map) *gamemap.Portal { return nil }, &at, nil)
}

// moveTo is changeMap, or with a place changeMapAt. A forced change goes to the map of that
// instance number, 0 for the channel's own, and leaves the event's hooks to who forces it.
func (s *session) moveTo(id int32, choose func(*gamemap.Map) *gamemap.Portal, place *packet.Point, forced *int32) error {
	srv, me := s.srv, s.player
	if me.chat.inCashShop { // on no map, and not to be found by Java's warps
		return nil
	}
	// The map may have to be read from the disk, so this comes before the lock.
	to, err := srv.maps.Map(id)
	if err != nil {
		return err
	}
	if to == nil {
		return fmt.Errorf("channel: no map %d to go to from map %d", id, me.Map.ID())
	}
	portal := int32(0)
	if m := mapData(to); m != nil {
		if p := choose(m); p != nil {
			portal = int32(p.ID)
		}
	}
	at, ok := to.Portal(portal)
	if !ok {
		return fmt.Errorf("channel: map %d has no portal %d", id, portal)
	}

	if place != nil {
		at, portal = *place, firstDoorPortal
		me.chasing, me.Position = true, at
	}
	// The event hears of it first and may drop the player, who then goes to the channel's
	// map. Port of client/Character.java changeMap(MapleMap, Portal) and getWarpMap.
	var number int32
	if forced != nil {
		number = *forced
	} else {
		if in := s.eventInstance(); in != nil {
			c := s.npcTalk().client
			s.eventHook(func() { in.ChangedMap(c, to.ID()) })
			defer func() {
				if now := s.eventInstance(); now != nil {
					s.eventHook(func() { now.AfterChangedMap(c, to.ID()) })
				}
			}()
		}
		number = srv.instanceNumber(s.eventInstance())
	}
	s.leaveArena(false) // Port of client/Character.java leaveMap
	s.cancelStat(buffPuppet)
	s.unregisterChairBuff() // removePlayer
	// Port of client/Character.java closePlayerInteractions in changeMapInternal
	s.cancelTrade(economyOf(srv), tradeAnotherMap, tradeAnotherMap)
	if err := s.piHandleExit(context.Background(), economyOf(srv)); err != nil {
		return err
	}
	dragon := me.hasDragon()
	warp := warpToMap(me, to.ID(), portal, srv.now())
	from := me.field()
	me.chasing, me.mapLoaded, me.shop = false, false, nil
	me.Map, me.Char.MapID, me.Position = to, to.ID(), at
	me.instance = number
	me.Foothold = 0 // the stance stays
	me.placePets()
	me.placeDragon()
	me.dragonOnMap = me.hasDragon()
	if isFreeMarketRoom(to.ID()) {
		me.chat.chalkboard = "" // MapleMap.java:2439
	}
	srv.loadField(me.field(), to)
	srv.attachInstance(me.field())
	s.moveSummons(at)
	now := srv.viewOf(me)

	defer s.exchangePartyHP()               // once srv.mu is free, and after the next
	defer s.updatePartyMemberAndBroadcast() // once srv.mu is free
	defer s.updateCards()                   // once srv.mu is free
	srv.mu.Lock()
	defer srv.mu.Unlock()
	s.send(warp)
	srv.onField(from, func(o *member, _ *view) {
		if o != me.member {
			o.send(removePlayer(me.Char.ID))
			if dragon {
				o.send(removeDragon(me.Char.ID))
			}
		}
	})
	me.member.now.Store(now) // from here on the others see it on the new map
	srv.releaseMobs(from, me.member)
	endBossBar(me.member)
	srv.leaveDungeon(me, from)
	srv.enterMap(me)
	srv.enterDungeon(me)
	if partner := srv.partner(me); partner != nil {
		partner.send(partnerMoved(me.Char.ID, to.ID()))
	}
	s.send(movingObstacles(srv.fields[me.field()]))
	s.enterCarnival()
	// Port of the clock and the gate in server/maps/MapleMap.java addPlayer.
	if in := s.eventInstance(); in != nil {
		if in.IsTimerStarted() {
			s.send(clockShown(int32(in.TimeLeft() / 1000)))
		}
		c := s.npcTalk().client
		defer in.RecoverOpenedGate(c, to.ID())
	}
	return nil
}

// handleMapLoaded notes that the client has loaded its map, and shows it the monsters again.
// Port of net/server/channel/handlers/PlayerMapTransitionHandler.java.
func (s *session) handleMapLoaded() {
	s.player.mapLoaded = true
	// a beacon's mark does not come along, see PlayerMapTransitionHandler.java
	if b := s.player.best(buffHomingBeacon); b != nil {
		id := b.source
		s.cancelStat(buffHomingBeacon)
		s.send(giveHomingBeacon(id, 0))
	}
	s.srv.mu.Lock()
	s.srv.showMobsAgain(s.player)
	s.srv.mu.Unlock()
	s.runEnterMapScripts()
}

// warpToMap is the short SET_FIELD, for a client that already knows its character. A
// player who is chasing appears where it is, and not at the portal.
// Port of tools/PacketCreator.java getWarpToMap(MapleMap, int, Character).
func warpToMap(p *Player, mapID, portal int32, now time.Time) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SET_FIELD)
	w.WriteInt(int32(p.channel - 1))
	w.WriteInt(0)
	w.WriteByteInt(0)
	w.WriteInt(mapID)
	w.WriteByteInt(int(portal))
	w.WriteShort(int(p.Char.HP))
	w.WriteBool(p.chasing)
	if p.chasing {
		w.WriteInt(p.Position.X)
		w.WriteInt(p.Position.Y)
	}
	w.WriteLong(fileTime(now.UnixMilli()))
	return w
}

// movingObstacles lists the parts of a map that reactors have set going or stopped. f may be nil.
// Port of tools/PacketCreator.java environmentMoveList.
func movingObstacles(f *field) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FIELD_OBSTACLE_ONOFF_LIST)
	if f == nil {
		f = &field{}
	}
	w.WriteInt(int32(len(f.moving)))
	for _, p := range f.moving {
		w.WriteMapleString(p.name)
		w.WriteInt(p.kind)
	}
	return w
}

// blockedMap says why one can't go there: 1 is that the portal is closed.
// Port of tools/PacketCreator.java blockedMessage.
func blockedMap(reason int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_BLOCKED_MAP)
	w.WriteByteInt(reason)
	return w
}

// Port of tools/PacketCreator.java lockUI.
func lockUI(on bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_LOCK_UI)
	w.WriteBool(on)
	return w
}

// Port of tools/PacketCreator.java disableUI.
func disableUI(on bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_DISABLE_UI)
	w.WriteBool(on)
	return w
}

// hpChanged tells a client its HP, and lets it go on.
// Port of tools/PacketCreator.java updatePlayerStats, for HP alone.
func hpChanged(hp int32) *packet.Writer {
	const statHP = 0x400 // client/Stat.java
	w := packet.NewOpcodeWriter(opcodes.Send_STAT_CHANGED)
	w.WriteBool(true)
	w.WriteInt(statHP)
	w.WriteShort(int(hp))
	return w
}
