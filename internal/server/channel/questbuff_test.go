package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The "buff" and "exceptbuff" requirements name an item whose buff the player must have, or
// must not. Port of BuffRequirement.java and ExceptBuffRequirement.java.
func TestQuestBuffRequirements(t *testing.T) {
	t.Parallel()
	check, err := data.Parse([]byte(`{
		"221": {"0": {"buff": 2022000}},
		"222": {"0": {"exceptbuff": 2022000}}
	}`), "Check.img")
	if err != nil {
		t.Fatal(err)
	}
	book := testBook(t)
	book.quest = func(name string) *data.Node {
		if name == "Check.img" {
			return check
		}
		return nil
	}
	q := newQuester(t, nil)
	meets := func() [2]bool {
		return [2]bool{q.meets(book.def(221), atStart, kizan), q.meets(book.def(222), atStart, kizan)}
	}
	if got := meets(); got != [2]bool{false, true} {
		t.Errorf("without the buff %v", got)
	}
	q.p.buffs = append(q.p.buffs, &buff{source: -2022000})
	if got := meets(); got != [2]bool{true, false} {
		t.Errorf("with the buff %v", got)
	}
}

// Quest 102's reward is an item's effect, buffItemID.
func TestQuestBuffReward(t *testing.T) {
	t.Parallel()
	q := newQuester(t, nil)
	at := packet.Point{}
	q.do(questAt(questStart, 102, at),
		"d300"+"06"+"0100"+le16(102)+le32(60000), started(102, ""), questInfoPacket(102, kizan, 0))
	r := packet.NewReader(questAt(questComplete, 102, at).Bytes())
	r.ReadShort()
	q.s.handleQuestAction(r)
	if got := q.p.quest(102); got.Status != questCompleted {
		t.Errorf("%+v", got)
	}
}
