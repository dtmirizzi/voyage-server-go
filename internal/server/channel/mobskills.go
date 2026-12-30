package channel

import (
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The skills of monsters. Port of server/life/MobSkill.java and of the skill parts of
// server/life/Monster.java and net/server/channel/handlers/MoveLifeHandler.java.
// Server.mu guards all of it.

// mobFight is what fighting changes of a monster.
type mobFight struct {
	used     map[*MobSkill]bool // the skills that are cooling
	venom    int                // how often venom is on it
	elements map[byte]int       // weaknesses for a while
	caller   *mob               // who summoned it
	called   int                // how many of those it summoned live
}

// The kinds of monster skills. Port of server/life/MobSkillType.java.
const (
	mobSkillHeal            = 114
	mobSkillAreaPoison      = 131
	mobSkillDispel          = 127
	mobSkillSeduce          = 128
	mobSkillBanish          = 129
	mobSkillPhysicalImmune  = 140
	mobSkillMagicImmune     = 141
	mobSkillPhysicalCounter = 143
	mobSkillMagicCounter    = 144
	mobSkillBothCounters    = 145
	mobSkillSummon          = 200

	reflectValue = 10 // of the statuses of a counter
)

// Monsters and maps that summons treat in a way of their own.
// Port of constants/id/MobId.java and MapId.java.
const (
	mobBloodyBoom = 8510100
	mobBabyBalrog = 6400007

	mapOriginOfClocktower = 220080001
	mapCaveOfPianus       = 230040420
	bossRushFirst         = 970030100
	bossRushLast          = 970042711

	mostSpawned = 80 // no summons when a map has as many monsters
)

// canUse is Monster.java canUseSkill.
func (m *mob) canUse(k *MobSkill) bool {
	if m.disabled || m.buffed(statusSealSkill) || m.used[k] || m.mp < k.MPCon {
		return false
	}
	switch k.ID {
	case mobSkillPhysicalCounter, mobSkillMagicCounter, mobSkillBothCounters:
		return !m.buffed(statusWReflect) && !m.buffed(statusMReflect)
	}
	return true
}

// spend pays for a skill and begins its cooldown. Port of Monster.java usedSkill.
func (srv *Server) spend(m *mob, k *MobSkill) {
	m.mp -= k.MPCon
	if k.Cooltime <= 0 {
		return
	}
	if m.used == nil {
		m.used = map[*MobSkill]bool{}
	}
	m.used[k] = true
	srv.after(k.Cooltime, func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		delete(m.used, k)
	})
}

// castMobSkill is the part of MoveLifeHandler for a monster that uses a skill. by is its
// controller.
func (srv *Server) castMobSkill(f *field, m *mob, by *member, id, level int32) {
	i := slices.IndexFunc(m.info.Skills, func(k *MobSkill) bool { return k.ID == id && k.Level == level })
	if i < 0 {
		return
	}
	k := m.info.Skills[i]
	if !m.canUse(k) {
		return
	}
	srv.spend(m, k)
	if k.Animation <= 0 || k.ID == mobSkillBanish {
		srv.applyMobSkill(f, m, k, by, true)
		return
	}
	srv.after(k.Animation, func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if f.mob(m.oid) == m {
			srv.applyMobSkill(f, m, k, by, true)
		}
	})
}

// nextMobSkill picks the skill that a monster's controller has it use next, or nil.
// Port of that part of MoveLifeHandler.
func (m *mob) nextMobSkill() *MobSkill {
	if len(m.info.Skills) == 0 {
		return nil
	}
	k := m.info.Skills[rand.IntN(len(m.info.Skills))]
	if !m.canUse(k) || k.HP < int32(float32(m.hp)/float32(m.info.HP)*100) {
		return nil
	}
	return k
}

// boxAround is the area that a skill reaches around a monster.
func (k *MobSkill) boxAround(m *mob) func(packet.Point) bool {
	return within(k.LT, k.RB, m.at.X, m.at.Y)
}

// within is java.awt.Rectangle.contains for a box around a place.
func within(lt, rb data.Point, x, y int32) func(packet.Point) bool {
	return func(p packet.Point) bool {
		return p.X >= x+int32(lt.X) && p.X < x+int32(rb.X) && p.Y >= y+int32(lt.Y) && p.Y < y+int32(rb.Y)
	}
}

