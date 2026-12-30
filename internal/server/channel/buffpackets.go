package channel

import (
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// buffPacket tells a client of a buff of its own, in the way the client reads that kind. It
// is nil when none of the stats goes to the client.
// Port of server/StatEffect.java applyBuffEffect and updateBuffEffect.
func buffPacket(source int32, length time.Duration, ups []statup) *packet.Writer {
	ups = shownStats(ups)
	if len(ups) == 0 {
		return nil
	}
	switch ups[0].stat {
	case buffDash2, buffDash, buffSpeedInfusion:
		return givePirateBuff(ups, source, int(length/time.Second))
	case buffHomingBeacon:
		return giveHomingBeacon(source, ups[0].value)
	}
	return giveBuff(source, length, ups)
}

// writePirateStats is the body that tools/PacketCreator.java givePirateBuff and
// giveForeignPirateBuff share.
func writePirateStats(w *packet.Writer, ups []statup, source int32, seconds int) {
	gap := 5
	if ups[0].stat == buffSpeedInfusion {
		gap = 10
	}
	writeMask(w, statsOf(ups))
	w.WriteShort(0)
	for _, u := range ups {
		w.WriteInt(int32(int16(u.value)))
		w.WriteInt(source)
		w.WriteZeroBytes(gap)
		w.WriteShort(seconds)
	}
}

// Port of tools/PacketCreator.java givePirateBuff.
func givePirateBuff(ups []statup, source int32, seconds int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GIVE_BUFF)
	writePirateStats(w, ups, source, seconds)
	w.WriteZeroBytes(3)
	return w
}

// Port of tools/PacketCreator.java giveForeignPirateBuff.
func giveForeignPirateBuff(charID, source int32, seconds int, ups []statup) *packet.Writer {
	w := ints(opcodes.Send_GIVE_FOREIGN_BUFF, charID)
	writePirateStats(w, ups, source, seconds)
	w.WriteShort(0)
	w.WriteByteInt(2)
	return w
}

// Port of tools/PacketCreator.java giveHomingBeacon.
func giveHomingBeacon(skill, mob int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GIVE_BUFF)
	w.WriteLong(int64(buffHomingBeacon.value))
	w.WriteLong(0)
	w.WriteByteInt(0)
	w.WriteByteInt(0)
	writeTwoState(w, 1, skill)
	w.WriteInt(mob)
	w.WriteShort(0)
	return w
}

// writeTwoState is the port of tools/PacketCreator.java writeTwoState and twoState.
func writeTwoState(w *packet.Writer, value, reason int32) {
	w.WriteInt(value)
	w.WriteInt(reason)
	w.WriteByteInt(0)
	w.WriteInt(0)
}

// Port of tools/PacketCreator.java giveEnergyCharge.
func giveEnergyCharge(skill, bar int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GIVE_BUFF)
	w.WriteLong(int64(buffEnergyCharge.value))
	w.WriteLong(0)
	w.WriteByteInt(0)
	w.WriteByteInt(0)
	writeTwoState(w, bar, skill)
	w.WriteShort(0)
	w.WriteShort(0)
	return w
}

// Port of tools/PacketCreator.java giveForeignWKChargeEffect.
func giveForeignWKCharge(charID, source int32, ups []statup) *packet.Writer {
	w := ints(opcodes.Send_GIVE_FOREIGN_BUFF, charID)
	writeMask(w, statsOf(ups))
	w.WriteInt(source)
	w.WriteByteInt(0)
	w.WriteByteInt(0)
	w.WriteShort(1000)
	return w
}

// showBuffEffect is the port of tools/PacketCreator.java showBuffEffect.
func showBuffEffect(charID, skill int32, effect int) *packet.Writer {
	w := ints(opcodes.Send_SHOW_FOREIGN_EFFECT, charID)
	w.WriteByteInt(effect)
	w.WriteInt(skill)
	if effect == 2 {
		w.WriteByteInt(1)
	}
	return w
}

// showOwnBuffEffect is the port of tools/PacketCreator.java showOwnBuffEffect.
func showOwnBuffEffect(skill int32, effect int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	w.WriteByteInt(effect)
	w.WriteInt(skill)
	w.WriteByteInt(0xA9)
	w.WriteByteInt(1)
	return w
}

// Port of tools/PacketCreator.java showOwnRecovery and showRecovery.
func showOwnRecovery(heal int8) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	w.WriteByteInt(0x0A)
	w.WriteByteInt(int(heal))
	return w
}

