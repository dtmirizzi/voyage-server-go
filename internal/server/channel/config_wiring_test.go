package channel

import (
	"encoding/hex"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/config"
)

// config.yaml's intervals are the server's.
func TestConfiguredIntervals(t *testing.T) {
	t.Parallel()
	cfg := DefaultConfig()
	yaml := config.Default()
	yaml.Server.RespawnInterval, yaml.Server.RankingInterval = 1500, 90_000
	cfg.Game = &yaml.Server
	srv := New(cfg, newFakeStore(), testMaps, fakeData{}, &Handoff{}, discard)
	if srv.timing.respawn != 1500*time.Millisecond {
		t.Errorf("respawn every %v", srv.timing.respawn)
	}
	for _, task := range srv.timedTasks(testNow) {
		if task.name == "ranking columns" && task.every != 90*time.Second {
			t.Errorf("ranking columns every %v", task.every)
		}
	}
}

// switched is config.yaml with some of its switches thrown.
func switched(change func(*config.ServerConfig)) func(*Server) {
	yaml := config.Default()
	change(&yaml.Server)
	return func(s *Server) { s.cfg.Game = &yaml.Server }
}

// The switches that config.yaml has off: what levelling up adds, and what is announced.
func TestSwitchedOnExtras(t *testing.T) {
	t.Parallel()
	p := &duo{store: storeOn(1, func(p *Player) { p.Char.Level = 40 })}
	p.testServer = startServer(t, p.store, mobMaps{1: newMobMap(1)}, fakeData{}, switched(func(c *config.ServerConfig) {
		c.UseAddSlotsByLevel, c.UseAnnounceChangeJob, c.UseAnnounceShopItemSold = true, true, true
	}))
	p.evan, _ = p.enter(t, 20, 200)
	p.spouse, _ = p.enter(t, 21, 210)
	p.evan.receiveAll(quietPeriod)

	slots := onSession(t, p.testServer, 200, func(s *session) int8 {
		s.slotsForLevel()
		return s.player.Char.Inventory(character.InventoryEtc).SlotLimit()
	})
	if slots != 28 {
		t.Errorf("%d slots after level 40, want 4 more than 24", slots)
	}
	contains(t, received(p.evan), mapleString("You reached level 40. Congratulations! As a token of your success, your inventory has been expanded a little bit."), "Evan")

	// Spouse is Evan's buddy.
	onSession(t, p.testServer, 200, func(s *session) bool {
		s.player.Char.Job = 111
		s.announceNewJob(nil)
		return true
	})
	contains(t, received(p.spouse), mapleString("[3rd Job] "+p.nameOf(t, 200)+" has just become a Crusader."), "Spouse")

	onSession(t, p.testServer, 210, func(s *session) bool {
		s.announceItemSold(200, 4000000, 3, 950, 7)
		return true
	})
	contains(t, received(p.evan), hex.EncodeToString([]byte(" x 3 has been sold for 950 mesos. (7 left)")), "Evan")
}

func (p *duo) nameOf(t *testing.T, id int32) string {
	t.Helper()
	return onSession(t, p.testServer, id, func(s *session) string { return s.player.Char.Name })
}
