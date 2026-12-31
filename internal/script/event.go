package script

import (
	"cmp"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// EventHost is a Player that can take part in events. Without it getEventInstance and
// getEventManager are not ported.
//
// An event changes all of its players, from whichever goroutine a script of one of them
// runs in. So the Player of every Client in an event must be safe to use from there.
type EventHost interface {
	// EventInstance is the event the player is in, or nil.
	EventInstance() *EventInstance
	SetEventInstance(*EventInstance)
	// EventManager is client/Client.java getEventManager. An event that does not exist has
	// a manager that starts nothing, as in Java, and not nil.
	EventManager(name string) *EventManager
	ExpRate() int32
	MesoRate() int32
	// HasEmptySlot is client/Character.java hasEmptySlot.
	HasEmptySlot(t character.InventoryType) bool
}

// EventStart is a request to start an instance of an event: the startInstance overloads
// of scripting/event/EventManager.java. Either Player or Party is set.
type EventStart struct {
	Lobby      int32 // -1 for any
	Player     *Client
	Party      *Party
	Map        Map
	Difficulty int32
	// HasDifficulty tells a party's start with a difficulty from one without.
	HasDifficulty bool
	Expedition    *Expedition
	// Instance and LeaderName are for an instance that exists already, as of a wedding.
	Instance   *EventInstance
	LeaderName string
}

// EventManager is an event that instances can be started of. It is the part of
// scripting/event/EventManager.java that other scripts use; running the event's own script
// is up to the hooks.
type EventManager struct {
	Name string
	// Start is startInstance: whether an instance was started. Without it startInstance
	// is not ported.
	Start func(EventStart) bool
	// Eligible calls the event's getEligibleParty with the party's online members. Without
	// it getEligibleParty is not ported.
	Eligible func(online []PartyMember) []PartyMember
	// Rater provides world-level rates.
	Rater WorldRater
	// GuildTurn answers canEnterGuildQuest for a manager without an event runtime.
	GuildTurn func(c *Client) int32

	mu        sync.Mutex
	props     map[string]string
	instances map[string]*EventInstance
	// Now is used by scheduleAtTimestamp.
	Now func() time.Time

	script *eventScript // nil without an event runtime
}

// Property returns a property of the event, or nil if it is not set.
func (em *EventManager) Property(key string) *string {
	em.mu.Lock()
	defer em.mu.Unlock()
	return lookUp(em.props, key)
}

// SetProperty sets a property of the event.
func (em *EventManager) SetProperty(key, value string) {
	em.mu.Lock()
	defer em.mu.Unlock()
	if em.props == nil {
		em.props = map[string]string{}
	}
	em.props[key] = value
}

// hitReactorLater forces a reactor of one of the event's maps into a state after a while.
// Port of EventInstanceManager.java hitReactorLater.
func (in *EventInstance) hitReactorLater(mapID int32, name string, state int8, milliseconds int64) {
	time.AfterFunc(time.Duration(milliseconds)*time.Millisecond, func() {
		if in.IsEventDisposed() {
			return // the instance's maps are gone with it
		}
		where := in.Map(mapID)
		change, ok := where.(MapChanger)
		if !ok {
			return
		}
		for _, o := range where.Objects(Reactors) {
			if o.Name == name {
				change.ForceReactor(o.OID, state)
				return
			}
		}
	})
}

// ScheduleAtTimestamp schedules a script function to run at a specific timestamp
// (milliseconds since epoch). Port of EventManager.java scheduleAtTimestamp.
func (em *EventManager) ScheduleAtTimestamp(methodName string, timestamp int64) (scheduled handle) {
	now := em.Now
	if now == nil {
		now = time.Now
	}
	delay := timestamp - now().UnixMilli()
	if delay < 0 {
		delay = 0
	}
	if em.script != nil {
		return em.script.schedule(methodName, nil, time.Duration(delay)*time.Millisecond)
	}
	// Schedule on the event manager's own timer - stored as a goroutine
	em.mu.Lock()
	if em.instances == nil {
		em.instances = map[string]*EventInstance{}
	}
	em.mu.Unlock()
	time.AfterFunc(time.Duration(delay)*time.Millisecond, func() {
		// Invoke the method on all instances (the script has the method)
		for _, in := range em.Instances() {
			in.hooks.Invoke(methodName, in, nil)
		}
	})
	return handle{}
}

// GetLobbyDelay returns the lobby delay in seconds: scripts multiply it themselves.
// Port of EventManager.java getLobbyDelay; config.yaml has EVENT_LOBBY_DELAY 10.
func (em *EventManager) GetLobbyDelay() int64 { return 10 }

// Instance returns the running instance of that name, or nil.
func (em *EventManager) Instance(name string) *EventInstance {
	em.mu.Lock()
	defer em.mu.Unlock()
	return em.instances[name]
}

// Instances returns the running instances, by name.
func (em *EventManager) Instances() []*EventInstance {
	em.mu.Lock()
	defer em.mu.Unlock()
	all := make([]*EventInstance, 0, len(em.instances))
	for _, in := range em.instances {
		all = append(all, in)
	}
	slices.SortFunc(all, func(a, b *EventInstance) int { return cmp.Compare(a.name, b.name) })
	return all
}

// lookUp is Properties.getProperty.
func lookUp(props map[string]string, key string) *string {
	if value, ok := props[key]; ok {
		return &value
	}
	return nil
}

// EventHooks is what an EventInstance needs of the server.
type EventHooks struct {
	// Map is the event's own copy of a map.
	Map func(mapID int32) Map
	// Invoke calls a function of the event's script with the instance, and with the player
	// if there is one, as in "playerEntry". It does nothing if there is no such function.
	// args follow the player. Without a player, args from invokeScriptFunction are the
	// function's whole argument list, as in Java, and the instance is not added.
	// It is never called with a lock held, but may be called while a script runs.
	Invoke func(function string, in *EventInstance, player *Client, args ...any)

	// The rest may be nil.

	// Query is Invoke for a function whose result counts.
	Query func(function string, in *EventInstance, player *Client, args ...any) any
	// Adopt returns the player of a Client as one that the event may keep and use from
	// any goroutine.
	Adopt func(*Client) *Client
	// Disposed is told that the instance has ended, and Cleared that it is won. With
	// them the server takes the instance's name away when it sees fit; without, at once.
	Disposed, Cleared func(*EventInstance)
	// Record keeps the player's record of a party quest: it was tried, or cleared that
	// long after it started. It reports whether the player had cleared it before.
	Record func(c *Client, quest int32, cleared bool, took time.Duration) bool
}

// openedGate is an object of a map and the state it was put in.
type openedGate struct {
	object string
	state  int32
}

// EventInstance is a running event: its players, maps, timer and state. It is the part of
// scripting/event/EventInstanceManager.java that NPCs, portals and quests use, and is safe
// for use by several goroutines.
type EventInstance struct {
	em    *EventManager
	name  string
	hooks EventHooks

	mu       sync.Mutex
	players  map[int32]*Client
	leader   int32 // -1 for none
	props    map[string]string
	grid     map[int32]int32
	gates    map[int32]openedGate // by map, for whoever comes later
	cleared  bool
	disposed bool

	stageExp, stageMeso []int32
	rewards             map[int32]eventReward // by level, from 1

	// objectProps stores arbitrary objects, port of EventInstanceManager.java objectProps.
	objectProps map[string]any
	// exclusiveItems are item IDs that are removed when a player leaves.
	exclusiveItems map[int32]bool
	// repeatExpShare is the fraction of EXP given to repeat players.
	repeatExpShare float64
	// clearedBefore tracks which players have cleared the party quest before.
	clearedBefore map[int32]bool
	// partyQuest is the party quest record (1200-1206) kept for players.
	partyQuest      int32
	partyQuestStart int64

	ends    time.Time
	timer   *time.Timer
	pending []*time.Timer // of Schedule

	// killCount tracks monster kills per player, port of EventInstanceManager.java killCount.
	killCount map[int32]int32
	// eventStarted marks whether the event has been started.
	eventStarted bool
	// expedition is the one registered, until the event is over.
	expedition *Expedition
	// marriage is that of a server/Marriage.java, which newMarriage makes.
	marriage bool
	// mobs are the monsters of the event that live, by whatever the server knows them as:
	// EventInstanceManager.java mobs.
	mobs []any
}

// ClearRewarded is a Player that the server rewards for an event that is won.
type ClearRewarded interface{ EventCleared() }

type eventReward struct {
	items []ItemStack
	exp   int32
}

// NewInstance adds an instance to the event. Port of EventManager.java newInstance.
func (em *EventManager) NewInstance(name string, hooks EventHooks) *EventInstance {
	in := &EventInstance{
		em: em, name: name, hooks: hooks, leader: -1,
		players: map[int32]*Client{}, props: map[string]string{}, grid: map[int32]int32{},
		gates: map[int32]openedGate{}, rewards: map[int32]eventReward{},
		objectProps: map[string]any{}, exclusiveItems: map[int32]bool{},
		clearedBefore: map[int32]bool{}, killCount: map[int32]int32{},
	}
	em.mu.Lock()
	defer em.mu.Unlock()
	if em.instances == nil {
		em.instances = map[string]*EventInstance{}
	}
	em.instances[name] = in
	return in
}

// Name returns the name of the instance.
func (in *EventInstance) Name() string { return in.name }

// Map returns the event's own copy of a map.
func (in *EventInstance) Map(mapID int32) Map { return in.hooks.Map(mapID) }

// Players returns the players in the event, by id.
func (in *EventInstance) Players() []*Client {
	in.mu.Lock()
	defer in.mu.Unlock()
	all := make([]*Client, 0, len(in.players))
	for _, c := range in.players {
		all = append(all, c)
	}
	slices.SortFunc(all, func(a, b *Client) int { return cmp.Compare(a.Player.ID(), b.Player.ID()) })
	return all
}

func (in *EventInstance) playerByID(id int32) *Client {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.players[id]
}

// Leader returns the id of the leader, or -1.
func (in *EventInstance) Leader() int32 {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.leader
}

// SetLeader makes a player the leader.
func (in *EventInstance) SetLeader(id int32) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.leader = id
}

