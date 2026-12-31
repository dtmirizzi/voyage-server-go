package channel

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Skills that attacks treat in a way of their own. Port of constants/skills.
const (
	skillHeal          = 2301002
	skillSacrifice     = 1311005
	skillMesoExplosion = 4211006
	skillShadowMeso    = 4111004
	skillSnipe         = 3221007
	skillPoisonBomb    = 14111006
	skillSharkWave     = 15111007
	skillVampire       = 14101006
	skillSoulBlade     = 11101004
	skillStormBreak    = 13101005
	skillBamboo        = 1009 // of every kind of beginner

	weaponSlot = -11
)

var (
	// chargedSkills say how long they were held.
	chargedSkills = []int32{22121000, 22151001, 2121001, 2221001, 2321001, 5201002, 5101004, 15101003, skillPoisonBomb}
	// chargeShown are those of which the others are told.
	chargeShown = []int32{22121000, 22151001, 2121001, 2221001, 2321001}
	// rapidShots are held down too: Hurricane, Piercing Arrow and Rapid Fire.
	rapidShots = []int32{3121004, 3221001, 5221004, 13111002}
	// finalAttacks follow another attack and reach more monsters than their data says.
	finalAttacks       = []int32{1200003, 1200002, 1100002, 1100003, 1300002, 1300003, 3100001, 3200001}
	cygnusFinalAttacks = []int32{11101002, 13101002}
	hiddenAranSkills   = []int32{21110007, 21110008, 21120009, 21120010}
	// touchSkills cost nothing: Body Pressure and Energy Charge.
	touchSkills = []int32{21101003, 5110001, 15100004}
	drainSkills = []int32{5111004, 15111001, skillVampire, 4101005}
	// luckSkills are Lucky Seven and Triple Throw.
	luckSkills = []int32{4001344, 14001004, 4121007}
	// barrages hit harder from the fifth blow on.
	barrages = []int32{5121007, 15111004}
	// thrownAlone need no projectile: Energy Orb, Spark, both Taunts and Shark Wave.
	thrownAlone = []int32{5121002, 15111006, 4221003, 4121003, skillSharkWave}
	// aranCombos need a combo count, which nobody has yet.
	aranCombos = []int32{21100004, 21110004, 21120006}
)

// isFinisher is the port of constants/game/GameConstants.java isFinisherSkill.
func isFinisher(skill int32) bool {
	return skill > 1111002 && skill < 1111007 || skill == 11111002 || skill == 11111003
}

type attackKind int

const (
	attackClose attackKind = iota
	attackRanged
	attackMagic
)

// attack is what a client says of its attack. Port of AttackInfo in
// net/server/channel/handlers/AbstractDealDamageHandler.java.
type attack struct {
	kind                     attackKind
	skill, level             int32
	effect                   *SkillEffect // nil for an attack without a skill
	reached                  int          // how many monsters, as the client counts them
	lines                    int          // blows for each of them
	display                  byte
	direction, stance, speed byte
	rangedDirection          byte
	charge                   int32
	targets                  []attackTarget
	bomb                     *packet.Point // where a Poison Bomb fell
	exploded                 []int32       // the mesos that a Meso Explosion blew up
	delay                    int16         // until it hits, of a Meso Explosion
	strike                   *strike       // what it does to monsters besides damage
}

// attackTarget is a monster and the damage of each blow. A critical one is less than 0: it
// is the damage with the top bit set.
type attackTarget struct {
	oid   int32
	delay int16 // until its drops fall, in milliseconds
	blows []int32
}

// total is the damage of all blows as Java adds it up, which takes 1 from a critical one.
func (t attackTarget) total() int32 {
	sum := int64(0)
	for _, b := range t.blows {
		if b < 0 {
			b += math.MaxInt32
		}
		sum += int64(b)
	}
	return int32(min(sum, math.MaxInt32)) // Java overflows
}

