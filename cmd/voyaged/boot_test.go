package main

import (
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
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
	// one proxied port carries one channel
	t.Setenv("VOYAGE_CHANNEL_ADVERTISE_PORT", "4000")
	if game, err = loadGame(); err != nil || game.Worlds[0].Channels != 1 {
		t.Errorf("%+v, %v", game, err)
	}
	t.Setenv("VOYAGE_CONFIG", filepath.Join(t.TempDir(), "missing.yaml"))
	if _, err := loadGame(); err == nil {
		t.Error("a named file that is not there")
	}
}

// freeRun is the first of n ports in a row that are free.
func freeRun(t *testing.T, n int) int {
	t.Helper()
next:
	for range 100 {
		base := freePort(t)
		for i := 1; i < n; i++ {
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
