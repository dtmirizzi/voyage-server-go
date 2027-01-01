package script

import (
	"math"
	"slices"
	"time"
)

// MapHost is a Player that can show scripts its map. Without it getMap is not ported.
type MapHost interface {
	// Map is the map the player is on: getMap().
	Map() Map
	// WarpMap is client/Character.java getWarpMap outside of an event: the map of that id
	// on the player's channel, or nil if there is none.
	WarpMap(mapID int32) Map
	// MarketPortalID returns the id of a map's market portal, or a spawn point if there
	// is none. Port of AbstractPlayerInteraction.java getMarketPortalId.
	MarketPortalID(mapID int32) int32
}

// Map is what scripts can see of server/maps/MapleMap.java.
type Map interface {
	ID() int32
	Name() string
	ReturnMapID() int32
	// Players are the characters on the map.
	Players() []*Client
	// Broadcast is broadcastMessage(Packet), to everyone on the map.
	Broadcast(payload []byte)
	// StartMapEffect is MapleMap.java startMapEffect: it broadcasts the effect
	// immediately and removes it after the duration.
	StartMapEffect(text string, effectID int32, durationMs int64)
	WarpEveryone(mapID int32)
	// Portal returns the portal of that name, or nil.
	Portal(name string) *MapPortal
	// Objects returns what lies or stands on the map, in no particular order.
	Objects(kind ObjectKind) []MapObject
	// Docked is MapleMap.java getDocked: whether a boat is at the dock.
	Docked() bool
}

// MapChanger is a Map that scripts can change. Without it those methods are not ported.
type MapChanger interface {
	KillAllMonsters()
	// Reset is resetMapObjects(int, boolean): drops, monsters and reactors start over.
	Reset(difficulty int32, pq bool)
	// SpawnAll is spawnAllMonstersFromMapSpawnList(int, boolean).
	SpawnAll(difficulty int32, pq bool)
	// SpawnMonster is spawnMonsterOnGroundBelow(int, int, int).
	SpawnMonster(mobID int32, at Point)
	DestroyNPC(npcID int32)
	ToggleDrops()
	// ForceReactor is Reactor.forceHitReactor, and HitReactor is Reactor.hitReactor.
	ForceReactor(oid int32, state int8)
	// The hit comes after a delay, which is 0 but for delayedHitReactor.
	HitReactor(oid int32, by *Client, delay time.Duration)
	ShuffleReactors()
	// TakeItem is makeDisappearItemFromMap: the item lying there is gone.
	TakeItem(oid int32)
	// AllowSummonState is MapleMap.java allowSummonState.
	AllowSummonState(allowed bool)
	// KillAllMonstersNotFriendly is MapleMap.java killAllMonstersNotFriendly.
	KillAllMonstersNotFriendly()
	// ClearDrops is MapleMap.java clearDrops.
	ClearDrops()
	// ResetReactors is MapleMap.java resetReactors.
	ResetReactors()
	// GetReactorsByIDRange returns reactors whose type ID is in the given range.
	GetReactorsByIDRange(first, last int32) []MapObject
	// InstanceMapRespawn is MapleMap.java instanceMapRespawn.
	InstanceMapRespawn()
	// InstanceMapForceRespawn is MapleMap.java instanceMapForceRespawn.
	InstanceMapForceRespawn()
	// KillMonsters is MapleMap.java killMonster(int), or killMonsterWithDrops.
	KillMonsters(mobID int32, withDrops bool)
	// BroadcastShip and BroadcastEnemyShip are MapleMap.java broadcastShip and
	// broadcastEnemyShip: a boat, or a Crimson Balrog's, comes to the dock or leaves.
	BroadcastShip(docked bool)
	BroadcastEnemyShip(docked bool)
}

// MobGenController is a Map whose mob spawn can be toggled.
type MobGenController interface {
	// SetMobGen is MapleMap.java setMobGen: enable or disable spawning of a mob.
	SetMobGen(mobID int32, on bool)
}

