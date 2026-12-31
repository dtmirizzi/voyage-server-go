package script

// What an event instance hears of its monsters and players, and tells its script.
// Port of those methods of scripting/event/EventInstanceManager.java.

import "slices"

// EventMob is a monster as it is when an event hears of it.
type EventMob struct {
	// Key is what the server knows the monster as, the one it gave RegisterMonster.
	Key            any
	OID, ID, Level int32
	Position       Point
	Map            Map
	Revives        []int32 // what comes in its place
}

// RegisterMonster counts a monster of the event, which must die before allMonstersDead.
// The server does not give it friendly ones. Port of registerMonster.
func (in *EventInstance) RegisterMonster(key any) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if !in.disposed {
		in.mobs = append(in.mobs, key)
	}
}

func (in *EventInstance) query(function string, c *Client, args ...any) any {
	if in.hooks.Query == nil {
		return nil
	}
	return in.hooks.Query(function, in, c, args...)
}

// MonsterKilled is told that a monster of the event is gone, and calls monsterKilled and
// then, when it was the last, allMonstersDead. Port of monsterKilled(Monster, boolean).
func (m *Manager) MonsterKilled(in *EventInstance, mob EventMob, hasKiller bool) {
	in.mu.Lock()
	if i := slices.Index(in.mobs, mob.Key); i >= 0 {
		in.mobs = slices.Delete(in.mobs, i, i+1)
	}
	started, last := in.eventStarted, len(in.mobs) == 0
	in.mu.Unlock()
	if !started {
		return
	}
	in.hooks.Invoke("monsterKilled", in, nil, m.eventMobHandle(mob), m.eventHandle(in), hasKiller)
	if last {
		in.hooks.Invoke("allMonstersDead", in, nil, m.eventHandle(in), hasKiller)
	}
}

// FriendlyKilled is friendlyKilled.
func (m *Manager) FriendlyKilled(in *EventInstance, mob EventMob, hasKiller bool) {
	in.hooks.Invoke("friendlyKilled", in, nil, m.eventMobHandle(mob), m.eventHandle(in), hasKiller)
}

// FriendlyDamaged is friendlyDamaged.
func (m *Manager) FriendlyDamaged(in *EventInstance, mob EventMob) {
	in.hooks.Invoke("friendlyDamaged", in, nil, m.eventHandle(in), m.eventMobHandle(mob))
}

// FriendlyItemDrop is friendlyItemDrop.
func (m *Manager) FriendlyItemDrop(in *EventInstance, mob EventMob) {
	in.hooks.Invoke("friendlyItemDrop", in, nil, m.eventHandle(in), m.eventMobHandle(mob))
}

// ReviveMonster is reviveMonster: a monster has come in place of a dead one.
func (m *Manager) ReviveMonster(in *EventInstance, mob EventMob) {
	in.hooks.Invoke("monsterRevive", in, nil, m.eventHandle(in), m.eventMobHandle(mob))
}

// KilledBy counts a monster for the player who killed it, as much as the script's
// monsterValue says, and the event's expedition notes it. Port of
// monsterKilled(Character, Monster).
func (m *Manager) KilledBy(in *EventInstance, c *Client, mobID int32) {
	var n int32
	switch v := in.query("monsterValue", nil, m.eventHandle(in), mobID).(type) {
	case int64:
		n = int32(v)
	case float64:
		n = int32(v)
	}
	if n == 0 || c == nil {
		return
	}
	in.mu.Lock()
	if !in.disposed {
		in.killCount[c.Player.ID()] += n
	}
	expedition := in.expedition
	in.mu.Unlock()
	if expedition != nil && expedition.BossKilled != nil {
		expedition.BossKilled(mobID)
	}
}

// RevivePlayer is told that a dead player wants to go on, and reports whether the player
// goes to town as usual, which the script's playerRevive may take over. Port of
// revivePlayer.
func (in *EventInstance) RevivePlayer(c *Client) bool {
	standard, ok := in.query("playerRevive", c).(bool)
	return !ok || standard
}

// PlayerDisconnected is playerDisconnected, without EventRecallCoordinator.java: it is off
// in config.yaml (USE_ENABLE_RECALL_EVENT).
func (in *EventInstance) PlayerDisconnected(c *Client) {
	in.hooks.Invoke("playerDisconnected", in, c)
}

// ChangedLeader is changedLeader: the party's leader is now another.
func (m *Manager) ChangedLeader(in *EventInstance, leader PartyMember) {
	in.hooks.Invoke("changedLeader", in, nil, m.eventHandle(in), m.member(leader))
	in.SetLeader(leader.ID)
}

// liveMobRef is the parameter of methods that take a Monster on a map.
type liveMobRef struct{ *mobPointer }

// mobPointer holds an EventMob, to keep the reference comparable.
type mobPointer struct{ EventMob }

func (m *Manager) eventMobHandle(mob EventMob) handle {
	return handle{liveMobRef{&mobPointer{mob}}, methods{
		"getId":       {func() int32 { return mob.ID }},
		"getObjectId": {func() int32 { return mob.OID }},
		"getLevel":    {func() int32 { return mob.Level }},
		"getPosition": {func() handle { return pointHandle(mob.Position) }},
		"getMap":      {func() handle { return m.mapHandle(mob.Map) }},
		"getStats": {func() methods {
			return methods{"getRevives": {func() list { return int32s(mob.Revives) }}}
		}},
	}}
}
