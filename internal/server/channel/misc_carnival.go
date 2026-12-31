package channel

import (
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The Monster Carnival: two teams earn points (CP) by killing monsters, and spend them on
// monsters for the other side.
//
// This is what goes on in one, see host_carnival.go for how one starts and ends, and
// carnivaldebuffs.go for the second tab.
//
// Port of server/partyquest/MonsterCarnival.java and
// net/server/channel/handlers/MonsterCarnivalHandler.java.

// carnival is what a match's players share. Server.mu guards it.
type carnival struct {
	teams [2]carnivalTeam // red and blue

	// Of a match that a challenge started, see host_carnival.go.
	cpq2    bool
	where   channelKey
	mapID   int32
	room    int32
	rules   *gamemap.Carnival
	members [2][]int32 // as they were at the start
	ends    time.Time
	timeup  [2]int32 // the total points, 10 seconds before the end
	timers  []*time.Timer
	over    bool

	// The guardians, see host_guardians.go.
	// Java's takenSpawns: the place of the first monster that was summoned.
	firstSpawn *data.Point

	buffs [2][]int32   // the numbers of the guardians that stand
	taken map[int]bool // the places that a guardian has had
}

func (c *carnival) key() fieldKey { return fieldKey{c.where.world, c.where.channel, c.mapID, 0} }

type carnivalTeam struct {
	cp, total int32
	summoned  int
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

	// The answers when nothing is bought.
	carnivalTooPoor = 1
	carnivalLimit   = 2
	carnivalNoRoom  = 3
)

// handleCarnival buys something with a player's points.
func (s *session) handleCarnival(p *packet.Reader) {
	tab, n := int(p.ReadSignedByte()), int(p.ReadSignedByte())
	refuse := func(why int) {
		w := packet.NewOpcodeWriter(opcodes.Send_MONSTER_CARNIVAL_MESSAGE)
		w.WriteByteInt(why)
		s.send(w)
		s.send(chat.EnableActions())
	}
	me := s.player
	in, m := me.misc.carnival, mapData(me.Map)
	if in == nil || m == nil || m.Carnival == nil { // Java has them have no points
		refuse(carnivalTooPoor)
		return
	}
	switch tab {
	case carnivalMobs:
		if n < 0 || n >= len(m.Carnival.Mobs) || in.cp < int32(m.Carnival.Mobs[n].Cost) {
			refuse(carnivalTooPoor)
			return
		}
		wanted := m.Carnival.Mobs[n]
		if !s.summonForTeam(in, m, wanted) {
			refuse(carnivalLimit)
			return
		}
		s.send(chat.EnableActions())
		s.gainCP(-int32(wanted.Cost))
	case carnivalDebuffs:
		cost, ok := s.carnivalDebuff(in, m, n, refuse)
		if !ok {
			return
		}
		s.gainCP(-cost)
	case carnivalGuardians:
		var kind guardianKind
		known := false
		if d, ok := s.srv.data.(guardianData); ok {
			kind, known = d.guardian(int32(n))
		}
		if !known || in.cp < kind.cost {
			refuse(carnivalTooPoor)
			return
		}
		if in.match.rules != nil {
			s.srv.mu.Lock()
			f := s.srv.fields[me.field()]
			room := f != nil && in.match.hasGuardianRoom(f, in.team)
			s.srv.mu.Unlock()
			if !room {
				refuse(carnivalLimit)
				return
			}
		}
		switch s.spawnGuardian(in.match, in.team, int32(n), kind) {
		case guardianStands:
			refuse(carnivalGuardianThere)
			return
		case guardianSpawned:
		default:
			refuse(carnivalNoRoom)
			return
		}
		s.gainCP(-kind.cost) // Java does not free the client here
	default: // Java tells of it all the same
		s.gainCP(0)
	}
	w := packet.NewOpcodeWriter(opcodes.Send_MONSTER_CARNIVAL_SUMMON)
	w.WriteByteInt(tab)
	w.WriteByteInt(n)
	w.WriteMapleString(me.Char.Name)
	s.toMap(w)
}

// summonForTeam adds a place where a monster comes, and comes back, on the team's side. It
// reports false if the team has all it may have.
// Port of server/maps/MapleMap.java getRandomSP and addMonsterSpawn.
func (s *session) summonForTeam(in *carnivalPlayer, m *gamemap.Map, wanted gamemap.CarnivalMob) bool {
	info, ok := s.srv.data.Mob(int32(wanted.ID))
	if !ok {
		s.log.Error("no such monster", "monster", wanted.ID)
		return false
	}
	var places []data.Point
	for _, life := range m.MobSpawns {
		if life.Team == in.team || m.Carnival.Shared {
			places = append(places, life.Pos)
		}
	}
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	f, team := s.srv.fields[s.player.field()], &in.match.teams[in.team]
	if f == nil || len(places) == 0 || team.summoned >= m.Carnival.MaxMobs {
		return false
	}
	at, ok := in.match.spawnPlace(places)
	if !ok {
		return false // Java fails here
	}
	team.summoned++
	where := packet.Point{X: int32(at.X), Y: int32(at.Y)}
	if below, ok := m.CalcPointBelow(at); ok {
		where = packet.Point{X: int32(below.X), Y: int32(below.Y) - 1}
	}
	now := s.srv.now()
	p := &spawnPoint{
		life: gamemap.LifeSpawn{ID: wanted.ID, Pos: at, Team: in.team, MobTime: int(carnivalRespawn / time.Second)},
		info: info, at: where, next: now,
	}
	f.points = append(f.points, p)
	if mob := p.mob(now, f.interval); f.add(mob) {
		s.srv.showNewMob(f, mob)
	}
	return true
}

const carnivalRespawn = time.Second

// spawnPlace picks where a summoned monster comes, of the team's places. The first of a
// match comes to the first of them. Java notes that one place only, so each later monster
// comes to the first of them that is another. Server.mu must be held.
// Port of server/maps/MapleMap.java getRandomSP.
func (c *carnival) spawnPlace(places []data.Point) (data.Point, bool) {
	if c.firstSpawn == nil {
		first := places[0]
		c.firstSpawn = &first
		return first, true
	}
	for _, p := range places {
		if p != *c.firstSpawn {
			return p, true
		}
	}
	return data.Point{}, false
}

// gainCP gives a player and its team points, or takes them.
// Port of client/Character.java gainCP.
func (s *session) gainCP(n int32) {
	in := s.player.misc.carnival
	if in == nil {
		return // the match is over
	}
	in.cp += n
	in.total = max(in.total+max(n, 0), in.cp)
	w := packet.NewOpcodeWriter(opcodes.Send_MONSTER_CARNIVAL_OBTAINED_CP)
	w.WriteShort(int(in.cp))
	w.WriteShort(int(in.total))
	s.send(w)

	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	team := &in.match.teams[in.team]
	team.cp += n
	team.total += max(n, 0)
	w = packet.NewOpcodeWriter(opcodes.Send_MONSTER_CARNIVAL_PARTY_CP)
	w.WriteByteInt(in.team)
	w.WriteShort(int(team.cp))
	w.WriteShort(int(team.total))
	s.srv.onMap(s.player, func(o *member, _ *view) { o.send(w) })
}