// NPCSpawner is a Map on which scripts can put an NPC.
type NPCSpawner interface {
	// SpawnNPC is scripting/AbstractPlayerInteraction.java spawnNpc: the NPC of that id
	// stands there, on the foothold below. Nothing happens for an id that no NPC has.
	SpawnNPC(npcID int32, at Point)
}

// MapAreas is a Map with the areas of a party quest's puzzle.
type MapAreas interface {
	Areas() []Rect
}

// noReturnMap is constants/id/MapId.java NONE, a return map that means the map itself.
const noReturnMap = 999999999

// Point is java.awt.Point.
type Point struct{ X, Y int32 }

func (p Point) methods() methods {
	return methods{
		"x":    {property(func() any { return p.X })},
		"y":    {property(func() any { return p.Y })},
		"getX": {func() float64 { return float64(p.X) }}, // a double in Java
		"getY": {func() float64 { return float64(p.Y) }},
		"distance": {func(q pointRef) float64 {
			return math.Hypot(float64(p.X)-float64(q.X), float64(p.Y)-float64(q.Y))
		}},
	}
}

// Rect is java.awt.Rectangle.
type Rect struct{ X, Y, Width, Height int32 }

// Contains is Rectangle.contains(Point): the right and bottom edges are outside.
func (r Rect) Contains(p Point) bool {
	return p.X >= r.X && p.Y >= r.Y && p.X-r.X < r.Width && p.Y-r.Y < r.Height
}

// MapPortal is a portal of a map, as scripts see it.
type MapPortal struct {
	ID       int32
	Name     string
	Position Point
	Target   string // the name of the portal it leads to
	// SetState and SetScript are setPortalState and setScriptName of GenericPortal.java.
	SetState  func(open bool)
	SetScript func(name string)
}

// ObjectKind is a kind of thing on a map, from server/maps/MapObjectType.java.
type ObjectKind int

// The kinds that scripts look for.
const (
	Monsters ObjectKind = iota
	NPCs
	Reactors
	Items
)

// MapObject is a monster, NPC, reactor or item on a map.
type MapObject struct {
	OID      int32
	ID       int32 // the monster's, NPC's, reactor's or item's id
	Name     string
	Position Point
	State    int8  // of a reactor
	HP       int32 // of a monster
}

// mapRef, pointRef and itemRef are the parameters of methods that take a map, a position
// or an item lying on a map.
type (
	mapRef    struct{ Map }
	pointRef  struct{ Point }
	objectRef struct{ MapObject }
)

func pointHandle(p Point) handle {
	return handle{pointRef{p}, p.methods()}
}