// adopt returns c as the instance keeps it.
func (in *EventInstance) adopt(c *Client) *Client {
	if c == nil || in.hooks.Adopt == nil {
		return c
	}
	return in.hooks.Adopt(c)
}

// Register adds a player, unless they are in it already.
// Port of EventInstanceManager.java registerPlayer.
func (in *EventInstance) Register(c *Client) { in.register(c, true) }

// Rejoin is registerPlayer without the entry script, for one who is taken to the very place
// that another player of the event is at.
func (in *EventInstance) Rejoin(c *Client) { in.register(c, false) }

func (in *EventInstance) register(c *Client, entry bool) {
	if c == nil {
		return
	}
	c = in.adopt(c)
	id := c.Player.ID()
	in.mu.Lock()
	if in.disposed || in.players[id] != nil {
		in.mu.Unlock()
		return
	}
	in.players[id] = c
	in.mu.Unlock()
	setEvent(c, in)
	if entry {
		in.hooks.Invoke("playerEntry", in, c)
	}

	in.mu.Lock()
	quest := in.partyQuest
	in.mu.Unlock()
	if quest > 0 && in.hooks.Record != nil && in.hooks.Record(c, quest, false, 0) {
		in.mu.Lock()
		in.clearedBefore[id] = true
		in.mu.Unlock()
	}
}

