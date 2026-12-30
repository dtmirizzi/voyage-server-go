package script

import (
	"time"
)

// ── EventInstance methods ─────────────────────────────────────────────────────

// AddEventTimer adds time to the event timer, or starts one if none is running. The
// players' clocks are not told of the time added.
// Port of EventInstanceManager.java addEventTimer.
func (in *EventInstance) AddEventTimer(milliseconds int64) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.disposed {
		return
	}
	if in.timer == nil {
		in.mu.Unlock()
		in.StartTimer(milliseconds)
		in.mu.Lock()
		return
	}
	if in.timer.Stop() { // else it is timing out just now
		in.ends = in.ends.Add(time.Duration(milliseconds) * time.Millisecond)
		in.timer = in.timeout(time.Until(in.ends))
	}
}

// AfterChangedMap notifies the event script that a player has finished changing maps.
// Port of EventInstanceManager.java afterChangedMap.
func (in *EventInstance) AfterChangedMap(c *Client, mapID int32) {
	in.hooks.Invoke("afterChangedMap", in, c, mapID)
}

// ChangedMap notifies the event script that a player changed maps.
// Port of EventInstanceManager.java changedMap.
func (in *EventInstance) ChangedMap(c *Client, mapID int32) {
	in.hooks.Invoke("changedMap", in, c, mapID)
}

// DisbandParty notifies the event script that the party disbanded.
// Port of EventInstanceManager.java disbandParty.
func (in *EventInstance) DisbandParty() {
	in.hooks.Invoke("disbandParty", in, nil)
}

// ExitPlayer unregisters a player and notifies the event script.
// Port of EventInstanceManager.java exitPlayer.
func (in *EventInstance) ExitPlayer(c *Client) {
	if c == nil {
		return
	}
	in.Unregister(c)
	in.hooks.Invoke("playerExit", in, c)
}

// GetClearStageExp returns the EXP reward for the given stage (counts from 1).
// Port of EventInstanceManager.java getClearStageExp.
func (in *EventInstance) GetClearStageExp(stage int32) int32 {
	in.mu.Lock()
	defer in.mu.Unlock()
	if stage < 1 || int(stage) > len(in.stageExp) {
		return 0
	}
	return in.stageExp[stage-1]
}

// GetClearStageMeso returns the meso reward for the given stage (counts from 1).
// Port of EventInstanceManager.java getClearStageMeso.
func (in *EventInstance) GetClearStageMeso(stage int32) int32 {
	in.mu.Lock()
	defer in.mu.Unlock()
	if stage < 1 || int(stage) > len(in.stageMeso) {
		return 0
	}
	return in.stageMeso[stage-1]
}

// GetKillCount returns the kill count for a player.
// Port of EventInstanceManager.java getKillCount.
func (in *EventInstance) GetKillCount(c *Client) int32 {
	if c == nil {
		return 0
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	kc, ok := in.killCount[c.Player.ID()]
	if !ok {
		return 0
	}
	return kc
}

// IsEventDisposed returns whether the event instance has been disposed.
// Port of EventInstanceManager.java isEventDisposed.
func (in *EventInstance) IsEventDisposed() bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.disposed
}

// LeftParty notifies the event script that a player left the party.
// Port of EventInstanceManager.java leftParty.
func (in *EventInstance) LeftParty(c *Client) {
	in.hooks.Invoke("leftParty", in, c)
}

// MovePlayer notifies the event script that a player moved to another map.
// Port of EventInstanceManager.java movePlayer.
func (in *EventInstance) MovePlayer(c *Client) {
	in.hooks.Invoke("moveMap", in, c)
}

// PlayerKilled notifies the event script that a player died.
// Port of EventInstanceManager.java playerKilled.
func (in *EventInstance) PlayerKilled(c *Client) {
	// Java does this in a new task (ThreadManager.getInstance().newTask)
	go in.hooks.Invoke("playerDead", in, c)
}

// RecoverOpenedGate sends the gate state to a player who arrives late.
// Port of EventInstanceManager.java recoverOpenedGate.
func (in *EventInstance) RecoverOpenedGate(c *Client, mapID int32) {
	if c == nil {
		return
	}
	in.mu.Lock()
	gate, ok := in.gates[mapID]
	in.mu.Unlock()
	if ok {
		c.send(environmentChange(gate.object, gate.state))
	}
}

// RegisterParty registers the party leader's party into the event.
// Port of EventInstanceManager.java registerParty.
func (in *EventInstance) RegisterParty(c *Client) {
	if c == nil || !c.Player.IsPartyLeader() {
		return
	}
	host, ok := c.Player.(PartyHost)
	if !ok {
		return
	}
	p := host.Party()
	if p == nil {
		return
	}
	leaderMapID := c.Player.MapID()
	for _, m := range p.Members {
		if m.Online && m.Client != nil && m.Client.Player.MapID() == leaderMapID {
			in.Register(m.Client)
		}
	}
}

// SetName sets the name of the event instance.
// Port of EventInstanceManager.java setName.
func (in *EventInstance) SetName(name string) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.name = name
}

// StartEvent marks the event as started and invokes the "afterSetup" hook.
// Port of EventInstanceManager.java startEvent.
func (in *EventInstance) StartEvent() {
	in.mu.Lock()
	in.eventStarted = true
	in.mu.Unlock()
	in.hooks.Invoke("afterSetup", in, nil)
}

// ActivatedAllReactorsOnMap checks whether all reactors in the given ID range
// on the given map have been activated (reactor type == -1).
// Port of EventInstanceManager.java activatedAllReactorsOnMap.
func (in *EventInstance) ActivatedAllReactorsOnMap(mapID int32, minReactorID, maxReactorID int32) bool {
	where := in.Map(mapID)
	if where == nil {
		return true // Java returns true for a null map
	}
	change, ok := where.(MapChanger)
	if !ok {
		return false
	}
	reactors := change.GetReactorsByIDRange(minReactorID, maxReactorID)
	for _, r := range reactors {
		// In Java, Reactor.getReactorType() returns -1 after activation.
		// State == -1 means the reactor has been fully activated.
		if r.State != -1 {
			return false
		}
	}
	return true
}

// ── EventManager methods ──────────────────────────────────────────────────────

// Cancel stops the event manager: cancels schedules, disposes all instances.
// Port of EventManager.java cancel.
func (em *EventManager) Cancel() {
	em.mu.Lock()
	instances := make([]*EventInstance, 0, len(em.instances))
	for _, in := range em.instances {
		instances = append(instances, in)
	}
	clear(em.instances)
	em.mu.Unlock()

	for _, in := range instances {
		in.Dispose()
	}
}

// DisposeInstance schedules the removal of an event instance after the lobby delay.
// Port of EventManager.java disposeInstance.
func (em *EventManager) DisposeInstance(name string) {
	delay := em.GetLobbyDelay()
	time.AfterFunc(time.Duration(delay)*time.Millisecond, func() {
		em.mu.Lock()
		delete(em.instances, name)
		em.mu.Unlock()
	})
}