// mapHandle is a map as scripts see it: the port of what they call on MapleMap.java.
func (m *Manager) mapHandle(where Map) handle {
	if where == nil {
		return handle{}
	}
	object := func(kind ObjectKind, is func(MapObject) bool) handle {
		for _, o := range where.Objects(kind) {
			if is(o) {
				return objectHandle(where, kind, o)
			}
		}
		return handle{}
	}
	byID := func(kind ObjectKind) []any {
		return []any{func(id int32) handle {
			return object(kind, func(o MapObject) bool { return o.ID == id })
		}}
	}
	all := func(kind ObjectKind) []any {
		return []any{func() list {
			var objects list
			for _, o := range where.Objects(kind) {
				objects = append(objects, objectHandle(where, kind, o))
			}
			return objects
		}}
	}
	count := func(kind ObjectKind) []any {
		return []any{func() int32 { return int32(len(where.Objects(kind))) }}
	}
	countMonster := func(low, high int32) int32 {
		n := int32(0)
		for _, o := range where.Objects(Monsters) {
			if o.ID >= low && o.ID <= high {
				n++
			}
		}
		return n
	}
	notice := []any{func(kind int32, message string) {
		where.Broadcast(serverNotice(kind, message).Bytes())
	}}
	players := []any{func() list { return m.characters(where.Players()) }}

	h := notPorted(mapNotPorted).extend(methods{
		"getId":          {where.ID},
		"getMapName":     {where.Name},
		"getReturnMapId": {where.ReturnMapID},
		"startMapEffect": {func(msg string, effectId int32) { where.StartMapEffect(msg, effectId, 30000) }, where.StartMapEffect},
		"equals": {func(o mapRef) bool {
			return o.Map != nil && o.ID() == where.ID()
		}},
		"isCPQWinnerMap": {func() bool { return isCarnivalMap(where.ID(), 3) }},
		"isCPQLoserMap":  {func() bool { return isCarnivalMap(where.ID(), 4) }},
		"countPlayers":   {func() int32 { return int32(len(where.Players())) }},
		"getGuildBoss": {func() handle {
			boss, ok := where.(GuildBossMap)
			if !ok {
				panic("this method is not ported yet")
			}
			if !boss.HasGuildBoss() {
				return handle{}
			}
			return handle{methods: methods{"start": {func(mob liveMobRef) { boss.StartGuildBoss(mob.OID) }}}}
		}},
		"getPlayers":    players,
		"getAllPlayers": players,
		"getCharacters": players,
		"getCharacterById": {func(id int32) handle {
			for _, c := range where.Players() {
				if c.Player.ID() == id {
					return m.character(c)
				}
			}
			return handle{}
		}},
		"warpEveryone": {where.WarpEveryone},
		"broadcastMessage": {
			func(sent packetRef) { where.Broadcast(sent.payload) },
			// (source, packet, repeatToSource)
			func(source charRef, sent packetRef, repeat bool) {
				for _, c := range where.Players() {
					if repeat || source.Client == nil || c.Player.ID() != source.Player.ID() {
						c.Sink.SendPacket(sent.payload)
					}
				}
			},
		},
		// dropMessage calls broadcastStringMessage.
		"dropMessage":            notice,
		"broadcastStringMessage": notice,
		"getPortal":              portalGetters(where),
		"containsNPC": {func(id int32) bool {
			return slices.ContainsFunc(where.Objects(NPCs), func(o MapObject) bool { return o.ID == id })
		}},
		"getMonsters":    all(Monsters),
		"countMonsters":  count(Monsters),
		"countMonster":   {func(id int32) int32 { return countMonster(id, id) }, countMonster},
		"getMonsterById": byID(Monsters),
		"getNPCById":     byID(NPCs),
		"getReactors":    all(Reactors),
		"getReactorById": byID(Reactors),
		"getReactorByName": {func(name string) handle {
			return object(Reactors, func(o MapObject) bool { return o.Name == name })
		}},
		"getReactorByOid": {func(oid int32) handle {
			return object(Reactors, func(o MapObject) bool { return o.OID == oid })
		}},
		"isAllReactorState": {func(id, state int32) bool { return allReactorsIn(where, id, state) }},
		"getItems":          all(Items),
		"countItems":        count(Items),
		"getDocked": {func() bool {
			if host, ok := where.(interface{ Docked() bool }); ok {
				return host.Docked()
			}
			return false
		}},
		"getMapObject": {func(oid int32) handle {
			for _, kind := range []ObjectKind{NPCs, Monsters, Reactors, Items} {
				if h := object(kind, func(o MapObject) bool { return o.OID == oid }); h.methods != nil {
					return h
				}
			}
			return handle{}
		}},
	})
	if host, ok := where.(interface{ ReturnMap() Map }); ok {
		h["getReturnMap"] = []any{func() handle {
			if where.ReturnMapID() == noReturnMap {
				return m.mapHandle(where)
			}
			return m.mapHandle(host.ReturnMap())
		}}
	}
	if portals, ok := where.(interface{ PortalByID(int32) *MapPortal }); ok {
		h["getPortal"] = append(h["getPortal"], func(id int32) handle { return portals.PortalByID(id).handle() })
	}
	if areas, ok := where.(MapAreas); ok {
		h.extend(m.areaMethods(where, areas))
	}
	if change, ok := where.(MapChanger); ok {
		h.extend(changerMethods(where, change))
	}
	h.extend(shipMethods(where))
	if dojo, ok := where.(DojoArena); ok {
		h["spawnDojoMonster"] = []any{func(mob mobRef) { dojo.SpawnDojoMonster(mob.id, mob.boss == nil || *mob.boss) }}
	}
	m.tendedMapMethods(where, h)
	return handle{mapRef{where}, h}
}