func setEvent(c *Client, in *EventInstance) {
	if host, ok := c.Player.(EventHost); ok {
		host.SetEventInstance(in)
	}
}

// Unregister takes a player out, which the event's script asks for when they leave.
// Port of EventInstanceManager.java unregisterPlayer, without the event's exclusive items.
func (in *EventInstance) Unregister(c *Client) {
	if c == nil {
		return
	}
	c = in.adopt(c)
	in.hooks.Invoke("playerUnregistered", in, c)
	in.mu.Lock()
	id := c.Player.ID()
	delete(in.players, id)
	delete(in.grid, id)
	in.mu.Unlock()
	setEvent(c, nil)
	in.dropExclusiveItems(c)
}

// Property returns a property, or nil if it is not set.
func (in *EventInstance) Property(key string) *string {
	in.mu.Lock()
	defer in.mu.Unlock()
	return lookUp(in.props, key)
}

// IntProperty returns a property as a number. It panics if there is none, as in Java, where
// it throws a NumberFormatException.
func (in *EventInstance) IntProperty(key string) int32 {
	value := in.Property(key)
	if value == nil {
		panic("NumberFormatException: the event has no property " + key)
	}
	n, err := strconv.ParseInt(*value, 10, 32)
	if err != nil {
		panic("NumberFormatException: " + key + " is " + strconv.Quote(*value))
	}
	return int32(n)
}

// SetProperty sets a property.
func (in *EventInstance) SetProperty(key, value string) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.props[key] = value
}

// SetCleared marks the event as won. The event then has no instance of this name any more,
// though its players are still in it. Port of setEventCleared.
func (in *EventInstance) SetCleared() {
	in.mu.Lock()
	quest, took := in.partyQuest, time.Now().UnixMilli()-in.partyQuestStart
	first := !in.cleared
	in.mu.Unlock()
	// The players keep their record of the clear before it counts as cleared.
	if quest > 0 && first && in.hooks.Record != nil {
		for _, c := range in.Players() {
			in.hooks.Record(c, quest, true, time.Duration(took)*time.Millisecond)
		}
	}
	in.mu.Lock()
	in.cleared = true
	in.mu.Unlock()
	for _, c := range in.Players() {
		if rewarded, ok := c.Player.(ClearRewarded); ok {
			rewarded.EventCleared() // QUEST_POINT_PER_EVENT_CLEAR
		}
	}
	in.disposeExpedition()
	if in.hooks.Cleared != nil {
		in.hooks.Cleared(in)
		return
	}
	in.em.drop(in)
}

func (em *EventManager) drop(in *EventInstance) {
	em.mu.Lock()
	defer em.mu.Unlock()
	if em.instances[in.name] == in {
		delete(em.instances, in.name)
	}
}

// Cleared tells whether the event is won.
func (in *EventInstance) Cleared() bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.cleared
}

// disposeExpedition is EventInstanceManager.java disposeExpedition.
func (in *EventInstance) disposeExpedition() {
	in.mu.Lock()
	expedition, cleared := in.expedition, in.cleared
	in.expedition = nil
	in.mu.Unlock()
	if expedition != nil && expedition.Dispose != nil {
		expedition.Dispose(cleared)
	}
}

// Dispose ends the event. Port of EventInstanceManager.java dispose.
func (in *EventInstance) Dispose() {
	in.mu.Lock()
	if in.disposed {
		in.mu.Unlock()
		return
	}
	in.disposed = true // and not only after the call, which could end up here again
	in.mu.Unlock()
	in.hooks.Invoke("dispose", in, nil)
	in.disposeExpedition()

	for _, c := range in.Players() {
		setEvent(c, nil)
	}
	in.mu.Lock()
	clear(in.players)
	clear(in.props)
	if in.timer != nil {
		in.timer.Stop()
		in.timer = nil
	}
	for _, t := range in.pending {
		t.Stop()
	}
	in.pending = nil
	in.mobs = nil
	clear(in.killCount)
	in.mu.Unlock()
	if in.hooks.Disposed != nil {
		in.hooks.Disposed(in)
		return
	}
	in.em.drop(in)
}

// StartTimer gives the event that long, shows everyone a clock, and calls scheduledTimeout
// when it is over. Port of EventInstanceManager.java startEventTimer.
func (in *EventInstance) StartTimer(milliseconds int64) {
	length := time.Duration(milliseconds) * time.Millisecond
	for _, c := range in.Players() {
		c.send(clock(int32(milliseconds / 1000)))
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.disposed {
		return
	}
	in.ends = time.Now().Add(length)
	in.timer = in.timeout(length)
}

// timeout is the event timer, which ends after so long. in.mu must be held.
func (in *EventInstance) timeout(length time.Duration) *time.Timer {
	var timer *time.Timer
	timer = time.AfterFunc(length, func() {
		in.mu.Lock()
		current := in.timer == timer // or it was stopped just now
		in.mu.Unlock()
		if current {
			in.StopTimer()
			in.hooks.Invoke("scheduledTimeout", in, nil)
		}
	})
	return timer
}

// StopTimer stops the timer and takes the clock away.
// Port of EventInstanceManager.java stopEventTimer.
func (in *EventInstance) StopTimer() {
	in.mu.Lock()
	if in.timer != nil {
		in.timer.Stop()
		in.timer = nil
	}
	in.ends = time.Time{}
	in.mu.Unlock()
	for _, c := range in.Players() {
		w := packet.NewOpcodeWriter(opcodes.Send_STOP_CLOCK)
		w.WriteByteInt(0)
		c.send(w)
	}
}

// TimeLeft returns the milliseconds that the timer has left.
func (in *EventInstance) TimeLeft() int64 {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.ends.IsZero() {
		return -time.Now().UnixMilli() // 0 - (now - 0) in Java
	}
	return time.Until(in.ends).Milliseconds()
}

// Schedule calls a function of the event's script later.
func (in *EventInstance) Schedule(function string, milliseconds int64) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.disposed {
		return
	}
	in.pending = append(in.pending, time.AfterFunc(time.Duration(milliseconds)*time.Millisecond, func() {
		in.mu.Lock()
		over := in.disposed
		in.mu.Unlock()
		if !over {
			in.hooks.Invoke(function, in, nil)
		}
	}))
}

