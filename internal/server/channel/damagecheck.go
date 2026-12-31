package channel

// What a blow of an attack can do at most, which decides the critical ones, and what the
// autoban hears of those that do more. Port of the checks of
// net/server/channel/handlers/AbstractDealDamageHandler.java parseDamage and applyAttack.
//
// Not ported: the passives of made skills, which raise the limit, and that Java moves a
// monster back into place that was hit from too far.

import (
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
)

const (
	skillSuperRoar = 9001001
	skillInvisible = 5201001

	aranTutorialFirst = 914000000
	aranTutorialLast  = 914000500
	bambooMost        = 82569000 // 30% of the HP of the strongest dojo boss
	snipeMost         = 200000
)

// skillTraitData is what game data may also say of a skill.
type skillTraitData interface {
	skillTraits(id int32) (element byte, action bool)
}

// skillTraits returns the element of a skill and whether the client may show it with an
// action of its own. Port of client/SkillFactory.java loadFromData.
func (a *Assets) skillTraits(id int32) (byte, bool) {
	skill := a.skillNode(id)
	if skill == nil {
		return elemNeutral, true
	}
	element := byte(elemNeutral)
	if e := data.GetStringPathDefault("elemAttr", skill, ""); e != "" {
		element = upper(e[0])
	}
	if skill.Child("own") != nil { // a made skill
		return element, true
	}
	if data.GetIntPathDefault("skillType", skill, -1) != -1 {
		return element, false
	}
	return element, skill.Child("action") != nil || skill.ChildByPath("prepare/action") != nil ||
		id == skillInvisible || id == skillHypnotize
}

func (s *session) skillTraits(id int32) (byte, bool) {
	if d, ok := s.srv.data.(skillTraitData); ok {
		return d.skillTraits(id)
	}
	return elemNeutral, true
}

// magicStats returns the total INT and magic of client/Character.java reapplyLocalStats.
func (s *session) magicStats() (int_, magic int32) {
	c := s.player.Char
	int_, magic = c.Int, c.Int
	for _, it := range c.Inventory(character.InventoryEquipped).Items() {
		if e := it.Equip; e != nil {
			int_ += int32(e.Int)
			magic += int32(e.MAtk) + int32(e.Int)
		}
	}
	magic = min(magic, 2000)
	if percent, ok := s.player.buffValue(buffMapleWarrior); ok {
		int_ += c.Int * percent / 100
	}
	buffed, _ := s.player.buffValue(buffMAtk)
	blessing, _ := c.Skills.Get(c.Job.Type()*10000000 + 12)
	return int_, magic + buffed + 2*int32(blessing.Level)
}

// damageCheck is the state of parseDamage's calcDmgMax. It carries over from one monster to
// the next, as in Java.
type damageCheck struct {
	s                *session
	a                *attack
	most             int64
	canCrit, partner bool
	element          byte // of the skill
}

func times(n int64, f float64) int64 { return int64(float64(n) * f) } // Java's *= on a long

func (s *session) newDamageCheck(a *attack) *damageCheck {
	c, p := s.player.Char, s.player
	d := &damageCheck{s: s, a: a, element: elemNeutral}
	str, dex, luk, watk := s.fightingStats()
	int_, magic := s.magicStats()
	switch {
	case a.kind == attackMagic && a.skill != 0:
		m := float64(magic)
		d.most = int64(math.Ceil((m*math.Ceil(m/1000)+m)/30) + math.Ceil(float64(int_)/200))
	case slices.Contains(luckSkills, a.skill):
		d.most = int64(float64(luk*5) * math.Ceil(float64(watk)/100))
	case a.skill == skillDragonRoar:
		d.most = int64(float64(str*4+dex) * math.Ceil(float64(watk)/100))
	case a.skill == skillVenomStar || a.skill == skillVenomStab:
		d.most = int64(math.Ceil((18.5*float64(str+luk)+float64(dex*2))/100) * float64(maxBaseDamage(c, str, dex, luk, watk)))
	default:
		d.most = maxBaseDamage(c, str, dex, luk, watk)
	}

	if e := a.effect; e != nil {
		d.element, _ = s.skillTraits(a.skill)
		switch {
		case a.kind == attackMagic:
			if amp := amplification(c.Job); amp != 0 {
				if level, _ := c.Skills.Get(amp); level.Level > 0 {
					d.most = d.most * int64(s.skillEffect(amp).Y) / 100
				}
			}
			d.most *= int64(e.MAtk)
			if a.skill == skillHeal {
				d.most = int64(math.Round((float64(int_)*4.8 + float64(luk*4)) * float64(magic) / 1000))
				d.most = d.most * int64(e.HP) / 100
			}
		case a.skill == skillShadowMeso:
			d.most = times(int64(e.MoneyCon)*10, 1.5)
		default:
			d.most = d.most * int64(e.Damage) / 100
		}
	}

	d.combo()

	if id, level := p.energySkill(); level > 0 && p.misc.energy == energyCharged {
		effect, _ := s.srv.data.SkillEffect(id, level)
		d.most *= int64((100 + effect.Damage) / 100)
	}
	bonus := int32(100)
	for _, b := range p.buffs {
		if b.source <= 0 {
			continue // an item's effect does 100%
		}
		if effect := s.skillEffect(b.source); effect.Damage != 0 {
			bonus += effect.Damage - 100
		}
	}
	if bonus != 100 {
		d.most = int64(math.Ceil(float64(d.most) * float64(float32(bonus)/100)))
	}
	if p.Map != nil && p.Map.ID() >= aranTutorialFirst && p.Map.ID() <= aranTutorialLast {
		d.most += 80000
	}

	switch job := c.Job; {
	case job.IsA(character.Bowman), job.IsA(character.Thief), job.IsA(character.NightWalker1), job.IsA(character.WindArcher1),
		job == character.Aran3, job == character.Aran4, job == character.Marauder, job == character.Buccaneer:
		d.canCrit = true
	}
	if _, ok := p.buffValue(buffSharpEyes); ok {
		d.canCrit = true
		d.most = times(d.most, 1.4)
	}
	_, d.partner = p.buffValue(buffShadowpartner)
	if e := a.effect; e != nil && e.FixDamage > 0 {
		d.most = int64(e.FixDamage)
	}
	return d
}

