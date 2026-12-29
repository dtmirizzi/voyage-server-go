package channel

import (
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// A win at a gachapon is news for the whole world, unless it is from an NPC that is none.
func TestGachaponNews(t *testing.T) {
	t.Parallel()
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1), 100000000: newMobMap(100000000)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.receiveAll(quietPeriod)
	spouse.receiveAll(quietPeriod)
	announce := func(npc, item int32) {
		ts.change(t, 200, func(p *Player) { p.session.npcTalk().AnnounceGachapon(npc, item, 1) })
	}
	announce(9100000, 4000000) // before the first gachapon
	announce(9100105, 4000000) // a town that there is no map for
	announce(9100100, 1302999) // equipment that was not given
	announce(9100100, 4000000)
	opening := packet.NewOpcodeWriter(opcodes.Send_SERVERMESSAGE)
	opening.WriteByteInt(0x0B)
	opening.WriteMapleString("Evan : got a(n)")
	got := said(spouse)
	if len(got) != 1 || !strings.HasPrefix(got[0], wire(opening)) {
		t.Errorf("news: %v", got)
	}
}
