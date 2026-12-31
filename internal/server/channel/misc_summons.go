package channel

import (
	"math"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/movement"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// summon is a creature that fights for a player. Port of the fields of
// server/maps/Summon.java.
//
// They come from skills, see summons.go.
type summon struct {
	oid, skill int32
	level      int32
	hp         int32
	at         movement.Position
	moves      int // how it moves, see summonMovement
}

const (
	skillBeholder       = 1321007
	skillAuraOfBeholder = 1320008
	skillHexOfBeholder  = 1320009
)

func (p *Player) summon(oid int32) *summon {
	if i := slices.IndexFunc(p.misc.summons, func(c *summon) bool { return c.oid == oid }); i >= 0 {
		return p.misc.summons[i]
	}
	return nil
}

// Port of net/server/channel/handlers/MoveSummonHandler.java.
func (s *session) handleMoveSummon(p *packet.Reader) error {
	me, oid, start := s.player, p.ReadInt(), p.ReadPos()
	c := me.summon(oid)
	if c == nil {
		return nil
	}
	cmds, path, err := readPath(p)
	c.at = movement.Apply(c.at, cmds)
	s.srv.publish(me)
	if path == nil {
		return err
	}
	w := ints(opcodes.Send_MOVE_SUMMON, me.Char.ID, oid)
	w.WritePos(start)
	w.WriteBytes(path)
	s.showOthers(w)
	return nil
}

// handleSummonAttack hits monsters with a summoned creature, which may give them the
// status of its skill.
// Port of net/server/channel/handlers/SummonDamageHandler.java.
func (s *session) handleSummonAttack(p *packet.Reader) {
	me := s.player
	c := me.summon(p.ReadInt())
	if c == nil || me.Char.HP <= 0 {
		return
	}
	p.Skip(4)
	direction, n := p.ReadSignedByte(), int(p.ReadSignedByte())
	p.Skip(8)
	type hit struct {
		oid, damage int32
		delay       int16
	}
	var hits []hit
	for range n {
		h := hit{oid: p.ReadInt()}
		p.Skip(8 + 4 + 4) // where it was and is
		h.delay, h.damage = p.ReadShort(), p.ReadInt()
		hits = append(hits, h)
	}
	w := ints(opcodes.Send_SUMMON_ATTACK, me.Char.ID, c.oid)
	w.WriteByteInt(0)
	w.WriteByteInt(int(direction))
	w.WriteByteInt(len(hits))
	for _, h := range hits {
		w.WriteInt(h.oid)
		w.WriteByteInt(6)
		w.WriteInt(h.damage)
	}
	s.showOthers(w)
	if s.lawnRestricted() {
		return
	}

	effect, _ := s.srv.data.SkillEffect(c.skill, c.level)
	most := s.mostSummonDamage(&effect)
	var status skillStatus
	gives := false
	if d, ok := s.srv.data.(statusData); ok {
		status, gives = d.skillStatus(c.skill, c.level)
		gives = gives && len(status.stati) > 0
		status.duration = summonStatusTime
	}
	var rewards []reward
	for _, h := range hits {
		if h.damage > most {
			s.log.Warn("too much damage by a summon", "character", me.Char.ID, "skill", c.skill, "damage", h.damage, "most", most)
			s.autobanAlert(abDamageHack, "Possible packet editing summon damage exploit.")
			h.damage = most
		}
		s.onMob(h.oid, func(f *field, m *mob) {
			if gives && h.damage > 0 && status.chance() {
				s.srv.applyStatus(f, m, giver{p: me, job: me.Char.Job}, c.skill, c.level, status, status.poison, false)
			}
			rewards = append(rewards, s.srv.hurtMob(f, m, me, h.damage, h.delay)...)
		})
	}
	for _, r := range rewards {
		r.give()
	}
	if c.skill == 5211002 { // it goes with its grenade
		s.cancelBuffs(func(b *buff) bool { return b.source == c.skill })
	}
}

// Port of calcMaxDamage in net/server/channel/handlers/SummonDamageHandler.java.
func (s *session) mostSummonDamage(e *SkillEffect) int32 {
	c := s.player.Char
	if e.WAtk == 0 {
		magic, wit := s.magicStats()
		return int32(float64(maxBaseMagic(max(magic, 14), wit)) * (0.05 * float64(e.MAtk)))
	}
	str, dex, luk, watk := s.fightingStats()
	watk = max(watk, 14)
	most := maxBaseDamage(c, str, dex, luk, watk)
	if weaponKind(c) == 0 { // Java takes it for a one-handed sword
		most = int64(math.Ceil(float64(4*str+dex) / 100 * float64(watk)))
	}
	share := float32(0.077)
	if most >= 438 {
		share = 0.054
	}
	return int32(float32(most) * (share * float32(e.WAtk)))
}

// magicStats returns the character's total magic and INT.
// Port of client/Character.java reapplyLocalStats and recalcEquipStats, of which getTotalMagic
// and getTotalInt are the results.
func (s *session) magicStats() (magic, wit int32) {
	c := s.player.Char
	wit, magic = c.Int, c.Int
	for _, it := range c.Inventory(character.InventoryEquipped).Items() {
		if it.Equip != nil {
			wit += int32(it.Equip.Int)
			magic += int32(it.Equip.Int) + int32(it.Equip.MAtk)
		}
	}
	magic = min(magic, 2000)
	if percent, ok := s.player.buffValue(buffMapleWarrior); ok {
		wit += c.Int * percent / 100
	}
	buffed, _ := s.player.buffValue(buffMAtk)
	blessing, _ := c.Skills.Get(c.Job.Type()*10000000 + 12)
	return magic + buffed + 2*int32(blessing.Level), wit
}

// maxBaseMagic is the port of client/Character.java calculateMaxBaseMagicDamage.
func maxBaseMagic(magic, wit int32) int32 {
	most, w := magic, float64(wit)
	switch {
	case wit > 2000:
		most += int32(0.09033024267*w+3823.8038) - 2000
	case wit > 1700:
		most += int32(0.1996049769*math.Pow(w, 1.300631341)) - wit
	default:
		most += int32(0.1996049769*math.Pow(w, 1.290631341)) - wit
	}
	return most * 107 / 100
}

// Port of net/server/channel/handlers/DamageSummonHandler.java, for one's own summons: Java
// lets the one that is hit be anyone's, which no honest client asks.
func (s *session) handleDamageSummon(p *packet.Reader) {
	me, oid := s.player, p.ReadInt()
	attack, damage, from := p.ReadSignedByte(), p.ReadInt(), p.ReadInt()
	c := me.summon(oid)
	if c == nil {
		return
	}
	c.hp -= damage
	w := ints(opcodes.Send_DAMAGE_SUMMON, me.Char.ID, oid)
	w.WriteByteInt(int(attack))
	w.WriteInt(damage)
	w.WriteInt(from)
	w.WriteByteInt(0)
	s.showOthers(w)
	if c.hp <= 0 { // one with none left goes with its buff
		s.cancelStat(buffPuppet)
	}
}

// hexStats are what Hex of the Beholder can give, by the client's pick.
var hexStats = []buffStat{buffWDef, buffMDef, buffAcc, buffAvoid, buffWAtk}

// handleBeholder has a Beholder heal its Dark Knight, or give one stat of its Hex.
// Port of net/server/channel/handlers/BeholderHandler.java.
func (s *session) handleBeholder(p *packet.Reader) {
	me, now := s.player, s.srv.now()
	c := me.summon(p.ReadInt())
	if c == nil || c.skill != skillBeholder {
		return
	}
	id, action := p.ReadInt(), p.ReadSignedByte()
	learned, _ := me.Char.Skills.Get(id)
	effect := s.skillEffect(id)
	if learned.Level <= 0 {
		return
	}
	every := time.Duration(effect.X)*time.Second - 500*time.Millisecond
	switch id {
	case skillAuraOfBeholder:
		if now.Sub(me.misc.aura) < every {
			return
		}
		me.misc.aura = now
		s.changePool(character.StatHP, effect.HP)
	case skillHexOfBeholder:
		k := -1
		if p.Available() > 0 {
			k = int(p.ReadSignedByte())
		}
		d, ok := s.srv.data.(buffData)
		if !ok || k < 0 || k >= len(hexStats) || now.Sub(me.misc.hex) < every {
			return
		}
		length, stats := d.SkillBuff(id, int32(learned.Level))
		stats = slices.DeleteFunc(slices.Clone(stats), func(u statup) bool { return u.stat != hexStats[k] })
		if len(stats) == 0 {
			return
		}
		me.misc.hex = now
		s.applyBuff(id, length, stats)
	default:
		return
	}
	s.send(showOwnBuffEffect(skillBeholder, 2))
	s.showOthers(showBuffEffect(me.Char.ID, skillBeholder, 2))
	w := ints(opcodes.Send_SUMMON_SKILL, me.Char.ID, c.oid)
	w.WriteByteInt(int(action))
	s.showOthers(w)
}

// Port of net/server/channel/handlers/MoveDragonHandler.java.
func (s *session) handleMoveDragon(p *packet.Reader) error {
	me, start := s.player, p.ReadPos()
	if !me.Char.Job.HasSPTable() || me.Char.Job == evanBeginner {
		return nil
	}
	cmds, path, err := readPath(p)
	if path == nil {
		return err
	}
	me.dragon = movement.Apply(me.dragon, cmds)
	me.publishPosition()
	w := ints(opcodes.Send_MOVE_DRAGON, me.Char.ID)
	w.WritePos(start)
	w.WriteBytes(path)
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.witnesses(me, func(o *member, _ *view) { o.send(w) })
	return nil
}
