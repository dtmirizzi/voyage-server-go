package channel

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

// The maps as scripts see and change them: server/maps/MapleMap.java. A liveMap is any field,
// of a channel or of an event instance on it.
//
// NPC, portal and reactor scripts run in the goroutine of their session, without Server.mu. What they do to a field
// takes the lock; what they do to another player goes to that player's session. Event scripts have no session
// of their own and run in any goroutine, see host_events.go.

var (
	_ script.MapHost          = (*npcTalk)(nil)
	_ script.Positioned       = (*npcTalk)(nil)
	_ script.Map              = (*liveMap)(nil)
	_ script.MapChanger       = (*liveMap)(nil)
	_ script.MobGenController = (*liveMap)(nil)
	_ script.NPCSpawner       = (*liveMap)(nil)
	_ script.MapAreas         = (*liveMap)(nil)
	_ script.EventShip        = (*liveMap)(nil)
	_ script.MobWeakener      = (*liveMap)(nil)
)

// liveMap is the script.Map of one field.
type liveMap struct {
	srv *Server
	s   *session // whose script it is, or nil if it is an event's
	key fieldKey
	m   MapHandle
}

// Map is the map the player is on.
func (t *npcTalk) Map() script.Map { return &liveMap{t.s.srv, t.s, t.p.field(), t.p.Map} }

// WarpMap is the map of that id for the player, or nil.
func (t *npcTalk) WarpMap(id int32) script.Map { return t.s.warpMap(t.s, id) }

// warpMap is the map of that id as the player has it: that of its event instance if it is in
// one, and else its channel's. by is whose script asks, or nil for an event's. Any goroutine
// may call it.
// Port of client/Character.java getWarpMap.
func (s *session) warpMap(by *session, id int32) script.Map {
	if in := s.eventInstance(); in != nil {
		if ce := s.srv.eventsOf(s.world, s.channel); ce != nil {
			where, ok := ce.InstanceMap(in, id).(*liveMap)
			if !ok {
				return nil
			}
			where.s = by
			return where
		}
	}
	if where := s.srv.liveMap(by, fieldKey{s.world, s.channel, id, 0}); where != nil {
		return where
	}
	return nil
}

// Position is where the player stands.
func (t *npcTalk) Position() script.Point { return script.Point{X: t.p.Position.X, Y: t.p.Position.Y} }

// WarpEveryone is the port of scripting/AbstractPlayerInteraction.java warpMap.
func (t *npcTalk) WarpEveryone(mapID int32) { t.Map().(*liveMap).WarpEveryone(mapID) }

func (s *session) liveMap(key fieldKey) *liveMap { return s.srv.liveMap(s, key) }

// liveMap returns the map of a field, making the field if nobody has been there, as
// server/maps/MapManager.java getMap loads the map. It returns nil if there is no such map.
func (srv *Server) liveMap(by *session, key fieldKey) *liveMap {
	m, err := srv.maps.Map(key.mapID)
	if err != nil {
		srv.log.Error("could not load a map for a script", "map", key.mapID, "err", err)
		return nil
	}
	if m == nil {
		return nil
	}
	srv.loadField(key, m)
	return &liveMap{srv, by, key, m}
}

// locked calls do with the field of the map, holding Server.mu. A map without data has none.
func (l *liveMap) locked(do func(srv *Server, f *field)) {
	srv := l.srv
	srv.loadField(l.key, l.m) // it goes when its instance has ended
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if f := srv.fields[l.key]; f != nil {
		do(srv, f)
	}
}

func (l *liveMap) land() *gamemap.Map { return mapData(l.m) }

// ID is the map's id.
func (l *liveMap) ID() int32 { return l.key.mapID }

// Name is MapleMap.java getMapName.
func (l *liveMap) Name() string {
	if d := l.land(); d != nil {
		return d.Name
	}
	return ""
}

// ReturnMapID is MapleMap.java getReturnMapId.
func (l *liveMap) ReturnMapID() int32 {
	if d := l.land(); d != nil {
		return int32(d.ReturnMap)
	}
	return gamemap.MapIDNone
}

