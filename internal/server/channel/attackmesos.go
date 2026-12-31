package channel

import (
	"math"
	"math/rand/v2"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// What thieves do with mesos and drops when they attack: Pickpocket, Meso Explosion and
// Steal. Port of those parts of applyAttack, parseMesoExplosion and removeExplodedMesos in
// net/server/channel/handlers/AbstractDealDamageHandler.java.

const (
	skillPickpocket = 4211003
	skillSteal      = 4201004

	// EXPLODED_MESO_SPREAD_DELAY and EXPLODED_MESO_MAX_DELAY, in milliseconds.
	explodedMesoSpread = 100
	explodedMesoLatest = 1000
)

// pickpocketWith are the attacks that pick pockets: the plain one, Double Stab, Savage Blow,
// Assaulter, Band of Thieves, Assassinate, Taunt and Boomerang Step.
var pickpocketWith = []int32{0, 4001334, 4201005, 4211002, 4211004, 4221001, 4221003, 4221007}

// beforeHits is what an attack does with mesos and drops before it does damage.
func (s *session) beforeHits(a *attack) {
	if a.skill == skillMesoExplosion {
		s.explodeMesos(a)
	}
	for _, t := range a.targets {
		if _, ok := s.player.buffValue(buffPickpocket); ok && slices.Contains(pickpocketWith, a.skill) {
			s.pickpocket(a, t)
		} else if a.skill == skillSteal {
			s.steal(t)
		}
	}
}

// explodeMesos takes away the mesos that a Meso Explosion blew up.
func (s *session) explodeMesos(a *attack) {
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	f := s.srv.fields[s.player.field()]
	if f == nil {
		return
	}
	for i, oid := range a.exploded { // Java counts up after each one it removes
		d := f.drop(oid)
		if d == nil || d.item != nil || d.taken { // it gives up at the first that is not there
			return
		}
		delay := min(int(a.delay)+(i%5)*explodedMesoSpread, explodedMesoLatest)
		w := packet.NewOpcodeWriter(opcodes.Send_REMOVE_ITEM_FROM_MAP) // removeExplodedMesoFromMap
		w.WriteByteInt(4)
		w.WriteInt(oid)
		w.WriteShort(delay)
		s.srv.removeDrop(f, d, w)
	}
}

// pickpocketMeso is how many mesos a blow knocks out, with the arithmetic of Java's ints.
func pickpocketMeso(blow, most int32) int32 {
	damage := blow + math.MaxInt32 // wraps
	if damage < 0 {
		damage += math.MaxInt32
	}
	return int32(min(max(float64(damage)/20000*float64(most), 1), float64(most)))
}

// pickpocket drops mesos from a monster for each blow that happens to.
func (s *session) pickpocket(a *attack, t attackTarget) {
	me := s.player
	most, _ := me.buffValue(buffPickpocket)
	level := int32(0)
	if skill, ok := me.Char.Skills.Get(skillPickpocket); ok {
		level = int32(skill.Level)
	}
	if me.Char.IsGM() { // a game master has the skill's highest level
		for {
			if _, ok := s.srv.data.SkillEffect(skillPickpocket, level+1); !ok {
				break
			}
			level++
		}
	}
	d, ok := s.srv.data.(spellData)
	if level <= 0 || !ok {
		return
	}
	sp, ok := d.Spell(skillPickpocket, level)
	if !ok {
		return
	}
	s.onMob(t.oid, func(f *field, m *mob) {
		delay := int16(0)
		for _, blow := range immune(m, a.kind, t).blows {
			if sp.prop < 1 && float64(s.random(1000)) >= sp.prop*1000 {
				continue
			}
			at := packet.Point{X: m.at.X + s.random(100) - 50, Y: m.at.Y}
			drop := newDrop(nil, pickpocketMeso(blow, most), me.Char.ID, s.srv.now())
			drop.kind, drop.byPlayer, drop.dropper, drop.at = dropFree, true, m.oid, f.landing(at, at)
			s.srv.addDrop(f, drop, packet.Point{X: m.at.X, Y: m.at.Y}, delay)
			delay += 100
		}
	})
}

// steal has a monster drop one of its items, once, if the skill happens to work.
func (s *session) steal(t attackTarget) {
	d, ok := s.srv.data.(spellData)
	learned, _ := s.player.Char.Skills.Get(skillSteal)
	book := s.srv.book()
	if !ok || book == nil {
		return
	}
	sp, ok := d.Spell(skillSteal, int32(learned.Level))
	if !ok || sp.prop < 1 && float64(s.random(1000)) >= sp.prop*1000 {
		return
	}
	var l *loot
	s.onMob(t.oid, func(f *field, m *mob) {
		if !m.stolen {
			m.stolen = true
			l = s.srv.lootOf(f, m, s.player, t.delay)
			l.owner, l.looter, l.stolen = s.player.Char.ID, s.player.member, true
			if f.noDrops || m.noDrops || f.land == nil {
				l = nil
			}
		}
	})
	if l == nil {
		return
	}
	// retrieveDropPool: the chances of all but quest items added up.
	table := s.srv.mobDropTable(l.mob.id)
	var pool []int32
	sum := int32(0)
	for _, row := range table {
		if info := book.itemInfo(row.ItemID); !info.quest && !info.partyQuest {
			sum += row.Chance
		}
		pool = append(pool, sum)
	}
	if sum <= 0 {
		return
	}
	pick := int32(rand.Float64() * float64(sum))
	i := 0
	for pick >= pool[i] {
		i++
	}
	mesoUp, _ := s.player.buffValue(buffMesoup)
	_, l.meso, l.coupon = s.ownRates()
	l.fall([]MobDrop{table[i]}, nil, nil, mesoUp)
}
