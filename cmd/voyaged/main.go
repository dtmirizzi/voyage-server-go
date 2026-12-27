// Package main is the Voyage game server, a Go port of comcad/Voyage-Server
// (itself a Cosmic fork). It can run the login server and one channel server, together
// or alone. See docs/PLAN.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/dtmirizzi/voyage-go/config"
	"github.com/dtmirizzi/voyage-go/database"
	"github.com/dtmirizzi/voyage-go/gamemap"
	"github.com/dtmirizzi/voyage-go/server/channel"
	"github.com/dtmirizzi/voyage-go/server/login"
	"github.com/dtmirizzi/voyage-go/world"
)

// devChannelPort is the channel's port unless VOYAGE_CHANNEL_PORT is set. It leaves 7575
// and up to a Java server running beside this one.
const devChannelPort = 7585

func main() {
	runLogin := flag.Bool("login", false, "run the login server (port: VOYAGE_LOGIN_PORT, database: VOYAGE_DB)")
	runChannel := flag.Bool("channel", false, fmt.Sprintf(
		"run channel 1 of world 0 (port: VOYAGE_CHANNEL_PORT, default %d; database: VOYAGE_DB; game data: ASSETS_PATH)", devChannelPort))
	flag.Parse()
	if !*runLogin && !*runChannel {
		fmt.Println("voyaged: nothing to run; use -login and -channel (see docs/PLAN.md)")
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *runLogin, *runChannel); err != nil {
		slog.Error("voyaged stopped", "err", err)
		os.Exit(1)
	}
}

// run runs the chosen servers until ctx is done or one of them fails, which ends both.
func run(ctx context.Context, runLogin, runChannel bool) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var handoff *channel.Handoff // nil when no channel here waits for the login's clients
	if runChannel {
		handoff = new(channel.Handoff)
	}
	var servers []func(context.Context) error
	if runLogin {
		servers = append(servers, func(ctx context.Context) error { return serveLogin(ctx, handoff) })
	}
	if runChannel {
		if !runLogin {
			slog.Warn("the channel lets in only clients of a login server in the same process: run it with -login as well")
		}
		servers = append(servers, func(ctx context.Context) error { return serveChannel(ctx, handoff) })
	}
	results := make(chan error, len(servers))
	for _, serve := range servers {
		go func() { results <- serve(ctx) }()
	}
	var errs []error
	for range servers {
		errs = append(errs, <-results)
		cancel()
	}
	return errors.Join(errs...)
}

func serveLogin(ctx context.Context, handoff *channel.Handoff) error {
	cfg, err := login.ConfigFromEnv()
	if err != nil {
		return err
	}
	db, err := database.Open(ctx, database.DSNFromEnv())
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if handoff != nil {
		return serveLoginWithHandoff(ctx, cfg, db, handoff)
	}
	srv, err := login.New(cfg, db, slog.Default())
	if err != nil {
		return err
	}
	return srv.ListenAndServe(ctx)
}

func serveChannel(ctx context.Context, handoff *channel.Handoff) error {
	port := devChannelPort
	if v := os.Getenv("VOYAGE_CHANNEL_PORT"); v != "" {
		p, err := strconv.ParseUint(v, 10, 16)
		if err != nil || p == 0 {
			return fmt.Errorf("bad VOYAGE_CHANNEL_PORT %q", v)
		}
		port = int(p)
	}
	game := config.Default()
	if dir := os.Getenv("ASSETS_PATH"); dir != "" {
		game.Server.AssetsPath = dir
	}
	maps, err := gamemap.NewRegistryFromAssets(game.Server.AssetsPath)
	if err != nil {
		return fmt.Errorf("game data (is ASSETS_PATH right?): %w", err)
	}
	assets, err := channel.OpenAssets(game.Server.AssetsPath, slog.Default())
	if err != nil {
		return err
	}
	db, err := channel.OpenDB(ctx, database.DSNFromEnv())
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	cfg := channel.DefaultConfig()
	if key := os.Getenv("VOYAGE_CLIENT_KEY"); key != "" {
		cfg.AuthenticatedClient, cfg.ClientKey = true, key
	}
	if cfg.Autosave, err = channel.AutosaveFromEnv(); err != nil {
		return err
	}
	if !game.Server.UseAutosave {
		cfg.Autosave = 0
	}
	ch := world.FromConfig(game)[0].Channel(1)
	if port != ch.Port() {
		slog.Warn("the login server sends clients to another port than the channel's", "sent to", ch.Port(), "channel", port)
	}
	srv := channel.New(cfg, db, channel.GameMaps{Registry: maps}, assets, handoff, slog.Default())
	return srv.ListenAndServe(ctx, ch, port)
}
