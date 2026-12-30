package channel

import (
	"fmt"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/data"
)

// What the fights need of monsters, of their skills and of the players' skills.

// Elements. Port of server/life/Element.java getFromChar.
const elemNeutral, elemFire, elemIce, elemPoison, elemHoly = 'P', 'F', 'I', 'S', 'H'

// How an element fares against a monster. Port of server/life/ElementalEffectiveness.java.
const (
	effectNormal = iota
	effectImmune
	effectStrong
	effectWeak
	effectNeutral
)

// MobSkill is a level of a monster's skill. Port of server/life/MobSkill.java as
// server/life/MobSkillFactory.java loads it.
type MobSkill struct {
	ID, Level int32
	Animation time.Duration // the monster's, before the skill takes effect

	MPCon, SpawnEffect, HP int32
	X, Y, Count, Limit     int32
	Duration, Cooltime     time.Duration
	Happens                bool // Java divides prop by 100 as a whole number
	Box                    bool // it reaches all in LT to RB around the monster
	LT, RB                 data.Point
	Summons                []int32
}

// MobHit is what one of a monster's attacks does besides damage.
// Port of server/life/MobAttackInfo.java.
type MobHit struct {
	Deadly bool
	MPBurn int32
	Skill  *MobSkill // the disease it gives, nil for none
}

// Port of server/life/MobSkillFactory.java loadMobSkill.
func (a *Assets) mobSkillLevel(id, level int32) (*MobSkill, bool) {
	root := a.read(a.skill, "MobSkill.img")
	if root == nil {
		return nil, false
	}
	n := root.ChildByPath(fmt.Sprintf("%d/level/%d", id, level))
	if n == nil {
		return nil, false
	}
	get := func(name string, def int) int32 { return int32(data.GetIntPathDefault(name, n, def)) }
	k := &MobSkill{
		ID: id, Level: level, MPCon: get("mpCon", 0), SpawnEffect: get("summonEffect", 0), HP: get("hp", 100),
		X: get("x", 1), Y: get("y", 1), Count: get("count", 1), Limit: get("limit", 0),
		Duration: time.Duration(get("time", 0)) * time.Second, Cooltime: time.Duration(get("interval", 0)) * time.Second,
		Happens: get("prop", 100)/100 >= 1,
	}
	for i := 0; ; i++ {
		c := n.Child(strconv.Itoa(i))
		if c == nil {
			break
		}
		k.Summons = append(k.Summons, int32(data.GetIntConvert(c, 0)))
	}
	if lt, rb := n.Child("lt"), n.Child("rb"); lt != nil && rb != nil {
		k.Box, k.LT, k.RB = true, data.GetPoint(lt), data.GetPoint(rb)
	}
	return k, true
}

// mobCombat reads what of a monster's data only fights need.
// Port of the parts of server/life/LifeFactory.java getMonsterStats for removeAfter,
// selfDestruction, elemAttr, skill and ban, and of server/life/MobAttackInfoFactory.java.
func (a *Assets) mobCombat(root *data.Node, m *MobInfo) {
	n := root.Child("info")
	m.RemoveAfter = int32(data.GetIntConvertPath("removeAfter", n, 0))
	if sd := n.Child("selfDestruction"); sd != nil {
		m.HasSelfDestruct = true
		m.SelfDestructAfter = int32(data.GetIntConvertPath("removeAfter", sd, -1))
	}
	elements := data.GetStringPathDefault("elemAttr", n, "")
	for i := 0; i+1 < len(elements); i += 2 {
		if m.Elements == nil {
			m.Elements = map[byte]int{}
		}
		m.Elements[upper(elements[i])] = int(elements[i+1] - '0')
	}
	if list := n.Child("skill"); list != nil {
		seen := map[[2]int32]bool{}
		for i := 0; ; i++ {
			c := list.Child(strconv.Itoa(i))
			if c == nil {
				break
			}
			id, level := int32(data.GetIntConvertPath("skill", c, 0)), int32(data.GetIntConvertPath("level", c, 0))
			k, ok := a.mobSkillLevel(id, level)
			if !ok {
				a.log.Error("no such monster skill", "skill", id, "level", level)
				continue
			}
			if seen[[2]int32{id, level}] {
				continue // Java keeps a set
			}
			seen[[2]int32{id, level}] = true
			k.Animation = animationOf(root.Child("skill" + strconv.Itoa(i+1)))
			m.Skills = append(m.Skills, k)
		}
	}
	for i := 1; ; i++ {
		attack := root.Child("attack" + strconv.Itoa(i))
		if attack == nil {
			break
		}
		var hit MobHit
		if info := attack.Child("info"); info != nil {
			hit.Deadly = info.Child("deadlyAttack") != nil
			hit.MPBurn = int32(data.GetIntConvertPath("mpBurn", info, 0))
			id, level := int32(data.GetIntConvertPath("disease", info, 0)), int32(data.GetIntConvertPath("level", info, 0))
			if id != 0 {
				hit.Skill, _ = a.mobSkillLevel(id, level)
			}
		}
		m.Hits = append(m.Hits, hit)
	}
}

func upper(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - 'a' + 'A'
	}
	return c
}

// animationOf adds up the delays of the frames of an animation.
func animationOf(n *data.Node) (total time.Duration) {
	if n == nil {
		return 0
	}
	for _, frame := range n.Children() {
		total += time.Duration(data.GetIntConvertPath("delay", frame, 0)) * time.Millisecond
	}
	return total
}
