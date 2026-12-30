package channel

import (
	"math"
	"math/bits"
	"math/rand/v2"
	"slices"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The statuses of monsters. Port of client/status and of the status parts of
// server/life/Monster.java. Server.mu guards them.

// The bits of client/status/MonsterStatus.java. The bits with first set are those of the first
// mask that the client reads.
const (
	statusWAtk        = 0x1
	statusWDef        = 0x2
	statusMAtk        = 0x4
	statusMDef        = 0x8
	statusAcc         = 0x10
	statusSpeed       = 0x40
	statusStun        = 0x80
	statusFreeze      = 0x100
	statusPoison      = 0x200
	statusSeal        = 0x400
	statusShowdown    = 0x800
	statusWAtkUp      = 0x1000
	statusMAtkUp      = 0x2000
	statusWDefUp      = 0x4000
	statusMDefUp      = 0x8000
	statusDoom        = 0x10000
	statusShadowWeb   = 0x20000
	statusNinjaAmbush = 0x400000
	statusVenom       = 0x1000000
	statusSealSkill   = 0x4000000
	statusInert       = 0x10000000
	statusWReflect    = 0x20000000
	statusMReflect    = 0x40000000

	statusPhantomImprint = 0x4 // first
)

const (
	poisonTick  = time.Second
	maxVenom    = 3
	mostDoT     = math.MaxInt16
	statusEarly = 100 * time.Millisecond // Java ends a player's status this much early
)

// statusReadOrder is the order in which the client reads the statuses, by bit.
// Port of tools/PacketCreator.java MOB_STAT_READ_ORDER.
var statusReadOrder = []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 18, 19, 16, 17, 21, 22, 24, 25, 26, 28, 29, 30, 32, 33, 34}

func (s mobStatus) readPlace() int {
	bit := bits.TrailingZeros32(uint32(s.bit))
	if s.first {
		bit += 32
	}
	if i := slices.Index(statusReadOrder, bit); i >= 0 {
		return i
	}
	return len(statusReadOrder) + bit
}

func (m *mob) status(bit int32) (mobStatus, bool) {
	i := slices.IndexFunc(m.statuses, func(s mobStatus) bool { return !s.first && s.bit == bit })
	if i < 0 {
		return mobStatus{}, false
	}
	return m.statuses[i], true
}

func (m *mob) buffed(bit int32) bool { _, ok := m.status(bit); return ok }

func statusMasks(statuses []mobStatus) (first, second int32) {
	for _, s := range statuses {
		if s.first {
			first |= s.bit
		} else {
			second |= s.bit
		}
	}
	return first, second
}

// putStatuses gives a monster the statuses of one effect, and shows them.
func (srv *Server) putStatuses(f *field, m *mob, effect []mobStatus) {
	slices.SortFunc(effect, func(a, b mobStatus) int { return a.readPlace() - b.readPlace() })
	for _, n := range effect {
		m.statuses = slices.DeleteFunc(m.statuses, func(s mobStatus) bool { return s.bit == n.bit && s.first == n.first })
	}
	m.statuses = append(m.statuses, effect...)
	slices.SortFunc(m.statuses, func(a, b mobStatus) int { return a.readPlace() - b.readPlace() }) // as the client reads them
	srv.toField(f, mobStatusesApplied(m.oid, effect))
}

func effectOf(m *mob, gen *int) (effect []mobStatus) {
	for _, s := range m.statuses {
		if s.gen == gen {
			effect = append(effect, s)
		}
	}
	return effect
}

// endEffect ends what is left of an effect on a monster.
func (srv *Server) endEffect(f *field, m *mob, gen *int) {
	effect := effectOf(m, gen)
	if len(effect) == 0 || f.mob(m.oid) != m {
		return
	}
	m.statuses = slices.DeleteFunc(m.statuses, func(s mobStatus) bool { return s.gen == gen })
	first, second := statusMasks(effect)
	srv.toField(f, mobStatusesGone(m.oid, first, second))
	m.venom = 0
}

// debuffStat is Monster.java debuffMobStat: the client is told that all of the effect that
// has the status is gone, and only the status goes.
func (srv *Server) debuffStat(f *field, m *mob, bit int32) {
	s, ok := m.status(bit)
	if !ok {
		return
	}
	first, second := statusMasks(effectOf(m, s.gen))
	m.statuses = slices.DeleteFunc(m.statuses, func(o mobStatus) bool { return !o.first && o.bit == bit })
	srv.toField(f, mobStatusesGone(m.oid, first, second))
}