// portalGetters are the overloads of getPortal: by name, and, on a map that can find one
// by its id, by id.
func portalGetters(where Map) []any {
	overloads := []any{func(name string) handle { return where.Portal(name).handle() }}
	if host, ok := where.(interface{ PortalByID(id int32) *MapPortal }); ok {
		overloads = append(overloads, func(id int32) handle { return host.PortalByID(id).handle() })
	}
	return overloads
}

// isCarnivalMap tells whether a map is the room of that number of a monster carnival: 3 for
// the winners and 4 for the losers. Port of MapleMap.java isCPQWinnerMap and isCPQLoserMap.
func isCarnivalMap(mapID, room int32) bool {
	first, second := mapID-980000000-room, mapID-980030000-100*room
	return first%100 == 0 && first >= 100 && first <= 600 ||
		second%1000 == 0 && second >= 1000 && second <= 3000
}

// Port of MapleMap.java isAllReactorState.
func allReactorsIn(where Map, id, state int32) bool {
	return !slices.ContainsFunc(where.Objects(Reactors), func(o MapObject) bool {
		return o.ID == id && int32(o.State) != state
	})
}

func (*Manager) areaMethods(where Map, areas MapAreas) methods {
	area := func(n int32) Rect {
		all := areas.Areas()
		if n < 0 || int(n) >= len(all) {
			panic("the map has no area of that number")
		}
		return all[n]
	}
	object := func(r Rect) methods {
		return methods{"contains": {func(p pointRef) bool { return r.Contains(p.Point) }}}
	}
	return methods{
		"getArea": {func(n int32) methods { return object(area(n)) }},
		"getAreas": {func() list {
			var all list
			for _, r := range areas.Areas() {
				all = append(all, object(r))
			}
			return all
		}},
		// Port of MapleMap.java getNumPlayersInArea.
		"getNumPlayersInArea": {func(n int32) int32 {
			r, inside := area(n), int32(0)
			for _, c := range where.Players() {
				if at, ok := c.Player.(Positioned); ok && r.Contains(at.Position()) {
					inside++
				}
			}
			return inside
		}},
	}
}