func amplification(job character.Job) int32 {
	switch job {
	case 221, 222: // Ice/Lightning mages
		return 2210001
	case 211, 212: // Fire/Poison mages
		return 2110001
	case 1211, 1212: // Blaze Wizards of the 3rd and 4th job
		return 12110001
	case 2215, 2216, 2217, 2218: // Evan's 7th to 10th growth
		return 22150000
	}
	return 0
}

func (d *damageCheck) combo() {
	s, c := d.s, d.s.player.Char
	orbs, ok := s.player.buffValue(buffCombo)
	if !ok || orbs <= 0 {
		return
	}
	combo, advanced := int32(1111002), int32(1120003)
	if c.Job.Type() == 1 {
		combo, advanced = 11111001, 11110005
	}
	if orbs > 6 {
		d.most = int64(math.Floor(float64(d.most*int64(s.skillEffect(advanced).Damage+50)/100) + 0.20 + float64(orbs-5)*0.04))
	} else {
		have, _ := c.Skills.Get(combo)
		level := int32(have.Level)
		if level <= 0 || c.IsGM() {
			level = s.srv.data.SkillLevels(combo)
		}
		if level > 0 {
			effect, _ := s.srv.data.SkillEffect(combo, level)
			d.most = int64(math.Floor(float64(d.most*int64(effect.Damage+50)/100) +
				math.Floor(float64((orbs-1)*(level/6)))/100))
		}
	}
	if isFinisher(d.a.skill) {
		switch left := orbs - 1; {
		case left == 2:
			d.most = times(d.most, 1.2)
		case left == 3:
			d.most = times(d.most, 1.54)
		case left == 4:
			d.most = times(d.most, 2)
		case left >= 5:
			d.most = times(d.most, 2.5)
		}
	}
}

// mobSight is what a check sees of a monster.
type mobSight struct {
	found         bool
	id, hp, maxHP int32
	elements      map[byte]int // its own, which do not change
	now           int          // how the skill's element fares against it now
}

