package world

import (
	"sync"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/config"
)

func TestChannelPortFormula(t *testing.T) {
	// Verify worlds 0-2, channels 0-9 (0-based index / 1-based channel ID 1..10)
	// against Channel.java: BASE_PORT + (channel - 1) + (world * 100)
	// and docker-compose.yml: WWCC where WW = 75 + world, CC = 75 + channelIndex.
	for worldID := 0; worldID <= 2; worldID++ {
		for chIdx := 0; chIdx <= 9; chIdx++ {
			want := 7575 + worldID*100 + chIdx
			chID := chIdx + 1

			if got := ChannelPort(worldID, chID); got != want {
				t.Fatalf("ChannelPort(world=%d, chID=%d) = %d, want %d", worldID, chID, got, want)
			}
			if got := ChannelPortByIndex(worldID, chIdx); got != want {
				t.Fatalf("ChannelPortByIndex(world=%d, chIdx=%d) = %d, want %d", worldID, chIdx, got, want)
			}
		}
	}

	// Spot-check the running docker Java server's exact channel ports (world 0, channels 1-3).
	if got := []int{ChannelPort(0, 1), ChannelPort(0, 2), ChannelPort(0, 3)}; got[0] != 7575 || got[1] != 7576 || got[2] != 7577 {
		t.Fatalf("world 0 channels 1..3 ports = %v, want [7575 7576 7577]", got)
	}
}

func TestWorldNames(t *testing.T) {
	if got := Name(0); got != "Scania" {
		t.Fatalf("Name(0) = %q, want Scania", got)
	}
	if got := Name(1); got != "Bera" {
		t.Fatalf("Name(1) = %q, want Bera", got)
	}
	if got := Name(2); got != "Broa" {
		t.Fatalf("Name(2) = %q, want Broa", got)
	}
	if got := Name(20); got != "Medere" {
		t.Fatalf("Name(20) = %q, want Medere", got)
	}
	if got := Name(-1); got != "" {
		t.Fatalf("Name(-1) = %q, want empty", got)
	}
	if got := Name(21); got != "" {
		t.Fatalf("Name(21) = %q, want empty", got)
	}
	if len(Names()) != MaxWorlds {
		t.Fatalf("len(Names()) = %d, want %d", len(Names()), MaxWorlds)
	}
}

func TestFromDefaultConfig(t *testing.T) {
	cfg := config.Default()
	worlds := FromConfig(cfg)
	if len(worlds) != 1 {
		t.Fatalf("len(worlds) = %d, want 1", len(worlds))
	}

	w := worlds[0]
	if w.ID() != 0 || w.Name() != "Scania" || w.Flag() != FlagNew {
		t.Fatalf("world = {ID:%d Name:%q Flag:%d}, want {0 Scania 2}", w.ID(), w.Name(), w.Flag())
	}
	if w.EventMessage() != "Scania!" || w.RecommendedMessage() != "Welcome to Scania!" || w.ServerMessage() != "Welcome to Scania!" {
		t.Fatalf("world messages = (%q, %q, %q)", w.EventMessage(), w.RecommendedMessage(), w.ServerMessage())
	}
	if r := w.Rates(); r != DefaultRates() {
		t.Fatalf("world rates = %+v, want %+v", r, DefaultRates())
	}
	if w.ChannelCount() != 3 {
		t.Fatalf("ChannelCount() = %d, want 3", w.ChannelCount())
	}

	wantPorts := []int{7575, 7576, 7577}
	for i, wantPort := range wantPorts {
		chID := i + 1
		ch := w.Channel(chID)
		if ch == nil {
			t.Fatalf("Channel(%d) = nil", chID)
		}
		if ch.ID() != chID || ch.WorldID() != 0 || ch.World() != w {
			t.Fatalf("Channel(%d) identity mismatch", chID)
		}
		if ch.Port() != wantPort {
			t.Fatalf("Channel(%d).Port() = %d, want %d", chID, ch.Port(), wantPort)
		}
		if ch.State() != ChannelOffline {
			t.Fatalf("Channel(%d).State() = %v, want ChannelOffline", chID, ch.State())
		}
		if ch.LoadLimit() != 100 {
			t.Fatalf("Channel(%d).LoadLimit() = %d, want 100", chID, ch.LoadLimit())
		}
	}

	if w.Channel(0) != nil || w.Channel(4) != nil {
		t.Fatal("out-of-range Channel lookups must return nil")
	}
	if ch1 := w.Channel(1); ch1.Addr() != "127.0.0.1:7575" {
		t.Fatalf("ch1.Addr() = %q, want 127.0.0.1:7575", ch1.Addr())
	}
}

