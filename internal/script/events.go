package script

// The event runtime: the port of scripting/event/EventScriptManager.java and of the parts of
// EventManager.java that run an event's own script. The server it runs on is an EventWorld.

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dop251/goja"
)

// The values of scripting/event/EventManager.java and config.yaml.
const (
	maxLobbies    = 8
	lobbyDelay    = 10 * time.Second // EVENT_LOBBY_DELAY
	fallbackEvent = "0_EXAMPLE"
)

// EventWorld is what the event scripts of one channel need of the server.
//
// Event scripts run on whichever goroutine has something to tell them, one at a time: the
// lock is taken around every one of them, and may be taken again by a goroutine that holds
// it, as a script's call can lead back into a script.
type EventWorld interface {
	Lock() (unlock func())
	// Channel is the number of the channel.
	Channel() int32
	// ChannelMap is Channel.getMapFactory().getMap, or nil.
	ChannelMap(mapID int32) Map
	// InstanceMap is the event's own copy of a map, or nil.
	// EventInstanceManager.java getMapInstance never shuffles its reactors, whatever the
	// event's shuffleReactors property says: it asks isMapLoaded after it has loaded it.
	InstanceMap(in *EventInstance, mapID int32) Map
	// Disposed is told when an instance has ended.
	Disposed(in *EventInstance)
	// Adopt returns the player of c as a Client that any goroutine may use.
	Adopt(c *Client) *Client
	// PlayerByID and PlayerByName find a player on the channel, or return nil.
	PlayerByID(id int32) *Client
	PlayerByName(name string) *Client
	// TransportationTime is World.getTransportationTime.
	TransportationTime(travelTime int32) int32
}

// Events are the event scripts of a channel and what they have running.
// Port of scripting/event/EventScriptManager.java.
type Events struct {
	m        *Manager
	world    EventWorld
	scripts  map[string]*eventScript
	fallback *EventManager // of events that there are no scripts for: it starts nothing

	// What follows is guarded by the world's lock.
	eligible map[int32][]int32 // by party id: Party.setEligibleMembers
	closed   bool
}

// eventScript is one event: scripting/event/EventManager.java with its script.
type eventScript struct {
	ev   *Events
	name string
	rt   *Runtime
	em   *EventManager

	// What follows is guarded by the world's lock.
	lobbies []bool         // grows for an event that asks for a lobby beyond the first few
	locks   map[string]int // the lobby that an instance of that name holds
	timers  map[*time.Timer]bool

	// The guild quest's register: one guild plays (or is called in), the others wait.
	queue []queuedGuild
	turn  guildTurn
}

// EventNames lists the events that there are scripts for.
// Port of net/server/channel/Channel.java getEvents.
func (l Loader) EventNames() ([]string, error) {
	return l.names("event")
}

// Events loads every event script for a channel and runs its init. A script that does not
// load is left out, and what an init fails of is logged, as in Java.
// Port of the constructor and init of EventScriptManager.java.
func (m *Manager) Events(world EventWorld) (*Events, error) {
	names, err := m.loader.EventNames()
	if err != nil {
		return nil, err
	}
	ev := &Events{m: m, world: world, scripts: map[string]*eventScript{}, eligible: map[int32][]int32{}}
	ev.fallback = &EventManager{Name: fallbackEvent, Start: func(EventStart) bool { return false },
		Eligible: func([]PartyMember) []PartyMember { return nil }, Rater: world}
	unlock := world.Lock()
	defer unlock()
	for _, name := range names {
		rt := m.load("event/" + name + ".js")
		if rt == nil {
			continue
		}
		es := &eventScript{ev: ev, name: name, rt: rt, lobbies: make([]bool, maxLobbies), locks: map[string]int{},
			timers: map[*time.Timer]bool{}}
		es.em = &EventManager{Name: name, Rater: world, script: es}
		es.em.Start, es.em.Eligible = es.start, es.eligibleParty
		if err := rt.Set("em", m.managerHandle(es.em)); err != nil {
			return nil, err
		}
		ev.scripts[name] = es
	}
	var failed []string
	for _, name := range names {
		es := ev.scripts[name]
		if es == nil {
			failed = append(failed, name)
			continue
		}
		if _, err := es.call("init", nil); err != nil {
			m.log.Error("event init failed", "event", name, "err", err)
			failed = append(failed, name)
		}
	}
	delete(ev.scripts, fallbackEvent)
	if len(failed) > 0 {
		return ev, &EventInitError{Events: failed}
	}
	return ev, nil
}

