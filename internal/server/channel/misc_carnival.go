package channel

import (
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// One match of the Monster Carnival, from the moment both parties enter the field until
// they are moved out of it: two teams earn points (CP) by killing monsters, and spend them
// on monsters for the other side. The players of a team are the match's own list: someone
// who leaves is taken off it and the others play on, and a team with no one left has lost.
//
// See host_carnival.go for how one is agreed on, and carnivaldebuffs.go for the second tab.
//
// Port of server/partyquest/MonsterCarnival.java and
// net/server/channel/handlers/MonsterCarnivalHandler.java.

// The states of a match.
const (
	carnivalPlaying = iota
	carnivalEnded   // the result is shown
	carnivalOver
)

// How a match ended (MONSTER_CARNIVAL_RESULT).
const (
	carnivalWon       = 8
	carnivalLost      = 9
	carnivalDrawn     = 10
	carnivalAbandoned = 11
)

const (
	carnivalTooEarly    = 2 * time.Minute // a team gone this early leaves no result
	carnivalLead        = 10 * time.Second
	carnivalFinish      = 12 * time.Second
	carnivalSkillChance = 80
	carnivalRespawn     = time.Second
)

// carnival is what a match's players share. Server.mu guards it.
type carnival struct {
	teams [2]carnivalTeam // red and blue

	cpq1          bool
	where         channelKey
	mapID         int32
	room          int32
	rules         *gamemap.Carnival
	land          *gamemap.Map
	names         map[int32]string
	state         int
	overtime      bool
	started, ends time.Time
	played        int32 // seconds
	timer         *time.Timer

	// The protectors, see host_guardians.go.
	buffs  [2][]int32    // the numbers of those that stand
	taken  map[int]bool  // the places that are in use
	places map[int32]int // the place of each, by its reactor
}

func (c *carnival) key() fieldKey { return fieldKey{c.where.world, c.where.channel, c.mapID, 0} }

func (c *carnival) secondsLeft(now time.Time) int32 {
	return int32(max(0, (c.ends.Sub(now)+time.Second/2)/time.Second))
}

func (c *carnival) recordQuest() int32 {
	if c.cpq1 {
		return script.QuestMonsterCarnival
	}
	return script.QuestMonsterCarnival2
}

type carnivalTeam struct {
	players   []int32
	leader    int32
	cp, total int32
	summons   int
	summoned  []int // how often each of the field's monsters was called
}

// carnivalPlayer is a player's part in a match.
type carnivalPlayer struct {
	match     *carnival
	team      int
	cp, total int32
}

const (
	carnivalMobs      = 0
	carnivalDebuffs   = 1
	carnivalGuardians = 2
)

// Why something could not be called (MONSTER_CARNIVAL_MESSAGE); 0 is that it could.
const (
	carnivalCalled        = 0
	carnivalTooPoor       = 1
	carnivalNoMoreMobs    = 2
	carnivalNoMoreGuards  = 3
	carnivalAlreadyCalled = 4
	carnivalUnknownError  = 5
)

// startCarnival is the constructor of MonsterCarnival.java. red and blue are the parties.
func (srv *Server) startCarnival(where channelKey, cpq1 bool, room int32, red, blue []partyMember) {
	game := cpqGames[cpq1]
	mapID := game.lobbyOf(room) + game.match
	m, err := srv.maps.Map(mapID)
	land := mapData(m)
	if err != nil || land == nil || land.Carnival == nil {
		srv.log.Error("no carnival map", "map", mapID, "error", err)
		return
	}
	now := srv.now()
	length := time.Duration(land.Carnival.TimeDefault)*time.Second - carnivalLead
	c := &carnival{cpq1: cpq1, where: where, mapID: mapID, room: room, rules: land.Carnival, land: land,
		names: map[int32]string{}, started: now, ends: now.Add(length)}
	var players [2][]*member
	for team, party := range [][]partyMember{red, blue} {
		players[team] = srv.partyHere(where, party)
		t := &c.teams[team]
		t.summoned = make([]int, len(land.Carnival.Mobs))
		_, leader, _ := srv.partyRoster(party[0].id)
		for _, p := range players[team] {
			t.players = append(t.players, p.id)
			c.names[p.id] = p.name
			if t.leader == 0 || p.id == leader {
				t.leader = p.id
			}
		}
	}

	// Each match has a fresh map, as Java's getDisposableMap.
	key := c.key()
	srv.mu.Lock()
	delete(srv.fields, key)
	srv.mu.Unlock()
	srv.loadField(key, m)
	srv.pq.mu.Lock()
	if srv.pq.rooms == nil {
		srv.pq.rooms = map[cpqRoom]bool{}
	}
	srv.pq.rooms[roomOf(where, cpq1, room)] = true
	srv.pq.mu.Unlock()
	srv.mu.Lock()
	if f := srv.fields[key]; f != nil {
		f.carnival = c
	}
	c.timer = srv.after(length, func() { srv.carnivalTimeUp(c) })
	srv.mu.Unlock()

	for team, on := range players {
		portal := []string{"red00", "blue00"}[team]
		for _, p := range on {
			srv.changeMember(p, func(n *npcTalk) {
				n.p.misc.carnival = &carnivalPlayer{match: c, team: team}
				n.p.misc2.team = team
				n.festival = 0
				if game := n.game(); game != nil {
					game.scripts.MatchTried(n.client.Player, c.recordQuest())
				}
				if err := n.s.forceChangeMap(c.mapID, 0, func(m *gamemap.Map) *gamemap.Portal { return m.PortalByName(portal) }); err != nil {
					panic(err)
				}
			})
		}
	}
}

// everyone returns the players of both teams, those in the revival room too.
func (srv *Server) carnivalPlayers(c *carnival, team ...int) []*member {
	var ids []int32
	srv.mu.Lock()
	for _, t := range team {
		ids = append(ids, c.teams[t].players...)
	}
	srv.mu.Unlock()
	return srv.onlineMembersByIDs(c.where.world, ids)
}

func (srv *Server) carnivalSend(c *carnival, w *packet.Writer) {
	for _, m := range srv.carnivalPlayers(c, 0, 1) {
		m.send(w)
	}
}

// handleCarnival is MonsterCarnivalHandler.java: something is called from the window.
func (s *session) handleCarnival(p *packet.Reader) {
	tab, num := int(p.ReadSignedByte()), int(p.ReadInt())
	me := s.player
	in, answer, cost := me.misc.carnival, carnivalUnknownError, int32(0)
	if in != nil && me.Char.HP > 0 && me.field() == in.match.key() {
		switch tab {
		case carnivalMobs:
			answer, cost = s.summonForTeam(in, num)
		case carnivalDebuffs:
			answer, cost = s.carnivalDebuff(in, num)
		case carnivalGuardians:
			answer, cost = s.summonProtector(in, num)
		}
	}
	if answer == carnivalCalled {
		s.gainCP(-cost)
		w := packet.NewOpcodeWriter(opcodes.Send_MONSTER_CARNIVAL_SUMMON)
		w.WriteByteInt(tab)
		w.WriteByteInt(num)
		w.WriteMapleString(me.Char.Name)
		s.toMap(w)
	} else {
		w := packet.NewOpcodeWriter(opcodes.Send_MONSTER_CARNIVAL_MESSAGE)
		w.WriteByteInt(answer)
		s.send(w)
	}
	s.send(chat.EnableActions())
}

// summonForTeam calls the monster at this place of the field's list to one of the team's
// places; from then on it comes back like the field's own. It returns the answer and what
// it costs. Port of MonsterCarnival.java summonMonster.
func (s *session) summonForTeam(in *carnivalPlayer, num int) (int, int32) {
	c := in.match
	if num < 0 || num >= len(c.rules.Mobs) {
		return carnivalUnknownError, 0
	}
	wanted := c.rules.Mobs[num]
	if in.cp < int32(wanted.Cost) {
		return carnivalTooPoor, 0
	}
	var places []gamemap.CarnivalSpawn
	for _, place := range c.rules.Spawns {
		if place.Team == -1 || place.Team == in.team {
			places = append(places, place)
		}
	}
	info, ok := s.srv.data.Mob(int32(wanted.ID))
	if !ok {
		s.log.Error("no such monster", "monster", wanted.ID)
		return carnivalUnknownError, 0
	}
	srv := s.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f, team := srv.fields[c.key()], &c.teams[in.team]
	if c.state != carnivalPlaying || f == nil {
		return carnivalUnknownError, 0
	}
	if team.summons >= c.rules.MaxMobs || len(places) == 0 {
		return carnivalNoMoreMobs, 0
	}
	place := places[srv.random(int32(len(places)))]
	at := packet.Point{X: int32(place.Pos.X), Y: int32(place.Pos.Y)}
	if below, ok := c.land.CalcPointBelow(place.Pos); ok {
		at = packet.Point{X: int32(below.X), Y: int32(below.Y) - 1}
	}
	now := srv.now()
	p := &spawnPoint{
		life: gamemap.LifeSpawn{ID: wanted.ID, Pos: place.Pos, Team: in.team, Foothold: floorOf(c.land, place.Pos, place.Foothold), MobTime: int(carnivalRespawn / time.Second)},
		info: info, at: at, next: now,
	}
	f.points = append(f.points, p)
	if mob := p.mob(now, f.interval); f.add(mob) {
		srv.showNewMob(f, mob)
	}
	team.summons++
	team.summoned[num]++
	return carnivalCalled, int32(wanted.Cost)
}

// floorOf is the foothold a monster stands on. Fields of the Monster Carnival name one
// elsewhere on the map for some of their monsters, even in the other team's half: those get
// the one that is under them. Port of server/maps/MapleMap.java floorOf.
func floorOf(m *gamemap.Map, at data.Point, named int) int {
	if m.Footholds == nil {
		return named
	}
	if f := m.Footholds.ByID(named); f == nil || (f.X1 <= at.X && at.X <= f.X2) {
		return named
	}
	if below := m.FindFootholdBelow(at); below != nil {
		return below.ID
	}
	return named
}

// gainCP gives a player and its team points, or takes them, while the match is on.
// Port of client/Character.java gainCP and MonsterCarnival.java gainCP.
func (s *session) gainCP(n int32) {
	in := s.player.misc.carnival
	if in == nil {
		return
	}
	s.srv.mu.Lock()
	if in.match.state != carnivalPlaying {
		s.srv.mu.Unlock()
		return
	}
	team := &in.match.teams[in.team]
	team.cp += n
	team.total += max(n, 0)
	of := packet.NewOpcodeWriter(opcodes.Send_MONSTER_CARNIVAL_PARTY_CP)
	of.WriteByteInt(in.team)
	of.WriteShort(int(team.cp))
	of.WriteShort(int(team.total))
	s.srv.mu.Unlock()

	in.cp += n
	in.total += max(n, 0)
	w := packet.NewOpcodeWriter(opcodes.Send_MONSTER_CARNIVAL_OBTAINED_CP)
	w.WriteShort(int(in.cp))
	w.WriteShort(int(in.total))
	s.send(w)
	s.srv.carnivalSend(in.match, of)
}

// carnivalTimeUp is MonsterCarnival.java timeUp.
func (srv *Server) carnivalTimeUp(c *carnival) {
	srv.mu.Lock()
	if c.state != carnivalPlaying {
		srv.mu.Unlock()
		return
	}
	red, blue := c.teams[0].total, c.teams[1].total
	goesOn := red == blue && !c.overtime
	if goesOn {
		c.overtime = true
		more := time.Duration(c.rules.TimeExpand) * time.Second
		c.ends = srv.now().Add(more)
		c.timer = srv.after(more, func() { srv.carnivalTimeUp(c) })
	}
	left := c.secondsLeft(srv.now())
	srv.mu.Unlock()
	switch {
	case goesOn:
		srv.carnivalSend(c, chat.ServerNotice(6, cpqExtendTime))
		srv.carnivalSend(c, clockShown(left))
	case red == blue:
		srv.endCarnival(c, carnivalDrawn, 1) // Java passes blue for a draw
	case red > blue:
		srv.endCarnival(c, carnivalWon, 0)
	default:
		srv.endCarnival(c, carnivalWon, 1)
	}
}

// endCarnival shows how a match ended and moves everyone out a little later. winner is the
// team that won, or that is left. Port of MonsterCarnival.java end.
func (srv *Server) endCarnival(c *carnival, result, winner int) {
	srv.mu.Lock()
	if c.state != carnivalPlaying {
		srv.mu.Unlock()
		return
	}
	c.state = carnivalEnded
	c.played = int32((srv.now().Sub(c.started) + time.Second/2) / time.Second)
	if c.timer != nil {
		c.timer.Stop()
	}
	c.timer = srv.after(carnivalFinish, func() { srv.carnivalMoveOut(c, result, winner) })
	var heard []func()
	if f := srv.fields[c.key()]; f != nil && f.carnival == c {
		f.points = nil // the respawn ends
		heard = srv.killAll(f, func(*mob) bool { return true })
	}
	srv.mu.Unlock()
	for _, hear := range heard {
		hear()
	}
	for team := range c.teams {
		for _, m := range srv.carnivalPlayers(c, team) {
			won := team == winner
			shown := result
			if result == carnivalWon && !won {
				shown = carnivalLost
			}
			m.session.later(func(p *Player) {
				p.session.dispelDebuffs()
				if result == carnivalWon {
					effect, sound := "quest/carnival/win", "MobCarnival/Win"
					if !won {
						effect, sound = "quest/carnival/lose", "MobCarnival/Lose"
					}
					p.session.send(carnivalEffect(carnivalEffectScreen, effect))
					p.session.send(carnivalEffect(carnivalEffectSound, sound))
				}
				w := packet.NewOpcodeWriter(opcodes.Send_MONSTER_CARNIVAL_RESULT)
				w.WriteByteInt(shown)
				p.session.send(w)
			})
		}
	}
}

// release takes a player out of its match. Port of MonsterCarnival.java release.
func (n *npcTalk) release() {
	n.p.misc.carnival = nil
	n.p.misc2.team = -1
	n.s.dispelDebuffs()
	n.s.srv.publish(n.p)
}

// carnivalOut takes a player out of the field: it gets up if it is dead, and goes.
func (n *npcTalk) carnivalOut(to int32) {
	if n.p.Char.HP <= 0 {
		n.UpdateHP(50)
	}
	if err := n.s.changeMap(to, portalByID(0)); err != nil {
		panic(err)
	}
}

// carnivalMoveOut is MonsterCarnival.java moveOut.
func (srv *Server) carnivalMoveOut(c *carnival, result, winner int) {
	for team := range c.teams {
		srv.mu.Lock()
		total, played := c.teams[team].total, c.played
		srv.mu.Unlock()
		game := cpqGames[c.cpq1]
		won, record := result == carnivalWon && team == winner, "lose"
		to := c.mapID + 3*game.result
		switch {
		case result == carnivalAbandoned:
			to, record = int32(c.land.ForcedReturnMap), ""
		case result == carnivalDrawn:
			record = "draw"
		case won:
			to, record = c.mapID+2*game.result, "vic"
		}
		for _, m := range srv.carnivalPlayers(c, team) {
			srv.changeMember(m, func(n *npcTalk) {
				if in := n.p.misc.carnival; in == nil || in.match != c {
					return
				}
				n.release()
				n.festival, n.played = total, played
				if game := n.game(); record != "" && game != nil {
					game.scripts.MatchEnded(n.client.Player, c.recordQuest(), record)
				}
				n.carnivalOut(to)
			})
		}
	}
	srv.closeCarnival(c)
}

// closeCarnival is MonsterCarnival.java close.
func (srv *Server) closeCarnival(c *carnival) {
	srv.mu.Lock()
	if c.state == carnivalOver {
		srv.mu.Unlock()
		return
	}
	c.state = carnivalOver
	if c.timer != nil {
		c.timer.Stop()
	}
	c.teams[0].players, c.teams[1].players = nil, nil
	if f := srv.fields[c.key()]; f != nil && f.carnival == c {
		f.carnival, f.points = nil, nil
	}
	srv.mu.Unlock()
	srv.pq.mu.Lock()
	delete(srv.pq.rooms, roomOf(c.where, c.cpq1, c.room))
	srv.pq.mu.Unlock()
}

// carnivalLeave takes the session's player out of a match that it leaves: its party, the
// game, or the field's maps. moveOut also warps it out. Port of MonsterCarnival.java leave.
func (s *session) carnivalLeave(c *carnival, moveOut bool) {
	srv, id := s.srv, s.player.Char.ID
	srv.mu.Lock()
	team := slices.IndexFunc(c.teams[:], func(t carnivalTeam) bool { return slices.Contains(t.players, id) })
	if c.state == carnivalOver || team < 0 {
		srv.mu.Unlock()
		return
	}
	t := &c.teams[team]
	t.players = slices.DeleteFunc(t.players, func(o int32) bool { return o == id })
	newLeader := int32(0)
	if t.leader == id && len(t.players) > 0 {
		newLeader, t.leader = t.players[0], t.players[0]
	}
	teamGone := len(t.players) == 0 && c.state == carnivalPlaying
	everyoneGone := len(c.teams[0].players) == 0 && len(c.teams[1].players) == 0
	early := srv.now().Sub(c.started) < carnivalTooEarly
	srv.mu.Unlock()

	n := s.npcTalk()
	if game := n.game(); game != nil {
		game.scripts.MatchEnded(n.client.Player, c.recordQuest(), "gvup")
	}
	n.release()
	if moveOut {
		n.carnivalOut(int32(c.land.ForcedReturnMap))
	}

	w := packet.NewOpcodeWriter(opcodes.Send_MONSTER_CARNIVAL_LEAVE)
	kind, name := 7, c.names[id]
	if newLeader != 0 {
		kind, name = 6, c.names[newLeader]
	}
	w.WriteByteInt(kind)
	w.WriteByteInt(team)
	w.WriteMapleString(name)
	srv.carnivalSend(c, w)
	switch {
	case everyoneGone:
		srv.closeCarnival(c)
	case teamGone:
		result := carnivalWon
		if early {
			result = carnivalAbandoned
		}
		srv.endCarnival(c, result, 1-team)
	}
}