// SetStageRewards sets the experience and mesos for each stage: setEventClearStageExp and
// setEventClearStageMeso.
func (in *EventInstance) SetStageRewards(exp, meso []int32) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.stageExp, in.stageMeso = slices.Clone(exp), slices.Clone(meso)
}

// SetRewards sets the items of which a player gets one for clearing the event, and the
// experience that comes with it. Port of setEventRewards.
func (in *EventInstance) SetRewards(level int32, items []ItemStack, exp int32) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.rewards[level] = eventReward{slices.Clone(items), exp}
}

// SetExclusiveItems stores item IDs that are removed when a player leaves the event.
// Port of EventInstanceManager.java setExclusiveItems.
func (in *EventInstance) SetExclusiveItems(items []int32) {
	in.mu.Lock()
	defer in.mu.Unlock()
	for _, id := range items {
		in.exclusiveItems[id] = true
	}
}

// SetRepeatExpShare sets the fraction of stage EXP given to players who have cleared
// this party quest before. Port of EventInstanceManager.java setRepeatExpShare.
func (in *EventInstance) SetRepeatExpShare(share float64) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.repeatExpShare = share
}

// SetPartyQuest sets the party quest record kept for the players.
// Port of EventInstanceManager.java setPartyQuest.
func (in *EventInstance) SetPartyQuest(quest int32) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.partyQuest = quest
	in.partyQuestStart = time.Now().UnixMilli()
}

// SetObjectProperty stores an arbitrary object. Port of EventInstanceManager.java setObjectProperty.
func (in *EventInstance) SetObjectProperty(key string, obj any) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.objectProps[key] = obj
}

// GetObjectProperty returns a stored object, or nil.
// Port of EventInstanceManager.java getObjectProperty.
func (in *EventInstance) GetObjectProperty(key string) any {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.objectProps[key]
}

// IsTimerStarted tells whether the event timer has been started.
// Port of EventInstanceManager.java isTimerStarted.
func (in *EventInstance) IsTimerStarted() bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	return !in.ends.IsZero()
}

// GetEventPlayersJobs returns a bitmask of the job niches of all players.
// Port of EventInstanceManager.java getEventPlayersJobs.
func (in *EventInstance) GetEventPlayersJobs() int32 {
	mask := int32(0)
	for _, c := range in.Players() {
		niche := character.Job(c.Player.JobID()).Niche()
		mask |= 1 << niche
	}
	return mask
}

// GiveEventPlayersClearExp gives stage clear EXP to players, scaled by repeatExpShare
// for those who have cleared this party quest before.
// Port of EventInstanceManager.java giveEventPlayersClearExp.
func (in *EventInstance) GiveEventPlayersClearExp(gain int32) {
	if gain == 0 {
		return
	}
	for _, c := range in.Players() {
		exp := gain
		in.mu.Lock()
		if in.clearedBefore[c.Player.ID()] {
			exp = int32(float64(gain) * in.repeatExpShare)
		}
		in.mu.Unlock()
		if host, ok := c.Player.(EventHost); ok {
			c.Player.GainExp(exp * host.ExpRate())
		}
	}
}

// CheckEventTeamLacking checks whether the event team is lacking players.
// Port of EventInstanceManager.java checkEventTeamLacking.
func (in *EventInstance) CheckEventTeamLacking(leavingEventMap bool, minPlayers int32) bool {
	in.mu.Lock()
	cleared := in.cleared
	playerCount := int32(len(in.players))
	in.mu.Unlock()
	if cleared && playerCount > 1 {
		return false
	}
	if !cleared && leavingEventMap && !in.isEventTeamLeaderOn() {
		return true
	}
	return playerCount < minPlayers
}

func (in *EventInstance) isEventTeamLeaderOn() bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.players[in.leader] != nil
}

// IsEventTeamLackingNow checks whether the event team is lacking right now.
// Port of EventInstanceManager.java isEventTeamLackingNow.
func (in *EventInstance) IsEventTeamLackingNow(leavingEventMap bool, minPlayers int32, quitter charRef) bool {
	in.mu.Lock()
	cleared := in.cleared
	playerCount := int32(len(in.players))
	in.mu.Unlock()
	if cleared {
		return leavingEventMap && playerCount <= 1
	}
	if leavingEventMap && in.Leader() == quitter.Player.ID() {
		return true
	}
	return playerCount <= minPlayers
}

// IsExpeditionTeamLackingNow checks whether the expedition team is lacking right now.
// Port of EventInstanceManager.java isExpeditionTeamLackingNow.
func (in *EventInstance) IsExpeditionTeamLackingNow(leavingEventMap bool, minPlayers int32, quitter charRef) bool {
	in.mu.Lock()
	cleared := in.cleared
	playerCount := int32(len(in.players))
	in.mu.Unlock()
	if cleared {
		return leavingEventMap && playerCount <= 1
	}
	return playerCount <= 1
}

