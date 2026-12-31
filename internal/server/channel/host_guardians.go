package channel

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The guardians of the Monster Carnival: reactors that make the monsters of a team stronger
// while they stand. Port of spawnGuardian and buffMonsters in server/maps/MapleMap.java, of
// server/partyquest/CarnivalFactory.java and GuardianSpawnPoint.java, and of dispelAllMonsters
// in scripting/reactor/ReactorActionManager.java.

var _ script.GuardianReactor = (*reactorScript)(nil)

// guardianKind is a guardian of Skill/MCGuardian.img.
type guardianKind struct {
	cost, skill, level int32
}

// guardianData is a GameData that knows the guardians.
type guardianData interface {
	guardian(num int32) (guardianKind, bool)
}

func (n *NPCs) guardian(num int32) (guardianKind, bool) {
	if d, ok := n.GameData.(guardianData); ok {
		return d.guardian(num)
	}
	return guardianKind{}, false
}

func (a *Assets) guardian(num int32) (guardianKind, bool) {
	root := a.read(a.skill, "MCGuardian.img")
	if root == nil {
		return guardianKind{}, false
	}
	n := root.Child(strconv.Itoa(int(num)))
	if n == nil {
		return guardianKind{}, false
	}
	return guardianKind{
		cost:  int32(data.GetIntConvertPath("spendCP", n, 0)),
		skill: int32(data.GetIntConvertPath("mobSkillID", n, 0)),
		level: int32(data.GetIntConvertPath("level", n, 0)),
	}, true
}

// summonProtector sets up a protector: it strengthens its team's monsters until the other
// team breaks it. It returns the answer and what it costs. Port of MonsterCarnival.java
// summonProtector and of spawnGuardian in server/maps/MapleMap.java.
func (s *session) summonProtector(in *carnivalPlayer, num int) (int, int32) {
	srv, c := s.srv, in.match
	var kind guardianKind
	known := false
	if d, ok := srv.data.(guardianData); ok {
		kind, known = d.guardian(int32(num))
	}
	info := (*reactorInfo)(nil)
	if d, ok := srv.data.(reactorData); ok {
		info = d.reactor(int32(reactorGuardianRed + in.team))
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f, team := srv.fields[c.key()], in.team
	switch {
	case c.state != carnivalPlaying || !known || f == nil || info == nil:
		return carnivalUnknownError, 0
	case in.cp < kind.cost:
		return carnivalTooPoor, 0
	case srv.hasGuardian(c.buffs[team], kind): // Java compares what they do
		return carnivalAlreadyCalled, 0
	}
	var free []int
	for i, g := range c.rules.Guardians {
		if !c.taken[i] && (g.Team == -1 || g.Team == team) {
			free = append(free, i)
		}
	}
	if len(c.buffs[team]) >= c.rules.MaxReactors || len(free) == 0 {
		return carnivalNoMoreGuards, 0
	}
	spot := free[srv.random(int32(len(free)))]
	if c.taken == nil {
		c.taken, c.places = map[int]bool{}, map[int32]int{}
	}
	c.taken[spot] = true
	at := c.rules.Guardians[spot].Pos
	f.lastID++
	r := &reactor{
		oid: f.lastID, id: int32(reactorGuardianRed + team), info: info, name: fmt.Sprintf("%d%d", team, num),
		at: packet.Point{X: int32(at.X), Y: int32(at.Y)}, hungry: true,
	}
	c.places[r.oid] = spot
	f.reactors = append(f.reactors, r)
	srv.toField(f, reactorShown(r))
	c.buffs[team] = append(c.buffs[team], int32(num))
	for _, m := range f.mobs {
		if m.team == team {
			srv.buffMob(f, m, kind)
		}
	}
	// Java hits it at once, which takes it out of the state in which it appears.
	srv.advance(f, r, blow{})
	return carnivalCalled, kind.cost
}

// hasGuardian reports whether one of these guardians does what kind does.
func (srv *Server) hasGuardian(nums []int32, kind guardianKind) bool {
	d, ok := srv.data.(guardianData)
	return ok && slices.ContainsFunc(nums, func(n int32) bool {
		other, known := d.guardian(n)
		return known && other == kind
	})
}

// buffNewMob gives a monster that appears in a match what its team's guardians give.
// srv.mu must be held.
func (srv *Server) buffNewMob(f *field, m *mob) {
	c := f.carnival
	if c == nil || m.team < 0 || m.team > 1 || !isCPQMap(f.key.mapID) {
		return
	}
	d, ok := srv.data.(guardianData)
	if !ok {
		return
	}
	for _, num := range c.buffs[m.team] {
		if kind, ok := d.guardian(num); ok {
			srv.buffMob(f, m, kind)
		}
	}
}

// buffMob applies a guardian's skill to a monster. srv.mu must be held.
func (srv *Server) buffMob(f *field, m *mob, kind guardianKind) {
	d, ok := srv.data.(mobSkillData)
	if !ok {
		return
	}
	info, ok := d.mobSkill(kind.skill, kind.level)
	bit := mobSkillStatus[kind.skill]
	if !ok || bit == 0 || !info.happens {
		return
	}
	// One immunity keeps the other off.
	other := map[int32]int32{statusWeaponImmunity: statusMagicImmunity, statusMagicImmunity: statusWeaponImmunity}[bit]
	if other != 0 && m.hasStatus(other) {
		return
	}
	srv.giveMobStatus(f, m, mobStatus{bit: bit, x: info.x, skill: kind.skill, level: kind.level, gen: new(int)}, info.duration)
}

func (m *mob) hasStatus(bit int32) bool {
	return slices.ContainsFunc(m.statuses, func(s mobStatus) bool { return s.bit == bit })
}

// DispelAllMonsters is ReactorActionManager.java dispelAllMonsters.
func (x *reactorScript) DispelAllMonsters(num, team int32) {
	srv := x.s.srv
	d, ok := srv.data.(guardianData)
	if !ok || team < 0 || team > 1 {
		return
	}
	kind, known := d.guardian(num)
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if known {
		for _, m := range x.f.mobs {
			if m.team != int(team) {
				continue
			}
			m.statuses = slices.DeleteFunc(m.statuses, func(s mobStatus) bool {
				if s.skill != kind.skill { // any level of it
					return false
				}
				srv.toField(x.f, mobStatusGone(m.oid, s.bit))
				return true
			})
		}
	}
	if c := x.f.carnival; c != nil {
		c.buffs[team] = slices.DeleteFunc(c.buffs[team], func(n int32) bool { return n == num })
		if spot, ok := c.places[x.r.oid]; ok { // protectorBroken: its place is free again
			delete(c.taken, spot)
			delete(c.places, x.r.oid)
		}
	}
}

// carnivalEffect is tools/PacketCreator.java showEffect and playSound.
func carnivalEffect(kind int, path string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FIELD_EFFECT)
	w.WriteByteInt(kind)
	w.WriteMapleString(path)
	return w
}

const carnivalEffectScreen, carnivalEffectSound = 3, 4