func showRecovery(charID int32, heal int8) *packet.Writer {
	w := ints(opcodes.Send_SHOW_FOREIGN_EFFECT, charID)
	w.WriteByteInt(0x0A)
	w.WriteByteInt(int(heal))
	return w
}

// foreignBuff is what the others see of the buffs a player has, for who comes later.
func (p *Player) foreignBuffs(w *packet.Writer) {
	shown := !p.chat.hidden
	has := func(stat buffStat) bool { _, ok := p.buffValue(stat); return ok }
	w.WriteInt(0)
	states := int32(0x01FC0000)
	if shown && has(buffWindWalk) {
		states |= 0x4
	}
	w.WriteInt(states)
	morph, isMorph := p.buffValue(buffMorph)
	ghost, isGhost := p.buffValue(buffGhostMorph)
	high := int32(0)
	if isMorph {
		high |= 2
	}
	if isGhost {
		high |= 0x20000
	}
	w.WriteInt(high)
	mask := uint64(0)
	if shown && has(buffDarkSight) {
		mask |= buffDarkSight.value
	}
	combo, isCombo := p.buffValue(buffCombo)
	if isCombo {
		mask |= buffCombo.value
	}
	if has(buffShadowpartner) {
		mask |= buffShadowpartner.value
	}
	if has(buffSoulArrow) {
		mask |= buffSoulArrow.value
	}
	w.WriteInt(int32(mask >> 32))
	if isCombo {
		w.WriteByteInt(int(int8(combo)))
	}
	if isMorph {
		w.WriteShort(int(morph))
	}
	if isGhost {
		w.WriteShort(int(ghost))
	}
	w.WriteShort(0)

	writeTwoState(w, p.misc.energy, 0) // Energy Charge
	w.WriteShort(0)
	dash := int32(0)
	if has(buffDash) {
		dash = 1
	}
	for range 2 { // Dash: speed, then jump
		writeTwoState(w, dash, 0)
		w.WriteShort(0)
	}
	if has(buffMonsterRiding) { // the vehicle and the skill
		writeTwoState(w, p.gear.mountItem, p.gear.mountSkill)
	} else {
		writeTwoState(w, 0, 0)
	}
	writeTwoState(w, 0, 0) // Speed Infusion
	w.WriteByteInt(0)
	w.WriteInt(0)
	w.WriteShort(0)
	writeTwoState(w, 0, 0) // Homing Beacon
	w.WriteInt(0)
	writeTwoState(w, 0, 0)
	w.WriteShort(0)
}

// morphFor is the port of server/StatEffect.java getMorph(Character).
func morphFor(morph, gender int32) int32 {
	if (morph == 1000 || morph == 1001 || morph == 1003) && gender != 0 {
		return morph + 100
	}
	return morph
}

var (
	soulArrowSkills = []int32{3101004, 3201004, 13101003}
)

// foreignBuffShown is what the others on the map are told when a buff begins, or nil.
// Port of the mbuff of server/StatEffect.java applyBuffEffect.
func foreignBuffShown(c *character.Character, source int32, length time.Duration, ups []statup) *packet.Writer {
	one := func(stat buffStat, v int32) *packet.Writer {
		return giveForeignBuff(c.ID, []statup{{stat, v}})
	}
	value := func(stat buffStat) (int32, bool) {
		i := slices.IndexFunc(ups, func(u statup) bool { return u.stat == stat })
		if i < 0 {
			return 0, false
		}
		return ups[i].value, true
	}
	if len(ups) == 0 {
		return nil
	}
	if _, ok := value(buffDash); ok || ups[0].stat == buffSpeedInfusion {
		return giveForeignPirateBuff(c.ID, source, int(length/time.Second), ups)
	}
	if _, ok := value(buffWkCharge); ok && source > 0 {
		return giveForeignWKCharge(c.ID, source, ups)
	}
	if _, ok := value(buffWindWalk); ok {
		return one(buffWindWalk, 0)
	}
	if _, ok := value(buffDarkSight); ok {
		return one(buffDarkSight, 0)
	}
	if v, ok := value(buffCombo); ok {
		return one(buffCombo, v)
	}
	if _, ok := value(buffShadowpartner); ok {
		return one(buffShadowpartner, 0)
	}
	if slices.Contains(soulArrowSkills, source) {
		return one(buffSoulArrow, 0)
	}
	if v, ok := value(buffMorph); ok {
		return one(buffMorph, v)
	}
	if v, ok := value(buffGhostMorph); ok {
		return one(buffGhostMorph, v)
	}
	return nil
}
