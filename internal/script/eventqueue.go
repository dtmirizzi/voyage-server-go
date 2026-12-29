package script

// The queue of guilds waiting for the guild quest, and the instances of weddings: the
// parts of scripting/event/EventManager.java that only some events use.

import (
	"slices"
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// maxGuildQueue is EVENT_MAX_GUILD_QUEUE in config.yaml.
const maxGuildQueue = 10

// GuildWorld is an EventWorld with guilds, which the guild quest needs. Without it the
// methods about the queue are not ported.
type GuildWorld interface {
	// QueueGuild marks a guild of the world as waiting, and reports whether it was not.
	// Port of net/server/world/World.java isGuildQueued and putGuildQueued.
	QueueGuild(guildID int32) bool
	// UnqueueGuild is removeGuildQueued.
	UnqueueGuild(guildID int32)
	// GuildNotice tells the members of a guild: net/server/guild/Guild.java dropMessage.
	GuildNotice(guildID int32, message string)
}

// queuedGuild is an entry of the queue: the guild, and who queued it.
type queuedGuild struct{ guild, leader int32 }

// The queue of an event is guarded by the world's lock, as the events run under it.

// tellPlace is exportMovedQueueToGuild.
func (es *eventScript) tellPlace(world GuildWorld, guildID int32, place int) {
	world.GuildNotice(guildID, "[Guild Quest] Your guild has been registered to attend to the Sharenian Guild Quest at channel "+
		strconv.Itoa(int(es.ev.world.Channel()))+" and is currently on the "+ordinal(int32(place))+" place on the waiting queue.")
}

// nextGuild takes the first of the queue. Port of getNextGuildQueue.
func (es *eventScript) nextGuild(world GuildWorld) (queuedGuild, bool) {
	if len(es.queue) == 0 {
		return queuedGuild{}, false
	}
	next := es.queue[0]
	es.queue = slices.Delete(es.queue, 0, 1)
	world.UnqueueGuild(next.guild)
	for i, waiting := range es.queue {
		es.tellPlace(world, waiting.guild, i+1)
	}
	return next, true
}

// attemptStartGuild is attemptStartGuildInstance.
func (es *eventScript) attemptStartGuild(world GuildWorld) bool {
	unlock := es.ev.world.Lock()
	defer unlock()
	var leader *Client
	var next queuedGuild
	for leader == nil {
		var ok bool
		if next, ok = es.nextGuild(world); !ok {
			return false
		}
		leader = es.ev.world.PlayerByID(next.leader)
	}
	if !es.start(EventStart{Lobby: -1, Player: leader, Difficulty: 1}) {
		return false
	}
	// exportReadyGuild
	world.GuildNotice(next.guild, "[Guild Quest] Your guild has been registered to attend to the Sharenian Guild Quest at channel "+
		strconv.Itoa(int(es.ev.world.Channel()))+" and HAS JUST STARTED THE STRATEGY PHASE. After 3 minutes, no more guild members will be allowed to join the effort."+
		" Check out Shuang at the excavation site in Perion for more info.")
	return true
}

// addGuildToQueue returns -1 if the guild waits already, 0 if the queue is full, 1 if it
// waits now and 2 if its quest has started. Port of addGuildToQueue.
func (es *eventScript) addGuildToQueue(world GuildWorld, guildID, leaderID int32) int8 {
	unlock := es.ev.world.Lock()
	defer unlock()
	if !world.QueueGuild(guildID) {
		return -1
	}
	if len(es.queue) >= maxGuildQueue {
		world.UnqueueGuild(guildID)
		return 0
	}
	ahead := len(es.queue) == 0
	es.queue = append(es.queue, queuedGuild{guildID, leaderID})
	es.tellPlace(world, guildID, len(es.queue))
	if ahead {
		if es.attemptStartGuild(world) {
			return 2
		}
		es.queue = append(es.queue, queuedGuild{guildID, leaderID})
		world.QueueGuild(guildID)
	}
	return 1
}

// queueMethods are the methods of EventManager.java about the queue.
func (es *eventScript) queueMethods() methods {
	world, ok := es.ev.world.(GuildWorld)
	if !ok {
		return nil
	}
	size := func() int32 {
		unlock := es.ev.world.Lock()
		defer unlock()
		return int32(len(es.queue))
	}
	return methods{
		"getQueueSize":              {size},
		"isQueueFull":               {func() bool { return size() >= maxGuildQueue }},
		"attemptStartGuildInstance": {func() bool { return es.attemptStartGuild(world) }},
		"addGuildToQueue": {func(guildID, leaderID int32) int8 {
			return es.addGuildToQueue(world, guildID, leaderID)
		}},
	}
}

// marriageMethods are the methods of server/Marriage.java that a wedding's event calls on
// its instance. Marriage.java is an EventInstanceManager.
func (in *EventInstance) marriageMethods() methods {
	return methods{"initializeGiftItems": {func() {
		in.SetObjectProperty("groomGiftlist", []*character.Item{})
		in.SetObjectProperty("brideGiftlist", []*character.Item{})
	}}}
}
