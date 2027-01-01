package script

// The other objects that event scripts work with: java.util.ArrayList, and what a map,
// its reactors and its monsters can do besides being a Map and a MapChanger.

import (
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// ReactorMover is a Map on which scripts set reactors up without a hit.
type ReactorMover interface {
	// SetReactorState is Reactor.java setState, which shows nobody.
	SetReactorState(oid int32, state int8)
	// SetReactorEventState is Reactor.java setEventState: which of the state's items the
	// reactor takes, or any for -1.
	SetReactorEventState(oid int32, state int8)
	// ShuffleReactorObjects is MapleMap.java shuffleReactors(List): those swap places.
	ShuffleReactorObjects(oids []int32)
}

// MonsterTender is a Map that can put special monsters on it and look after them.
type MonsterTender interface {
	// SpawnMonsterNoDrops is spawnMonsterOnGroundBelow of a monster after disableDrops.
	SpawnMonsterNoDrops(mobID int32, at Point)
	// SpawnMonsterWithEffect is MapleMap.java spawnMonsterWithEffect.
	SpawnMonsterWithEffect(mobID, effect int32, at Point)
	// SpawnHorntail is MapleMap.java spawnHorntailOnGroundBelow.
	SpawnHorntail(at Point)
	// HealMonster is Monster.java heal.
	HealMonster(oid, hp, mp int32)
}

// ItemDropper is a Map on which scripts make things fall.
type ItemDropper interface {
	// SpawnItemDrop is MapleMap.java spawnItemDrop: an item falls from what stands at
	// from, for owner, at.
	SpawnItemDrop(from Point, owner *Client, item ItemStack, at Point, freeForAll, playerDrop bool)
	// DropLootOf is MapleMap.java dropLootOf: what a monster of that id drops.
	DropLootOf(mobID int32, to *Client, at Point)
}

// WorldAnnouncer is a Map whose world can be told of a victory.
type WorldAnnouncer interface {
	// WorldNotice is net/server/world/World.java dropMessage.
	WorldNotice(kind int32, message string)
}

// BalrogHost is a Map on which Balrog can be fought.
type BalrogHost interface {
	// NewBalrogFight is the constructor of server/life/BalrogFight.java.
	NewBalrogFight(wholeID, bodyID, rightClawID, sealedClawID int32, at Point) BalrogFight
}

// PinkBeanHost is a Map on which Pink Bean's guardians can be fought.
type PinkBeanHost interface {
	// NewPinkBeanFight is the constructor of server/life/PinkBeanFight.java.
	NewPinkBeanFight(at Point) PinkBeanFight
}

// PinkBeanFight is what scripts call on server/life/PinkBeanFight.java.
type PinkBeanFight interface {
	Start()
	Stop()
}

// BalrogFight is what scripts call on server/life/BalrogFight.java.
type BalrogFight interface {
	HeldDamage() int64
	Wake()
	// AddPart takes the monster of that object id as one more part of him.
	AddPart(oid int32)
	Finish()
	Stop()
}

// PortalWarper can warp everyone on a map to one portal of another.
type PortalWarper interface {
	WarpEveryoneTo(mapID, portalID int32)
}

// WorldNumbered is an EventWorld that says which world it is of.
type WorldNumbered interface{ WorldID() int32 }

// AliveCounter counts those on a map who are alive, when its players cannot say so
// themselves.
type AliveCounter interface{ CountAlivePlayers() int32 }

// GagaRescuer keeps the count of server/events/RescueGaga.java.
type GagaRescuer interface {
	RescuedGaga() int32
	RescueGagaAgain()
}

// eventsMap is what getEvents() of client/Character.java returns: the Map of the events a
// character has a record of, of which there is one.
func eventsMap(host GagaRescuer) methods {
	return methods{"get": {func(name string) any {
		if name != "rescueGaga" {
			return nil
		}
		return methods{"getCompleted": {host.RescuedGaga}, "complete": {host.RescueGagaAgain}}
	}}}
}

// MapSetter is client/Character.java setMap(int).
type MapSetter interface{ SetMapID(mapID int32) }

// MapLeaver is a map that can be told that a player is going: MapleMap.java removePlayer.
type MapLeaver interface{ RemovePlayer(c *Client) }

// EnvironmentMover moves the parts of a map, as ReactorHost does.
type EnvironmentMover interface {
	MoveEnvironment(name string, kind int32)
	ToggleEnvironment(name string)
}

// WorldControl changes a world, as the double exp event does.
type WorldControl interface {
	// SetExpRate is net/server/world/World.java setExpRate.
	SetExpRate(world, rate int32)
	// BroadcastWorld is broadcastPacket.
	BroadcastWorld(world int32, payload []byte)
}

// worldHandle is what scripts call on net/server/world/World.java.
func worldHandle(control WorldControl, world int32) methods {
	return methods{
		"setExpRate":      {func(rate int32) { control.SetExpRate(world, rate) }},
		"broadcastPacket": {func(sent packetRef) { control.BroadcastWorld(world, sent.payload) }},
	}
}

// Port of java.util.ArrayList's constructor, for the lists that scripts make.
func arrayListClass(javaEnv) javaClass {
	return javaClass{construct: []any{func() handle {
		var items []any
		return listRef{&items}.handle()
	}}}
}

// Port of server/life/BalrogFight.java's constructor.
func balrogFightClass(env javaEnv) javaClass {
	return javaClass{construct: []any{func(where mapRef, whole, body, right, sealed int32, at pointRef) methods {
		host, ok := where.Map.(BalrogHost)
		if !ok {
			panic("this method is not ported yet")
		}
		fight := host.NewBalrogFight(whole, body, right, sealed, at.Point)
		return methods{
			"getHeldDamage": {fight.HeldDamage},
			"wake":          {fight.Wake},
			"addPart":       {func(mob liveMobRef) { fight.AddPart(mob.OID) }},
			"finish":        {fight.Finish},
			"stop":          {fight.Stop},
		}
	}}}
}

// Port of server/life/PinkBeanFight.java's constructor.
func pinkBeanFightClass(javaEnv) javaClass {
	return javaClass{construct: []any{func(where mapRef, at pointRef) methods {
		host, ok := where.Map.(PinkBeanHost)
		if !ok {
			panic("this method is not ported yet")
		}
		fight := host.NewPinkBeanFight(at.Point)
		return methods{"start": {fight.Start}, "stop": {fight.Stop}}
	}}}
}

// reactorsOf are the object ids of the reactors in a list.
func reactorsOf(items []any) []int32 {
	var oids []int32
	for _, item := range items {
		if h, ok := item.(handle); ok {
			if o, ok := h.host.(objectRef); ok {
				oids = append(oids, o.OID)
			}
		}
	}
	return oids
}

// tendedMapMethods are the methods of MapleMap.java that need one of the interfaces above.
func (m *Manager) tendedMapMethods(where Map, h methods) {
	if mover, ok := where.(ReactorMover); ok {
		h["shuffleReactors"] = append(h["shuffleReactors"],
			func(some []objectRef) {
				oids := make([]int32, len(some))
				for i, o := range some {
					oids[i] = o.OID
				}
				mover.ShuffleReactorObjects(oids)
			},
			func(some listRef) { mover.ShuffleReactorObjects(reactorsOf(*some.items)) })
	}
	if tender, ok := where.(MonsterTender); ok {
		h["spawnMonsterWithEffect"] = []any{func(mob mobRef, effect int32, at pointRef) {
			tender.SpawnMonsterWithEffect(mob.id, effect, at.Point)
		}}
		h["spawnHorntailOnGroundBelow"] = []any{func(at pointRef) { tender.SpawnHorntail(at.Point) }}
	}
	if dropper, ok := where.(ItemDropper); ok {
		drop := func(from Point, owner charRef, item itemRef, at pointRef, ffa, playerDrop bool) {
			if owner.Client == nil || item.ItemStack == nil {
				panic("there is no one, or nothing, to drop")
			}
			dropper.SpawnItemDrop(from, owner.Client, *item.ItemStack, at.Point, ffa, playerDrop)
		}
		h["spawnItemDrop"] = []any{
			func(from liveMobRef, owner charRef, item itemRef, at pointRef, ffa, playerDrop bool) {
				drop(from.Position, owner, item, at, ffa, playerDrop)
			},
			func(from objectRef, owner charRef, item itemRef, at pointRef, ffa, playerDrop bool) {
				drop(from.Position, owner, item, at, ffa, playerDrop)
			},
			func(from charRef, owner charRef, item itemRef, at pointRef, ffa, playerDrop bool) {
				standing, ok := from.Player.(Positioned)
				if !ok {
					panic("this method is not ported yet")
				}
				drop(standing.Position(), owner, item, at, ffa, playerDrop)
			},
		}
		h["dropLootOf"] = []any{func(mobID int32, to charRef, at pointRef) {
			if to.Client == nil {
				panic("there is no one to drop for")
			}
			dropper.DropLootOf(mobID, to.Client, at.Point)
		}}
	}
	// Port of MapleMap.java countAlivePlayers.
	alive := func() int32 {
		if counter, ok := where.(AliveCounter); ok {
			return counter.CountAlivePlayers()
		}
		n := int32(0)
		for _, c := range where.Players() {
			sheet, ok := c.Player.(Sheet)
			if !ok {
				panic("this method is not ported yet")
			}
			if sheet.HP() > 0 {
				n++
			}
		}
		return n
	}
	h["countAlivePlayers"] = []any{alive}
	if world, ok := where.(WorldAnnouncer); ok {
		tell := func(message string) []any { return []any{func() { world.WorldNotice(6, message) }} }
		h["broadcastBalrogVictory"] = []any{func(leader string) {
			world.WorldNotice(6, "[Victory] "+leader+"'s party has successfully defeated the Balrog! Praise to them, they finished with "+strconv.Itoa(int(alive()))+" players alive.")
		}}
		h["broadcastHorntailVictory"] = tell("[Victory] To the crew that have finally conquered Horned Tail after numerous attempts, I salute thee! You are the true heroes of Leafre!!")
		h["broadcastZakumVictory"] = tell("[Victory] At last, the tree of evil that for so long overwhelmed Ossyria has fallen. To the crew that managed to finally conquer Zakum, after numerous attempts, victory! You are the true heroes of Ossyria!!")
		h["broadcastPinkBeanVictory"] = []any{func(channel int32) {
			world.WorldNotice(6, "[Victory] In a swift stroke of sorts, the crew that has attempted Pink Bean at channel "+strconv.Itoa(int(channel))+" has ultimately defeated it. The Temple of Time shines radiantly once again, the day finally coming back, as the crew that managed to finally conquer it returns victoriously from the battlefield!!")
		}}
	}
	if mover, ok := where.(EnvironmentMover); ok {
		h["moveEnvironment"] = []any{mover.MoveEnvironment}
		h["toggleEnvironment"] = []any{mover.ToggleEnvironment}
	}
	if warper, ok := where.(PortalWarper); ok {
		h["warpEveryone"] = append(h["warpEveryone"], warper.WarpEveryoneTo)
	}
	if leaver, ok := where.(MapLeaver); ok {
		h["removePlayer"] = []any{func(c charRef) { leaver.RemovePlayer(c.Client) }}
	}
}

// startMapEffect is client/Character.java startMapEffect: only the player sees it.
func (i *interaction) startMapEffect(text string, itemID int32, duration time.Duration) {
	w := packet.NewOpcodeWriter(opcodes.Send_BLOW_WEATHER) // MapEffect.java makeStartData
	w.WriteBool(false)
	w.WriteInt(itemID)
	w.WriteMapleString(text)
	i.send(w)
	time.AfterFunc(duration, func() {
		w := packet.NewOpcodeWriter(opcodes.Send_BLOW_WEATHER) // makeDestroyData
		w.WriteByteInt(0)
		w.WriteInt(0)
		i.send(w)
	})
}
