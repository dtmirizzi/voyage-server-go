package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// A portal of type 5 without a script is closed, but for join00.
// GenericPortal.java isGateClosed.
func TestClosedGate(t *testing.T) {
	t.Parallel()
	m := newMobMap(1)
	m.m.Portals = []*gamemap.Portal{
		{ID: 0, Name: "next00", Type: gamemap.PortalTypeGate, TargetMap: 2},
		{ID: 1, Name: "join00", Type: gamemap.PortalTypeGate, TargetMap: 2},
	}
	p := newDuo(t, fakeData{}, m, nil)
	p.says(t, mapLoaded(), nil, nil)
	p.says(t, req(opcodes.Recv_CHANGE_MAP_SPECIAL, int8(1), "next00", int16(0)),
		[]string{pkt(opcodes.Send_BLOCKED_MAP) + "01", enabled}, nil)
	if at := p.mapOf(t, 200); at != 1 {
		t.Fatalf("through a closed gate to %d", at)
	}
	p.evan.send(req(opcodes.Recv_CHANGE_MAP_SPECIAL, int8(1), "join00", int16(0)))
	p.evan.receiveAll(quietPeriod)
	if at := p.mapOf(t, 200); at != 2 {
		t.Errorf("join00 led to %d", at)
	}
}