// parseAttack reads an attack. It fails for a skill the character does not have, as Java
// does.
//
// Damage is the client's business in this version of the game. Java only logs what is too
// much; here a negative number, which Java would take for a huge one, counts as a miss.
//
// Port of net/server/channel/handlers/AbstractDealDamageHandler.java parseDamage and
// parseMesoExplosion, without the checks.
func (s *session) parseAttack(p *packet.Reader, kind attackKind) (*attack, error) {
	a := &attack{kind: kind, speed: 4}
	p.Skip(1)
	counts := p.ReadUnsignedByte()
	a.reached, a.lines = int(counts>>4), int(counts&0xF)
	a.skill = p.ReadInt()
	if a.skill != 0 {
		skill, _ := s.player.Char.Skills.Get(a.skill)
		a.level = int32(skill.Level)
		if a.level == 0 && isPqSkillMap(s.player.Map.ID()) && isPqSkill(a.skill) {
			a.level = 1
		}
		effect, ok := s.srv.data.SkillEffect(a.skill, a.level)
		if !ok {
			return nil, fmt.Errorf("channel: attack with skill %d at level %d", a.skill, a.level)
		}
		a.effect = &effect
	} else if kind == attackMagic {
		return nil, fmt.Errorf("channel: magic attack without a skill")
	}
	if slices.Contains(chargedSkills, a.skill) {
		a.charge = p.ReadInt()
	}
	p.Skip(8)
	a.display, a.direction, a.stance = p.ReadUnsignedByte(), p.ReadUnsignedByte(), p.ReadUnsignedByte()
	exploding := a.skill == skillMesoExplosion
	switch {
	case exploding:
		p.Skip(6)
	case kind == attackRanged:
		p.Skip(1)
		a.speed = p.ReadUnsignedByte()
		p.Skip(1)
		a.rangedDirection = p.ReadUnsignedByte()
		p.Skip(7)
		if slices.Contains(rapidShots, a.skill) {
			p.Skip(4)
		}
	default:
		p.Skip(1)
		a.speed = p.ReadUnsignedByte()
		p.Skip(4)
	}

	limit := int64(math.MaxInt64)
	if kind != attackMagic && !exploding {
		limit = s.criticalOver(a)
	}
	for range a.reached {
		t := attackTarget{oid: p.ReadInt()}
		p.Skip(4 + 4 + 4) // where it is, and where it will be
		blows := a.lines
		if exploding {
			blows = int(max(p.ReadSignedByte(), 0))
		} else {
			t.delay = p.ReadShort()
		}
		for i := range blows {
			damage, over := max(p.ReadInt(), 0), limit
			if i > 3 && slices.Contains(barrages, a.skill) && limit < math.MaxInt32 {
				over <<= i - 3
			}
			if a.skill == skillSnipe {
				damage, over = 195000+rand.Int32N(5000), 0
			}
			if int64(damage) > over {
				damage |= math.MinInt32
			}
			t.blows = append(t.blows, damage)
		}
		p.Skip(4)
		if i := slices.IndexFunc(a.targets, func(o attackTarget) bool { return o.oid == t.oid }); i >= 0 {
			a.targets[i] = t // each monster counts once
		} else {
			a.targets = append(a.targets, t)
		}
	}
	if a.skill == skillPoisonBomb {
		p.Skip(4)
		at := p.ReadPos()
		a.bomb = &at
	}
	if exploding {
		p.Skip(4)
		for range max(p.ReadSignedByte(), 0) {
			a.exploded = append(a.exploded, p.ReadInt())
			p.Skip(1)
		}
		a.delay = p.ReadShort()
		for i := range a.targets {
			a.targets[i].delay = a.delay
		}
	}
	return a, nil
}

