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
// This is only what goes on in one. Nothing starts a carnival yet, as that takes parties
// and the scripts of its lobby: whatever does has to give each player a carnivalPlayer.
// Neither are there debuffs, which the second tab gives, nor guardians, which are reactors.
//
// Port of server/partyquest/MonsterCarnival.java and
// net/server/channel/handlers/MonsterCarnivalHandler.java.

// carnival is what a match's players share. Server.mu guards it.
type carnival struct {
	teams [2]carnivalTeam // red and blue
}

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
	case carnivalDebuffs, carnivalGuardians:
		refuse(carnivalNoRoom)
		return
	default:
		return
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
	at := places[team.summoned%len(places)] // each in turn; Java means to do that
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

// gainCP gives a player and its team points, or takes them.
// Port of client/Character.java gainCP.
func (s *session) gainCP(n int32) {
	in := s.player.misc.carnival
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