// applyMobSkill does what a monster's skill does. player is who it is aimed at when it does
// not reach all in its box, nil if there is nobody. area is whether it may use its box, which
// a disease of an attack does not. Port of MobSkill.java applyEffect.
func (srv *Server) applyMobSkill(f *field, m *mob, k *MobSkill, player *member, area bool) {
	if !k.Happens {
		return
	}
	area = area && k.Box
	// onPlayers calls do with those in reach.
	onPlayers := func(do func(*member)) {
		if !area {
			if player != nil {
				do(player)
			}
			return
		}
		in := k.boxAround(m)
		srv.onField(f.key, func(o *member, v *view) {
			if in(v.position) {
				do(o)
			}
		})
	}
	onSessions := func(do func(*session)) {
		onPlayers(func(o *member) { o.session.later(func(p *Player) { do(p.session) }) })
	}
	if d, ok := diseaseOfSkill(k.ID); ok {
		// Of those in its box only Count are seduced. Java counts those it tries.
		left := k.Count
		onPlayers(func(o *member) {
			if area && d == diseaseSeduce {
				if left <= 0 {
					return
				}
				left--
			}
			o.session.later(func(p *Player) { p.session.giveDebuff(d, k) })
		})
		return
	}
	switch k.ID {
	case mobSkillAreaPoison:
		srv.mobMist(f, m, k)
	case mobSkillDispel:
		onSessions(func(s *session) { s.dispelSkillBuffs() })
	case mobSkillBanish:
		if ban := m.info.Banish; ban != nil {
			onSessions(func(s *session) {
				if err := s.banish(ban); err != nil {
					s.log.Error("could not banish", "err", err)
				}
			})
		}
	case mobSkillHeal:
		if !area {
			srv.healMob(f, m, k.X, k.Y)
			return
		}
		heal := k.X / 1000 * int32(950+1050*rand.Float64())
		srv.onMobsIn(f, m, k, func(o *mob) { srv.healMob(f, o, heal, k.Y) })
	case mobSkillSummon:
		srv.summon(f, m, k)
	default:
		srv.buffMobs(f, m, k, area)
	}
}

func (srv *Server) onMobsIn(f *field, m *mob, k *MobSkill, do func(*mob)) {
	in := k.boxAround(m)
	for _, o := range slices.Clone(f.mobs) {
		if in(packet.Point{X: o.at.X, Y: o.at.Y}) {
			do(o)
		}
	}
}

// buffMobs gives a monster, or all in its box, the statuses of its skill.
// Port of MobSkill.java applyMonsterBuffs and Monster.java applyMonsterBuff.
func (srv *Server) buffMobs(f *field, m *mob, k *MobSkill, area bool) {
	var bits []int32
	value := k.X
	switch k.ID {
	case mobSkillPhysicalImmune:
		if !m.buffed(statusMagicImmunity) {
			bits = []int32{statusWeaponImmunity}
		}
	case mobSkillMagicImmune:
		if !m.buffed(statusWeaponImmunity) {
			bits = []int32{statusMagicImmunity}
		}
	case mobSkillPhysicalCounter:
		bits, value = []int32{statusWReflect, statusWeaponImmunity}, reflectValue
	case mobSkillMagicCounter:
		bits, value = []int32{statusMReflect, statusMagicImmunity}, reflectValue
	case mobSkillBothCounters:
		bits, value = []int32{statusWReflect, statusWeaponImmunity, statusMReflect, statusMagicImmunity}, reflectValue
	default:
		if bit := mobSkillStatus[k.ID]; bit != 0 {
			bits = []int32{bit}
		}
	}
	if len(bits) == 0 {
		return
	}
	give := func(o *mob) {
		gen := new(int)
		var effect []mobStatus
		for _, bit := range bits {
			s := mobStatus{bit: bit, x: value, skill: k.ID, level: k.Level, gen: gen}
			switch bit {
			case statusWReflect:
				s.reflect = k.X
			case statusMReflect:
				s.reflect = k.Y
			}
			effect = append(effect, s)
		}
		srv.putStatuses(f, o, effect)
		srv.after(k.Duration, func() {
			srv.mu.Lock()
			defer srv.mu.Unlock()
			srv.endEffect(f, o, gen)
		})
	}
	if area {
		srv.onMobsIn(f, m, k, give)
		return
	}
	give(m)
}