// EventInitError names the events whose script did not load or whose init failed. The rest
// run.
type EventInitError struct{ Events []string }

func (e *EventInitError) Error() string {
	return "events that did not start: " + strings.Join(e.Events, ", ")
}

// Manager returns the event of that name, or one that starts nothing.
// Port of EventScriptManager.java getEventManager.
func (ev *Events) Manager(name string) *EventManager {
	if es := ev.scripts[name]; es != nil {
		return es.em
	}
	return ev.fallback
}

// Close cancels the events: their schedules and their instances.
// Port of EventScriptManager.java cancel and EventManager.java cancel.
func (ev *Events) Close() {
	unlock := ev.world.Lock()
	defer unlock()
	if ev.closed {
		return
	}
	names := make([]string, 0, len(ev.scripts))
	for name := range ev.scripts {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		es := ev.scripts[name]
		es.stopTimers()
		es.log("cancelSchedule", es.invoke("cancelSchedule", nil))
		for _, in := range es.em.Instances() {
			in.Dispose()
		}
		es.stopTimers()
	}
	ev.closed = true
}

func (es *eventScript) stopTimers() {
	for t := range es.timers {
		t.Stop()
	}
	clear(es.timers)
}

// call runs a function of the event's script. The world's lock must be held.
func (es *eventScript) call(function string, args ...any) (goja.Value, error) {
	return es.rt.call(function, args...)
}

// invoke is call for whoever has no use for the result.
func (es *eventScript) invoke(function string, args ...any) error {
	_, err := es.call(function, args...)
	return err
}

// log records that a function of the script failed. Java passes over the functions that a
// script does not have, for most of them without a word.
func (es *eventScript) log(function string, err error) {
	if err != nil && !errors.Is(err, ErrNoFunction) {
		es.ev.m.log.Error("event script failed", "event", es.name, "function", function, "err", err)
	}
}

// after runs do, with the world's lock, when the delay has passed, unless the events are
// closed by then or it was canceled. The lock must be held.
func (es *eventScript) after(delay time.Duration, do func()) (cancel func()) {
	if es.ev.closed {
		return func() {}
	}
	var t *time.Timer
	t = time.AfterFunc(max(delay, 0), func() {
		unlock := es.ev.world.Lock()
		defer unlock()
		if !es.timers[t] {
			return
		}
		delete(es.timers, t)
		do()
	})
	es.timers[t] = true
	return func() {
		unlock := es.ev.world.Lock()
		defer unlock()
		t.Stop()
		delete(es.timers, t)
	}
}

// schedule is EventManager.java schedule: a function of the script runs later, with the
// instance or null.
func (es *eventScript) schedule(function string, in *EventInstance, delay time.Duration) handle {
	unlock := es.ev.world.Lock()
	defer unlock()
	cancel := es.after(delay, func() {
		var arg any
		if in != nil {
			arg = es.ev.m.eventHandle(in)
		}
		es.log(function, es.invoke(function, arg))
	})
	// scripting/event/EventScheduledFuture.java
	return handle{futureRef{}, methods{"cancel": {func(bool) { cancel() }}}}
}

// futureRef is the host of a scheduled call.
type futureRef struct{}

// newInstance is EventManager.java newInstance. It fails if there is an instance of that
// name.
func (es *eventScript) newInstance(name string) *EventInstance {
	unlock := es.ev.world.Lock()
	defer unlock()
	if es.em.Instance(name) != nil {
		panic("EventInstanceInProgressException: " + es.name + " " + name)
	}
	var in *EventInstance
	in = es.em.NewInstance(name, EventHooks{
		Map: func(mapID int32) Map {
			return es.ev.world.InstanceMap(in, mapID)
		},
		Invoke: func(function string, in *EventInstance, player *Client, args ...any) {
			es.hook(function, in, player, args...)
		},
		Query: es.hook,
		Adopt: es.ev.world.Adopt,
		Disposed: func(in *EventInstance) {
			es.ev.world.Disposed(in)
			if !in.Cleared() {
				es.disposeInstance(in)
			}
		},
		Cleared: func(in *EventInstance) { es.disposeInstance(in) },
		Record:  es.ev.m.partyQuestRecord,
	})
	return in
}