// DisposeIfPlayerBelow disposes the event if there are fewer than size players, warping
// remaining players to the given map.
// Port of EventInstanceManager.java disposeIfPlayerBelow.
func (in *EventInstance) DisposeIfPlayerBelow(size int8, towarp int32) bool {
	if in.disposed {
		return true
	}
	players := in.Players()
	if int32(len(players)) < int32(size) {
		for _, c := range players {
			in.Unregister(c)
			if towarp > 0 { // they are out of the event, so this is the channel's map
				c.Player.ChangeMapToPortal(towarp, 0)
			}
		}
		in.Dispose()
		return true
	}
	return false
}

// DispatchRaiseQuestMobCount dispatches a raise quest mob count to all event players
// on the given map.
// Port of EventInstanceManager.java dispatchRaiseQuestMobCount.
func (in *EventInstance) DispatchRaiseQuestMobCount(mobid, mapid int32) {
	where := in.Map(mapid)
	if where == nil {
		return
	}
	players := in.Players()
	for _, c := range players {
		for _, mc := range where.Players() {
			if mc.Player.ID() == c.Player.ID() {
				c.Player.RaiseQuestMobCount(mobid)
				break
			}
		}
	}
}

// ApplyEventPlayersItemBuff applies an item's effect to all event players.
// Port of EventInstanceManager.java applyEventPlayersItemBuff.
func (in *EventInstance) ApplyEventPlayersItemBuff(itemID int32) {
	for _, c := range in.Players() {
		if host, ok := c.Player.(ItemUser); ok {
			host.UseItem(itemID)
		}
	}
}

// dropExclusiveItems removes exclusive items from a player leaving the event.
func (in *EventInstance) dropExclusiveItems(c *Client) {
	in.mu.Lock()
	items := make([]int32, 0, len(in.exclusiveItems))
	for id := range in.exclusiveItems {
		items = append(items, id)
	}
	in.mu.Unlock()
	for _, id := range items {
		(&interaction{client: c}).removeAll(id)
	}
}

// SetGrid stores the number that the event keeps for a player: gridInsert.
func (in *EventInstance) SetGrid(id, status int32) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.grid[id] = status
}

// stageReward counts stages from 1, and is 0 past the last one.
func (in *EventInstance) stageReward(stage int32) (exp, meso int32) {
	in.mu.Lock()
	defer in.mu.Unlock()
	at := func(list []int32) int32 {
		if int(stage) > len(list) {
			return 0
		}
		if stage < 1 {
			panic("stages count from 1")
		}
		return list[stage-1]
	}
	return at(in.stageExp), at(in.stageMeso)
}

func (in *EventInstance) giveStageReward(stage int32) {
	exp, meso := in.stageReward(stage)
	in.GiveEventPlayersClearExp(exp)
	in.giveMeso(meso, -1)
}

// giveExp and giveMeso give everyone on a map, or everyone if it is -1, that much times
// their rate.
func (in *EventInstance) giveExp(gain, mapID int32) {
	in.give(gain, mapID, func(p Player, host EventHost) { p.GainExp(gain * host.ExpRate()) })
}

func (in *EventInstance) giveMeso(gain, mapID int32) {
	in.give(gain, mapID, func(p Player, host EventHost) { p.GainMeso(gain * host.MesoRate()) })
}

func (in *EventInstance) give(gain, mapID int32, to func(Player, EventHost)) {
	if gain == 0 {
		return
	}
	for _, c := range in.Players() {
		if host, ok := c.Player.(EventHost); ok && (mapID == -1 || c.Player.MapID() == mapID) {
			to(c.Player, host)
		}
	}
}

// giveReward returns false if the player has no room for some of the items.
// Port of EventInstanceManager.java giveEventReward.
// setEventRewards converts script lists to SetRewards format.
func setEventRewards(in *EventInstance, level int32, rwds, qtys []int32, exp int32) {
	if level <= 0 || len(rwds) != len(qtys) {
		return
	}
	items := make([]ItemStack, min(len(rwds), len(qtys)))
	for i := range items {
		items[i] = ItemStack{ID: rwds[i], Quantity: int16(qtys[i])}
	}
	in.SetRewards(level, items, exp)
}

func (in *EventInstance) giveReward(m *Manager, c *Client, level int32) bool {
	c = in.adopt(c)
	in.mu.Lock()
	reward, levels := in.rewards[level], len(in.rewards)
	in.mu.Unlock()
	if int(level) > levels {
		return true
	}
	if len(reward.items) > 0 {
		host, ok := c.Player.(EventHost)
		for _, item := range reward.items {
			if !ok || !host.HasEmptySlot(character.ItemInventoryType(item.ID)) {
				return false
			}
		}
		item := reward.items[rand.IntN(len(reward.items))]
		(&interaction{manager: m, client: c}).gainItem(item.ID, item.Quantity, false, true, -1)
	}
	if reward.exp > 0 {
		c.Player.GainExp(reward.exp)
	}
	return true
}

// showResult plays the effect and the sound of a stage that went well, or did not.
func (in *EventInstance) showResult(mapID int32, effect, sound string) Map {
	where := in.Map(mapID)
	if where == nil {
		panic("there is no such map")
	}
	where.Broadcast(environmentChange(effect, 3).Bytes())
	where.Broadcast(environmentChange(sound, 4).Bytes())
	return where
}

func (in *EventInstance) showClear(mapID int32, gate string, state int32) {
	where := in.showResult(mapID, "quest/party/clear", "Party1/Clear")
	if gate != "" {
		where.Broadcast(environmentChange(gate, state).Bytes())
		in.mu.Lock()
		in.gates[mapID] = openedGate{gate, state}
		in.mu.Unlock()
	}
}

