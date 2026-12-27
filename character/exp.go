package character

import (
	"math"
	"time"
)

// expTable is what each level needs, by level. Index 0 is a filler.
// Port of constants/game/ExpTable.java exp.
var expTable = [...]int32{
	15, 15, 34, 57, 92, 135, 372, 560, 840, 1144,
	1242, 1573, 2144, 2800, 3640, 4700, 5893, 7360, 9144, 11120,
	13477, 16268, 19320, 22880, 27008, 31477, 36600, 42444, 48720, 55813,
	63800, 86784, 98208, 110932, 124432, 139372, 155865, 173280, 192400, 213345,
	235372, 259392, 285532, 312928, 342624, 374760, 408336, 445544, 483532, 524160,
	567772, 598886, 631704, 666321, 702836, 741351, 781976, 824828, 870028, 917625,
	967995, 1021041, 1076994, 1136013, 1198266, 1263930, 1333194, 1406252, 1483314, 1564600,
	1650340, 1740778, 1836173, 1936794, 2042930, 2154882, 2272970, 2397528, 2528912, 2667496,
	2813674, 2967863, 3130502, 3302053, 3483005, 3673873, 3875201, 4087562, 4311559, 4547832,
	4797053, 5059931, 5337215, 5629694, 5938202, 6263614, 6606860, 6968915, 7350811, 7753635,
	8178534, 8626718, 9099462, 9598112, 10124088, 10678888, 11264090, 11881362, 12532461, 13219239,
	13943653, 14707765, 15513750, 16363902, 17260644, 18206527, 19204245, 20256637, 21366700, 22537594,
	23772654, 25075395, 26449526, 27898960, 29427822, 31040466, 32741483, 34535716, 36428273, 38424542,
	40530206, 42751262, 45094030, 47565183, 50171755, 52921167, 55821246, 58880250, 62106888, 65510344,
	69100311, 72887008, 76881216, 81094306, 85594273, 90225770, 95170142, 100385466, 105886589, 111689174,
	117809740, 124265714, 131075474, 138258410, 145834970, 153826726, 162256430, 171148082, 180526997, 190419876,
	200854885, 211861732, 223471711, 223471711, 248635353, 262260570, 276632449, 291791906, 307782102, 324648562,
	342439302, 361204976, 380999008, 401877754, 423900654, 447130410, 471633156, 497478653, 524740482, 553496261,
	583827855, 615821622, 649568646, 685165008, 722712050, 762316670, 804091623, 848155844, 894634784, 943660770,
	995373379, 1049919840, 1107455447, 1168144006, 1232158297, 1299680571, 1370903066, 1446028554, 1525246918, 1608855764,
	1697021059,
}

// equipExpTable is what each item level needs.
// Port of constants/game/ExpTable.java equip.
var equipExpTable = [...]int32{
	1, 15, 19, 23, 35, 43, 98, 188, 237, 280,
	304, 331, 571, 656, 840, 1060, 1193, 1467, 1784, 1976,
	2357, 2791, 3052, 3560, 4128, 4469, 5123, 5844, 6276, 7093,
	10000,
}

// petExpTable is what each pet level needs.
// Port of constants/game/ExpTable.java pet.
var petExpTable = [...]int32{
	1, 1, 3, 6, 14, 31, 60, 108, 181, 287,
	434, 632, 891, 1224, 1642, 2161, 2793, 3557, 4467, 5542,
	6801, 8263, 9950, 11882, 14084, 16578, 19391, 22547, 26074, 30000,
	2147483647,
}

// mountExpTable is what each mount level needs.
// Port of constants/game/ExpTable.java mount.
var mountExpTable = [...]int32{
	1, 24, 50, 105, 134, 196, 254, 263, 315, 367,
	430, 543, 587, 679, 725, 897, 1146, 1394, 1701, 2247,
	2543, 2898, 3156, 3313, 3584, 3923, 4150, 4305, 4550,
}

// ExpNeededForLevel returns the exp to get from level to the next, 2000000000 past
// level 200. Like Java, it panics on a negative level.
// Port of constants/game/ExpTable.java getExpNeededForLevel.
func ExpNeededForLevel(level int32) int32 {
	if level > 200 {
		return 2000000000
	}
	return expTable[level]
}

// TamenessNeededForLevel returns the closeness a pet level needs. It panics past level 30.
// Port of constants/game/ExpTable.java getTamenessNeededForLevel.
func TamenessNeededForLevel(level int32) int32 { return petExpTable[level] }

// MountExpNeededForLevel returns the exp a mount level needs. It panics past level 28.
// Port of constants/game/ExpTable.java getMountExpNeededForLevel.
func MountExpNeededForLevel(level int32) int32 { return mountExpTable[level] }

// EquipExpNeededForLevel returns the exp an item level needs. It panics past level 30.
// Port of constants/game/ExpTable.java getEquipExpNeededForLevel.
func EquipExpNeededForLevel(level int32) int32 { return equipExpTable[level] }

