package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// =============================================================================
// 13. economyOf fallback path (90.0%)
// =============================================================================

func TestEconomyOfPanicsOnNil(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic on nil server")
		}
	}()
	_ = economyOf(nil)
}

func TestDistSq(t *testing.T) {
	cases := []struct {
		a, b packet.Point
		want int64
	}{
		{packet.Point{X: 0, Y: 0}, packet.Point{X: 0, Y: 0}, 0},
		{packet.Point{X: 3, Y: 4}, packet.Point{X: 0, Y: 0}, 25},
		{packet.Point{X: -5, Y: 0}, packet.Point{X: 0, Y: 0}, 25},
		{packet.Point{X: 100, Y: 200}, packet.Point{X: 50, Y: 150}, 5000},
	}
	for _, tc := range cases {
		if got := distSq(tc.a, tc.b); got != tc.want {
			t.Errorf("distSq(%+v, %+v) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

// ---- takeNX ----

func TestTakeNX(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}
