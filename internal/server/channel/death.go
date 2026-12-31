package channel

import (
	"math"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The items that help with dying: safety charms and the Wheel of Fortune.
// Port of constants/id/ItemId.java.
const (
	itemSafetyCharm    = 5130000
	itemEasterBasket   = 4031283
	itemEasterCharm    = 4140903
	itemWheelOfFortune = 5510000
)

// useSafetyCharm spends a charm so that dying costs no exp, but in the dojo. It reports
// whether it did. Port of the charm part of client/Character.java playerDead.
func (s *session) useSafetyCharm() bool {
	me := s.player
	if isDojo(me.Map.ID()) {
		return false
	}
	for _, id := range []int32{itemSafetyCharm, itemEasterBasket, itemEasterCharm} {
		inv := me.Char.Inventory(character.ItemInventoryType(id))
		if inv == nil || inv.CountByID(id) <= 0 {
			continue
		}
		s.tell(chat.NoticePinkText, "You have used a safety charm, so your EXP points have not been decreased.")
		s.npcTalk().remove(inv.Type(), id, 1)
		me.safetyCharm = true
		return true
	}
	return false
}

// standUp is client/Character.java unsitChairInternal.
func (s *session) standUp() {
	me := s.player
	if me.misc.chair == fishingChair {
		s.stopFishing()
	}
	if me.misc.chair != 0 {
		me.misc.chair = 0
		if s.unregisterChairBuff() {
			s.showOthers(foreignChairGone(me.Char.ID))
		}
		s.srv.publish(me)
		s.showOthers(ints(opcodes.Send_SHOW_CHAIR, me.Char.ID, 0))
	}
	w := packet.NewOpcodeWriter(opcodes.Send_CANCEL_CHAIR)
	w.WriteByteInt(0)
	s.send(w)
}

// useWheel revives a dead player where it is, if it has a Wheel of Fortune, and reports
// whether it has one. Port of the wheel part of
// net/server/channel/handlers/ChangeMapHandler.java.
func (s *session) useWheel() (bool, error) {
	me := s.player
	inv := me.Char.Inventory(character.InventoryCash)
	if inv == nil || inv.CountByID(itemWheelOfFortune) <= 0 {
		return false, nil
	}
	s.npcTalk().remove(character.InventoryCash, itemWheelOfFortune, 1)
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT) // showWheelsLeft
	w.WriteByteInt(0x15)
	w.WriteByteInt(inv.CountByID(itemWheelOfFortune))
	s.send(w)
	at := me.Position
	me.Char.HP = revivedHP
	s.send(hpChanged(revivedHP))
	me.publishPosition()
	return true, s.changeMap(me.Map.ID(), func(m *gamemap.Map) *gamemap.Portal {
		return m.PortalByID(int(closestSpawnPoint(m.Portals, data.Point{X: int(at.X), Y: int(at.Y)})))
	})
}

// healByCharm is what a safety charm adds on revival: 30% of HP and MP.
func (s *session) healByCharm() {
	maxHP, maxMP := s.player.maxPools()
	s.changePools(int32(math.Ceil(float64(min(maxHP, maxClientPool))*0.3)),
		int32(math.Ceil(float64(min(maxMP, maxClientPool))*0.3)))
}

const maxClientPool = 30000 // Character.java getClientMaxHp
