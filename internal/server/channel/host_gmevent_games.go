package channel

import (
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The clocks and ends of the coconut and snowball events. Port of
// server/events/gm/Coconut.java and Snowball.java.

const (
	coconutTime      = 300 * time.Second
	coconutBonusTime = 120 * time.Second
	coconutWarpAfter = 12 * time.Second
	snowballTime     = 600 * time.Second
	snowballWarpTime = 10 * time.Second

	// Port of constants/id/MapId.java.
	eventWinnerMap = 109050000
	eventExitMap   = 109050001
)

// onEach has every player now on a map do f, each on its own goroutine.
func (srv *Server) onEach(players []*member, f func(*session, *Player)) {
	for _, m := range players {
		s := m.session
		s.later(func(p *Player) { f(s, p) })
	}
}

// fieldMembers are the players on a map.
func (srv *Server) fieldMembers(key fieldKey) []*member {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	var on []*member
	srv.onField(key, func(o *member, _ *view) { on = append(on, o) })
	return on
}

// warpEvent warps a player out of an event that is over.
func (s *session) warpEvent(mapID int32) {
	if err := s.changeMap(mapID, randomSpawnPoint); err != nil {
		s.log.Warn("cannot leave the event", "map", mapID, "err", err)
	}
}

// endCoconut is the end of the coconut event's time. A draw is played on once.
func (srv *Server) endCoconut(key fieldKey, e *coconutEvent, bonus bool) {
	hub := misc2Of(srv)
	hub.mu.Lock()
	on, maple, story := hub.coconuts[key] == e, e.maple, e.story
	hub.mu.Unlock()
	if !on {
		return
	}
	if maple == story && !bonus {
		srv.sendField(key, clockShown(int32(coconutBonusTime/time.Second)))
		srv.after(coconutBonusTime, func() { srv.endCoconut(key, e, true) })
		return
	}
	winner := -1 // a draw: everyone has lost
	switch {
	case maple > story:
		winner = 0
	case story > maple:
		winner = 1
	}
	srv.onEach(srv.fieldMembers(key), func(s *session, p *Player) {
		effect, sound := "event/coconut/lose", "Coconut/Failed"
		if p.misc2.team == winner {
			effect, sound = "event/coconut/victory", "Coconut/Victory"
		}
		s.send(carnivalEffect(carnivalEffectScreen, effect))
		s.send(carnivalEffect(carnivalEffectSound, sound))
	})
	hub.mu.Lock()
	for i := range e.nuts {
		e.nuts[i].hittable = false
	}
	hub.mu.Unlock()
	srv.after(coconutWarpAfter, func() {
		srv.onEach(srv.fieldMembers(key), func(s *session, p *Player) {
			if p.misc2.team == winner {
				s.warpEvent(eventWinnerMap)
			} else {
				s.warpEvent(eventExitMap)
			}
		})
		hub.mu.Lock()
		defer hub.mu.Unlock()
		if hub.coconuts[key] == e {
			delete(hub.coconuts, key)
		}
	})
}

// toTeam sends to those of a team among players.
func (srv *Server) toTeam(players []*member, team int, packets ...*packet.Writer) {
	srv.onEach(players, func(s *session, p *Player) {
		if p.misc2.team == team {
			for _, w := range packets {
				s.send(w)
			}
		}
	})
}

// startSnowball makes both snowballs on a map and starts the one of a team, unless it has
// one already. Only that team's players see the start and the clock. A player of no team
// makes them without starting either. Port of MapleMap.java startEvent and
// Snowball.java startEvent.
func (srv *Server) startSnowball(key fieldKey, team int) {
	players := srv.fieldMembers(key)
	hub := misc2Of(srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	teamed := team == 0 || team == 1
	if old := hub.snowballs[key]; old != nil && teamed && old.balls[team].there {
		return
	}
	e := &snowballEvent{players: players}
	for i := range e.balls {
		e.balls[i] = snowball{there: true, hits: 3, hp: snowmanHP}
	}
	hub.snowballs[key] = e
	if !teamed {
		return
	}
	srv.toTeam(players, team, e.roll(1), clockShown(int32(snowballTime/time.Second)))
	srv.after(snowballTime, func() { srv.endSnowball(key, e, team) })
}

// endSnowball is the end of the time of a team's snowball. Its team is warped out, to the
// winners' map whichever of the two went further.
func (srv *Server) endSnowball(key fieldKey, e *snowballEvent, team int) {
	hub := misc2Of(srv)
	hub.mu.Lock()
	if hub.snowballs[key] != e {
		hub.mu.Unlock()
		return
	}
	own, other := e.balls[team].position, e.balls[1-team].position
	// rollSnowBall is given the first ball twice
	var result *packet.Writer
	if own != other {
		state := 3
		if other > own {
			state = 4
		}
		result = (&snowballEvent{balls: [2]snowball{e.balls[0], e.balls[0]}}).roll(state)
	}
	hub.mu.Unlock()
	dest := int32(eventExitMap)
	if result != nil {
		dest = eventWinnerMap
		srv.toTeam(e.players, team, result)
	}
	srv.after(snowballWarpTime, func() {
		srv.onEach(srv.fieldMembers(key), func(s *session, p *Player) {
			if p.misc2.team == team {
				s.warpEvent(dest)
			}
		})
		hub.mu.Lock()
		defer hub.mu.Unlock()
		if hub.snowballs[key] == e {
			e.balls[team].there = false
		}
	})
}

// snowballStage tells a team how far the other snowball has come.
func snowballStage(team, stage int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SNOWBALL_MESSAGE)
	w.WriteByteInt(team)
	w.WriteByteInt(stage)
	return w
}
