package script

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

func TestAddEventTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := eventGame(t)
		in := g.event
		g.events = nil

		// Add event timer when none is running: starts a new timer
		in.AddEventTimer(60_000)
		if left := in.TimeLeft(); left < 58_000 || left > 62_000 {
			t.Errorf("expected ~60000ms left, got %d", left)
		}
		in.StopTimer()

		// Add event timer when one is running: extends it
		in.StartTimer(30_000)
		time.Sleep(10 * time.Second)
		g.events = nil
		in.AddEventTimer(20_000)
		if len(g.events) != 0 { // Java shows no new clock
			t.Errorf("told of the time added: %s", g.events)
		}
		if left := in.TimeLeft(); left < 38_000 || left > 42_000 {
			t.Errorf("expected ~40000ms left, got %d", left)
		}
	})
}

func TestAfterChangedMap(t *testing.T) {
	g, _ := eventGame(t)
	g.events = nil
	g.event.AfterChangedMap(g.c, 104000001)
	if !strings.Contains(strings.Join(g.events, " "), "Quest1 afterChangedMap") {
		t.Errorf("afterChangedMap not invoked: %s", g.events)
	}
}

func TestChangedMap(t *testing.T) {
	g, _ := eventGame(t)
	g.events = nil
	g.event.ChangedMap(g.c, 104000001)
	if !strings.Contains(strings.Join(g.events, " "), "Quest1 changedMap") {
		t.Errorf("changedMap not invoked: %s", g.events)
	}
}

func TestDisbandParty(t *testing.T) {
	g, _ := eventGame(t)
	g.events = nil
	g.event.DisbandParty()
	if !strings.Contains(strings.Join(g.events, " "), "Quest1 disbandParty") {
		t.Errorf("disbandParty not invoked: %s", g.events)
	}
}

func TestExitPlayer(t *testing.T) {
	g, _ := eventGame(t)
	g.events = nil
	g.event.ExitPlayer(g.c)
	// Should unregister and invoke playerExit
	if !strings.Contains(strings.Join(g.events, " "), "Quest1 playerUnregistered Tester") {
		t.Errorf("playerUnregistered not invoked: %s", g.events)
	}
	if !strings.Contains(strings.Join(g.events, " "), "Quest1 playerExit Tester") {
		t.Errorf("playerExit not invoked: %s", g.events)
	}
}

func TestGetClearStageExpAndMeso(t *testing.T) {
	g, _ := eventGame(t)
	in := g.event
	in.SetStageRewards([]int32{100, 200, 300}, []int32{10, 20, 30})

	if got := in.GetClearStageExp(1); got != 100 {
		t.Errorf("GetClearStageExp(1) = %d, want 100", got)
	}
	if got := in.GetClearStageExp(3); got != 300 {
		t.Errorf("GetClearStageExp(3) = %d, want 300", got)
	}
	if got := in.GetClearStageExp(4); got != 0 {
		t.Errorf("GetClearStageExp(4) = %d, want 0", got)
	}
	if got := in.GetClearStageExp(0); got != 0 {
		t.Errorf("GetClearStageExp(0) = %d, want 0", got)
	}

	if got := in.GetClearStageMeso(2); got != 20 {
		t.Errorf("GetClearStageMeso(2) = %d, want 20", got)
	}
	if got := in.GetClearStageMeso(0); got != 0 {
		t.Errorf("GetClearStageMeso(0) = %d, want 0", got)
	}
}

func TestGetKillCount(t *testing.T) {
	g, _ := eventGame(t)
	in := g.event

	// No kills yet
	if got := in.GetKillCount(g.c); got != 0 {
		t.Errorf("GetKillCount before any kills = %d, want 0", got)
	}

	// Track a kill
	in.mu.Lock()
	in.killCount[g.ID()] = 5
	in.mu.Unlock()

	if got := in.GetKillCount(g.c); got != 5 {
		t.Errorf("GetKillCount = %d, want 5", got)
	}
}

func TestIsEventDisposed(t *testing.T) {
	g, _ := eventGame(t)
	in := g.event

	if in.IsEventDisposed() {
		t.Error("IsEventDisposed should be false before dispose")
	}

	in.Dispose()
	if !in.IsEventDisposed() {
		t.Error("IsEventDisposed should be true after dispose")
	}
}

func TestLeftParty(t *testing.T) {
	g, _ := eventGame(t)
	g.events = nil
	g.event.LeftParty(g.c)
	if !strings.Contains(strings.Join(g.events, " "), "Quest1 leftParty") {
		t.Errorf("leftParty not invoked: %s", g.events)
	}
}