// disposeInstance frees the instance's lobby and its name after a moment.
// Port of EventManager.java disposeInstance.
func (es *eventScript) disposeInstance(in *EventInstance) {
	unlock := es.ev.world.Lock()
	defer unlock()
	es.after(lobbyDelay, func() {
		es.freeLobby(in.name)
		es.em.drop(in)
	})
}

// hook calls a function of the script about an instance, and returns what it returns.
// Port of EventInstanceManager.java invokeScriptFunction.
func (es *eventScript) hook(function string, in *EventInstance, player *Client, args ...any) any {
	unlock := es.ev.world.Lock()
	defer unlock()
	// A disposed instance runs nothing but the dispose that is under way.
	if es.ev.closed && function != "dispose" || in.IsEventDisposed() && function != "dispose" {
		return nil
	}
	m := es.ev.m
	var values []any
	switch {
	case player != nil:
		values = append([]any{m.eventHandle(in), m.character(es.ev.world.Adopt(player))}, args...)
	case len(args) > 0:
		values = args
	default:
		values = []any{m.eventHandle(in)}
	}
	result, err := es.call(function, values...)
	es.log(function, err)
	if err != nil || result == nil {
		return nil
	}
	return result.Export()
}

// ---- lobbies and starting ----

func (es *eventScript) lockLobby(lobby int) bool {
	lobby = max(lobby, 0)
	for len(es.lobbies) <= lobby { // an event may have more lobbies than most
		es.lobbies = append(es.lobbies, false)
	}
	if es.lobbies[lobby] {
		return false
	}
	es.lobbies[lobby] = true
	return true
}

func (es *eventScript) freeLobby(name string) {
	if lobby, ok := es.locks[name]; ok {
		delete(es.locks, name)
		es.lobbies[lobby] = false
	}
}

// availableLobby takes the first free lobby of those that the script allows, or returns -1.
// Port of EventManager.java availableLobbyInstance.
func (es *eventScript) availableLobby() int {
	most := int64(maxLobbies)
	result, err := es.call("getMaxLobbies")
	if err == nil {
		most = result.ToInteger()
	} else {
		es.log("getMaxLobbies", err)
	}
	for i := range int(min(most, maxLobbies)) {
		if es.lockLobby(i) {
			return i
		}
	}
	return -1
}

// start is EventManager.java startInstance, all of its forms. It reports false if nothing
// was started.
func (es *eventScript) start(req EventStart) bool {
	unlock := es.ev.world.Lock()
	defer unlock()
	if es.ev.closed {
		return false
	}
	leader := es.leaderOf(req)
	if leader == nil || req.Instance == nil && req.LeaderName != "" {
		return false
	}
	lobby := int(req.Lobby)
	if lobby == -1 {
		if lobby = es.availableLobby(); lobby == -1 {
			return false
		}
	} else if !es.lockLobby(lobby) {
		return false
	}
	lobby = min(max(lobby, 0), maxLobbies-1)

	m := es.ev.m
	lobbyOr := func(id int32) int32 {
		if lobby > -1 {
			return int32(lobby)
		}
		return id
	}
	in := req.Instance
	switch {
	case in != nil: // setup(eim), for a wedding
		es.locks[in.name] = lobby
		in.SetLeader(leader.Player.ID())
		if err := es.invoke("setup", m.eventHandle(in)); err != nil {
			es.log("setup", err)
			return true
		}
		in.SetProperty("leader", req.LeaderName)
		in.StartEvent()
		return true
	default:
		var args []any
		switch {
		case req.Expedition != nil:
			args = []any{es.ev.world.Channel()}
		case req.Party != nil && !req.HasDifficulty:
			args = []any{nil}
		case req.Party != nil:
			args = []any{req.Difficulty, lobbyOr(req.Party.LeaderID)}
		default:
			args = []any{req.Difficulty, lobbyOr(leader.Player.ID())}
		}
		if in = es.setup(args); in == nil {
			es.lobbies[lobby] = false
			return false
		}
	}
	// A name that was used before gives up its old lobby.
	if old, ok := es.locks[in.name]; ok {
		es.lobbies[old] = false
		es.lobbies[lobby] = true
	}
	es.locks[in.name] = lobby
	in.SetLeader(leader.Player.ID())

	switch {
	case req.Expedition != nil:
		if req.Expedition.Start != nil {
			req.Expedition.Start()
		}
		es.ev.registerExpedition(in, req.Expedition)
	case req.Party != nil:
		es.ev.registerParty(in, req.Party, req.Map)
	default:
		in.Register(leader)
	}
	in.StartEvent()
	return true
}