// debuff is Monster.java debuffMob, for Shadow Meso, Dispel and the crash skills.
// USE_ANTI_IMMUNITY_CRASH is off in config.yaml.
func (srv *Server) debuff(f *field, m *mob, skill int32) {
	ups := []int32{statusWAtkUp, statusWDefUp, statusMAtkUp, statusMDefUp}
	switch skill {
	case skillShadowMeso:
		ups = []int32{statusWDefUp, statusMDefUp}
	case skillDispel:
	case skillArmorCrash:
		ups = []int32{statusWDefUp}
	case skillMagicCrash:
		ups = []int32{statusMAtkUp}
	default:
		ups = []int32{statusWAtkUp}
	}
	for _, bit := range ups {
		srv.debuffStat(f, m, bit)
	}
}

// mobStatusesApplied shows the statuses of an effect.
// Port of tools/PacketCreator.java applyMonsterStatus.
func mobStatusesApplied(oid int32, effect []mobStatus) *packet.Writer {
	first, second := statusMasks(effect)
	w := ints(opcodes.Send_APPLY_MONSTER_STATUS, oid)
	w.WriteLong(0)
	w.WriteInt(first)
	w.WriteInt(second)
	for _, s := range effect {
		writeMobStatus(w, s)
	}
	writeReflect(w, effect)
	w.WriteShort(0) // delay
	w.WriteByteInt(0)
	if second&(statusSpeed|statusStun|statusFreeze|statusDoom) != 0 {
		w.WriteByteInt(0)
	}
	return w
}

// writeReflect writes the counters of the statuses that reflect.
func writeReflect(w *packet.Writer, statuses []mobStatus) {
	reflects := false
	for _, bit := range []int32{statusWReflect, statusMReflect} {
		for _, s := range statuses {
			if !s.first && s.bit == bit {
				w.WriteInt(s.reflect)
				reflects = true
			}
		}
	}
	if reflects {
		w.WriteInt(100)
	}
}

// mobStatusesGone is the port of tools/PacketCreator.java cancelMonsterStatus.
func mobStatusesGone(oid, first, second int32) *packet.Writer {
	w := ints(opcodes.Send_CANCEL_MONSTER_STATUS, oid)
	w.WriteLong(0)
	w.WriteInt(first)
	w.WriteInt(second)
	w.WriteInt(0)
	return w
}

// Elements.

// effectiveness is Monster.java getMonsterEffectiveness.
func (m *mob) effectiveness(element byte) int {
	if e, ok := m.elements[element]; ok {
		return e
	}
	return m.info.Elements[element]
}

// weaken makes a monster weak to an element for a while.
// Port of server/life/Monster.java setTempEffectiveness.
func (srv *Server) weaken(m *mob, element byte, d time.Duration) {
	was := m.effectiveness(element)
	if was == effectWeak {
		return
	}
	if m.elements == nil {
		m.elements = map[byte]int{}
	}
	m.elements[element] = effectWeak
	srv.after(d, func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		m.elements[element] = was
	})
}

// The statuses that players' skills give.

// skillStatus is what a level of a player's skill does to monsters.
type skillStatus struct {
	stati    []statusValue
	prop     float64
	duration time.Duration
	anim     time.Duration // of the skill, which the status outlasts its duration by
	element  byte
	poison   bool

	mobCount, attackCount int
	x, y, damage, matk    int32
	box                   bool
	lt, rb                data.Point
}

type statusValue struct {
	bit   int32
	x     int32
	first bool
}

func (s *skillStatus) chance() bool { return s.prop == 1 || rand.Float64() < s.prop }

// statusData is a GameData that knows what players' skills do to monsters.
type statusData interface {
	skillStatus(id, level int32) (skillStatus, bool)
}

func (n *NPCs) skillStatus(id, level int32) (skillStatus, bool) {
	if d, ok := n.GameData.(statusData); ok {
		return d.skillStatus(id, level)
	}
	return skillStatus{}, false
}

// The skills that do something to monsters. Port of constants/skills.
const (
	skillDispel         = 2311001
	skillHealDispel     = 9101000
	skillDoom           = 2311005
	skillThreaten       = 1201006
	skillArmorCrash     = 1111007
	skillPowerCrash     = 1311007
	skillMagicCrash     = 1211009
	skillShadowWeb      = 4111003
	skillNightWeb       = 14111001
	skillNinjaAmbush    = 4121004
	skillStabAmbush     = 4221004
	skillFPCompo        = 2111006
	skillILCompo        = 2211006
	skillFireDemon      = 2121003
	skillIceDemon       = 2221003
	skillFlameThrower   = 5211004
	skillPoisonBreath   = 2101005
	skillPoisonMist     = 2111003
	skillFlameGear      = 12111005
	skillVenomStar      = 4120005
	skillVenomStab      = 4220005
	skillNightVenom     = 14110004
	skillFPSlow         = 2101003
	skillILSlow         = 2201003
	skillBWSlow         = 12101001
	skillFPSeal         = 2111004
	skillILSeal         = 2211004
	skillBWSeal         = 12111002
	skillHamstring      = 3121007
	skillBlind          = 3221006
	skillDisorder       = 4001002
	skillHypnotize      = 5221009
	skillDragonRoar     = 1311006
	skillPhantomImprint = 22161002
)

