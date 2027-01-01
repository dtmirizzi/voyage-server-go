package channel

// The events of the channels: party quests, boats, area bosses and the other things that
// scripts/event/ runs. Each channel has its own runtime of them, as in Java.
//
// Java runs an event's functions on whatever thread comes along, under a lock of the
// event manager. Here they run on the calling goroutine under one lock for all of them,
// which can be taken again by who has it. A session that waits for it keeps doing what
// others ask of it, so that who has the lock can ask it to change its player, see
// eventPlayer.

import (
	"errors"
	"io/fs"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/script"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

var (
	_ script.EventHost   = (*npcTalk)(nil)
	_ script.ChannelHost = (*npcTalk)(nil)
	_ script.WorldRater  = (*npcTalk)(nil)
	_ script.Respawner   = (*npcTalk)(nil)

	_ script.Player      = (*eventPlayer)(nil)
	_ script.EventHost   = (*eventPlayer)(nil)
	_ script.ChannelHost = (*eventPlayer)(nil)
	_ script.WorldRater  = (*eventPlayer)(nil)
	_ script.Respawner   = (*eventPlayer)(nil)
	_ script.MapHost     = (*eventPlayer)(nil)
	_ script.Positioned  = (*eventPlayer)(nil)
	_ script.EventWorld  = (*channelEvents)(nil)
)

// eventState is what a Server keeps of its events.
type eventState struct {
	lock   eventLock
	owners sync.Map // the sessions by the number of their goroutine
	worlds sync.Once
	queued sync.Map // the guilds waiting for the guild quest, by guildKey

	mu        sync.Mutex // guards what follows; nothing else is locked while holding it
	channels  map[channelKey]*channelEvents
	instances map[int32]*script.EventInstance // by the number of their maps
	numbers   map[*script.EventInstance]int32
	last      int32
}

// channelEvents are the events of one channel. It is their script.EventWorld.
type channelEvents struct {
	srv    *Server
	ch     *world.Channel
	events *script.Events // set before anyone can reach the channel, then only read

	mu     sync.Mutex
	stored map[int32]int32
}

// eventLock is a lock that the goroutine holding it can take again.
type eventLock struct {
	once  sync.Once
	held  chan struct{}
	owner atomic.Uint64
	depth int // the owner's
}

// lock takes the lock. While it waits for it, s, the session of the calling goroutine if
// it has one, does what it is asked to.
func (l *eventLock) lock(s *session) (unlock func()) {
	l.once.Do(func() { l.held = make(chan struct{}, 1) })
	if id := goroutine(); l.owner.Load() != id {
		var inbox chan func(*Player)
		if s != nil {
			inbox = s.inbox
		}
		for taken := false; !taken; {
			select {
			case l.held <- struct{}{}:
				taken = true
			case do := <-inbox:
				if s.player != nil {
					do(s.player)
				}
			}
		}
		l.owner.Store(id)
	}
	l.depth++
	return func() {
		if l.depth--; l.depth == 0 {
			l.owner.Store(0)
			<-l.held
		}
	}
}

// goroutine returns the number of the calling goroutine, which its stack trace begins
// with: "goroutine 7 [running]:".
func goroutine() uint64 {
	var buf [32]byte
	n := runtime.Stack(buf[:], false)
	var id uint64
	for _, c := range buf[len("goroutine "):n] {
		if c < '0' || c > '9' {
			break
		}
		id = id*10 + uint64(c-'0')
	}
	return id
}

// sessionHere is the session of the calling goroutine, or nil.
func (srv *Server) sessionHere() *session {
	s, _ := srv.events.owners.Load(goroutine())
	here, _ := s.(*session)
	return here
}

// ownEvents notes that the calling goroutine is s's, until the returned function is
// called.
func (srv *Server) ownEvents(s *session) (done func()) {
	id := goroutine()
	srv.events.owners.Store(id, s)
	return func() { srv.events.owners.Delete(id) }
}

// startEvents loads the event scripts for a channel and runs their init, and returns what
// stops them. A server without scripts has none.
// Port of net/server/channel/Channel.java and scripting/event/EventScriptManager.java init.
func (srv *Server) startEvents(ch *world.Channel) (stop func()) {
	game, ok := srv.data.(*NPCs)
	if !ok {
		return func() {}
	}
	ce := &channelEvents{srv: srv, ch: ch, stored: map[int32]int32{}}
	srv.events.worlds.Do(func() { game.scripts.Worlds, game.scripts.BossLog = worldControl{srv}, bossLog{srv} })
	events, err := game.scripts.Events(ce)
	var failed *script.EventInitError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return func() {}
	case errors.As(err, &failed):
		srv.log.Error("some events do not run", "world", ch.WorldID(), "channel", ch.ID(), "events", failed.Events)
	case err != nil:
		srv.log.Error("the events do not run", "world", ch.WorldID(), "channel", ch.ID(), "err", err)
		return func() {}
	}
	ce.events = events
	key := channelKey{ch.WorldID(), ch.ID()}
	srv.events.mu.Lock()
	if srv.events.channels == nil {
		srv.events.channels = map[channelKey]*channelEvents{}
	}
	srv.events.channels[key] = ce
	srv.events.mu.Unlock()
	return func() { srv.stopEvents(key) }
}

