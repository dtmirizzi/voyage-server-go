package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/server/channel"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

func TestConfigFileIsRead(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("VOYAGE_CONFIG", "")
	t.Setenv("VOYAGE_CHANNEL_ADVERTISE_PORT", "")
	if path := configFile(); path != "" {
		t.Errorf("no file, yet %q", path)
	}
	if err := os.WriteFile("config.yaml", []byte("worlds:\n  - channels: 2\nserver:\n  WORLDS: 1\n  CHANNEL_LOAD: 40\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	game, err := loadGame()
	if err != nil || game.Server.ChannelLoad != 40 || game.Worlds[0].Channels != 2 {
		t.Fatalf("%+v, %v", game, err)
	}
	// one proxied port carries every channel
	t.Setenv("VOYAGE_CHANNEL_ADVERTISE_PORT", "4000")
	if game, err = loadGame(); err != nil || game.Worlds[0].Channels != 2 {
		t.Errorf("%+v, %v", game, err)
	}
	t.Setenv("VOYAGE_CONFIG", filepath.Join(t.TempDir(), "missing.yaml"))
	if _, err := loadGame(); err == nil {
		t.Error("a named file that is not there")
	}
}

// freeRun is the first of n ports in a row that are free.
func freeRun(t *testing.T, n int, also ...int) int {
	t.Helper()
	for i := 1; i < n; i++ {
		also = append(also, i)
	}
next:
	for range 100 {
		base := freePort(t)
		for _, i := range also {
			ln, err := net.Listen("tcp", ":"+strconv.Itoa(base+i))
			if err != nil {
				continue next
			}
			_ = ln.Close()
		}
		return base
	}
	t.Fatal("no free ports")
	return 0
}

// Every channel of the config is served, on the ports in a row from the first.
func TestEveryChannelIsServed(t *testing.T) {
	game := config.Default()
	game.Worlds[0].Channels = 3
	worlds := world.FromConfig(game)
	base := freeRun(t, 3)
	cfg := channel.DefaultConfig()
	cfg.Worlds = worlds
	srv := channel.New(cfg, nil, nil, nil, nil, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- serveChannels(ctx, srv, worlds, base) }()
	for i := range 3 {
		var conn net.Conn
		var err error
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if conn, err = net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(base+i)); err == nil || time.Now().After(end) {
				break
			}
		}
		if err != nil {
			t.Fatalf("channel %d: %v", i+1, err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := conn.Read(make([]byte, 16)); err != nil {
			t.Errorf("channel %d says nothing: %v", i+1, err)
		}
		_ = conn.Close()
	}
	// a port that is taken ends the start
	if err := serveChannels(t.Context(), srv, worlds, base); err == nil {
		t.Error("served on ports that are taken")
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
	if err := serveChannels(t.Context(), srv, nil, base); err == nil {
		t.Error("nothing to serve")
	}
}

// !addchannel, !addworld and their removals change what is served and listed.
func TestFleetDeploys(t *testing.T) {
	game := config.Default()
	game.Server.Worlds = 1
	game.Worlds = append(game.Worlds[:1], game.Worlds[0])
	game.Worlds[0].Channels, game.Worlds[1].Channels = 1, 2
	worlds := world.FromConfig(game)
	base := freeRun(t, 3, 100, 101) // a second world listens 100 ports on
	cfg := channel.DefaultConfig()
	cfg.Worlds = worlds
	srv := channel.New(cfg, nil, nil, nil, nil, slog.New(slog.DiscardHandler))
	// a port for each channel, and one for all of them
	for _, one := range []bool{false, true} {
		f := &fleet{srv: srv, game: game, worlds: world.FromConfig(game), base: base, one: one}
		srv.SetWorlds(f.worlds)
		if f.AddChannel(0) != channel.DeployFailed || f.RemoveChannel(0) || f.AddWorld() != -1 || f.RemoveWorld() {
			t.Error("a fleet that is not serving deploys")
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- f.serve(ctx) }()
		waitListening(t, base)
		if n := f.AddChannel(0); n != 2 {
			t.Fatalf("added channel %d", n)
		}
		if n := f.AddChannel(5); n != channel.DeployNoWorld {
			t.Errorf("a channel of no world: %d", n)
		}
		if !one {
			waitListening(t, base+1)
		}
		if got := srv.Worlds()[0].ChannelCount(); got != 2 {
			t.Errorf("%d channels", got)
		}
		if !f.RemoveChannel(0) || srv.Worlds()[0].ChannelCount() != 1 {
			t.Error("the channel stays")
		}
		if n := f.AddWorld(); n != 1 {
			t.Fatalf("added world %d", n)
		}
		listed := loginWorlds(srv.Worlds())
		if len(listed) != 2 || listed[1].Channels != 2 {
			t.Errorf("listed %+v", listed)
		}
		if !f.RemoveWorld() || len(srv.Worlds()) != 1 {
			t.Error("the world stays")
		}
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}

func waitListening(t *testing.T, port int) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
		if err == nil {
			_ = conn.Close()
			return
		}
		if time.Now().After(end) {
			t.Fatalf("nothing on %d: %v", port, err)
		}
	}
}

// SHUTDOWNHOOK says whether a signal is caught, to save the players first.
func TestShutdownHook(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("VOYAGE_CONFIG", "")
	for hook, caught := range map[string]bool{"true": true, "false": false} {
		if err := os.WriteFile("config.yaml", []byte("server:\n  SHUTDOWNHOOK: "+hook+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, stop := signalContext()
		// only a context that waits for signals says so
		if got := strings.Contains(fmt.Sprint(ctx), "NotifyContext") || strings.Contains(fmt.Sprint(ctx), "SignalCtx"); got != caught {
			t.Errorf("SHUTDOWNHOOK %s: %s", hook, ctx)
		}
		stop()
	}
}