// stunners, freezers and the like. Port of the MONSTER STATUS part of server/StatEffect.java
// loadFromData.
var (
	stunners = []int32{
		1111006, 1111005, 1111008, 1211002, 3101005, 4211002, 4221007, 5101002, 5101003, 5121004, 5121005, 5121007,
		5201004, 11111003, 15111004, 21110006, 22151001, 22181001, skillDragonRoar, 3111005,
	}
	freezers = []int32{2201004, 2211002, 2221007, skillILCompo, 3211003, 5211005, 2121006, 21120006, 22121000}
)

// monsterStati returns the statuses of a skill, from its own numbers. status is what a
// made skill (the own node) says.
func monsterStati(id, x, y, damage, slow int32, status string) (stati []statusValue, freezes bool) {
	add := func(bit, v int32) { stati = append(stati, statusValue{bit: bit, x: v}) }
	switch {
	case slices.Contains(stunners, id):
		add(statusStun, 1)
	case slices.Contains(freezers, id):
		add(statusFreeze, 1)
		freezes = true
	case id == 2221005 || id == 3221005:
		add(statusFreeze, 1)
	}
	switch id {
	case skillHamstring, skillFPSlow, skillILSlow, skillBWSlow:
		add(statusSpeed, x)
	case skillBlind:
		add(statusAcc, x)
	case skillArmorCrash, skillPowerCrash, skillMagicCrash:
		add(statusSealSkill, 1)
	case skillDisorder, skillThreaten:
		add(statusWAtk, x)
		add(statusWDef, y)
	case skillHypnotize:
		add(statusInert, 1)
	case skillNinjaAmbush, skillStabAmbush:
		add(statusNinjaAmbush, damage)
	case 4121003, 4221003: // Taunt
		add(statusShowdown, x)
		add(statusMDef, x)
		add(statusWDef, x)
	case skillPoisonBreath, skillFPCompo:
		add(statusPoison, 1)
	case skillDoom:
		add(statusDoom, 1)
	case skillFPSeal, skillILSeal, skillBWSeal:
		add(statusSeal, 1)
	case skillShadowWeb, skillNightWeb:
		add(statusShadowWeb, 1)
	case skillFireDemon, skillIceDemon:
		add(statusPoison, 1)
		add(statusFreeze, 1)
	case skillPhantomImprint:
		stati = append(stati, statusValue{bit: statusPhantomImprint, x: x, first: true})
	default:
		switch status {
		case "stun":
			add(statusStun, 1)
		case "freeze":
			add(statusFreeze, 1)
		case "poison":
			add(statusPoison, 1)
		case "seal":
			add(statusSeal, 1)
		case "slow":
			add(statusSpeed, -max(slow, -slow))
		}
	}
	return stati, freezes
}

// skillStatus reads what a level of a player's skill does to monsters.
// Port of server/StatEffect.java loadFromData and client/SkillFactory.java loadFromData.
func (a *Assets) skillStatus(id, level int32) (skillStatus, bool) {
	skill := a.skillNode(id)
	if skill == nil || level <= 0 {
		return skillStatus{}, false
	}
	n := skill.ChildByPath("level/" + strconv.Itoa(int(level)))
	if n == nil {
		return skillStatus{}, false
	}
	get := func(name string, def int) int32 { return int32(data.GetIntConvertPath(name, n, def)) }
	st := skillStatus{
		prop: float64(get("prop", 100)) / 100, anim: animationOf(skill.Child("effect")), element: elemNeutral,
		mobCount: int(get("mobCount", 1)), attackCount: int(get("attackCount", 1)),
		x: get("x", 0), y: get("y", 0), damage: get("damage", 100), matk: get("mad", 0),
	}
	if e := data.GetStringPathDefault("elemAttr", skill, ""); e != "" {
		st.element = upper(e[0])
	}
	own := data.GetStringPathDefault("own/status", skill, "")
	var freezes bool
	st.stati, freezes = monsterStati(id, st.x, st.y, st.damage, get("slow", 40), own)
	st.duration = time.Duration(get("time", -1)) * time.Second
	if freezes {
		st.duration *= 2 // freezing skills are a little strange
	}
	st.poison = id == skillPoisonMist || id == skillPoisonBreath || id == skillFPCompo || id == skillPoisonBomb ||
		id == skillFlameGear || own == "poison"
	if lt, rb := n.Child("lt"), n.Child("rb"); lt != nil && rb != nil {
		st.box, st.lt, st.rb = true, data.GetPoint(lt), data.GetPoint(rb)
	}
	return st, true
}

