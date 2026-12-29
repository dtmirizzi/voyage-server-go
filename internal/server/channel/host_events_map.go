package channel

// liveMap is a map of a channel, or of an event instance on it, as event scripts see it:
// server/maps/MapleMap.java. It holds nothing of its own, so any goroutine may use one.

import (
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

var (
	_ script.Map              = (*liveMap)(nil)
	_ script.MapChanger       = (*liveMap)(nil)
	_ script.NPCSpawner       = (*liveMap)(nil)
	_ script.EventShip        = (*liveMap)(nil)
	_ script.MobGenController = (*liveMap)(nil)
	_ script.MapAreas         = (*liveMap)(nil)
)

type liveMap struct {
	ce     *channelEvents
	key    fieldKey
	handle MapHandle
}

// liveMap returns the map of a field, or nil if there is no such map.
func (ce *channelEvents) liveMap(key fieldKey) script.Map {
	handle, err := ce.srv.maps.Map(key.mapID)
	if err != nil {
		ce.srv.log.Error("could not load a map", "map", key.mapID, "err", err)
	}
	if err != nil || handle == nil || mapData(handle) == nil {
		return nil
	}
	ce.srv.loadField(key, handle)
	return &liveMap{ce, key, handle}
}

// ChannelMap is the channel's own map of that id.
func (ce *channelEvents) ChannelMap(mapID int32) script.Map {
	return ce.liveMap(fieldKey{ce.ch.WorldID(), ce.ch.ID(), mapID, 0})
}

// InstanceMap is an instance's copy of a map. The first time it is asked for, its monsters
// appear.
// Port of scripting/event/EventInstanceManager.java getMapInstance.
func (ce *channelEvents) InstanceMap(in *script.EventInstance, mapID int32, shuffle bool) script.Map {
	number := ce.srv.instanceNumber(in)
	if number == 0 { // it has ended
		return ce.ChannelMap(mapID)
	}
	key := fieldKey{ce.ch.WorldID(), ce.ch.ID(), mapID, number}
	ce.srv.mu.Lock()
	known := ce.srv.fields[key] != nil
	ce.srv.mu.Unlock()
	where := ce.liveMap(key)
	if where == nil {
		return nil
	}
	ce.srv.attachInstance(key)
	if shuffle && !known {
		where.(*liveMap).ShuffleReactors()
	}
	return where
}

// with calls do with the map's field, with srv.mu held.
func (m *liveMap) with(do func(f *field)) {
	srv := m.ce.srv
	srv.loadField(m.key, m.handle) // it goes when its instance has ended
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if f := srv.fields[m.key]; f != nil {
		do(f)
	}
}

func (m *liveMap) ID() int32          { return m.key.mapID }
func (m *liveMap) Name() string       { return mapData(m.handle).Name }
func (m *liveMap) ReturnMapID() int32 { return int32(mapData(m.handle).ReturnMap) }

// ReturnMap is the map that the dead of this one go to, of the same instance.
func (m *liveMap) ReturnMap() script.Map {
	key := m.key
	key.mapID = m.ReturnMapID()
	return m.ce.liveMap(key)
}

// Players are the characters on the map, in the order they came.
func (m *liveMap) Players() []*script.Client {
	m.ce.srv.mu.Lock()
	defer m.ce.srv.mu.Unlock()
	var all []*script.Client
	m.ce.srv.onField(m.key, func(o *member, _ *view) { all = append(all, o.session.eventClient(o)) })
	return all
}

func (m *liveMap) send(w *packet.Writer) {
	m.ce.srv.mu.Lock()
	defer m.ce.srv.mu.Unlock()
	m.ce.srv.onField(m.key, func(o *member, _ *view) { o.send(w) })
}

func (m *liveMap) Broadcast(payload []byte) { m.send(rawPacket(payload)) }

// StartMapEffect shows the map a message for a while, unless one is showing.
// Port of server/maps/MapleMap.java startMapEffect and server/maps/MapEffect.java.
func (m *liveMap) StartMapEffect(text string, item int32, durationMs int64) {
	show := packet.NewOpcodeWriter(opcodes.Send_BLOW_WEATHER)
	show.WriteBool(false)
	show.WriteInt(item)
	show.WriteMapleString(text)
	m.with(func(f *field) {
		if f.effect {
			return
		}
		f.effect = true
		m.ce.srv.toField(f, show)
		m.ce.srv.after(time.Duration(durationMs)*time.Millisecond, func() {
			m.ce.srv.mu.Lock()
			defer m.ce.srv.mu.Unlock()
			over := packet.NewOpcodeWriter(opcodes.Send_BLOW_WEATHER)
			over.WriteByteInt(0)
			over.WriteInt(0)
			m.ce.srv.toField(f, over)
			f.effect = false
		})
	})
}

// WarpEveryone takes everyone on the map to another.
func (m *liveMap) WarpEveryone(mapID int32) {
	for _, c := range m.Players() {
		c.Player.ChangeMap(mapID)
	}
}

// Portal returns a portal of the map. The map's data is shared by all who use it, so a
// script that is given to a portal is the field's.
func (m *liveMap) Portal(name string) *script.MapPortal {
	return m.portal(mapData(m.handle).PortalByName(name))
}

// PortalByID is Portal by the portal's id.
func (m *liveMap) PortalByID(id int32) *script.MapPortal {
	return m.portal(mapData(m.handle).PortalByID(int(id)))
}

func (m *liveMap) portal(p *gamemap.Portal) *script.MapPortal {
	if p == nil {
		return nil
	}
	return &script.MapPortal{
		ID: int32(p.ID), Name: p.Name, Position: script.Point{X: int32(p.Pos.X), Y: int32(p.Pos.Y)},
		// setPortalState of server/maps/GenericPortal.java only keeps a flag that nothing
		// but a game master's debug command reads.
		SetState: func(bool) {},
		SetScript: func(name string) {
			m.with(func(f *field) {
				if f.portals == nil {
					f.portals = map[int]string{}
				}
				f.portals[p.ID] = name
			})
		},
	}
}

// rescripted returns a portal of a field with the script that it has there.
// Port of server/maps/GenericPortal.java setScriptName.
func (srv *Server) rescripted(key fieldKey, p *gamemap.Portal) *gamemap.Portal {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if f := srv.fields[key]; f != nil {
		if name, ok := f.portals[p.ID]; ok {
			changed := *p
			changed.Script = name
			return &changed
		}
	}
	return p
}

func (m *liveMap) Objects(kind script.ObjectKind) []script.MapObject {
	var all []script.MapObject
	at := func(p packet.Point) script.Point { return script.Point{X: p.X, Y: p.Y} }
	game, _ := m.ce.srv.data.(*NPCs)
	if kind == script.NPCs {
		var npcs []mapNPC
		if h, ok := m.handle.(npcMap); ok {
			npcs = h.npcs()
		}
		for _, n := range m.ce.srv.npcKeepers.present(m.key, npcs) {
			o := script.MapObject{OID: n.oid, ID: n.id, Position: script.Point{X: int32(n.x), Y: int32(n.cy)}}
			if game != nil {
				o.Name = game.name(n.id)
			}
			all = append(all, o)
		}
		return all
	}
	m.with(func(f *field) {
		switch kind {
		case script.Monsters:
			for _, o := range f.mobs {
				one := script.MapObject{OID: o.oid, ID: o.id, Position: script.Point{X: o.at.X, Y: o.at.Y}}
				if game != nil {
					one.Name = game.mobName(o.id)
				}
				all = append(all, one)
			}
		case script.Reactors:
			for _, r := range f.reactors {
				all = append(all, script.MapObject{OID: r.oid, ID: r.id, Name: r.name, Position: at(r.at), State: r.state})
			}
		case script.Items:
			for _, d := range f.drops {
				all = append(all, script.MapObject{OID: d.oid, ID: d.id, Position: at(d.at)})
			}
		}
	})
	return all
}

// Areas are the areas of the map's data.
func (m *liveMap) Areas() []script.Rect {
	var all []script.Rect
	for _, r := range mapData(m.handle).Areas {
		all = append(all, script.Rect{X: int32(r.X), Y: int32(r.Y), Width: int32(r.Width), Height: int32(r.Height)})
	}
	return all
}

func (m *liveMap) Docked() (docked bool) {
	m.with(func(f *field) { docked = f.docked })
	return docked
}

func (m *liveMap) SetDocked(docked bool) { m.with(func(f *field) { f.docked = docked }) }

// BroadcastShip and BroadcastEnemyShip are the ports of those of MapleMap.java, with
// boatPacket and crogBoatPacket of tools/PacketCreator.java.
func (m *liveMap) BroadcastShip(state bool) {
	w := packet.NewOpcodeWriter(opcodes.Send_CONTI_STATE)
	w.WriteByteInt(map[bool]int{true: 1, false: 2}[state])
	w.WriteByteInt(0)
	m.send(w)
	m.SetDocked(state)
}

func (m *liveMap) BroadcastEnemyShip(state bool) {
	w := packet.NewOpcodeWriter(opcodes.Send_CONTI_MOVE)
	w.WriteByteInt(10)
	w.WriteByteInt(map[bool]int{true: 4, false: 5}[state])
	m.send(w)
	m.SetDocked(state)
}

// killWhere kills the monsters that which picks, with no one to thank, and stops their
// places from filling again. The event hears of them before this returns, as in Java.
// Port of server/maps/MapleMap.java killAllMonsters and killAllMonstersNotFriendly.
func (m *liveMap) killWhere(which func(*mob) bool) {
	var heard []func()
	m.with(func(f *field) {
		for _, p := range f.points {
			p.denied = true
		}
		for _, o := range slices.Clone(f.mobs) {
			if which(o) {
				heard = append(heard, m.ce.srv.takeMob(f, o))
			}
		}
	})
	for _, hear := range heard {
		if hear != nil {
			hear()
		}
	}
}

func (m *liveMap) KillAllMonsters() { m.killWhere(func(*mob) bool { return true }) }

func (m *liveMap) KillAllMonstersNotFriendly() {
	m.killWhere(func(o *mob) bool { return !o.info.Friendly })
}

// Reset is the port of MapleMap.java resetMapObjects. The difficulty and the party quest
// flag only matter to monsters whose stats follow them, which is not ported.
func (m *liveMap) Reset(int32, bool) {
	m.ClearDrops()
	m.KillAllMonsters()
	m.ResetReactors()
	m.with(func(f *field) {
		for _, p := range f.points {
			p.denied = false
		}
		// Port of instanceMapFirstSpawn: those that appear only once.
		for _, life := range f.land.MobSpawns {
			if life.MobTime != mobTimeOnce {
				continue
			}
			if info, ok := m.ce.srv.data.Mob(int32(life.ID)); ok {
				at := packet.Point{X: int32(life.Pos.X), Y: int32(life.Pos.Y)}
				m.ce.srv.addMob(f, &mob{id: int32(life.ID), info: info, at: standing(at, life.Foothold)})
			}
		}
	})
}

// SpawnAll brings a monster to every place of the map.
// Port of MapleMap.java spawnAllMonstersFromMapSpawnList, without the difficulty.
func (m *liveMap) SpawnAll(int32, bool) {
	m.with(func(f *field) {
		now := m.ce.srv.now()
		for _, p := range f.points {
			m.ce.srv.addMob(f, p.mob(now, f.interval))
		}
	})
}

// SpawnMonster puts a monster on the ground below a place.
// Port of MapleMap.java spawnMonsterOnGroundBelow.
func (m *liveMap) SpawnMonster(id int32, where script.Point) {
	srv := m.ce.srv
	info, ok := srv.data.Mob(id)
	if !ok {
		srv.log.Error("no such monster", "map", m.key.mapID, "monster", id)
		return
	}
	m.with(func(f *field) {
		at := packet.Point{X: where.X, Y: where.Y}
		if below, ok := f.land.CalcPointBelow(data.Point{X: int(at.X), Y: int(at.Y) - 1}); ok {
			at = packet.Point{X: int32(below.X), Y: int32(below.Y) - 1}
		}
		srv.addMob(f, &mob{id: id, info: info, at: standing(at, 0)})
	})
}

// InstanceMapRespawn fills empty places whose time has come, and InstanceMapForceRespawn
// those whose time has not too. Port of the two in MapleMap.java.
func (m *liveMap) InstanceMapRespawn() { m.refill(false) }

func (m *liveMap) InstanceMapForceRespawn() { m.refill(true) }

func (m *liveMap) refill(forced bool) {
	m.with(func(f *field) {
		if f.noSummons {
			return
		}
		missing, now := len(f.points)-len(f.mobs), m.ce.srv.now()
		for _, i := range rand.Perm(len(f.points)) {
			if missing <= 0 {
				return
			}
			p := f.points[i]
			if forced && p.taken || !forced && !p.ready(now) {
				continue
			}
			missing--
			m.ce.srv.addMob(f, p.mob(now, f.interval))
		}
	})
}

// SetMobGen is MapleMap.java setMobGen.
func (m *liveMap) SetMobGen(mobID int32, on bool) {
	m.with(func(f *field) {
		for _, p := range f.points {
			if int32(p.life.ID) == mobID {
				p.denied = !on
			}
		}
	})
}

func (m *liveMap) AllowSummonState(allowed bool) { m.with(func(f *field) { f.noSummons = !allowed }) }

func (m *liveMap) ToggleDrops() { m.with(func(f *field) { f.noDrops = !f.noDrops }) }

// DestroyNPC is MapleMap.java destroyNPC.
func (m *liveMap) DestroyNPC(id int32) {
	var here []mapNPC
	if h, ok := m.handle.(npcMap); ok {
		here = h.npcs()
	}
	for _, n := range m.ce.srv.npcKeepers.destroy(m.key, id, here) {
		control := packet.NewOpcodeWriter(opcodes.Send_SPAWN_NPC_REQUEST_CONTROLLER)
		control.WriteByteInt(0)
		control.WriteInt(n.oid)
		m.send(control)
		m.send(ints(opcodes.Send_REMOVE_NPC, n.oid))
	}
}

// SpawnNPC adds an NPC to the map.
// Port of scripting/AbstractPlayerInteraction.java spawnNpc.
func (m *liveMap) SpawnNPC(id int32, where script.Point) {
	srv := m.ce.srv
	if game, ok := srv.data.(*NPCs); ok && game.name(id) == "MISSINGNO" {
		return
	}
	m.with(func(f *field) {
		x, y := int(where.X), int(where.Y)
		n := mapNPC{id: id, x: x, y: y, cy: y, rx0: x + 50, rx1: x - 50}
		if below := f.land.FindFootholdBelow(data.Point{X: x, Y: y}); below != nil {
			n.fh = below.ID
		}
		f.lastID++
		n.oid = f.lastID
		srv.toField(f, spawnNPC(n))
		srv.addNPC(f.key, n)
	})
}

// The reactors.

// ForceReactor is server/maps/Reactor.java forceHitReactor.
func (m *liveMap) ForceReactor(oid int32, state int8) {
	m.with(func(f *field) {
		if r := f.reactor(oid); r != nil {
			m.ce.srv.resetReactor(f, r, state)
			m.ce.srv.toField(f, reactorHit(r, 0))
		}
	})
}

// HitReactor sets a reactor off as a player would, after a delay. The reactor's script is
// run by that player's session.
func (m *liveMap) HitReactor(oid int32, by *script.Client, delay time.Duration) {
	if by == nil {
		return
	}
	var s *session
	switch p := by.Player.(type) {
	case *npcTalk:
		s = p.s
	case *eventPlayer:
		s = p.s
	case eventPartyPlayer:
		s = p.s
	default:
		return
	}
	hit := func() {
		var f *field
		var r *reactor
		m.with(func(here *field) { f, r = here, here.reactor(oid) })
		if r != nil {
			m.ce.srv.hitReactor(f, r, blow{}, s)
		}
	}
	post := func() { s.post(func(*Player) { hit() }) }
	if delay <= 0 {
		post()
		return
	}
	m.ce.srv.after(delay, post)
}

// ShuffleReactors has the reactors swap places.
// Port of MapleMap.java shuffleReactors.
func (m *liveMap) ShuffleReactors() { m.ShuffleReactorRange(math.MinInt32, math.MaxInt32) }

// ShuffleReactorRange has the reactors of some ids swap places.
func (m *liveMap) ShuffleReactorRange(first, last int32) {
	m.with(func(f *field) {
		var some []*reactor
		var places []packet.Point
		for _, r := range f.reactors {
			if r.id >= first && r.id <= last {
				some, places = append(some, r), append(places, r.at)
			}
		}
		rand.Shuffle(len(places), func(i, j int) { places[i], places[j] = places[j], places[i] })
		for i, r := range some {
			r.at = places[i]
		}
	})
}

// CloseSpawnPoints is MapleMap.java closeMapSpawnPoints.
func (m *liveMap) CloseSpawnPoints() {
	m.with(func(f *field) {
		for _, p := range f.points {
			p.denied = true
		}
	})
}

// ResetReactors puts every reactor into its first state.
// Port of MapleMap.java resetReactors.
func (m *liveMap) ResetReactors() {
	m.with(func(f *field) {
		for _, r := range f.reactors {
			if r.gone {
				r.gone = false
				m.ce.srv.toField(f, reactorShown(r))
			}
			m.ce.srv.resetReactor(f, r, 0)
			m.ce.srv.toField(f, reactorHit(r, 0))
		}
	})
}

func (m *liveMap) GetReactorsByIDRange(first, last int32) []script.MapObject {
	return slices.DeleteFunc(m.Objects(script.Reactors), func(o script.MapObject) bool { return o.ID < first || o.ID > last })
}

// TakeItem is MapleMap.java makeDisappearItemFromMap.
func (m *liveMap) TakeItem(oid int32) {
	m.with(func(f *field) {
		for _, d := range slices.Clone(f.drops) {
			if d.oid == oid && !d.taken {
				m.ce.srv.removeDrop(f, d, dropRemoved(d.oid, 0, 0))
			}
		}
	})
}

// ClearDrops is MapleMap.java clearDrops.
func (m *liveMap) ClearDrops() {
	m.with(func(f *field) {
		for _, d := range slices.Clone(f.drops) {
			if !d.taken {
				m.ce.srv.removeDrop(f, d, dropRemoved(d.oid, 0, 0))
			}
		}
	})
}

// clockShown is the port of tools/PacketCreator.java getClock.
func clockShown(seconds int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CLOCK)
	w.WriteByteInt(2)
	w.WriteInt(seconds)
	return w
}