// MaxClassLevel returns the highest level of j's class.
// Port of client/Character.java getMaxClassLevel.
func (j Job) MaxClassLevel() int32 {
	if j.IsCygnus() {
		return 120
	}
	return 200
}

// MaxJobLevel returns the level at which j has to advance.
// Port of constants/game/GameConstants.java getJobMaxLevel.
func (j Job) MaxJobLevel() int32 {
	switch j.Branch() {
	case 0:
		return 10
	case 1:
		return 30
	case 2:
		return 70
	case 3:
		return 120
	default:
		return j.MaxClassLevel()
	}
}

// MaxLevel returns the level a character of job j stops gaining exp at. enforceJobRange
// is config.yaml's USE_ENFORCE_JOB_LEVEL_RANGE.
// Port of client/Character.java getMaxLevel.
func (j Job) MaxLevel(enforceJobRange bool) int32 {
	if !enforceJobRange || j.IsGM() {
		return j.MaxClassLevel()
	}
	return j.MaxJobLevel()
}

// GainExp adds exp, or takes it when gain is negative, and levels up as far as it
// goes. equip and party are the bonus shares. It does nothing from maxLevel up.
// levelUp is called for each level and must raise c.Level, normally through c.LevelUp;
// nil means c.LevelUp(true).
// Port of client/Character.java gainExpInternal, without its packets and exp log.
func (c *Character) GainExp(gain int64, equip, party, maxLevel int32, levelUp func()) {
	if levelUp == nil {
		levelUp = func() { c.LevelUp(true) }
	}
	for c.Level < maxLevel {
		total := max(gain+int64(equip)+int64(party), -int64(c.Exp))
		leftover := int64(0)
		if next := int64(c.Exp) + total; next > math.MaxInt32 {
			total = math.MaxInt32 - int64(c.Exp)
			leftover = next - math.MaxInt32
		}
		c.Exp += int32(total)
		for c.Exp >= ExpNeededForLevel(c.Level) {
			levelUp()
			if c.Level == maxLevel {
				c.Exp = 0
				break
			}
		}
		if leftover <= 0 {
			c.LastExpGainTime = time.Now()
			return
		}
		gain = leftover // as in Java, equip and party count again
	}
}

// LevelUp raises the level by one, up to the class's highest, and takes the exp for it
// if takeExp is set. The AP, HP and MP of the level are separate: see LevelUpAP,
// StarterStats and LevelUpHPMP, which go by the level before this call.
// Port of the level and exp part of client/Character.java levelUp.
func (c *Character) LevelUp(takeExp bool) {
	if takeExp {
		c.Exp = max(c.Exp-ExpNeededForLevel(c.Level), 0)
	}
	c.Level++
	if limit := c.Job.MaxClassLevel(); c.Level >= limit {
		c.Exp = 0
		c.Level = limit
	}
}

// LevelUpAP returns the AP for leaving the current level.
// Port of the AP part of client/Character.java levelUp.
func (c *Character) LevelUpAP() int32 {
	if c.Job.IsCygnus() && c.Level > 10 {
		if c.Level <= 17 {
			return 7
		}
		if c.Level < 77 {
			return 6
		}
	}
	return 5
}

// StarterStats returns how the AP of the current level is spent for a beginner, who
// cannot do it, and whether it is. It applies when config.yaml's
// USE_AUTOASSIGN_STARTERS_AP is on.
// Port of the auto-assign part of client/Character.java levelUp.
func (c *Character) StarterStats() (str, dex int32, ok bool) {
	switch {
	case !c.Job.IsBeginner() || c.Level >= 11:
		return 0, 0, false
	case c.Level < 6:
		return 5, 0, true
	default:
		return 4, 1, true
	}
}

// Range is an inclusive range to roll in.
type Range struct{ Min, Max int32 }

// LevelUpHPMP returns the max HP and max MP a job gains per level, before the bonuses
// from skills and INT. As in Java, Evan and Maple Leaf Brigadier gain nothing.
// Port of the HP and MP part of client/Character.java levelUp.
func (j Job) LevelUpHPMP() (hp, mp Range) {
	switch {
	case j.IsBeginner():
		return Range{12, 16}, Range{10, 12}
	case j.IsA(Warrior) || j.IsA(DawnWarrior1):
		return Range{24, 28}, Range{4, 6}
	case j.IsA(Magician) || j.IsA(BlazeWizard1):
		return Range{10, 14}, Range{22, 24}
	case j.IsA(Bowman) || j.IsA(Thief) || (j > 1299 && j < 1500):
		return Range{20, 24}, Range{14, 16}
	case j.IsA(GM):
		return Range{30000, 30000}, Range{30000, 30000}
	case j.IsA(Pirate) || j.IsA(ThunderBreaker1):
		return Range{22, 28}, Range{18, 23}
	case j.IsA(Aran1):
		return Range{44, 48}, Range{4, 8}
	}
	return Range{}, Range{}
}
