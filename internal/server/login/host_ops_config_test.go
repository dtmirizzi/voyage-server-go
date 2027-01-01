package login

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/server/coordinator"
)

type noMachines struct{}

func (noMachines) HWIDsOfAccount(context.Context, int32) ([]database.HWIDRelevance, error) {
	return nil, nil
}
func (noMachines) RegisterHWID(context.Context, int32, string, time.Time) error { return nil }
func (noMachines) TouchHWID(context.Context, int32, string, time.Time, int) error {
	return nil
}
func (noMachines) DeleteExpiredHWIDs(context.Context) error { return nil }

// config.yaml's switches and worlds reach the login server.
func TestConfigFromFileSettings(t *testing.T) {
	game := config.Default()
	game.Server.Worlds = 2
	game.Worlds = append(game.Worlds, game.Worlds[0])
	game.Server.CollectiveCharSlot, game.Server.UseCharacterAccountCheck, game.Server.UseEnforceAdminAccount = true, true, true
	t.Setenv("VOYAGE_LOGIN_PORT", "")
	cfg, err := ConfigFrom(game)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Worlds) != 2 || !cfg.CollectiveCharSlot || !cfg.CharacterAccountCheck || !cfg.EnforceAdminAccount {
		t.Fatalf("%+v", cfg)
	}
	cfg.ChannelPortOverride = 7585
	for _, tt := range []struct{ world, channel, port int }{{0, 1, 7585}, {0, 3, 7587}, {1, 2, 7686}} {
		if _, port, err := cfg.ChannelAddr("127.0.0.1", tt.world, tt.channel); err != nil || port != tt.port {
			t.Errorf("world %d channel %d: port %d, %v", tt.world, tt.channel, port, err)
		}
	}
}

// The load of a channel, of 800, is what is on it of CHANNEL_LOAD.
func TestChannelLoad(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ChannelLoad = 100
	if got := cfg.channelCapacity(0, 1); got != 0 {
		t.Errorf("nobody counted: %d", got)
	}
	players := 0
	cfg.ChannelPlayers = func(int, int) int { return players }
	for _, tt := range []struct{ players, capacity, status int }{{0, 0, 0}, {1, 8, 0}, {100 * cfg.Worlds[0].Channels, 800 * cfg.Worlds[0].Channels, 2}} {
		players = tt.players
		if got := cfg.channelCapacity(0, 1); got != tt.capacity {
			t.Errorf("%d players: capacity %d, want %d", tt.players, got, tt.capacity)
		}
	}
	players = 100
	if got := cfg.worldStatus(0); got != 2 {
		t.Errorf("a full world: %d", got)
	}
	if got := cfg.worldStatus(9); got != 2 {
		t.Errorf("no such world: %d", got)
	}
}

// With the switches on, the server list shows the load, the account's characters in the
// game are removed, a machine logs in once, and the address is remembered for the channel.
func TestSwitchesAtLogin(t *testing.T) {
	players := 0
	var kicked []int32
	cfg := DefaultConfig()
	cfg.ChannelPlayers = func(int, int) int { return players }
	cfg.CharacterAccountCheck = true
	cfg.KickAccount = func(id int32) { kicked = append(kicked, id) }
	cfg.CollectiveCharSlot, cfg.EnforceAdminAccount = true, true
	cfg.Coordinator = coordinator.New(coordinator.Options{DeterredMulticlient: true, IPValidation: true,
		MaxAllowedAccountHWID: 4, MaxLoginAttempts: 15, LoginAttemptDuration: time.Minute}, noMachines{}, slogTo(t))
	srv := testServer(t, cfg, seededStore())

	conn, done := startSession(t, srv, tcpAddr("127.0.0.1"))
	c := handshake(t, conn)
	c.send(passwordRequest("admin", "parity-test"))
	c.receive()
	if !slices.Equal(kicked, []int32{1}) {
		t.Errorf("removed: %v", kicked)
	}
	list := func() string {
		c.send(request(opcodes.Recv_SERVERLIST_REQUEST))
		first := c.receive()
		// one packet for each world, then the end of the list and what is recommended
		for range len(cfg.Worlds) + 2 {
			c.receive()
		}
		return first
	}
	empty := list()
	players = 50
	if busy := list(); busy == empty {
		t.Error("the list does not show the load")
	}

	// a second connection of the same address is turned away
	_, second := startSession(t, srv, tcpAddr("127.0.0.1"))
	waitDone(t, second)

	c.send(requestBytes(opcodes.Recv_CHARLIST_REQUEST, 2, 0, 0))
	c.receive()
	c.send(charSelectRequest(1, testHost))
	c.receive()
	_ = conn.Close()
	waitDone(t, done)
	if !cfg.Coordinator.ValidateTransition("127.0.0.1", 1) {
		t.Error("the channel would refuse the character")
	}
}
