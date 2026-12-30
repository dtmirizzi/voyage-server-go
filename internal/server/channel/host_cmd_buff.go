package channel

import (
	"fmt"
	"math"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The skills that commands put on players. Port of what server/StatEffect.java applyTo
// and applyBuff do for them.

// Port of constants/skills.
const (
	skillGMHide         = 9001004
	skillSuperGMHeal    = 9101000
	skillSuperGMHaste   = 9101001
	skillSuperGMSymbol  = 9101002
	skillSuperGMBless   = 9101003
	skillSuperGMHide    = 9101004
	skillSuperGMRevive  = 9101005
	skillSuperGMBody    = 9101008
	skillBishopRevive   = 2321006
	skillPriestDispel   = 2311001
	effectSkillAffected = 2
)

// skillAreas is a GameData that says where a level of a skill reaches.
type skillAreas interface {
	// SkillArea returns the corners that the skill's data has, seen from a caster who
	// faces left.
	SkillArea(id, level int32) (lt, rb data.Point, ok bool)
}

// SkillArea reads lt and rb of a level of a skill.
func (a *Assets) SkillArea(id, level int32) (lt, rb data.Point, ok bool) {
	skill := a.skillNode(id)
	if skill == nil {
		return lt, rb, false
	}
	n := skill.ChildByPath(fmt.Sprintf("level/%d", level))
	if n == nil || n.ChildByPath("lt") == nil || n.ChildByPath("rb") == nil {
		return lt, rb, false
	}
	return data.GetPoint(n.ChildByPath("lt")), data.GetPoint(n.ChildByPath("rb")), true
}

// SkillArea asks the data that the NPCs' is made of.
func (n *NPCs) SkillArea(id, level int32) (lt, rb data.Point, ok bool) {
	if d, has := n.GameData.(skillAreas); has {
		return d.SkillArea(id, level)
	}
	return lt, rb, false
}

// isGMBuff is StatEffect.isGmBuff: it reaches all who are near, of a party or not.
func isGMBuff(id int32) bool {
	switch id {
	case 1005, 10001005, 20001005, 20011005, // Echo of Hero
		skillSuperGMHeal, skillSuperGMHaste, skillSuperGMSymbol, skillSuperGMBless, skillSuperGMRevive, skillSuperGMBody:
		return true
	}
	return false
}

// healPools is Character.healHpMp.
func (s *session) healPools() { s.changePools(maxPool, maxPool) }

// cast is applyTo of the highest level of a skill by the player on itself. With
// everywhere, those it reaches need not be near.
func (c *cmdCall) cast(id int32, everywhere bool) {
	game := c.srv.data
	if !game.SkillExists(id) {
		return
	}
	level := game.SkillLevels(id)
	switch id {
	case skillGMHide, skillSuperGMHide:
		c.s.hide(!c.p.chat.hidden)
		return
	case skillSuperGMRevive: // only revives others
	case skillSuperGMHeal:
		c.s.healPools()
		c.s.dispelDebuffs()
	default:
		if id == skillPriestDispel {
			c.s.dispelDebuffs()
		}
		c.s.npcTalk().ApplySkillEffect(id, level)
	}
	c.share(id, level, everywhere)
}

// share is applyBuff of StatEffect: the others that a skill with an area reaches.
func (c *cmdCall) share(id, level int32, everywhere bool) {
	areas, ok := c.srv.data.(skillAreas)
	if !ok {
		return
	}
	lt, rb, ok := areas.SkillArea(id, level)
	// Charges have an area and are not shared.
	if !ok || id >= 1211003 && id <= 1211008 || id == 1221003 || id == 1221004 || id == 11111007 {
		return
	}
	gmBuff, party := isGMBuff(id), c.p.Char.PartyID
	if party <= 0 && !gmBuff {
		return
	}
	at := c.p.Position
	left, right := at.X+int32(lt.X), at.X+int32(rb.X)
	if c.p.Stance%2 == 0 { // facing right
		left, right = at.X-int32(rb.X), at.X-int32(lt.X)
	}
	top, bottom := at.Y+int32(lt.Y), at.Y+int32(rb.Y)
	if everywhere {
		left, top, right, bottom = math.MinInt32, math.MinInt32, math.MaxInt32, math.MaxInt32
	}
	var near []*member
	func() {
		c.srv.mu.Lock()
		defer c.srv.mu.Unlock()
		c.srv.onMap(c.p, func(m *member, v *view) {
			if q := v.position; m != c.p.member && q.X >= left && q.X < right && q.Y >= top && q.Y < bottom {
				near = append(near, m)
			}
		})
	}()
	length, stats := c.skillBuff(id, level)
	revives := id == skillSuperGMRevive || id == skillBishopRevive
	for _, m := range near {
		c.on(m, func(s *session, p *Player) {
			if !gmBuff && p.Char.PartyID != party || revives == (p.Char.HP > 0) {
				return
			}
			switch {
			case revives:
				maxHP, _ := p.maxPools()
				s.changePools(maxHP, 0)
			case id == skillSuperGMHeal:
				s.healPools()
				s.dispelDebuffs()
			case id == skillPriestDispel:
				s.dispelDebuffs()
			}
			if len(stats) > 0 {
				s.applyBuff(id, length, stats)
			}
			s.send(ownSkillEffect(id, effectSkillAffected))
			s.showBuffToOthers(foreignSkillEffect(p.Char.ID, id, effectSkillAffected))
		})
	}
}

// Port of tools/PacketCreator.java showOwnBuffEffect.
func ownSkillEffect(skill int32, effect int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	w.WriteByteInt(effect)
	w.WriteInt(skill)
	w.WriteByteInt(0xA9)
	w.WriteByteInt(1)
	return w
}

// Port of tools/PacketCreator.java showBuffEffect.
func foreignSkillEffect(character, skill int32, effect int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_FOREIGN_EFFECT)
	w.WriteInt(character)
	w.WriteByteInt(effect)
	w.WriteInt(skill)
	if effect == effectSkillAffected {
		w.WriteByteInt(1)
	}
	return w
}

func (c *cmdCall) skillBuff(id, level int32) (length time.Duration, stats []statup) {
	if d, ok := c.srv.data.(buffData); ok {
		return d.SkillBuff(id, level)
	}
	return 0, nil
}