// criticalOver returns the damage above which a blow must be a critical one, which only some
// jobs deal. The client does not say.
//
// Not ported: that monsters weak to a skill's element are hit harder without that, buffs, and
// Shadow Web. It matters only to how the others see the number.
//
// Port of those parts of parseDamage that make up calcDmgMax for such a job.
func (s *session) criticalOver(a *attack) int64 {
	c := s.player.Char
	switch job := c.Job; {
	case job.IsA(character.Bowman), job.IsA(character.Thief), job.IsA(character.NightWalker1), job.IsA(character.WindArcher1),
		job == character.Aran3, job == character.Aran4, job == character.Marauder, job == character.Buccaneer:
	default:
		return math.MaxInt64
	}
	str, dex, luk, watk := s.fightingStats()
	limit := int64(0)
	if slices.Contains(luckSkills, a.skill) {
		limit = int64(float64(luk*5) * math.Ceil(float64(watk)/100))
	} else {
		limit = maxBaseDamage(c, str, dex, luk, watk)
	}
	if a.effect != nil {
		switch {
		case a.effect.FixDamage > 0:
			limit = int64(a.effect.FixDamage)
		case a.skill == skillShadowMeso:
			limit = int64(a.effect.MoneyCon) * 15
		default:
			limit = limit * int64(a.effect.Damage) / 100
		}
	}
	return limit
}

// fightingStats returns the character's stats with its equipment and what it shoots with.
// Port of client/Character.java reapplyLocalStats and recalcEquipStats; of the buffs only
// those of weapon attack are ported.
func (s *session) fightingStats() (str, dex, luk, watk int32) {
	c := s.player.Char
	str, dex, luk = c.Str, c.Dex, c.Luk
	for _, it := range c.Inventory(character.InventoryEquipped).Items() {
		if e := it.Equip; e != nil {
			str, dex, luk, watk = str+int32(e.Str), dex+int32(e.Dex), luk+int32(e.Luk), watk+int32(e.WAtk)
		}
	}
	switch { // Marksmanship
	case c.Job.IsA(character.Marksman):
		watk += s.skillEffect(3220004).X
	case c.Job.IsA(character.Bowmaster):
		watk += s.skillEffect(3120005).X
	}
	buffed, _ := s.player.buffValue(buffWAtk)
	watk += buffed
	if _, ok := s.player.buffValue(buffAranCombo); ok {
		watk += s.player.misc.comboWatk
	}
	if id, level := s.player.energySkill(); level > 0 && s.player.misc.energy == energyCharged {
		effect, _ := s.srv.data.SkillEffect(id, level)
		watk += effect.WAtk
	}
	if percent, ok := s.player.buffValue(buffMapleWarrior); ok {
		str, dex, luk = str+c.Str*percent/100, dex+c.Dex*percent/100, luk+c.Luk*percent/100
	}
	blessing, _ := c.Skills.Get(c.Job.Type()*10000000 + 12)
	watk += int32(blessing.Level)
	if game := s.npcTalk().game(); game != nil {
		weapon := weaponKind(c)
		for _, it := range useItems(c) {
			if it.Quantity > 0 && shoots(weapon, it.ItemID) {
				watk += int32(game.book.itemInfo(it.ItemID).stats.WAtk)
				break
			}
		}
	}
	return str, dex, luk, watk
}

// maxBaseDamage is the port of client/Character.java calculateMaxBaseDamage.
func maxBaseDamage(c *character.Character, str, dex, luk, watk int32) int64 {
	most := func(factor float64, first, second, watk int32) int64 {
		return int64(math.Ceil((factor*float64(first) + float64(second)) / 100 * float64(watk)))
	}
	kind := weaponKind(c)
	switch kind {
	case 0:
		if c.Job.IsA(character.Pirate) || c.Job.IsA(character.ThunderBreaker1) {
			factor := 4.2
			if c.Job%100 == 0 {
				factor = 3
			}
			return most(factor, str, dex, min((2*c.Level+31)/3, 31))
		}
		return 1
	case weaponBow:
		return most(3.4, dex, str, watk)
	case weaponCrossbow, weaponGun:
		return most(3.6, dex, str, watk)
	case weaponClaw:
		return most(3.6, luk, dex+str, watk)
	case weaponDagger:
		if c.Job.IsA(character.Thief) {
			return most(3.6, luk, dex+str, watk)
		}
	}
	return most(weaponFactors[kind], str, dex, watk)
}