// linkPortal lets the players on to the next stage: the portal runs that script now.
func (in *EventInstance) linkPortal(stage int32, portal, script string, mapID int32) {
	in.giveStageReward(stage)
	where := in.Map(mapID)
	if where == nil {
		panic("there is no such map")
	}
	if p := where.Portal(portal); p != nil {
		if p.SetScript == nil {
			panic("setScriptName is not ported yet")
		}
		p.SetScript(script)
	}
}

func (in *EventInstance) warp(from int32, move func(Player)) {
	for _, c := range in.Players() {
		if from == -1 || c.Player.MapID() == from {
			move(c.Player)
		}
	}
}

// eventRef is the parameter of methods that take an event instance.
type eventRef struct{ *EventInstance }

// eventHandle is an event instance as scripts see it.
func (m *Manager) eventHandle(in *EventInstance) handle {
	if in == nil {
		return handle{}
	}
	leaderMap := func() (int32, bool) {
		leader := in.playerByID(in.Leader())
		if leader == nil {
			return 0, false
		}
		return leader.Player.MapID(), true
	}
	gate := func(open bool) string {
		if open {
			return "gate"
		}
		return ""
	}
	wrong := func(mapID int32) { in.showResult(mapID, "quest/party/wrong_kor", "Party1/Failed") }
	setInt := func(key string, value int32) { in.SetProperty(key, strconv.Itoa(int(value))) }
	getMap := []any{func(id int32) handle { return m.mapHandle(in.Map(id)) }}
	base := notPorted(eventNotPorted).extend(m.eventLiveMethods(in))
	if in.marriage {
		base.extend(in.marriageMethods())
	}
	return handle{eventRef{in}, base.extend(methods{
		"getMonster": {func(id int32) handle {
			return handle{mobRef{id: id, options: &mobOptions{}}, methods{"getId": {func() int32 { return id }}}}
		}},
		"getName":        {in.Name},
		"getEm":          {func() handle { return m.managerHandle(in.em) }},
		"getProperty":    {in.Property},
		"getIntProperty": {in.IntProperty},
		"setProperty":    {setInt, in.SetProperty},
		"setIntProperty": {setInt},

		"getPlayers":       {func() list { return m.characters(in.Players()) }},
		"getPlayerCount":   {func() int32 { return int32(len(in.Players())) }},
		"getPlayerById":    {func(id int32) handle { return m.character(in.playerByID(id)) }},
		"getLeaderId":      {in.Leader},
		"getLeader":        {func() handle { return m.character(in.playerByID(in.Leader())) }},
		"isEventLeader":    {func(c charRef) bool { return c.Player.ID() == in.Leader() }},
		"isLeader":         {func(c charRef) bool { return c.Player.ID() == in.Leader() }},
		"setLeader":        {func(c charRef) { in.SetLeader(c.Player.ID()) }},
		"registerPlayer":   {func(c charRef) { in.Register(c.Client) }},
		"unregisterPlayer": {func(c charRef) { in.Unregister(c.Client) }},
		// The event's script decides whether the player leaves.
		"removePlayer": {func(c charRef) { in.hooks.Invoke("playerExit", in, c.Client) }},
		"isEventTeamTogether": {func() bool {
			players := in.Players()
			return !slices.ContainsFunc(players, func(c *Client) bool {
				return c.Player.MapID() != players[0].Player.MapID()
			})
		}},

		"gridInsert": {func(c charRef, status int32) { in.SetGrid(c.Player.ID(), status) }},
		"gridCheck": {func(c charRef) int32 {
			in.mu.Lock()
			defer in.mu.Unlock()
			if status, ok := in.grid[c.Player.ID()]; ok {
				return status
			}
			return -1
		}},
		"gridRemove": {func(c charRef) {
			in.mu.Lock()
			defer in.mu.Unlock()
			delete(in.grid, c.Player.ID())
		}},
		"gridSize": {func() int32 {
			in.mu.Lock()
			defer in.mu.Unlock()
			return int32(len(in.grid))
		}},
		"gridClear": {func() {
			in.mu.Lock()
			defer in.mu.Unlock()
			clear(in.grid)
		}},

		"startEventTimer":   {in.StartTimer},
		"restartEventTimer": {func(milliseconds int64) { in.StopTimer(); in.StartTimer(milliseconds) }},
		"stopEventTimer":    {in.StopTimer},
		"getTimeLeft":       {in.TimeLeft},
		"schedule":          {in.Schedule},

		"clearPQ":         {func() { in.hooks.Invoke("clearPQ", in, nil) }},
		"setEventCleared": {in.SetCleared},
		"isEventCleared":  {in.Cleared},
		// Java's takes any number of arguments; scripts give up to five.
		"invokeScriptFunction": {
			func(name string) { in.hooks.Invoke(name, in, nil) },
			func(name string, a any) { in.hooks.Invoke(name, in, nil, a) },
			func(name string, a, b any) { in.hooks.Invoke(name, in, nil, a, b) },
			func(name string, a, b, c any) { in.hooks.Invoke(name, in, nil, a, b, c) },
			func(name string, a, b, c, d any) { in.hooks.Invoke(name, in, nil, a, b, c, d) },
			func(name string, a, b, c, d, e any) { in.hooks.Invoke(name, in, nil, a, b, c, d, e) },
		},
		"hitReactorLater": {func(mapID int32, name string, state int8, delay int64) {
			in.hitReactorLater(mapID, name, state, delay)
		}},
		"dispose": {in.Dispose},

		"getMapInstance": getMap,
		// Java's getInstanceMap has none once the event has ended.
		"getInstanceMap": {func(id int32) handle {
			if in.IsEventDisposed() {
				return handle{}
			}
			return m.mapHandle(in.Map(id))
		}},
		"dropMessage": {func(kind int32, message string) {
			for _, c := range in.Players() {
				c.send(serverNotice(kind, message))
			}
		}},
		"warpEventTeam": {
			func(to int32) { in.warp(-1, func(p Player) { p.ChangeMap(to) }) },
			func(from, to int32) { in.warp(from, func(p Player) { p.ChangeMap(to) }) },
		},
		"warpEventTeamToMapSpawnPoint": {
			func(to, portal int32) { in.warp(-1, func(p Player) { p.ChangeMapToPortal(to, portal) }) },
			func(from, to, portal int32) { in.warp(from, func(p Player) { p.ChangeMapToPortal(to, portal) }) },
		},

		"showWrongEffect": {
			func() {
				mapID, ok := leaderMap()
				if !ok {
					panic("the event has no leader") // getLeader().getMapId()
				}
				wrong(mapID)
			},
			wrong,
		},
		"showClearEffect": {
			func() {
				if mapID, ok := leaderMap(); ok {
					in.showClear(mapID, "", 0)
				}
			},
			func(hasGate bool) {
				if mapID, ok := leaderMap(); ok {
					in.showClear(mapID, gate(hasGate), 2)
				}
			},
			func(mapID int32) { in.showClear(mapID, "", 0) },
			func(hasGate bool, mapID int32) { in.showClear(mapID, gate(hasGate), 2) },
			in.showClear,
		},

		"giveEventPlayersExp":         {func(gain int32) { in.giveExp(gain, -1) }, in.giveExp},
		"giveEventPlayersMeso":        {func(gain int32) { in.giveMeso(gain, -1) }, in.giveMeso},
		"giveEventPlayersStageReward": {in.giveStageReward},
		"getClearStageBonus": {func(stage int32) list {
			exp, meso := in.stageReward(stage)
			return list{exp, meso}
		}},
		"getEventPlayersJobs":       {in.GetEventPlayersJobs},
		"applyEventPlayersItemBuff": {in.ApplyEventPlayersItemBuff},
		"applyEventPlayersSkillBuff": {
			func(skill int32) { in.ApplyEventPlayersSkillBuff(skill, math.MaxInt32) },
			in.ApplyEventPlayersSkillBuff,
		},
		"giveEventPlayersClearExp": {in.GiveEventPlayersClearExp},
		"isTimerStarted":           {in.IsTimerStarted},
		"setExclusiveItems": {func(items []int32) {
			in.SetExclusiveItems(items)
		}},
		"setRepeatExpShare": {in.SetRepeatExpShare},
		"setObjectProperty": {func(key string, value any) { in.SetObjectProperty(key, value) }},
		"getObjectProperty": {func(key string) any { return in.GetObjectProperty(key) }},
		"setEventClearStageExp": {func(gain []int32) {
			in.mu.Lock()
			in.stageExp = slices.Clone(gain)
			in.mu.Unlock()
		}},
		"setEventClearStageMeso": {func(gain []int32) {
			in.mu.Lock()
			in.stageMeso = slices.Clone(gain)
			in.mu.Unlock()
		}},
		"setEventRewards": {
			func(rwds, qtys []int32) { setEventRewards(in, 1, rwds, qtys, 0) },
			func(rwds, qtys []int32, exp int32) { setEventRewards(in, 1, rwds, qtys, exp) },
			func(level int32, rwds, qtys []int32) { setEventRewards(in, level, rwds, qtys, 0) },
			func(level int32, rwds, qtys []int32, exp int32) { setEventRewards(in, level, rwds, qtys, exp) },
		},
		"checkEventTeamLacking":      {in.CheckEventTeamLacking},
		"isEventTeamLackingNow":      {in.IsEventTeamLackingNow},
		"isExpeditionTeamLackingNow": {in.IsExpeditionTeamLackingNow},
		"disposeIfPlayerBelow":       {in.DisposeIfPlayerBelow},
		"dispatchRaiseQuestMobCount": {in.DispatchRaiseQuestMobCount},
		"giveEventReward": {
			func(c charRef) bool { return in.giveReward(m, c.Client, 1) },
			func(c charRef, level int32) bool { return in.giveReward(m, c.Client, level) },
		},
		// Scripts count stages from 0, and these two from 1.
		"linkToNextStage": {func(stage int32, family string, mapID int32) {
			in.linkPortal(stage, "next00", family+strconv.Itoa(int(stage-1)), mapID)
		}},
		"linkPortalToScript": {in.linkPortal},

		// Ported methods
		"addEventTimer":             {in.AddEventTimer},
		"afterChangedMap":           {func(c charRef, mapID int32) { in.AfterChangedMap(c.Client, mapID) }},
		"changedMap":                {func(c charRef, mapID int32) { in.ChangedMap(c.Client, mapID) }},
		"disbandParty":              {in.DisbandParty},
		"exitPlayer":                {func(c charRef) { in.ExitPlayer(c.Client) }},
		"getClearStageExp":          {in.GetClearStageExp},
		"getClearStageMeso":         {in.GetClearStageMeso},
		"getKillCount":              {func(c charRef) int32 { return in.GetKillCount(c.Client) }},
		"isEventDisposed":           {in.IsEventDisposed},
		"leftParty":                 {func(c charRef) { in.LeftParty(c.Client) }},
		"movePlayer":                {func(c charRef) { in.MovePlayer(c.Client) }},
		"playerKilled":              {func(c charRef) { in.PlayerKilled(c.Client) }},
		"recoverOpenedGate":         {func(c charRef, mapID int32) { in.RecoverOpenedGate(c.Client, mapID) }},
		"registerParty":             {func(c charRef) { in.RegisterParty(c.Client) }},
		"setName":                   {func(name string) { in.SetName(name) }},
		"startEvent":                {in.StartEvent},
		"activatedAllReactorsOnMap": {in.ActivatedAllReactorsOnMap},
	})}
}