func changerMethods(where Map, change MapChanger) methods {
	return methods{
		"killAllMonsters": {change.KillAllMonsters},
		"spawnMonsterOnGroundBelow": {
			func(id, x, y int32) { change.SpawnMonster(id, Point{x, y}) },
			func(mob mobRef, at pointRef) {
				if mob.options != nil && mob.options.noDrops {
					tender, ok := where.(MonsterTender)
					if !ok {
						panic("this method is not ported yet")
					}
					tender.SpawnMonsterNoDrops(mob.id, at.Point)
					return
				}
				change.SpawnMonster(mob.id, at.Point)
			},
		},
		"destroyNPC": {change.DestroyNPC},
		// spawnMonster leaves it where setPosition put it, in the air if need be.
		"spawnMonster": {func(mob mobRef) {
			host, ok := where.(AirSpawner)
			if !ok || mob.options == nil || mob.options.at == nil {
				panic("this method is not ported yet")
			}
			host.SpawnInAir(mob.id, *mob.options.at)
		}},
		"toggleDrops": {change.ToggleDrops},
		"setMobGen": {func(mobID int32, on bool) {
			if m, ok := where.(MobGenController); ok {
				m.SetMobGen(mobID, on)
			}
		}},
		"shuffleReactors": {change.ShuffleReactors},
		"resetMapObjects": {func() { change.Reset(1, false) }, change.Reset},
		"resetPQ": {
			func() { change.Reset(1, true) },
			func(difficulty int32) { change.Reset(difficulty, true) },
		},
		"spawnAllMonstersFromMapSpawnList": {func() { change.SpawnAll(1, false) }, change.SpawnAll},
		"makeDisappearItemFromMap": {func(item objectRef) bool {
			if item.OID != 0 {
				change.TakeItem(item.OID)
			}
			return true
		}},
		// It moves the reactors that nobody touched yet to state 1.
		"setReactorState": {func() {
			for _, o := range where.Objects(Reactors) {
				if o.State < 1 {
					change.ForceReactor(o.OID, 1)
				}
			}
		}},
		"allowSummonState":           {change.AllowSummonState},
		"killAllMonstersNotFriendly": {change.KillAllMonstersNotFriendly},
		"clearDrops":                 {change.ClearDrops},
		"resetReactors":              {change.ResetReactors},
		"getReactorsByIdRange": {func(first, last int32) list {
			reactors := change.GetReactorsByIDRange(first, last)
			var all list
			for _, r := range reactors {
				all = append(all, objectHandle(where, Reactors, r))
			}
			return all
		}},
		"instanceMapRespawn":      {change.InstanceMapRespawn},
		"instanceMapForceRespawn": {change.InstanceMapForceRespawn},
		"killMonster":             {func(id int32) { change.KillMonsters(id, false) }},
		"killMonsterWithDrops":    {func(id int32) { change.KillMonsters(id, true) }},
		"broadcastShip":           {change.BroadcastShip},
		"broadcastEnemyShip":      {change.BroadcastEnemyShip},
	}
}

func (p *MapPortal) handle() handle {
	if p == nil {
		return handle{}
	}
	h := methods{
		"getId":          {func() int32 { return p.ID }},
		"getName":        {func() string { return p.Name }},
		"getTarget":      {func() string { return p.Target }},
		"getPosition":    {func() handle { return pointHandle(p.Position) }},
		"setPortalState": notPortedOverloads,
		"setScriptName":  notPortedOverloads,
	}
	if p.SetState != nil {
		h["setPortalState"] = []any{p.SetState}
	}
	if p.SetScript != nil {
		h["setScriptName"] = []any{p.SetScript}
	}
	return handle{portalRef{p}, h}
}

type portalRef struct{ *MapPortal }

func objectHandle(where Map, kind ObjectKind, o MapObject) handle {
	h := methods{
		"getObjectId": {func() int32 { return o.OID }},
		"getId":       {func() int32 { return o.ID }},
		"getName":     {func() string { return o.Name }},
		"getPosition": {func() handle { return pointHandle(o.Position) }},
	}
	switch kind {
	case Monsters:
		h["getHp"] = []any{func() int32 { return o.HP }}
		if tender, ok := where.(MonsterTender); ok {
			h["heal"] = []any{func(hp, mp int32) { tender.HealMonster(o.OID, hp, mp) }}
		}
	case Items:
		delete(h, "getId") // MapItem.java has only getItemId
		h["getItemId"] = []any{func() int32 { return o.ID }}
	case Reactors:
		h["getState"] = []any{func() int8 { return o.State }}
		if mover, ok := where.(ReactorMover); ok {
			h["setState"] = []any{func(state int8) { mover.SetReactorState(o.OID, state) }}
			h["setEventState"] = []any{func(state int8) { mover.SetReactorEventState(o.OID, state) }}
		}
		h["hitReactor"], h["forceHitReactor"] = notPortedOverloads, notPortedOverloads
		h["delayedHitReactor"] = notPortedOverloads
		if change, ok := where.(MapChanger); ok {
			h["hitReactor"] = []any{func(by clientRef) { change.HitReactor(o.OID, by.Client, 0) }}
			h["delayedHitReactor"] = []any{func(by clientRef, delay int64) {
				change.HitReactor(o.OID, by.Client, time.Duration(delay)*time.Millisecond)
			}}
			h["forceHitReactor"] = []any{func(state int8) { change.ForceReactor(o.OID, state) }}
		}
	}
	return handle{objectRef{o}, h}
}