// The kinds of weapons, which are part of their item id.
const (
	weaponDagger   = 33
	weaponBow      = 45
	weaponCrossbow = 46
	weaponClaw     = 47
	weaponGun      = 49
)

// weaponFactors is the port of client/inventory/WeaponType.java for the weapons that hit with
// strength, by kind as getWeaponType in server/ItemInformationProvider.java has them.
var weaponFactors = map[int32]float64{
	30: 4, 31: 4.4, 32: 4.4, weaponDagger: 4, 37: 3.6, 38: 3.6, 40: 4.6, 41: 4.8, 42: 4.8, 43: 5, 44: 5, 48: 4.8,
}

// weaponKind returns the kind of weapon the character holds, 0 for none.
func weaponKind(c *character.Character) int32 {
	if it := c.Inventory(character.InventoryEquipped).Item(weaponSlot); it != nil {
		return it.ItemID / 10000 % 100
	}
	return 0
}

// shoots reports whether an item is what a kind of weapon shoots with.
func shoots(weapon, itemID int32) bool {
	switch weapon {
	case weaponBow:
		return itemID/1000 == 2060
	case weaponCrossbow:
		return itemID/1000 == 2061
	case weaponClaw:
		return isThrowingStar(itemID)
	case weaponGun:
		return itemID/10000 == 233
	}
	return false
}

func isThrowingStar(itemID int32) bool { return itemID/10000 == 207 }

// useItems returns the items of the use inventory by slot.
func useItems(c *character.Character) []*character.Item {
	return bySlot(c.Inventory(character.InventoryUse))
}

func bySlot(inv *character.Inventory) []*character.Item {
	items := slices.Clone(inv.Items())
	slices.SortFunc(items, func(a, b *character.Item) int { return int(a.Position) - int(b.Position) })
	return items
}

// skillEffect returns what a skill of the player does, all zero if it does not have it.
func (s *session) skillEffect(id int32) SkillEffect {
	skill, _ := s.player.Char.Skills.Get(id)
	if skill.Level <= 0 {
		return SkillEffect{}
	}
	effect, _ := s.srv.data.SkillEffect(id, int32(skill.Level))
	return effect
}

// handleAttack shows an attack to the others, and hits the monsters it names.
//
// Not ported, as there is none of it yet: the buffs of attacks, so neither combo orbs, which
// finishers need, nor energy, Shadow Partner and the like; what skills do to monsters other than damage; drops
// and with them Steal and Pickpocket; summons and mists.
//
// Port of handlePacket in net/server/channel/handlers/CloseRangeDamageHandler.java and
// MagicDamageHandler.java.
func (s *session) handleAttack(p *packet.Reader, kind attackKind) error {
	a, err := s.parseAttack(p, kind)
	if err != nil {
		return err
	}
	bamboo := a.skill%10000000 == skillBamboo
	if bamboo && kind == attackClose && s.npcTalk().dojoEnergy < dojoEnergyFull {
		return nil
	}
	if a.reached > 0 {
		s.gainDojoEnergy(s.srv.cfg.game().DojoEnergyAttack)
	}
	if kind == attackRanged {
		s.shoot(a)
		return nil
	}
	s.showAttack(a, 0)
	if a.skill == skillSacrifice && s.player.Char.HP > 0 && len(a.targets) > 0 && len(a.targets[0].blows) > 0 {
		hp := int64(a.targets[0].blows[0]) * int64(a.effect.X) / 100
		s.changePools(-int32(min(hp, int64(s.player.Char.HP)-1)), 0)
	}
	if kind == attackClose && !s.afterMelee(a) {
		return nil
	}
	if bamboo && kind == attackClose {
		s.useDojoEnergy()
	} else if isRage(a.skill) && kind == attackClose {
		if !s.useRage() {
			return nil
		}
	} else if !s.startCooldown(a) {
		return nil
	}
	s.applyAttack(a)
	if kind == attackMagic {
		s.eatMP(a)
	}
	return nil
}

