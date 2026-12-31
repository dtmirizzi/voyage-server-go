package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// HitNumbers.java: on, off, gone with the item, and shown to those who come by.
func TestHitNumbers(t *testing.T) {
	t.Parallel()
	c := newCouple(t)
	const item = int32(5600001)
	var slot int16
	c.act(t, 200, func(n *npcTalk) {
		slot = n.p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(item, 0, 1))
	})
	use := func() {
		c.act(t, 200, func(n *npcTalk) { n.s.useHitNumbers(slot, item) })
	}
	use()
	on := le16(int(opcodes.Send_HIT_NUMBERS)) + evanID + le32(item)
	expectHexes(t, "who uses it", c.evan, on, "1f000100000000") // then enableActions
	c.evan.receiveAll(quietPeriod)
	c.act(t, 200, func(n *npcTalk) {
		if n.p.member.now.Load().hitNumbers != item {
			t.Error("not published")
		}
		n.s.loadHitNumbers(t.Context())
		if n.p.hitNumbers != item {
			t.Error("kept while the item is there")
		}
		n.s.hitNumbersGone(item) // it is still there
		n.s.takeByID(character.InventoryCash, item, 1, false)
		if n.p.hitNumbers != 0 {
			t.Error("still on without the item")
		}
		n.p.hitNumbers = item
		n.s.loadHitNumbers(t.Context())
		if n.p.hitNumbers != 0 || n.s.shownHitNumbers() != 0 {
			t.Error("comes in with what is gone")
		}
	})
	got := openQuests(holidayQuests...).Bytes()
	if len(got) != 2+1+3*20 || got[2] != 3 {
		t.Errorf("open quests: %x", got)
	}
}