func TestCapacityAndLifecycle(t *testing.T) {
	cfg := config.Default()
	w := FromConfig(cfg)[0] // 3 channels * 100 = 300 capacity

	if w.CapacityStatus() != CapacityNormal || w.IsFull() {
		t.Fatalf("empty world status = %v, want CapacityNormal", w.CapacityStatus())
	}
	if !w.CanUninstall() {
		t.Fatal("empty world should be uninstallable")
	}

	ch1 := w.Channel(1)
	ch1.SetState(ChannelOnline)
	if ch1.State() != ChannelOnline {
		t.Fatalf("ch1.State() = %v, want ChannelOnline", ch1.State())
	}

	// Channel capacity gauge: ceil((players / 100) * 800)
	ch1.SetPlayerCount(25)
	if got := ch1.Capacity(); got != 200 {
		t.Fatalf("ch1.Capacity() at 25/100 = %d, want 200", got)
	}
	if ch1.CanUninstall() || w.CanUninstall() {
		t.Fatal("occupied channel/world must not be uninstallable")
	}

	// 240 / 300 = 80% -> Busy
	ch1.SetPlayerCount(100)
	w.Channel(2).SetPlayerCount(100)
	w.Channel(3).SetPlayerCount(40)
	if w.PlayerCount() != 240 {
		t.Fatalf("PlayerCount() = %d, want 240", w.PlayerCount())
	}
	if w.CapacityStatus() != CapacityBusy || w.IsFull() {
		t.Fatalf("status at 240/300 = %v, want CapacityBusy", w.CapacityStatus())
	}

	// 300 / 300 = 100% -> Full
	w.Channel(3).SetPlayerCount(100)
	if w.CapacityStatus() != CapacityFull || !w.IsFull() {
		t.Fatalf("status at 300/300 = %v, want CapacityFull", w.CapacityStatus())
	}

	// Dynamic channel add/remove
	ch4 := w.AddChannel()
	if ch4 == nil || ch4.ID() != 4 || ch4.Port() != 7578 {
		t.Fatalf("AddChannel() = %+v, want id=4 port=7578", ch4)
	}
	// Occupied ch4 cannot be removed; empty ch4 can.
	ch4.AddPlayer()
	if removed := w.RemoveChannel(); removed != -1 {
		t.Fatalf("RemoveChannel() while occupied = %d, want -1", removed)
	}
	ch4.RemovePlayer()
	if removed := w.RemoveChannel(); removed != 4 {
		t.Fatalf("RemoveChannel() when empty = %d, want 4", removed)
	}
	if w.ChannelCount() != 3 {
		t.Fatalf("ChannelCount() after remove = %d, want 3", w.ChannelCount())
	}
}

func TestRatesTransportationTime(t *testing.T) {
	r := DefaultRates()
	if got := r.TransportationTime(60000); got != 60000 {
		t.Fatalf("1x travel time = %d, want 60000", got)
	}
	r.Travel = 4
	if got := r.TransportationTime(10); got != 3 {
		t.Fatalf("ceil(10/4) = %d, want 3", got)
	}
}

func TestWorldConcurrentAccess(t *testing.T) {
	w := FromConfig(config.Default())[0]
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			ch := w.Channel((id % 3) + 1)
			for i := 0; i < 50; i++ {
				ch.AddPlayer()
				_ = ch.Capacity()
				_ = w.CapacityStatus()
				_ = w.PlayerCount()
				ch.RemovePlayer()
			}
		}(g)
	}
	wg.Wait()
	if w.PlayerCount() != 0 {
		t.Fatalf("PlayerCount() after balanced concurrent add/remove = %d, want 0", w.PlayerCount())
	}
}