// ReturnMap is MapleMap.java getReturnMap.
func (l *liveMap) ReturnMap() script.Map {
	key := l.key
	key.mapID = l.ReturnMapID()
	if where := l.srv.liveMap(l.s, key); where != nil {
		return where
	}
	return nil
}

// members returns who is on the map.
func (l *liveMap) members() (all []*member) {
	srv := l.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.onField(l.key, func(o *member, _ *view) { all = append(all, o) })
	return all
}

// Players are the characters on the map, in the order they came.
func (l *liveMap) Players() (clients []*script.Client) {
	for _, m := range l.members() {
		if l.s == nil {
			clients = append(clients, m.session.eventClient(m))
		} else {
			clients = append(clients, l.s.clientOf(m))
		}
	}
	return clients
}

// Broadcast sends a packet to everyone on the map.
func (l *liveMap) Broadcast(payload []byte) {
	w := rawPacket(payload)
	srv := l.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.onField(l.key, func(o *member, _ *view) { o.send(w) })
}

// WarpEveryone is MapleMap.java warpEveryone: all of them go to a spawn point of the map.
// It moves players, so only the scripts that may do that can.
func (l *liveMap) WarpEveryone(mapID int32) {
	l.warpEveryone(mapID, randomSpawnPoint, func(p script.Player) { p.ChangeMap(mapID) })
}

// WarpEveryoneTo is warpEveryone to a portal.
func (l *liveMap) WarpEveryoneTo(mapID, portalID int32) {
	choose := func(m *gamemap.Map) *gamemap.Portal { return m.PortalByID(int(portalID)) }
	l.warpEveryone(mapID, choose, func(p script.Player) { p.ChangeMapToPortal(mapID, portalID) })
}

func (l *liveMap) warpEveryone(mapID int32, choose func(*gamemap.Map) *gamemap.Portal, proxy func(script.Player)) {
	if l.s == nil {
		// an event's players are proxies that move in their own sessions
		for _, c := range l.Players() {
			proxy(c.Player)
		}
		return
	}
	l.s.npcTalk().changing()
	for _, m := range l.members() {
		warp := func(p *Player) {
			if err := p.session.changeMap(mapID, choose); err != nil {
				p.session.log.Error("could not warp", "map", mapID, "err", err)
			}
		}
		if m == l.s.player.member {
			warp(l.s.player)
		} else if !m.session.post(warp) {
			l.s.log.Warn("could not warp a player who is busy", "character", m.id, "map", mapID)
		}
	}
}

func portalOf(l *liveMap, p *gamemap.Portal) *script.MapPortal {
	if p == nil {
		return nil
	}
	id := int32(p.ID)
	return &script.MapPortal{
		ID: id, Name: p.Name, Target: p.TargetName,
		Position: script.Point{X: int32(p.Pos.X), Y: int32(p.Pos.Y)},
		SetState: func(open bool) {
			l.locked(func(_ *Server, f *field) { setIn(&f.portalStates, id, open) })
		},
		SetScript: func(name string) {
			l.locked(func(_ *Server, f *field) { setIn(&f.portalScripts, id, name) })
		},
	}
}

func setIn[K comparable, V any](m *map[K]V, k K, v V) {
	if *m == nil {
		*m = make(map[K]V)
	}
	(*m)[k] = v
}

// Portal returns the portal of that name, or nil.
func (l *liveMap) Portal(name string) *script.MapPortal {
	return portalOf(l, l.land().PortalByName(name))
}

// PortalByID returns the portal of that id, or nil.
func (l *liveMap) PortalByID(id int32) *script.MapPortal {
	return portalOf(l, l.land().PortalByID(int(id)))
}

// scripted is a portal with the script that a script gave it, if one did.
func (srv *Server) scripted(key fieldKey, portal *gamemap.Portal) *gamemap.Portal {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f := srv.fields[key]
	if f == nil {
		return portal
	}
	name, ok := f.portalScripts[int32(portal.ID)]
	if !ok {
		return portal
	}
	changed := *portal
	changed.Script = name
	return &changed
}