func TestMovePlayer(t *testing.T) {
	g, _ := eventGame(t)
	g.events = nil
	g.event.MovePlayer(g.c)
	if !strings.Contains(strings.Join(g.events, " "), "Quest1 moveMap") {
		t.Errorf("moveMap not invoked: %s", g.events)
	}
}

func TestPlayerKilled(t *testing.T) {
	g, _ := eventGame(t)
	// playerDead runs on its own goroutine: hand the call back over a channel.
	called := make(chan string, 1)
	g.event.hooks.Invoke = func(function string, _ *EventInstance, _ *Client, _ ...any) { called <- function }
	g.event.PlayerKilled(g.c)
	select {
	case function := <-called:
		if function != "playerDead" {
			t.Errorf("invoked %q, want playerDead", function)
		}
	case <-time.After(5 * time.Second):
		t.Error("playerDead not invoked")
	}
}

func TestRecoverOpenedGate(t *testing.T) {
	g, _ := eventGame(t)
	in := g.event

	// Store a gate
	in.mu.Lock()
	in.gates[g.mapID] = openedGate{"gate", 2}
	in.mu.Unlock()

	g.events = nil
	in.RecoverOpenedGate(g.c, g.mapID)
	g.expect(envChange("gate"))
}

func TestRegisterParty(t *testing.T) {
	g, friend := eventGame(t)
	friendClient := &Client{Player: friend, Sink: friend}
	g.partyLeader = true // Tester is the party leader
	g.party = &Party{ID: 4, LeaderID: 7, Members: []PartyMember{
		{ID: 7, Name: "Tester", Level: 30, JobID: 232, MapID: 104000000, Channel: 1, Online: true, Client: g.c},
		{ID: 8, Name: "Friend", Level: 10, MapID: 104000000, Channel: 1, Online: true, Client: friendClient},
		{ID: 9, Name: "Away", Level: 99, MapID: 5, Channel: 2, Online: false},
	}}
	friend.mapID = 104000000

	// Reset event
	g.event = g.EventManager("Quest").NewInstance("Quest2", g.event.hooks)
	g.c.Player.(*game).event = g.event
	friend.event = g.event

	g.events = nil
	g.event.RegisterParty(g.c)
	// Should register both online members on the same map
	if !strings.Contains(strings.Join(g.events, " "), "Quest2 playerEntry Tester") {
		t.Errorf("playerEntry not invoked for Tester: %s", g.events)
	}
	if !strings.Contains(strings.Join(g.events, " "), "Quest2 playerEntry Friend") {
		t.Errorf("playerEntry not invoked for Friend: %s", g.events)
	}
}

func TestSetName(t *testing.T) {
	g, _ := eventGame(t)
	g.event.SetName("NewName")
	if got := g.event.Name(); got != "NewName" {
		t.Errorf("Name() = %q, want %q", got, "NewName")
	}
}

func TestStartEvent(t *testing.T) {
	g, _ := eventGame(t)
	g.events = nil
	g.event.StartEvent()
	if !strings.Contains(strings.Join(g.events, " "), "Quest1 afterSetup") {
		t.Errorf("afterSetup not invoked: %s", g.events)
	}

	// Java runs afterSetup on every call.
	g.events = nil
	g.event.StartEvent()
	if !strings.Contains(strings.Join(g.events, " "), "Quest1 afterSetup") {
		t.Errorf("afterSetup not invoked again: %s", g.events)
	}
}

func TestActivatedAllReactorsOnMap(t *testing.T) {
	g, _ := eventGame(t)
	in := g.event

	// Null map returns true (Java behavior)
	if !in.ActivatedAllReactorsOnMap(999999, 2001, 2003) {
		t.Error("null map should return true")
	}

	// Map with no reactors in range returns true
	if !in.ActivatedAllReactorsOnMap(104000000, 9999, 9999) {
		t.Error("no reactors in range should return true")
	}
}

func TestEventManagerCancel(t *testing.T) {
	g, _ := eventGame(t)
	em := g.EventManager("Quest")

	// Create two instances
	in1 := em.NewInstance("Test1", g.event.hooks)
	in2 := em.NewInstance("Test2", g.event.hooks)

	if em.Instance("Test1") == nil || em.Instance("Test2") == nil {
		t.Fatal("instances should exist")
	}

	em.Cancel()

	if em.Instance("Test1") != nil {
		t.Error("Test1 should be gone after cancel")
	}
	if in1.IsEventDisposed() != true {
		t.Error("Test1 should be disposed after cancel")
	}
	if in2.IsEventDisposed() != true {
		t.Error("Test2 should be disposed after cancel")
	}
}