// stopEvents ends the events that a channel runs now.
func (srv *Server) stopEvents(key channelKey) {
	srv.events.mu.Lock()
	ce := srv.events.channels[key]
	srv.events.mu.Unlock()
	if ce == nil {
		return
	}
	ce.events.Close()
	srv.events.mu.Lock()
	defer srv.events.mu.Unlock()
	if srv.events.channels[key] == ce {
		delete(srv.events.channels, key)
	}
}

// eventsOf returns the events of a channel, or nil.
func (srv *Server) eventsOf(worldID, channel int) *channelEvents {
	srv.events.mu.Lock()
	defer srv.events.mu.Unlock()
	return srv.events.channels[channelKey{worldID, channel}]
}

// The event instances have maps of their own, which are told apart by a number.

// instanceNumber is the number of the maps of an instance, or 0 for the channel's own.
func (srv *Server) instanceNumber(in *script.EventInstance) int32 {
	if in == nil || in.IsEventDisposed() {
		return 0
	}
	srv.events.mu.Lock()
	defer srv.events.mu.Unlock()
	if n, ok := srv.events.numbers[in]; ok {
		return n
	}
	if srv.events.numbers == nil {
		srv.events.numbers, srv.events.instances = map[*script.EventInstance]int32{}, map[int32]*script.EventInstance{}
	}
	srv.events.last++
	srv.events.numbers[in], srv.events.instances[srv.events.last] = srv.events.last, in
	return srv.events.last
}

func (srv *Server) instance(number int32) *script.EventInstance {
	srv.events.mu.Lock()
	defer srv.events.mu.Unlock()
	return srv.events.instances[number]
}

// instanceMapsLast is how long the maps of an instance are kept after it has ended.
// Port of the delay in EventInstanceManager.java dispose.
const instanceMapsLast = time.Minute

// Disposed is told that an instance has ended.
func (ce *channelEvents) Disposed(in *script.EventInstance) {
	srv := ce.srv
	number := srv.instanceNumber(in)
	srv.events.mu.Lock()
	n, ok := srv.events.numbers[in]
	srv.events.mu.Unlock()
	if number == 0 && !ok {
		return
	}
	srv.after(instanceMapsLast, func() {
		srv.events.mu.Lock()
		delete(srv.events.numbers, in)
		delete(srv.events.instances, n)
		srv.events.mu.Unlock()
		srv.mu.Lock()
		defer srv.mu.Unlock()
		for key, f := range srv.fields {
			if key.instance != n {
				continue
			}
			players := 0
			srv.onField(key, func(*member, *view) { players++ })
			if players == 0 {
				for _, d := range slices.Clone(f.drops) {
					srv.removeDrop(f, d, dropRemoved(d.oid, 0, 0))
				}
				delete(srv.fields, key)
			}
		}
	})
}

// Lock takes the lock of the events.
func (ce *channelEvents) Lock() (unlock func()) {
	return ce.srv.events.lock.lock(ce.srv.sessionHere())
}

// Channel is the number of the channel.
func (ce *channelEvents) Channel() int32 { return int32(ce.ch.ID()) }

// TransportationTime is net/server/world/World.java getTransportationTime.
func (ce *channelEvents) TransportationTime(t int32) int32 {
	return int32(ce.ch.World().Rates().TransportationTime(int(t)))
}

// Adopt returns the player of a Client as one that any goroutine may use.
func (ce *channelEvents) Adopt(c *script.Client) *script.Client {
	if c == nil {
		return nil
	}
	switch p := c.Player.(type) {
	case *npcTalk:
		return p.p.member.session.eventClient(p.p.member)
	case *otherPlayer:
		return p.m.session.eventClient(p.m)
	}
	return c
}

// PlayerByID returns a player on the channel, or nil.
func (ce *channelEvents) PlayerByID(id int32) *script.Client {
	return ce.find(func(m *member) bool { return m.id == id })
}

// PlayerByName returns a player on the channel, or nil.
func (ce *channelEvents) PlayerByName(name string) *script.Client {
	return ce.find(func(m *member) bool { return m.name == name })
}

func (ce *channelEvents) find(is func(*member) bool) *script.Client {
	ce.srv.mu.Lock()
	defer ce.srv.mu.Unlock()
	for _, m := range ce.srv.players {
		if m.world == ce.ch.WorldID() && m.channel == ce.ch.ID() && is(m) {
			return m.session.eventClient(m)
		}
	}
	return nil
}

// What a player is to the events. It belongs to the session, as the player does, but can
// be looked at from any goroutine.

// eventInstance is the event the session's player is in, or nil.
func (s *session) eventInstance() *script.EventInstance { return s.event.Load() }

// eventHook runs what the session's player just did to its event: here, or, when this
// goroutine is carrying something out for who holds the events' lock, by that one once
// it is done.
func (s *session) eventHook(hook func()) {
	if t := s.npc; t != nil && t.remote != nil {
		*t.remote = append(*t.remote, hook)
		return
	}
	hook()
}

