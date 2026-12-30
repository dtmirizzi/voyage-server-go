package channel

import "math"

// What raises what monsters drop. Port of the rates of server/maps/MapleMap.java
// dropFromMonster and dropItemsFromMonsterOnMap, with USE_ADD_RATES_BY_LEVEL off.

// guaranteed is the rate of dropItemsFromMonster, at which all it is given drops.
const guaranteed = 1000000

// dropRate is what the chances of a monster's own drops are multiplied by: the world's drop
// rate, or for a boss its boss drop rate, with the looter's coupon, raised by Showdown.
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
	rate *= l.dropCoupon()
	if l.showdown != 0 {
		rate = int32(float64(rate) * (float64(l.showdown)/100 + 1))
	}
	return rate
}

// dropCoupon is what the looter's drop coupon multiplies by.
func (l *loot) dropCoupon() int32 { return max(l.coupon, 1) }

// dropChance is the chance out of a million at a rate, and with the looter's card.
func dropChance(chance, rate int32, card float32) int32 {
	return int32(min(float64(float32(chance)*float32(rate)*card), math.MaxInt32))
}

// cardRate is what the looter's cards multiply the chance of an item by.
func (l *loot) cardRate(itemID int32) float32 {
	if r, ok := l.cards[itemID]; ok {
		return r
	}
	return 1
}

// mesoDropped is what a monster's mesos become with the looter's Meso Up and the world's
// rate.
func (l *loot) mesoDropped(mesos, mesoUp int32) int32 {
	if mesoUp != 0 {
		mesos = int32(min(float64(mesos)*float64(mesoUp)/100, math.MaxInt32))
	}
	mesos *= int32(l.looter.session.ch.World().Rates().Meso) * l.dropCoupon() // wraps, as in Java
	if mesos <= 0 {
		mesos = math.MaxInt32
	}
	return mesos
}
