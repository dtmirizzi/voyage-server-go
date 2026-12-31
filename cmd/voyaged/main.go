// Package main is the Voyage game server, a Go port of comcad/Voyage-Server
// (itself a Cosmic fork). It can run the login server and one channel server, together
// or alone. See docs/PLAN.md and docs/RUNNING.md.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/admin"
	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/server/channel"
	"github.com/dtmirizzi/voyage-go/internal/server/login"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

const (
	// devLoginPort is the login port used by -all unless VOYAGE_LOGIN_PORT is set.
	// It leaves 8484 to a Java server running beside this one.
	devLoginPort = 8485

	// devChannelPort is the channel's port unless VOYAGE_CHANNEL_PORT is set.
	// It leaves 7575-7577 to a Java server running beside this one, while staying
	// inside the web client relay's allowed 7575-7699 channel range.
	devChannelPort = 7585

	// restartCode is the exit code that asks whatever started the server to start it
	// again, after the admin page's Restart. Port of AdminServer.java RESTART_CODE.
	restartCode = 75
)

// errRestart is what run returns when the admin page asked for a restart.
var errRestart = errors.New("voyaged: restart asked for on the admin page")

func main() {
	runAll := flag.Bool("all", false, fmt.Sprintf(
		"run login + channel 1 together in dev mode (default ports %d/%d; override with VOYAGE_LOGIN_PORT/VOYAGE_CHANNEL_PORT)",
		devLoginPort, devChannelPort))
	runLogin := flag.Bool("login", false, "run the login server (port: VOYAGE_LOGIN_PORT, database: VOYAGE_DB)")
	runChannel := flag.Bool("channel", false, fmt.Sprintf(
		"run channel 1 of world 0 (port: VOYAGE_CHANNEL_PORT, default %d; database: VOYAGE_DB; game data: VOYAGE_ASSETS or ASSETS_PATH)", devChannelPort))
	flag.Parse()

	wantLogin := *runLogin || *runAll
	wantChannel := *runChannel || *runAll
	if !wantLogin && !wantChannel {
		fmt.Println("voyaged: nothing to run; use -all, -login, or -channel (see docs/RUNNING.md)")
		return
	}

	defaultLoginPort := config.DefaultLoginPort
	if *runAll {
		defaultLoginPort = devLoginPort
		// The login server tells clients where the channel server is: in dev mode that
		// is the dev channel port, not the 7575 formula.
		if os.Getenv("VOYAGE_CHANNEL_PORT") == "" {
			os.Setenv("VOYAGE_CHANNEL_PORT", strconv.Itoa(devChannelPort))
		}
	}

	ctx, stop := signalContext()
	defer stop()
	err := run(ctx, wantLogin, wantChannel, defaultLoginPort)
	if errors.Is(err, errRestart) {
		restartProcess()
	}
	if err != nil {
		slog.Error("voyaged stopped", "err", err)
		os.Exit(1)
	}
}

