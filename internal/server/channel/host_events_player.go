package channel

// eventPlayer is a player as event scripts have it. An event deals with all its players,
// from the goroutine of whoever caused what it reacts to, or of a timer, while a player
// belongs to its session's goroutine. So what an eventPlayer is asked is carried out
// there, and the caller waits. Its other methods are in host_events_proxy.go.

import (
	"sync/atomic"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

type eventPlayer struct {
	remoteTalk
	s *session
	m *member // for what never changes, and the view
}

func newEventPlayer(s *session, m *member) *eventPlayer {
	e := &eventPlayer{s: s, m: m}
	e.remoteTalk = remoteTalk{func(_ bool, f func(*npcTalk)) { e.do(f) }} // events may change players
	return e
}

// Party is the player's party, or nil. Its members are as events have them.
func (e *eventPlayer) Party() *script.Party {
	return e.s.srv.scriptParty(e.m.id, e.s.world, e.s.channel, func(m *member) *script.Client {
		return m.session.eventClient(m)
	})
}

// onChannel is a player of the same channel, as events have it, or nil.
func (e *eventPlayer) onChannel(m *member) *script.Client {
	if m == nil || m.channel != e.s.channel {
		return nil
	}
	return m.session.eventClient(m)
}

// GetClientByID is the character of the channel with that id, or nil.
func (e *eventPlayer) GetClientByID(id int32) *script.Client {
	m, _ := e.s.srv.findOnlineByID(e.s.world, id)
	return e.onChannel(m)
}

// GetClientByName is the character of the channel with that name, or nil.
func (e *eventPlayer) GetClientByName(name string) *script.Client {
	m, _ := e.s.srv.findOnlineByName(e.s.world, name)
	return e.onChannel(m)
}

// eventClient is the Client that the events know the session's player by, always the same
// one. m is its member.
func (s *session) eventClient(m *member) *script.Client {
	s.eventOnce.Do(func() {
		e := newEventPlayer(s, m)
		s.eventSide = &script.Client{Player: e, Sink: e}
	})
	return s.eventSide
}

// eventTimeout is how long one waits for a session to start to carry something out.
const eventTimeout = 3 * time.Second

// do carries f out on the player's goroutine, and returns once it is done. Nothing is done
// for a player who has left, or for one that does not get to it in time.
//
// What the player does meanwhile may matter to its event, such as a change of map. Its
// goroutine can't tell the event then, as the caller has the events' lock and is waiting,
// so the caller does that afterwards.
func (e *eventPlayer) do(f func(t *npcTalk)) {
	s := e.s
	if s.srv.sessionHere() == s {
		if s.player != nil {
			t := s.npcTalk()
			defer func(was bool) { t.eventing = was }(t.eventing)
			t.eventing = true
			f(t)
		}
		return
	}
	const waiting, running, given = 0, 1, 2
	var state atomic.Int32
	var later []func()
	var failed any
	done := make(chan struct{})
	posted := s.post(func(*Player) {
		if !state.CompareAndSwap(waiting, running) {
			return
		}
		defer close(done)
		defer func() { failed = recover() }()
		t := s.npcTalk()
		defer func(was bool, to *[]func()) { t.eventing, t.remote = was, to }(t.eventing, t.remote)
		t.eventing, t.remote = true, &later
		f(t)
	})
	if !posted {
		s.log.Warn("could not reach a player of an event: its inbox is full")
		return
	}
	select {
	case <-done:
	case <-s.leaving:
		if state.CompareAndSwap(waiting, given) {
			return
		}
		<-done
	case <-time.After(eventTimeout):
		if state.CompareAndSwap(waiting, given) {
			s.log.Warn("a player of an event did not answer in time")
			return
		}
		<-done
	}
	for _, hook := range later {
		hook()
	}
	if failed != nil {
		panic(failed)
	}
}

// ID never changes.
func (e *eventPlayer) ID() int32 { return e.m.id }

// Name never changes.
func (e *eventPlayer) Name() string { return e.m.name }

// SendPacket sends the player's client a packet.
func (e *eventPlayer) SendPacket(payload []byte) { e.s.send(rawPacket(payload)) }

// EventInstance is the event the player is in, or nil.
func (e *eventPlayer) EventInstance() *script.EventInstance { return e.s.eventInstance() }

// SetEventInstance puts the player into an event.
func (e *eventPlayer) SetEventInstance(in *script.EventInstance) { e.s.event.Store(in) }

// EventManager returns an event of the player's channel.
func (e *eventPlayer) EventManager(name string) *script.EventManager {
	return e.s.srv.eventManager(e.s.world, e.s.channel, name)
}

// ExpRate is the exp rate of the player's world.
func (e *eventPlayer) ExpRate() (r int32) {
	e.do(func(t *npcTalk) { r = t.ExpRate() })
	return r
}

// MesoRate is the meso rate of the player's world.
func (e *eventPlayer) MesoRate() (r int32) {
	e.do(func(t *npcTalk) { r = t.MesoRate() })
	return r
}

// TransportationTime is World.java getTransportationTime.
func (e *eventPlayer) TransportationTime(travel int32) int32 {
	return int32(e.s.ch.World().Rates().TransportationTime(int(travel)))
}

// HasEmptySlot is client/Character.java hasEmptySlot.
func (e *eventPlayer) HasEmptySlot(kind character.InventoryType) (has bool) {
	e.do(func(t *npcTalk) { has = t.HasEmptySlot(kind) })
	return has
}

// World is the number of the player's world.
func (e *eventPlayer) World() int32 { return int32(e.s.world) }

// Channel is the number of the player's channel.
func (e *eventPlayer) Channel() int32 { return int32(e.s.channel) }

// Disconnect closes the player's connection.
func (e *eventPlayer) Disconnect() { e.s.close() }

// StoredVar is a number that scripts keep on the channel.
func (e *eventPlayer) StoredVar(key int32) int32 { return (&npcTalk{s: e.s}).StoredVar(key) }

// SetStoredVar keeps one.
func (e *eventPlayer) SetStoredVar(key, value int32) { (&npcTalk{s: e.s}).SetStoredVar(key, value) }

// Respawn brings a dead player back on that map.
func (e *eventPlayer) Respawn(mapID int32) { e.do(func(t *npcTalk) { t.Respawn(mapID) }) }

// Position is where the player stands.
func (e *eventPlayer) Position() script.Point {
	at := e.m.now.Load().position
	return script.Point{X: at.X, Y: at.Y}
}

// Map is the map the player is on.
func (e *eventPlayer) Map() script.Map {
	ce := e.s.srv.eventsOf(e.s.world, e.s.channel)
	if ce == nil {
		return nil
	}
	v := e.m.now.Load()
	return ce.liveMap(fieldKey{e.s.world, e.s.channel, v.mapID, v.instance})
}

// WarpMap is the map of that id for the player.
func (e *eventPlayer) WarpMap(mapID int32) script.Map { return e.s.warpMap(nil, mapID) }

// MarketPortalID is the portal of a map's way to the market.
func (e *eventPlayer) MarketPortalID(mapID int32) (id int32) {
	e.do(func(t *npcTalk) { id = t.MarketPortalID(mapID) })
	return id
}