func TestEventManagerDisposeInstance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := eventGame(t)
		em := g.EventManager("Quest")

		in := em.NewInstance("Test1", g.event.hooks)
		if em.Instance("Test1") != in {
			t.Fatal("instance should exist")
		}

		em.DisposeInstance("Test1")
		time.Sleep(11 * time.Second) // lobby delay is 10 seconds
		synctest.Wait()

		if em.Instance("Test1") != nil {
			t.Error("Test1 should be gone after disposeInstance")
		}
	})
}

func TestEventMethodsInScript(t *testing.T) {
	const eim = `cm.getEventInstance()`
	g, _ := eventGame(t)
	in := g.event
	in.SetStageRewards([]int32{100}, []int32{10})

	g.checks(
		// getClearStageExp and getClearStageMeso
		eim+`.getClearStageExp(1) === 100`,
		eim+`.getClearStageMeso(1) === 10`,
		eim+`.getClearStageExp(99) === 0`,

		// isEventDisposed
		`!`+eim+`.isEventDisposed()`,

		// getKillCount
		eim+`.getKillCount(cm.getPlayer()) === 0`,

		// setName
		`(function(e) { e.setName("Renamed"); return e.getName(); })(`+eim+`) === "Renamed"`,

		// startEvent (only once)
		`(function(e) { e.startEvent(); return true; })(`+eim+`)`,

		// addEventTimer
		`(function(e) { e.addEventTimer(5000); return e.isTimerStarted(); })(`+eim+`)`,
	)
}

func TestExitPlayerInScript(t *testing.T) {
	const eim = `cm.getEventInstance()`
	g, _ := eventGame(t)
	g.checks(
		eim+`.getPlayerCount() === 2`,
		`(function(e) { e.exitPlayer(cm.getPlayer()); return e.getPlayerCount(); })(`+eim+`) === 1`,
	)
}

func envChange(obj string) string {
	w := environmentChange(obj, 2)
	return fmtBytes(w.Bytes())
}

func fmtBytes(data []byte) string {
	s := ""
	for _, b := range data {
		s += string(rune("0123456789abcdef"[b>>4])) + string(rune("0123456789abcdef"[b&0xf]))
	}
	return s
}

// Ensure the imports are used
var _ = character.InventoryType(0)

// A stage's reward counts the player's rate and, for who has cleared the quest before, only
// a share of the EXP; a late player sees the gate as it was left.
// EventInstanceManager.java giveEventPlayersStageReward and recoverOpenedGate.
func TestStageRewardShareAndGate(t *testing.T) {
	g, _ := eventGame(t)
	in := g.event
	in.SetStageRewards([]int32{100}, []int32{10})
	in.SetRepeatExpShare(0.5)
	in.clearedBefore[g.ID()] = true
	g.events = nil
	in.giveStageReward(1)
	if got := strings.Join(g.events, " "); !strings.Contains(got, "exp 500 ") || !strings.Contains(got, "friend exp 100") {
		t.Errorf("rewards: %s", got)
	}
	in.showClear(g.mapID, "g1", 3)
	g.events = nil
	in.RecoverOpenedGate(g.c, g.mapID)
	if got := strings.Join(g.events, " "); !strings.Contains(got, fmt.Sprintf("%x", environmentChange("g1", 3).Bytes())) {
		t.Errorf("gate: %s", got)
	}
}

// EventManager.java getLobbyDelay is EVENT_LOBBY_DELAY, in seconds; getIntProperty parses
// a property.
func TestManagerLobbyDelayAndIntProperty(t *testing.T) {
	g, _ := eventGame(t)
	em := g.EventManager("Quest")
	if got := em.GetLobbyDelay(); got != 10 {
		t.Errorf("lobby delay %d", got)
	}
	em.SetProperty("n", "42")
	h := g.m.managerHandle(em)
	get := h.methods["getIntProperty"][0].(func(string) int32)
	if got := get("n"); got != 42 {
		t.Errorf("getIntProperty %d", got)
	}
}

// EventInstanceManager.java disposeIfPlayerBelow: those left go to portal 0.
func TestDisposeIfPlayerBelowPortal(t *testing.T) {
	g, _ := eventGame(t)
	if !g.event.DisposeIfPlayerBelow(3, 404) || !slices.Contains(g.events, "warp 404 0") {
		t.Error("not taken to portal 0", g.events)
	}
}