// signalContext ends when the process is asked to stop, so that the players are saved
// first. With SHUTDOWNHOOK off a signal ends the process at once, as it does Java's.
// Port of the shutdown hook of net/server/Server.java init.
func signalContext() (context.Context, context.CancelFunc) {
	// a config that cannot be read is reported by run
	if game, err := loadGame(); err == nil && !game.Server.ShutdownHook {
		return context.WithCancel(context.Background())
	}
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// restartProcess starts the server again in this process's place, so that the admin
// page's Restart works whatever started it: in a container the image has no shell to
// loop in, as Java's launch.sh does. Should that fail it exits with the code that asks
// for a restart.
func restartProcess() {
	exe, err := os.Executable()
	if err == nil {
		slog.Info("restarting")
		err = syscall.Exec(exe, os.Args, os.Environ())
	}
	slog.Error("could not restart in place", "err", err)
	os.Exit(restartCode)
}

// run runs the chosen servers until ctx is done or one of them fails, which ends both.
func run(ctx context.Context, runLogin, runChannel bool, defaultLoginPort int) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	game, err := loadGame()
	if err != nil {
		return err
	}
	boot := &shared{game: game, worlds: world.FromConfig(game)}
	if runChannel {
		boot.handoff = new(channel.Handoff)
	}
	adminTokens := admin.NewTokens()
	bypass := new(lateBypass) // the login server's, for the channel's @enableauth
	// The admin page's Restart and Shutdown end the servers as a signal does.
	var asked, restart atomic.Bool
	stop := func(again bool) {
		restart.Store(again)
		asked.Store(true)
		cancel()
	}
	assets := resolveAssetsPath(game.Server.AssetsPath)
	placeName := channel.PlaceNames(assets, slog.Default()) // reads them when first asked
	var page *admin.Server                                  // nil if it is off
	if runLogin {
		var closeDB func()
		if page, closeDB, err = newAdmin(ctx, game, adminTokens, runChannel, assets); err != nil {
			return err
		}
		if page != nil {
			// the Log tab shows what the process logs from here on
			log.SetOutput(io.MultiWriter(os.Stderr, page.LogWriter()))
			defer log.SetOutput(os.Stderr)
			page.SetStop(stop)
			page.SetPlaceNames(placeName)
		}
		defer closeDB()
	}
	database.SetPoolSize(game.Server.DBPoolSize)
	if wait := time.Duration(game.Server.InitConnectionPoolTimeout) * time.Second; wait > 0 {
		if err := database.Await(ctx, game.DSN(), wait); err != nil {
			return err
		}
	}
	coord, closeCoordinator, err := newCoordinator(ctx, game)
	if err != nil {
		return err
	}
	defer closeCoordinator()
	boot.coordinator = coord
	if runChannel {
		if err := startupTasks(ctx, game); err != nil {
			return err
		}
	}
	go coord.Run(ctx)
	var servers []func(context.Context) error
	if runLogin {
		servers = append(servers, func(ctx context.Context) error {
			return serveLogin(ctx, defaultLoginPort, boot, adminTokens, bypass)
		})
		servers = append(servers, func(ctx context.Context) error { return serveAdmin(ctx, page) })
	}
	if runChannel {
		if !runLogin {
			slog.Warn("the channel lets in only clients of a login server in the same process: run it with -login or -all")
		}
		attach := func(srv *channel.Server) {
			srv.SetLoginServer(bypass)
			srv.SetShutdown(func() { stop(false) })
			if page != nil {
				page.SetRuntime(srv.AdminRuntime(stop, placeName))
			}
		}
		servers = append(servers, func(ctx context.Context) error { return serveChannel(ctx, boot, attach) })
	}
	results := make(chan error, len(servers))
	for _, serve := range servers {
		go func() { results <- serve(ctx) }()
	}
	var errs []error
	for range servers {
		err := <-results
		if asked.Load() && errors.Is(err, context.Canceled) {
			err = nil // it was still starting when the admin page stopped it
		}
		errs = append(errs, err)
		cancel()
	}
	err = errors.Join(errs...)
	if err == nil && restart.Load() {
		return errRestart
	}
	return err
}

// loginConfigFromEnv is loginConfig without a config file.
func loginConfigFromEnv(defaultPort int) (login.Config, error) {
	game, err := config.Load("")
	if err != nil {
		return login.Config{}, err
	}
	return loginConfig(game, defaultPort)
}

func channelPortFromEnv(defaultPort int) (int, error) {
	v := os.Getenv("VOYAGE_CHANNEL_PORT")
	if v == "" {
		return defaultPort, nil
	}
	p, err := strconv.ParseUint(v, 10, 16)
	if err != nil || p == 0 {
		return 0, fmt.Errorf("bad VOYAGE_CHANNEL_PORT %q", v)
	}
	return int(p), nil
}

// scriptsPath locates the Java server's scripts: VOYAGE_SCRIPTS, or where they are in the
// monorepo that has the assets.
func scriptsPath(assets string) string {
	if dir := os.Getenv("VOYAGE_SCRIPTS"); dir != "" {
		return dir
	}
	return filepath.Join(assets, "..", "apps", "Voyage-Server", "scripts")
}

