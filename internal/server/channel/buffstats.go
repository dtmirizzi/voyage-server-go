package channel

import "slices"

// The other stats of client/BuffStat.java; those that are diseases, or that nothing gives yet, are not here. Several
// stats share a bit of the mask, so alias tells them apart.
var (
	buffMorph           = buffStat{value: 0x2}
	buffMapleWarrior    = buffStat{value: 0x8}
	buffStance          = buffStat{value: 0x10}
	buffSharpEyes       = buffStat{value: 0x20}
	buffManaReflection  = buffStat{value: 0x40}
	buffShadowClaw      = buffStat{value: 0x100}
	buffInfinity        = buffStat{value: 0x200}
	buffHolyShield      = buffStat{value: 0x400}
	buffHamstring       = buffStat{value: 0x800}
	buffBlind           = buffStat{value: 0x1000}
	buffConcentrate     = buffStat{value: 0x2000}
	buffPuppet          = buffStat{value: 0x4000}
	buffMesoUpByItem    = buffStat{value: 0x10000}
	buffGhostMorph      = buffStat{value: 0x20000}
	buffAura            = buffStat{value: 0x40000}
	buffCouponExp1      = buffStat{value: 0x100000}
	buffCouponExp2      = buffStat{value: 0x200000}
	buffCouponExp3      = buffStat{value: 0x400000}
	buffCouponExp4      = buffStat{value: 0x400000, alias: 1}
	buffCouponDrp1      = buffStat{value: 0x800000}
	buffCouponDrp2      = buffStat{value: 0x1000000}
	buffCouponDrp3      = buffStat{value: 0x1000000, alias: 1}
	buffItemUpByItem    = buffStat{value: 0x100000, alias: 1}
	buffRespectPimmune  = buffStat{value: 0x200000, alias: 1}
	buffRespectMimmune  = buffStat{value: 0x400000, alias: 2}
	buffDefenseAtt      = buffStat{value: 0x800000, alias: 1}
	buffDefenseState    = buffStat{value: 0x1000000, alias: 2}
	buffDivineBody      = buffStat{value: 0x10000000}
	buffSpark           = buffStat{value: 0x20000000}
	buffMapChair        = buffStat{value: 0x40000000}
	buffFinalattack     = buffStat{value: 0x80000000}
	buffPowerguard      = buffStat{value: 0x100000000000}
	buffHyperbodyhp     = buffStat{value: 0x200000000000}
	buffHyperbodymp     = buffStat{value: 0x400000000000}
	buffInvincible      = buffStat{value: 0x800000000000}
	buffCombo           = buffStat{value: 0x20000000000000}
	buffSummon          = buffStat{value: 0x20000000000000, alias: 1}
	buffWkCharge        = buffStat{value: 0x40000000000000}
	buffDragonblood     = buffStat{value: 0x80000000000000}
	buffHolySymbol      = buffStat{value: 0x100000000000000}
	buffMesoup          = buffStat{value: 0x200000000000000}
	buffShadowpartner   = buffStat{value: 0x400000000000000}
	buffPickpocket      = buffStat{value: 0x800000000000000}
	buffMesoguard       = buffStat{value: 0x1000000000000000}
	buffExpIncrease     = buffStat{value: 0x2000000000000000}
	buffSlow            = buffStat{value: 0x200000000, first: true}
	buffElementalReset  = buffStat{value: 0x200000000, first: true, alias: 1}
	buffMagicShield     = buffStat{value: 0x400000000, first: true}
	buffMagicResistance = buffStat{value: 0x800000000, first: true}
	buffWindFinalAttack = buffStat{value: 0x100000000, first: true}
	buffWindWalk        = buffStat{value: 0x400000000, first: true, alias: 1}
	buffAranCombo       = buffStat{value: 0x1000000000, first: true}
	buffComboDrain      = buffStat{value: 0x2000000000, first: true}
	buffComboBarrier    = buffStat{value: 0x4000000000, first: true}
	buffBodyPressure    = buffStat{value: 0x8000000000, first: true}
	buffSmartKnockback  = buffStat{value: 0x10000000000, first: true}
	buffEnergyCharge    = buffStat{value: 0x4000000000000, first: true}
	buffDash2           = buffStat{value: 0x8000000000000, first: true}
	buffDash            = buffStat{value: 0x10000000000000, first: true}
	buffMonsterRiding   = buffStat{value: 0x20000000000000, first: true}
	buffSpeedInfusion   = buffStat{value: 0x40000000000000, first: true}
	buffHomingBeacon    = buffStat{value: 0x80000000000000, first: true}
)

// sentToClient is the port of tools/PacketCreator.java sentToClient: some stats are only for
// the server.
func sentToClient(s buffStat) bool {
	return !slices.Contains([]buffStat{
		buffSummon, buffPuppet, buffCouponExp1, buffCouponExp2, buffCouponExp3, buffCouponExp4,
		buffCouponDrp1, buffCouponDrp2, buffCouponDrp3, buffExpIncrease,
	}, s)
}

// shownStats leaves out what the client is not told.
func shownStats(ups []statup) []statup {
	return slices.DeleteFunc(slices.Clone(ups), func(u statup) bool { return !sentToClient(u.stat) })
}