// EventInstance is client/Character.java getEventInstance.
func (t *npcTalk) EventInstance() *script.EventInstance { return t.s.eventInstance() }

// SetEventInstance is setEventInstance.
func (t *npcTalk) SetEventInstance(in *script.EventInstance) { t.s.event.Store(in) }

// EventManager is client/Client.java getEventManager.
func (t *npcTalk) EventManager(name string) *script.EventManager {
	return t.s.srv.eventManager(t.s.world, t.s.channel, name)
}

// eventManager returns the event of that name, or one that starts nothing.
func (srv *Server) eventManager(worldID, channel int, name string) *script.EventManager {
	if ce := srv.eventsOf(worldID, channel); ce != nil {
		return ce.events.Manager(name)
	}
	return &script.EventManager{Name: name, Start: func(script.EventStart) bool { return false }}
}

// ExpRate is the exp rate of the player's world, with its coupon.
func (t *npcTalk) ExpRate() int32 { return t.s.expRate() }

// MesoRate is the meso rate of the player's world, with its coupon.
func (t *npcTalk) MesoRate() int32 { return t.s.mesoRate() }

// HasEmptySlot is client/Character.java hasEmptySlot.
func (t *npcTalk) HasEmptySlot(kind character.InventoryType) bool {
	inv := t.p.Char.Inventory(kind)
	return inv != nil && inv.NextFreeSlot() >= 0
}

// World is the number of the player's world.
func (t *npcTalk) World() int32 { return int32(t.s.world) }

// Channel is the number of the player's channel.
func (t *npcTalk) Channel() int32 { return int32(t.s.channel) }

// Disconnect closes the player's connection.
func (t *npcTalk) Disconnect() { t.s.close() }

// StoredVar is net/server/channel/Channel.java getStoredVar.
func (t *npcTalk) StoredVar(key int32) int32 {
	ce := t.s.srv.eventsOf(t.s.world, t.s.channel)
	if ce == nil {
		return 0
	}
	ce.mu.Lock()
	defer ce.mu.Unlock()
	return ce.stored[key]
}

// SetStoredVar is setStoredVar.
func (t *npcTalk) SetStoredVar(key, value int32) {
	if ce := t.s.srv.eventsOf(t.s.world, t.s.channel); ce != nil {
		ce.mu.Lock()
		defer ce.mu.Unlock()
		ce.stored[key] = value
	}
}

// TransportationTime is World.java getTransportationTime.
func (t *npcTalk) TransportationTime(travel int32) int32 {
	return int32(t.s.ch.World().Rates().TransportationTime(int(travel)))
}

// Respawn is client/Character.java respawn(int), without the safety charm.
func (t *npcTalk) Respawn(mapID int32) {
	t.ChangeMap(mapID)
	t.s.cancelAllBuffs()
	t.p.Char.HP = revivedHP
	t.s.send(hpChanged(revivedHP))
	t.p.Stance = 0
	t.p.publishPosition()
}

// eventLeft tells the player's event that the player leaves the game, or with away that it
// only goes to another channel. The owner calls it while the player is still there.
func (s *session) eventLeft(away bool) {
	in := s.eventInstance()
	if in == nil {
		return
	}
	c := s.npcTalk().client
	if away {
		in.Unregister(c)
	} else {
		if ce := s.srv.eventsOf(s.world, s.channel); ce != nil {
			c = ce.Adopt(c)
		}
		in.PlayerDisconnected(c)
		s.storeRecall(in)
	}
}

// eventPartyLeft is what an event hears when the session's player leaves its party, is
// expelled, or breaks it up as its leader.
// Port of the event calls in net/server/world/Party.java leaveParty and expelFromParty.
func (s *session) eventPartyLeft(disbanded bool) {
	s.pqPartyLeft()
	in := s.eventInstance()
	if in == nil {
		return
	}
	if disbanded {
		in.DisbandParty()
		return
	}
	in.LeftParty(s.npcTalk().client)
}

// leaderPassedOn is what follows from the session's player passing the leadership of its
// party on: an event that it led is told, and a mini-dungeon that the new leader is not in
// is closed.
// Port of CHANGE_LEADER in net/server/world/World.java updateParty.
func (s *session) leaderPassedOn(leader partyMember) {
	in := s.eventInstance()
	if in == nil || in.Leader() != s.player.Char.ID {
		if s.player.Map.ID() != leader.mapID {
			s.srv.mu.Lock()
			defer s.srv.mu.Unlock()
			if d := s.srv.dungeons[s.player.field()]; d != nil {
				s.srv.closeDungeon(d)
			}
		}
		return
	}
	ce := s.srv.eventsOf(s.world, s.channel)
	game, ok := s.srv.data.(*NPCs)
	if ce == nil || !ok {
		return
	}
	game.scripts.ChangedLeader(in, script.PartyMember{
		ID: leader.id, Name: leader.name, Level: leader.level, JobID: leader.job,
		MapID: leader.mapID, Channel: int32(leader.channel), Online: leader.online,
		Client: ce.PlayerByID(leader.id),
	})
}