// resolveAssetsPath locates the extracted voyage-assets directory.
// Precedence: VOYAGE_ASSETS > ASSETS_PATH > existing ../voyage-assets >
// existing ~/voyage-monorepo/voyage-assets > fallback default.
func resolveAssetsPath(fallback string) string {
	if dir := os.Getenv("VOYAGE_ASSETS"); dir != "" {
		return dir
	}
	if dir := os.Getenv("ASSETS_PATH"); dir != "" {
		return dir
	}
	if isDir(fallback) {
		return fallback
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidate := filepath.Join(home, "voyage-monorepo", "voyage-assets")
		if isDir(candidate) {
			return candidate
		}
	}
	return fallback
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func serveLogin(ctx context.Context, defaultPort int, boot *shared, tokens *admin.Tokens, bypass *lateBypass) error {
	cfg, err := loginConfig(boot.game, defaultPort)
	if err != nil {
		return err
	}
	cfg.BotTokens = tokens
	cfg.Coordinator = boot.coordinator
	if boot.handoff != nil {
		cfg.Live = func() []login.World { return loginWorlds(boot.live()) }
		cfg.Routed = boot.handoff.Route
	}
	if looks, err := login.LoadLooks(resolveAssetsPath(boot.game.Server.AssetsPath)); err != nil {
		slog.Warn("new characters are not checked", "err", err)
	} else {
		cfg.ValidLooks = looks
	}
	if equips, err := login.LoadStartingEquips(resolveAssetsPath(boot.game.Server.AssetsPath)); err != nil {
		slog.Warn("new characters get bare equipment", "err", err)
	} else {
		cfg.NewEquip = equips
	}
	cfg.CharacterCreated = func(world int, account, name string) {
		if srv := boot.channels.get(); srv != nil {
			srv.AnnounceNewCharacter(world, account, name)
		}
	}
	db, err := database.Open(ctx, boot.game.DSN())
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if boot.handoff != nil {
		cfg.ChannelPlayers = boot.players
		cfg.KickAccount = func(accountID int32) {
			if srv := boot.channels.get(); srv != nil {
				srv.DisconnectAccount(accountID)
			}
		}
		return serveLoginWithHandoff(ctx, cfg, db, boot.handoff, bypass)
	}
	srv, err := login.New(cfg, db, slog.Default())
	if err != nil {
		return err
	}
	return srv.ListenAndServe(ctx)
}

// adminConfigFromEnv is adminConfig without a config file.
func adminConfigFromEnv(allMode bool) admin.Config {
	return adminConfig(config.Default(), allMode)
}

// adminConfig builds an admin.Config from config.yaml and the environment, with dev-mode
// defaults for -all mode (port 8586, Java admin uses 8585).
func adminConfig(game *config.Config, allMode bool) admin.Config {
	cfg := admin.DefaultConfig() // Port = 8585
	if allMode {
		cfg.Port = 8586
	}
	file := game.Server
	if file.AdminPort != 0 {
		cfg.Port = file.AdminPort
	}
	if file.AdminHost != "" {
		cfg.Host = file.AdminHost
	}
	cfg.Password, cfg.BotKey = file.AdminPassword, file.BotAPIKey
	cfg = admin.ConfigFromEnv(cfg) // applies ADMIN_HOST, ADMIN_PORT, ADMIN_PASSWORD, BOT_API_KEY
	// VOYAGE_ADMIN_PORT overrides ADMIN_PORT (our existing scripts use this).
	if v := os.Getenv("VOYAGE_ADMIN_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Port = n
		}
	}
	// ADMIN_PASSWORD fallback to VOYAGE_ADMIN_PASSWORD.
	if cfg.Password == "" {
		cfg.Password = os.Getenv("VOYAGE_ADMIN_PASSWORD")
	}
	return cfg
}

