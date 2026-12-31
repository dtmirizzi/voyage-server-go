package script

import (
	"errors"
	"strconv"
	"time"
)

// Reactor is the reactor a script runs for, on its map: what a script can ask of
// server/maps/Reactor.java and, through it, of server/maps/MapleMap.java.
type Reactor interface {
	ID() int32
	ObjectID() int32
	Name() string
	State() int32
	Position() (x, y int32)
	// HitByAttack is isRecentHitFromAttack: a player's blow was what last set it off.
	HitByAttack() bool
	// Hit is hitReactor(c), which sets it off without a blow.
	Hit()
	// Drop is ReactorActionManager.java dropItems. A delayed drop falls one thing at a time.
	Drop(d ReactorDrop)
	// DropFrom is ReactorActionManager.java dropFrom: drops specific items with delays.
	DropFrom(d ReactorDropFrom)
	// DropOwn drops what the customs folder gives this reactor.
	DropOwn()
	// DropItemFor drops one item that lasts this many minutes.
	DropItemFor(item, minutes int32)
	// Step is step(inside): somebody stepped into the reactor, or out of it.
	Step(inside bool)

	MapID() int32
	// AllInState is isAllReactorState.
	AllInState(reactorID, state int32) bool
	// SpawnMonsters puts monsters at a place, or on the ground below it.
	SpawnMonsters(id, quantity, x, y int32, onGround bool)
	HasMonster(id int32) bool
	KillMonsters(id int32, withDrops bool)
	SpawnNPC(id, x, y int32)
	// DestroyNPC is MapleMap.java destroyNPC.
	DestroyNPC(id int32)
	// SpawnFakeMonster is spawnFakeMonsterOnGroundBelow: a monster that nobody can hit yet.
	SpawnFakeMonster(id, x, y int32)
	// CreateMapMonitor is server/maps/MapMonitor.java: once nobody is on the map, it starts
	// over and the portal of that name opens.
	CreateMapMonitor(mapID int32, portal string)
	// MoveEnvironment moves a part of the map: 1 sets it going, 2 stops it. ToggleEnvironment
	// does whichever it does not do yet.
	MoveEnvironment(name string, kind int32)
	ToggleEnvironment(name string)
	// Later runs something after a while, if the player is still there then.
	Later(wait time.Duration, do func())
}

// ReactorDrop says what a reactor drops besides its items: with Meso, one time in MesoChance,
// from MinMeso to below MaxMeso, and that again until there are MinItems things.
type ReactorDrop struct {
	Delayed                                bool
	X, Y                                   int32
	Meso                                   bool
	MesoChance, MinMeso, MaxMeso, MinItems int32
}

// DropEntry is a single item to drop from dropFrom.
type DropEntry struct {
	ItemID, Quantity int32
	Chance           int32 // in a million
}

// ReactorDropFrom is a set of items to drop from dropFrom.
type ReactorDropFrom struct {
	Entries []DropEntry
	X, Y    int32
}

// ReactorEvent is what happened to a reactor: the function of its script that is called.
type ReactorEvent string

// The functions of reactor scripts. Only the first may be missing.
const (
	ReactorHit     ReactorEvent = "hit"
	ReactorAct     ReactorEvent = "act"
	ReactorTouch   ReactorEvent = "touch"
	ReactorUntouch ReactorEvent = "untouch"
)

// RunReactor tells reactor/<id>.js what happened to its reactor. Each time the script is
// evaluated anew, so it remembers nothing.
// Port of scripting/reactor/ReactorScriptManager.java.
func (m *Manager) RunReactor(c *Client, r Reactor, event ReactorEvent) {
	rt := m.load("reactor/" + strconv.Itoa(int(r.ID())) + ".js")
	if rt == nil {
		return
	}
	if err := rt.Set("rm", reactorMethods(m, c, r)); err != nil {
		m.log.Error("reactor script failed", "reactor", r.ID(), "event", event, "err", err)
		return
	}
	_, err := rt.Invoke(string(event))
	if err != nil && (event != ReactorHit || !errors.Is(err, ErrNoFunction)) {
		m.log.Error("reactor script failed", "reactor", r.ID(), "event", event, "err", err)
	}
}

