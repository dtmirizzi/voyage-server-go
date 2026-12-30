package channel

import (
	"math/rand/v2"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Mists: the poison, smoke screen and recovery aura that players leave, and the poison of
// monsters. Port of server/maps/Mist.java and of spawnMist in server/maps/MapleMap.java.

// The kinds of mists, as the client knows them.
const (
	mistMob      = 0
	mistPoison   = 1
	mistSmoke    = 2
	mistRecovery = 4

	mistSkillDelay = 8
	mistPulses     = 2500 * time.Millisecond
	mistFirstPulse = 2 * time.Second
)

type mist struct {
	oid, kind, owner, skill, level int32
	box                            area
}

var mistSkills = map[int32]int32{
	2111003: mistPoison, 12111005: mistPoison, 14111006: mistPoison,
	4221006: mistSmoke, 22161003: mistRecovery,
}

func isMist(skill int32) bool { _, ok := mistSkills[skill]; return ok }

// Port of tools/PacketCreator.java spawnMist.
func spawnMist(m *mist) *packet.Writer {
	w := ints(opcodes.Send_SPAWN_MIST, m.oid, m.kind, m.owner, m.skill)
	w.WriteByteInt(int(m.level))
	delay := mistSkillDelay
	if m.kind == mistMob {
		delay = 0
	}
	w.WriteShort(delay)
	for _, v := range []int32{m.box.x1, m.box.y1, m.box.x2, m.box.y2, 0} {
		w.WriteInt(v)
	}
	return w
}

// Port of tools/PacketCreator.java removeMist.
func removeMist(oid int32) *packet.Writer { return ints(opcodes.Send_REMOVE_MIST, oid) }

// castMist leaves the mist of a skill where the caster is, or where a Poison Bomb fell.
func (s *session) castMist(skill, level int32, sp spell, at *packet.Point) {
	me := s.player
	if !sp.area {
		return
	}
	from := me.Position
	if skill == 14111006 {
		if at == nil {
			return
		}
		from = *at
	}
	poison, poisons := s.mistPoisonOf(skill, sp.length)
	key := me.field()
	m := &mist{kind: mistSkills[skill], owner: me.Char.ID, skill: skill, level: level,
		box: boundingBox(from, me.Stance%2 != 0, sp.lt, sp.rb)}
	srv := s.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f := srv.fields[key]
	if f == nil {
		return
	}
	srv.putMist(f, m, sp.length)
	if m.kind == mistPoison && poisons {
		s.pulsePoison(f, m, poison, giver{p: me, job: me.Char.Job}, mistFirstPulse)
	}
	if m.kind == mistRecovery {
		s.pulseRecovery(f, m, sp, mistFirstPulse)
	}
}

// putMist lays a mist on a field for a while. srv.mu must be held.
func (srv *Server) putMist(f *field, m *mist, lasts time.Duration) {
	f.lastID++
	m.oid = f.lastID
	f.mists = append(f.mists, m)
	srv.toField(f, spawnMist(m))
	srv.after(lasts, func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if i := slices.Index(f.mists, m); i >= 0 {
			f.mists = slices.Delete(f.mists, i, i+1)
			srv.toField(f, removeMist(m.oid))
		}
	})
}

// mobMist leaves the poison of a monster around it. Port of spawnMonsterMist in
// server/life/MobSkill.java. The client does what the mist does to players.
func (srv *Server) mobMist(f *field, m *mob, k *MobSkill) {
	if !k.Box {
		return
	}
	srv.putMist(f, &mist{kind: mistMob, owner: m.id, skill: k.ID, level: k.Level,
		box: boundingBox(packet.Point{X: m.at.X, Y: m.at.Y}, true, k.LT, k.RB)},
		time.Duration(k.X)*100*time.Millisecond)
}

// pulseRecovery gives the party MP while a recovery aura lies there. As in Java only those
// who have the skill get any, by their own level of it.
func (s *session) pulseRecovery(f *field, m *mist, sp spell, in time.Duration) {
	srv := s.srv
	srv.after(in, func() {
		party := srv.party(m.owner)
		srv.mu.Lock()
		if !slices.Contains(f.mists, m) {
			srv.mu.Unlock()
			return
		}
		for _, o := range srv.players {
			if v := o.now.Load(); (o.id == m.owner || slices.Contains(party, o.id)) && m.box.holds(v.position) &&
				v.mapID == f.key.mapID && o.world == f.key.world && o.channel == f.key.channel && v.instance == f.key.instance &&
				(sp.prop >= 1 || rand.Float64() < sp.prop) {
				o.session.later(func(p *Player) {
					if x := p.session.skillEffect(m.skill).X; x != 0 && p.Char.HP > 0 {
						p.session.changePools(0, x*p.Char.MP/100)
					}
				})
			}
		}
		srv.mu.Unlock()
		s.pulseRecovery(f, m, sp, mistPulses)
	})
}

// showMists shows who enters a map the mists on it. srv.mu must be held.
func (srv *Server) showMists(p *Player) {
	if f := srv.fields[p.field()]; f != nil {
		for _, m := range f.mists {
			p.send(spawnMist(m))
		}
	}
}