// giver is who gives a monster a status, as it was when it did.
type giver struct {
	p   *Player
	job character.Job
}

// applyStatus gives a monster the status of a player's skill, and reports whether it took.
// venom is for the venom of thieves. level is the level that it has of the skill.
//
// Port of server/life/Monster.java applyStatus.
func (srv *Server) applyStatus(f *field, m *mob, by giver, skill, level int32, st skillStatus, poison, venom bool) bool {
	switch m.effectiveness(st.element) {
	case effectImmune, effectStrong, effectNeutral:
		return false
	}
	resisted := func(element byte) bool {
		e := m.effectiveness(element)
		return e == effectImmune || e == effectStrong
	}
	switch skill {
	case skillFPCompo:
		if resisted(elemPoison) {
			return false
		}
	case skillILCompo:
		if resisted(elemIce) {
			return false
		}
	case skillVenomStar, skillVenomStab, skillNightVenom:
		if m.effectiveness(elemPoison) == effectWeak {
			return false
		}
	}
	if poison && m.hp <= 1 {
		return false
	}
	has := func(bit int32) bool {
		return slices.ContainsFunc(st.stati, func(s statusValue) bool { return !s.first && s.bit == bit })
	}
	if m.info.Boss && (!has(statusSpeed) || !has(statusNinjaAmbush) || !has(statusWAtk)) {
		return false
	}
	gen := new(int)
	var effect []mobStatus
	for _, v := range st.stati {
		effect = append(effect, mobStatus{bit: v.bit, first: v.first, x: v.x, skill: skill, gen: gen})
	}
	set := func(bit, x int32) {
		if i := slices.IndexFunc(effect, func(s mobStatus) bool { return !s.first && s.bit == bit }); i >= 0 {
			effect[i].x = x
			return
		}
		effect = append(effect, mobStatus{bit: bit, x: x, skill: skill, gen: gen})
	}
	dot, kind := int32(0), 0
	switch {
	case poison:
		dot = int32(min(mostDoT, int(float64(m.info.HP)/(70-float64(level))+0.999)))
		set(statusPoison, dot)
	case venom:
		if job := by.job; job != character.NightLord && job != character.Shadower && !job.IsA(character.NightWalker3) {
			return false
		}
		luk := float64(by.p.Char.Luk)
		most := int(math.Ceil(min(mostDoT, 0.2*luk*float64(st.matk))))
		least := int(math.Ceil(min(mostDoT, 0.1*luk*float64(st.matk))))
		gap := max(most-least, 1)
		total := 0
		for range m.venom {
			total += rand.IntN(gap) + least
		}
		dot = int32(min(mostDoT, total))
		set(statusVenom, dot)
		set(statusPoison, dot)
	case skill == skillNinjaAmbush || skill == skillStabAmbush:
		c := by.p.Char
		dot, kind = int32(float64(c.Str+c.Luk)*(3.7*float64(st.damage)/100)), 2
		set(statusNinjaAmbush, dot)
	}
	srv.putStatuses(f, m, effect)
	if poison || venom || kind == 2 {
		srv.after(poisonTick, func() { srv.tickDoT(f, m, by.p, gen, dot, kind) })
	}
	srv.after(max(st.duration+st.anim-statusEarly, 0), func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		srv.endEffect(f, m, gen)
	})
	return true
}

// tickDoT hurts a poisoned monster, which it does not kill, and goes on while the status
// lasts. Port of DamageTask in server/life/Monster.java.
func (srv *Server) tickDoT(f *field, m *mob, by *Player, gen *int, deal int32, kind int) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if len(effectOf(m, gen)) == 0 || f.mob(m.oid) != m {
		return
	}
	if m.hp <= 1 {
		srv.endEffect(f, m, gen)
		return
	}
	damage := deal
	if damage >= m.hp {
		damage = m.hp - 1
		if kind == 2 {
			defer srv.endEffect(f, m, gen)
		}
	}
	if damage > 0 {
		if !m.hpHeld {
			m.hp -= damage
		}
		m.addHurt(by.Char.ID, int64(damage))
		srv.showBossHP(f, m)
		if kind == 2 && damage < deal { // the giver's client shows the rest itself
			srv.toField(f, damageMob(m.oid, 0, damage, 0, 0))
		}
	}
	if len(effectOf(m, gen)) > 0 {
		srv.after(poisonTick, func() { srv.tickDoT(f, m, by, gen, deal, kind) })
	}
}
