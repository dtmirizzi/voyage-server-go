package script

// What scripts call on an event and on its instances that needs the event runtime.

import "time"

// EventShip is a Map that boats, trains and the like stop at: setDocked of
// server/maps/MapleMap.java. MapChanger has the two broadcasts of their comings and goings.
type EventShip interface {
	SetDocked(docked bool)
}

// spawnCloser is a Map that can stop its monsters from coming back: MapleMap.java
// closeMapSpawnPoints. rangeShuffler is one on which the reactors of some ids can swap
// places: shuffleReactors(int, int).
type (
	spawnCloser   interface{ CloseSpawnPoints() }
	rangeShuffler interface{ ShuffleReactorRange(first, last int32) }
)

// shipMethods are what scripts call on a map of an EventShip, and on any map that can be
// changed, for the ways in which MapleMap.java puts it back.
func shipMethods(where Map) methods {
	h := methods{}
	if closer, ok := where.(spawnCloser); ok {
		h["closeMapSpawnPoints"] = []any{closer.CloseSpawnPoints}
	}
	if shuffler, ok := where.(rangeShuffler); ok {
		if change, ok := where.(MapChanger); ok {
			h["shuffleReactors"] = []any{change.ShuffleReactors, shuffler.ShuffleReactorRange}
		}
	}
	if ship, ok := where.(EventShip); ok {
		h["setDocked"] = []any{ship.SetDocked}
	}
	if change, ok := where.(MapChanger); ok {
		h["resetFully"] = []any{func() { change.Reset(1, false) }}
		h["clearMapObjects"] = []any{func() {
			change.ClearDrops()
			change.KillAllMonsters()
			change.ResetReactors()
		}}
	}
	return h
}

// eventLiveMethods are the methods of EventInstanceManager.java that the server calls for
// its players and monsters, which scripts may call too.
func (m *Manager) eventLiveMethods(in *EventInstance) methods {
	maps := []any{func() methods {
		return methods{"getMap": {func(id int32) handle { return m.mapHandle(in.Map(id)) }}}
	}}
	return methods{
		"setPartyQuest": {in.SetPartyQuest},
		"getMapFactory": maps,
		// Port of spawnNpc.
		"spawnNpc": {func(id int32, at pointRef, where mapRef) {
			spawner, ok := where.Map.(NPCSpawner)
			if !ok {
				panic("there is no such map")
			}
			spawner.SpawnNPC(id, at.Point)
		}},
		"registerMonster": {
			// A monster that is on no map yet stays on the list whatever happens to it, as it
			// is another one that the map adds and takes off. Java's lists it twice.
			func(mob mobRef) { in.RegisterMonster(mob) },
			func(mob liveMobRef) { in.RegisterMonster(mob.Key) },
		},
		"monsterKilled": {
			func(mob liveMobRef, hasKiller bool) { m.MonsterKilled(in, mob.EventMob, hasKiller) },
			func(c charRef, mob liveMobRef) { m.KilledBy(in, c.Client, mob.ID) },
		},
		"friendlyKilled": {func(mob liveMobRef, hasKiller bool) {
			m.FriendlyKilled(in, mob.EventMob, hasKiller)
		}},
		"friendlyDamaged":  {func(mob liveMobRef) { m.FriendlyDamaged(in, mob.EventMob) }},
		"friendlyItemDrop": {func(mob liveMobRef) { m.FriendlyItemDrop(in, mob.EventMob) }},
		"reviveMonster":    {func(mob liveMobRef) { m.ReviveMonster(in, mob.EventMob) }},
		"revivePlayer":     {func(c charRef) bool { return in.RevivePlayer(c.Client) }},
		"playerDisconnected": {func(c charRef) {
			in.PlayerDisconnected(c.Client)
		}},
		"changedLeader": {func(leader memberRef) { m.ChangedLeader(in, leader.PartyMember) }},
		"registerExpedition": {func(e expeditionRef) {
			if e.Expedition == nil || in.em.script == nil {
				panic("there is no expedition")
			}
			in.em.script.ev.registerExpedition(in, e.Expedition)
		}},
	}
}

// scriptedEventMethods are the methods of EventManager.java of an event that has a script.
func (m *Manager) scriptedEventMethods(es *eventScript) methods {
	world := es.ev.world
	playerNamed := func(name string) handle { return m.character(world.PlayerByName(name)) }
	channelMap := []any{func(id int32) handle { return m.mapHandle(world.ChannelMap(id)) }}
	channel := methods{
		"getId":         {world.Channel},
		"getMapFactory": {func() methods { return methods{"getMap": channelMap} }},
		"getPlayerStorage": {func() methods {
			return methods{
				"getCharacterByName": {playerNamed},
				"getCharacterById":   {func(id int32) handle { return m.character(world.PlayerByID(id)) }},
			}
		}},
	}
	if closer, ok := world.(WeddingCloser); ok {
		channel["closeOngoingWedding"] = []any{closer.CloseOngoingWedding}
	}
	if numbered, ok := world.(WorldNumbered); ok {
		channel["getWorld"] = []any{numbered.WorldID}
	}
	after := func(function string, in *EventInstance, milliseconds int64) handle {
		return es.schedule(function, in, time.Duration(milliseconds)*time.Millisecond)
	}
	h := methods{
		"newInstance":      {func(name string) handle { return m.eventHandle(es.newInstance(name)) }},
		"getChannelServer": {func() methods { return channel }},
		"getMonster":       {monsterHandle},
		"schedule": {
			func(function string, milliseconds int64) handle { return after(function, nil, milliseconds) },
			func(function string, in eventRef, milliseconds int64) handle {
				return after(function, in.EventInstance, milliseconds)
			},
		},
		// Port of completeQuest and startQuest.
		"completeQuest": {func(c charRef, quest, npc int32) { c.Player.ForceCompleteQuest(quest, npc) }},
		"startQuest":    {func(c charRef, quest, npc int32) { c.Player.ForceStartQuest(quest, npc) }},
	}
	h["newMarriage"] = []any{func(name string) handle {
		in := es.newInstance(name)
		in.marriage = true
		return m.eventHandle(in)
	}}
	return h.extend(es.queueMethods())
}

// leaderNamed is the player of that name on the event's channel, or nil.
func (m *Manager) leaderNamed(em *EventManager, name string) *Client {
	if em.script == nil {
		return nil
	}
	return em.script.ev.world.PlayerByName(name)
}
