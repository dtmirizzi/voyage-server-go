package channel

import (
	"math/rand/v2"
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/data"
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
		if o := read(c); o.all == k.all && o.skill != 0 { // the random ones pick from the others
			alike = append(alike, o)
		}
	}
	return alike[rand.IntN(len(alike))], true
}

// carnivalDebuff buys a debuff for the other team. It returns the answer and what it
// costs. Port of MonsterCarnival.java useSkill.
func (s *session) carnivalDebuff(in *carnivalPlayer, n int) (int, int32) {
	c := in.match
	if n < 0 || n >= len(c.rules.Skills) {
		return carnivalUnknownError, 0
	}
	d, has := s.srv.data.(carnivalSkills)
	if !has {
		return carnivalUnknownError, 0
	}
	id := int32(c.rules.Skills[n])
	k, known := d.carnivalSkill(id)
	s.srv.mu.Lock()
	playing := c.state == carnivalPlaying
	s.srv.mu.Unlock()
	if !known || !playing {
		return carnivalUnknownError, 0
	}
	if in.cp < k.cost {
		return carnivalTooPoor, 0
	}
	// Darkness, Weakness, Poison and Slow miss one time in five.
	sick, _ := diseaseOfSkill(k.skill)
	fails := sick == diseaseDarkness || sick == diseaseWeaken || sick == diseasePoison || sick == diseaseSlow
	if !fails || rand.IntN(100) < carnivalSkillChance {
		s.castOnOpponents(in, k)
	}
	// The handler asks for the skill again for its cost, which for a random one is another.
	k, _ = d.carnivalSkill(id)
	return carnivalCalled, k.cost
}

// castOnOpponents casts a skill on one of the other team, or all of it: those alive in the
// field. Port of MonsterCarnival.java castOnOpponents.
func (s *session) castOnOpponents(in *carnivalPlayer, k carnivalSkill) {
	c := in.match
	sick, has := diseaseOfSkill(k.skill)
	var skill *MobSkill
	if book, ok := s.srv.data.(mobSkillBook); ok && has {
		skill, _ = book.mobSkillLevel(k.skill, k.level)
		if skill == nil {
			return // Java fails here
		}
	}
	var targets []*member
	for _, o := range s.srv.carnivalPlayers(c, 1-in.team) {
		if at := o.now.Load(); at.mapID == c.mapID && o.hp.Load()>>32 != 0 {
			targets = append(targets, o)
		}
	}
	if len(targets) == 0 {
		return
	}
	if !k.all {
		targets = targets[rand.IntN(len(targets)):][:1]
	}
	for _, o := range targets {
		o.session.later(func(p *Player) {
			if p.Char.HP <= 0 {
				return
			}
			if has {
				p.session.giveDebuff(sick, skill)
			} else {
				p.session.dispelSkillBuffs()
			}
		})
	}
}
