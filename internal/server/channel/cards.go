package channel

import (
	"math"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/data"
)

// The buffs of monster cards, which hold only in some maps or in a party, and which raise
// what drops. Port of the CardItemupStats of server/StatEffect.java and of
// client/Character.java getCardRate and updateActiveEffects.

type cardStats struct {
	itemCode, prob int32
	party          bool
	areas          [][2]int32 // of the maps it holds in, none for all
}

// isMonsterCard is the port of constants/id/ItemId.java isMonsterCard.
func isMonsterCard(itemID int32) bool { return itemID/10000 == 238 }

// cardBuff reads what a card's buff does beyond the plain stats.
// Port of the isMonsterCard part of server/StatEffect.java loadFromData.
func cardBuff(spec *data.Node) (*cardStats, []statup) {
	get := func(name string, def int) int32 { return int32(data.GetIntConvertPath(name, spec, def)) }
	card := &cardStats{itemCode: math.MaxInt32}
	if con := spec.ChildByPath("con"); con != nil {
		for _, c := range con.Children() {
			switch data.GetIntConvertPath("type", c, -1) {
			case 0:
				card.areas = append(card.areas, [2]int32{
					int32(data.GetIntConvertPath("sMap", c, 0)), int32(data.GetIntConvertPath("eMap", c, 0))})
			case 2:
				card.party = true
			}
		}
	}
	var stats []statup
	add := func(stat buffStat, v int32) {
		if v != 0 {
			stats = append(stats, statup{stat, v})
		}
	}
	if get("mesoupbyitem", 0) != 0 {
		add(buffMesoUpByItem, 4)
		card.prob = get("prob", 1)
	}
	if kind := get("itemupbyitem", 0); kind != 0 {
		add(buffItemUpByItem, 4)
		card.prob = get("prob", 1)
		switch kind {
		case 2:
			card.itemCode = get("itemCode", 1)
		case 3:
			card.itemCode = get("itemRange", 1) // of three digits
		}
	}
	if get("respectPimmune", 0) != 0 {
		add(buffRespectPimmune, get("prob", 0))
	}
	if get("respectMimmune", 0) != 0 {
		add(buffRespectMimmune, get("prob", 0))
	}
	if spec.ChildByPath("defenseAtt") != nil {
		add(buffDefenseAtt, 4)
	}
	if spec.ChildByPath("defenseState") != nil {
		add(buffDefenseState, 4)
	}
	return card, stats
}

// itemSpec is the part of an item's data that says what it does.
func (srv *Server) itemSpec(itemID int32) *data.Node {
	book := srv.book()
	if book == nil {
		return nil
	}
	n := book.item(itemID)
	if n == nil {
		return nil
	}
	if spec := n.ChildByPath("specEx"); spec != nil {
		return spec
	}
	return n.ChildByPath("spec")
}

// cardOf returns what the buff of a source holds under, nil if it is no card's.
func (srv *Server) cardOf(source int32) *cardStats {
	if source >= 0 || !isMonsterCard(-source) {
		return nil
	}
	spec := srv.itemSpec(-source)
	if spec == nil {
		return nil
	}
	card, _ := cardBuff(spec)
	return card
}

// cardActive is the port of server/StatEffect.java isActive.
func (s *session) cardActive(card *cardStats) bool {
	if card == nil {
		return true
	}
	me := s.player
	at := me.Map.ID()
	if len(card.areas) > 0 && !slices.ContainsFunc(card.areas, func(a [2]int32) bool { return at >= a[0] && at <= a[1] }) {
		return false
	}
	if !card.party {
		return true
	}
	party, here := s.srv.party(me.Char.ID), 0
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.onMap(me, func(o *member, _ *view) {
		if slices.Contains(party, o.id) {
			here++
		}
	})
	return here > 1
}

// updateCards turns the cards' buffs on and off for the map that the player has come to.
// Port of client/Character.java updateActiveEffects.
func (s *session) updateCards() {
	me := s.player
	var changed []buffStat
	for _, b := range me.buffs {
		if b.card == nil {
			continue
		}
		if off := !s.cardActive(b.card); off != b.inactive {
			b.inactive = off
			changed = append(changed, statsOf(b.stats)...)
		}
	}
	if len(changed) == 0 {
		return
	}
	lost := slices.DeleteFunc(slices.Clone(changed), func(stat buffStat) bool {
		_, has := me.buffValue(stat)
		return has || !sentToClient(stat)
	})
	if len(lost) > 0 {
		s.send(cancelBuff(lost))
		s.showBuffToOthers(cancelForeignBuff(me.Char.ID, lost))
	}
	s.resend(func(b *buff) bool {
		return slices.ContainsFunc(changed, func(stat buffStat) bool { return me.best(stat) == b })
	})
}

// cardRate is what the player's cards multiply the chance of an item by, 0 for mesos.
// Port of client/Character.java getCardRate and server/StatEffect.java getCardRate.
func (p *Player) cardRate(itemID int32) float32 {
	stat := buffItemUpByItem
	if itemID == 0 {
		stat = buffMesoUpByItem
	}
	rate := float32(100)
	if b := p.best(stat); b != nil && b.card != nil {
		c := b.card
		if c.itemCode == math.MaxInt32 || c.itemCode < 1000 && itemID/10000 == c.itemCode || itemID == c.itemCode {
			rate += float32(c.prob)
		}
	}
	return rate / 100
}