// shoot is handleAttack for a ranged attack, which takes something to shoot with.
// Port of net/server/channel/handlers/RangedAttackHandler.java handlePacket.
func (s *session) shoot(a *attack) {
	if slices.Contains(aranCombos, a.skill) {
		s.showAttack(a, 0)
		return
	}
	if slices.Contains(thrownAlone, a.skill) {
		s.showAttack(a, 0)
		s.applyAttack(a)
		return
	}
	c := s.player.Char
	weapon := c.Inventory(character.InventoryEquipped).Item(weaponSlot)
	if weapon == nil {
		return
	}
	bullets, used := int16(1), int16(1)
	if e := a.effect; e != nil {
		bullets = int16(e.BulletCount)
		if a.skill == skillShadowMeso {
			bullets = 0
			s.throwMesos(e.MoneyCon)
		}
		used = bullets
		if e.BulletConsume != 0 {
			used = int16(e.BulletConsume)
		}
	}
	// Shadow Partner throws twice as many. Soul Arrow and Shadow Stars take none.
	if _, ok := s.player.buffValue(buffShadowpartner); ok {
		bullets, used = bullets*2, used*2
	}
	_, arrows := s.player.buffValue(buffSoulArrow)
	_, stars := s.player.buffValue(buffShadowClaw)
	ammo := findAmmo(c, weapon.ItemID, bullets)
	free := slices.Contains([]int32{skillSoulBlade, skillSharkWave, skillVampire}, a.skill)
	if ammo == nil && !arrows && !free && a.skill != skillShadowMeso && a.skill != skillStormBreak {
		return
	}
	shown := int32(0)
	if ammo != nil {
		if shown = ammo.ItemID; isThrowingStar(shown) {
			for _, it := range bySlot(c.Inventory(character.InventoryCash)) {
				if it.ItemID/1000 == 5021 { // it changes how the stars look
					shown = it.ItemID
					break
				}
			}
		} else if arrows || free || slices.Contains([]int32{3111004, 3211004, skillStormBreak}, a.skill) {
			shown = 0
		}
		if !free && !arrows && !stars {
			s.useUp(ammo, used)
		}
	}
	s.showAttack(a, shown)
	if s.startCooldown(a) {
		s.applyAttack(a)
	}
	if a.reached > 0 {
		if b := s.player.best(buffDarkSight); b != nil && b.source != 9101004 {
			s.revealed([]int32{14100005}, buffDarkSight)
		}
		if _, ok := s.player.buffValue(buffWindWalk); ok {
			s.revealed([]int32{13101006}, buffWindWalk)
		}
	}
}

// findAmmo returns the first item the weapon can shoot with, or nil.
func findAmmo(c *character.Character, weaponID int32, quantity int16) *character.Item {
	const magicalMitten = 1472063 // a claw for arrows
	kind := weaponID / 10000 % 100
	for _, it := range useItems(c) {
		id, level := it.ItemID, int32(0)
		if weaponID == magicalMitten {
			if !shoots(weaponBow, id) && !shoots(weaponCrossbow, id) {
				continue
			}
		} else if !shoots(kind, id) {
			continue
		}
		switch {
		case id == 2070007, id == 2070018, id == 2331000, id == 2332000: // Hwabi, Balanced Fury and the capsules
			level = 70
		case id == 2070016: // Crystal Ilbi
			level = 50
		case kind == weaponGun:
			level = id%10*20 + 10
		}
		if it.Quantity >= quantity && c.Level >= level {
			return it
		}
	}
	return nil
}

// throwMesos takes what Shadow Meso costs, or all there is.
func (s *session) throwMesos(cost int32) {
	c := s.player.Char
	if cost >= 2 {
		cost += rand.Int32N(cost / 2)
	}
	if cost = min(cost, c.Meso); cost <= 0 {
		return
	}
	c.Meso -= cost
	s.send(statChanged(s.player, false, statValue{character.StatMeso, c.Meso}))
}