// Objects returns what lies or stands on the map.
func (l *liveMap) Objects(kind script.ObjectKind) (objects []script.MapObject) {
	at := func(p packet.Point) script.Point { return script.Point{X: p.X, Y: p.Y} }
	game, _ := l.srv.data.(*NPCs)
	if kind == script.NPCs {
		for _, n := range l.srv.npcsOn(l.key, l.m) {
			o := script.MapObject{OID: n.oid, ID: n.id, Position: script.Point{X: int32(n.x), Y: int32(n.cy)}}
			if game != nil {
				o.Name = game.name(n.id)
			}
			objects = append(objects, o)
		}
		return objects
	}
	l.locked(func(_ *Server, f *field) {
		switch kind {
		case script.Monsters:
			for _, m := range f.mobs {
				o := script.MapObject{OID: m.oid, ID: m.id, Position: script.Point{X: m.at.X, Y: m.at.Y}, HP: m.hp}
				if game != nil {
					o.Name = game.mobName(m.id)
				}
				objects = append(objects, o)
			}
		case script.Reactors:
			for _, r := range f.reactors {
				objects = append(objects, script.MapObject{OID: r.oid, ID: r.id, Name: r.name, Position: at(r.at), State: r.state})
			}
		case script.Items:
			for _, d := range f.drops {
				objects = append(objects, script.MapObject{OID: d.oid, ID: d.id, Position: at(d.at)})
			}
		case script.NPCs:
		}
	})
	return objects
}

// Areas is MapleMap.java getAreas.
func (l *liveMap) Areas() (areas []script.Rect) {
	if d := l.land(); d != nil {
		for _, r := range d.Areas {
			areas = append(areas, script.Rect{X: int32(r.X), Y: int32(r.Y), Width: int32(r.Width), Height: int32(r.Height)})
		}
	}
	return areas
}

// mapState is what scripts have changed about a field. Server.mu guards it.
type mapState struct {
	noDrops       bool // toggleDrops
	noSummons     bool // allowSummonState
	docked        bool // a boat is at the dock
	kites         []*kite
	effect        *fieldEffect
	portalStates  map[int32]bool
	portalScripts map[int32]string
	eventStarted  bool    // of a GM event, see MapleMap.java eventstarted
	quiz          *oxQuiz // the Ox quiz that is on
}

// fieldEffect is server/maps/MapEffect.java.
type fieldEffect struct {
	text string
	item int32
}

// Port of tools/PacketCreator.java startMapEffect.
func (e *fieldEffect) start() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_BLOW_WEATHER)
	w.WriteBool(false)
	w.WriteInt(e.item)
	w.WriteMapleString(e.text)
	return w
}

// StartMapEffect is MapleMap.java startMapEffect. While one is on, another does nothing.
func (l *liveMap) StartMapEffect(text string, effectID int32, durationMs int64) {
	l.locked(func(srv *Server, f *field) {
		if f.effect != nil {
			return
		}
		e := &fieldEffect{text, effectID}
		f.effect = e
		srv.toField(f, e.start())
		srv.after(time.Duration(durationMs)*time.Millisecond, func() {
			srv.mu.Lock()
			defer srv.mu.Unlock()
			w := packet.NewOpcodeWriter(opcodes.Send_BLOW_WEATHER) // removeMapEffect
			w.WriteByteInt(0)
			w.WriteInt(0)
			f.effect = nil
			srv.toField(f, w)
		})
	})
}

// showMapEffect and showBoat show who enters a map its effect and its boat. srv.mu must
// be held. Port of those parts of server/maps/MapleMap.java addPlayer.
func (srv *Server) showMapEffect(p *Player) {
	if f := srv.fields[p.field()]; f != nil && f.effect != nil {
		p.send(f.effect.start())
	}
}

func (srv *Server) showBoat(p *Player) {
	if f := srv.fields[p.field()]; f != nil && f.land != nil && f.land.HasBoat {
		p.send(boatPacket(f.docked))
	}
}

// Port of tools/PacketCreator.java boatPacket.
func boatPacket(docked bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CONTI_STATE)
	if docked {
		w.WriteByteInt(1)
	} else {
		w.WriteByteInt(2)
	}
	w.WriteByteInt(0)
	return w
}