// summon brings the monsters of a skill. Port of MobSkill.java summonMonsters and of
// MapleMap.java spawnMonsterWithEffect and spawnFakeMonster.
func (srv *Server) summon(f *field, m *mob, k *MobSkill) {
	limit := int(k.Limit)
	if isDojo(f.key.mapID) {
		limit = math.MaxInt32
	}
	if len(f.mobs) >= mostSpawned {
		return
	}
	ids := slices.Clone(k.Summons)
	n := min(len(ids), limit-m.called)
	if n < 1 {
		return
	}
	rand.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
	between := func(n int) int32 { return int32(math.Ceil(rand.Float64() * float64(n))) }
	for _, id := range ids[:n] {
		info, ok := srv.data.Mob(id)
		if !ok {
			srv.log.Error("no such monster", "map", f.key.mapID, "monster", id)
			continue
		}
		x, y, foothold := m.at.X, m.at.Y, 0
		switch id {
		case highDarkstar:
			foothold, y = int(between(19)), -590
		case lowDarkstar:
			x += rand.Int32N(1000) - 500
		case mobBloodyBoom:
			if between(5) == 1 {
				x, y = rand.Int32N(5), 78
				if rand.IntN(2) == 1 {
					x += 180
				}
			} else {
				x += rand.Int32N(1000) - 500
			}
		}
		if id == mobBabyBalrog {
			x = rand.Int32N(1020+60+1) - 60
		}
		switch f.key.mapID {
		case mapOriginOfClocktower:
			if x < -890 {
				x = between(150) - 890
			} else if x > 230 {
				x = 230 - between(150)
			}
		case mapCaveOfPianus:
			if x < -239 {
				x = between(150) - 239
			} else if x > 371 {
				x = 371 - between(150)
			}
		}
		fake := id == lowDarkstar
		if !fake && f.land != nil {
			below, ok := f.land.CalcPointBelow(data.Point{X: int(x), Y: int(y) - 1})
			if !ok {
				continue
			}
			x, y = int32(below.X), int32(below.Y)-1
		}
		o := &mob{id: id, info: info, at: standing(packet.Point{X: x, Y: y}, foothold)}
		o.fake = fake
		o.noDrops = f.key.mapID >= bossRushFirst && f.key.mapID <= bossRushLast
		o.caller = m
		m.called++
		f.lastID++
		o.oid, o.hp, o.mp = f.lastID, info.HP, info.MP
		f.mobs = append(f.mobs, o)
		if f.event != nil {
			f.event.RegisterMonster(o)
		}
		if fake {
			srv.toField(f, spawnFakeMob(o))
			continue
		}
		o.effect = k.SpawnEffect
		srv.showNewMob(f, o)
		o.effect = 0
	}
}

// removeAfter has a monster go away by itself if its data says so.
// Port of MapleMap.java applyRemoveAfter.
func (srv *Server) removeAfter(f *field, m *mob) {
	info := &m.info
	selfDestructsOnTime := info.HasSelfDestruct && !info.SelfDestructs
	if info.RemoveAfter <= 0 && !selfDestructsOnTime {
		return
	}
	seconds, animation := info.RemoveAfter, 0
	if info.HasSelfDestruct {
		seconds, animation = info.SelfDestructAfter, info.SelfDestructPlays
	}
	srv.after(max(time.Duration(seconds)*time.Second, 0), func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if f.mob(m.oid) != m {
			return
		}
		hear := srv.eventMonsterGone(f, m, nil)
		// Those who hurt it count it for their quests, though nobody killed it.
		for _, h := range m.hurtBy {
			id := m.id
			srv.onField(f.key, func(o *member, _ *view) {
				if o.id == h.character {
					o.session.later(func(p *Player) { p.session.countForQuests(id) })
				}
			})
		}
		f.take(m, srv.now())
		m.hp = -1 // nothing arrives out of it any more
		w := killMob(m.oid, animation)
		srv.onField(f.key, func(o *member, _ *view) { o.send(w) })
		m.release()
		if hear != nil {
			go hear() // srv.mu is held
		}
	})
}
