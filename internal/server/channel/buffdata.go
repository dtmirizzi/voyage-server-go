package channel

import (
	"fmt"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/data"
)

// What the levels of a skill give, read as server/StatEffect.java loadFromData does, with the
// options of config.yaml that matter to it: USE_ULTRA_NIMBLE_FEET and USE_ULTRA_RECOVERY are
// off.

// How a summon moves. Port of server/maps/SummonMovementType.java.
const (
	summonStationary   = 0
	summonFollow       = 1
	summonCircleFollow = 3
	summonNone         = -1
)

// summonMovement is the port of server/StatEffect.java getSummonMovementType.
func summonMovement(id int32) int {
	switch id {
	case 3111002, 3211002, 13111004, 5211001, 5220002:
		return summonStationary
	case 3111005, 3211005, 2311006, 3221005, 3121006,
		5211002:
		return summonCircleFollow
	case 1321007, 2121005, 2221005, 2321003, 11001004,
		12001004, 12111004, 13001004, 14001005, 15001004:
		return summonFollow
	}
	return summonNone
}

// spell is what of a level of a skill matters to casting it, beyond its cost.
type spell struct {
	buff     bool // it lasts, so it can reach a party
	length   time.Duration
	area     bool // it has lt and rb
	lt, rb   data.Point
	prop     float64
	x, y     int32
	hp, mp   int32
	hpR, mpR float64
}

// spellData is a GameData that says so.
type spellData interface {
	Spell(id, level int32) (spell, bool)
}

func (a *Assets) skillLevelNode(id, level int32) (skill, n *data.Node) {
	skill = a.skillNode(id)
	if skill == nil || level <= 0 {
		return skill, nil
	}
	return skill, skill.ChildByPath(fmt.Sprintf("level/%d", level))
}

// Spell implements spellData.
func (a *Assets) Spell(id, level int32) (spell, bool) {
	skill, n := a.skillLevelNode(id, level)
	if n == nil {
		return spell{}, false
	}
	get := func(name string, def int) int32 { return int32(data.GetIntConvertPath(name, n, def)) }
	s := spell{
		buff: isBuffSkill(id, skill), prop: float64(get("prop", 100)) / 100,
		x: get("x", 0), y: get("y", 0), hp: get("hp", 0), mp: get("mp", 0),
		hpR: float64(get("hpR", 0)) / 100, mpR: float64(get("mpR", 0)) / 100,
		length: time.Duration(max(get("time", -1), 0)) * time.Second,
	}
	if lt, rb := n.ChildByPath("lt"), n.ChildByPath("rb"); lt != nil && rb != nil {
		s.area, s.lt, s.rb = true, data.GetPoint(lt), data.GetPoint(rb)
	}
	return s, true
}

// Spell passes the question on to the data that conversations are added to.
func (n *NPCs) Spell(id, level int32) (spell, bool) {
	if d, ok := n.GameData.(spellData); ok {
		return d.Spell(id, level)
	}
	return spell{}, false
}

// isBuffSkill is the port of client/SkillFactory.java loadFromData's isBuff.
func isBuffSkill(id int32, skill *data.Node) bool {
	if kind := skill.ChildByPath("skillType"); kind != nil && data.GetInt(kind) != -1 {
		return data.GetInt(kind) == 2
	}
	if slices.Contains(listedBuffSkills, id) {
		return true
	}
	if slices.Contains(notBuffSkills, id) {
		return false
	}
	if action := skill.ChildByPath("action"); action != nil && data.GetStringPathDefault("0", action, "") == "alert2" {
		return true
	}
	return skill.ChildByPath("effect") != nil && skill.ChildByPath("hit") == nil && skill.ChildByPath("ball") == nil
}

// SkillBuff returns how long a skill's buff lasts and its stats: none for a skill that is
// neither a buff nor summons. What a skill does to monsters is not a stat of its caster's.
// Port of server/StatEffect.java loadFromData.
func (a *Assets) SkillBuff(id, level int32) (time.Duration, []statup) {
	skill, n := a.skillLevelNode(id, level)
	if n == nil {
		return 0, nil
	}
	summons := summonMovement(id) != summonNone
	lasts := isBuffSkill(id, skill)
	if !lasts && !summons {
		return 0, nil
	}
	get := func(name string) int32 { return int32(data.GetIntConvertPath(name, n, 0)) }
	seconds := int32(data.GetIntConvertPath("time", n, -1))
	if seconds <= 0 {
		return 0, nil
	}
	var stats []statup
	add := func(stat buffStat, v int32) { stats = append(stats, statup{stat, v}) }
	if v := get("barrier"); v != 0 {
		add(buffAura, v)
	}
	switch {
	case summons:
	case isMapChair(id):
		add(buffMapChair, 1)
	default:
		stats = append(stats, plainStats(get)...)
	}
	for _, s := range skillStats {
		if slices.Contains(s.skills, id) {
			x := get("x")
			switch s.value {
			case statX:
				add(s.stat, x)
			case statY:
				add(s.stat, get("y"))
			case statOne:
				add(s.stat, 1)
			case statSource:
				add(s.stat, id)
			case statProp:
				add(s.stat, int32(data.GetIntConvertPath("prop", n, 100)))
			case statSharpEyes:
				add(s.stat, x<<8|get("y"))
			case statZero:
				add(s.stat, 0)
			case statHundred:
				add(s.stat, 100)
			case statLength:
				add(s.stat, seconds*1000)
			}
		}
	}
	if morph := get("morph"); morph > 0 {
		add(buffMorph, morph)
	}
	return time.Duration(seconds) * time.Second, stats
}

