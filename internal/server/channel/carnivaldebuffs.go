package channel

import (
	"math/rand/v2"
	"slices"
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
)

// The debuffs that the second tab of the Monster Carnival gives the other team.
// Port of server/partyquest/CarnivalFactory.java and of the debuff tab of
// net/server/channel/handlers/MonsterCarnivalHandler.java.

// carnivalSkill is a skill of Skill/MCSkill.img.
type carnivalSkill struct {
	cost, skill, level int32
	all                bool // on the whole team
}

// carnivalSkills is a GameData that knows them.
type carnivalSkills interface {
	carnivalSkill(id int32) (carnivalSkill, bool)
}

func (n *NPCs) carnivalSkill(id int32) (carnivalSkill, bool) {
	if d, ok := n.GameData.(carnivalSkills); ok {
		return d.carnivalSkill(id)
	}
	return carnivalSkill{}, false
}

// carnivalSkill returns a skill. One without a monster skill stands for a random one that
// reaches as many.
func (a *Assets) carnivalSkill(id int32) (carnivalSkill, bool) {
	root := a.read(a.skill, "MCSkill.img")
	if root == nil {
		return carnivalSkill{}, false
	}
	read := func(n *data.Node) carnivalSkill {
		return carnivalSkill{
			cost:  int32(data.GetIntConvertPath("spendCP", n, 0)),
			skill: int32(data.GetIntConvertPath("mobSkillID", n, 0)),
			level: int32(data.GetIntConvertPath("level", n, 0)),
			all:   data.GetIntConvertPath("target", n, 1) > 1,
		}
	}
	n := root.Child(strconv.Itoa(int(id)))
	if n == nil {
		return carnivalSkill{}, false
	}
	k := read(n)
	if k.skill != 0 {
		return k, true
	}
	var alike []carnivalSkill
	for _, c := range root.Children() {
		if o := read(c); o.all == k.all {
			alike = append(alike, o)
		}
	}
	return alike[rand.IntN(len(alike))], true
}

// carnivalDebuff buys a debuff for the other team. It returns what it costs, and whether it
// was bought.
func (s *session) carnivalDebuff(in *carnivalPlayer, m *gamemap.Map, n int, refuse func(int)) (cost int32, ok bool) {
	me := s.player
	if n < 0 || n >= len(m.Carnival.Skills) {
		s.tell(chat.NoticePinkText, "An unexpected error has occurred.")
		s.send(chat.EnableActions())
		return 0, false
	}
	var k carnivalSkill
	known := false
	if d, has := s.srv.data.(carnivalSkills); has {
		k, known = d.carnivalSkill(int32(m.Carnival.Skills[n]))
	}
	if !known || in.cp < k.cost {
		refuse(carnivalTooPoor)
		return 0, false
	}
	var skill *MobSkill
	if d, has := s.srv.data.(mobSkillBook); has && k.skill != 0 {
		skill, _ = d.mobSkillLevel(k.skill, k.level)
	}
	d, sick := diseaseOfSkill(k.skill)
	if k.skill == 0 || sick && skill == nil {
		return 0, false // Java fails here
	}
	enemies := s.srv.onlineMembersByIDs(me.world, in.match.members[1-in.team])
	give := func(o *member) {
		o.session.later(func(p *Player) {
			if sick {
				p.session.giveDebuff(d, skill)
			} else {
				p.session.dispelSkillBuffs()
			}
		})
	}
	if k.all {
		if !sick {
			return 0, false // Java fails here too
		}
		// Darkness, Weakness, Poison and Slow miss one time in five.
		hit := 0
		if d == diseaseDarkness || d == diseaseWeaken || d == diseasePoison || d == diseaseSlow {
			hit = rand.IntN(100)
		}
		if hit <= 80 {
			for _, o := range enemies {
				give(o)
			}
		}
	} else if len(enemies) > 0 {
		o := enemies[rand.IntN(max(len(enemies)-1, 1))] // never the last, as Java picks
		if slices.Contains(in.match.members[1-in.team], o.id) {
			// Java looks for the one picked on the buyer's own map.
			if at := o.now.Load(); at.mapID == me.Map.ID() && isCPQMap(at.mapID) {
				give(o)
			}
		}
	}
	s.send(chat.EnableActions())
	return k.cost, true
}
