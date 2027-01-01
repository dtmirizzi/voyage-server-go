package channel

import (
	"math"
	"math/rand/v2"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Skills whose damage the server decides: Heaven's Hammer, Combo Tempest and Mortal Blow.
// Port of those parts of applyAttack and of damageMonsterWithSkill in
// net/server/channel/handlers/AbstractDealDamageHandler.java.

const (
	skillHeavensHammer    = 1221011 // Paladin.HEAVENS_HAMMER
	skillComboTempest     = 21120006
	skillRangerMortalBlow = 3110001
	skillSniperMortalBlow = 3210001

	hammerFalls = 1777 * time.Millisecond
)

// skillKill is how a skill hurts every monster it hits, whatever the client said.
type skillKill struct {
	tempest bool
	after   time.Duration
	most    int32 // what it does to a boss at most
}

// planKill adds to a strike what the server itself does to the monsters.
func (s *session) planKill(a *attack, k *strike) {
	if a.effect != nil && (a.skill == skillHeavensHammer || a.skill == skillComboTempest) {
		str, dex, luk, watk := s.fightingStats()
		// Java divides the skill's percents by 100 before it multiplies.
		most := maxBaseDamage(s.player.Char, str, dex, luk, watk) * int64(a.effect.Damage/100)
		k.kill = &skillKill{after: hammerFalls, most: int32(min(most, math.MaxInt32))}
		if a.skill == skillComboTempest {
			k.kill.tempest, k.kill.after = true, 0
			if k.status != nil {
				k.kill.after = k.status.anim
			}
		}
	}
	job := s.player.Char.Job
	if job < 311 || job > 322 {
		return
	}
	id := int32(skillSniperMortalBlow)
	if job == 311 || job == 312 {
		id = skillRangerMortalBlow
	}
	e := s.skillEffect(id)
	k.mortalHP, k.mortalChance = e.X, e.Y
}

// damage is what the skill does to a monster.
func (k *skillKill) damage(m *mob) int32 {
	if !m.info.Boss {
		if k.tempest {
			return m.hp
		}
		return m.hp - 1
	}
	return int32(math.Floor(rand.Float64()*float64(k.most/5) + float64(k.most)*.8))
}

// mortalBlow may kill a monster that is weak already. srv.mu is held.
func (srv *Server) mortalBlow(f *field, m *mob, p *Player, k *strike, delay int16) []reward {
	if k == nil || k.mortalHP <= 0 || m.info.Boss || int64(m.hp) > int64(m.info.HP)*int64(k.mortalHP)/100 ||
		rand.Int32N(100)+1 > k.mortalChance {
		return nil
	}
	return srv.hurtMob(f, m, p, math.MaxInt32, delay)
}

// strikeWith hurts a monster with the skill's own damage, now or when the skill gets there.
// srv.mu is held. Unlike Java, the damage is dropped if the player has left the map by then.
func (srv *Server) strikeWith(f *field, m *mob, p *Player, k *skillKill) []reward {
	damage := k.damage(m)
	if k.after <= 0 {
		return srv.shownDamage(f, m, p, damage)
	}
	key, s := f.key, p.session
	s.laterFor(k.after, func() {
		var rewards []reward
		srv.mu.Lock()
		if f := srv.fields[key]; f != nil && p.field() == key && f.mob(m.oid) == m {
			rewards = srv.shownDamage(f, m, p, damage)
		}
		srv.mu.Unlock()
		for _, r := range rewards {
			r.give()
		}
	})
	return nil
}

// shownDamage shows everyone the number and hurts the monster.
func (srv *Server) shownDamage(f *field, m *mob, p *Player, damage int32) []reward {
	w := monsterDamage(m.oid, damage)
	srv.onField(f.key, func(o *member, _ *view) { o.send(w) })
	return srv.hurtMob(f, m, p, damage, 0)
}

// Port of tools/PacketCreator.java damageMonster.
func monsterDamage(oid, damage int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_DAMAGE_MONSTER)
	w.WriteInt(oid)
	w.WriteByteInt(0)
	w.WriteInt(damage)
	w.WriteInt(0)
	w.WriteInt(0)
	return w
}