// useUp takes some of an item. Throwing stars and bullets stay when there are none left.
// Port of client/inventory/manipulator/InventoryManipulator.java removeFromSlot for an item
// that is consumed.
func (s *session) useUp(it *character.Item, quantity int16) {
	keep := character.IsRechargeable(it.ItemID)
	if err := s.player.Char.Inventory(it.InventoryType()).RemoveItem(it.Position, quantity, keep); err != nil {
		s.log.Error("could not use an item", "item", it.ItemID, "err", err)
		return
	}
	s.player.unsaved = true
	change := &character.ModifyInventory{Mode: inventoryQuantity, Item: it}
	if it.Quantity == 0 && !keep {
		change.Mode = inventoryRemove
	}
	s.send(s.srv.inventoryChange(s.player, false, change))
}

// startCooldown reports whether the attack's skill may be used, and then begins its cooldown
// if it has one.
func (s *session) startCooldown(a *attack) bool {
	if a.effect == nil || a.effect.Cooldown <= 0 {
		return true
	}
	if s.cooling(a.skill) {
		return false
	}
	s.addCooldown(a.skill, a.effect.Cooldown)
	return true
}

// applyAttack pays for the attack's skill and hits the monsters. As in Java, one that can't
// be paid for still hits.
// Port of net/server/channel/handlers/AbstractDealDamageHandler.java applyAttack.
func (s *session) applyAttack(a *attack) {
	me := s.player
	alive := me.Char.HP > 0
	if a.effect != nil {
		most := int(a.effect.MobCount)
		switch {
		case a.skill == skillHeal:
		case !alive:
			s.send(chat.EnableActions())
		case slices.Contains(touchSkills, a.skill):
		case slices.Contains(cygnusFinalAttacks, a.skill): // paid for already
			most = 15
		default:
			s.payFor(a.effect)
			s.attackSkill(a)
			if slices.Contains(finalAttacks, a.skill) {
				most = 15
			} else if slices.Contains(hiddenAranSkills, a.skill) {
				most = 12
			}
		}
		if a.reached > most {
			s.log.Warn("an attack on too many monsters", "character", me.Char.ID, "skill", a.skill, "monsters", a.reached)
			return
		}
	}
	if !alive {
		return
	}
	s.beforeHits(a)
	healed := int32(0)
	maxHP, _ := me.maxPools()
	a.strike = s.planStrike(a)
	for _, r := range s.srv.hitMobs(me, a, func(mobMaxHP int32, total int64) {
		if slices.Contains(drainSkills, a.skill) {
			part := min(total*int64(a.effect.X)/100, int64(maxHP/2), int64(mobMaxHP))
			healed = min(healed+int32(part), maxPool)
		}
	}) {
		r.give()
	}
	if healed > 0 {
		s.changePools(healed, 0)
	}
	total := int64(0)
	for _, t := range a.targets {
		total += int64(max(t.total(), 0))
	}
	s.comboDrain(total)
}

// payFor takes what using a skill costs, if the player can pay. A game master always can.
// Port of the part of server/StatEffect.java applyTo that attacks need.
func (s *session) payFor(e *SkillEffect) {
	c := s.player.Char
	if e.ItemConNo > 0 {
		inv := c.Inventory(character.ItemInventoryType(e.ItemCon))
		if inv == nil || inv.CountByID(e.ItemCon) < int(e.ItemConNo) {
			s.send(chat.EnableActions())
			return
		}
		left := int16(e.ItemConNo)
		for _, it := range inv.ListByID(e.ItemCon) {
			if n := min(left, it.Quantity); n > 0 {
				left -= n
				s.useUp(it, n)
			}
		}
	}
	mp := s.mpCost(e.MPCon)
	if (e.HPCon != 0 && c.HP <= e.HPCon || c.MP < mp) && !c.IsGM() {
		s.send(chat.EnableActions())
		return
	}
	s.changePools(-min(e.HPCon, c.HP-1), -mp)
}