// newAdmin builds the admin page, or nil if it has no password. closeDB is never nil.
func newAdmin(ctx context.Context, game *config.Config, tokens *admin.Tokens, allMode bool, assets string) (page *admin.Server, closeDB func(), err error) {
	acfg := adminConfig(game, allMode)
	acfg.ConfigPath = configFile()
	if acfg.Password == "" {
		slog.Warn("the admin server is off: no ADMIN_PASSWORD or VOYAGE_ADMIN_PASSWORD set")
		return nil, func() {}, nil
	}
	db, err := sql.Open("mysql", game.DSN())
	if err != nil {
		return nil, func() {}, fmt.Errorf("admin: open db: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		slog.Warn("admin: database unreachable, DB-backed routes will not answer", "err", err)
	} else {
		slog.Info("admin: database connected")
	}
	acfg.AssetsDir = assets
	return admin.New(acfg, db, tokens, nil, slog.Default()), func() { _ = db.Close() }, nil
}

// serveAdmin serves the admin page until ctx is done. Without a page it only waits:
// a server that returns ends the others.
func serveAdmin(ctx context.Context, page *admin.Server) error {
	if page == nil {
		<-ctx.Done()
		return nil
	}
	return page.Start(ctx)
}

func serveChannel(ctx context.Context, boot *shared, attach func(*channel.Server)) error {
	base := world.BaseChannelPort
	if os.Getenv("VOYAGE_CHANNEL_PORT") != "" {
		port, err := channelPortFromEnv(devChannelPort)
		if err != nil {
			return err
		}
		base = port
	}
	game := boot.game
	assetsPath := resolveAssetsPath(game.Server.AssetsPath)
	maps, err := gamemap.NewRegistryFromAssets(assetsPath)
	if err != nil {
		return fmt.Errorf("game data (is VOYAGE_ASSETS / ASSETS_PATH right?): %w", err)
	}
	assets, err := channel.OpenAssets(assetsPath, slog.Default())
	if err != nil {
		return err
	}
	db, err := channel.OpenDB(ctx, game.DSN())
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	cfg := channel.DefaultConfig()
	cfg.Game, cfg.Worlds, cfg.Coordinator = &game.Server, boot.worlds, boot.coordinator
	cfg.AuthenticatedClient, cfg.ClientKey = game.Server.AuthenticatedClient, game.Server.ClientKey
	if cfg.Autosave, err = channel.AutosaveFromEnv(); err != nil {
		return err
	}
	if !game.Server.UseAutosave {
		cfg.Autosave = 0
	}
	loginCfg, err := loginConfig(game, 0)
	if err != nil {
		return err
	}
	loginCfg.Live = func() []login.World { return loginWorlds(boot.live()) }
	cfg.ChannelAddr = loginCfg.ChannelAddr
	var gameData channel.GameData = assets
	npcs, err := channel.WithNPCs(assets, assetsPath, scriptsPath(assetsPath), slog.Default())
	if err != nil {
		slog.Warn("NPCs will not talk (is VOYAGE_SCRIPTS right?)", "err", err)
	} else {
		gameData = npcs
	}
	srv := channel.New(cfg, db, channel.GameMaps{Registry: maps}, gameData, boot.handoff, slog.Default())
	boot.channels.set(srv)
	attach(srv)
	one := os.Getenv("VOYAGE_CHANNEL_ADVERTISE_PORT") != ""
	return (&fleet{srv: srv, game: game, worlds: boot.worlds, base: base, one: one}).serve(ctx)
}

// lateBypass is the login server's bypass list, once that server is made. The channel
// server starts beside it, not after it.
type lateBypass struct{ list atomic.Pointer[login.Bypass] }

// CanFly implements channel.LoginServer.
func (l *lateBypass) CanFly(accountID int32) bool {
	b := l.list.Load()
	return b != nil && b.CanFly(accountID)
}

// SetFly implements channel.LoginServer.
func (l *lateBypass) SetFly(accountID int32, on bool) {
	if b := l.list.Load(); b != nil {
		b.SetFly(accountID, on)
	}
}

// Forget implements channel.LoginServer.
func (l *lateBypass) Forget(hwid string, accountID int32) {
	if b := l.list.Load(); b != nil {
		b.Forget(hwid, accountID)
	}
}