// SetDocked is MapleMap.java setDocked.
func (l *liveMap) SetDocked(docked bool) {
	l.locked(func(_ *Server, f *field) { f.docked = docked })
}

// Docked is MapleMap.java getDocked.
func (l *liveMap) Docked() (docked bool) {
	l.locked(func(_ *Server, f *field) { docked = f.docked })
	return docked
}

// BroadcastShip is MapleMap.java broadcastShip.
func (l *liveMap) BroadcastShip(docked bool) {
	l.locked(func(srv *Server, f *field) {
		srv.toField(f, boatPacket(docked))
		f.docked = docked
	})
}

// BroadcastEnemyShip is MapleMap.java broadcastEnemyShip.
func (l *liveMap) BroadcastEnemyShip(docked bool) {
	l.locked(func(srv *Server, f *field) {
		w := packet.NewOpcodeWriter(opcodes.Send_CONTI_MOVE) // crogBoatPacket
		w.WriteByteInt(10)
		if docked {
			w.WriteByteInt(4)
		} else {
			w.WriteByteInt(5)
		}
		srv.toField(f, w)
		f.docked = docked
	})
}

// ToggleDrops is MapleMap.java toggleDrops.
func (l *liveMap) ToggleDrops() {
	l.locked(func(_ *Server, f *field) { f.noDrops = !f.noDrops })
}

// TakeItem is MapleMap.java makeDisappearItemFromMap.
func (l *liveMap) TakeItem(oid int32) {
	l.locked(func(srv *Server, f *field) {
		if d := f.drop(oid); d != nil && !d.taken {
			srv.removeDrop(f, d, dropRemoved(d.oid, 0, 0))
		}
	})
}

// ClearDrops is MapleMap.java clearDrops.
func (l *liveMap) ClearDrops() {
	l.locked(func(srv *Server, f *field) { srv.clearDrops(f) })
}

// clearDrops takes away everything that nobody is just picking up. srv.mu must be held.
func (srv *Server) clearDrops(f *field) {
	for _, d := range slices.Clone(f.drops) {
		if !d.taken {
			srv.removeDrop(f, d, dropRemoved(d.oid, 0, 0))
		}
	}
}

// DestroyNPC is MapleMap.java destroyNPC.
func (l *liveMap) DestroyNPC(npcID int32) {
	l.srv.destroyNPC(l.key, l.m, npcID)
}

// SpawnNPC is scripting/AbstractPlayerInteraction.java spawnNpc.
func (l *liveMap) SpawnNPC(npcID int32, at script.Point) {
	game, ok := l.srv.data.(*NPCs)
	if !ok || game.name(npcID) == "MISSINGNO" {
		return
	}
	l.srv.loadField(l.key, l.m)
	l.srv.mu.Lock()
	f := l.srv.fields[l.key]
	l.srv.mu.Unlock()
	if f != nil {
		l.srv.spawnMapNPC(f, npcID, at.X, at.Y)
	}
}