func (es *eventScript) leaderOf(req EventStart) *Client {
	switch {
	case req.Player != nil:
		return es.ev.world.Adopt(req.Player)
	case req.Expedition != nil:
		return es.ev.world.Adopt(req.Expedition.Leader)
	case req.Party != nil:
		for _, member := range req.Party.Members {
			if member.ID == req.Party.LeaderID && member.Client != nil {
				return es.ev.world.Adopt(member.Client)
			}
		}
	}
	return nil
}

// setup runs the script's setup and returns the instance that it makes, or nil.
func (es *eventScript) setup(args []any) *EventInstance {
	before := es.em.Instances()
	result, err := es.call("setup", args...)
	if err == nil {
		if in := instanceOf(result); in != nil {
			return in
		}
		return nil
	}
	es.log("setup", err)
	// What it made before it failed has no players and never ends otherwise.
	for _, in := range es.em.Instances() {
		if !slices.Contains(before, in) {
			in.Dispose()
			es.em.drop(in)
		}
	}
	return nil
}

// instanceOf returns the event instance that a script value stands for, or nil.
func instanceOf(v goja.Value) *EventInstance {
	if ref, ok := hostOf(v).(eventRef); ok {
		return ref.EventInstance
	}
	return nil
}

// hostOf returns the host of an object made of a handle, or nil.
func hostOf(v goja.Value) any {
	object, ok := v.(*goja.Object)
	if !ok {
		return nil
	}
	hidden := object.GetSymbol(hostKey)
	if hidden == nil {
		return nil
	}
	return *hidden.Export().(*any)
}

// registerParty is EventInstanceManager.java registerParty(Party, MapleMap): the eligible
// members who are online on that map. Who is eligible is what getEligibleParty last said of
// the party.
func (ev *Events) registerParty(in *EventInstance, party *Party, where Map) {
	eligible := ev.eligible[party.ID]
	delete(ev.eligible, party.ID) // party.setEligibleMembers(null)
	if where == nil {
		return
	}
	for _, id := range eligible {
		for _, member := range party.Members {
			if member.ID == id && member.Online && member.Client != nil && member.Client.Player.MapID() == where.ID() {
				in.Register(member.Client)
			}
		}
	}
}

// registerExpedition is EventInstanceManager.java registerExpedition: those of its members
// who are where the leader is, which is where it recruited.
func (ev *Events) registerExpedition(in *EventInstance, exped *Expedition) {
	in.mu.Lock()
	in.expedition = exped
	in.mu.Unlock()
	recruit := exped.Leader.Player.MapID()
	var there []*Client
	for _, member := range exped.Members {
		if c := ev.world.PlayerByID(member.ID); c != nil && c.Player.MapID() == recruit {
			there = append(there, c)
		}
	}
	for _, c := range there {
		in.Register(c)
	}
}

// eligibleParty is EventManager.java getEligibleParty: what the script picks of the online
// members of a party, which the event then registers.
func (es *eventScript) eligibleParty(online []PartyMember) []PartyMember {
	unlock := es.ev.world.Lock()
	defer unlock()
	result, err := es.call("getEligibleParty", es.ev.m.members(online))
	if err != nil {
		es.log("getEligibleParty", err)
		return nil
	}
	array, ok := result.(*goja.Object)
	if !ok {
		return nil
	}
	var picked []PartyMember
	for i := range array.Get("length").ToInteger() {
		if ref, ok := hostOf(array.Get(strconv.FormatInt(i, 10))).(memberRef); ok {
			picked = append(picked, ref.PartyMember)
		}
	}
	return picked
}

// keepEligible is Party.setEligibleMembers.
func (es *eventScript) keepEligible(party int32, picked []PartyMember) {
	unlock := es.ev.world.Lock()
	defer unlock()
	ids := make([]int32, len(picked))
	for i, p := range picked {
		ids[i] = p.ID
	}
	es.ev.eligible[party] = ids
}