// changePools adds to the HP and MP, within their limits, and tells the client.
// Port of client/AbstractCharacterObject.java addMPHP.
func (s *session) changePools(hp, mp int32) {
	c := s.player.Char
	c.HP, c.MP = min(c.HP+hp, maxPool), max(c.MP+mp, 0)
	s.player.clampPools()
	s.player.publishPosition() // whether it lives
	s.send(statChanged(s.player, true, statValue{character.StatHP, c.HP}, statValue{character.StatMP, c.MP}))
}

// showAttack shows the others on the map an attack.
func (s *session) showAttack(a *attack, projectile int32) {
	w := attackShown(s.player, a, projectile, s.weaponMastery(a.kind == attackRanged))
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.othersOnMap(s.player, func(o *member, _ *view) { o.send(w) })
}

// weaponMastery is what the others' clients pick the trail of a swing by.
// Port of client/Character.java getWeaponMastery.
func (s *session) weaponMastery(ranged bool) int32 {
	c := s.player.Char
	of := func(ids ...int32) int32 { // of the first one it has
		for _, id := range ids {
			if m := s.skillEffect(id).Mastery; m != 0 {
				return m
			}
		}
		return 0
	}
	cygnus := c.Job/1000 == 1
	kind := weaponKind(c)
	if ranged != (kind >= weaponBow && kind <= weaponClaw || kind == weaponGun) {
		return 0
	}
	switch kind {
	case 30, 40:
		return of(1100000, 1200000, 11100000)
	case 31, 41:
		return of(1100001)
	case 32, 42:
		return of(1200001)
	case weaponDagger:
		return of(4200000)
	case 43:
		return of(1300000) + of(1321007)
	case 44:
		if c.Job/100 == 21 || c.Job == character.Legend {
			return of(21120001, 21100000)
		}
		return of(1300001) + of(1321007)
	case weaponBow:
		if cygnus {
			return of(13110003, 13100000)
		}
		return of(3120005, 3100000)
	case weaponCrossbow:
		return of(3220004, 3200000)
	case weaponClaw:
		if cygnus {
			return of(14100000)
		}
		return of(4100000)
	case 48:
		if cygnus {
			return of(15100001)
		}
		return of(5100001)
	case weaponGun:
		return of(5200000)
	}
	return 0
}

// attackShown is the port of tools/PacketCreator.java closeRangeAttack, rangedAttack,
// magicAttack and addAttackBody.
func attackShown(p *Player, a *attack, projectile, mastery int32) *packet.Writer {
	op := map[attackKind]opcodes.SendOpcode{
		attackClose: opcodes.Send_CLOSE_RANGE_ATTACK, attackRanged: opcodes.Send_RANGED_ATTACK, attackMagic: opcodes.Send_MAGIC_ATTACK,
	}[a.kind]
	w := packet.NewOpcodeWriter(op)
	w.WriteInt(p.Char.ID)
	w.WriteByteInt(len(a.targets)<<4 | a.lines)
	w.WriteByteInt(int(p.Char.Level))
	w.WriteByteInt(int(a.level))
	if a.level > 0 {
		w.WriteInt(a.skill)
	}
	stance := a.stance
	if a.kind == attackRanged && slices.Contains(rapidShots, a.skill) {
		stance = a.rangedDirection
	}
	w.WriteBytes([]byte{a.display, a.direction, stance, a.speed})
	w.WriteByteInt(int(mastery))
	w.WriteInt(projectile)
	for _, t := range a.targets {
		w.WriteInt(t.oid)
		w.WriteByteInt(0)
		if a.skill == skillMesoExplosion {
			w.WriteByteInt(len(t.blows))
		}
		for _, b := range t.blows {
			w.WriteInt(b)
		}
	}
	switch {
	case a.kind == attackRanged:
		w.WriteInt(0)
	case a.kind == attackMagic && slices.Contains(chargeShown, a.skill):
		w.WriteInt(a.charge)
	}
	return w
}

// skillCooldown says for how many seconds a skill can't be used.
// Port of tools/PacketCreator.java skillCooldown.
func skillCooldown(skill, seconds int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_COOLDOWN)
	w.WriteInt(skill)
	w.WriteShort(int(seconds))
	return w
}