// warpMap is client/Character.java getWarpMap: during an event, the event's copy of a map.
func (i *interaction) warpMap(host MapHost) func(id int32) Map {
	if in := i.eventInstance(); in != nil {
		return in.Map
	}
	return host.WarpMap
}

// mapMethods are the methods of AbstractPlayerInteraction.java about maps: getMap(),
// getMap(int), getWarpMap and the shortcuts to a map's methods.
func (i *interaction) mapMethods() methods {
	host, ok := i.player().(MapHost)
	if !ok {
		return nil
	}
	warpMap := i.warpMap(host)
	// A method on a map that does not exist is a NullPointerException in Java.
	existing := func(id int32) Map {
		if where := warpMap(id); where != nil {
			return where
		}
		panic("there is no such map")
	}
	get := func(id int32) handle { return i.manager.mapHandle(warpMap(id)) }
	h := methods{
		"getMap":                {func() handle { return i.manager.mapHandle(host.Map()) }, get},
		"getWarpMap":            {get},
		"countAllMonstersOnMap": {func(id int32) int32 { return int32(len(existing(id).Objects(Monsters))) }},
		"countMonster":          {func() int32 { return int32(len(host.Map().Objects(Monsters))) }},
		"isAllReactorState":     {func(id, state int32) bool { return allReactorsIn(host.Map(), id, state) }},
	}
	if _, ok := host.Map().(NPCSpawner); ok {
		h["spawnNpc"] = []any{func(id int32, at pointRef, where mapRef) {
			spawner, ok := where.Map.(NPCSpawner)
			if !ok {
				panic("there is no such map")
			}
			spawner.SpawnNPC(id, at.Point)
		}}
	}
	if _, ok := host.Map().(MapChanger); ok {
		change := func(id int32) MapChanger { return existing(id).(MapChanger) }
		h["resetMapObjects"] = []any{func(id int32) { change(id).Reset(1, false) }}
	}
	return h
}

// mapNotPorted is what scripts call on a map that needs more than a MapHost has. The
// first two take objects that scripts can only make with Java classes, but for an overload
// of the second.
// mobRef is the parameter of methods that take a Monster that is on no map yet.
type mobRef struct {
	id      int32
	boss    *bool // what setBoss said, nil if it said nothing
	options *mobOptions
}

// AirSpawner is a Map that can have a monster where it is put, above any floor.
type AirSpawner interface {
	SpawnInAir(mobID int32, at Point)
}

// mobOptions is what scripts have changed of a monster before it is on a map.
type mobOptions struct {
	noDrops bool
	at      *Point // what setPosition said
}

var mapNotPorted = []string{
	"broadcastMessage", "spawnMonsterOnGroundBelow",
	"destroyNPC", "getArea", "getAreas", "getNumPlayersInArea", "getReturnMap",
	"setAllowSpawnPointInBox", "spawnHorntailOnGroundBelow", "spawnItemDrop",
	"killAllMonsters", "makeDisappearItemFromMap", "resetMapObjects",
	"resetPQ", "setReactorState", "shuffleReactors", "spawnAllMonstersFromMapSpawnList",
	"toggleDrops", "allowSummonState", "killAllMonstersNotFriendly", "clearDrops", "resetReactors",
	"getReactorsByIdRange", "instanceMapRespawn", "instanceMapForceRespawn", "killMonster",
	"killMonsterWithDrops", "broadcastShip", "broadcastEnemyShip",
}
