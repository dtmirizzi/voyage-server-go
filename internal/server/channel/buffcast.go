package channel

import (
	"math"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Using a skill that is not an attack. Port of net/server/channel/handlers/
// SpecialMoveHandler.java and of server/StatEffect.java applyTo.
//
// What the skills do to monsters here, and to diseases, is useOnMonsters in attackeffects.go.
// Not ported: the moving of skills with moveTo.

var (
	monsterMagnets = []int32{1121001, 1221001, 1321001}
	gmBuffs        = []int32{
		1005, 10001005, 20001005, 20011005, 9101000,
		9101001, 9101002, 9101003, 9101005, 9101008,
	}
	echoes        = []int32{1005, 10001005, 20001005, 20011005}
	resurrections = []int32{2321006, 9001005, 9101005}
	// wkCharges have an area but are for no one else.
	wkCharges = []int32{1221003, 1221004, 11111007}
)

// reachesParty is the port of server/StatEffect.java isPartyBuff.
func reachesParty(id int32, sp spell) bool {
	return sp.area && (id < 1211003 || id > 1211008) && !slices.Contains(wkCharges, id)
}

func isHeal(id int32) bool { return id == 2301002 || id == skillHealDispel }

// healing is what a cast of a skill does to the HP of each of share that it reaches. A heal
// of a zombified caster hurts instead, and costs no HP; its rate is halved.
// Port of server/StatEffect.java calcHPChange.
func healing(sp spell, maxHP int32, share int, zombie bool) int32 {
	var hp int32
	if sp.hp != 0 {
		hp = int32(float32(maxHP) * float32(sp.hp) / (100 * float32(share)))
		if zombie {
			hp = -hp
		}
	}
	rate := int32(float64(maxHP) * sp.hpR)
	if zombie {
		rate /= 2
	}
	return hp + rate
}

// handleSpecialMove uses a skill that is not an attack: it pays for it, begins its cooldown,
// gives its buff to its caster and to whoever it reaches, and summons.
func (s *session) handleSpecialMove(p *packet.Reader) error {
	me := s.player
	p.Skip(4) // the client's time
	if s.setTimestamp(stampSpecialMove, 28) {
		return nil
	}
	id := p.ReadInt()
	claimed := int32(p.ReadSignedByte())
	skill, _ := me.Char.Skills.Get(id)
	level := int32(skill.Level)
	if kind := id % 10000000; kind >= skillSecretFirst && kind <= skillSecondLast {
		if s.npcTalk().dojoEnergy < dojoEnergyFull {
			return nil
		}
		level = 1
		s.useDojoEnergy()
	}
	effect, ok := s.srv.data.SkillEffect(id, level)
	if level == 0 || level != claimed || !ok {
		return nil // Java answers neither this nor a skill that is cooling
	}
	var sp spell
	if d, ok := s.srv.data.(spellData); ok {
		sp, _ = d.Spell(id, level)
	}
	if effect.Cooldown > 0 {
		if s.cooling(id) {
			return nil
		}
		if id != 5221006 {
			s.addCooldown(id, effect.Cooldown) // USE_FAST_REUSE_HERO_WILL is off
		}
	}
	switch {
	case slices.Contains(monsterMagnets, id):
		s.monsterMagnet(p, id, level)
		return nil
	case id == 5101005:
		if effect.X != 0 {
			maxHP, _ := me.maxPools()
			lose := min(maxHP/effect.X, max(me.Char.HP-1, 0))
			s.changePools(-lose, 0)
			s.changePools(0, lose*(effect.Y/100))
		}
	case id == 9101000:
		p.Skip(11)
		s.showOthers(skillShown(me, id, level))
	case id%10000000 == 1004:
		p.ReadShort()
	}
	var pos *packet.Point
	if p.Available() == 5 {
		at := p.ReadPos()
		pos = &at
	}
	if me.Char.HP <= 0 {
		s.send(chat.EnableActions())
		return nil
	}
	s.castSkill(id, level, effect, sp, pos)
	return nil
}

// monsterMagnet pulls monsters to the caster.
func (s *session) monsterMagnet(p *packet.Reader, id, level int32) {
	me := s.player
	for range min(max(p.ReadInt(), 0), 100) {
		oid, success := p.ReadInt(), p.ReadSignedByte()
		w := ints(opcodes.Send_CATCH_MONSTER, oid)
		w.WriteByteInt(int(success))
		s.showOthers(w)
		s.onMob(oid, func(f *field, m *mob) {
			if !m.info.Boss {
				m.hurtBy, m.anger = nil, nil
				s.srv.provoke(f, m, me.member, 1)
			}
		})
	}
	direction := p.ReadSignedByte()
	w := skillShown(me, id, level)
	w.WriteByteInt(int(direction))
	s.showOthers(w)
	s.send(chat.EnableActions())
}

// cost is what a cast takes from the MP, which the amplifying skills raise, Infinity takes
// away and Concentrate lowers. Port of server/StatEffect.java calcMPChange.
func (s *session) mpCost(mpCon int32) int32 {
	c := s.player.Char
	mod := 1.0
	for _, a := range []struct {
		job   character.Job
		skill int32
	}{{character.FPMage, 2110001}, {character.BlazeWizard2, 12110001},
		{character.Evan7, 22150000}, {character.ILMage, 2210001}} {
		if c.Job.IsA(a.job) {
			if x := s.skillEffect(a.skill).X; x > 0 {
				mod = float64(x) / 100
			}
			break
		}
	}
	change := int32(float64(-mpCon) * mod)
	if _, ok := s.player.buffValue(buffInfinity); ok {
		return 0
	}
	if x, ok := s.player.buffValue(buffConcentrate); ok {
		change -= int32(float64(change) * (float64(x) / 100))
	}
	return -change
}

// castSkill is the port of server/StatEffect.java applyTo for the caster of a skill.
func (s *session) castSkill(id, level int32, effect SkillEffect, sp spell, pos *packet.Point) {
	srv, me := s.srv, s.player
	if id == 9001004 || id == 9101004 {
		s.hide(!me.chat.hidden)
		return
	}
	var targets []*member
	if isHeal(id) {
		targets = s.reached(id, sp)
	}
	maxHP, maxMP := me.maxPools()
	share := len(targets) + 1

	var mp int32
	zombie := me.ailment(diseaseZombify) != nil
	if zombie && sp.hp != 0 {
		effect.HPCon = 0
	}
	hp := healing(sp, maxHP, share, zombie) - effect.HPCon
	if id == 4211001 {
		luk := s.totalLuk()
		rate := float64(sp.y) / 100
		low, high := int32(float64(luk)*2.3*rate), int32(float64(luk)*3.5*rate)
		hp += s.between(low, max(high, low))
	}
	mp += sp.mp + int32(float64(maxMP)*sp.mpR) - s.mpCost(effect.MPCon)
	if id == 9101000 {
		hp, mp = hp+maxHP, mp+maxMP
	}

	// Java's applyHpMpChange: who can't pay gets nothing, but a game master.
	door := id == skillMysticDoor
	// A zombified one may be killed by what costs no HP. Port of client/Character.java
	// applyHpMpChange.
	deadly := hp < 0 && me.Char.HP+hp <= 0 && (!zombie || effect.HPCon > 0)
	if deadly || mp < 0 && me.Char.MP+mp < 0 {
		if !me.Char.IsGM() {
			s.send(chat.EnableActions())
			return
		}
		if deadly {
			hp = 1 - me.Char.HP
		}
		mp = max(mp, -me.Char.MP)
	}
	var length time.Duration
	var stats []statup
	if d, ok := srv.data.(buffData); ok {
		length, stats = d.SkillBuff(id, level)
	}
	if door {
		s.castDoor(effect, hp, mp, level, length, stats)
		return
	}
	// what the skill takes
	if effect.ItemConNo > 0 {
		if me.quantity(effect.ItemCon) < effect.ItemConNo {
			s.send(chat.EnableActions())
			return
		}
		s.takeByID(character.ItemInventoryType(effect.ItemCon), effect.ItemCon, effect.ItemConNo, false)
	}
	s.applyPools(hp, mp)
	if id == 4121006 && !s.takeStars(int16(effect.BulletConsume)) {
		return
	}
	s.useOnMonsters(id, level)
	// Those who see an instant skill are told of it here, those of a buff as it is applied;
	// either way before the buff.
	if id != 9101000 {
		s.showBuffToOthers(skillShown(me, id, level))
	}
	movement := summonMovement(id)
	if movement != summonNone && pos != nil {
		if movement == summonStationary {
			s.cancelStat(buffPuppet)
		} else {
			s.cancelStat(buffSummon)
		}
		s.send(chat.EnableActions())
	}
	if slices.ContainsFunc(stats, func(u statup) bool { return u.stat == buffMonsterRiding }) {
		s.mountUp(id, level)
	}
	if len(stats) > 0 {
		s.applyBuff(id, length, s.ownStats(stats))
	}
	if id == skillBattleship { // once as its buff is applied, and once after
		s.announceBattleshipHP()
		s.announceBattleshipHP()
	}
	if id == 21120007 || id == 21100005 {
		s.setCombo(0)
	}
	if sp.buff && !isHeal(id) {
		targets = s.reached(id, sp)
	}
	s.reachOut(id, level, effect, sp, targets, share)
	if movement != summonNone && pos != nil {
		s.summon(id, level, *pos, movement, sp.x)
	}
	switch {
	case isMist(id):
		s.castMist(id, level, sp, pos)
	case id == 5121010:
		s.endCooldowns(5121010)
	}
}

// ownStats fits the stats of a skill to who they are for: a morph by gender.
func (s *session) ownStats(stats []statup) []statup {
	stats = slices.Clone(stats)
	for i := range stats {
		if stats[i].stat == buffMorph {
			stats[i].value = morphFor(stats[i].value, s.player.Char.Gender)
		}
	}
	return stats
}

// takeStars takes the throwing stars that Shadow Stars costs.
func (s *session) takeStars(n int16) bool {
	for _, it := range useItems(s.player.Char) {
		if isThrowingStar(it.ItemID) && it.Quantity >= n {
			if n > 0 {
				s.useUp(it, n)
			}
			return true
		}
	}
	return false
}

// area is the port of server/StatEffect.java calculateBoundingBox: the box from x1,y1 up to
// but not including x2,y2 that a skill cast at from reaches.
type area struct{ x1, y1, x2, y2 int32 }

func boundingBox(from packet.Point, facingLeft bool, lt, rb data.Point) area {
	if facingLeft {
		return area{int32(lt.X) + int32(from.X), int32(lt.Y) + int32(from.Y), int32(rb.X) + int32(from.X), int32(rb.Y) + int32(from.Y)}
	}
	return area{-int32(rb.X) + int32(from.X), int32(lt.Y) + int32(from.Y), -int32(lt.X) + int32(from.X), int32(rb.Y) + int32(from.Y)}
}

func (a area) holds(at packet.Point) bool {
	x, y := int32(at.X), int32(at.Y)
	return x >= a.x1 && x < a.x2 && y >= a.y1 && y < a.y2
}

// reached returns the others that a party buff, a heal, a resurrection, a GM's buff or an
// Echo of Hero gets to. Port of server/StatEffect.java applyBuff and applyEchoOfHero; with
// USE_MAXRANGE_ECHO_OF_HERO on, as in config.yaml, an echo reaches the whole map.
func (s *session) reached(id int32, sp spell) []*member {
	me := s.player
	echo := slices.Contains(echoes, id)
	gm := slices.Contains(gmBuffs, id)
	if !echo && !reachesParty(id, sp) {
		return nil
	}
	var party []int32
	if !gm {
		if party = s.srv.party(me.Char.ID); party == nil {
			return nil
		}
	}
	box := boundingBox(me.Position, me.Stance%2 != 0, sp.lt, sp.rb)
	revives := slices.Contains(resurrections, id)
	var found []*member
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.othersOnMap(me, func(o *member, v *view) {
		if (echo || box.holds(v.position)) && (gm || slices.Contains(party, o.id)) && (echo || v.dead == revives) {
			found = append(found, o)
		}
	})
	return found
}

// shared is what a cast gives to one that it reaches.
type shared struct {
	id, level    int32
	sp           spell
	length       time.Duration
	stats        []statup
	hpCon        int32
	hp, mp       int32
	revive, leap bool
}

// reachOut applies a skill to those it reaches, each on its own goroutine.
func (s *session) reachOut(id, level int32, effect SkillEffect, sp spell, targets []*member, share int) {
	if len(targets) == 0 {
		return
	}
	maxHP, maxMP := s.player.maxPools()
	g := shared{id: id, level: level, sp: sp, hpCon: effect.HPCon, leap: id == 5121010,
		revive: slices.Contains(resurrections, id)}
	g.hp = healing(sp, maxHP, share, s.player.ailment(diseaseZombify) != nil)
	g.mp = sp.mp + int32(float64(maxMP)*sp.mpR)
	if id == 9101000 {
		g.hp, g.mp = g.hp+maxHP, g.mp+maxMP
	}
	if d, ok := s.srv.data.(buffData); ok {
		g.length, g.stats = d.SkillBuff(id, level)
	}
	for _, o := range targets {
		o.session.later(func(p *Player) { p.session.receiveSkill(g) })
	}
}

// receiveSkill is the port of server/StatEffect.java applyTo for one that did not cast.
func (s *session) receiveSkill(g shared) {
	me := s.player
	if g.revive != (me.Char.HP <= 0) {
		return
	}
	if g.revive {
		g.hp, _ = me.maxPools()
	}
	if id := g.id; id == skillDispel || id == skillHealDispel { // it reaches the party's diseases
		if d, ok := s.srv.data.(statusData); ok {
			if st, ok := d.skillStatus(id, g.level); ok && st.chance() {
				s.dispelDebuffs()
			}
		}
	}
	zombie := me.ailment(diseaseZombify) != nil
	if g.hp < 0 && me.Char.HP+g.hp <= 0 && (!zombie || g.hpCon > 0) || g.mp < 0 && me.Char.MP+g.mp < 0 {
		s.send(chat.EnableActions())
		return
	}
	if g.hp != 0 || g.mp != 0 {
		s.applyPools(g.hp, g.mp)
	}
	if len(g.stats) > 0 {
		s.applyBuff(g.id, g.length, s.ownStats(g.stats))
	}
	if g.leap {
		s.endCooldowns(g.id)
	}
	s.send(showOwnBuffEffect(g.id, 2))
	s.showOthers(showBuffEffect(me.Char.ID, g.id, 2))
}

// applyPools is changePools for what may kill, as a zombified one's heal does.
func (s *session) applyPools(hp, mp int32) {
	if hp < 0 && s.player.Char.HP+hp <= 0 {
		s.applyDamageHPMP(hp, mp)
		return
	}
	s.changePools(hp, mp)
}

// endCooldowns ends every cooldown but one skill's.
// Port of client/Character.java removeAllCooldownsExcept.
func (s *session) endCooldowns(except int32) {
	me := s.player
	me.Cooldowns = slices.DeleteFunc(me.Cooldowns, func(c Cooldown) bool {
		if c.SkillID == except {
			return false
		}
		me.unsaved = true
		s.send(skillCooldown(c.SkillID, 0))
		return true
	})
}

// totalLuk is the character's LUK with what it wears and Maple Warrior.
func (s *session) totalLuk() int32 {
	_, _, luk, _ := s.fightingStats()
	return min(luk, math.MaxInt16)
}