// spawnMapNPC puts an NPC on the map for good. srv.mu must not be held.
// Port of scripting/AbstractPlayerInteraction.java spawnNpc.
func (srv *Server) spawnMapNPC(f *field, id, atX, atY int32) {
	n := mapNPC{id: id, x: int(atX), y: int(atY), cy: int(atY), rx0: int(atX) + 50, rx1: int(atX) - 50}
	if below := f.land.FindFootholdBelow(data.Point{X: n.x, Y: n.y}); below != nil {
		n.fh = below.ID
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f.lastID++
	n.oid = f.lastID
	srv.toField(f, spawnNPC(n))
	srv.addNPC(f.key, n)
}

// npcsOn returns the NPCs of a field: those of the map data that are still there, and those
// that scripts added.
func (srv *Server) npcsOn(key fieldKey, m MapHandle) []mapNPC {
	k := &srv.npcKeepers
	k.mu.Lock()
	defer k.mu.Unlock()
	var list []mapNPC
	if m, ok := m.(npcMap); ok {
		list = m.npcs()
		if gone := k.gone[key]; len(gone) > 0 {
			list = slices.DeleteFunc(slices.Clone(list), func(n mapNPC) bool { return slices.Contains(gone, n.oid) })
		}
	}
	return append(slices.Clip(list), k.guests[key]...)
}

// destroyNPC takes all NPCs of an id off a field.
// Port of server/maps/MapleMap.java destroyNPC.
func (srv *Server) destroyNPC(key fieldKey, m MapHandle, id int32) {
	there := srv.npcsOn(key, m)
	srv.mu.Lock()
	defer srv.mu.Unlock()
	k := &srv.npcKeepers
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, n := range there {
		if n.id != id {
			continue
		}
		control := removeNPCController(n.oid)
		remove := ints(opcodes.Send_REMOVE_NPC, n.oid)
		srv.onField(key, func(o *member, _ *view) { o.send(control); o.send(remove) })

		isIt := func(o mapNPC) bool { return o.oid == n.oid }
		if slices.ContainsFunc(k.guests[key], isIt) {
			k.guests[key] = slices.DeleteFunc(k.guests[key], isIt)
		} else {
			if k.gone == nil {
				k.gone = make(map[fieldKey][]int32)
			}
			k.gone[key] = append(k.gone[key], n.oid)
		}
		if keeper, ok := k.m[key]; ok {
			keeper.npcs = slices.DeleteFunc(slices.Clone(keeper.npcs), isIt)
			k.m[key] = keeper
		}
	}
}

// ForceReactor is Reactor.java forceHitReactor.
func (l *liveMap) ForceReactor(oid int32, state int8) {
	l.locked(func(srv *Server, f *field) {
		if r := f.reactor(oid); r != nil {
			srv.resetReactor(f, r, state)
			srv.toField(f, reactorHit(r, 0))
		}
	})
}

// HitReactor is Reactor.java hitReactor, and after a delay delayedHitReactor. The reactor's
// script runs for the player who did it, in that player's session.
func (l *liveMap) HitReactor(oid int32, by *script.Client, delay time.Duration) {
	var f *field
	var r *reactor
	l.locked(func(_ *Server, found *field) { f, r = found, found.reactor(oid) })
	if r == nil {
		return
	}
	srv, who := l.srv, sessionOf(by)
	hit := func() {
		if who == nil || !who.post(func(p *Player) { srv.hitReactor(f, r, blow{}, p.session) }) {
			srv.hitReactor(f, r, blow{}, nil)
		}
	}
	switch {
	case delay > 0:
		srv.after(delay, hit)
	case who == nil || who == l.s || srv.sessionHere() == who:
		srv.hitReactor(f, r, blow{}, who)
	default:
		hit()
	}
}

// ResetReactors is MapleMap.java resetReactors.
func (l *liveMap) ResetReactors() {
	l.locked(func(srv *Server, f *field) { srv.resetReactors(f) })
}

// resetReactors puts all reactors back as they were, and brings the destroyed ones back at
// once. srv.mu must be held.
// Port of server/maps/MapleMap.java resetReactors.
func (srv *Server) resetReactors(f *field) {
	for _, r := range f.reactors {
		destroyed := r.gone
		r.respawns++
		r.gone = false
		srv.resetReactor(f, r, 0)
		if destroyed {
			srv.toField(f, reactorShown(r))
		} else {
			srv.toField(f, reactorHit(r, 0))
		}
	}
}

// ShuffleReactors is MapleMap.java shuffleReactors: the reactors swap places.
func (l *liveMap) ShuffleReactors() { l.ShuffleReactorRange(math.MinInt32, math.MaxInt32) }

// ShuffleReactorRange has the reactors of some ids swap places.
func (l *liveMap) ShuffleReactorRange(first, last int32) {
	l.locked(func(_ *Server, f *field) {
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

// GetReactorsByIDRange is MapleMap.java getReactorsByIdRange.
func (l *liveMap) GetReactorsByIDRange(first, last int32) []script.MapObject {
	return slices.DeleteFunc(l.Objects(script.Reactors), func(o script.MapObject) bool {
		return o.ID < first || o.ID > last
	})
}

var _ script.Reactor = (*reactorScript)(nil)
