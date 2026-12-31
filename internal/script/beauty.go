package script

// The beauty salon of hair, faces and skin colors made in Voyage-Editor: what
// scripts/npc/beautyParlour.js sees of server/BeautyParlour.java.

// BeautyOffer is one style offered: its colors, for whom (0 male, 1 female, anything else
// both), and what it costs.
type BeautyOffer struct {
	IDs                  []int32
	Gender, Coupon, Meso int32
}

// BeautyVisit is BeautyParlour.Visit: a player at a salon, or with a coupon.
type BeautyVisit interface {
	HasUsual() bool
	// TheUsual is what the NPC does otherwise, once this conversation is over.
	TheUsual()
	Says() string
	// Coupon is the one being used from the bag, 0 for none; Coupons are those of the
	// player's that this NPC takes.
	Coupon() int32
	Coupons() []int32
	Offers(from int32) []BeautyOffer
	IsWearing(id int32) bool
	// Give takes what it costs and gives the style: 0 when it is done, 1 without the
	// coupon, 2 without the mesos, 3 when it isn't offered.
	Give(from int32, offer BeautyOffer, id int32) int32
}

// BeautyHost is a player who may be on such a visit.
type BeautyHost interface {
	// BeautyVisit is the latest one, or nil.
	BeautyVisit() BeautyVisit
}

type offerRef struct{ BeautyOffer }

func int32s(all []int32) list {
	out := list{}
	for _, one := range all {
		out = append(out, one)
	}
	return out
}

func beautyMethods(v BeautyVisit) methods {
	if v == nil {
		return nil
	}
	return methods{
		"hasUsual":  {v.HasUsual},
		"theUsual":  {v.TheUsual},
		"says":      {v.Says},
		"coupon":    {v.Coupon},
		"coupons":   {func() list { return int32s(v.Coupons()) }},
		"isWearing": {v.IsWearing},
		"give":      {func(from int32, offer offerRef, id int32) int32 { return v.Give(from, offer.BeautyOffer, id) }},
		"offers": {func(from int32) list {
			all := list{}
			for _, one := range v.Offers(from) {
				all = append(all, handle{offerRef{one}, methods{
					"ids":    {func() list { return int32s(one.IDs) }},
					"gender": {func() int32 { return one.Gender }},
					"coupon": {func() int32 { return one.Coupon }},
					"meso":   {func() int32 { return one.Meso }},
				}})
			}
			return all
		}},
	}
}