func (d *damageCheck) see(oid int32) (seen mobSight) {
	srv := d.s.srv
	if d.s.player.Map == nil {
		return seen
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f := srv.fields[d.s.player.field()]
	if f == nil {
		return seen
	}
	m := f.mob(oid)
	if m == nil {
		return seen
	}
	seen = mobSight{found: true, id: m.id, hp: m.hp, maxHP: m.info.HP, elements: m.info.Elements, now: m.effectiveness(d.element)}
	if m.buffed(statusDoom) {
		seen.now = 0 // like blue snails
	}
	return seen
}

// against adds what hitting a monster does to the limit.
func (d *damageCheck) against(seen mobSight) {
	s, p := d.s, d.s.player
	if b := p.best(buffWkCharge); b != nil {
		level, _ := b.value(buffWkCharge)
		var element byte
		base := 1.05
		switch b.source {
		case 1211003, 1211004:
			element = elemFire
		case 1211005, 1211006:
			element = elemIce
		case 1211007, 1211008:
			element = 'L'
		case 1221003, 1221004:
			element, base = elemHoly, 1.2
		}
		switch {
		case !seen.found:
			d.most = times(d.most, 1.5)
		case element != 0 && seen.elements[element] == effectWeak:
			d.most = times(d.most, base+float64(level)*0.015)
		}
	}
	if d.a.skill == 0 {
		return
	}
	if _, reset := p.buffValue(buffElementalReset); d.element != elemNeutral && !reset && (!seen.found || seen.now == effectWeak) {
		d.most = times(d.most, 1.5)
	}
	if !seen.found {
		return
	}
	switch d.a.skill {
	case skillShadowWeb:
		level, _ := p.Char.Skills.Get(d.a.skill)
		if over := 50 - int64(level.Level); over != 0 {
			d.most = int64(seen.hp) / over
		}
	case skillBodyPressure:
		effect, _ := s.srv.data.SkillEffect(skillBodyPressure, d.a.level)
		d.most = max(d.most, int64(math.Ceil(float64(seen.maxHP)*float64(effect.Damage)/100)))
	}
}

// blow checks the j'th blow on a monster, and returns it as the others are shown it: a
// critical one is less than 0.
func (d *damageCheck) blow(j int, damage int32, seen mobSight) int32 {
	a, most := d.a, d.most
	if j > 3 && slices.Contains(barrages, a.skill) {
		most <<= j - 3
	}
	if d.partner && j >= a.lines/2 {
		most /= 2
	}
	switch {
	case a.skill == skillSnipe:
		most = snipeMost
	case a.skill%10000000 == skillBamboo && a.skill != 0:
		most = bambooMost
	}
	critical := most
	if d.canCrit {
		critical *= 2
	}
	over := float64(damage) > float64(critical)*1.5
	far := damage > 0 && int64(damage) > critical*5
	if (over || far) && d.s.srv.watching() {
		of := d.where("DMG: "+strconv.Itoa(int(damage))+" MaxDMG: "+strconv.FormatInt(critical, 10), seen)
		if over {
			d.s.autobanAlert(abDamageHack, of)
		}
		if far {
			d.s.autobanPoint(abDamageHack, of)
		}
	}
	if e := a.effect; e != nil {
		lines := max(e.BulletCount, e.AttackCount)
		if d.partner {
			lines *= 2
		}
		if int32(a.lines) > lines {
			d.s.autobanPoint(abDamageHack, d.where(fmt.Sprintf("Too many lines: %d Max lines: %d", a.lines, lines), seen))
		}
	}
	if a.skill == skillSnipe || d.canCrit && int64(damage) > most {
		damage |= math.MinInt32
	}
	return damage
}

// where ends what is said of a blow.
func (d *damageCheck) where(what string, seen mobSight) string {
	monster, at := "null", int32(0)
	if m := d.s.player.Map; m != nil {
		at = m.ID()
	}
	if seen.found {
		monster = strconv.Itoa(int(seen.id))
	}
	name := ""
	if d.s.srv.maps != nil {
		name = d.s.srv.mapName(at)
	}
	return fmt.Sprintf("%s SID: %d MobID: %s Map: %s (%d)", what, d.a.skill, monster, name, at)
}

// checkReach tells of monsters that are further off than the attack can reach.
func (s *session) checkReach(a *attack) {
	if !s.srv.watching() {
		return
	}
	me := s.player
	most := 200000.0
	switch a.kind {
	case attackRanged:
		most += 400000
	case attackMagic:
		most += 200000
	}
	if me.Char.Job.IsA(character.Aran1) {
		most += 200000
	}
	switch a.skill {
	case 21100004, skillBodyPressure: // Combo Smash
		most += 40000
	case 2321008, 2221007, 2121007: // Genesis, Blizzard, Meteor Shower
		most += 275000
	case 1121008, 1311001, 1311002: // Brandish, Spear and Pole Arm Crusher
		most += 40000
	case skillDragonRoar, skillSuperRoar:
		most += 250000
	case 4221007: // Boomerang Step
		most += 60000
	}
	var far []string
	s.srv.mu.Lock()
	if f := s.srv.fields[me.field()]; f != nil {
		for _, t := range a.targets {
			m := f.mob(t.oid)
			if m == nil {
				continue
			}
			dx, dy := float64(int(me.Position.X)-int(m.at.X)), float64(int(me.Position.Y)-int(m.at.Y))
			if distance := dx*dx + dy*dy; distance > most {
				far = append(far, fmt.Sprintf("Distance Sq to monster: %.1f SID: %d MID: %d", distance, a.skill, m.id))
			}
		}
	}
	s.srv.mu.Unlock()
	for _, reason := range far {
		s.autobanAlert(abDistanceHack, reason)
	}
}

// overLevel tells of a player that kills a monster 30 levels over its own.
// Port of the check of server/maps/MapleMap.java killMonster.
func (srv *Server) overLevel(p *Player, m *mob) func() {
	id, level := m.id, m.info.Level
	return func() {
		p.session.post(func(p *Player) {
			if level < p.Char.Level+30 || p.Char.IsGM() {
				return
			}
			name := ""
			if game, ok := srv.data.(*NPCs); ok {
				name = game.mobName(id)
			}
			p.session.autobanAlert(abGeneral, " for killing a "+name+" which is over 30 levels higher.")
		})
	}
}
