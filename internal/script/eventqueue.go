package script

// The queue of guilds waiting for the guild quest, and the instances of weddings: the
// parts of scripting/event/EventManager.java that only some events use.

import (
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// maxGuildQueue is EVENT_MAX_GUILD_QUEUE in config.yaml.
const maxGuildQueue = 10

// GuildWorld is an EventWorld with guilds, which the guild quest needs. Without it the
// methods about the guild quest's register are not ported.
type GuildWorld interface {
	// QueueGuild registers a guild of the world at this channel, and reports whether it was
	// registered nowhere. Port of net/server/world/World.java putGuildQueued.
	QueueGuild(guildID int32) bool
	// UnqueueGuild is removeGuildQueued.
	UnqueueGuild(guildID int32)
	// GuildQuestChannel is getGuildQuestChannel: where the guild is registered, or 0.
	GuildQuestChannel(guildID int32) int32
	// GuildQuestNotice tells a guild its place in line, 1 being the guild whose turn it is.
	// Port of net/server/guild/GuildPackets.java guildQuestWaitingNotice.
	GuildQuestNotice(guildID int32, place int32)
}

// queuedGuild is an entry of the line: the guild, and who registered it.
type queuedGuild struct{ guild, leader int32 }

// guildTurn is the guild that plays, or is called in. A guild of 0 is none.
type guildTurn struct {
	queuedGuild
	started bool
	count   int
}

// guildTurnWait is how long a guild that is called in has to come.
const guildTurnWait = 3 * time.Minute

// The register of an event is guarded by the world's lock, as the events run under it.

// tellPlaces is sendGuildQuestPlaces: 1 is the guild whose turn it is, 2 the next one.
func (es *eventScript) tellPlaces(world GuildWorld) {
	for i, waiting := range es.queue {
		world.GuildQuestNotice(waiting.guild, int32(i+2))
	}
}

// callNextGuild calls in the next guild, unless one has its turn. It has three minutes to
// come in, then the one after it is called. The lock must be held.
func (es *eventScript) callNextGuild(world GuildWorld) {
	if es.turn.guild != 0 || len(es.queue) == 0 {
		return
	}
	es.turn = guildTurn{queuedGuild: es.queue[0], count: es.turn.count + 1}
	es.queue = slices.Delete(es.queue, 0, 1)
	world.GuildQuestNotice(es.turn.guild, 1)
	es.tellPlaces(world)

	called, turn := es.turn.guild, es.turn.count
	es.after(guildTurnWait, func() {
		if turn == es.turn.count && called == es.turn.guild && !es.turn.started {
			es.endGuildTurn(world)
			es.callNextGuild(world)
		}
	})
}

// endGuildTurn is done with the guild whose turn it was. The lock must be held.
func (es *eventScript) endGuildTurn(world GuildWorld) {
	if es.turn.guild != 0 {
		world.UnqueueGuild(es.turn.guild)
		es.turn = guildTurn{count: es.turn.count}
	}
}

// guildQuest is the instance of the quest that runs, or nil.
func (es *eventScript) guildQuest() *EventInstance {
	for _, in := range es.em.Instances() {
		if !in.IsEventDisposed() {
			return in
		}
	}
	return nil
}

// canEnterGuildQuest returns 1 if it is the turn of the player's guild and the player
// registered it, so they start it, 2 if their guild is inside and the door is open, and 0
// otherwise.
func (es *eventScript) canEnterGuildQuest(c charRef) int32 {
	unlock := es.ev.world.Lock()
	defer unlock()
	host, ok := c.Player.(Guilded)
	if !ok {
		panic("this method is not ported yet")
	}
	guild := host.Guild()
	if es.turn.guild == 0 || guild == nil || es.turn.guild != guild.ID {
		return 0
	}
	if !es.turn.started {
		if es.turn.leader == c.Player.ID() {
			return 1
		}
		return 0
	}
	if in := es.guildQuest(); in != nil && in.IntProperty("canJoin") == 1 {
		return 2
	}
	return 0
}

// startGuildQuest starts the quest for the one who may.
func (es *eventScript) startGuildQuest(c charRef) bool {
	if es.canEnterGuildQuest(c) != 1 {
		return false
	}
	unlock := es.ev.world.Lock()
	es.turn.started = true
	unlock()
	if es.start(EventStart{Lobby: -1, Player: c.Client, Difficulty: 1}) {
		return true
	}
	unlock = es.ev.world.Lock()
	es.turn.started = false
	unlock()
	return false
}

// queueMethods are the methods of EventManager.java about the guild quest.
func (es *eventScript) queueMethods() methods {
	world, ok := es.ev.world.(GuildWorld)
	if !ok {
		return nil
	}
	locked := func(do func()) {
		unlock := es.ev.world.Lock()
		defer unlock()
		do()
	}
	return methods{
		"callNextGuild":      {func() { locked(func() { es.callNextGuild(world) }) }},
		"endGuildTurn":       {func() { locked(func() { es.endGuildTurn(world) }) }},
		"canEnterGuildQuest": {es.canEnterGuildQuest},
		"startGuildQuest":    {es.startGuildQuest},
		"getGuildQuest": {func() handle {
			var in *EventInstance
			locked(func() { in = es.guildQuest() })
			return es.ev.m.eventHandle(in)
		}},
		// Below 0: the guild is registered already, at that channel; otherwise how many
		// guilds play or wait here.
		"getGuildQuestCount": {func(guildID int32) (n int32) {
			locked(func() {
				if channel := world.GuildQuestChannel(guildID); channel > 0 {
					n = -channel
					return
				}
				n = int32(len(es.queue))
				if es.turn.guild != 0 {
					n++
				}
			})
			return n
		}},
		// 0: it is its turn, 1: the next in line, -1: not registered here.
		"getGuildQuestPlace": {func(guildID int32) (place int32) {
			locked(func() {
				if es.turn.guild != 0 && es.turn.guild == guildID {
					return
				}
				place = int32(slices.IndexFunc(es.queue, func(q queuedGuild) bool { return q.guild == guildID }))
				if place >= 0 {
					place++
				}
			})
			return place
		}},
		"registerGuild": {func(c charRef) (done bool) {
			host, has := c.Player.(Guilded)
			if !has {
				panic("this method is not ported yet")
			}
			guild := host.Guild()
			locked(func() {
				if guild == nil || guild.ID < 1 || len(es.queue) >= maxGuildQueue || !world.QueueGuild(guild.ID) {
					return
				}
				es.queue = append(es.queue, queuedGuild{guild.ID, c.Player.ID()})
				if es.turn.guild != 0 {
					world.GuildQuestNotice(guild.ID, int32(len(es.queue)+1))
				}
				es.callNextGuild(world)
				done = true
			})
			return done
		}},
		// A guild leaves the line; once it is its turn it stays.
		"cancelGuild": {func(guildID int32) (done bool) {
			locked(func() {
				i := slices.IndexFunc(es.queue, func(q queuedGuild) bool { return q.guild == guildID })
				if i < 0 {
					return
				}
				es.queue = slices.Delete(es.queue, i, i+1)
				world.UnqueueGuild(guildID)
				es.tellPlaces(world)
				done = true
			})
			return done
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