func isMapChair(id int32) bool {
	return id == 100 || id == 10000100 || id == 20000100
}

// statValueOf says where the value of a stat of a skill comes from.
type statValueOf int

const (
	statX statValueOf = iota
	statY
	statOne
	statZero
	statHundred
	statSource // the skill's id
	statProp
	statSharpEyes
	statLength // the duration in milliseconds
)

// skillStats is the port of the switch over the skills in server/StatEffect.java
// loadFromData, in the order that keeps each skill's stats as Java lists them.
var skillStats = []struct {
	stat   buffStat
	value  statValueOf
	skills []int32
}{
	{buffRecovery, statX, []int32{1001, 10001001, 20001001, 20011001}},
	{buffEcho, statX, []int32{1005, 10001005, 20001005, 20011005}},
	{buffMonsterRiding, statSource, []int32{5221006}},
	{buffDivineBody, statOne, []int32{1010, 10001010, 20001010, 20011010}},
	{buffPowerguard, statX, []int32{1101007, 1201007}},
	{buffHyperbodyhp, statX, []int32{1301007, 9001008, 9101008}},
	{buffHyperbodymp, statY, []int32{1301007, 9001008, 9101008}},
	{buffCombo, statOne, []int32{1111002, 11111001}},
	{buffWkCharge, statX, []int32{
		1211004, 1211006, 1211008, 1211003,
		1211005, 1211007, 1221004, 1221003,
		11111007, 15101006}},
	{buffDragonblood, statX, []int32{1311008}},
	{buffStance, statProp, []int32{1121002, 1221002, 1321002, 21121003}},
	{buffFinalattack, statX, []int32{11101002}},
	{buffWindFinalAttack, statX, []int32{13101002}},
	{buffMagicGuard, statX, []int32{2001002, 12001001, 22111001}},
	{buffInvincible, statX, []int32{2301003}},
	{buffHolySymbol, statX, []int32{2311003, 9101002}},
	{buffInfinity, statX, []int32{2121004, 2221004, 2321004}},
	{buffManaReflection, statOne, []int32{2121002, 2221002, 2321002}},
	{buffHolyShield, statX, []int32{2321005}},
	{buffElementalReset, statX, []int32{12101005, 22121001}},
	{buffMagicShield, statX, []int32{22131001}},
	{buffMagicResistance, statX, []int32{22151003}},
	{buffSlow, statX, []int32{22141003}},
	{buffSoulArrow, statX, []int32{22141003, 2311002, 3101004, 3201004, 13101003}},
	{buffPuppet, statOne, []int32{3111002, 3211002, 13111004, 5211001, 5220002}},
	{buffConcentrate, statX, []int32{3121008}},
	{buffHamstring, statX, []int32{3121007}},
	{buffBlind, statX, []int32{3221006}},
	{buffSharpEyes, statSharpEyes, []int32{3121002, 3221002}},
	{buffWindWalk, statX, []int32{13101006}},
	{buffDarkSight, statX, []int32{13101006, 4001003, 14001003}},
	{buffMesoup, statX, []int32{4111001}},
	{buffShadowpartner, statX, []int32{4111002, 14111000}},
	{buffMesoguard, statX, []int32{4211005}},
	{buffPickpocket, statX, []int32{4211003}},
	{buffShadowClaw, statZero, []int32{4121006}},
	{buffDash2, statX, []int32{5001005, 15001003, 1014, 1001015}},
	{buffDash, statY, []int32{5001005, 15001003, 1014, 1001015}},
	{buffSpeedInfusion, statX, []int32{5221010, 5121009, 15111005}},
	{buffHomingBeacon, statX, []int32{5211006, 5220011}},
	{buffSpark, statX, []int32{15111006}},
	{buffBooster, statX, []int32{
		21001003, 1101005, 1101004, 1201005, 1201004,
		1301005, 1301004, 3101002, 3201002,
		4101003, 4201002, 2111005, 2211005,
		5101006, 5201003, 11101001, 12101004,
		13101001, 14101002, 15101002, 22141002,
		1011, 10001011, 20001011}},
	{buffMapleWarrior, statX, []int32{
		1121000, 1221000, 1321000, 2121000,
		2221000, 2321000, 3121000, 3221000,
		4121000, 4221000, 5221000, 5121000,
		21121000, 22171000}},
	{buffSummon, statOne, []int32{
		3111005, 3211005, 2121005, 3221005, 2311006,
		3121006, 2221005, 2321003, 1321007, 5211002, 11001004,
		12001004, 13001004, 14001005, 15001004, 12111004}},
	{buffAranCombo, statHundred, []int32{22161002, 21000000}},
	{buffComboBarrier, statX, []int32{21120007}},
	{buffComboDrain, statX, []int32{21100005}},
	{buffSmartKnockback, statX, []int32{21111001}},
	{buffBodyPressure, statX, []int32{21101003}},
	{buffWkCharge, statLength, []int32{21111005}},
}
