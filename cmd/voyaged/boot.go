package main

// What the servers are started with: config.yaml, the worlds it names, and what the
// login server and the channels share.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/server/channel"
	"github.com/dtmirizzi/voyage-go/internal/server/coordinator"
	"github.com/dtmirizzi/voyage-go/internal/server/login"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

// configFile is VOYAGE_CONFIG, or config.yaml when there is one in the working
// directory, or "" for the shipped settings.
func configFile() string {
	if path := os.Getenv("VOYAGE_CONFIG"); path != "" {
		return path
	}
	if _, err := os.Stat("config.yaml"); !errors.Is(err, fs.ErrNotExist) {
		return "config.yaml"
	}
	return ""
}

// loadGame reads the config file, with the environment over it.
func loadGame() (*config.Config, error) {
	path := configFile()
	game, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	if path != "" {
		slog.Info("settings read", "file", path)
	}
	// A proxy that forwards one port can carry one channel.
	if os.Getenv("VOYAGE_CHANNEL_ADVERTISE_PORT") != "" {
		if game.Server.Worlds > 1 || len(game.Worlds) > 0 && game.Worlds[0].Channels > 1 {
			slog.Warn("VOYAGE_CHANNEL_ADVERTISE_PORT names one port: only channel 1 of world 0 is served")
		}
		game.Server.Worlds = 1
		if len(game.Worlds) > 0 {
			game.Worlds[0].Channels = 1
		}
	}
	return game, nil
}

// shared is what the login server and the channels of one process have in common.
type shared struct {
	game        *config.Config
	worlds      []*world.World
	handoff     *channel.Handoff // nil when no channel here waits for the login's clients
	coordinator *coordinator.Coordinator
	channels    atomicServer
}

// atomicServer holds the channel server once it is made.
type atomicServer struct {
	mu  sync.Mutex
	srv *channel.Server
}

func (a *atomicServer) set(srv *channel.Server) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.srv = srv
}

func (a *atomicServer) get() *channel.Server {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.srv
}

// players counts the players on a channel.
func (s *shared) players(worldID, channelID int) int {
	if worldID < 0 || worldID >= len(s.worlds) {
		return 0
	}
	if ch := s.worlds[worldID].Channel(channelID); ch != nil {
		return ch.PlayerCount()
	}
	return 0
}

// newCoordinator makes what DETERRED_MULTICLIENT and USE_IP_VALIDATION need. closeDB is
// never nil.
func newCoordinator(ctx context.Context, game *config.Config) (c *coordinator.Coordinator, closeDB func(), err error) {
	g := game.Server
	var store coordinator.Store
	closeDB = func() {}
	if g.DeterredMulticlient {
		db, err := database.Open(ctx, game.DSN())
		if err != nil {
			return nil, closeDB, err
		}
		store, closeDB = db, func() { _ = db.Close() }
	}
	return coordinator.New(coordinator.Options{
		DeterredMulticlient:   g.DeterredMulticlient,
		IPValidation:          g.UseIPValidation,
		MaxAllowedAccountHWID: g.MaxAllowedAccountHWID,
		MaxLoginAttempts:      g.MaxAccountLoginAttempt,
		LoginAttemptDuration:  time.Duration(g.LoginAttemptDuration) * time.Millisecond,
	}, store, slog.Default()), closeDB, nil
}

// startupTasks brings the database up to date before anyone is let in. VOYAGE_SHARED_DB
// says another server is using it, which has done so and whose players are on.
func startupTasks(ctx context.Context, game *config.Config) error {
	if os.Getenv("VOYAGE_SHARED_DB") != "" {
		return nil
	}
	db, err := channel.OpenDB(ctx, game.DSN())
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	return db.RunStartupTasks(ctx, channel.StartupOptions{
		ClearOutdatedCoupon: game.Server.UseClearOutdatedCoupons,
		WorldTransfers:      game.Server.AllowCashShopWorldTransfer,
	}, slog.Default())
}

// loginConfig is the login server's part of the settings, with the environment's ports.
func loginConfig(game *config.Config, defaultPort int) (login.Config, error) {
	cfg, err := login.ConfigFrom(game)
	if err != nil {
		return cfg, err
	}
	// the channel limits of CHANNEL_SIZE, as the channels themselves have them
	for i, w := range world.FromConfig(game) {
		if i < len(cfg.Worlds) {
			cfg.Worlds[i].Channels = w.ChannelCount()
		}
	}
	if os.Getenv("VOYAGE_LOGIN_PORT") == "" && game.Server.LoginPort == config.DefaultLoginPort {
		cfg.Port = defaultPort
	}
	// Tell clients where the channels are when it is not the 7575 formula: the
	// dev port (VOYAGE_CHANNEL_PORT), or, behind a proxy, the advertised port
	// (VOYAGE_CHANNEL_ADVERTISE_PORT) which can differ from the port we listen on.
	if v := os.Getenv("VOYAGE_CHANNEL_ADVERTISE_PORT"); v != "" {
		port, perr := strconv.ParseUint(v, 10, 16)
		if perr != nil {
			return cfg, fmt.Errorf("voyaged: bad VOYAGE_CHANNEL_ADVERTISE_PORT %q", v)
		}
		cfg.ChannelPortOverride = int(port)
	} else if os.Getenv("VOYAGE_CHANNEL_PORT") != "" {
		cfg.ChannelPortOverride, err = channelPortFromEnv(devChannelPort)
		if err != nil {
			return cfg, err
		}
	}
	return cfg, nil
}

// serveChannels serves every channel of every world on a port of its own, until ctx is
// done or one of them fails, which ends all. base is the port of the first.
func serveChannels(ctx context.Context, srv *channel.Server, worlds []*world.World, base int) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type served struct {
		ch *world.Channel
		ln net.Listener
	}
	var all []served
	// all the ports are taken before any channel opens
	for _, w := range worlds {
		for _, ch := range w.Channels() {
			port := base + ch.Port() - world.BaseChannelPort
			ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", ":"+strconv.Itoa(port))
			if err != nil {
				for _, s := range all {
					_ = s.ln.Close()
				}
				return fmt.Errorf("world %d channel %d: %w", w.ID(), ch.ID(), err)
			}
			all = append(all, served{ch, ln})
		}
	}
	if len(all) == 0 {
		return errors.New("voyaged: config names no channel to serve")
	}
	results := make(chan error, len(all))
	for _, s := range all {
		go func() { results <- srv.Serve(ctx, s.ch, s.ln) }()
	}
	var errs []error
	for range all {
		errs = append(errs, <-results)
		cancel()
	}
	return errors.Join(errs...)
}