type managerRef struct{ *EventManager }

// managerHandle is an event as other scripts see it.
func (m *Manager) managerHandle(em *EventManager) handle {
	if em == nil {
		return handle{}
	}
	setInt := func(key string, value int32) { em.SetProperty(key, strconv.Itoa(int(value))) }
	h := notPorted(managerNotPorted).extend(methods{
		"getName":        {func() string { return em.Name }},
		"getProperty":    {em.Property},
		"setProperty":    {setInt, em.SetProperty},
		"setIntProperty": {setInt},
		"getInstance":    {func(name string) handle { return m.eventHandle(em.Instance(name)) }},
		"getInstances": {func() list {
			var all list
			for _, in := range em.Instances() {
				all = append(all, m.eventHandle(in))
			}
			return all
		}},
	})
	h["scheduleAtTimestamp"] = []any{em.ScheduleAtTimestamp}
	h["getIntProperty"] = []any{func(key string) int32 {
		value := em.Property(key)
		if value == nil {
			panic(fmt.Errorf("event %s has no property %q", em.Name, key)) // NumberFormatException
		}
		n, err := strconv.ParseInt(*value, 10, 32)
		if err != nil {
			panic(err)
		}
		return int32(n)
	}}
	// clearPQ calls the script's clearPQ, with the map to go to if one is given.
	clearPQ := func(in eventRef, more ...any) {
		if em.script != nil {
			args := append([]any{m.eventHandle(in.EventInstance)}, more...)
			em.script.log("clearPQ", em.script.invoke("clearPQ", args...))
		}
	}
	h["clearPQ"] = []any{
		func(in eventRef) { clearPQ(in) },
		func(in eventRef, to any) { clearPQ(in, to) },
	}
	h["getLobbyDelay"] = []any{em.GetLobbyDelay}
	h["getTransportationTime"] = []any{func(travelTime int32) int32 {
		if rater := em.Rater; rater != nil {
			return rater.TransportationTime(travelTime)
		}
		return travelTime
	}}
	h["cancel"] = []any{em.Cancel}
	h["getIv"] = []any{func() handle { return m.invocable(em.script) }}
	h["disposeInstance"] = []any{em.DisposeInstance}
	if em.script == nil && em.GuildTurn != nil {
		h["canEnterGuildQuest"] = []any{func(c charRef) int32 { return em.GuildTurn(c.Client) }}
	}
	if em.script != nil {
		h.extend(m.scriptedEventMethods(em.script))
	}
	if em.Start != nil {
		h["startInstance"] = []any{
			func(c charRef) bool { return em.Start(EventStart{Lobby: -1, Player: c.Client, Difficulty: 1}) },
			func(lobby int32, c charRef) bool {
				return em.Start(EventStart{Lobby: lobby, Player: c.Client, Difficulty: 1})
			},
			func(p partyRef, where mapRef) bool {
				return em.Start(EventStart{Lobby: -1, Party: p.Party, Map: where.Map})
			},
			func(p partyRef, where mapRef, difficulty int32) bool {
				return em.Start(EventStart{Lobby: -1, Party: p.Party, Map: where.Map, Difficulty: difficulty, HasDifficulty: true})
			},
			func(lobby int32, p partyRef, where mapRef, difficulty int32) bool {
				return em.Start(EventStart{Lobby: lobby, Party: p.Party, Map: where.Map, Difficulty: difficulty, HasDifficulty: true})
			},
			func(e expeditionRef) bool {
				return em.Start(EventStart{Lobby: -1, Expedition: e.Expedition})
			},
			func(lobby int32, e expeditionRef) bool {
				return em.Start(EventStart{Lobby: lobby, Expedition: e.Expedition})
			},
			func(in eventRef, leader string) bool {
				return em.Start(EventStart{Lobby: -1, Instance: in.EventInstance, LeaderName: leader, Player: m.leaderNamed(em, leader)})
			},
			func(in eventRef, leader charRef) bool {
				return em.Start(EventStart{Lobby: -1, Instance: in.EventInstance, LeaderName: leader.Player.Name(), Player: leader.Client})
			},
		}
	}
	if em.Eligible != nil {
		h["getEligibleParty"] = []any{func(p partyRef) list {
			if p.Party == nil {
				return nil
			}
			picked := em.Eligible(p.online())
			if em.script != nil {
				em.script.keepEligible(p.ID, picked)
			}
			return m.members(picked)
		}}
	}
	return handle{managerRef{em}, h}
}

// eventInstance is the event the player is in, or nil.
func (i *interaction) eventInstance() *EventInstance {
	if host, ok := i.player().(EventHost); ok {
		return host.EventInstance()
	}
	return nil
}

// eventMethods are the methods of AbstractPlayerInteraction.java about events.
func (i *interaction) eventMethods() methods {
	host, ok := i.player().(EventHost)
	if !ok {
		return nil
	}
	return methods{
		"getEventInstance": {func() handle { return i.manager.eventHandle(host.EventInstance()) }},
		"getEventManager":  {func(name string) handle { return i.manager.managerHandle(host.EventManager(name)) }},
		"isEventLeader": {func() bool {
			in := host.EventInstance()
			return in != nil && in.Leader() == i.player().ID()
		}},
	}
}

// What scripts call on an event instance and on an event that needs more: monsters by
// themselves, the Invocable of the event's script, and the queue of the guild quest.
var (
	eventNotPorted = []string{
		"createMapMonitor",  // needs Monster type
		"dispelAllMonsters", // needs Monster type
		"spawnFakeMonster",  // needs Monster type
	}
	managerNotPorted = []string{
		"getEligibleParty", "startInstance",
	}
)
