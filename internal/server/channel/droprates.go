package channel

import "math"

// What raises what monsters drop. Port of the rates of server/maps/MapleMap.java
// dropFromMonster and dropItemsFromMonsterOnMap, with USE_ADD_RATES_BY_LEVEL off. Coupons
// are not ported.

// guaranteed is the rate of dropItemsFromMonster, at which all it is given drops.
const guaranteed = 1000000

// dropRate is what the chances of a monster's own drops are multiplied by: the world's drop
// rate, or for a boss its boss drop rate, raised by Showdown.
func (l *loot) dropRate() int32 {
	if l.stolen {
		return guaranteed
	}
	if l.baseRate {
		return 1
	}
	rates := l.looter.session.ch.World().Rates()
	rate := int32(rates.Drop)
	if l.mob.info.Boss {
		rate = int32(rates.BossDrop)
	}
	if l.showdown != 0 {
		rate = int32(float64(rate) * (float64(l.showdown)/100 + 1))
	}
	return rate
}

// dropChance is the chance out of a million at a rate.
func dropChance(chance, rate int32) int32 {
	return int32(min(float64(float32(chance)*float32(rate)), math.MaxInt32))
}

// mesoDropped is what a monster's mesos become with the looter's Meso Up and the world's
// rate.
func (l *loot) mesoDropped(mesos, mesoUp int32) int32 {
	if mesoUp != 0 {
		mesos = int32(min(float64(mesos)*float64(mesoUp)/100, math.MaxInt32))
	}
	mesos *= int32(l.looter.session.ch.World().Rates().Meso) // wraps, as in Java
	if mesos <= 0 {
		mesos = math.MaxInt32
	}
	return mesos
}