// reactorMethods lists the methods of the "rm" of reactor scripts.
// Port of scripting/reactor/ReactorActionManager.java.
func reactorMethods(m *Manager, c *Client, r Reactor) methods {
	i := &interaction{manager: m, client: c, questNPC: npcMapleAdministrator}
	// getPosition is a little above the reactor, so that what appears there finds its ground.
	above := func() (x, y int32) {
		x, y = r.Position()
		return x, y - 10
	}
	spawn := func(id, quantity int32) {
		x, y := above()
		r.SpawnMonsters(id, quantity, x, y, true)
	}
	drop := func(meso bool, chance, least, most, items int32) {
		x, y := r.Position()
		r.Drop(ReactorDrop{true, x, y, meso, chance, least, most, items})
	}
	// Those without a place all end up dropping one thing at a time, as sprayItems does.
	drops := []any{
		func() { drop(false, 0, 0, 0, 0) },
		func(meso bool, chance, least, most int32) { drop(meso, chance, least, most, 0) },
		drop,
		func(x, y int32, meso bool, chance, least, most, items int32) {
			r.Drop(ReactorDrop{true, x, y, meso, chance, least, most, items})
		},
	}
	// The map is the reactor's, with what the player can tell of it besides.
	where := func() handle {
		h := handle{methods: notPorted(mapNotPorted)}
		if host, ok := i.player().(MapHost); ok {
			on := host.Map()
			if on.ID() != r.MapID() { // the player has left the reactor's map
				if theirs := host.WarpMap(r.MapID()); theirs != nil {
					on = theirs
				}
			}
			h = m.mapHandle(on)
		}
		h.methods = h.methods.extend(methods{
			"getId":                {r.MapID},
			"killMonster":          {func(id int32) { r.KillMonsters(id, false) }},
			"killMonsterWithDrops": {func(id int32) { r.KillMonsters(id, true) }},
			"moveEnvironment":      {r.MoveEnvironment},
			"toggleEnvironment":    {r.ToggleEnvironment},
			"spawnMonsterOnGroundBelow": {
				func(id, x, y int32) { r.SpawnMonsters(id, 1, x, y, true) },
				func(mob mobRef, at pointRef) { r.SpawnMonsters(mob.id, 1, at.X, at.Y, true) },
			},
			"isAllReactorState": {r.AllInState},
		})
		if h.methods["getMonsterById"] == nil { // scripts mostly ask whether there is one
			h.methods["getMonsterById"] = []any{func(id int32) handle {
				if !r.HasMonster(id) {
					return handle{}
				}
				return handle{methods: methods{"getId": {func() int32 { return id }}}}
			}}
		}
		return h
	}
	rm := i.methods().extend(notPorted(reactorNotPorted)).extend(methods{
		"hitReactor": {r.Hit},
		"getReactor": {func() methods {
			return methods{
				"getId":                 {r.ID},
				"getObjectId":           {r.ObjectID},
				"getName":               {r.Name},
				"getState":              {r.State},
				"getPosition":           {func() handle { return pointAt(r.Position()) }},
				"getMap":                {where},
				"isRecentHitFromAttack": {r.HitByAttack},
				"hitReactor":            {func(any) { r.Hit() }},
			}
		}},
		"getPosition":       {func() handle { return pointAt(above()) }},
		"getMap":            {where},
		"isAllReactorState": {r.AllInState},
		"sprayItems":        drops,
		"dropItems": append(drops[:len(drops):len(drops)], func(delayed bool, x, y int32, meso bool, chance, least, most, items int32) {
			r.Drop(ReactorDrop{delayed, x, y, meso, chance, least, most, items})
		}),
		"spawnMonster": {
			func(id int32) { spawn(id, 1) },
			spawn,
			func(id, x, y int32) { r.SpawnMonsters(id, 1, x, y, false) },
			func(id, quantity, x, y int32) { r.SpawnMonsters(id, quantity, x, y, true) },
			func(id, quantity int32, at pointRef) { r.SpawnMonsters(id, quantity, at.X, at.Y, true) },
		},
		"killMonster": {
			func(id int32) { r.KillMonsters(id, false) },
			r.KillMonsters,
		},
		"spawnNpc": {
			func(id int32) {
				x, y := above()
				r.SpawnNPC(id, x, y)
			},
			func(id int32, at pointRef) { r.SpawnNPC(id, at.X, at.Y) },
		},
		"summonBossDelayed": {func(id, delay, x, y int32, music, message string) {
			r.Later(time.Duration(delay)*time.Millisecond, func() {
				r.SpawnMonsters(id, 1, x, y, false)
				i.broadcast(environmentChange(music, 6))
				i.broadcast(serverNotice(6, message))
			})
		}},
		"destroyNpc":       {r.DestroyNPC},
		"dropOwn":          {r.DropOwn},
		"dropItemFor":      {r.DropItemFor},
		"step":             {r.Step},
		"createMapMonitor": {r.CreateMapMonitor},
		"spawnFakeMonster": {func(id int32) {
			x, y := above()
			r.SpawnFakeMonster(id, x, y)
		}},
		"dropFrom": {func(contents ...int32) {
			if len(contents) < 3 || len(contents)%3 != 0 {
				return
			}
			x, y := r.Position()
			var entries []DropEntry
			for i := 0; i+2 < len(contents); i += 3 {
				itemID, qty, chance := contents[i], contents[i+1], contents[i+2]
				entries = append(entries, DropEntry{itemID, qty, chance})
			}
			if len(entries) > 0 {
				r.DropFrom(ReactorDropFrom{Entries: entries, X: x, Y: y})
			}
		}},
	})
	if guardian, ok := r.(GuardianReactor); ok {
		rm["dispelAllMonsters"] = []any{guardian.DispelAllMonsters}
	}
	return rm
}

func pointAt(x, y int32) handle { return pointHandle(Point{x, y}) }

// This needs the carnival's guardians.
var reactorNotPorted = []string{"dispelAllMonsters"}
